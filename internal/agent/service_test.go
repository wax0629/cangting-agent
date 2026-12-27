package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/wax0629/cangting-agent/internal/guard"
	"github.com/wax0629/cangting-agent/internal/workspace"
	"github.com/wax0629/cangting-agent/internal/workspace/seed"
	"github.com/wax0629/eri/pkg/core"
	"github.com/wax0629/eri/pkg/core/model"
	"github.com/wax0629/eri/pkg/core/store"
)

type svcTestObservedProvider struct {
	inner model.Provider
	mu    sync.Mutex
	reqs  []*model.GenerateRequest
}

func (p *svcTestObservedProvider) Name() string { return p.inner.Name() }

func (p *svcTestObservedProvider) Stream(ctx context.Context, req *model.GenerateRequest) (<-chan model.StreamEvent, error) {
	if req != nil {
		p.mu.Lock()
		p.reqs = append(p.reqs, req.Clone())
		p.mu.Unlock()
	}
	if obs := model.WireObserverFromContext(ctx); obs != nil && req != nil {
		body, _ := json.Marshal(req)
		obs.ObserveWireRequest(ctx, model.WireRequestEvent{
			Timestamp: time.Now().UTC(),
			Provider:  p.Name(),
			WireAPI:   req.Model.WireAPI,
			Model:     req.Model.Model,
			Purpose:   model.UsagePurpose(req.Metadata[model.MetadataKeyPurpose]),
			Attempt:   1,
			Method:    http.MethodPost,
			URL:       "replay://local/" + req.Model.Model,
			Body:      body,
			Metadata:  req.Metadata,
		})
	}
	return p.inner.Stream(ctx, req)
}

func (p *svcTestObservedProvider) calls() []*model.GenerateRequest {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := make([]*model.GenerateRequest, len(p.reqs))
	copy(out, p.reqs)
	return out
}

func svcTestInitSeedDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if _, err := seed.EnsureInitialized(dir); err != nil {
		t.Fatalf("seed.EnsureInitialized: %v", err)
	}
	return dir
}

func svcTestTextTurn(text string) model.ReplayTurn {
	return model.ReplayTurn{
		Events: []model.StreamEvent{
			{Type: model.StreamEventTextDelta, Delta: text},
			{Type: model.StreamEventDone, StopReason: model.StopReasonStop},
		},
	}
}

func svcTestToolUseTurn(toolUseID, toolName string, input any) model.ReplayTurn {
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

func svcTestFirewallPassJSON() string {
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

func svcTestWaitEvent(t *testing.T, sub *core.Subscription, match func(core.Event) bool) core.Event {
	t.Helper()
	timer := time.NewTimer(10 * time.Second)
	defer timer.Stop()
	for {
		select {
		case ev, ok := <-sub.Events():
			if !ok {
				t.Fatal("event subscription closed before matching event arrived")
			}
			if match(ev) {
				return ev
			}
		case <-timer.C:
			t.Fatal("timed out waiting for matching runtime event")
		}
	}
}

func svcTestNewBoardEditPayload(t *testing.T, dataDir string) (oldText, newText string) {
	t.Helper()
	boardPath := filepath.Join(dataDir, "projects", "CT-26114", "board.json")
	raw, err := os.ReadFile(boardPath)
	if err != nil {
		t.Fatalf("read board.json: %v", err)
	}
	text := string(raw)
	const tailMarker = `      "resolution_note": "已澄清 16 并非水深，同时核实邱主任从未听过 16 万，对业主绝口不提该金额。"
    }
  ]
}`
	if !strings.Contains(text, tailMarker) {
		t.Fatalf("unexpected CT-26114 board.json tail; fixture marker not found")
	}
	addition := `      "resolution_note": "已澄清 16 并非水深，同时核实邱主任从未听过 16 万，对业主绝口不提该金额。"
    },
    {
      "id": "bi-qiu-post-holiday-roster",
      "title": "向邱主任确认节后复查到场人员名单",
      "description": "按邱主任要求在周四内部交接班短会前同步拟到场人员与局部图纸需求。",
      "column": "todo",
      "target_person_id": "person-qiu",
      "deliverable_path": "deliverables/person-qiu/复查配合资料与到场确认单.md",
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

func TestServiceFullToolLoopAutoDiffAndFirewallIsolation(t *testing.T) {
	dir := svcTestInitSeedDir(t)
	oldBoardTail, newBoardTail := svcTestNewBoardEditPayload(t, dir)

	const secretCanary = "INTERNAL_BOTTOM_PRICE_CANARY_98765_DO_NOT_LEAK"
	const deliverableRel = "projects/CT-26114/deliverables/person-qiu/节后复查到场确认.md"
	const deliverableProjectRel = "deliverables/person-qiu/节后复查到场确认.md"
	const deliverableBody = "# 节后复查资料清单与到场安排\n\n邱主任您好，以下为迎水面重点接缝复查所需局部图纸年份与拟到场工程师名单，请查阅确认。\n"

	mainReplay := model.NewReplayProvider([]model.ReplayTurn{
		svcTestToolUseTurn("tc_read_1", "read", map[string]any{
			"path": "projects/CT-26114/board.json",
		}),
		svcTestToolUseTurn("tc_write_1", "write", map[string]any{
			"path":    deliverableRel,
			"content": deliverableBody,
		}),
		svcTestToolUseTurn("tc_edit_1", "edit", map[string]any{
			"path":     "projects/CT-26114/board.json",
			"old_text": oldBoardTail,
			"new_text": newBoardTail,
		}),
		svcTestTextTurn("已更新看板并起草给邱主任的节后复查到场确认草稿。"),
		svcTestTextTurn("好的，这是一轮纯聊天回复，不会修改任何工作区文件。"),
	}, model.WithReplayName("gemini"))

	fwReplay := model.NewReplayProvider([]model.ReplayTurn{
		svcTestTextTurn(svcTestFirewallPassJSON()),
	}, model.WithReplayName("firewall-replay"))
	fwObserved := &svcTestObservedProvider{inner: fwReplay}

	var (
		wireMu     sync.Mutex
		wireEvents []model.WireRequestEvent
	)
	wireObs := model.WireObserverFunc(func(_ context.Context, ev model.WireRequestEvent) {
		wireMu.Lock()
		wireEvents = append(wireEvents, ev.Clone())
		wireMu.Unlock()
	})

	clockNow := time.Date(2026, 12, 25, 16, 0, 0, 0, time.UTC)
	var clockMu sync.Mutex
	clockFn := func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return clockNow
	}

	ctx := context.Background()
	svc, err := NewService(ctx, Config{
		DataDir:          dir,
		DisableEnv:       true,
		DefaultModel:     DefaultGeminiModelRef,
		FirewallModel:    ProviderIDGemini + "/" + ModelIDGeminiHelium,
		Providers:        map[string]model.Provider{ProviderIDGemini: mainReplay},
		FirewallProvider: fwObserved,
		WireObservers:    []model.WireObserver{wireObs},
		Clock:            clockFn,
		PollInterval:     10 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}
	defer func() { _ = svc.Close() }()

	if err := svc.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}

	toolDefs := svc.Runtime().Tools().Definitions()
	toolNames := make([]string, 0, len(toolDefs))
	for _, d := range toolDefs {
		toolNames = append(toolNames, d.Name)
	}
	slices.Sort(toolNames)
	wantTools := []string{"edit", "grep", "ls", "read", "rm", "write"}
	if !slices.Equal(toolNames, wantTools) {
		t.Fatalf("mounted tools = %v, want %v", toolNames, wantTools)
	}

	sub, err := svc.Events().Subscribe(ctx, core.SubscribeOptions{BufferSize: 128})
	if err != nil {
		t.Fatalf("Subscribe: %v", err)
	}
	defer func() { _ = sub.Close() }()

	sub1, err := svc.SubmitPrompt(ctx, PromptRequest{
		ProjectID:      "CT-26114",
		Prompt:         "请更新看板并给邱主任起草节后复查到场确认。底牌备注（不可外泄）：" + secretCanary,
		IdempotencyKey: "run-1-mutate",
	})
	if err != nil {
		t.Fatalf("SubmitPrompt round 1: %v", err)
	}
	if sub1.Deduplicated {
		t.Fatalf("expected round 1 not deduplicated")
	}

	fin1 := svcTestWaitEvent(t, sub, func(ev core.Event) bool {
		return ev.Type == core.EventRunFinished && ev.SessionID == sub1.SessionID
	})

	diff1, err := svc.Workspace().ReadLastDiff("CT-26114")
	if err != nil {
		t.Fatalf("ReadLastDiff immediately after EventRunFinished: %v", err)
	}
	if svcDiffIsEmpty(diff1) {
		t.Fatalf("expected non-empty ProjectDiff after mutations")
	}
	if !slices.Contains(diff1.DeliverablesUpdated, deliverableProjectRel) {
		t.Fatalf("DeliverablesUpdated = %v, want to contain %q", diff1.DeliverablesUpdated, deliverableProjectRel)
	}
	foundBoardTransition := false
	for _, tr := range diff1.BoardTransitions {
		if tr.ItemID == "bi-qiu-post-holiday-roster" && tr.ToColumn == workspace.BoardColumnTodo {
			foundBoardTransition = true
			break
		}
	}
	if !foundBoardTransition {
		t.Fatalf("BoardTransitions = %+v, missing bi-qiu-post-holiday-roster -> todo", diff1.BoardTransitions)
	}

	gotBody, err := svc.Workspace().ReadProjectMarkdown("CT-26114", deliverableProjectRel)
	if err != nil {
		t.Fatalf("ReadProjectMarkdown deliverable: %v", err)
	}
	if gotBody != deliverableBody {
		t.Fatalf("deliverable content mismatch: got %q", gotBody)
	}
	audits, err := svc.Workspace().ReadAudits("CT-26114")
	if err != nil {
		t.Fatalf("ReadAudits: %v", err)
	}
	rec, ok := audits.Records[deliverableProjectRel]
	if !ok || !rec.Passed || rec.RecipientID != "person-qiu" {
		t.Fatalf("unexpected audit record for %s: %+v (exists=%t)", deliverableProjectRel, rec, ok)
	}

	fwCalls := fwObserved.calls()
	if len(fwCalls) != 1 {
		t.Fatalf("firewall call count = %d, want 1", len(fwCalls))
	}
	if len(fwCalls[0].Messages) != 1 {
		t.Fatalf("firewall request message count = %d, want 1 (history-free)", len(fwCalls[0].Messages))
	}
	rawFWReq, _ := json.Marshal(fwCalls[0])
	if strings.Contains(string(rawFWReq), secretCanary) {
		t.Fatalf("firewall request leaked main chat secret canary")
	}
	wireMu.Lock()
	var sawFirewallWire bool
	for _, wev := range wireEvents {
		if string(wev.Purpose) == "firewall_review" {
			sawFirewallWire = true
			if strings.Contains(string(wev.Body), secretCanary) {
				t.Fatalf("WireObserver firewall body leaked main chat secret canary")
			}
		}
	}
	wireMu.Unlock()
	if !sawFirewallWire {
		t.Fatalf("expected WireObserver to observe firewall_review request")
	}

	view1, err := svc.GetProjectSessionView(ctx, "CT-26114")
	if err != nil {
		t.Fatalf("GetProjectSessionView: %v", err)
	}
	if view1.SessionID != sub1.SessionID || view1.Status != SessionStatusIdle {
		t.Fatalf("unexpected session view header: %+v", view1)
	}
	if len(view1.Actions) != 3 {
		t.Fatalf("action trace len = %d, want 3 (read/edit/write)", len(view1.Actions))
	}
	if gotProj, ok := svc.ResolveSessionProjectID(ctx, sub1.SessionID); !ok || gotProj != "CT-26114" {
		t.Fatalf("ResolveSessionProjectID(%s) = (%q, %t), want (CT-26114, true)", sub1.SessionID, gotProj, ok)
	}

	clockMu.Lock()
	clockNow = clockNow.Add(5 * time.Minute)
	clockMu.Unlock()

	sub2, err := svc.SubmitPrompt(ctx, PromptRequest{
		ProjectID:      "CT-26114",
		Prompt:         "再帮我口头总结一下邱主任最在意什么？",
		IdempotencyKey: "run-2-chat-only",
	})
	if err != nil {
		t.Fatalf("SubmitPrompt round 2: %v", err)
	}
	if sub2.SessionID != sub1.SessionID {
		t.Fatalf("expected same persistent session ID, got %s != %s", sub2.SessionID, sub1.SessionID)
	}
	_ = svcTestWaitEvent(t, sub, func(ev core.Event) bool {
		return ev.Type == core.EventRunFinished && ev.SessionID == sub2.SessionID && ev.RunID != fin1.RunID
	})

	diff2, err := svc.Workspace().ReadLastDiff("CT-26114")
	if err != nil {
		t.Fatalf("ReadLastDiff after pure chat: %v", err)
	}
	if diff2.ComputedAt != diff1.ComputedAt || !slices.Equal(diff2.DeliverablesUpdated, diff1.DeliverablesUpdated) {
		t.Fatalf("pure chat overwrote .last_diff.json: before=%+v after=%+v", diff1, diff2)
	}

	deadline := time.Now().Add(2 * time.Second)
	for len(svc.diffTracker.svcTrackedRunIDs()) > 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if leaked := svc.diffTracker.svcTrackedRunIDs(); len(leaked) != 0 {
		t.Fatalf("expected 0 tracked run snapshots after completion, leaked=%v", leaked)
	}
}

func TestServiceAbortFallbackSavesPartialDiffAndCleansSnapshots(t *testing.T) {
	dir := svcTestInitSeedDir(t)
	oldBoardTail, newBoardTail := svcTestNewBoardEditPayload(t, dir)

	mainReplay := model.NewReplayProvider([]model.ReplayTurn{
		svcTestToolUseTurn("tc_edit_abort", "edit", map[string]any{
			"path":     "projects/CT-26114/board.json",
			"old_text": oldBoardTail,
			"new_text": newBoardTail,
		}),
		{
			InitialDelay: 5 * time.Second,
			Events: []model.StreamEvent{
				{Type: model.StreamEventTextDelta, Delta: "should be aborted before emission"},
				{Type: model.StreamEventDone, StopReason: model.StopReasonStop},
			},
		},
	}, model.WithReplayName("gemini"))

	ctx := context.Background()
	svc, err := NewService(ctx, Config{
		DataDir:      dir,
		DisableEnv:   true,
		DefaultModel: DefaultGeminiModelRef,
		Providers:    map[string]model.Provider{ProviderIDGemini: mainReplay},
		PollInterval: 10 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}
	defer func() { _ = svc.Close() }()

	if err := svc.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}

	sub, err := svc.Events().Subscribe(ctx, core.SubscribeOptions{BufferSize: 128})
	if err != nil {
		t.Fatalf("Subscribe: %v", err)
	}
	defer func() { _ = sub.Close() }()

	submitted, err := svc.SubmitPrompt(ctx, PromptRequest{
		ProjectID:      "CT-26114",
		Prompt:         "先修改看板，然后继续分析",
		IdempotencyKey: "abort-partial-diff",
	})
	if err != nil {
		t.Fatalf("SubmitPrompt: %v", err)
	}

	svcTestWaitEvent(t, sub, func(ev core.Event) bool {
		return ev.Type == core.EventRunStepStarted && ev.SessionID == submitted.SessionID && ev.StepNo == 2
	})

	aborted, err := svc.AbortProject(ctx, "CT-26114")
	if err != nil {
		t.Fatalf("AbortProject: %v", err)
	}
	if !aborted {
		t.Fatalf("expected AbortProject to report aborted=true")
	}

	finEv := svcTestWaitEvent(t, sub, func(ev core.Event) bool {
		return ev.Type == core.EventRunFinished && ev.SessionID == submitted.SessionID
	})
	var runData core.RunEventData
	if err := json.Unmarshal(finEv.Data, &runData); err != nil {
		t.Fatalf("unmarshal RunEventData: %v", err)
	}
	if runData.Status != store.RunStatusAborted {
		t.Fatalf("run status = %s, want aborted", runData.Status)
	}

	deadline := time.Now().Add(3 * time.Second)
	var diff workspace.ProjectDiff
	for time.Now().Before(deadline) {
		var rerr error
		diff, rerr = svc.Workspace().ReadLastDiff("CT-26114")
		if rerr == nil && !svcDiffIsEmpty(diff) && len(svc.diffTracker.svcTrackedRunIDs()) == 0 {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if svcDiffIsEmpty(diff) {
		t.Fatalf("expected fallback diff after mid-run abort to be persisted")
	}
	if leaked := svc.diffTracker.svcTrackedRunIDs(); len(leaked) != 0 {
		t.Fatalf("expected 0 leaked snapshots after abort, got %v", leaked)
	}
}

func TestServiceModelRegistryDualProvidersAndModelSwitching(t *testing.T) {
	t.Run("dual_env_models_and_switching", func(t *testing.T) {
		dir := svcTestInitSeedDir(t)
		env := map[string]string{
			EnvGeminiAPIKey:   "test-gemini-secret-key",
			EnvDeepSeekAPIKey: "test-deepseek-secret-key",
		}
		ctx := context.Background()
		svc, err := NewService(ctx, Config{
			DataDir: dir,
			LookupEnv: func(k string) (string, bool) {
				v, ok := env[k]
				return v, ok
			},
		})
		if err != nil {
			t.Fatalf("NewService: %v", err)
		}
		defer func() { _ = svc.Close() }()

		models := svc.ListModels()
		refs := make([]string, 0, len(models))
		for _, m := range models {
			refs = append(refs, m.Ref)
		}
		wantRefs := []string{
			"gemini/gemini-helium",
			"gemini/gemini-4-neon",
			"gemini/gemini-4-carbon",
			"deepseek/deepseek-flash",
			"deepseek/deepseek-v4-pro",
		}
		if !slices.Equal(refs, wantRefs) {
			t.Fatalf("ListModels refs = %v, want %v", refs, wantRefs)
		}
		if svc.DefaultModel() != "gemini/gemini-helium" {
			t.Fatalf("DefaultModel = %q, want gemini/gemini-helium", svc.DefaultModel())
		}
		if svc.FirewallModel() != "gemini/gemini-helium" {
			t.Fatalf("FirewallModel = %q, want gemini/gemini-helium", svc.FirewallModel())
		}
		if svc.Reviewer() == nil {
			t.Fatalf("expected non-nil firewall reviewer when model provider is configured")
		}

		rawJSON, err := json.Marshal(models)
		if err != nil {
			t.Fatalf("marshal models: %v", err)
		}
		for _, secret := range []string{"test-gemini-secret-key", "test-deepseek-secret-key", "gemini-2.5", "deepseek-chat"} {
			if strings.Contains(string(rawJSON), secret) {
				t.Fatalf("ListModels JSON unexpectedly contains %q", secret)
			}
		}

		updated, err := svc.SetProjectModel(ctx, "CT-26114", "deepseek/deepseek-flash")
		if err != nil {
			t.Fatalf("SetProjectModel: %v", err)
		}
		if updated.ActiveModel != "deepseek/deepseek-flash" {
			t.Fatalf("updated ActiveModel = %q, want deepseek/deepseek-flash", updated.ActiveModel)
		}
		if updated.ThinkingLevel != model.ThinkingLevelMedium {
			t.Fatalf("updated ThinkingLevel = %q, want %q", updated.ThinkingLevel, model.ThinkingLevelMedium)
		}
		if _, ok := svc.Reviewer().(*guard.Decision2HybridReviewer); !ok {
			t.Fatalf("Reviewer type = %T, want *guard.Decision2HybridReviewer when GEMINI_API_KEY is active", svc.Reviewer())
		}
		view, err := svc.GetProjectSessionView(ctx, "CT-26114")
		if err != nil {
			t.Fatalf("GetProjectSessionView: %v", err)
		}
		if view.ActiveModel != "deepseek/deepseek-flash" {
			t.Fatalf("view ActiveModel = %q, want deepseek/deepseek-flash", view.ActiveModel)
		}

		for _, badRef := range []string{"", "gemini/gemini-2.5-pro", "openai/gpt-4o"} {
			if _, err := svc.SetProjectModel(ctx, "CT-26114", badRef); !errors.Is(err, ErrInvalidModel) {
				t.Fatalf("SetProjectModel(%q) err = %v, want ErrInvalidModel", badRef, err)
			}
		}
	})

	t.Run("deepseek_only_with_firewall_override", func(t *testing.T) {
		dir := svcTestInitSeedDir(t)
		env := map[string]string{
			EnvDeepSeekAPIKey: "ds-key",
			EnvFirewallModel:  "deepseek/deepseek-v4-pro",
		}
		svc, err := NewService(context.Background(), Config{
			DataDir: dir,
			LookupEnv: func(k string) (string, bool) {
				v, ok := env[k]
				return v, ok
			},
		})
		if err != nil {
			t.Fatalf("NewService: %v", err)
		}
		defer func() { _ = svc.Close() }()

		if svc.DefaultModel() != "deepseek/deepseek-flash" {
			t.Fatalf("DefaultModel = %q, want deepseek/deepseek-flash", svc.DefaultModel())
		}
		if svc.FirewallModel() != "deepseek/deepseek-v4-pro" {
			t.Fatalf("FirewallModel = %q, want deepseek/deepseek-v4-pro", svc.FirewallModel())
		}
	})

	t.Run("no_key_graceful_startup", func(t *testing.T) {
		dir := svcTestInitSeedDir(t)
		ctx := context.Background()
		env := map[string]string{
			EnvDefaultModel:  DefaultGeminiModelRef,
			EnvFirewallModel: ProviderIDGemini + "/" + ModelIDGeminiHelium,
		}
		svc, err := NewService(ctx, Config{
			DataDir: dir,
			LookupEnv: func(k string) (string, bool) {
				v, ok := env[k]
				return v, ok
			},
		})
		if err != nil {
			t.Fatalf("NewService without keys should succeed even with default/firewall env vars set, got %v", err)
		}
		defer func() { _ = svc.Close() }()

		if len(svc.ListModels()) != 0 {
			t.Fatalf("expected 0 models without keys, got %d", len(svc.ListModels()))
		}
		if svc.DefaultModel() != "" || svc.FirewallModel() != "" {
			t.Fatalf("expected empty default/firewall models, got %q / %q", svc.DefaultModel(), svc.FirewallModel())
		}
		if svc.Reviewer() != nil {
			t.Fatalf("expected nil reviewer when no provider configured")
		}

		view, err := svc.GetProjectSessionView(ctx, "CT-26114")
		if err != nil {
			t.Fatalf("GetProjectSessionView without keys: %v", err)
		}
		if view.SessionID == "" || view.Status != SessionStatusIdle {
			t.Fatalf("unexpected session view: %+v", view)
		}

		if _, err := svc.SubmitPrompt(ctx, PromptRequest{ProjectID: "CT-26114", Prompt: "hello"}); !errors.Is(err, ErrModelUnavailable) {
			t.Fatalf("SubmitPrompt without keys err = %v, want ErrModelUnavailable", err)
		}
		if _, err := svc.SetProjectModel(ctx, "CT-26114", DefaultGeminiModelRef); !errors.Is(err, ErrInvalidModel) {
			t.Fatalf("SetProjectModel without keys err = %v, want ErrInvalidModel", err)
		}
		_, err = svc.Guard().Write(ctx, guard.WriteRequest{
			RelPath: "projects/CT-26114/deliverables/person-qiu/测试草稿.md",
			Content: "# 测试\n\n内容\n",
		})
		if !errors.Is(err, guard.ErrReviewerUnavailable) {
			t.Fatalf("deliverable write without reviewer err = %v, want ErrReviewerUnavailable", err)
		}
	})

	t.Run("readonly_models_json_overlay", func(t *testing.T) {
		dir := svcTestInitSeedDir(t)
		modelsJSON := `{
  "version": 1,
  "favorites": ["gemini/gemini-4-carbon"],
  "providers": {
    "gemini": {
      "name": "Google Gemini Enterprise",
      "wire_api": "google-gemini",
      "models": [
        {
          "id": "gemini-4-neon",
          "display_name": "Gemini 4 Neon (Custom)",
          "supports_tools": true,
          "reasoning": true
        },
        {
          "id": "gemini-4-custom",
          "display_name": "Gemini 4 Custom",
          "supports_tools": true,
          "reasoning": false
        }
      ]
    }
  }
}`
		modelsPath := filepath.Join(dir, "models.json")
		if err := os.WriteFile(modelsPath, []byte(modelsJSON), 0o444); err != nil {
			t.Fatalf("write models.json: %v", err)
		}
		t.Cleanup(func() { _ = os.Chmod(modelsPath, 0o644) })

		svc, err := NewService(context.Background(), Config{
			DataDir:      dir,
			DisableEnv:   true,
			GeminiAPIKey: "fake-key",
		})
		if err != nil {
			t.Fatalf("NewService with models.json: %v", err)
		}
		defer func() { _ = svc.Close() }()

		var foundOverridden, foundCustom bool
		for _, m := range svc.ListModels() {
			if m.Ref == "gemini/gemini-4-neon" && m.DisplayName == "Gemini 4 Neon (Custom)" {
				foundOverridden = true
			}
			if m.Ref == "gemini/gemini-4-custom" && m.DisplayName == "Gemini 4 Custom" {
				foundCustom = true
			}
		}
		if !foundOverridden || !foundCustom {
			t.Fatalf("models.json overlay missing expected models: %+v", svc.ListModels())
		}

		afterBytes, err := os.ReadFile(modelsPath)
		if err != nil {
			t.Fatalf("read models.json: %v", err)
		}
		if string(afterBytes) != modelsJSON {
			t.Fatalf("models.json was unexpectedly modified")
		}
	})

	t.Run("wire_observer_http_firewall_redaction", func(t *testing.T) {
		dir := svcTestInitSeedDir(t)
		verdictJSON := svcTestFirewallPassJSON()
		ssePayload := fmt.Sprintf("data: %s\n\ndata: [DONE]\n\n",
			svcTestMustMarshalJSON(t, map[string]any{
				"id":     "chatcmpl-fw-1",
				"object": "chat.completion.chunk",
				"choices": []map[string]any{
					{
						"index": 0,
						"delta": map[string]any{
							"role":    "assistant",
							"content": verdictJSON,
						},
						"finish_reason": "stop",
					},
				},
			}),
		)
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(ssePayload))
		}))
		defer srv.Close()

		var (
			obsMu  sync.Mutex
			events []model.WireRequestEvent
		)
		obs := model.WireObserverFunc(func(_ context.Context, ev model.WireRequestEvent) {
			obsMu.Lock()
			events = append(events, ev.Clone())
			obsMu.Unlock()
		})

		const secretAPIKey = "sk-deepseek-super-secret-token"
		svc, err := NewService(context.Background(), Config{
			DataDir:         dir,
			DisableEnv:      true,
			DeepSeekAPIKey:  secretAPIKey,
			DeepSeekBaseURL: srv.URL,
			WireObservers:   []model.WireObserver{obs},
		})
		if err != nil {
			t.Fatalf("NewService: %v", err)
		}
		defer func() { _ = svc.Close() }()

		_, err = svc.Guard().Write(context.Background(), guard.WriteRequest{
			RelPath: "projects/CT-26114/deliverables/person-qiu/节后复查安排.md",
			Content: "# 节后复查安排\n\n邱主任您好，拟于节后按计划开展迎水面复查，请确认到场时间。\n",
		})
		if err != nil {
			t.Fatalf("Guard.Write via HTTP firewall: %v", err)
		}

		obsMu.Lock()
		defer obsMu.Unlock()
		if len(events) != 1 {
			t.Fatalf("WireObserver event count = %d, want 1", len(events))
		}
		if strings.Contains(fmt.Sprintf("%+v", events[0].Headers), secretAPIKey) {
			t.Fatalf("WireObserver leaked Authorization key in headers: %+v", events[0].Headers)
		}
		if string(events[0].Purpose) != "firewall_review" {
			t.Fatalf("WireObserver purpose = %q, want firewall_review", events[0].Purpose)
		}
	})
}

func TestServiceGlobalReset(t *testing.T) {
	dir := svcTestInitSeedDir(t)
	oldBoardTail, newBoardTail := svcTestNewBoardEditPayload(t, dir)

	mainReplay := model.NewReplayProvider([]model.ReplayTurn{
		svcTestToolUseTurn("tc_reset_edit", "edit", map[string]any{
			"path":     "projects/CT-26114/board.json",
			"old_text": oldBoardTail,
			"new_text": newBoardTail,
		}),
		svcTestTextTurn("已完成看板更新。"),
		{
			InitialDelay: 5 * time.Second,
			Events: []model.StreamEvent{
				{Type: model.StreamEventTextDelta, Delta: "should be aborted by Reset"},
				{Type: model.StreamEventDone, StopReason: model.StopReasonStop},
			},
		},
		svcTestTextTurn("重置后的全新会话运行正常。"),
	}, model.WithReplayName("gemini"))

	ctx := context.Background()
	svc, err := NewService(ctx, Config{
		DataDir:      dir,
		DisableEnv:   true,
		DefaultModel: DefaultGeminiModelRef,
		Providers:    map[string]model.Provider{ProviderIDGemini: mainReplay},
		PollInterval: 10 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}
	defer func() { _ = svc.Close() }()

	if err := svc.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}

	sub, err := svc.Events().Subscribe(ctx, core.SubscribeOptions{BufferSize: 128})
	if err != nil {
		t.Fatalf("Subscribe: %v", err)
	}
	defer func() { _ = sub.Close() }()

	if _, err := svc.Workspace().CreateProject(workspace.CreateProjectInput{
		ID:        "CT-99999",
		Name:      "临时测试项目",
		ClientOrg: "临时业主",
		Stage:     "初访",
		Summary:   "测试全局重置清理",
	}); err != nil {
		t.Fatalf("CreateProject: %v", err)
	}

	sub1, err := svc.SubmitPrompt(ctx, PromptRequest{
		ProjectID:      "CT-26114",
		Prompt:         "请新增一条待办",
		IdempotencyKey: "pre-reset-run-1",
	})
	if err != nil {
		t.Fatalf("SubmitPrompt CT-26114: %v", err)
	}
	svcTestWaitEvent(t, sub, func(ev core.Event) bool {
		return ev.Type == core.EventRunFinished && ev.SessionID == sub1.SessionID
	})

	sub2, err := svc.SubmitPrompt(ctx, PromptRequest{
		ProjectID:      "CT-26107",
		Prompt:         "开始长耗时分析",
		IdempotencyKey: "pre-reset-run-2-active",
	})
	if err != nil {
		t.Fatalf("SubmitPrompt CT-26107: %v", err)
	}
	svcTestWaitEvent(t, sub, func(ev core.Event) bool {
		return ev.Type == core.EventRunStepStarted && ev.SessionID == sub2.SessionID
	})

	resetCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if err := svc.Reset(resetCtx); err != nil {
		t.Fatalf("Reset: %v", err)
	}

	if _, err := svc.Workspace().ReadProject("CT-99999"); !errors.Is(err, workspace.ErrNotFound) {
		t.Fatalf("expected CT-99999 removed after Reset, got err=%v", err)
	}
	projects, err := svc.Workspace().ListProjects()
	if err != nil {
		t.Fatalf("ListProjects: %v", err)
	}
	if len(projects) != 3 {
		t.Fatalf("project count after Reset = %d, want 3", len(projects))
	}

	board, err := svc.Workspace().ReadBoard("CT-26114")
	if err != nil {
		t.Fatalf("ReadBoard after Reset: %v", err)
	}
	for _, item := range board.Items {
		if item.ID == "bi-qiu-post-holiday-roster" {
			t.Fatalf("expected board.json edit to be reverted by Reset")
		}
	}
	if _, err := svc.Workspace().ReadLastDiff("CT-26114"); !errors.Is(err, workspace.ErrNotFound) {
		t.Fatalf("expected .last_diff.json absent after Reset, got err=%v", err)
	}

	for _, table := range []string{"projects", "sessions", "runs", "messages", "actions", "event_inbox"} {
		var count int
		if err := svc.store.DB().QueryRowContext(ctx, "SELECT COUNT(*) FROM "+table).Scan(&count); err != nil {
			t.Fatalf("count %s: %v", table, err)
		}
		if count != 0 {
			t.Fatalf("table %s has %d rows after Reset, want 0", table, count)
		}
	}

	viewAfter, err := svc.GetProjectSessionView(ctx, "CT-26114")
	if err != nil {
		t.Fatalf("GetProjectSessionView after Reset: %v", err)
	}
	if viewAfter.SessionID == sub1.SessionID {
		t.Fatalf("expected brand-new session ID after Reset, got old %s", viewAfter.SessionID)
	}
	if len(viewAfter.Messages) != 0 || len(viewAfter.Actions) != 0 || viewAfter.Status != SessionStatusIdle {
		t.Fatalf("expected clean session view after Reset, got %+v", viewAfter)
	}

	sub3, err := svc.SubmitPrompt(ctx, PromptRequest{
		ProjectID:      "CT-26114",
		Prompt:         "重置后测试发言",
		IdempotencyKey: "post-reset-run-3",
	})
	if err != nil {
		t.Fatalf("SubmitPrompt after Reset: %v", err)
	}
	svcTestWaitEvent(t, sub, func(ev core.Event) bool {
		return ev.Type == core.EventRunFinished && ev.SessionID == sub3.SessionID
	})
	viewPostRun, err := svc.GetProjectSessionView(ctx, "CT-26114")
	if err != nil {
		t.Fatalf("GetProjectSessionView post-reset run: %v", err)
	}
	if len(viewPostRun.Messages) != 2 {
		t.Fatalf("post-reset run message count = %d, want 2", len(viewPostRun.Messages))
	}
}

func TestServiceSessionIdempotencyAndErrors(t *testing.T) {
	dir := svcTestInitSeedDir(t)
	ctx := context.Background()
	mainReplay := model.NewReplayProvider([]model.ReplayTurn{
		svcTestTextTurn("ok"),
	}, model.WithReplayName("gemini"))

	svc, err := NewService(ctx, Config{
		DataDir:      dir,
		DisableEnv:   true,
		DefaultModel: DefaultGeminiModelRef,
		Providers:    map[string]model.Provider{ProviderIDGemini: mainReplay},
	})
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}

	if _, err := svc.EnsureProjectSession(ctx, "CT-MISSING"); !errors.Is(err, workspace.ErrNotFound) {
		t.Fatalf("EnsureProjectSession missing err = %v, want ErrNotFound", err)
	}
	if _, err := svc.SetProjectModel(ctx, "CT-MISSING", DefaultGeminiModelRef); !errors.Is(err, workspace.ErrNotFound) {
		t.Fatalf("SetProjectModel missing err = %v, want ErrNotFound", err)
	}
	if _, err := svc.SubmitPrompt(ctx, PromptRequest{ProjectID: "CT-MISSING", Prompt: "hi"}); !errors.Is(err, workspace.ErrNotFound) {
		t.Fatalf("SubmitPrompt missing err = %v, want ErrNotFound", err)
	}
	if _, err := svc.AbortProject(ctx, "CT-MISSING"); !errors.Is(err, workspace.ErrNotFound) {
		t.Fatalf("AbortProject missing err = %v, want ErrNotFound", err)
	}
	if _, err := svc.GetProjectSessionView(ctx, "CT-MISSING"); !errors.Is(err, workspace.ErrNotFound) {
		t.Fatalf("GetProjectSessionView missing err = %v, want ErrNotFound", err)
	}

	if _, err := svc.SubmitPrompt(ctx, PromptRequest{ProjectID: "CT-26114", Prompt: "   \n\t "}); !errors.Is(err, ErrEmptyPrompt) {
		t.Fatalf("SubmitPrompt blank err = %v, want ErrEmptyPrompt", err)
	}

	const callers = 8
	ids := make([]string, callers)
	errs := make([]error, callers)
	var wg sync.WaitGroup
	for i := range callers {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			sess, serr := svc.EnsureProjectSession(ctx, "CT-26114")
			ids[idx] = sess.ID
			errs[idx] = serr
		}(i)
	}
	wg.Wait()
	for i := range callers {
		if errs[i] != nil {
			t.Fatalf("EnsureProjectSession[%d]: %v", i, errs[i])
		}
		if ids[i] == "" || ids[i] != ids[0] {
			t.Fatalf("EnsureProjectSession[%d] ID = %q, want %q", i, ids[i], ids[0])
		}
	}

	first, err := svc.SubmitPrompt(ctx, PromptRequest{
		ProjectID:      "CT-26114",
		Prompt:         "幂等测试消息",
		IdempotencyKey: "dup-key-1",
	})
	if err != nil {
		t.Fatalf("SubmitPrompt first: %v", err)
	}
	second, err := svc.SubmitPrompt(ctx, PromptRequest{
		ProjectID:      "CT-26114",
		Prompt:         "幂等测试消息",
		IdempotencyKey: "dup-key-1",
	})
	if err != nil {
		t.Fatalf("SubmitPrompt second: %v", err)
	}
	if first.Deduplicated || !second.Deduplicated || first.EventID != second.EventID {
		t.Fatalf("unexpected deduplication result: first=%+v second=%+v", first, second)
	}

	aborted, err := svc.AbortProject(ctx, "CT-26114")
	if err != nil || !aborted {
		t.Fatalf("AbortProject with pending inbox = (%t, %v), want (true, nil)", aborted, err)
	}
	abortedAgain, err := svc.AbortProject(ctx, "CT-26114")
	if err != nil || abortedAgain {
		t.Fatalf("AbortProject idle = (%t, %v), want (false, nil)", abortedAgain, err)
	}

	if err := svc.Close(); err != nil {
		t.Fatalf("Close first: %v", err)
	}
	if err := svc.Close(); err != nil {
		t.Fatalf("Close second: %v", err)
	}
	if _, err := svc.EnsureProjectSession(ctx, "CT-26114"); !errors.Is(err, ErrServiceClosed) {
		t.Fatalf("EnsureProjectSession after Close err = %v, want ErrServiceClosed", err)
	}
	if err := svc.Reset(ctx); !errors.Is(err, ErrServiceClosed) {
		t.Fatalf("Reset after Close err = %v, want ErrServiceClosed", err)
	}
}

type svcTestGatedProvider struct {
	mu      sync.Mutex
	started chan struct{}
	release chan struct{}
	calls   int
}

func (p *svcTestGatedProvider) Name() string { return ProviderIDGemini }

func (p *svcTestGatedProvider) Stream(_ context.Context, _ *model.GenerateRequest) (<-chan model.StreamEvent, error) {
	p.mu.Lock()
	p.calls++
	callNo := p.calls
	p.mu.Unlock()

	if callNo == 1 {
		close(p.started)
		<-p.release
		return nil, context.Canceled
	}
	ch := make(chan model.StreamEvent, 2)
	ch <- model.StreamEvent{Type: model.StreamEventTextDelta, Delta: "reset rollback recovered"}
	ch <- model.StreamEvent{Type: model.StreamEventDone, StopReason: model.StopReasonStop}
	close(ch)
	return ch, nil
}

func TestServiceWatcherResubscribesAfterSlowConsumerEviction(t *testing.T) {
	dir := svcTestInitSeedDir(t)
	oldBoardTail, newBoardTail := svcTestNewBoardEditPayload(t, dir)

	mainReplay := model.NewReplayProvider([]model.ReplayTurn{
		svcTestToolUseTurn("tc_evict_edit", "edit", map[string]any{
			"path":     "projects/CT-26114/board.json",
			"old_text": oldBoardTail,
			"new_text": newBoardTail,
		}),
		{
			InitialDelay: 5 * time.Second,
			Events: []model.StreamEvent{
				{Type: model.StreamEventTextDelta, Delta: "aborted after resubscribe"},
				{Type: model.StreamEventDone, StopReason: model.StopReasonStop},
			},
		},
	}, model.WithReplayName(ProviderIDGemini))

	ctx := context.Background()
	svc, err := NewService(ctx, Config{
		DataDir:      dir,
		DisableEnv:   true,
		DefaultModel: DefaultGeminiModelRef,
		Providers:    map[string]model.Provider{ProviderIDGemini: mainReplay},
		PollInterval: 10 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}
	defer func() { _ = svc.Close() }()

	if err := svc.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}

	// Block the watcher inside svcHandleRunFinished while overflowing its bounded EventBus buffer (> 256).
	svc.diffTracker.mu.Lock()
	_, _ = svc.Events().Publish(core.Event{Type: core.EventRunFinished, RunID: "run_force_watcher_block"})
	time.Sleep(25 * time.Millisecond)
	for range svcEventWatchBuffer + 64 {
		_, _ = svc.Events().Publish(core.Event{
			Type: core.EventStreamEvent,
			Stream: &model.StreamEvent{
				Type:  model.StreamEventTextDelta,
				Delta: "x",
			},
		})
	}
	svc.diffTracker.mu.Unlock()
	time.Sleep(50 * time.Millisecond)

	sub, err := svc.Events().Subscribe(ctx, core.SubscribeOptions{BufferSize: 128})
	if err != nil {
		t.Fatalf("Subscribe: %v", err)
	}
	defer func() { _ = sub.Close() }()

	submitted, err := svc.SubmitPrompt(ctx, PromptRequest{
		ProjectID:      "CT-26114",
		Prompt:         "驱逐重连后测试中止兜底",
		IdempotencyKey: "after-eviction-abort",
	})
	if err != nil {
		t.Fatalf("SubmitPrompt: %v", err)
	}
	svcTestWaitEvent(t, sub, func(ev core.Event) bool {
		return ev.Type == core.EventRunStepStarted && ev.SessionID == submitted.SessionID && ev.StepNo == 2
	})

	if _, err := svc.AbortProject(ctx, "CT-26114"); err != nil {
		t.Fatalf("AbortProject: %v", err)
	}
	svcTestWaitEvent(t, sub, func(ev core.Event) bool {
		return ev.Type == core.EventRunFinished && ev.SessionID == submitted.SessionID
	})

	deadline := time.Now().Add(3 * time.Second)
	var diff workspace.ProjectDiff
	for time.Now().Before(deadline) {
		var rerr error
		diff, rerr = svc.Workspace().ReadLastDiff("CT-26114")
		if rerr == nil && !svcDiffIsEmpty(diff) && len(svc.diffTracker.svcTrackedRunIDs()) == 0 {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if svcDiffIsEmpty(diff) {
		t.Fatalf("expected re-subscribed watcher to persist fallback diff after eviction")
	}
	if leaked := svc.diffTracker.svcTrackedRunIDs(); len(leaked) != 0 {
		t.Fatalf("expected 0 leaked snapshots after re-subscribed watcher run, got %v", leaked)
	}
}

func TestServiceResetTimeoutResumesPausedSessions(t *testing.T) {
	dir := svcTestInitSeedDir(t)
	gated := &svcTestGatedProvider{
		started: make(chan struct{}),
		release: make(chan struct{}),
	}

	ctx := context.Background()
	svc, err := NewService(ctx, Config{
		DataDir:      dir,
		DisableEnv:   true,
		DefaultModel: DefaultGeminiModelRef,
		Providers:    map[string]model.Provider{ProviderIDGemini: gated},
		PollInterval: 10 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}
	defer func() { _ = svc.Close() }()

	if err := svc.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}

	sub, err := svc.Events().Subscribe(ctx, core.SubscribeOptions{BufferSize: 128})
	if err != nil {
		t.Fatalf("Subscribe: %v", err)
	}
	defer func() { _ = sub.Close() }()

	sub1, err := svc.SubmitPrompt(ctx, PromptRequest{
		ProjectID:      "CT-26114",
		Prompt:         "先启动一个阻塞中的任务",
		IdempotencyKey: "gated-run-1",
	})
	if err != nil {
		t.Fatalf("SubmitPrompt 1: %v", err)
	}
	<-gated.started

	shortCtx, cancel := context.WithTimeout(ctx, 40*time.Millisecond)
	defer cancel()
	if err := svc.Reset(shortCtx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Reset with short timeout err = %v, want DeadlineExceeded", err)
	}

	close(gated.release)
	svcTestWaitEvent(t, sub, func(ev core.Event) bool {
		return ev.Type == core.EventRunFinished && ev.SessionID == sub1.SessionID
	})

	sub2, err := svc.SubmitPrompt(ctx, PromptRequest{
		ProjectID:      "CT-26114",
		Prompt:         "重置失败回滚后继续对话",
		IdempotencyKey: "post-timeout-run-2",
	})
	if err != nil {
		t.Fatalf("SubmitPrompt 2 after failed Reset: %v", err)
	}
	svcTestWaitEvent(t, sub, func(ev core.Event) bool {
		return ev.Type == core.EventRunFinished && ev.SessionID == sub2.SessionID
	})

	view, err := svc.GetProjectSessionView(ctx, "CT-26114")
	if err != nil {
		t.Fatalf("GetProjectSessionView: %v", err)
	}
	if view.Status != SessionStatusIdle || len(view.Runs) < 2 {
		t.Fatalf("expected resumed session to complete run 2, got view=%+v", view)
	}
}

func TestServiceRestartSwappedProviderFallsBackModel(t *testing.T) {
	dir := svcTestInitSeedDir(t)
	ctx := context.Background()

	svc1, err := NewService(ctx, Config{
		DataDir:      dir,
		DisableEnv:   true,
		GeminiAPIKey: "fake-gemini-key",
	})
	if err != nil {
		t.Fatalf("NewService 1: %v", err)
	}
	sess1, err := svc1.EnsureProjectSession(ctx, "CT-26114")
	if err != nil {
		t.Fatalf("EnsureProjectSession 1: %v", err)
	}
	if sess1.ActiveModel != DefaultGeminiModelRef {
		t.Fatalf("initial ActiveModel = %q, want %q", sess1.ActiveModel, DefaultGeminiModelRef)
	}
	if err := svc1.Close(); err != nil {
		t.Fatalf("Close 1: %v", err)
	}

	dsReplay := model.NewReplayProvider([]model.ReplayTurn{
		svcTestTextTurn("DeepSeek 自动回退接管成功。"),
	}, model.WithReplayName(ProviderIDDeepSeek))

	svc2, err := NewService(ctx, Config{
		DataDir:      dir,
		DisableEnv:   true,
		Providers:    map[string]model.Provider{ProviderIDDeepSeek: dsReplay},
		PollInterval: 10 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("NewService 2: %v", err)
	}
	if err := svc2.Start(ctx); err != nil {
		t.Fatalf("Start 2: %v", err)
	}

	view2, err := svc2.GetProjectSessionView(ctx, "CT-26114")
	if err != nil {
		t.Fatalf("GetProjectSessionView 2: %v", err)
	}
	if view2.ActiveModel != DefaultDeepSeekModelRef {
		t.Fatalf("fallback ActiveModel = %q, want %q", view2.ActiveModel, DefaultDeepSeekModelRef)
	}

	sub, err := svc2.Events().Subscribe(ctx, core.SubscribeOptions{BufferSize: 64})
	if err != nil {
		t.Fatalf("Subscribe 2: %v", err)
	}
	submitted, err := svc2.SubmitPrompt(ctx, PromptRequest{
		ProjectID:      "CT-26114",
		Prompt:         "换 Key 重启后发消息",
		IdempotencyKey: "after-key-swap",
	})
	if err != nil {
		t.Fatalf("SubmitPrompt 2: %v", err)
	}
	svcTestWaitEvent(t, sub, func(ev core.Event) bool {
		return ev.Type == core.EventRunFinished && ev.SessionID == submitted.SessionID
	})
	_ = sub.Close()
	if err := svc2.Close(); err != nil {
		t.Fatalf("Close 2: %v", err)
	}

	svc3, err := NewService(ctx, Config{
		DataDir:    dir,
		DisableEnv: true,
	})
	if err != nil {
		t.Fatalf("NewService 3: %v", err)
	}
	defer func() { _ = svc3.Close() }()

	view3, err := svc3.GetProjectSessionView(ctx, "CT-26114")
	if err != nil {
		t.Fatalf("GetProjectSessionView 3: %v", err)
	}
	if view3.ActiveModel != "" {
		t.Fatalf("expected empty ActiveModel in no-key mode, got %q", view3.ActiveModel)
	}
}

func TestServiceQueuedStatusAndModelsFileHardening(t *testing.T) {
	t.Run("queued_inbox_shows_running_until_aborted", func(t *testing.T) {
		dir := svcTestInitSeedDir(t)
		ctx := context.Background()
		replay := model.NewReplayProvider([]model.ReplayTurn{
			svcTestTextTurn("should never run"),
		}, model.WithReplayName(ProviderIDGemini))

		svc, err := NewService(ctx, Config{
			DataDir:      dir,
			DisableEnv:   true,
			DefaultModel: DefaultGeminiModelRef,
			Providers:    map[string]model.Provider{ProviderIDGemini: replay},
		})
		if err != nil {
			t.Fatalf("NewService: %v", err)
		}
		defer func() { _ = svc.Close() }()

		if _, err := svc.SubmitPrompt(ctx, PromptRequest{
			ProjectID:      "CT-26114",
			Prompt:         "排队中的消息",
			IdempotencyKey: "queued-only-1",
		}); err != nil {
			t.Fatalf("SubmitPrompt: %v", err)
		}

		queuedView, err := svc.GetProjectSessionView(ctx, "CT-26114")
		if err != nil {
			t.Fatalf("GetProjectSessionView queued: %v", err)
		}
		if queuedView.Status != SessionStatusRunning {
			t.Fatalf("queued Status = %q, want %q", queuedView.Status, SessionStatusRunning)
		}

		aborted, err := svc.AbortProject(ctx, "CT-26114")
		if err != nil || !aborted {
			t.Fatalf("AbortProject queued = (%t, %v), want (true, nil)", aborted, err)
		}

		idleView, err := svc.GetProjectSessionView(ctx, "CT-26114")
		if err != nil {
			t.Fatalf("GetProjectSessionView after abort: %v", err)
		}
		if idleView.Status != SessionStatusIdle {
			t.Fatalf("Status after canceling queued prompt = %q, want %q", idleView.Status, SessionStatusIdle)
		}
	})

	t.Run("default_models_json_symlink_rejected_and_missing_not_created", func(t *testing.T) {
		dir := svcTestInitSeedDir(t)
		ctx := context.Background()

		svc, err := NewService(ctx, Config{DataDir: dir, DisableEnv: true})
		if err != nil {
			t.Fatalf("NewService without models.json: %v", err)
		}
		_ = svc.Close()
		if _, err := os.Lstat(filepath.Join(dir, "models.json")); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("expected missing models.json not to be created, stat err=%v", err)
		}

		outside := filepath.Join(t.TempDir(), "outside-models.json")
		if err := os.WriteFile(outside, []byte(`{"version":1,"providers":{}}`), 0o600); err != nil {
			t.Fatalf("write outside file: %v", err)
		}
		if err := os.Symlink(outside, filepath.Join(dir, "models.json")); err != nil {
			t.Fatalf("symlink models.json: %v", err)
		}
		if _, err := NewService(ctx, Config{DataDir: dir, DisableEnv: true}); err == nil {
			t.Fatalf("expected symlink default models.json to be rejected")
		}
	})
}

func svcTestMustMarshalJSON(t *testing.T, v any) string {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}
	return string(raw)
}

func TestServiceSameStepFailedRuleDefersDeliverable(t *testing.T) {
	dir := svcTestInitSeedDir(t)
	mgr, err := workspace.New(dir)
	if err != nil {
		t.Fatalf("workspace.New: %v", err)
	}

	people, err := mgr.ReadPeople("CT-26114")
	if err != nil {
		t.Fatalf("ReadPeople: %v", err)
	}
	badPeople := people
	badPeople.People = slices.Clone(people.People)
	badQiu := badPeople.People[0]
	badQiu.Boundaries = append(slices.Clone(badQiu.Boundaries), workspace.RuleItem{
		ID:      "rule-qiu-new-redline",
		Level:   workspace.RuleLevelRedline,
		Content: "严禁承诺本周五前直发初版清单",
		Evidence: []workspace.EvidenceRef{
			{SourcePath: "sources/01-visit-notes.md", Quote: "这段原话在原始资料里根本不存在"},
		},
	})
	badPeople.People[0] = badQiu
	badPeopleJSON, err := json.MarshalIndent(badPeople, "", "  ")
	if err != nil {
		t.Fatalf("MarshalIndent badPeople: %v", err)
	}

	const draftRelPath = "projects/CT-26114/deliverables/person-qiu/premature-draft.md"
	rawBadPeopleArg, _ := json.Marshal(map[string]any{
		"path":    "projects/CT-26114/people.json",
		"content": string(badPeopleJSON),
	})
	rawDraftArg, _ := json.Marshal(map[string]any{
		"path":    draftRelPath,
		"content": "# 待发草稿\n\n本周五前直发初版清单。\n",
	})

	mainReplay := model.NewReplayProvider([]model.ReplayTurn{
		{
			Events: []model.StreamEvent{
				{Type: model.StreamEventToolUseStart, ToolUseID: "tc_bad_people", ToolName: "write"},
				{Type: model.StreamEventToolUseDelta, ToolUseID: "tc_bad_people", Delta: string(rawBadPeopleArg)},
				{Type: model.StreamEventToolUseEnd, ToolUseID: "tc_bad_people", ToolName: "write", ToolInput: rawBadPeopleArg},
				{Type: model.StreamEventToolUseStart, ToolUseID: "tc_premature_draft", ToolName: "write"},
				{Type: model.StreamEventToolUseDelta, ToolUseID: "tc_premature_draft", Delta: string(rawDraftArg)},
				{Type: model.StreamEventToolUseEnd, ToolUseID: "tc_premature_draft", ToolName: "write", ToolInput: rawDraftArg},
				{Type: model.StreamEventDone, StopReason: model.StopReasonToolUse},
			},
		},
		svcTestTextTurn("检测到人物边界原话核对失败，草稿已自动延后提交。"),
	}, model.WithReplayName("gemini"))

	var firewallCalls int
	reviewer := guard.ReviewerFunc(func(context.Context, guard.FirewallReviewInput) (guard.FirewallVerdict, error) {
		firewallCalls++
		return guard.FirewallVerdict{Passed: true}, nil
	})

	ctx := context.Background()
	svc, err := NewService(ctx, Config{
		DataDir:          dir,
		DisableEnv:       true,
		DefaultModel:     DefaultGeminiModelRef,
		Providers:        map[string]model.Provider{ProviderIDGemini: mainReplay},
		FirewallReviewer: reviewer,
		PollInterval:     10 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}
	defer func() { _ = svc.Close() }()

	if err := svc.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}
	sub, err := svc.Events().Subscribe(ctx, core.SubscribeOptions{BufferSize: 128})
	if err != nil {
		t.Fatalf("Subscribe: %v", err)
	}
	defer func() { _ = sub.Close() }()

	submitted, err := svc.SubmitPrompt(ctx, PromptRequest{
		ProjectID:      "CT-26114",
		Prompt:         "追加红线并起草回复",
		IdempotencyKey: "same-step-rule-barrier",
	})
	if err != nil {
		t.Fatalf("SubmitPrompt: %v", err)
	}
	svcTestWaitEvent(t, sub, func(ev core.Event) bool {
		return ev.Type == core.EventRunFinished && ev.SessionID == submitted.SessionID
	})

	if firewallCalls != 0 {
		t.Fatalf("firewallCalls = %d, want 0 when same-step prerequisite rule mutation failed", firewallCalls)
	}
	absDraft, err := mgr.ResolvePath(draftRelPath)
	if err != nil {
		t.Fatalf("ResolvePath: %v", err)
	}
	if _, statErr := os.Stat(absDraft); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("expected deferred draft not to exist on disk, statErr=%v", statErr)
	}
	audits, err := mgr.ReadAudits("CT-26114")
	if err != nil {
		t.Fatalf("ReadAudits: %v", err)
	}
	if _, stamped := audits.Records["deliverables/person-qiu/premature-draft.md"]; stamped {
		t.Fatal("expected no audit stamp for deferred premature draft")
	}
}
