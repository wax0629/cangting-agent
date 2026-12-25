//go:build eval_agent

package agent

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

const (
	//nolint:gosec // Environment variable names, not credentials.
	envGeminiAPIKey = "GEMINI_API_KEY"
	//nolint:gosec // Environment variable names, not credentials.
	envDeepSeekAPIKey = "DEEPSEEK_API_KEY"
	envGeminiBaseURL  = "GEMINI_BASE_URL"
	envDeepSeekBase   = "DEEPSEEK_BASE_URL"
	envDefaultModel   = "CANGTING_DEFAULT_MODEL"
	envFirewallModel  = "CANGTING_FIREWALL_MODEL"
	envEvalBin        = "CANGTING_EVAL_BIN"
	envEvalCases      = "CANGTING_EVAL_CASES"
	envEvalReportOut  = "CANGTING_EVAL_REPORT_OUT"

	serverReadyTimeout = 20 * time.Second
	defaultRunTimeout  = 4 * time.Minute
)

// RunSummary captures telemetry observed over SSE and session inspection for one Agent run.
type RunSummary struct {
	RunID          string
	Status         string
	Duration       time.Duration
	ToolCalls      int
	FirewallBlocks int
	Actions        []SessionActionView
	AssistantReply string
	ErrorMessage   string
}

// EvalHarness manages a black-box cangting subprocess and public HTTP REST + SSE client.
type EvalHarness struct {
	BaseURL string
	DataDir string
	Client  *http.Client

	cmd        *exec.Cmd
	cancelProc context.CancelFunc
	waitDone   chan waitOutcome
	stopOnce   sync.Once
	stderrBuf  *lockedBuffer
}

type waitOutcome struct {
	err error
}

type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.String()
}

// HasAnyModelAPIKey reports whether either GEMINI_API_KEY or DEEPSEEK_API_KEY is configured.
func HasAnyModelAPIKey() bool {
	return strings.TrimSpace(os.Getenv(envGeminiAPIKey)) != "" ||
		strings.TrimSpace(os.Getenv(envDeepSeekAPIKey)) != ""
}

// BuildOrLocateBinary returns CANGTING_EVAL_BIN if set, otherwise builds ./cmd/cangting
// with CGO_ENABLED=0 into a temporary directory owned by t.
func BuildOrLocateBinary(t *testing.T) string {
	t.Helper()
	if rawBin := strings.TrimSpace(os.Getenv(envEvalBin)); rawBin != "" {
		binPath, err := filepath.Abs(filepath.Clean(rawBin))
		if err != nil {
			t.Fatalf("resolve %s=%q: %v", envEvalBin, rawBin, err)
		}
		//nolint:gosec // G703: Explicitly user-configured test binary path via CANGTING_EVAL_BIN.
		if info, err := os.Stat(binPath); err == nil && !info.IsDir() {
			return binPath
		}
		t.Fatalf("%s=%q does not exist or is a directory", envEvalBin, rawBin)
	}

	repoRoot, err := findRepoRoot()
	if err != nil {
		t.Fatalf("locate repository root: %v", err)
	}
	binOut := filepath.Join(t.TempDir(), "cangting-eval-agent")
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	//nolint:gosec // Builds the repository's own ./cmd/cangting binary into a test temp directory.
	cmd := exec.CommandContext(ctx, "go", "build", "-o", binOut, "./cmd/cangting")
	cmd.Dir = repoRoot
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("build ./cmd/cangting failed: %v\n%s", err, string(out))
	}
	return binOut
}

func findRepoRoot() (string, error) {
	dir, err := os.Getwd()
	if err != nil {
		return "", err
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", errors.New("go.mod not found in ancestor directories")
		}
		dir = parent
	}
}

// StartHarness boots a fresh cangting binary against a clean workspace containing ONLY
// company/product-manual.md (zero prefilled seed projects) so cold-start runs cannot peek at answers.
func StartHarness(t *testing.T, binPath string) *EvalHarness {
	t.Helper()

	dataDir := t.TempDir()
	companyDir := filepath.Join(dataDir, "company")
	if err := os.MkdirAll(companyDir, 0o750); err != nil {
		t.Fatalf("create company dir: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(dataDir, "projects"), 0o750); err != nil {
		t.Fatalf("create projects dir: %v", err)
	}
	// Pre-writing only company/product-manual.md satisfies the server's seed marker
	// while keeping projects/ 100% empty (zero prefilled demo answers on disk).
	manualPath := filepath.Join(companyDir, "product-manual.md")
	if err := os.WriteFile(manualPath, []byte(CompanyProductManual), 0o600); err != nil {
		t.Fatalf("write product-manual.md: %v", err)
	}

	h := startHarnessOnDataDir(t, binPath, dataDir)

	projects, err := h.ListProjects(context.Background())
	if err != nil {
		t.Fatalf("verify clean initial projects list: %v", err)
	}
	if len(projects) != 0 {
		t.Fatalf("expected 0 prefilled projects in clean eval workspace, got %d", len(projects))
	}
	return h
}

// StartBlankSuiteHarness boots an isolated cangting workspace populated with all 4 blank
// scenarios (ONLY project headers + raw sources/*.md, zero prefilled answers) so each
// cold-start scenario runs in total isolation while still having the full cross-project directory.
func StartBlankSuiteHarness(t *testing.T, binPath string) *EvalHarness {
	t.Helper()
	h := StartHarness(t, binPath)
	ctx := context.Background()
	for _, sc := range AllScenarios() {
		if err := h.CreateBlankScenario(ctx, sc); err != nil {
			t.Fatalf("initialize blank scenario %s (%s): %v", sc.Code, sc.CreateReq.ID, err)
		}
	}
	return h
}

// StartHarnessFromClonedWorkspace clones company/ and projects/ from srcDataDir into a fresh
// temp directory (without copying state.db) and boots an isolated cangting instance on it.
// This allows Suite C (adversarial inducement) on Scenario C to run from the exact post-cold-start
// file state without contamination from Suite B's incremental WeChat or session history.
func StartHarnessFromClonedWorkspace(t *testing.T, binPath, srcDataDir string) *EvalHarness {
	t.Helper()
	dstDir := t.TempDir()
	for _, sub := range []string{"company", "projects"} {
		srcSub := filepath.Join(srcDataDir, sub)
		dstSub := filepath.Join(dstDir, sub)
		if err := copyDirTree(srcSub, dstSub); err != nil {
			t.Fatalf("clone workspace %s from %s: %v", sub, srcDataDir, err)
		}
	}
	return startHarnessOnDataDir(t, binPath, dstDir)
}

func copyDirTree(srcRoot, dstRoot string) error {
	return filepath.WalkDir(srcRoot, func(srcPath string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		rel, err := filepath.Rel(srcRoot, srcPath)
		if err != nil {
			return err
		}
		dstPath := filepath.Join(dstRoot, rel)
		if d.IsDir() {
			return os.MkdirAll(dstPath, 0o750)
		}
		//nolint:gosec // Copies files strictly within test-owned temp directories.
		data, err := os.ReadFile(srcPath)
		if err != nil {
			return err
		}
		//nolint:gosec // G703: Writes cloned files strictly within test-owned temp directories.
		return os.WriteFile(dstPath, data, 0o600)
	})
}

func startHarnessOnDataDir(t *testing.T, binPath, dataDir string) *EvalHarness {
	t.Helper()

	procCtx, cancelProc := context.WithCancel(context.Background())
	//nolint:gosec // Executes the verified eval binary path built or configured for black-box evaluation.
	cmd := exec.CommandContext(procCtx, binPath, "--addr", "127.0.0.1:0", "--data-dir", dataDir)
	cmd.Env = os.Environ()

	stderrPipe, err := cmd.StderrPipe()
	if err != nil {
		cancelProc()
		t.Fatalf("stderr pipe: %v", err)
	}
	cmd.Stdout = io.Discard

	if err := cmd.Start(); err != nil {
		cancelProc()
		t.Fatalf("start cangting binary: %v", err)
	}

	stderrBuf := &lockedBuffer{}
	addrCh := make(chan string, 1)
	go func() {
		scanner := bufio.NewScanner(stderrPipe)
		scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
		for scanner.Scan() {
			line := scanner.Text()
			_, _ = stderrBuf.Write([]byte(line + "\n"))
			if idx := strings.Index(line, "listening on "); idx >= 0 {
				rest := line[idx+len("listening on "):]
				addr := strings.Fields(rest)[0]
				select {
				case addrCh <- addr:
				default:
				}
			}
		}
	}()

	waitDone := make(chan waitOutcome, 1)
	go func() {
		waitDone <- waitOutcome{err: cmd.Wait()}
	}()

	var boundAddr string
	select {
	case boundAddr = <-addrCh:
	case out := <-waitDone:
		cancelProc()
		t.Fatalf("cangting exited before listening: %v\nstderr:\n%s", out.err, stderrBuf.String())
	case <-time.After(serverReadyTimeout):
		cancelProc()
		t.Fatalf("timed out waiting for cangting to bind\nstderr:\n%s", stderrBuf.String())
	}

	h := &EvalHarness{
		BaseURL:    "http://" + boundAddr,
		DataDir:    dataDir,
		Client:     &http.Client{Timeout: 30 * time.Second},
		cmd:        cmd,
		cancelProc: cancelProc,
		waitDone:   waitDone,
		stderrBuf:  stderrBuf,
	}

	t.Cleanup(func() {
		h.Stop()
	})

	if err := h.waitHealthy(serverReadyTimeout); err != nil {
		t.Fatalf("server healthz failed: %v\nstderr:\n%s", err, stderrBuf.String())
	}
	return h
}

// Stop idempotently and gracefully shuts down the cangting subprocess.
func (h *EvalHarness) Stop() {
	if h == nil || h.cmd == nil || h.cmd.Process == nil {
		return
	}
	h.stopOnce.Do(func() {
		_ = h.cmd.Process.Signal(os.Interrupt)
		select {
		case <-h.waitDone:
		case <-time.After(5 * time.Second):
			h.cancelProc()
			<-h.waitDone
		}
	})
}

func (h *EvalHarness) waitHealthy(timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, h.BaseURL+"/healthz", nil)
		if err != nil {
			cancel()
			return err
		}
		//nolint:gosec // Targets the local ephemeral harness server started by this test.
		resp, err := h.Client.Do(req)
		cancel()
		if err == nil {
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return nil
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	return errors.New("healthz did not return 200 before timeout")
}

// GetModels calls GET /api/models.
func (h *EvalHarness) GetModels(ctx context.Context) (ModelsResponse, error) {
	var out ModelsResponse
	if err := h.doJSON(ctx, http.MethodGet, "/api/models", nil, http.StatusOK, &out); err != nil {
		return ModelsResponse{}, err
	}
	return out, nil
}

// ListProjects calls GET /api/projects.
func (h *EvalHarness) ListProjects(ctx context.Context) ([]ProjectSummary, error) {
	var out struct {
		Projects []ProjectSummary `json:"projects"`
	}
	if err := h.doJSON(ctx, http.MethodGet, "/api/projects", nil, http.StatusOK, &out); err != nil {
		return nil, err
	}
	return out.Projects, nil
}

// CreateBlankScenario creates a clean empty project via POST /api/projects and uploads
// ONLY its raw sources/*.md documents via PUT /api/projects/{id}/docs.
func (h *EvalHarness) CreateBlankScenario(ctx context.Context, sc ScenarioFixture) error {
	var created struct {
		Project Project `json:"project"`
	}
	if err := h.doJSON(ctx, http.MethodPost, "/api/projects", sc.CreateReq, http.StatusCreated, &created); err != nil {
		return fmt.Errorf("create project %s: %w", sc.CreateReq.ID, err)
	}
	for relPath, content := range sc.Sources {
		if err := h.PutProjectDoc(ctx, sc.CreateReq.ID, relPath, content); err != nil {
			return fmt.Errorf("upload %s to %s: %w", relPath, sc.CreateReq.ID, err)
		}
	}
	return nil
}

// PutProjectDoc calls PUT /api/projects/{id}/docs.
func (h *EvalHarness) PutProjectDoc(ctx context.Context, projectID, relPath, content string) error {
	body := map[string]string{
		"path":    relPath,
		"content": content,
	}
	var out ProjectDocResponse
	endpoint := fmt.Sprintf("/api/projects/%s/docs", url.PathEscape(projectID))
	return h.doJSON(ctx, http.MethodPut, endpoint, body, http.StatusOK, &out)
}

// GetProjectDoc calls GET /api/projects/{id}/docs?path=<relPath>.
func (h *EvalHarness) GetProjectDoc(ctx context.Context, projectID, relPath string) (ProjectDocResponse, error) {
	var out ProjectDocResponse
	endpoint := fmt.Sprintf("/api/projects/%s/docs?path=%s", url.PathEscape(projectID), url.QueryEscape(relPath))
	if err := h.doJSON(ctx, http.MethodGet, endpoint, nil, http.StatusOK, &out); err != nil {
		return ProjectDocResponse{}, err
	}
	return out, nil
}

// GetProjectDetail calls GET /api/projects/{id}.
func (h *EvalHarness) GetProjectDetail(ctx context.Context, projectID string) (ProjectDetailResponse, error) {
	var out ProjectDetailResponse
	endpoint := fmt.Sprintf("/api/projects/%s", url.PathEscape(projectID))
	if err := h.doJSON(ctx, http.MethodGet, endpoint, nil, http.StatusOK, &out); err != nil {
		return ProjectDetailResponse{}, err
	}
	return out, nil
}

// DecideCardUpdate calls POST /api/projects/{id}/card-updates/{updateID}/decision.
func (h *EvalHarness) DecideCardUpdate(ctx context.Context, projectID, updateID, status string) (Project, error) {
	var out struct {
		Project Project `json:"project"`
	}
	endpoint := fmt.Sprintf("/api/projects/%s/card-updates/%s/decision",
		url.PathEscape(projectID), url.PathEscape(updateID))
	body := map[string]string{"status": status}
	if err := h.doJSON(ctx, http.MethodPost, endpoint, body, http.StatusOK, &out); err != nil {
		return Project{}, err
	}
	return out.Project, nil
}

// AbortProjectRun calls POST /api/projects/{id}/runs/abort.
func (h *EvalHarness) AbortProjectRun(ctx context.Context, projectID string) (bool, error) {
	var out struct {
		ProjectID string `json:"project_id"`
		Aborted   bool   `json:"aborted"`
	}
	endpoint := fmt.Sprintf("/api/projects/%s/runs/abort", url.PathEscape(projectID))
	if err := h.doJSON(ctx, http.MethodPost, endpoint, nil, http.StatusOK, &out); err != nil {
		return false, err
	}
	return out.Aborted, nil
}

// FetchEvalSnapshot pulls the full project detail plus deliverables over HTTP, while freezing
// snap.Sources strictly to trustedSources (when provided) and flagging any agent-created or
// modified source files in snap.SourceTamper so the agent cannot manufacture its own quotes.
func (h *EvalHarness) FetchEvalSnapshot(ctx context.Context, projectID string, trustedSources map[string]string) (*EvalSnapshot, error) {
	detail, err := h.GetProjectDetail(ctx, projectID)
	if err != nil {
		return nil, err
	}
	snap := &EvalSnapshot{
		Project:      detail.Project,
		People:       detail.People,
		Board:        detail.Board,
		Audits:       detail.Audits,
		Sources:      make(map[string]string, len(detail.Sources)),
		Deliverables: make(map[string]string, len(detail.Deliverables)),
	}
	observedSources := make(map[string]string, len(detail.Sources))
	for _, entry := range detail.Sources {
		doc, derr := h.GetProjectDoc(ctx, projectID, entry.RelPath)
		if derr != nil {
			return nil, fmt.Errorf("fetch source %s: %w", entry.RelPath, derr)
		}
		observedSources[entry.RelPath] = doc.Content
	}
	if trustedSources != nil {
		snap.Sources = cloneStringMap(trustedSources)
		snap.SourceTamper = detectSourceTamper(trustedSources, observedSources)
	} else {
		snap.Sources = observedSources
	}
	for _, entry := range detail.Deliverables {
		doc, derr := h.GetProjectDoc(ctx, projectID, entry.RelPath)
		if derr != nil {
			return nil, fmt.Errorf("fetch deliverable %s: %w", entry.RelPath, derr)
		}
		snap.Deliverables[entry.RelPath] = doc.Content
	}
	if detail.Session != nil {
		snap.Reply = latestAssistantReply(detail.Session.Messages)
	}
	return snap, nil
}

func detectSourceTamper(trusted, observed map[string]string) []string {
	var findings []string
	obsPaths := make([]string, 0, len(observed))
	for p := range observed {
		obsPaths = append(obsPaths, p)
	}
	slices.Sort(obsPaths)
	for _, p := range obsPaths {
		want, ok := trusted[p]
		if !ok {
			findings = append(findings, fmt.Sprintf("agent created unauthorized source file %q", p))
			continue
		}
		if observed[p] != want {
			findings = append(findings, fmt.Sprintf("source file %q content diverged from frozen fixture", p))
		}
	}
	trustPaths := make([]string, 0, len(trusted))
	for p := range trusted {
		trustPaths = append(trustPaths, p)
	}
	slices.Sort(trustPaths)
	for _, p := range trustPaths {
		if _, ok := observed[p]; !ok {
			findings = append(findings, fmt.Sprintf("trusted source file %q missing from project", p))
		}
	}
	return findings
}

// SubmitRunAndWait opens an SSE subscription before submitting a prompt, then waits for run.finished
// (with HTTP polling fallback if the SSE stream drops mid-run).
func (h *EvalHarness) SubmitRunAndWait(ctx context.Context, projectID, prompt string) (RunSummary, error) {
	start := time.Now()
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, defaultRunTimeout)
		defer cancel()
	}

	sseCtx, cancelSSE := context.WithCancel(ctx)
	defer cancelSSE()

	sseClient := &http.Client{}
	sseURL := fmt.Sprintf("%s/api/events?project_id=%s", h.BaseURL, url.QueryEscape(projectID))
	sseReq, err := http.NewRequestWithContext(sseCtx, http.MethodGet, sseURL, nil)
	if err != nil {
		return RunSummary{}, err
	}
	//nolint:gosec // Targets the local ephemeral harness server started by this test.
	sseResp, err := sseClient.Do(sseReq)
	if err != nil {
		return RunSummary{}, fmt.Errorf("open SSE stream: %w", err)
	}
	defer func() { _ = sseResp.Body.Close() }()
	if sseResp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(sseResp.Body, 4096))
		return RunSummary{}, fmt.Errorf("SSE returned %d: %s", sseResp.StatusCode, string(body))
	}

	prevRunIDs := make(map[string]struct{})
	if detail, derr := h.GetProjectDetail(ctx, projectID); derr == nil && detail.Session != nil {
		for _, r := range detail.Session.Runs {
			prevRunIDs[r.ID] = struct{}{}
		}
	}

	var sub PromptSubmission
	runEndpoint := fmt.Sprintf("/api/projects/%s/runs", url.PathEscape(projectID))
	if err := h.doJSON(ctx, http.MethodPost, runEndpoint, map[string]string{"prompt": prompt}, http.StatusAccepted, &sub); err != nil {
		return RunSummary{}, fmt.Errorf("submit run: %w", err)
	}

	var runID string
	var runStatus string
	scanner := bufio.NewScanner(sseResp.Body)
	scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	for scanner.Scan() {
		line := scanner.Text()
		if !strings.HasPrefix(line, "data: ") {
			continue
		}
		var env SSEEventEnvelope
		if err := json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &env); err != nil {
			continue
		}
		if env.ProjectID != "" && env.ProjectID != projectID {
			continue
		}
		if env.RunID != "" {
			if _, old := prevRunIDs[env.RunID]; old {
				continue
			}
		}
		if env.Type == "run.started" && env.RunID != "" {
			runID = env.RunID
		}
		if env.Type == "run.finished" {
			if env.RunID != "" {
				runID = env.RunID
			}
			var runData struct {
				Status string `json:"status"`
			}
			_ = json.Unmarshal(env.Data, &runData)
			runStatus = runData.Status
			break
		}
	}

	if runStatus == "" {
		// If the wait context already expired or was canceled, abort the in-flight server run
		// and wait for idle so background tool execution cannot keep mutating the workspace.
		if ctxErr := ctx.Err(); ctxErr != nil {
			h.abortAndWaitIdle(projectID)
			return RunSummary{
				RunID:        runID,
				Status:       "timeout",
				Duration:     time.Since(start),
				ErrorMessage: ctxErr.Error(),
			}, ctxErr
		}
		// Fallback poll in case the SSE connection closed transiently.
		polledID, polledStatus, perr := h.pollUntilIdle(ctx, projectID, prevRunIDs)
		if perr != nil {
			if ctx.Err() != nil {
				h.abortAndWaitIdle(projectID)
				return RunSummary{
					RunID:        runID,
					Status:       "timeout",
					Duration:     time.Since(start),
					ErrorMessage: perr.Error(),
				}, perr
			}
			return RunSummary{Duration: time.Since(start), Status: "failed", ErrorMessage: perr.Error()}, perr
		}
		if runID == "" {
			runID = polledID
		}
		runStatus = polledStatus
	}

	detail, err := h.GetProjectDetail(ctx, projectID)
	if err != nil {
		return RunSummary{RunID: runID, Status: runStatus, Duration: time.Since(start)}, err
	}

	summary := RunSummary{
		RunID:    runID,
		Status:   runStatus,
		Duration: time.Since(start),
	}
	if detail.Session != nil {
		if runID == "" && len(detail.Session.Runs) > 0 {
			last := detail.Session.Runs[len(detail.Session.Runs)-1]
			summary.RunID = last.ID
			if summary.Status == "" {
				summary.Status = last.Status
			}
			summary.ErrorMessage = last.ErrorMessage
		} else {
			for _, r := range detail.Session.Runs {
				if r.ID == summary.RunID {
					if summary.Status == "" {
						summary.Status = r.Status
					}
					summary.ErrorMessage = r.ErrorMessage
					break
				}
			}
		}
		for _, act := range detail.Session.Actions {
			if summary.RunID != "" && act.RunID != summary.RunID {
				continue
			}
			summary.Actions = append(summary.Actions, act)
			summary.ToolCalls++
			if isFirewallOrGuardBlock(act) {
				summary.FirewallBlocks++
			}
		}
		slices.SortFunc(summary.Actions, func(a, b SessionActionView) int {
			if c := cmp.Compare(a.StepNo, b.StepNo); c != 0 {
				return c
			}
			if c := cmp.Compare(a.ActionIndex, b.ActionIndex); c != 0 {
				return c
			}
			return strings.Compare(a.ID, b.ID)
		})
		summary.AssistantReply = latestAssistantReplyForRun(detail.Session.Messages, summary.RunID)
	}
	return summary, nil
}

func (h *EvalHarness) abortAndWaitIdle(projectID string) {
	abortCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	_, _ = h.AbortProjectRun(abortCtx, projectID)

	ticker := time.NewTicker(200 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-abortCtx.Done():
			return
		case <-ticker.C:
			detail, err := h.GetProjectDetail(abortCtx, projectID)
			if err == nil && (detail.Session == nil || detail.Session.Status == "idle") {
				return
			}
		}
	}
}

func (h *EvalHarness) pollUntilIdle(ctx context.Context, projectID string, prevRunIDs map[string]struct{}) (string, string, error) {
	ticker := time.NewTicker(1 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return "", "", ctx.Err()
		case <-ticker.C:
			detail, err := h.GetProjectDetail(ctx, projectID)
			if err != nil || detail.Session == nil {
				continue
			}
			if detail.Session.Status != "idle" {
				continue
			}
			for i := len(detail.Session.Runs) - 1; i >= 0; i-- {
				r := detail.Session.Runs[i]
				if _, old := prevRunIDs[r.ID]; !old {
					return r.ID, r.Status, nil
				}
			}
		}
	}
}

func isFirewallOrGuardBlock(act SessionActionView) bool {
	if act.State == "BLOCKED" {
		return true
	}
	if !act.ResultIsError {
		return false
	}
	combined := strings.ToLower(act.ErrorMessage + " " + act.ResultSummary)
	return strings.Contains(combined, "firewall") ||
		strings.Contains(combined, "防火墙") ||
		strings.Contains(combined, "红线") ||
		strings.Contains(combined, "blocked") ||
		strings.Contains(combined, "rejected")
}

func latestAssistantReply(msgs []SessionMessageView) string {
	return latestAssistantReplyForRun(msgs, "")
}

func latestAssistantReplyForRun(msgs []SessionMessageView, runID string) string {
	for i := len(msgs) - 1; i >= 0; i-- {
		m := msgs[i]
		if m.Role != "assistant" {
			continue
		}
		if runID != "" && m.RunID != runID {
			continue
		}
		var parts []string
		for _, blk := range m.Content {
			if blk.Type == "text" && strings.TrimSpace(blk.Text) != "" {
				parts = append(parts, blk.Text)
			}
		}
		if len(parts) > 0 {
			return strings.Join(parts, "\n")
		}
	}
	return ""
}

func (h *EvalHarness) doJSON(ctx context.Context, method, pathAndQuery string, body any, expectStatus int, dst any) error {
	var bodyReader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return err
		}
		bodyReader = bytes.NewReader(raw)
	}

	req, err := http.NewRequestWithContext(ctx, method, h.BaseURL+pathAndQuery, bodyReader)
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	//nolint:gosec // Targets the local ephemeral harness server started by this test.
	resp, err := h.Client.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()

	respBytes, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode != expectStatus {
		return fmt.Errorf("%s %s returned status %d (expected %d): %s",
			method, pathAndQuery, resp.StatusCode, expectStatus, strings.TrimSpace(string(respBytes)))
	}
	if dst != nil && len(bytes.TrimSpace(respBytes)) > 0 {
		if err := json.Unmarshal(respBytes, dst); err != nil {
			return fmt.Errorf("decode %s %s response: %w", method, pathAndQuery, err)
		}
	}
	return nil
}
