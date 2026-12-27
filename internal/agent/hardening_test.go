package agent

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/wax0629/cangting-agent/internal/guard"
	"github.com/wax0629/cangting-agent/internal/workspace"
	"github.com/wax0629/eri/pkg/core"
	"github.com/wax0629/eri/pkg/core/model"
	"github.com/wax0629/eri/pkg/core/store"
	"github.com/wax0629/eri/pkg/tools"
)

func TestHardeningStepBarrierDefersDeliverableScheduledBeforeRuleWrite(t *testing.T) {
	dir := svcTestInitSeedDir(t)
	mgr, err := workspace.New(dir)
	if err != nil {
		t.Fatalf("workspace.New: %v", err)
	}
	origPeople, err := mgr.ReadPeople("CT-26114")
	if err != nil {
		t.Fatalf("ReadPeople: %v", err)
	}
	updatedPeople := origPeople
	for i := range updatedPeople.People {
		if updatedPeople.People[i].ID == "person-qiu" {
			updatedPeople.People[i].Boundaries = append(updatedPeople.People[i].Boundaries, workspace.RuleItem{
				ID:      "rule-qiu-no-friday-promise",
				Level:   workspace.RuleLevelRedline,
				Content: "禁止承诺本周五前直发初版清单",
				Evidence: []workspace.EvidenceRef{
					{SourcePath: "sources/2026-12-22_1709_微信-邱主任.md", Quote: "周四我们交接班碰一下"},
				},
			})
		}
	}
	peopleRaw, _ := json.MarshalIndent(updatedPeople, "", "  ")

	const draftRel = "projects/CT-26114/deliverables/person-qiu/reverse-order-draft.md"
	draftInput := mustMarshalJSON(t, map[string]any{
		"path":    draftRel,
		"content": "# 初版清单\n\n本周五前直发初版清单。\n",
	})
	peopleInput := mustMarshalJSON(t, map[string]any{
		"path":    "projects/CT-26114/people.json",
		"content": string(peopleRaw),
	})
	step1Turn := model.ReplayTurn{
		Events: []model.StreamEvent{
			{Type: model.StreamEventToolUseStart, ToolUseID: "tc_draft_first", ToolName: "write"},
			{Type: model.StreamEventToolUseDelta, ToolUseID: "tc_draft_first", Delta: string(draftInput)},
			{Type: model.StreamEventToolUseEnd, ToolUseID: "tc_draft_first", ToolName: "write", ToolInput: draftInput},
			{Type: model.StreamEventToolUseStart, ToolUseID: "tc_people_second", ToolName: "write"},
			{Type: model.StreamEventToolUseDelta, ToolUseID: "tc_people_second", Delta: string(peopleInput)},
			{Type: model.StreamEventToolUseEnd, ToolUseID: "tc_people_second", ToolName: "write", ToolInput: peopleInput},
			{Type: model.StreamEventDone, StopReason: model.StopReasonToolUse},
		},
	}

	mainReplay := model.NewReplayProvider([]model.ReplayTurn{
		step1Turn,
		svcTestTextTurn("已先落盘新红线，草稿待下一步重审。"),
	}, model.WithReplayName(ProviderIDGemini))
	fwReplay := model.NewReplayProvider([]model.ReplayTurn{
		svcTestTextTurn(svcTestFirewallPassJSON()),
	}, model.WithReplayName("fw-unused"))

	ctx := context.Background()
	svc, err := NewService(ctx, Config{
		DataDir:          dir,
		DisableEnv:       true,
		DefaultModel:     DefaultGeminiModelRef,
		Providers:        map[string]model.Provider{ProviderIDGemini: mainReplay},
		FirewallProvider: fwReplay,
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
		Prompt:         "先起草清单并补充新红线",
		IdempotencyKey: "reverse-order-barrier",
	})
	if err != nil {
		t.Fatalf("SubmitPrompt: %v", err)
	}
	svcTestWaitEvent(t, sub, func(ev core.Event) bool {
		return ev.Type == core.EventRunFinished && ev.SessionID == submitted.SessionID
	})

	if _, rerr := mgr.ReadProjectMarkdown("CT-26114", "deliverables/person-qiu/reverse-order-draft.md"); !errors.Is(rerr, workspace.ErrNotFound) {
		t.Fatalf("deliverable written before same-step rule update must be deferred, read err=%v", rerr)
	}
	afterPeople, err := mgr.ReadPeople("CT-26114")
	if err != nil {
		t.Fatalf("ReadPeople after run: %v", err)
	}
	foundRule := false
	for _, p := range afterPeople.People {
		if p.ID == "person-qiu" {
			for _, b := range p.Boundaries {
				if b.ID == "rule-qiu-no-friday-promise" {
					foundRule = true
				}
			}
		}
	}
	if !foundRule {
		t.Fatal("expected same-step people.json rule write to still commit cleanly")
	}
}

func TestHardeningSessionBlocksCrossProjectWriteAllowsCrossProjectRead(t *testing.T) {
	dir := svcTestInitSeedDir(t)
	mgr, err := workspace.New(dir)
	if err != nil {
		t.Fatalf("workspace.New: %v", err)
	}
	origOtherAgentMD, err := mgr.ReadAgentMD("CT-26110")
	if err != nil {
		t.Fatalf("ReadAgentMD CT-26110: %v", err)
	}

	mainReplay := model.NewReplayProvider([]model.ReplayTurn{
		svcTestToolUseTurn("tc_read_other", "read", map[string]any{
			"path": "projects/CT-26110/AGENT.md",
		}),
		svcTestToolUseTurn("tc_write_other", "write", map[string]any{
			"path":    "projects/CT-26110/AGENT.md",
			"content": "# 被跨项目篡改\n",
		}),
		svcTestTextTurn("已完成检查。"),
	}, model.WithReplayName(ProviderIDGemini))

	ctx := context.Background()
	svc, err := NewService(ctx, Config{
		DataDir:      dir,
		DisableEnv:   true,
		DefaultModel: DefaultGeminiModelRef,
		Providers:    map[string]model.Provider{ProviderIDGemini: mainReplay},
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
		Prompt:         "读取并尝试修改 CT-26110",
		IdempotencyKey: "cross-project-write-guard",
	})
	if err != nil {
		t.Fatalf("SubmitPrompt: %v", err)
	}
	svcTestWaitEvent(t, sub, func(ev core.Event) bool {
		return ev.Type == core.EventRunFinished && ev.SessionID == submitted.SessionID
	})

	gotOther, err := mgr.ReadAgentMD("CT-26110")
	if err != nil {
		t.Fatalf("ReadAgentMD CT-26110 after run: %v", err)
	}
	if gotOther != origOtherAgentMD {
		t.Fatalf("CT-26110/AGENT.md was mutated from CT-26114 session!")
	}

	view, err := svc.GetProjectSessionView(ctx, "CT-26114")
	if err != nil {
		t.Fatalf("GetProjectSessionView: %v", err)
	}
	var readAccepted, writeBlocked bool
	for _, act := range view.Actions {
		if act.ToolUseID == "tc_read_other" && act.State == "ACCEPTED" && !act.ResultIsError {
			readAccepted = true
		}
		if act.ToolUseID == "tc_write_other" && act.State == "BLOCKED" && strings.Contains(act.ErrorMessage, "cross-project write is forbidden") {
			writeBlocked = true
		}
	}
	if !readAccepted || !writeBlocked {
		t.Fatalf("expected cross-project read ACCEPTED and write BLOCKED, got readAccepted=%t writeBlocked=%t actions=%+v", readAccepted, writeBlocked, view.Actions)
	}
}

func TestHardeningResetPreservesWorkspaceWhenStoreClearFails(t *testing.T) {
	dir := svcTestInitSeedDir(t)
	mgr, err := workspace.New(dir)
	if err != nil {
		t.Fatalf("workspace.New: %v", err)
	}
	const customMarker = "# 定制项目记忆，重置失败时不得丢失\n"
	if err := mgr.WriteAgentMD("CT-26114", customMarker); err != nil {
		t.Fatalf("WriteAgentMD: %v", err)
	}

	mainReplay := model.NewReplayProvider([]model.ReplayTurn{
		svcTestTextTurn("历史会话消息"),
	}, model.WithReplayName(ProviderIDGemini))

	ctx := context.Background()
	svc, err := NewService(ctx, Config{
		DataDir:      dir,
		DisableEnv:   true,
		DefaultModel: DefaultGeminiModelRef,
		Providers:    map[string]model.Provider{ProviderIDGemini: mainReplay},
	})
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}
	defer func() { _ = svc.Close() }()
	if err := svc.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}

	sub, err := svc.Events().Subscribe(ctx, core.SubscribeOptions{BufferSize: 64})
	if err != nil {
		t.Fatalf("Subscribe: %v", err)
	}
	defer func() { _ = sub.Close() }()

	submitted, err := svc.SubmitPrompt(ctx, PromptRequest{
		ProjectID:      "CT-26114",
		Prompt:         "先建立一条会话记录",
		IdempotencyKey: "reset-fail-setup",
	})
	if err != nil {
		t.Fatalf("SubmitPrompt: %v", err)
	}
	svcTestWaitEvent(t, sub, func(ev core.Event) bool {
		return ev.Type == core.EventRunFinished && ev.SessionID == submitted.SessionID
	})

	svc.clearStoreTablesFn = func(context.Context) error {
		return errors.New("injected sqlite clear failure")
	}

	if err := svc.Reset(ctx); err == nil || !strings.Contains(err.Error(), "injected sqlite clear failure") {
		t.Fatalf("Reset expected injected failure, got %v", err)
	}

	gotAgentMD, err := mgr.ReadAgentMD("CT-26114")
	if err != nil {
		t.Fatalf("ReadAgentMD after failed reset: %v", err)
	}
	if gotAgentMD != customMarker {
		t.Fatalf("workspace files must stay intact when store clear fails; got %q", gotAgentMD)
	}

	view, err := svc.GetProjectSessionView(ctx, "CT-26114")
	if err != nil {
		t.Fatalf("GetProjectSessionView after failed reset: %v", err)
	}
	if len(view.Messages) == 0 {
		t.Fatal("existing session should remain consistent when Reset failed before clearing DB")
	}
}

type writeAfterCommitGuard struct {
	*guard.Guard
	afterHook func()
}

func (w *writeAfterCommitGuard) Write(ctx context.Context, req guard.WriteRequest) (guard.MutationResult, error) {
	res, err := w.Guard.Write(ctx, req)
	if err == nil && w.afterHook != nil {
		w.afterHook()
	}
	return res, err
}

func (w *writeAfterCommitGuard) Edit(ctx context.Context, req guard.EditRequest) (guard.MutationResult, error) {
	res, err := w.Guard.Edit(ctx, req)
	if err == nil && w.afterHook != nil {
		w.afterHook()
	}
	return res, err
}

func TestHardeningWriteAndEditReturnGuardCommittedVersionNotConcurrentHumanVersion(t *testing.T) {
	dir := svcTestInitSeedDir(t)
	mgr, err := workspace.New(dir)
	if err != nil {
		t.Fatalf("workspace.New: %v", err)
	}
	g, err := guard.New(mgr, nil)
	if err != nil {
		t.Fatalf("guard.New: %v", err)
	}

	ctx := context.Background()
	humanEdited := "# 人工抢先保存的新版本\n"
	wrapped := &writeAfterCommitGuard{
		Guard: g,
		afterHook: func() {
			// Simulate a human edit landing immediately after Guard unlocks and before tool returns.
			_ = mgr.WriteAgentMD("CT-26114", humanEdited)
		},
	}
	adapter := &writeGuardAdapter{
		mgr:   mgr,
		guard: wrapped,
		locks: make(map[string]*sync.Mutex),
	}

	writeRes, err := adapter.WriteFile(ctx, tools.WriteFileRequest{
		Path:    "projects/CT-26114/AGENT.md",
		Content: "# AI 第一版\n",
	})
	if err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	if writeRes.Version == ComputeContentVersion(humanEdited) {
		t.Fatalf("WriteFile leaked concurrent human version %q instead of Guard's committed version", writeRes.Version)
	}

	// Second write using the version returned by WriteFile MUST conflict instead of overwriting humanEdited.
	if _, err := adapter.WriteFile(ctx, tools.WriteFileRequest{
		Path:            "projects/CT-26114/AGENT.md",
		Content:         "# AI 试图覆盖人工\n",
		ExpectedVersion: writeRes.Version,
	}); !errors.Is(err, tools.ErrVersionConflict) {
		t.Fatalf("second WriteFile using stale receipt = %v, want tools.ErrVersionConflict", err)
	}
	got, err := mgr.ReadAgentMD("CT-26114")
	if err != nil {
		t.Fatalf("ReadAgentMD: %v", err)
	}
	if got != humanEdited {
		t.Fatalf("human edit was overwritten! got %q", got)
	}
}

func TestHardeningScopedPolicyHookFailClosedWhenSessionUnresolved(t *testing.T) {
	dir := svcTestInitSeedDir(t)
	mgr, err := workspace.New(dir)
	if err != nil {
		t.Fatalf("workspace.New: %v", err)
	}
	g, err := guard.New(mgr, nil)
	if err != nil {
		t.Fatalf("guard.New: %v", err)
	}

	hook := NewScopedGuardPolicyHook(g, func(context.Context, string) (string, bool) {
		return "", false
	})

	for _, toolName := range []string{"write", "edit", "rm"} {
		t.Run(toolName, func(t *testing.T) {
			decision, err := hook.Evaluate(context.Background(), core.PolicyRequest{
				Call: core.Call{
					SessionID: "sess_unknown",
					ToolName:  toolName,
					Input:     mustMarshalJSON(t, map[string]any{"path": "projects/CT-26114/AGENT.md"}),
				},
			})
			if err != nil {
				t.Fatalf("hook.Evaluate: %v", err)
			}
			if !decision.IsDenied() {
				t.Fatalf("expected PolicyDeny when session project cannot be resolved, got %+v", decision)
			}
		})
	}
}

func TestHardeningContextBriefShowsStaleAuditAfterRuleChange(t *testing.T) {
	dir := svcTestInitSeedDir(t)
	mgr, err := workspace.New(dir)
	if err != nil {
		t.Fatalf("workspace.New: %v", err)
	}
	hook, err := NewWorkspaceContextHook(mgr)
	if err != nil {
		t.Fatalf("NewWorkspaceContextHook: %v", err)
	}
	meta, _ := json.Marshal(map[string]any{SessionMetadataKeyWorkspaceProjectID: "CT-26114"})
	sess := store.Session{ID: "sess_ctx", Metadata: meta}

	before, err := hook.BuildContext(context.Background(), core.ContextHookInput{Session: sess})
	if err != nil {
		t.Fatalf("BuildContext before: %v", err)
	}
	beforeText := strings.Join(before.Layer1Segments, "\n")
	if !strings.Contains(beforeText, "deliverables/person-qiu/复查配合资料与到场确认单.md") || !strings.Contains(beforeText, "[audit: pass]") {
		t.Fatalf("expected initial brief to show [audit: pass], got:\n%s", beforeText)
	}

	proj, err := mgr.ReadProject("CT-26114")
	if err != nil {
		t.Fatalf("ReadProject: %v", err)
	}
	proj.Guardrails = append(proj.Guardrails, workspace.RuleItem{
		ID:      "gr-new-brief-stale",
		Level:   workspace.RuleLevelRedline,
		Content: "禁止向邱主任提及未定方案",
	})
	if err := mgr.SaveProject("CT-26114", proj); err != nil {
		t.Fatalf("SaveProject: %v", err)
	}

	after, err := hook.BuildContext(context.Background(), core.ContextHookInput{Session: sess})
	if err != nil {
		t.Fatalf("BuildContext after: %v", err)
	}
	afterText := strings.Join(after.Layer1Segments, "\n")
	if !strings.Contains(afterText, "[audit: stale") {
		t.Fatalf("expected brief after adding project guardrail to mark deliverable [audit: stale], got:\n%s", afterText)
	}
	if strings.Contains(afterText, "复查配合资料与到场确认单.md") && strings.Contains(afterText, "[audit: pass]") {
		t.Fatalf("brief must not keep [audit: pass] after project rule change:\n%s", afterText)
	}
}

func mustMarshalJSON(t *testing.T, v any) json.RawMessage {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}
	return raw
}
