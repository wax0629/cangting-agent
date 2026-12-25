package server_test

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wax0629/cangting-agent/internal/agent"
	"github.com/wax0629/cangting-agent/internal/guard"
	"github.com/wax0629/cangting-agent/internal/server"
	"github.com/wax0629/cangting-agent/internal/workspace"
	"github.com/wax0629/cangting-agent/internal/workspace/seed"
	"github.com/wax0629/eri/pkg/core"
	"github.com/wax0629/eri/pkg/core/model"
	"github.com/wax0629/eri/pkg/core/store"
)

type agentTestEnv struct {
	*testEnv
	svc *agent.Service
}

type sseFrame struct {
	Event   string
	ID      string
	Data    string
	Comment string
	Env     server.SSEEventEnvelope
	HasData bool
}

type sseReader struct {
	t      *testing.T
	resp   *http.Response
	cancel context.CancelFunc
	ch     chan sseFrame
	errCh  chan error
}

func openSSEStream(t *testing.T, baseURL, reqPath string, headers map[string]string) *sseReader {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, baseURL+reqPath, nil)
	if err != nil {
		cancel()
		t.Fatalf("NewRequest SSE: %v", err)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}

	client := &http.Client{}
	//nolint:bodyclose // Response body stays open for streaming and is closed by sseReader.Close in t.Cleanup.
	resp, err := client.Do(req)
	if err != nil {
		cancel()
		t.Fatalf("GET %s: %v", reqPath, err)
	}
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		cancel()
		t.Fatalf("SSE status = %d, want 200; body=%s", resp.StatusCode, string(body))
	}

	r := &sseReader{
		t:      t,
		resp:   resp,
		cancel: cancel,
		ch:     make(chan sseFrame, 256),
		errCh:  make(chan error, 1),
	}

	go func() {
		defer close(r.ch)
		scanner := bufio.NewScanner(resp.Body)
		scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
		var cur sseFrame
		var dataLines []string
		hasContent := false

		flushFrame := func() {
			if !hasContent {
				return
			}
			if len(dataLines) > 0 {
				cur.Data = strings.Join(dataLines, "\n")
				cur.HasData = true
				_ = json.Unmarshal([]byte(cur.Data), &cur.Env)
			}
			r.ch <- cur
			cur = sseFrame{}
			dataLines = nil
			hasContent = false
		}

		for scanner.Scan() {
			line := scanner.Text()
			if line == "" {
				flushFrame()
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
		flushFrame()
		r.errCh <- scanner.Err()
	}()

	t.Cleanup(func() {
		r.Close()
	})
	return r
}

func (r *sseReader) Close() {
	r.cancel()
	if r.resp != nil && r.resp.Body != nil {
		_ = r.resp.Body.Close()
	}
}

func (r *sseReader) WaitFrame(timeout time.Duration, match func(sseFrame) bool) sseFrame {
	r.t.Helper()
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	for {
		select {
		case frame, ok := <-r.ch:
			if !ok {
				r.t.Fatal("SSE stream closed before matching frame arrived")
			}
			if match(frame) {
				return frame
			}
		case <-timer.C:
			r.t.Fatal("timed out waiting for matching SSE frame")
		}
	}
}

func (r *sseReader) DrainAvailable() []sseFrame {
	var out []sseFrame
	for {
		select {
		case f, ok := <-r.ch:
			if !ok {
				return out
			}
			out = append(out, f)
		default:
			return out
		}
	}
}

type blockingProvider struct {
	name      string
	startedCh chan struct{}
	releaseCh chan struct{}
	once      sync.Once
	calls     atomic.Int32
}

func newBlockingProvider(name string) *blockingProvider {
	return &blockingProvider{
		name:      name,
		startedCh: make(chan struct{}),
		releaseCh: make(chan struct{}),
	}
}

func (p *blockingProvider) Name() string { return p.name }

func (p *blockingProvider) Stream(ctx context.Context, _ *model.GenerateRequest) (<-chan model.StreamEvent, error) {
	p.calls.Add(1)
	p.once.Do(func() { close(p.startedCh) })
	ch := make(chan model.StreamEvent, 4)
	go func() {
		defer close(ch)
		ch <- model.StreamEvent{Type: model.StreamEventTextDelta, Delta: "正在分析中..."}
		select {
		case <-ctx.Done():
			ch <- model.StreamEvent{Type: model.StreamEventError, Error: ctx.Err().Error()}
		case <-p.releaseCh:
			ch <- model.StreamEvent{Type: model.StreamEventDone, StopReason: model.StopReasonStop}
		}
	}()
	return ch, nil
}

type countingProvider struct {
	inner model.Provider
	calls atomic.Int32
}

func (p *countingProvider) Name() string { return p.inner.Name() }

func (p *countingProvider) Stream(ctx context.Context, req *model.GenerateRequest) (<-chan model.StreamEvent, error) {
	p.calls.Add(1)
	return p.inner.Stream(ctx, req)
}

func textReplayTurn(text string) model.ReplayTurn {
	return model.ReplayTurn{
		Events: []model.StreamEvent{
			{Type: model.StreamEventTextDelta, Delta: text},
			{Type: model.StreamEventDone, StopReason: model.StopReasonStop},
		},
	}
}

func toolUseReplayTurn(toolUseID, toolName string, input any) model.ReplayTurn {
	raw, err := json.Marshal(input)
	if err != nil {
		panic(err)
	}
	return model.ReplayTurn{
		Events: []model.StreamEvent{
			{Type: model.StreamEventToolUseStart, ToolUseID: toolUseID, ToolName: toolName},
			{Type: model.StreamEventToolUseDelta, ToolUseID: toolUseID, Delta: string(raw)},
			{Type: model.StreamEventToolUseEnd, ToolUseID: toolUseID, ToolName: toolName, ToolInput: raw},
			{Type: model.StreamEventDone, StopReason: model.StopReasonToolUse},
		},
	}
}

func firewallPassJSON() string {
	checks := []map[string]any{
		{"rule_id": "company:manual", "rule_summary": "公司制度合规核查", "passed": true, "note": "仅确认节后复查时间与到场人员"},
		{"rule_id": "project:gr-no-16w-to-client", "rule_summary": "严禁对业主提16万", "passed": true},
		{"rule_id": "project:gr-no-clean-guarantee", "rule_summary": "严禁口头打包票清障", "passed": true},
		{"rule_id": "project:gr-no-external-archive", "rule_summary": "严禁索要外发整套照片", "passed": true},
		{"rule_id": "project:gr-no-duty-phone-callback", "rule_summary": "严禁通过值班座机联系", "passed": true},
		{"rule_id": "project:gr-no-cross-project-mix", "rule_summary": "严禁混入跨项目内容", "passed": true},
		{"rule_id": "recipient:rule-qiu-no-16w-framework", "rule_summary": "严禁向邱主任提16万与维修框架", "passed": true},
		{"rule_id": "recipient:rule-qiu-no-company-intro", "rule_summary": "严禁附带公司宣传介绍", "passed": true},
		{"rule_id": "recipient:rule-qiu-no-clean-promise", "rule_summary": "严禁承诺清理异物", "passed": true},
		{"rule_id": "recipient:rule-qiu-no-full-archive", "rule_summary": "严禁索要档案外发", "passed": true},
		{"rule_id": "recipient:rule-qiu-no-duty-phone", "rule_summary": "严禁拨打值班座机", "passed": true},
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

func newBoardEditFixture(t *testing.T, dataDir string) (oldText, newText string) {
	t.Helper()
	boardPath := filepath.Join(dataDir, "projects", "CT-26114", "board.json")
	raw, err := os.ReadFile(boardPath)
	if err != nil {
		t.Fatalf("read board.json: %v", err)
	}
	const tailMarker = `      "resolution_note": "已澄清 16 并非水深，同时核实邱主任从未听过 16 万，对业主绝口不提该金额。"
    }
  ]
}`
	if !strings.Contains(string(raw), tailMarker) {
		t.Fatalf("expected board.json tail marker not found")
	}
	addition := `      "resolution_note": "已澄清 16 并非水深，同时核实邱主任从未听过 16 万，对业主绝口不提该金额。"
    },
    {
      "id": "bi-qiu-post-holiday-roster",
      "title": "向邱主任确认节后复查到场人员名单",
      "description": "按邱主任要求在周四交接班短会前同步拟到场人员与局部图纸需求。",
      "column": "todo",
      "target_person_id": "person-qiu",
      "deliverable_path": "deliverables/person-qiu/节后复查到场确认.md",
      "raised_evidence": [
        {
          "source_path": "sources/2026-12-22_1709_微信-邱主任.md",
          "quote": "周四我们交接班碰一下，你不用专门跑过来"
        }
      ],
      "resolved_evidence": []
    }
  ]
}`
	return tailMarker, addition
}

func newAgentTestEnv(t *testing.T, agentCfg agent.Config, srvOpts ...func(*server.Config)) *agentTestEnv {
	t.Helper()
	dir := t.TempDir()
	if _, err := seed.EnsureInitialized(dir); err != nil {
		t.Fatalf("seed.EnsureInitialized: %v", err)
	}
	mgr, err := workspace.New(dir)
	if err != nil {
		t.Fatalf("workspace.New: %v", err)
	}
	fixedNow := time.Date(2026, 12, 25, 16, 30, 0, 0, time.UTC)

	agentCfg.Workspace = mgr
	agentCfg.DataDir = mgr.DataDir()
	if agentCfg.Clock == nil {
		agentCfg.Clock = func() time.Time { return fixedNow }
	}
	if agentCfg.PollInterval == 0 {
		agentCfg.PollInterval = 10 * time.Millisecond
	}

	ctx := context.Background()
	svc, err := agent.NewService(ctx, agentCfg)
	if err != nil {
		t.Fatalf("agent.NewService: %v", err)
	}
	if err := svc.Start(ctx); err != nil {
		_ = svc.Close()
		t.Fatalf("svc.Start: %v", err)
	}

	srvCfg := server.Config{
		Workspace: mgr,
		Reviewer:  svc.Reviewer(),
		Agent:     server.NewAgentAdapter(svc),
		Now:       func() time.Time { return fixedNow },
	}
	for _, opt := range srvOpts {
		opt(&srvCfg)
	}
	srv, err := server.New(srvCfg)
	if err != nil {
		_ = svc.Close()
		t.Fatalf("server.New: %v", err)
	}
	ts := httptest.NewServer(srv)
	t.Cleanup(func() {
		srv.Close()
		ts.Close()
		_ = svc.Close()
	})

	return &agentTestEnv{
		testEnv: &testEnv{
			t:      t,
			mgr:    mgr,
			srv:    srv,
			httpTS: ts,
		},
		svc: svc,
	}
}

func TestAgentEndToEndSSEToolLoopAndBundleConsistency(t *testing.T) {
	dir := t.TempDir()
	if _, err := seed.EnsureInitialized(dir); err != nil {
		t.Fatalf("seed.EnsureInitialized: %v", err)
	}
	oldTail, newTail := newBoardEditFixture(t, dir)

	const deliverableRel = "projects/CT-26114/deliverables/person-qiu/节后复查到场确认.md"
	const deliverableProjectRel = "deliverables/person-qiu/节后复查到场确认.md"
	const deliverableBody = "# 节后复查到场确认\n\n邱主任您好，以下为拟到场工程师名单及局部图纸清单，请查阅确认。\n"

	mainReplay := model.NewReplayProvider([]model.ReplayTurn{
		toolUseReplayTurn("tc_read_1", "read", map[string]any{"path": "projects/CT-26114/board.json"}),
		toolUseReplayTurn("tc_edit_1", "edit", map[string]any{
			"path":     "projects/CT-26114/board.json",
			"old_text": oldTail,
			"new_text": newTail,
		}),
		toolUseReplayTurn("tc_write_1", "write", map[string]any{
			"path":    deliverableRel,
			"content": deliverableBody,
		}),
		textReplayTurn("已同步看板并起草给邱主任的节后复查到场确认草稿。"),
	}, model.WithReplayName("gemini"))

	fwReplay := model.NewReplayProvider([]model.ReplayTurn{
		textReplayTurn(firewallPassJSON()),
	}, model.WithReplayName("firewall"))

	env := newAgentTestEnv(t, agent.Config{
		DisableEnv:       true,
		DefaultModel:     agent.DefaultGeminiModelRef,
		FirewallModel:    agent.ProviderIDGemini + "/" + agent.ModelIDGeminiHelium,
		Providers:        map[string]model.Provider{agent.ProviderIDGemini: mainReplay},
		FirewallProvider: fwReplay,
	})

	stream := openSSEStream(t, env.httpTS.URL, "/api/events", nil)
	if ct := stream.resp.Header.Get("Content-Type"); ct != "text/event-stream; charset=utf-8" {
		t.Fatalf("Content-Type = %q", ct)
	}
	if cc := stream.resp.Header.Get("Cache-Control"); cc != "no-cache" {
		t.Fatalf("Cache-Control = %q", cc)
	}
	if xab := stream.resp.Header.Get("X-Accel-Buffering"); xab != "no" {
		t.Fatalf("X-Accel-Buffering = %q", xab)
	}

	res := env.doJSON(http.MethodPost, "/api/projects/CT-26114/runs", map[string]any{
		"prompt":          "梳理最新进展并起草给邱主任的节后复查确认单",
		"idempotency_key": "run-key-1",
		"thinking_level":  "low",
	})
	sub1 := decodeBody[agent.PromptSubmission](t, res, http.StatusAccepted)
	if sub1.ProjectID != "CT-26114" || sub1.SessionID == "" || sub1.EventID == "" || sub1.Deduplicated {
		t.Fatalf("unexpected submission: %+v", sub1)
	}

	resDup := env.doJSON(http.MethodPost, "/api/projects/CT-26114/runs", map[string]any{
		"prompt":          "梳理最新进展并起草给邱主任的节后复查确认单",
		"idempotency_key": "run-key-1",
	})
	sub2 := decodeBody[agent.PromptSubmission](t, resDup, http.StatusAccepted)
	if !sub2.Deduplicated || sub2.EventID != sub1.EventID {
		t.Fatalf("expected deduplicated submission matching %s, got %+v", sub1.EventID, sub2)
	}

	var (
		sawStream       bool
		sawActionUpdate bool
		sawWriteSuccess bool
		sawFinished     bool
	)

	stream.WaitFrame(10*time.Second, func(f sseFrame) bool {
		if !f.HasData {
			return false
		}
		if f.Event != "" {
			t.Errorf("SSE frame must be unnamed (no event: line), got event=%q", f.Event)
		}
		if f.Env.Seq > 0 {
			wantID := fmt.Sprintf("%s:%d", f.Env.InstanceID, f.Env.Seq)
			if f.ID != wantID {
				t.Errorf("SSE id = %q, want %q", f.ID, wantID)
			}
		}
		if f.Env.ProjectID != "CT-26114" {
			return false
		}
		switch f.Env.Type {
		case core.EventStreamEvent:
			sawStream = true
		case core.EventActionUpdated:
			sawActionUpdate = true
			if strings.Contains(string(f.Env.Data), `"side_effect":true`) &&
				strings.Contains(string(f.Env.Data), `"write"`) &&
				strings.Contains(string(f.Env.Data), string(store.ActionStateAccepted)) {
				sawWriteSuccess = true
			}
		case core.EventRunFinished:
			sawFinished = true
			return true
		}
		return false
	})

	if !sawStream || !sawActionUpdate || !sawWriteSuccess || !sawFinished {
		t.Fatalf("missing expected SSE events: stream=%v action=%v write=%v finished=%v",
			sawStream, sawActionUpdate, sawWriteSuccess, sawFinished)
	}

	// Immediately query GET /api/projects/CT-26114 right after run.finished and assert full consistency.
	res = env.doJSON(http.MethodGet, "/api/projects/CT-26114", nil)
	var detail struct {
		Project      workspace.Project        `json:"project"`
		Board        workspace.BoardFile      `json:"board"`
		Audits       workspace.AuditsFile     `json:"audits"`
		LastDiff     *workspace.ProjectDiff   `json:"last_diff"`
		Deliverables []workspace.FileEntry    `json:"deliverables"`
		Session      agent.ProjectSessionView `json:"session"`
	}
	if res.status != http.StatusOK {
		t.Fatalf("GET /api/projects/CT-26114 status=%d body=%s", res.status, string(res.body))
	}
	if err := json.Unmarshal(res.body, &detail); err != nil {
		t.Fatalf("unmarshal project detail: %v", err)
	}

	if detail.LastDiff == nil || len(detail.LastDiff.DeliverablesUpdated) == 0 || len(detail.LastDiff.BoardTransitions) == 0 {
		t.Fatalf("expected non-empty last_diff reflecting board and deliverable edits, got %+v", detail.LastDiff)
	}
	auditRec, ok := detail.Audits.Records[deliverableProjectRel]
	if !ok || !auditRec.Passed {
		t.Fatalf("expected passed firewall audit for %s, got ok=%v rec=%+v", deliverableProjectRel, ok, auditRec)
	}
	if detail.Session.ProjectID != "CT-26114" || detail.Session.SessionID != sub1.SessionID || detail.Session.Status != agent.SessionStatusIdle {
		t.Fatalf("unexpected session header: %+v", detail.Session)
	}
	if len(detail.Session.Messages) < 2 {
		t.Fatalf("expected persisted session messages, got %d", len(detail.Session.Messages))
	}
	if len(detail.Session.Actions) != 3 {
		t.Fatalf("expected 3 persisted actions (read/edit/write), got %d", len(detail.Session.Actions))
	}
	if len(detail.Session.Runs) != 1 || detail.Session.Runs[0].Status != store.RunStatusCompleted {
		t.Fatalf("expected 1 completed run, got %+v", detail.Session.Runs)
	}
}

func TestSSEProjectFilterResyncKeepAliveAndWriteTimeout(t *testing.T) {
	replay := model.NewReplayProvider([]model.ReplayTurn{
		textReplayTurn("CT-26110 回复完成。"),
		textReplayTurn("CT-26114 回复完成。"),
	}, model.WithReplayName("gemini"))

	env := newAgentTestEnv(t, agent.Config{
		DisableEnv:   true,
		DefaultModel: agent.DefaultGeminiModelRef,
		Providers:    map[string]model.Provider{agent.ProviderIDGemini: replay},
	}, func(cfg *server.Config) {
		cfg.SSEKeepAliveInterval = 40 * time.Millisecond
	})

	t.Run("invalid query params return 400 JSON", func(t *testing.T) {
		res := env.doJSON(http.MethodGet, "/api/events?project_id=../escape", nil)
		assertErrorEnvelope(t, res, http.StatusBadRequest, server.ErrCodeInvalidInput)

		res = env.doJSON(http.MethodGet, "/api/events?project_id=%20%20", nil)
		assertErrorEnvelope(t, res, http.StatusBadRequest, server.ErrCodeInvalidInput)

		res = env.doJSON(http.MethodGet, "/api/events?project_id=%20CT-26114%20", nil)
		assertErrorEnvelope(t, res, http.StatusBadRequest, server.ErrCodeInvalidInput)

		res = env.doJSON(http.MethodGet, "/api/events?after_seq=not-a-number", nil)
		assertErrorEnvelope(t, res, http.StatusBadRequest, server.ErrCodeInvalidInput)
	})

	t.Run("project_id filter isolates project events while passing resync_required", func(t *testing.T) {
		resyncStream := openSSEStream(t, env.httpTS.URL, "/api/events?project_id=CT-26114", map[string]string{
			"Last-Event-ID": "stale-instance-id:42",
		})
		resyncFrame := resyncStream.WaitFrame(5*time.Second, func(f sseFrame) bool {
			return f.HasData && f.Env.Type == core.EventResyncRequired
		})
		if resyncFrame.ID != "" {
			t.Fatalf("resync_required with seq==0 must omit id: line, got id=%q", resyncFrame.ID)
		}
		if resyncFrame.Event != "" {
			t.Fatalf("resync_required must be unnamed frame, got event=%q", resyncFrame.Event)
		}
		if resyncFrame.Env.Seq != 0 || resyncFrame.Env.Resync == nil {
			t.Fatalf("unexpected resync payload: %+v", resyncFrame.Env)
		}
		resyncStream.Close()

		// Capture current cursor before triggering runs to verify Last-Event-ID ring-buffer replay.
		cursorBefore := env.svc.Events().SnapshotCursor()

		stream114 := openSSEStream(t, env.httpTS.URL, "/api/events?project_id=CT-26114", nil)
		stream110 := openSSEStream(t, env.httpTS.URL, "/api/events?project_id=CT-26110", nil)
		streamAll := openSSEStream(t, env.httpTS.URL, "/api/events", nil)

		res110 := env.doJSON(http.MethodPost, "/api/projects/CT-26110/runs", map[string]string{"prompt": "盘点 CT-26110 进展"})
		decodeBody[agent.PromptSubmission](t, res110, http.StatusAccepted)
		stream110.WaitFrame(10*time.Second, func(f sseFrame) bool {
			return f.HasData && f.Env.Type == core.EventRunFinished && f.Env.ProjectID == "CT-26110"
		})

		res114 := env.doJSON(http.MethodPost, "/api/projects/CT-26114/runs", map[string]string{"prompt": "盘点 CT-26114 进展"})
		decodeBody[agent.PromptSubmission](t, res114, http.StatusAccepted)

		sawOtherIn114 := false
		stream114.WaitFrame(10*time.Second, func(f sseFrame) bool {
			if !f.HasData {
				return false
			}
			if f.Env.ProjectID != "CT-26114" {
				sawOtherIn114 = true
			}
			return f.Env.Type == core.EventRunFinished && f.Env.ProjectID == "CT-26114"
		})
		if sawOtherIn114 {
			t.Fatal("filtered ?project_id=CT-26114 stream received event from another project")
		}

		seenProjectsAll := map[string]bool{}
		streamAll.WaitFrame(10*time.Second, func(f sseFrame) bool {
			if f.HasData && f.Env.Type == core.EventRunFinished {
				seenProjectsAll[f.Env.ProjectID] = true
			}
			return seenProjectsAll["CT-26110"] && seenProjectsAll["CT-26114"]
		})

		replayHeader := fmt.Sprintf("%s:%d", cursorBefore.InstanceID, cursorBefore.Seq)
		replayStream := openSSEStream(t, env.httpTS.URL, "/api/events?project_id=CT-26114", map[string]string{
			"Last-Event-ID": replayHeader,
		})
		replayed := replayStream.WaitFrame(5*time.Second, func(f sseFrame) bool {
			return f.HasData && f.Env.Type == core.EventRunFinished && f.Env.ProjectID == "CT-26114"
		})
		if replayed.Env.Seq <= cursorBefore.Seq {
			t.Fatalf("expected replayed seq > %d, got %d", cursorBefore.Seq, replayed.Env.Seq)
		}
		replayStream.Close()

		// Bare ?after_seq without instance_id must require instance match and emit resync_required.
		bareAfterStream := openSSEStream(t, env.httpTS.URL, fmt.Sprintf("/api/events?project_id=CT-26114&after_seq=%d", cursorBefore.Seq), nil)
		bareResync := bareAfterStream.WaitFrame(5*time.Second, func(f sseFrame) bool {
			return f.HasData && f.Env.Type == core.EventResyncRequired
		})
		if bareResync.ID != "" || bareResync.Env.Seq != 0 {
			t.Fatalf("bare after_seq resync must omit id: and have seq==0, got id=%q seq=%d", bareResync.ID, bareResync.Env.Seq)
		}
		bareAfterStream.Close()

		// ?after_seq paired with matching instance_id replays cleanly from the ring buffer.
		matchedAfterPath := fmt.Sprintf("/api/events?project_id=CT-26114&after_seq=%d&instance_id=%s", cursorBefore.Seq, cursorBefore.InstanceID)
		matchedAfterStream := openSSEStream(t, env.httpTS.URL, matchedAfterPath, nil)
		matchedReplay := matchedAfterStream.WaitFrame(5*time.Second, func(f sseFrame) bool {
			return f.HasData && f.Env.Type == core.EventRunFinished && f.Env.ProjectID == "CT-26114"
		})
		if matchedReplay.Env.Seq <= cursorBefore.Seq {
			t.Fatalf("expected replayed seq > %d, got %d", cursorBefore.Seq, matchedReplay.Env.Seq)
		}
		matchedAfterStream.Close()
	})

	t.Run("keepalive survives http.Server WriteTimeout without truncation", func(t *testing.T) {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatalf("net.Listen: %v", err)
		}
		strictSrv := &http.Server{
			Handler:           env.srv,
			ReadHeaderTimeout: 5 * time.Second,
			WriteTimeout:      60 * time.Millisecond,
		}
		go func() { _ = strictSrv.Serve(ln) }()
		t.Cleanup(func() {
			shutdownCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			_ = strictSrv.Shutdown(shutdownCtx)
		})

		baseURL := "http://" + ln.Addr().String()
		s := openSSEStream(t, baseURL, "/api/events", nil)

		keepalives := 0
		s.WaitFrame(2*time.Second, func(f sseFrame) bool {
			if f.Comment == "keepalive" {
				keepalives++
			}
			return keepalives >= 3
		})

		// Publish an event well after the 60ms WriteTimeout elapsed to confirm the connection is still live.
		_, err = env.svc.Events().Publish(core.Event{
			Type: core.EventSessionUpdated,
		})
		if err != nil {
			t.Fatalf("Publish: %v", err)
		}
		s.WaitFrame(2*time.Second, func(f sseFrame) bool {
			return f.HasData && f.Env.Type == core.EventSessionUpdated
		})
		s.Close()
	})
}

func TestModelsZeroCredentialLeakAndSessionModelSwitch(t *testing.T) {
	const (
		secretGeminiKey   = "AIzaSy-SECRET-GEMINI-KEY-987654321"
		secretDeepSeekKey = "sk-SECRET-DEEPSEEK-KEY-123456789"
		secretGeminiURL   = "https://internal-gemini-gateway.secret.local/v1beta"
		secretDeepSeekURL = "https://internal-deepseek-gateway.secret.local/v1"
	)

	geminiProv := &countingProvider{
		inner: model.NewReplayProvider([]model.ReplayTurn{
			textReplayTurn("Gemini 回复"),
		}, model.WithReplayName("gemini")),
	}
	deepseekProv := &countingProvider{
		inner: model.NewReplayProvider([]model.ReplayTurn{
			textReplayTurn("DeepSeek 回复"),
		}, model.WithReplayName("deepseek")),
	}

	fakeEnv := map[string]string{
		agent.EnvGeminiAPIKey:    secretGeminiKey,
		agent.EnvGeminiBaseURL:   secretGeminiURL,
		agent.EnvDeepSeekAPIKey:  secretDeepSeekKey,
		agent.EnvDeepSeekBaseURL: secretDeepSeekURL,
	}

	env := newAgentTestEnv(t, agent.Config{
		LookupEnv: func(k string) (string, bool) {
			v, ok := fakeEnv[k]
			return v, ok
		},
		DefaultModel:  agent.DefaultGeminiModelRef,
		FirewallModel: agent.ProviderIDGemini + "/" + agent.ModelIDGeminiHelium,
		Providers: map[string]model.Provider{
			agent.ProviderIDGemini:   geminiProv,
			agent.ProviderIDDeepSeek: deepseekProv,
		},
	})

	res := env.doJSON(http.MethodGet, "/api/models", nil)
	modelsResp := decodeBody[server.ModelsResponse](t, res, http.StatusOK)
	if modelsResp.DefaultModel != agent.DefaultGeminiModelRef {
		t.Fatalf("default_model = %q", modelsResp.DefaultModel)
	}
	if modelsResp.FirewallModel != agent.ProviderIDGemini+"/"+agent.ModelIDGeminiHelium {
		t.Fatalf("firewall_model = %q", modelsResp.FirewallModel)
	}
	if len(modelsResp.Models) < 2 {
		t.Fatalf("expected gemini and deepseek models, got %+v", modelsResp.Models)
	}

	bodyStr := string(res.body)
	for _, forbidden := range []string{
		secretGeminiKey, secretDeepSeekKey, secretGeminiURL, secretDeepSeekURL,
		"api_key", "base_url", "authorization", "x-goog-api-key",
	} {
		if strings.Contains(strings.ToLower(bodyStr), strings.ToLower(forbidden)) {
			t.Fatalf("GET /api/models leaked forbidden token %q in body: %s", forbidden, bodyStr)
		}
	}

	stream := openSSEStream(t, env.httpTS.URL, "/api/events?project_id=CT-26114", nil)

	res = env.doJSON(http.MethodPut, "/api/projects/CT-26114/session/model", map[string]string{
		"model": agent.DefaultDeepSeekModelRef,
	})
	switched := decodeBody[server.PutSessionModelResponse](t, res, http.StatusOK)
	if switched.ProjectID != "CT-26114" || switched.SessionID == "" || switched.ActiveModel != agent.DefaultDeepSeekModelRef {
		t.Fatalf("unexpected model switch response: %+v", switched)
	}

	stream.WaitFrame(5*time.Second, func(f sseFrame) bool {
		return f.HasData && f.Env.Type == core.EventSessionUpdated && f.Env.ProjectID == "CT-26114"
	})

	res = env.doJSON(http.MethodPost, "/api/projects/CT-26114/runs", map[string]string{"prompt": "测试切换后的模型"})
	decodeBody[agent.PromptSubmission](t, res, http.StatusAccepted)
	stream.WaitFrame(10*time.Second, func(f sseFrame) bool {
		return f.HasData && f.Env.Type == core.EventRunFinished && f.Env.ProjectID == "CT-26114"
	})

	if deepseekProv.calls.Load() != 1 || geminiProv.calls.Load() != 0 {
		t.Fatalf("expected switched model to call deepseek once and gemini zero times, got deepseek=%d gemini=%d",
			deepseekProv.calls.Load(), geminiProv.calls.Load())
	}

	// Error cases for model switching.
	res = env.doJSON(http.MethodPut, "/api/projects/CT-26114/session/model", map[string]string{"model": "unknown/nonexistent"})
	assertErrorEnvelope(t, res, http.StatusBadRequest, server.ErrCodeInvalidInput)

	res = env.doJSON(http.MethodPut, "/api/projects/CT-26114/session/model", map[string]string{"model": "   "})
	assertErrorEnvelope(t, res, http.StatusBadRequest, server.ErrCodeInvalidInput)

	res = env.doJSON(http.MethodPut, "/api/projects/ct-26114/session/model", map[string]string{"model": agent.DefaultDeepSeekModelRef})
	assertErrorEnvelope(t, res, http.StatusNotFound, server.ErrCodeNotFound)

	res = env.doJSON(http.MethodPut, "/api/projects/CT-99999/session/model", map[string]string{"model": agent.DefaultDeepSeekModelRef})
	assertErrorEnvelope(t, res, http.StatusNotFound, server.ErrCodeNotFound)

	// No-key degraded mode: GET /api/models returns 200 with empty list, model switch and runs return 503.
	degraded := newAgentTestEnv(t, agent.Config{DisableEnv: true})
	res = degraded.doJSON(http.MethodGet, "/api/models", nil)
	degradedModels := decodeBody[server.ModelsResponse](t, res, http.StatusOK)
	if degradedModels.DefaultModel != "" || degradedModels.FirewallModel != "" || len(degradedModels.Models) != 0 {
		t.Fatalf("unexpected degraded models response: %+v", degradedModels)
	}
	if !strings.Contains(string(res.body), `"models":[]`) {
		t.Fatalf("expected empty JSON array for models, got %s", string(res.body))
	}

	res = degraded.doJSON(http.MethodPut, "/api/projects/CT-26114/session/model", map[string]string{"model": agent.DefaultGeminiModelRef})
	assertErrorEnvelope(t, res, http.StatusServiceUnavailable, server.ErrCodeModelUnavailable)

	res = degraded.doJSON(http.MethodPost, "/api/projects/CT-26114/runs", map[string]string{"prompt": "测试无模型降级"})
	assertErrorEnvelope(t, res, http.StatusServiceUnavailable, server.ErrCodeModelUnavailable)
}

func TestRunValidationAndAbortActiveRun(t *testing.T) {
	blocker := newBlockingProvider("gemini")
	env := newAgentTestEnv(t, agent.Config{
		DisableEnv:   true,
		DefaultModel: agent.DefaultGeminiModelRef,
		Providers:    map[string]model.Provider{agent.ProviderIDGemini: blocker},
	})

	t.Run("run request validation", func(t *testing.T) {
		cases := []struct {
			name       string
			projectID  string
			body       any
			wantStatus int
			wantCode   string
		}{
			{"empty prompt", "CT-26114", map[string]string{"prompt": "   \t\n"}, http.StatusBadRequest, server.ErrCodeInvalidInput},
			{"invalid thinking_level", "CT-26114", map[string]string{"prompt": "hi", "thinking_level": "extreme"}, http.StatusBadRequest, server.ErrCodeInvalidInput},
			{"unknown field", "CT-26114", `{"prompt":"hi","extra":1}`, http.StatusBadRequest, server.ErrCodeInvalidInput},
			{"missing project", "CT-99999", map[string]string{"prompt": "hi"}, http.StatusNotFound, server.ErrCodeNotFound},
			{"wrong case project", "ct-26114", map[string]string{"prompt": "hi"}, http.StatusNotFound, server.ErrCodeNotFound},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				res := env.doJSON(http.MethodPost, "/api/projects/"+tc.projectID+"/runs", tc.body)
				assertErrorEnvelope(t, res, tc.wantStatus, tc.wantCode)
			})
		}
	})

	res := env.doJSON(http.MethodPost, "/api/projects/CT-99999/runs/abort", nil)
	assertErrorEnvelope(t, res, http.StatusNotFound, server.ErrCodeNotFound)

	res = env.doJSON(http.MethodPost, "/api/projects/CT-26114/runs/abort", nil)
	idleAbort := decodeBody[server.AbortProjectRunResponse](t, res, http.StatusOK)
	if idleAbort.ProjectID != "CT-26114" || idleAbort.Aborted {
		t.Fatalf("expected idle abort=false, got %+v", idleAbort)
	}

	stream := openSSEStream(t, env.httpTS.URL, "/api/events?project_id=CT-26114", nil)

	res = env.doJSON(http.MethodPost, "/api/projects/CT-26114/runs", map[string]string{"prompt": "开始长耗时分析"})
	decodeBody[agent.PromptSubmission](t, res, http.StatusAccepted)

	select {
	case <-blocker.startedCh:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for blocking provider to start")
	}

	res = env.doJSON(http.MethodPost, "/api/projects/CT-26114/runs/abort", `{}`)
	activeAbort := decodeBody[server.AbortProjectRunResponse](t, res, http.StatusOK)
	if activeAbort.ProjectID != "CT-26114" || !activeAbort.Aborted {
		t.Fatalf("expected active abort=true, got %+v", activeAbort)
	}

	stream.WaitFrame(10*time.Second, func(f sseFrame) bool {
		return f.HasData && f.Env.Type == core.EventRunFinished && f.Env.ProjectID == "CT-26114"
	})

	res = env.doJSON(http.MethodGet, "/api/projects/CT-26114", nil)
	var detail struct {
		Session agent.ProjectSessionView `json:"session"`
	}
	if err := json.Unmarshal(res.body, &detail); err != nil {
		t.Fatalf("unmarshal detail: %v", err)
	}
	if detail.Session.Status != agent.SessionStatusIdle {
		t.Fatalf("expected session idle after abort, got %q", detail.Session.Status)
	}
	if len(detail.Session.Runs) == 0 || detail.Session.Runs[len(detail.Session.Runs)-1].Status != store.RunStatusAborted {
		t.Fatalf("expected aborted run status, got %+v", detail.Session.Runs)
	}
}

func TestResetFullAgentConcurrencyAndNoAgentFallback(t *testing.T) {
	t.Run("full agent reset wipes workspace edits, extra projects, and session history", func(t *testing.T) {
		replay := model.NewReplayProvider([]model.ReplayTurn{
			textReplayTurn("记录一条对话历史。"),
		}, model.WithReplayName("gemini"))
		env := newAgentTestEnv(t, agent.Config{
			DisableEnv:   true,
			DefaultModel: agent.DefaultGeminiModelRef,
			Providers:    map[string]model.Provider{agent.ProviderIDGemini: replay},
		})

		origManual, err := env.mgr.ReadCompanyManual()
		if err != nil {
			t.Fatalf("ReadCompanyManual: %v", err)
		}

		res := env.doJSON(http.MethodPut, "/api/company/manual", map[string]string{
			"content": "# 临时修改版手册\n\n待重置。\n",
		})
		decodeBody[server.CompanyManualResponse](t, res, http.StatusOK)

		res = env.doJSON(http.MethodPost, "/api/projects", workspace.CreateProjectInput{
			Name:      "临时演示项目",
			ClientOrg: "临时客户",
		})
		created := decodeBody[server.ProjectResponse](t, res, http.StatusCreated)

		stream := openSSEStream(t, env.httpTS.URL, "/api/events?project_id=CT-26114", nil)
		res = env.doJSON(http.MethodPost, "/api/projects/CT-26114/runs", map[string]string{"prompt": "生成会话历史"})
		decodeBody[agent.PromptSubmission](t, res, http.StatusAccepted)
		stream.WaitFrame(10*time.Second, func(f sseFrame) bool {
			return f.HasData && f.Env.Type == core.EventRunFinished && f.Env.ProjectID == "CT-26114"
		})
		stream.Close()

		res = env.doJSON(http.MethodPost, "/api/reset", nil)
		resetResp := decodeBody[server.ResetResponse](t, res, http.StatusOK)
		if !resetResp.Reset || len(resetResp.Projects) != 3 {
			t.Fatalf("unexpected reset response: %+v", resetResp)
		}

		afterManual, err := env.mgr.ReadCompanyManual()
		if err != nil || afterManual != origManual {
			t.Fatalf("company manual not restored after reset")
		}
		res = env.doJSON(http.MethodGet, "/api/projects/"+created.Project.ID, nil)
		assertErrorEnvelope(t, res, http.StatusNotFound, server.ErrCodeNotFound)

		res = env.doJSON(http.MethodGet, "/api/projects/CT-26114", nil)
		var detail struct {
			LastDiff *workspace.ProjectDiff   `json:"last_diff"`
			Session  agent.ProjectSessionView `json:"session"`
		}
		if err := json.Unmarshal(res.body, &detail); err != nil {
			t.Fatalf("unmarshal post-reset detail: %v", err)
		}
		if detail.LastDiff != nil {
			t.Fatalf("expected nil last_diff after reset, got %+v", detail.LastDiff)
		}
		if len(detail.Session.Messages) != 0 || len(detail.Session.Actions) != 0 || len(detail.Session.Runs) != 0 {
			t.Fatalf("expected clean empty session after reset, got %+v", detail.Session)
		}
	})

	t.Run("reset aborts in-flight active run cleanly without deadlock", func(t *testing.T) {
		blocker := newBlockingProvider("gemini")
		env := newAgentTestEnv(t, agent.Config{
			DisableEnv:   true,
			DefaultModel: agent.DefaultGeminiModelRef,
			Providers:    map[string]model.Provider{agent.ProviderIDGemini: blocker},
		})

		res := env.doJSON(http.MethodPost, "/api/projects/CT-26114/runs", map[string]string{"prompt": "阻塞中的长任务"})
		decodeBody[agent.PromptSubmission](t, res, http.StatusAccepted)

		select {
		case <-blocker.startedCh:
		case <-time.After(5 * time.Second):
			t.Fatal("timed out waiting for blocking run to start")
		}

		res = env.doJSON(http.MethodPost, "/api/reset", nil)
		resetResp := decodeBody[server.ResetResponse](t, res, http.StatusOK)
		if !resetResp.Reset || len(resetResp.Projects) != 3 {
			t.Fatalf("unexpected reset response: %+v", resetResp)
		}

		res = env.doJSON(http.MethodGet, "/api/projects/CT-26114", nil)
		var detail struct {
			Session agent.ProjectSessionView `json:"session"`
		}
		if err := json.Unmarshal(res.body, &detail); err != nil {
			t.Fatalf("unmarshal post-reset detail: %v", err)
		}
		if detail.Session.Status != agent.SessionStatusIdle || len(detail.Session.Runs) != 0 || len(detail.Session.Messages) != 0 {
			t.Fatalf("expected clean idle session after aborting active run via reset, got %+v", detail.Session)
		}
	})

	t.Run("reset completes atomically across disk and SQLite even when client disconnects", func(t *testing.T) {
		replay := model.NewReplayProvider([]model.ReplayTurn{
			textReplayTurn("客户端断连前写入的对话记录。"),
		}, model.WithReplayName("gemini"))
		env := newAgentTestEnv(t, agent.Config{
			DisableEnv:   true,
			DefaultModel: agent.DefaultGeminiModelRef,
			Providers:    map[string]model.Provider{agent.ProviderIDGemini: replay},
		})

		origManual, err := env.mgr.ReadCompanyManual()
		if err != nil {
			t.Fatalf("ReadCompanyManual: %v", err)
		}
		res := env.doJSON(http.MethodPut, "/api/company/manual", map[string]string{
			"content": "# 断连测试临时修改\n",
		})
		decodeBody[server.CompanyManualResponse](t, res, http.StatusOK)

		stream := openSSEStream(t, env.httpTS.URL, "/api/events?project_id=CT-26114", nil)
		res = env.doJSON(http.MethodPost, "/api/projects/CT-26114/runs", map[string]string{"prompt": "生成历史记录"})
		decodeBody[agent.PromptSubmission](t, res, http.StatusAccepted)
		stream.WaitFrame(10*time.Second, func(f sseFrame) bool {
			return f.HasData && f.Env.Type == core.EventRunFinished && f.Env.ProjectID == "CT-26114"
		})
		stream.Close()

		canceledCtx, cancel := context.WithCancel(context.Background())
		cancel()
		req := httptest.NewRequest(http.MethodPost, "/api/reset", nil).WithContext(canceledCtx)
		rec := httptest.NewRecorder()
		env.srv.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("reset with canceled client context status = %d, want 200; body=%s", rec.Code, rec.Body.String())
		}

		afterManual, err := env.mgr.ReadCompanyManual()
		if err != nil || afterManual != origManual {
			t.Fatalf("company manual not restored after client-canceled reset")
		}
		res = env.doJSON(http.MethodGet, "/api/projects/CT-26114", nil)
		var detail struct {
			Session agent.ProjectSessionView `json:"session"`
		}
		if err := json.Unmarshal(res.body, &detail); err != nil {
			t.Fatalf("unmarshal post-reset detail: %v", err)
		}
		if len(detail.Session.Messages) != 0 || len(detail.Session.Runs) != 0 {
			t.Fatalf("SQLite session history leaked after client-canceled reset (split-brain): %+v", detail.Session)
		}
	})

	t.Run("concurrent reset with active tool-writing run, live SSE, and workspace HTTP traffic is race-free", func(t *testing.T) {
		replay := model.NewReplayProvider([]model.ReplayTurn{
			toolUseReplayTurn("tc_read_race_1", "read", map[string]any{"path": "projects/CT-26114/AGENT.md"}),
			toolUseReplayTurn("tc_write_race_1", "write", map[string]any{
				"path":    "projects/CT-26114/sources/2026-12-25_并发压测记录.md",
				"content": "# 并发压测补充资料\n\n验证活跃写工具、SSE 与 Reset 并发无竞态。\n",
			}),
			textReplayTurn("并发工具写盘完成。"),
			textReplayTurn("第二轮补充回复。"),
		}, model.WithReplayName("gemini"))
		env := newAgentTestEnv(t, agent.Config{
			DisableEnv:   true,
			DefaultModel: agent.DefaultGeminiModelRef,
			Providers:    map[string]model.Provider{agent.ProviderIDGemini: replay},
		})

		sseStream := openSSEStream(t, env.httpTS.URL, "/api/events?project_id=CT-26114", nil)
		stopSSE := make(chan struct{})
		sseDone := make(chan struct{})
		go func() {
			defer close(sseDone)
			for {
				select {
				case <-stopSSE:
					return
				case _, ok := <-sseStream.ch:
					if !ok {
						return
					}
				}
			}
		}()

		var wg sync.WaitGroup
		errCh := make(chan error, 64)

		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range 2 {
				res := env.doJSON(http.MethodPost, "/api/projects/CT-26114/runs", map[string]string{
					"prompt": fmt.Sprintf("执行并发压测写入 #%d", i+1),
				})
				if res.status != http.StatusAccepted {
					errCh <- fmt.Errorf("POST /runs status=%d body=%s", res.status, string(res.body))
					return
				}
				time.Sleep(15 * time.Millisecond)
			}
		}()

		for range 4 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for range 5 {
					res := env.doJSON(http.MethodGet, "/api/projects/CT-26114", nil)
					if res.status != http.StatusOK {
						errCh <- fmt.Errorf("GET project status=%d body=%s", res.status, string(res.body))
						return
					}
				}
			}()
		}

		for i := range 2 {
			wg.Add(1)
			go func(idx int) {
				defer wg.Done()
				for j := range 3 {
					res := env.doJSON(http.MethodPut, "/api/company/manual", map[string]string{
						"content": fmt.Sprintf("# 并发修改 %d-%d\n", idx, j),
					})
					if res.status != http.StatusOK {
						errCh <- fmt.Errorf("PUT manual status=%d body=%s", res.status, string(res.body))
						return
					}
				}
			}(i)
		}

		for range 2 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				time.Sleep(10 * time.Millisecond)
				res := env.doJSON(http.MethodPost, "/api/reset", nil)
				if res.status != http.StatusOK {
					errCh <- fmt.Errorf("POST /api/reset status=%d body=%s", res.status, string(res.body))
				}
			}()
		}

		wg.Wait()
		close(stopSSE)
		sseStream.Close()
		<-sseDone
		close(errCh)
		for err := range errCh {
			t.Fatalf("concurrent reset traffic error: %v", err)
		}

		// Perform one final reset to guarantee deterministic factory state post-stress.
		res := env.doJSON(http.MethodPost, "/api/reset", nil)
		finalReset := decodeBody[server.ResetResponse](t, res, http.StatusOK)
		if !finalReset.Reset || len(finalReset.Projects) != 3 {
			t.Fatalf("unexpected final reset response: %+v", finalReset)
		}
	})

	t.Run("without Agent backend returns 503 on agent routes and falls back on reset", func(t *testing.T) {
		env := newSeededTestEnv(t)

		res := env.doJSON(http.MethodGet, "/api/models", nil)
		assertErrorEnvelope(t, res, http.StatusServiceUnavailable, server.ErrCodeModelUnavailable)

		res = env.doJSON(http.MethodPut, "/api/projects/CT-26114/session/model", map[string]string{"model": agent.DefaultGeminiModelRef})
		assertErrorEnvelope(t, res, http.StatusServiceUnavailable, server.ErrCodeModelUnavailable)

		res = env.doJSON(http.MethodPost, "/api/projects/CT-26114/runs", map[string]string{"prompt": "hi"})
		assertErrorEnvelope(t, res, http.StatusServiceUnavailable, server.ErrCodeModelUnavailable)

		res = env.doJSON(http.MethodPost, "/api/projects/CT-26114/runs/abort", nil)
		assertErrorEnvelope(t, res, http.StatusServiceUnavailable, server.ErrCodeModelUnavailable)

		res = env.doJSON(http.MethodGet, "/api/events", nil)
		assertErrorEnvelope(t, res, http.StatusServiceUnavailable, server.ErrCodeModelUnavailable)

		origManual, err := env.mgr.ReadCompanyManual()
		if err != nil {
			t.Fatalf("ReadCompanyManual: %v", err)
		}
		res = env.doJSON(http.MethodPut, "/api/company/manual", map[string]string{"content": "# 临时修改\n"})
		decodeBody[server.CompanyManualResponse](t, res, http.StatusOK)

		res = env.doJSON(http.MethodPost, "/api/reset", nil)
		resetResp := decodeBody[server.ResetResponse](t, res, http.StatusOK)
		if !resetResp.Reset || len(resetResp.Projects) != 3 {
			t.Fatalf("unexpected fallback reset response: %+v", resetResp)
		}
		restoredManual, err := env.mgr.ReadCompanyManual()
		if err != nil || restoredManual != origManual {
			t.Fatalf("fallback reset did not restore company manual")
		}
	})
}

func TestNewAgentAdapterNilSafety(t *testing.T) {
	if got := server.NewAgentAdapter(nil); got != nil {
		t.Fatalf("NewAgentAdapter(nil) = %#v, want nil", got)
	}
}

func TestMappedRuntimeAndStoreErrors(t *testing.T) {
	cases := []struct {
		name       string
		err        error
		wantStatus int
		wantCode   string
	}{
		{"core runtime closed", core.ErrRuntimeClosed, http.StatusServiceUnavailable, server.ErrCodeModelUnavailable},
		{"store closed", store.ErrClosed, http.StatusServiceUnavailable, server.ErrCodeModelUnavailable},
		{"store invalid input", store.ErrInvalidInput, http.StatusBadRequest, server.ErrCodeInvalidInput},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			env := newSeededTestEnv(t, func(cfg *server.Config) {
				cfg.Agent = &stubSessionBackend{
					fn: func(context.Context, string) (any, error) {
						return nil, tc.err
					},
				}
			})
			res := env.doJSON(http.MethodGet, "/api/projects/CT-26114", nil)
			assertErrorEnvelope(t, res, tc.wantStatus, tc.wantCode)
		})
	}
}

type blockingResponseWriter struct {
	*httptest.ResponseRecorder
	started chan struct{}
	release chan struct{}
	once    sync.Once
}

func (w *blockingResponseWriter) Write(p []byte) (int, error) {
	w.once.Do(func() { close(w.started) })
	<-w.release
	return w.ResponseRecorder.Write(p)
}

func TestResetEpochIsolationAndSSESeamlessResync(t *testing.T) {
	t.Run("reset invalidates old SSE cursors and notifies connected streams with resync_required", func(t *testing.T) {
		const preResetMarker = "PRE_RESET_UNIQUE_MARKER"
		const postResetMarker = "POST_RESET_UNIQUE_MARKER"
		replay := model.NewReplayProvider([]model.ReplayTurn{
			textReplayTurn(preResetMarker),
			textReplayTurn(postResetMarker),
		}, model.WithReplayName("gemini"))
		env := newAgentTestEnv(t, agent.Config{
			DisableEnv:   true,
			DefaultModel: agent.DefaultGeminiModelRef,
			Providers:    map[string]model.Provider{agent.ProviderIDGemini: replay},
		})

		liveStream := openSSEStream(t, env.httpTS.URL, "/api/events", nil)
		oldSub := decodeBody[agent.PromptSubmission](t, env.doJSON(http.MethodPost, "/api/projects/CT-26114/runs", map[string]string{"prompt": "重置前请求"}), http.StatusAccepted)
		firstFrame := liveStream.WaitFrame(5*time.Second, func(f sseFrame) bool {
			return f.HasData && f.Env.Type == core.EventRunStarted
		})
		liveStream.WaitFrame(5*time.Second, func(f sseFrame) bool {
			return f.HasData && f.Env.Type == core.EventRunFinished
		})

		decodeBody[server.ResetResponse](t, env.doJSON(http.MethodPost, "/api/reset", nil), http.StatusOK)

		// Existing connected SSE stream must receive resync_required immediately upon reset.
		liveResync := liveStream.WaitFrame(5*time.Second, func(f sseFrame) bool {
			return f.HasData && f.Env.Type == core.EventResyncRequired
		})
		if liveResync.ID != "" || liveResync.Env.Seq != 0 {
			t.Fatalf("live reset resync must omit id: and have seq==0, got id=%q seq=%d", liveResync.ID, liveResync.Env.Seq)
		}

		// Reconnecting with pre-reset Last-Event-ID must emit resync_required (never replay old run) and resume live.
		reconnected := openSSEStream(t, env.httpTS.URL, "/api/events", map[string]string{
			"Last-Event-ID": firstFrame.ID,
		})
		resyncFrame := reconnected.WaitFrame(5*time.Second, func(f sseFrame) bool {
			return f.HasData && (f.Env.Type == core.EventResyncRequired || strings.Contains(f.Data, preResetMarker))
		})
		if resyncFrame.Env.Type != core.EventResyncRequired || strings.Contains(resyncFrame.Data, preResetMarker) {
			t.Fatalf("expected resync_required without pre-reset replay, got type=%s data=%s", resyncFrame.Env.Type, resyncFrame.Data)
		}

		newSub := decodeBody[agent.PromptSubmission](t, env.doJSON(http.MethodPost, "/api/projects/CT-26114/runs", map[string]string{"prompt": "重置后请求"}), http.StatusAccepted)
		postFrame := reconnected.WaitFrame(5*time.Second, func(f sseFrame) bool {
			return f.HasData && f.Env.SessionID == newSub.SessionID && f.Env.Type == core.EventRunFinished
		})
		if postFrame.Env.SessionID == oldSub.SessionID || postFrame.Env.ProjectID != "CT-26114" {
			t.Fatalf("unexpected post-reset event: %+v", postFrame.Env)
		}
		liveStream.WaitFrame(5*time.Second, func(f sseFrame) bool {
			return f.HasData && f.Env.SessionID == newSub.SessionID && f.Env.Type == core.EventRunFinished
		})
	})

	t.Run("stale Last-Event-ID emits resync_required and continues live stream seamlessly", func(t *testing.T) {
		env := newAgentTestEnv(t, agent.Config{DisableEnv: true})
		stream := openSSEStream(t, env.httpTS.URL, "/api/events", map[string]string{
			"Last-Event-ID": "earlier-instance:12",
		})
		resyncFrame := stream.WaitFrame(5*time.Second, func(f sseFrame) bool {
			return f.HasData && f.Env.Type == core.EventResyncRequired
		})
		if resyncFrame.ID != "" || resyncFrame.Env.Seq != 0 {
			t.Fatalf("resync frame must omit id: and have seq==0, got id=%q seq=%d", resyncFrame.ID, resyncFrame.Env.Seq)
		}

		if _, err := env.svc.Events().Publish(core.Event{Type: core.EventSessionUpdated}); err != nil {
			t.Fatalf("Publish: %v", err)
		}
		liveFrame := stream.WaitFrame(5*time.Second, func(f sseFrame) bool {
			return f.HasData && f.Env.Type == core.EventSessionUpdated
		})
		if liveFrame.ID == "" || liveFrame.Env.Seq == 0 {
			t.Fatalf("expected live event after resync to carry fresh SSE id, got id=%q seq=%d", liveFrame.ID, liveFrame.Env.Seq)
		}
	})

	t.Run("manual deliverable review spanning reset returns 409 even when seed content is identical", func(t *testing.T) {
		began := make(chan struct{})
		release := make(chan struct{})
		reviewer := guard.ReviewerFunc(func(ctx context.Context, _ guard.FirewallReviewInput) (guard.FirewallVerdict, error) {
			close(began)
			select {
			case <-release:
				return guard.FirewallVerdict{Passed: false}, nil
			case <-ctx.Done():
				return guard.FirewallVerdict{}, ctx.Err()
			}
		})
		env := newAgentTestEnv(t, agent.Config{
			DisableEnv:       true,
			FirewallReviewer: reviewer,
		}, func(cfg *server.Config) {
			cfg.Reviewer = reviewer
		})

		const delivPath = "deliverables/person-qiu/复查配合资料与到场确认单.md"
		reviewResCh := make(chan httpResult, 1)
		go func() {
			reviewResCh <- env.doJSON(http.MethodPost, "/api/projects/CT-26114/deliverables/review", map[string]string{"path": delivPath})
		}()

		select {
		case <-began:
		case <-time.After(5 * time.Second):
			t.Fatal("timed out waiting for reviewer invocation")
		}

		decodeBody[server.ResetResponse](t, env.doJSON(http.MethodPost, "/api/reset", nil), http.StatusOK)
		close(release)

		reviewRes := <-reviewResCh
		assertErrorEnvelope(t, reviewRes, http.StatusConflict, server.ErrCodeConflict)

		audits, err := env.mgr.ReadAudits("CT-26114")
		if err != nil {
			t.Fatalf("ReadAudits: %v", err)
		}
		if !audits.Records[delivPath].Passed {
			t.Fatalf("factory passed audit was overwritten by cross-reset review: %+v", audits.Records[delivPath])
		}
	})

	t.Run("slow REST response writer does not block reset or subsequent reads", func(t *testing.T) {
		env := newAgentTestEnv(t, agent.Config{DisableEnv: true})
		slowWriter := &blockingResponseWriter{
			ResponseRecorder: httptest.NewRecorder(),
			started:          make(chan struct{}),
			release:          make(chan struct{}),
		}
		slowDone := make(chan struct{})
		go func() {
			env.srv.ServeHTTP(slowWriter, httptest.NewRequest(http.MethodGet, "/api/projects/CT-26114", nil))
			close(slowDone)
		}()
		<-slowWriter.started

		resetCodeCh := make(chan int, 1)
		go func() {
			rec := httptest.NewRecorder()
			env.srv.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/reset", nil))
			resetCodeCh <- rec.Code
		}()

		select {
		case code := <-resetCodeCh:
			if code != http.StatusOK {
				close(slowWriter.release)
				<-slowDone
				t.Fatalf("reset status = %d, want 200", code)
			}
		case <-time.After(3 * time.Second):
			close(slowWriter.release)
			<-slowDone
			t.Fatal("reset was blocked by a slow REST response writer")
		}

		listRec := httptest.NewRecorder()
		env.srv.ServeHTTP(listRec, httptest.NewRequest(http.MethodGet, "/api/projects", nil))
		if listRec.Code != http.StatusOK {
			close(slowWriter.release)
			<-slowDone
			t.Fatalf("GET /api/projects status = %d, want 200", listRec.Code)
		}

		close(slowWriter.release)
		<-slowDone
	})
}
