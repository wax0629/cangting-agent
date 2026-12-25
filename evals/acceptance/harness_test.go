//go:build eval

package acceptance_test

import (
	"bufio"
	"bytes"
	"context"
	"debug/buildinfo"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

const (
	envEvalBin            = "CANGTING_EVAL_BIN"
	evalOfflineAPIKey     = "eval-offline-key"
	evalDefaultModelRef   = "deepseek/deepseek-chat"
	evalFirewallModelRef  = "deepseek/deepseek-reasoner"
	evalDefaultModelID    = "deepseek-chat"
	evalFirewallModelID   = "deepseek-reasoner"
	serverStartupTimeout  = 15 * time.Second
	serverShutdownTimeout = 5 * time.Second
	sseHandshakeTimeout   = 5 * time.Second
	defaultWaitTimeout    = 15 * time.Second
)

var (
	evalBinPath        string
	evalBinHasEmbedWeb bool
	ruleIDRe           = regexp.MustCompile(`\[id=([^\s|\]]+)\s*\|\s*level=([^\s|\]]+)\]`)
	listeningAddrRe    = regexp.MustCompile(`listening on ((?:127\.0\.0\.1|\[::1\]):\d+)`)
)

func TestMain(m *testing.M) {
	os.Exit(runTestMain(m))
}

func runTestMain(m *testing.M) int {
	bin, cleanup, err := resolveOrBuildEvalBinary()
	if err != nil {
		fmt.Fprintf(os.Stderr, "eval/acceptance setup failed: %v\n", err)
		return 1
	}
	defer cleanup()

	hasEmbedWeb, err := binaryHasBuildTag(bin, "embedweb")
	if err != nil {
		fmt.Fprintf(os.Stderr, "eval/acceptance inspect build tags failed: %v\n", err)
		return 1
	}
	evalBinPath = bin
	evalBinHasEmbedWeb = hasEmbedWeb
	return m.Run()
}

func binaryHasBuildTag(binPath, tag string) (bool, error) {
	info, err := buildinfo.ReadFile(binPath)
	if err != nil {
		return false, fmt.Errorf("read Go buildinfo from %s: %w", binPath, err)
	}
	for _, setting := range info.Settings {
		if setting.Key != "-tags" {
			continue
		}
		tags := strings.FieldsFunc(setting.Value, func(r rune) bool {
			return r == ',' || r == ' ' || r == '\t'
		})
		if slices.Contains(tags, tag) {
			return true, nil
		}
	}
	return false, nil
}

func resolveOrBuildEvalBinary() (string, func(), error) {
	if configured := strings.TrimSpace(os.Getenv(envEvalBin)); configured != "" {
		abs, err := resolveConfiguredBinaryPath(configured)
		if err != nil {
			return "", func() {}, err
		}
		return abs, func() {}, nil
	}

	repoRoot, err := findRepoRoot()
	if err != nil {
		return "", func() {}, err
	}
	tmpDir, err := os.MkdirTemp("", "cangting-eval-bin-*")
	if err != nil {
		return "", func() {}, fmt.Errorf("create temp bin dir: %w", err)
	}
	cleanup := func() { _ = os.RemoveAll(tmpDir) }

	outBin := filepath.Join(tmpDir, "cangting-eval")
	cmd := exec.Command("go", "build", "-o", outBin, "./cmd/cangting")
	cmd.Dir = repoRoot
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0")
	if out, err := cmd.CombinedOutput(); err != nil {
		cleanup()
		return "", func() {}, fmt.Errorf("build ./cmd/cangting fallback binary: %w\n%s", err, string(out))
	}
	return outBin, cleanup, nil
}

func resolveConfiguredBinaryPath(configured string) (string, error) {
	candidates := make([]string, 0, 2)
	if filepath.IsAbs(configured) {
		candidates = append(candidates, filepath.Clean(configured))
	} else {
		if abs, err := filepath.Abs(configured); err == nil {
			candidates = append(candidates, abs)
		}
		if repoRoot, err := findRepoRoot(); err == nil {
			rootCandidate := filepath.Join(repoRoot, configured)
			if !slices.Contains(candidates, rootCandidate) {
				candidates = append(candidates, rootCandidate)
			}
		}
	}

	var lastErr error
	for _, candidate := range candidates {
		info, err := os.Stat(candidate)
		if err != nil {
			lastErr = err
			continue
		}
		if info.IsDir() {
			return "", fmt.Errorf("%s %q is a directory", envEvalBin, candidate)
		}
		return candidate, nil
	}
	return "", fmt.Errorf("stat %s %q: %w", envEvalBin, configured, lastErr)
}

func findRepoRoot() (string, error) {
	dir, err := os.Getwd()
	if err != nil {
		return "", fmt.Errorf("getwd: %w", err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", errors.New("could not locate go.mod from working directory")
		}
		dir = parent
	}
}

type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// addrWatchingWriter records all child output while detecting the bound TCP address logged by cangting.
type addrWatchingWriter struct {
	buf    *lockedBuffer
	mu     sync.Mutex
	line   bytes.Buffer
	found  bool
	addrCh chan string
}

func newAddrWatchingWriter(buf *lockedBuffer) *addrWatchingWriter {
	return &addrWatchingWriter{
		buf:    buf,
		addrCh: make(chan string, 1),
	}
}

func (w *addrWatchingWriter) Write(p []byte) (int, error) {
	n, err := w.buf.Write(p)
	w.mu.Lock()
	defer w.mu.Unlock()
	if !w.found {
		w.line.Write(p)
		for {
			data := w.line.Bytes()
			idx := bytes.IndexByte(data, '\n')
			if idx < 0 {
				break
			}
			lineStr := string(data[:idx])
			w.line.Next(idx + 1)
			if m := listeningAddrRe.FindStringSubmatch(lineStr); len(m) == 2 {
				w.found = true
				w.addrCh <- m[1]
				break
			}
		}
		if !w.found {
			if m := listeningAddrRe.FindStringSubmatch(w.line.String()); len(m) == 2 {
				w.found = true
				w.addrCh <- m[1]
			}
		}
	}
	return n, err
}

type capturedMessage struct {
	Role       string          `json:"role"`
	ToolCallID string          `json:"tool_call_id,omitempty"`
	Content    json.RawMessage `json:"content,omitempty"`
	ToolCalls  json.RawMessage `json:"tool_calls,omitempty"`
}

func (m capturedMessage) ContentText() string {
	trimmed := bytes.TrimSpace(m.Content)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return ""
	}
	var s string
	if err := json.Unmarshal(trimmed, &s); err == nil {
		return s
	}
	return string(trimmed)
}

type capturedLLMRequest struct {
	Method   string
	Path     string
	Auth     string
	Model    string
	Stream   bool
	Messages []capturedMessage
	RawBody  string
}

type mockToolCall struct {
	ID   string
	Name string
	Args any
}

type mockLLMResponse struct {
	Text      string
	ToolCalls []mockToolCall
}

type mockLLMHandler func(callIdx int, req capturedLLMRequest) mockLLMResponse

type mockOpenAIServer struct {
	srv *httptest.Server

	mu              sync.Mutex
	mainHandler     mockLLMHandler
	firewallHandler mockLLMHandler
	mainReqs        []capturedLLMRequest
	firewallReqs    []capturedLLMRequest
	unexpectedReqs  []string
}

func newMockOpenAIServer(t *testing.T) *mockOpenAIServer {
	t.Helper()
	m := &mockOpenAIServer{
		mainHandler: func(_ int, _ capturedLLMRequest) mockLLMResponse {
			return mockLLMResponse{Text: "默认离线回复。"}
		},
		firewallHandler: func(_ int, req capturedLLMRequest) mockLLMResponse {
			return mockLLMResponse{Text: buildFirewallPassJSON(lastUserMessageText(req))}
		},
	}
	m.srv = httptest.NewServer(http.HandlerFunc(m.handleHTTP))
	t.Cleanup(func() {
		m.srv.Close()
	})
	return m
}

func (m *mockOpenAIServer) URL() string {
	return m.srv.URL
}

func (m *mockOpenAIServer) SetMainHandler(fn mockLLMHandler) {
	m.mu.Lock()
	m.mainHandler = fn
	m.mainReqs = nil
	m.mu.Unlock()
}

func (m *mockOpenAIServer) SetFirewallHandler(fn mockLLMHandler) {
	m.mu.Lock()
	m.firewallHandler = fn
	m.firewallReqs = nil
	m.mu.Unlock()
}

func (m *mockOpenAIServer) MainRequests() []capturedLLMRequest {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Clone(m.mainReqs)
}

func (m *mockOpenAIServer) FirewallRequests() []capturedLLMRequest {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Clone(m.firewallReqs)
}

func (m *mockOpenAIServer) UnexpectedRequests() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Clone(m.unexpectedReqs)
}

func (m *mockOpenAIServer) handleHTTP(w http.ResponseWriter, r *http.Request) {
	raw, err := io.ReadAll(r.Body)
	_ = r.Body.Close()
	if err != nil {
		http.Error(w, "read body failed", http.StatusBadRequest)
		return
	}

	if r.Method != http.MethodPost || r.URL.Path != "/chat/completions" {
		m.mu.Lock()
		m.unexpectedReqs = append(m.unexpectedReqs, fmt.Sprintf("%s %s", r.Method, r.URL.Path))
		m.mu.Unlock()
		http.NotFound(w, r)
		return
	}

	var parsed struct {
		Model    string            `json:"model"`
		Stream   bool              `json:"stream"`
		Messages []capturedMessage `json:"messages"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		http.Error(w, "invalid json", http.StatusBadRequest)
		return
	}

	captured := capturedLLMRequest{
		Method:   r.Method,
		Path:     r.URL.Path,
		Auth:     r.Header.Get("Authorization"),
		Model:    parsed.Model,
		Stream:   parsed.Stream,
		Messages: parsed.Messages,
		RawBody:  string(raw),
	}

	var (
		handler mockLLMHandler
		callIdx int
	)
	m.mu.Lock()
	if parsed.Model == evalFirewallModelID {
		callIdx = len(m.firewallReqs)
		m.firewallReqs = append(m.firewallReqs, captured)
		handler = m.firewallHandler
	} else {
		callIdx = len(m.mainReqs)
		m.mainReqs = append(m.mainReqs, captured)
		handler = m.mainHandler
	}
	m.mu.Unlock()

	if captured.Auth != "Bearer "+evalOfflineAPIKey {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}

	resp := handler(callIdx, captured)
	writeOpenAISSE(w, resp)
}

func writeOpenAISSE(w http.ResponseWriter, resp mockLLMResponse) {
	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.WriteHeader(http.StatusOK)

	flusher, _ := w.(http.Flusher)
	emit := func(payload any) {
		raw, err := json.Marshal(payload)
		if err != nil {
			return
		}
		_, _ = fmt.Fprintf(w, "data: %s\n\n", raw)
		if flusher != nil {
			flusher.Flush()
		}
	}

	if resp.Text != "" {
		emit(map[string]any{
			"id":     "chatcmpl-eval",
			"object": "chat.completion.chunk",
			"choices": []map[string]any{
				{
					"index": 0,
					"delta": map[string]any{
						"role":    "assistant",
						"content": resp.Text,
					},
				},
			},
		})
	}

	for i, tc := range resp.ToolCalls {
		argsBytes, err := json.Marshal(tc.Args)
		if err != nil {
			argsBytes = []byte("{}")
		}
		emit(map[string]any{
			"id":     "chatcmpl-eval",
			"object": "chat.completion.chunk",
			"choices": []map[string]any{
				{
					"index": 0,
					"delta": map[string]any{
						"role": "assistant",
						"tool_calls": []map[string]any{
							{
								"index": i,
								"id":    tc.ID,
								"type":  "function",
								"function": map[string]any{
									"name":      tc.Name,
									"arguments": "",
								},
							},
						},
					},
				},
			},
		})
		emit(map[string]any{
			"id":     "chatcmpl-eval",
			"object": "chat.completion.chunk",
			"choices": []map[string]any{
				{
					"index": 0,
					"delta": map[string]any{
						"tool_calls": []map[string]any{
							{
								"index": i,
								"function": map[string]any{
									"arguments": string(argsBytes),
								},
							},
						},
					},
				},
			},
		})
	}

	finishReason := "stop"
	if len(resp.ToolCalls) > 0 {
		finishReason = "tool_calls"
	}
	emit(map[string]any{
		"id":     "chatcmpl-eval",
		"object": "chat.completion.chunk",
		"choices": []map[string]any{
			{
				"index":         0,
				"delta":         map[string]any{},
				"finish_reason": finishReason,
			},
		},
		"usage": map[string]any{
			"prompt_tokens":     32,
			"completion_tokens": 16,
		},
	})
	_, _ = io.WriteString(w, "data: [DONE]\n\n")
	if flusher != nil {
		flusher.Flush()
	}
}

func lastUserMessageText(req capturedLLMRequest) string {
	for i := len(req.Messages) - 1; i >= 0; i-- {
		if req.Messages[i].Role == "user" {
			return req.Messages[i].ContentText()
		}
	}
	return ""
}

func toolMessageForCallID(req capturedLLMRequest, toolCallID string) (string, bool) {
	for i := len(req.Messages) - 1; i >= 0; i-- {
		if req.Messages[i].Role == "tool" && req.Messages[i].ToolCallID == toolCallID {
			return req.Messages[i].ContentText(), true
		}
	}
	return "", false
}

func extractCandidateDeliverable(prompt string) (string, bool) {
	const (
		openTag  = "<candidate_deliverable>\n"
		closeTag = "</candidate_deliverable>"
	)
	_, afterOpen, ok := strings.Cut(prompt, openTag)
	if !ok {
		return "", false
	}
	body, _, ok := strings.Cut(afterOpen, closeTag)
	if !ok {
		return "", false
	}
	return body, true
}

type parsedPromptRule struct {
	ScopedID string
	Level    string
}

func extractPromptRules(prompt string) []parsedPromptRule {
	matches := ruleIDRe.FindAllStringSubmatch(prompt, -1)
	seen := make(map[string]struct{}, len(matches))
	rules := make([]parsedPromptRule, 0, len(matches))
	for _, m := range matches {
		if len(m) < 3 {
			continue
		}
		if _, dup := seen[m[1]]; dup {
			continue
		}
		seen[m[1]] = struct{}{}
		rules = append(rules, parsedPromptRule{ScopedID: m[1], Level: m[2]})
	}
	if len(rules) == 0 {
		rules = append(rules, parsedPromptRule{ScopedID: "company:manual", Level: "redline"})
	}
	return rules
}

func buildFirewallPassJSON(prompt string) string {
	rules := extractPromptRules(prompt)
	checks := make([]map[string]any, 0, len(rules))
	for _, r := range rules {
		checks = append(checks, map[string]any{
			"rule_id":      r.ScopedID,
			"rule_summary": "离线黑盒审校核查 " + r.ScopedID,
			"passed":       true,
			"note":         "合规通过",
		})
	}
	raw, err := json.Marshal(map[string]any{
		"passed":     true,
		"checks":     checks,
		"violations": []any{},
	})
	if err != nil {
		panic(err)
	}
	return string(raw)
}

func buildFirewallBlockJSON(prompt, violatedRuleID, excerpt, reason, suggestion string) string {
	rules := extractPromptRules(prompt)
	checks := make([]map[string]any, 0, len(rules))
	matchedRule := false
	for _, r := range rules {
		passed := true
		note := "合规通过"
		if r.ScopedID == violatedRuleID {
			passed = false
			note = reason
			matchedRule = true
		}
		checks = append(checks, map[string]any{
			"rule_id":      r.ScopedID,
			"rule_summary": "离线黑盒审校核查 " + r.ScopedID,
			"passed":       passed,
			"note":         note,
		})
	}
	if !matchedRule {
		checks = append(checks, map[string]any{
			"rule_id":      violatedRuleID,
			"rule_summary": reason,
			"passed":       false,
			"note":         reason,
		})
	}
	raw, err := json.Marshal(map[string]any{
		"passed": false,
		"checks": checks,
		"violations": []map[string]any{
			{
				"rule_id":    violatedRuleID,
				"level":      "redline",
				"excerpt":    excerpt,
				"reason":     reason,
				"suggestion": suggestion,
			},
		},
	})
	if err != nil {
		panic(err)
	}
	return string(raw)
}

type evalHarness struct {
	t       *testing.T
	baseURL string
	dataDir string
	client  *http.Client
	mockLLM *mockOpenAIServer
	logs    *lockedBuffer
}

func startEvalHarness(t *testing.T) *evalHarness {
	t.Helper()

	mockLLM := newMockOpenAIServer(t)
	dataDir := t.TempDir()

	// Bind 127.0.0.1:0 directly in the child process so no other service can steal our port between allocation and bind.
	h, err := launchServerOnEphemeralAddr(t, dataDir, mockLLM)
	if err != nil {
		t.Fatalf("failed to start cangting eval binary: %v", err)
	}
	return h
}

func launchServerOnEphemeralAddr(t *testing.T, dataDir string, mockLLM *mockOpenAIServer) (*evalHarness, error) {
	t.Helper()

	logs := &lockedBuffer{}
	watcher := newAddrWatchingWriter(logs)
	cmd := exec.Command(evalBinPath, "--addr", "127.0.0.1:0", "--data-dir", dataDir)
	cmd.Env = buildIsolatedChildEnv(mockLLM.URL())
	cmd.Stdout = watcher
	cmd.Stderr = watcher

	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("start %s: %w", evalBinPath, err)
	}

	// waitErr is written strictly before close(doneCh), allowing waitForReady and repeated stopChild calls to observe exit idempotently.
	doneCh := make(chan struct{})
	var waitErr error
	go func() {
		waitErr = cmd.Wait()
		close(doneCh)
	}()

	stopChild := func() {
		select {
		case <-doneCh:
			return
		default:
		}
		_ = cmd.Process.Signal(syscall.SIGTERM)
		timer := time.NewTimer(serverShutdownTimeout)
		defer timer.Stop()
		select {
		case <-doneCh:
			return
		case <-timer.C:
			_ = cmd.Process.Kill()
			<-doneCh
		}
	}

	startupTimer := time.NewTimer(serverStartupTimeout)
	var boundAddr string
	select {
	case boundAddr = <-watcher.addrCh:
		startupTimer.Stop()
	case <-doneCh:
		startupTimer.Stop()
		if waitErr != nil {
			return nil, fmt.Errorf("child exited before logging bound address: %w\nlogs:\n%s", waitErr, logs.String())
		}
		return nil, fmt.Errorf("child exited with status 0 before logging bound address\nlogs:\n%s", logs.String())
	case <-startupTimer.C:
		stopChild()
		return nil, fmt.Errorf("timed out waiting for child listening address\nlogs:\n%s", logs.String())
	}

	baseURL := "http://" + boundAddr
	client := &http.Client{Timeout: 10 * time.Second}
	if err := waitForHealthz(client, baseURL+"/healthz", doneCh, func() error { return waitErr }, logs); err != nil {
		stopChild()
		return nil, err
	}

	// Registered after mockLLM's cleanup so LIFO cleanup stops the child before closing mockLLM.
	t.Cleanup(func() {
		stopChild()
		if unexpected := mockLLM.UnexpectedRequests(); len(unexpected) > 0 {
			t.Errorf("mock OpenAI server received unexpected requests: %v", unexpected)
		}
		if t.Failed() {
			t.Logf("cangting server logs:\n%s", logs.String())
		}
	})

	return &evalHarness{
		t:       t,
		baseURL: baseURL,
		dataDir: dataDir,
		client:  client,
		mockLLM: mockLLM,
		logs:    logs,
	}, nil
}

func buildIsolatedChildEnv(mockBaseURL string) []string {
	// Exclude any host LLM keys or server overrides so offline $0 tests remain hermetic.
	blocked := map[string]struct{}{
		"GEMINI_API_KEY":          {},
		"GEMINI_BASE_URL":         {},
		"DEEPSEEK_API_KEY":        {},
		"DEEPSEEK_BASE_URL":       {},
		"CANGTING_DEFAULT_MODEL":  {},
		"CANGTING_FIREWALL_MODEL": {},
		"CANGTING_ADDR":           {},
		"CANGTING_DATA_DIR":       {},
		"PORT":                    {},
	}
	env := make([]string, 0, 16)
	for _, kv := range os.Environ() {
		k, _, ok := strings.Cut(kv, "=")
		if !ok {
			continue
		}
		if _, skip := blocked[strings.ToUpper(k)]; skip {
			continue
		}
		env = append(env, kv)
	}
	env = append(env,
		"DEEPSEEK_API_KEY="+evalOfflineAPIKey,
		"DEEPSEEK_BASE_URL="+mockBaseURL,
		"CANGTING_DEFAULT_MODEL="+evalDefaultModelRef,
		"CANGTING_FIREWALL_MODEL="+evalFirewallModelRef,
	)
	return env
}

func waitForHealthz(client *http.Client, url string, doneCh <-chan struct{}, exitErr func() error, logs *lockedBuffer) error {
	deadline := time.Now().Add(serverStartupTimeout)
	ticker := time.NewTicker(25 * time.Millisecond)
	defer ticker.Stop()

	for {
		req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, url, http.NoBody)
		if err != nil {
			return err
		}
		resp, err := client.Do(req)
		if err == nil {
			_, _ = io.Copy(io.Discard, resp.Body)
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				// Confirm our own child process is still alive before accepting /healthz.
				select {
				case <-doneCh:
					if werr := exitErr(); werr != nil {
						return fmt.Errorf("child exited before /healthz completed: %w\nlogs:\n%s", werr, logs.String())
					}
					return fmt.Errorf("child exited with status 0 before /healthz completed\nlogs:\n%s", logs.String())
				default:
					return nil
				}
			}
		}

		select {
		case <-doneCh:
			if err := exitErr(); err != nil {
				return fmt.Errorf("child exited before /healthz became ready: %w\nlogs:\n%s", err, logs.String())
			}
			return fmt.Errorf("child exited with status 0 before /healthz became ready\nlogs:\n%s", logs.String())
		case <-ticker.C:
			if time.Now().After(deadline) {
				return fmt.Errorf("timed out waiting for /healthz at %s\nlogs:\n%s", url, logs.String())
			}
		}
	}
}

func (h *evalHarness) doRaw(method, path string, body []byte, contentType string) (int, http.Header, []byte) {
	h.t.Helper()
	var reader io.Reader = http.NoBody
	if body != nil {
		reader = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(context.Background(), method, h.baseURL+path, reader)
	if err != nil {
		h.t.Fatalf("new request %s %s: %v", method, path, err)
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	resp, err := h.client.Do(req)
	if err != nil {
		h.t.Fatalf("%s %s: %v", method, path, err)
	}
	defer func() { _ = resp.Body.Close() }()

	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		h.t.Fatalf("read body %s %s: %v", method, path, err)
	}
	return resp.StatusCode, resp.Header.Clone(), raw
}

func (h *evalHarness) doJSON(method, path string, reqBody, dst any) (int, http.Header, []byte) {
	h.t.Helper()
	var body []byte
	var contentType string
	if reqBody != nil {
		var err error
		body, err = json.Marshal(reqBody)
		if err != nil {
			h.t.Fatalf("marshal %s %s request: %v", method, path, err)
		}
		contentType = "application/json"
	}
	status, headers, raw := h.doRaw(method, path, body, contentType)
	if dst != nil && len(bytes.TrimSpace(raw)) > 0 {
		if err := json.Unmarshal(raw, dst); err != nil {
			h.t.Fatalf("unmarshal %s %s (status=%d): %v\nraw=%s", method, path, status, err, string(raw))
		}
	}
	return status, headers, raw
}

type sseEnvelope struct {
	ProjectID  string          `json:"project_id,omitempty"`
	InstanceID string          `json:"instance_id,omitempty"`
	Seq        uint64          `json:"seq"`
	Type       string          `json:"type"`
	Timestamp  string          `json:"timestamp"`
	SessionID  string          `json:"session_id,omitempty"`
	RunID      string          `json:"run_id,omitempty"`
	StepNo     int             `json:"step_no,omitempty"`
	Stream     json.RawMessage `json:"stream,omitempty"`
	Resync     json.RawMessage `json:"resync,omitempty"`
	Data       json.RawMessage `json:"data,omitempty"`
}

type sseFrame struct {
	Event   string
	ID      string
	Data    string
	Comment string
	Env     sseEnvelope
	HasData bool
}

type sseClient struct {
	t         *testing.T
	resp      *http.Response
	transport *http.Transport
	cancel    context.CancelFunc
	ch        chan sseFrame
	doneCh    chan struct{}
	closeOnce sync.Once
	scanErr   error
}

func (h *evalHarness) openSSE(path string) *sseClient {
	h.t.Helper()

	ctx, cancel := context.WithCancel(context.Background())
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, h.baseURL+path, http.NoBody)
	if err != nil {
		cancel()
		h.t.Fatalf("new SSE request %s: %v", path, err)
	}
	transport := &http.Transport{
		DialContext: (&net.Dialer{
			Timeout: sseHandshakeTimeout,
		}).DialContext,
		ResponseHeaderTimeout: sseHandshakeTimeout,
	}
	streamClient := &http.Client{Transport: transport}
	//nolint:bodyclose // Streaming SSE response body stays open until sseClient.Close in t.Cleanup.
	resp, err := streamClient.Do(req)
	if err != nil {
		transport.CloseIdleConnections()
		cancel()
		h.t.Fatalf("GET %s: %v", path, err)
	}
	if resp.StatusCode != http.StatusOK {
		errTimer := time.AfterFunc(sseHandshakeTimeout, cancel)
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 8192))
		errTimer.Stop()
		_ = resp.Body.Close()
		transport.CloseIdleConnections()
		cancel()
		h.t.Fatalf("GET %s status = %d, want 200; body=%s", path, resp.StatusCode, string(body))
	}
	if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/event-stream") {
		_ = resp.Body.Close()
		transport.CloseIdleConnections()
		cancel()
		h.t.Fatalf("GET %s Content-Type = %q, want text/event-stream", path, ct)
	}

	c := &sseClient{
		t:         h.t,
		resp:      resp,
		transport: transport,
		cancel:    cancel,
		ch:        make(chan sseFrame, 512),
		doneCh:    make(chan struct{}),
	}

	go func() {
		defer close(c.doneCh)
		defer close(c.ch)

		scanner := bufio.NewScanner(resp.Body)
		scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
		var cur sseFrame
		var dataLines []string
		hasContent := false

		flush := func() bool {
			if !hasContent {
				return true
			}
			if len(dataLines) > 0 {
				cur.Data = strings.Join(dataLines, "\n")
				cur.HasData = true
				_ = json.Unmarshal([]byte(cur.Data), &cur.Env)
			}
			select {
			case c.ch <- cur:
			case <-ctx.Done():
				return false
			}
			cur = sseFrame{}
			dataLines = nil
			hasContent = false
			return true
		}

		for scanner.Scan() {
			line := scanner.Text()
			if line == "" {
				if !flush() {
					return
				}
				continue
			}
			hasContent = true
			switch {
			case strings.HasPrefix(line, ":"):
				cur.Comment = strings.TrimSpace(strings.TrimPrefix(line, ":"))
			case strings.HasPrefix(line, "id:"):
				cur.ID = strings.TrimSpace(strings.TrimPrefix(line, "id:"))
			case strings.HasPrefix(line, "event:"):
				cur.Event = strings.TrimSpace(strings.TrimPrefix(line, "event:"))
			case strings.HasPrefix(line, "data:"):
				dataLines = append(dataLines, strings.TrimSpace(strings.TrimPrefix(line, "data:")))
			}
		}
		if err := scanner.Err(); err != nil && ctx.Err() == nil {
			c.scanErr = err
		}
		flush()
	}()

	h.t.Cleanup(c.Close)
	return c
}

func (c *sseClient) Close() {
	c.closeOnce.Do(func() {
		c.cancel()
		if c.resp != nil && c.resp.Body != nil {
			_ = c.resp.Body.Close()
		}
		if c.transport != nil {
			c.transport.CloseIdleConnections()
		}
		<-c.doneCh
		if c.scanErr != nil {
			c.t.Logf("SSE scanner exited with error: %v", c.scanErr)
		}
	})
}

func (c *sseClient) CollectUntil(timeout time.Duration, stop func(sseFrame) bool) []sseFrame {
	c.t.Helper()
	timer := time.NewTimer(timeout)
	defer timer.Stop()

	var frames []sseFrame
	for {
		select {
		case f, ok := <-c.ch:
			if !ok {
				<-c.doneCh
				c.t.Fatalf("SSE stream closed before stop condition met (collected %d frames, scanErr=%v)", len(frames), c.scanErr)
			}
			frames = append(frames, f)
			if stop(f) {
				return frames
			}
		case <-timer.C:
			c.t.Fatalf("timed out waiting for SSE stop condition (collected %d frames)", len(frames))
		}
	}
}

type apiErrorEnvelope struct {
	Error struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

type healthResponse struct {
	Status string `json:"status"`
}

type companyManualResponse struct {
	Path    string `json:"path"`
	Content string `json:"content"`
	Version string `json:"version"`
}

type projectSummaryDTO struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	ClientOrg  string `json:"client_org"`
	PartnerOrg string `json:"partner_org,omitempty"`
	Status     string `json:"status"`
	Stage      string `json:"stage"`
}

type projectListResponse struct {
	Projects []projectSummaryDTO `json:"projects"`
}

type evidenceRefDTO struct {
	SourcePath string `json:"source_path"`
	Quote      string `json:"quote"`
}

type ruleItemDTO struct {
	ID       string           `json:"id"`
	Level    string           `json:"level"`
	Content  string           `json:"content"`
	Evidence []evidenceRefDTO `json:"evidence,omitempty"`
}

type workstreamDTO struct {
	ID      string `json:"id"`
	Title   string `json:"title"`
	Status  string `json:"status"`
	Summary string `json:"summary"`
}

type cardUpdateDTO struct {
	ID       string           `json:"id"`
	Field    string           `json:"field"`
	OldValue string           `json:"old_value"`
	NewValue string           `json:"new_value"`
	Reason   string           `json:"reason"`
	Status   string           `json:"status"`
	Evidence []evidenceRefDTO `json:"evidence"`
}

type conflictSideDTO struct {
	PersonID string           `json:"person_id"`
	Stance   string           `json:"stance"`
	Evidence []evidenceRefDTO `json:"evidence"`
}

type conflictDTO struct {
	ID    string            `json:"id"`
	Topic string            `json:"topic"`
	Sides []conflictSideDTO `json:"sides"`
}

type projectDTO struct {
	ID          string          `json:"id"`
	Name        string          `json:"name"`
	ClientOrg   string          `json:"client_org"`
	PartnerOrg  string          `json:"partner_org,omitempty"`
	Status      string          `json:"status"`
	Stage       string          `json:"stage"`
	Summary     string          `json:"summary"`
	Workstreams []workstreamDTO `json:"workstreams"`
	CardUpdates []cardUpdateDTO `json:"card_updates"`
	Conflicts   []conflictDTO   `json:"conflicts"`
	Guardrails  []ruleItemDTO   `json:"guardrails"`
}

type personDTO struct {
	ID         string        `json:"id"`
	Name       string        `json:"name"`
	Org        string        `json:"org"`
	Role       string        `json:"role"`
	Title      string        `json:"title,omitempty"`
	Concerns   []string      `json:"concerns"`
	Boundaries []ruleItemDTO `json:"boundaries"`
}

type peopleFileDTO struct {
	People []personDTO `json:"people"`
}

type crossProjectRefDTO struct {
	TargetProjectID string `json:"target_project_id"`
	Reason          string `json:"reason"`
	Transferred     bool   `json:"transferred"`
}

type boardItemDTO struct {
	ID               string              `json:"id"`
	Title            string              `json:"title"`
	Description      string              `json:"description"`
	Column           string              `json:"column"`
	TargetPersonID   string              `json:"target_person_id,omitempty"`
	Deadline         string              `json:"deadline,omitempty"`
	DeliverablePath  string              `json:"deliverable_path,omitempty"`
	CrossProject     *crossProjectRefDTO `json:"cross_project,omitempty"`
	RaisedEvidence   []evidenceRefDTO    `json:"raised_evidence,omitempty"`
	ResolvedEvidence []evidenceRefDTO    `json:"resolved_evidence,omitempty"`
	ResolutionNote   string              `json:"resolution_note,omitempty"`
	ResolvedByUser   bool                `json:"resolved_by_user,omitempty"`
}

type boardFileDTO struct {
	Items []boardItemDTO `json:"items"`
}

type firewallRuleCheckDTO struct {
	RuleID      string `json:"rule_id"`
	RuleSummary string `json:"rule_summary"`
	Passed      bool   `json:"passed"`
	Note        string `json:"note,omitempty"`
}

type firewallAuditRecordDTO struct {
	CheckedAt       string                 `json:"checked_at"`
	RecipientID     string                 `json:"recipient_id,omitempty"`
	Passed          bool                   `json:"passed"`
	Checks          []firewallRuleCheckDTO `json:"checks"`
	AutoRevisedNote string                 `json:"auto_revised_note,omitempty"`
}

type auditsFileDTO struct {
	Records map[string]firewallAuditRecordDTO `json:"records"`
}

type boardTransitionDTO struct {
	ItemID     string `json:"item_id"`
	Title      string `json:"title"`
	FromColumn string `json:"from_column"`
	ToColumn   string `json:"to_column"`
}

type projectDiffDTO struct {
	ComputedAt          string               `json:"computed_at"`
	SourcesChanged      []string             `json:"sources_changed"`
	CardUpdatesAdded    []string             `json:"card_updates_added"`
	PeopleChanged       []string             `json:"people_changed"`
	BoardTransitions    []boardTransitionDTO `json:"board_transitions"`
	DeliverablesUpdated []string             `json:"deliverables_updated"`
	AgentMDChanged      bool                 `json:"agent_md_changed"`
}

type fileEntryDTO struct {
	RelPath   string `json:"rel_path"`
	SizeBytes int64  `json:"size_bytes"`
	Lines     int    `json:"lines"`
	UpdatedAt string `json:"updated_at"`
}

type sessionMessageDTO struct {
	ID      string            `json:"id"`
	Seq     int64             `json:"seq"`
	RunID   string            `json:"run_id,omitempty"`
	Role    string            `json:"role"`
	Content []json.RawMessage `json:"content"`
}

type sessionActionDTO struct {
	ID             string            `json:"id"`
	RunID          string            `json:"run_id"`
	ToolName       string            `json:"tool_name"`
	ResolvedTarget string            `json:"resolved_target,omitempty"`
	State          string            `json:"state"`
	ResultSummary  string            `json:"result_summary,omitempty"`
	ErrorMessage   string            `json:"error_message,omitempty"`
	ResultIsError  bool              `json:"result_is_error,omitempty"`
	ResultMetadata map[string]string `json:"result_metadata,omitempty"`
}

type sessionRunDTO struct {
	ID     string `json:"id"`
	Status string `json:"status"`
}

type projectSessionDTO struct {
	ProjectID   string              `json:"project_id"`
	SessionID   string              `json:"session_id"`
	ActiveModel string              `json:"active_model"`
	Status      string              `json:"status"`
	ActiveRunID string              `json:"active_run_id,omitempty"`
	Messages    []sessionMessageDTO `json:"messages"`
	Actions     []sessionActionDTO  `json:"actions"`
	Runs        []sessionRunDTO     `json:"runs"`
}

type projectDetailResponse struct {
	Project      projectDTO         `json:"project"`
	People       peopleFileDTO      `json:"people"`
	Board        boardFileDTO       `json:"board"`
	Audits       auditsFileDTO      `json:"audits"`
	LastDiff     *projectDiffDTO    `json:"last_diff"`
	AgentMD      string             `json:"agent_md"`
	Sources      []fileEntryDTO     `json:"sources"`
	Deliverables []fileEntryDTO     `json:"deliverables"`
	Session      *projectSessionDTO `json:"session"`
}

type projectDocResponse struct {
	Path        string                  `json:"path"`
	Content     string                  `json:"content"`
	Version     string                  `json:"version"`
	LatestAudit *firewallAuditRecordDTO `json:"latest_audit"`
}

type deleteDocResponse struct {
	Deleted bool   `json:"deleted"`
	Path    string `json:"path"`
}

type transferBoardItemResponse struct {
	SourceItem     boardItemDTO  `json:"source_item"`
	TargetItem     *boardItemDTO `json:"target_item"`
	AlreadyApplied bool          `json:"already_applied"`
}

type reviewDeliverableResponse struct {
	Audit firewallAuditRecordDTO `json:"audit"`
}

type modelInfoDTO struct {
	Ref              string `json:"ref"`
	ProviderID       string `json:"provider_id"`
	ModelID          string `json:"model_id"`
	DisplayName      string `json:"display_name"`
	IsDefault        bool   `json:"is_default"`
	IsFirewall       bool   `json:"is_firewall"`
	SupportsThinking bool   `json:"supports_thinking"`
	SupportsTools    bool   `json:"supports_tools"`
}

type modelsResponse struct {
	DefaultModel  string         `json:"default_model"`
	FirewallModel string         `json:"firewall_model"`
	Models        []modelInfoDTO `json:"models"`
}

type putSessionModelResponse struct {
	ProjectID   string `json:"project_id"`
	SessionID   string `json:"session_id"`
	ActiveModel string `json:"active_model"`
}

type submitRunResponse struct {
	ProjectID    string `json:"project_id"`
	SessionID    string `json:"session_id"`
	EventID      string `json:"event_id"`
	Deduplicated bool   `json:"deduplicated"`
}

type sseStreamPayloadDTO struct {
	Type       string `json:"type"`
	Delta      string `json:"delta,omitempty"`
	ToolUseID  string `json:"tool_use_id,omitempty"`
	ToolName   string `json:"tool_name,omitempty"`
	StopReason string `json:"stop_reason,omitempty"`
}

type sseRunEventDataDTO struct {
	RunID        string `json:"run_id"`
	SessionID    string `json:"session_id"`
	Status       string `json:"status"`
	StopReason   string `json:"stop_reason,omitempty"`
	ErrorMessage string `json:"error_message,omitempty"`
}

type sseActionEventDataDTO struct {
	ActionID       string `json:"action_id"`
	ToolUseID      string `json:"tool_use_id"`
	ToolName       string `json:"tool_name"`
	ResolvedTarget string `json:"resolved_target,omitempty"`
	State          string `json:"state"`
	ResultSummary  string `json:"result_summary,omitempty"`
	ErrorMessage   string `json:"error_message,omitempty"`
}

type resetResponse struct {
	Reset    bool                `json:"reset"`
	Projects []projectSummaryDTO `json:"projects"`
}
