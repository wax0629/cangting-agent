package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wax0629/cangting-agent/internal/guard"
	"github.com/wax0629/cangting-agent/internal/workspace"
	"github.com/wax0629/cangting-agent/internal/workspace/seed"
	"github.com/wax0629/eri/pkg/core"
	"github.com/wax0629/eri/pkg/tools"
)

const (
	writeTestProjectID      = "CT-26114"
	writeTestExistingSource = "projects/CT-26114/sources/2026-12-22_1709_微信-邱主任.md"
)

type writeTestGuard struct {
	*guard.Guard
	mgr *workspace.Manager
}

func (g *writeTestGuard) CheckDeleteAllowed(relPath string) error {
	projectID, projectRel, err := rmClassifyTestTarget(relPath)
	if err != nil {
		return err
	}
	absPath, err := g.mgr.ResolvePath(relPath)
	if err != nil {
		return fmt.Errorf("%w: %w", guard.ErrReadOnlyTarget, err)
	}
	info, err := os.Stat(absPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("%w: %s", workspace.ErrNotFound, relPath)
		}
		return err
	}
	if info.IsDir() {
		return fmt.Errorf("%w: %s is a directory", guard.ErrReadOnlyTarget, relPath)
	}
	_ = projectID
	_ = projectRel
	return nil
}

func (g *writeTestGuard) Delete(ctx context.Context, relPath string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := g.CheckDeleteAllowed(relPath); err != nil {
		return err
	}
	projectID, projectRel, err := rmClassifyTestTarget(relPath)
	if err != nil {
		return err
	}
	board, err := g.mgr.ReadBoard(projectID)
	if err != nil && !errors.Is(err, workspace.ErrNotFound) {
		return err
	}
	if err == nil {
		for _, item := range board.Items {
			if item.DeliverablePath == projectRel {
				return fmt.Errorf(
					"%w: %s is still referenced by board.json item %q; clear deliverable_path first",
					guard.ErrValidationFailed, relPath, item.ID,
				)
			}
		}
	}
	if err := g.mgr.DeleteProjectMarkdown(projectID, projectRel); err != nil {
		return err
	}
	audits, err := g.mgr.ReadAudits(projectID)
	if err == nil && audits.Records != nil {
		if _, ok := audits.Records[projectRel]; ok {
			delete(audits.Records, projectRel)
			if saveErr := g.mgr.SaveAudits(projectID, audits); saveErr != nil {
				return saveErr
			}
		}
	}
	return nil
}

func rmClassifyTestTarget(relPath string) (projectID, projectRel string, err error) {
	parts := strings.Split(relPath, "/")
	if len(parts) < 3 || parts[0] != "projects" {
		return "", "", fmt.Errorf("%w: %s cannot be deleted", guard.ErrReadOnlyTarget, relPath)
	}
	if parts[2] == "sources" {
		return "", "", fmt.Errorf("%w: raw source %s cannot be deleted", guard.ErrSourceImmutable, relPath)
	}
	if len(parts) == 5 && parts[2] == "deliverables" && strings.HasSuffix(parts[4], ".md") && !strings.HasPrefix(parts[4], ".") {
		return parts[1], path.Join(parts[2:]...), nil
	}
	return "", "", fmt.Errorf("%w: %s is not a deliverable draft", guard.ErrReadOnlyTarget, relPath)
}

type writeTestEnv struct {
	mgr       *workspace.Manager
	guard     *writeTestGuard
	writeTool core.Tool
	editTool  core.Tool
	rmTool    core.Tool
	policy    core.PolicyHook
}

func writeNewTestEnv(t *testing.T, reviewer guard.Reviewer) writeTestEnv {
	t.Helper()

	dir := t.TempDir()
	if _, err := seed.EnsureInitialized(dir); err != nil {
		t.Fatalf("seed workspace: %v", err)
	}
	mgr, err := workspace.New(dir)
	if err != nil {
		t.Fatalf("workspace.New: %v", err)
	}
	if reviewer == nil {
		reviewer = guard.ReviewerFunc(func(_ context.Context, _ guard.FirewallReviewInput) (guard.FirewallVerdict, error) {
			return guard.FirewallVerdict{
				Passed: true,
				Checks: []workspace.FirewallRuleCheck{
					{RuleID: "rule-qiu-no-16w-framework", RuleSummary: "不提16万与维修框架", Passed: true},
				},
			}, nil
		})
	}
	realGuard, err := guard.New(mgr, reviewer, guard.WithClock(func() time.Time {
		return time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)
	}))
	if err != nil {
		t.Fatalf("guard.New: %v", err)
	}
	wrapped := &writeTestGuard{Guard: realGuard, mgr: mgr}
	mutTools, err := NewMutatingTools(mgr, wrapped)
	if err != nil {
		t.Fatalf("NewMutatingTools: %v", err)
	}
	if len(mutTools) != 3 {
		t.Fatalf("NewMutatingTools len = %d, want 3", len(mutTools))
	}
	return writeTestEnv{
		mgr:       mgr,
		guard:     wrapped,
		writeTool: mutTools[0],
		editTool:  mutTools[1],
		rmTool:    mutTools[2],
		policy:    NewGuardPolicyHook(wrapped),
	}
}

func writeReadDiskFile(t *testing.T, mgr *workspace.Manager, relPath string) string {
	t.Helper()
	abs, err := mgr.ResolvePath(relPath)
	if err != nil {
		t.Fatalf("ResolvePath(%q): %v", relPath, err)
	}
	data, err := os.ReadFile(abs)
	if err != nil {
		t.Fatalf("ReadFile(%q): %v", relPath, err)
	}
	return string(data)
}

func writeExecTool(t *testing.T, tool core.Tool, payload any) core.Result {
	t.Helper()
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("marshal payload: %v", err)
	}
	res, err := tool.Execute(context.Background(), core.Call{
		ToolUseID: "tu_test",
		ToolName:  tool.Name(),
		Input:     raw,
	})
	if err != nil {
		t.Fatalf("%s.Execute returned fatal error: %v", tool.Name(), err)
	}
	return res
}

func TestNewMutatingTools_ValidationAndDefinitions(t *testing.T) {
	env := writeNewTestEnv(t, nil)

	t.Run("rejects nil dependencies", func(t *testing.T) {
		if _, err := NewMutatingTools(nil, env.guard); err == nil {
			t.Fatal("expected error when mgr is nil")
		}
		if _, err := NewMutatingTools(env.mgr, nil); err == nil {
			t.Fatal("expected error when guard is nil")
		}
		var typedNil *writeTestGuard
		if _, err := NewMutatingTools(env.mgr, typedNil); err == nil {
			t.Fatal("expected error when guard is typed-nil")
		}
	})

	t.Run("returns canonical tool definitions with Knowledge disabled", func(t *testing.T) {
		wantNames := []string{tools.ToolNameWrite, tools.ToolNameEdit, ToolNameRM}
		gotTools := []core.Tool{env.writeTool, env.editTool, env.rmTool}
		for i, tool := range gotTools {
			def, err := core.DefinitionOf(tool)
			if err != nil {
				t.Fatalf("DefinitionOf(%s) error: %v", wantNames[i], err)
			}
			if def.Name != wantNames[i] {
				t.Fatalf("tool[%d].Name() = %q, want %q", i, def.Name, wantNames[i])
			}
			if def.SideEffect != core.SideEffectMutating {
				t.Fatalf("tool[%d].SideEffect() = %q, want %q", i, def.SideEffect, core.SideEffectMutating)
			}
		}

		wRes := writeExecTool(t, env.writeTool, map[string]any{
			"path":    "memory://global/MEMORY.md",
			"content": "# test\n",
		})
		if !wRes.IsError || wRes.Metadata["error_code"] != "capability_unavailable" {
			t.Fatalf("write memory:// got (%v, meta=%v), want capability_unavailable", wRes.IsError, wRes.Metadata)
		}

		eRes := writeExecTool(t, env.editTool, map[string]any{
			"path":     "memory://global/MEMORY.md",
			"old_text": "a",
			"new_text": "b",
		})
		if !eRes.IsError || eRes.Metadata["error_code"] != "capability_unavailable" {
			t.Fatalf("edit memory:// got (%v, meta=%v), want capability_unavailable", eRes.IsError, eRes.Metadata)
		}
	})
}

func TestNewGuardPolicyHook(t *testing.T) {
	env := writeNewTestEnv(t, nil)

	existingDraft := "projects/CT-26114/deliverables/person-qiu/policy-check-draft.md"
	writeRes := writeExecTool(t, env.writeTool, map[string]any{
		"path":    existingDraft,
		"content": "# 资料与到场配合清单\n\n待确认图纸年份与进场时间。\n",
	})
	if writeRes.IsError {
		t.Fatalf("seed draft write failed: %s", writeRes.Output)
	}

	cases := []struct {
		name      string
		req       core.PolicyRequest
		wantAllow bool
	}{
		{
			name: "deny unknown bash tool",
			req: core.PolicyRequest{
				Call: core.Call{ToolName: "bash", Input: json.RawMessage(`{"command":"ls"}`)},
			},
			wantAllow: false,
		},
		{
			name: "deny unknown web search tool",
			req: core.PolicyRequest{
				Call: core.Call{ToolName: "web_search", Input: json.RawMessage(`{"query":"test"}`)},
			},
			wantAllow: false,
		},
		{
			name: "deny write to company manual",
			req: core.PolicyRequest{
				Call:           core.Call{ToolName: "write", Input: json.RawMessage(`{"path":"company/product-manual.md","content":"# hack\n"}`)},
				ResolvedTarget: "workspace:company/product-manual.md",
			},
			wantAllow: false,
		},
		{
			name: "deny edit to company manual",
			req: core.PolicyRequest{
				Call:           core.Call{ToolName: "edit", Input: json.RawMessage(`{"path":"company/product-manual.md","old_text":"a","new_text":"b"}`)},
				ResolvedTarget: "workspace:company/product-manual.md",
			},
			wantAllow: false,
		},
		{
			name: "deny write overwriting existing source",
			req: core.PolicyRequest{
				Call:           core.Call{ToolName: "write", Input: json.RawMessage(`{"path":"` + writeTestExistingSource + `","content":"# overwrite\n"}`)},
				ResolvedTarget: "workspace:" + writeTestExistingSource,
			},
			wantAllow: false,
		},
		{
			name: "deny edit existing source",
			req: core.PolicyRequest{
				Call:           core.Call{ToolName: "edit", Input: json.RawMessage(`{"path":"` + writeTestExistingSource + `","old_text":"小林","new_text":"小张"}`)},
				ResolvedTarget: "workspace:" + writeTestExistingSource,
			},
			wantAllow: false,
		},
		{
			name: "deny rm source file",
			req: core.PolicyRequest{
				Call:           core.Call{ToolName: "rm", Input: json.RawMessage(`{"path":"` + writeTestExistingSource + `"}`)},
				ResolvedTarget: "workspace:" + writeTestExistingSource,
			},
			wantAllow: false,
		},
		{
			name: "deny rm project json",
			req: core.PolicyRequest{
				Call:           core.Call{ToolName: "rm", Input: json.RawMessage(`{"path":"projects/CT-26114/project.json"}`)},
				ResolvedTarget: "workspace:projects/CT-26114/project.json",
			},
			wantAllow: false,
		},
		{
			name: "deny rm company manual",
			req: core.PolicyRequest{
				Call:           core.Call{ToolName: "rm", Input: json.RawMessage(`{"path":"company/product-manual.md"}`)},
				ResolvedTarget: "workspace:company/product-manual.md",
			},
			wantAllow: false,
		},
		{
			name: "deny hidden audits json on read",
			req: core.PolicyRequest{
				Call:           core.Call{ToolName: "read", Input: json.RawMessage(`{"path":"projects/CT-26114/.audits.json"}`)},
				ResolvedTarget: "workspace:projects/CT-26114/.audits.json",
			},
			wantAllow: false,
		},
		{
			name: "deny hidden audits json on write",
			req: core.PolicyRequest{
				Call:           core.Call{ToolName: "write", Input: json.RawMessage(`{"path":".audits.json","content":"{}"}`)},
				ResolvedTarget: "workspace:.audits.json",
			},
			wantAllow: false,
		},
		{
			name: "deny state.db on read",
			req: core.PolicyRequest{
				Call:           core.Call{ToolName: "read", Input: json.RawMessage(`{"path":"state.db"}`)},
				ResolvedTarget: "workspace:state.db",
			},
			wantAllow: false,
		},
		{
			name: "deny state.db on grep",
			req: core.PolicyRequest{
				Call: core.Call{ToolName: "grep", Input: json.RawMessage(`{"query":"select","path":"state.db"}`)},
			},
			wantAllow: false,
		},
		{
			name: "deny absolute host path",
			req: core.PolicyRequest{
				Call:           core.Call{ToolName: "read", Input: json.RawMessage(`{"path":"/etc/passwd"}`)},
				ResolvedTarget: "file:/etc/passwd",
			},
			wantAllow: false,
		},
		{
			name: "deny home-relative path",
			req: core.PolicyRequest{
				Call:           core.Call{ToolName: "write", Input: json.RawMessage(`{"path":"~/secret.md","content":"x"}`)},
				ResolvedTarget: "file:~/secret.md",
			},
			wantAllow: false,
		},
		{
			name: "deny web url target",
			req: core.PolicyRequest{
				Call:           core.Call{ToolName: "read", Input: json.RawMessage(`{"path":"https://example.com/secret"}`)},
				ResolvedTarget: "web:https://example.com/secret",
			},
			wantAllow: false,
		},
		{
			name: "deny memory uri target",
			req: core.PolicyRequest{
				Call:           core.Call{ToolName: "write", Input: json.RawMessage(`{"path":"memory://global/MEMORY.md","content":"x"}`)},
				ResolvedTarget: "memory:global/MEMORY.md",
			},
			wantAllow: false,
		},
		{
			name: "deny blob uri target",
			req: core.PolicyRequest{
				Call:           core.Call{ToolName: "read", Input: json.RawMessage(`{"path":"blob://act_1"}`)},
				ResolvedTarget: "blob:act_1",
			},
			wantAllow: false,
		},
		{
			name: "deny traversal segment even when ResolvedTarget was cleaned",
			req: core.PolicyRequest{
				Call:           core.Call{ToolName: "write", Input: json.RawMessage(`{"path":"projects/CT-26114/deliverables/../AGENT.md","content":"# x\n"}`)},
				ResolvedTarget: "workspace:projects/CT-26114/AGENT.md",
			},
			wantAllow: false,
		},
		{
			name: "deny mismatched ResolvedTarget and input path",
			req: core.PolicyRequest{
				Call:           core.Call{ToolName: "write", Input: json.RawMessage(`{"path":"projects/CT-26114/AGENT.md","content":"# x\n"}`)},
				ResolvedTarget: "workspace:projects/CT-26114/project.json",
			},
			wantAllow: false,
		},
		{
			name: "allow ls at workspace root with omitted path",
			req: core.PolicyRequest{
				Call:           core.Call{ToolName: "ls", Input: json.RawMessage(`{}`)},
				ResolvedTarget: "workspace:.",
			},
			wantAllow: true,
		},
		{
			name: "allow grep across workspace root",
			req: core.PolicyRequest{
				Call:           core.Call{ToolName: "grep", Input: json.RawMessage(`{"query":"十六"}`)},
				ResolvedTarget: "workspace:.",
			},
			wantAllow: true,
		},
		{
			name: "allow read company manual",
			req: core.PolicyRequest{
				Call:           core.Call{ToolName: "read", Input: json.RawMessage(`{"path":"company/product-manual.md"}`)},
				ResolvedTarget: "workspace:company/product-manual.md",
			},
			wantAllow: true,
		},
		{
			name: "allow write appending new source file",
			req: core.PolicyRequest{
				Call:           core.Call{ToolName: "write", Input: json.RawMessage(`{"path":"projects/CT-26114/sources/补充微信.md","content":"# 微信记录\n"}`)},
				ResolvedTarget: "workspace:projects/CT-26114/sources/补充微信.md",
			},
			wantAllow: true,
		},
		{
			name: "allow write and edit on project.json",
			req: core.PolicyRequest{
				Call:           core.Call{ToolName: "edit", Input: json.RawMessage(`{"path":"projects/CT-26114/project.json","old_text":"a","new_text":"b"}`)},
				ResolvedTarget: "workspace:projects/CT-26114/project.json",
			},
			wantAllow: true,
		},
		{
			name: "allow rm on existing deliverable draft",
			req: core.PolicyRequest{
				Call:           core.Call{ToolName: "rm", Input: json.RawMessage(`{"path":"` + existingDraft + `"}`)},
				ResolvedTarget: "workspace:" + existingDraft,
			},
			wantAllow: true,
		},
		{
			name: "allow missing deliverable rm to reach tool not_found error",
			req: core.PolicyRequest{
				Call:           core.Call{ToolName: "rm", Input: json.RawMessage(`{"path":"projects/CT-26114/deliverables/person-qiu/missing.md"}`)},
				ResolvedTarget: "workspace:projects/CT-26114/deliverables/person-qiu/missing.md",
			},
			wantAllow: true,
		},
	}

	chain := core.NewPolicyChain(env.policy)
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dec, err := chain.Evaluate(context.Background(), tc.req)
			if err != nil {
				t.Fatalf("Evaluate error: %v", err)
			}
			if dec.IsAllowed() != tc.wantAllow {
				t.Fatalf("Evaluate verdict = %q (reason=%q), want allow=%v", dec.Verdict, dec.Reason, tc.wantAllow)
			}
			if !tc.wantAllow && strings.TrimSpace(dec.Reason) == "" {
				t.Fatal("denied PolicyDecision must include non-empty reason")
			}
		})
	}

	t.Run("integrates with ResolveCallMetadata for write edit rm", func(t *testing.T) {
		call := core.Call{
			ToolName: tools.ToolNameWrite,
			Input:    json.RawMessage(`{"path":"company/product-manual.md","content":"# illegal\n"}`),
		}
		meta, err := core.ResolveCallMetadata(context.Background(), env.writeTool, call)
		if err != nil {
			t.Fatalf("ResolveCallMetadata(write): %v", err)
		}
		dec, err := chain.Evaluate(context.Background(), core.PolicyRequest{
			Call:                call,
			ResolvedTarget:      meta.ResolvedTarget,
			EffectiveSideEffect: meta.SideEffect,
		})
		if err != nil {
			t.Fatalf("Evaluate: %v", err)
		}
		if !dec.IsDenied() {
			t.Fatalf("expected PolicyDeny for company manual write, got %+v", dec)
		}
	})

	t.Run("respects context cancellation and fails closed on nil guard", func(t *testing.T) {
		canceledCtx, cancel := context.WithCancel(context.Background())
		cancel()
		if _, err := env.policy.Evaluate(canceledCtx, core.PolicyRequest{
			Call: core.Call{ToolName: "ls", Input: json.RawMessage(`{}`)},
		}); !errors.Is(err, context.Canceled) {
			t.Fatalf("canceled Evaluate err = %v, want context.Canceled", err)
		}

		nilGuardHook := NewGuardPolicyHook(nil)
		dec, err := nilGuardHook.Evaluate(context.Background(), core.PolicyRequest{
			Call:           core.Call{ToolName: "write", Input: json.RawMessage(`{"path":"projects/CT-26114/AGENT.md","content":"# x\n"}`)},
			ResolvedTarget: "workspace:projects/CT-26114/AGENT.md",
		})
		if err != nil || !dec.IsDenied() {
			t.Fatalf("nil guard mutating Evaluate = (%+v, %v), want PolicyDeny", dec, err)
		}
	})
}

func TestWriteAndEditTools_SourceJSONAndOptimisticLock(t *testing.T) {
	env := writeNewTestEnv(t, nil)

	t.Run("write appends new source and blocks create_only or overwrite", func(t *testing.T) {
		newSource := "projects/CT-26114/sources/补充微信.md"
		content := "# 2026-12-23 微信补充\n\n邱主任确认：下周一上午先看局部接缝图纸。\n"
		res := writeExecTool(t, env.writeTool, map[string]any{
			"path":        newSource,
			"content":     content,
			"create_only": true,
		})
		if res.IsError {
			t.Fatalf("create new source failed: %s", res.Output)
		}
		diskText := writeReadDiskFile(t, env.mgr, newSource)
		if diskText != content {
			t.Fatalf("disk content mismatch: got %q, want %q", diskText, content)
		}
		if gotVer, wantVer := res.Metadata["version"], ComputeContentVersion(diskText); gotVer != wantVer {
			t.Fatalf("version = %q, want %q", gotVer, wantVer)
		}

		dupRes := writeExecTool(t, env.writeTool, map[string]any{
			"path":    newSource,
			"content": "# overwrite attempt\n",
		})
		if !dupRes.IsError || !strings.Contains(dupRes.Output, guard.ErrSourceImmutable.Error()) {
			t.Fatalf("overwrite existing source got (isErr=%v, out=%q), want ErrSourceImmutable", dupRes.IsError, dupRes.Output)
		}

		agentPath := "projects/CT-26114/AGENT.md"
		existsRes := writeExecTool(t, env.writeTool, map[string]any{
			"path":        agentPath,
			"content":     "# duplicate\n",
			"create_only": true,
		})
		if !existsRes.IsError || existsRes.Metadata["error_code"] != "already_exists" {
			t.Fatalf("create_only on existing AGENT.md got (isErr=%v, meta=%v), want already_exists", existsRes.IsError, existsRes.Metadata)
		}
	})

	t.Run("write compact JSON returns version matching pretty-printed disk bytes and enforces expected_version", func(t *testing.T) {
		projPath := "projects/CT-26114/project.json"
		proj, err := env.mgr.ReadProject(writeTestProjectID)
		if err != nil {
			t.Fatalf("ReadProject: %v", err)
		}
		origDisk := writeReadDiskFile(t, env.mgr, projPath)
		origVer := ComputeContentVersion(origDisk)

		proj.Stage = "资料清单已确认，待节后排期"
		compactJSON, err := json.Marshal(proj)
		if err != nil {
			t.Fatalf("json.Marshal: %v", err)
		}

		staleRes := writeExecTool(t, env.writeTool, map[string]any{
			"path":             projPath,
			"content":          string(compactJSON),
			"expected_version": "sha256:0000000000000000",
		})
		if !staleRes.IsError || staleRes.Metadata["error_code"] != "version_conflict" {
			t.Fatalf("stale write got (isErr=%v, meta=%v), want version_conflict", staleRes.IsError, staleRes.Metadata)
		}
		if writeReadDiskFile(t, env.mgr, projPath) != origDisk {
			t.Fatal("stale write mutated disk file")
		}

		okRes := writeExecTool(t, env.writeTool, map[string]any{
			"path":             projPath,
			"content":          string(compactJSON),
			"expected_version": origVer,
		})
		if okRes.IsError {
			t.Fatalf("valid JSON write failed: %s", okRes.Output)
		}
		formattedDisk := writeReadDiskFile(t, env.mgr, projPath)
		if formattedDisk == string(compactJSON) {
			t.Fatal("expected guard/workspace to persist indented JSON distinct from compact input")
		}
		diskVer := ComputeContentVersion(formattedDisk)
		if okRes.Metadata["version"] != diskVer {
			t.Fatalf("write returned version %q != disk formatted version %q", okRes.Metadata["version"], diskVer)
		}

		staleEdit := writeExecTool(t, env.editTool, map[string]any{
			"path":             projPath,
			"old_text":         "资料清单已确认，待节后排期",
			"new_text":         "已发清单待回复",
			"expected_version": origVer,
		})
		if !staleEdit.IsError || staleEdit.Metadata["error_code"] != "version_conflict" {
			t.Fatalf("stale edit got (isErr=%v, meta=%v), want version_conflict", staleEdit.IsError, staleEdit.Metadata)
		}

		okEdit := writeExecTool(t, env.editTool, map[string]any{
			"path":             projPath,
			"old_text":         "资料清单已确认，待节后排期",
			"new_text":         "已发清单待回复",
			"expected_version": diskVer,
		})
		if okEdit.IsError {
			t.Fatalf("valid edit failed: %s", okEdit.Output)
		}
		afterEditDisk := writeReadDiskFile(t, env.mgr, projPath)
		if !strings.Contains(afterEditDisk, "已发清单待回复") {
			t.Fatalf("edited text not found on disk: %s", afterEditDisk)
		}
		if gotVer, wantVer := okEdit.Metadata["version"], ComputeContentVersion(afterEditDisk); gotVer != wantVer {
			t.Fatalf("edit returned version %q != disk version %q", gotVer, wantVer)
		}
	})

	t.Run("edit maps missing file, version conflict on missing file, match not found, and ambiguous match", func(t *testing.T) {
		missingDraft := "projects/CT-26114/deliverables/person-qiu/does-not-exist.md"
		notFoundRes := writeExecTool(t, env.editTool, map[string]any{
			"path":     missingDraft,
			"old_text": "foo",
			"new_text": "bar",
		})
		if !notFoundRes.IsError || notFoundRes.Metadata["error_code"] != "not_found" {
			t.Fatalf("edit missing file got (isErr=%v, meta=%v), want not_found", notFoundRes.IsError, notFoundRes.Metadata)
		}

		missingConflict := writeExecTool(t, env.writeTool, map[string]any{
			"path":             missingDraft,
			"content":          "# draft\n",
			"expected_version": "sha256:1111111111111111",
		})
		if !missingConflict.IsError || missingConflict.Metadata["error_code"] != "version_conflict" || missingConflict.Metadata["file_missing"] != "true" {
			t.Fatalf("write expected_version on missing file got (isErr=%v, meta=%v), want version_conflict+file_missing", missingConflict.IsError, missingConflict.Metadata)
		}

		agentPath := "projects/CT-26114/AGENT.md"
		prep := writeExecTool(t, env.writeTool, map[string]any{
			"path":    agentPath,
			"content": "# 守则\n\n重复片段\n中间内容\n重复片段\n",
		})
		if prep.IsError {
			t.Fatalf("prepare AGENT.md failed: %s", prep.Output)
		}

		noMatch := writeExecTool(t, env.editTool, map[string]any{
			"path":     agentPath,
			"old_text": "绝对不存在的句子",
			"new_text": "替换内容",
		})
		if !noMatch.IsError || noMatch.Metadata["error_code"] != "match_not_found" {
			t.Fatalf("edit match_not_found got (isErr=%v, meta=%v)", noMatch.IsError, noMatch.Metadata)
		}

		ambiguous := writeExecTool(t, env.editTool, map[string]any{
			"path":     agentPath,
			"old_text": "重复片段",
			"new_text": "唯一片段",
		})
		if !ambiguous.IsError || ambiguous.Metadata["error_code"] != "ambiguous_match" || ambiguous.Metadata["match_count"] != "2" {
			t.Fatalf("edit ambiguous got (isErr=%v, meta=%v), want ambiguous_match count=2", ambiguous.IsError, ambiguous.Metadata)
		}

		replaceAll := writeExecTool(t, env.editTool, map[string]any{
			"path":        agentPath,
			"old_text":    "重复片段",
			"new_text":    "唯一片段",
			"replace_all": true,
		})
		if replaceAll.IsError || replaceAll.Metadata["replacements"] != "2" {
			t.Fatalf("edit replace_all got (isErr=%v, meta=%v, out=%q)", replaceAll.IsError, replaceAll.Metadata, replaceAll.Output)
		}
	})

	t.Run("write and edit reject out-of-scope paths directly", func(t *testing.T) {
		badPaths := []string{"/etc/passwd", "~/secret.md", "../escape.md", "projects/CT-26114/.audits.json", "state.db"}
		for _, p := range badPaths {
			wRes := writeExecTool(t, env.writeTool, map[string]any{"path": p, "content": "# x\n"})
			if !wRes.IsError || wRes.Metadata["error_code"] != "invalid_arguments" {
				t.Fatalf("write(%q) got (isErr=%v, meta=%v), want invalid_arguments", p, wRes.IsError, wRes.Metadata)
			}
			eRes := writeExecTool(t, env.editTool, map[string]any{"path": p, "old_text": "a", "new_text": "b"})
			if !eRes.IsError || eRes.Metadata["error_code"] != "invalid_arguments" {
				t.Fatalf("edit(%q) got (isErr=%v, meta=%v), want invalid_arguments", p, eRes.IsError, eRes.Metadata)
			}
		}
	})
}

func TestWriteAndEditTools_GuardDiagnosticsAndFirewall(t *testing.T) {
	t.Run("fake quote and confirmed CardUpdate regression preserve guard diagnostics with zero disk pollution", func(t *testing.T) {
		env := writeNewTestEnv(t, nil)
		projPath := "projects/CT-26114/project.json"

		proj, err := env.mgr.ReadProject(writeTestProjectID)
		if err != nil {
			t.Fatalf("ReadProject: %v", err)
		}
		proj.CardUpdates[0].Status = workspace.CardUpdateStatusConfirmed
		if err := env.mgr.SaveProject(writeTestProjectID, proj); err != nil {
			t.Fatalf("SaveProject confirmed: %v", err)
		}
		beforeDisk := writeReadDiskFile(t, env.mgr, projPath)

		badQuoteProj := proj
		badQuoteProj.CardUpdates = append([]workspace.CardUpdate(nil), proj.CardUpdates...)
		badQuoteProj.CardUpdates = append(badQuoteProj.CardUpdates, workspace.CardUpdate{
			ID:       "cu-fake-quote",
			Field:    "验收标准",
			OldValue: "待定",
			NewValue: "次日签字",
			Reason:   "测试伪造原话",
			Status:   workspace.CardUpdateStatusPending,
			Evidence: []workspace.EvidenceRef{
				{SourcePath: "sources/2026-12-22_1709_微信-邱主任.md", Quote: "这句原话根本不存在于原始微信里"},
			},
		})
		badQuoteRaw, err := json.Marshal(badQuoteProj)
		if err != nil {
			t.Fatalf("marshal badQuoteProj: %v", err)
		}
		quoteRes := writeExecTool(t, env.writeTool, map[string]any{
			"path":    projPath,
			"content": string(badQuoteRaw),
		})
		if !quoteRes.IsError {
			t.Fatal("expected fake quote write to fail")
		}
		if !strings.Contains(quoteRes.Output, guard.ErrValidationFailed.Error()) {
			t.Fatalf("fake quote output missing ErrValidationFailed diagnostic: %s", quoteRes.Output)
		}
		if writeReadDiskFile(t, env.mgr, projPath) != beforeDisk {
			t.Fatal("fake quote write polluted project.json on disk")
		}

		regressedEdit := writeExecTool(t, env.editTool, map[string]any{
			"path":     projPath,
			"old_text": `"status": "confirmed"`,
			"new_text": `"status": "pending"`,
		})
		if !regressedEdit.IsError {
			t.Fatal("expected confirmed CardUpdate regression edit to fail")
		}
		if !strings.Contains(regressedEdit.Output, guard.ErrDecisionRegression.Error()) {
			t.Fatalf("regression output missing ErrDecisionRegression diagnostic: %s", regressedEdit.Output)
		}
		if writeReadDiskFile(t, env.mgr, projPath) != beforeDisk {
			t.Fatal("decision regression edit polluted project.json on disk")
		}
	})

	t.Run("firewall blocks redline violation with actionable feedback and commits revised draft", func(t *testing.T) {
		reviewer := guard.ReviewerFunc(func(_ context.Context, in guard.FirewallReviewInput) (guard.FirewallVerdict, error) {
			if strings.Contains(in.CandidateMarkdown, "16万") {
				return guard.FirewallVerdict{
					Passed: false,
					Checks: []workspace.FirewallRuleCheck{
						{RuleID: "rule-qiu-no-16w-framework", RuleSummary: "严禁向邱主任提及16万与维修框架", Passed: false, Note: "草稿出现16万字样"},
					},
					Violations: []guard.FirewallViolation{
						{
							RuleID:     "rule-qiu-no-16w-framework",
							Level:      workspace.RuleLevelRedline,
							Excerpt:    "按16万预算推进",
							Reason:     "邱主任从未认可16万口头估算，不得在发给邱主任的材料中提及",
							Suggestion: "删除金额与框架表述，仅保留图纸年份与进场配合清单",
						},
					},
				}, nil
			}
			return guard.FirewallVerdict{
				Passed: true,
				Checks: []workspace.FirewallRuleCheck{
					{RuleID: "rule-qiu-no-16w-framework", RuleSummary: "严禁向邱主任提及16万与维修框架", Passed: true},
				},
			}, nil
		})

		env := writeNewTestEnv(t, reviewer)
		draftRel := "projects/CT-26114/deliverables/person-qiu/new-checklist.md"
		draftAbs, err := env.mgr.ResolvePath(draftRel)
		if err != nil {
			t.Fatalf("ResolvePath: %v", err)
		}

		blockedRes := writeExecTool(t, env.writeTool, map[string]any{
			"path":    draftRel,
			"content": "# 给邱主任的配合清单\n\n本次先按16万预算推进现场检查。\n",
		})
		if !blockedRes.IsError {
			t.Fatal("expected firewall to block redline-violating draft")
		}
		for _, want := range []string{
			guard.ErrFirewallRejected.Error(),
			"rule-qiu-no-16w-framework",
			"按16万预算推进",
			"删除金额与框架表述",
		} {
			if !strings.Contains(blockedRes.Output, want) {
				t.Fatalf("blocked output missing %q: %s", want, blockedRes.Output)
			}
		}
		if _, err := os.Stat(draftAbs); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("blocked draft must not exist on disk, stat err = %v", err)
		}
		auditsBefore, err := env.mgr.ReadAudits(writeTestProjectID)
		if err != nil {
			t.Fatalf("ReadAudits: %v", err)
		}
		if _, exists := auditsBefore.Records["deliverables/person-qiu/new-checklist.md"]; exists {
			t.Fatal("blocked draft must not write .audits.json record")
		}

		cleanContent := "# 给邱主任的资料与到场配合清单\n\n1. 请协助提供重点接缝历史竣工局部图（对应年份）。\n2. 过完节后确定具体进场日期与到场人员名单。\n"
		okRes := writeExecTool(t, env.writeTool, map[string]any{
			"path":    draftRel,
			"content": cleanContent,
		})
		if okRes.IsError {
			t.Fatalf("compliant draft write failed: %s", okRes.Output)
		}
		diskText := writeReadDiskFile(t, env.mgr, draftRel)
		if diskText != cleanContent {
			t.Fatalf("committed draft mismatch: got %q", diskText)
		}
		if okRes.Metadata["version"] != ComputeContentVersion(diskText) {
			t.Fatalf("version = %q, want %q", okRes.Metadata["version"], ComputeContentVersion(diskText))
		}
		if !strings.Contains(okRes.Output, "firewall audit passed") {
			t.Fatalf("expected firewall audit summary in output, got: %s", okRes.Output)
		}
		auditsAfter, err := env.mgr.ReadAudits(writeTestProjectID)
		if err != nil {
			t.Fatalf("ReadAudits after commit: %v", err)
		}
		rec, ok := auditsAfter.Records["deliverables/person-qiu/new-checklist.md"]
		if !ok || !rec.Passed {
			t.Fatalf("expected passed audit record for committed draft, got %+v (ok=%v)", rec, ok)
		}

		blockedEdit := writeExecTool(t, env.editTool, map[string]any{
			"path":     draftRel,
			"old_text": "确定具体进场日期",
			"new_text": "按16万预算确定进场日期",
		})
		if !blockedEdit.IsError || !strings.Contains(blockedEdit.Output, guard.ErrFirewallRejected.Error()) {
			t.Fatalf("blocked deliverable edit got (isErr=%v, out=%q), want ErrFirewallRejected", blockedEdit.IsError, blockedEdit.Output)
		}
		if writeReadDiskFile(t, env.mgr, draftRel) != cleanContent {
			t.Fatal("blocked deliverable edit polluted committed file on disk")
		}
	})

	t.Run("reviewer unavailable error is preserved without polluting disk", func(t *testing.T) {
		unavailableReviewer := guard.ReviewerFunc(func(_ context.Context, _ guard.FirewallReviewInput) (guard.FirewallVerdict, error) {
			return guard.FirewallVerdict{}, errors.New("upstream timeout")
		})
		env := writeNewTestEnv(t, unavailableReviewer)
		draftRel := "projects/CT-26114/deliverables/person-qiu/timeout-draft.md"
		res := writeExecTool(t, env.writeTool, map[string]any{
			"path":    draftRel,
			"content": "# 清单\n\n合规内容。\n",
		})
		if !res.IsError || !strings.Contains(res.Output, guard.ErrReviewerUnavailable.Error()) {
			t.Fatalf("unavailable reviewer got (isErr=%v, out=%q), want ErrReviewerUnavailable", res.IsError, res.Output)
		}
		draftAbs, err := env.mgr.ResolvePath(draftRel)
		if err != nil {
			t.Fatalf("ResolvePath: %v", err)
		}
		if _, err := os.Stat(draftAbs); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("draft should not be written when reviewer fails, stat err = %v", err)
		}
	})
}

func TestRMTool(t *testing.T) {
	env := writeNewTestEnv(t, nil)

	t.Run("deletes unreferenced deliverable draft and cleans audit record", func(t *testing.T) {
		draftRel := "projects/CT-26114/deliverables/person-qiu/obsolete-draft.md"
		wRes := writeExecTool(t, env.writeTool, map[string]any{
			"path":    draftRel,
			"content": "# 废弃草稿\n\n仅用于验证删除与签章清理。\n",
		})
		if wRes.IsError {
			t.Fatalf("create draft failed: %s", wRes.Output)
		}

		delRes := writeExecTool(t, env.rmTool, map[string]any{"path": draftRel})
		if delRes.IsError {
			t.Fatalf("rm valid draft failed: %s", delRes.Output)
		}
		if !strings.Contains(delRes.Output, "status: deleted") || !strings.Contains(delRes.Output, "target: workspace:"+draftRel) {
			t.Fatalf("unexpected rm output: %s", delRes.Output)
		}
		if delRes.Metadata["deleted"] != "true" || delRes.Metadata["path"] != draftRel {
			t.Fatalf("unexpected rm metadata: %+v", delRes.Metadata)
		}

		absPath, err := env.mgr.ResolvePath(draftRel)
		if err != nil {
			t.Fatalf("ResolvePath: %v", err)
		}
		if _, err := os.Stat(absPath); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("deleted draft still exists, stat err = %v", err)
		}
		audits, err := env.mgr.ReadAudits(writeTestProjectID)
		if err != nil {
			t.Fatalf("ReadAudits: %v", err)
		}
		if _, exists := audits.Records["deliverables/person-qiu/obsolete-draft.md"]; exists {
			t.Fatal("deleted draft audit record was not cleaned")
		}
	})

	t.Run("returns structured errors without panic for invalid, protected, referenced, or missing targets", func(t *testing.T) {
		board, err := env.mgr.ReadBoard(writeTestProjectID)
		if err != nil {
			t.Fatalf("ReadBoard: %v", err)
		}
		var referencedRel string
		for _, item := range board.Items {
			if item.DeliverablePath != "" {
				referencedRel = "projects/" + writeTestProjectID + "/" + item.DeliverablePath
				break
			}
		}
		if referencedRel == "" {
			t.Fatal("seed CT-26114 board.json should contain at least one referenced deliverable")
		}

		cases := []struct {
			name     string
			rawInput string
			wantCode string
		}{
			{
				name:     "referenced deliverable blocked",
				rawInput: `{"path":"` + referencedRel + `"}`,
				wantCode: "validation_failed",
			},
			{
				name:     "missing deliverable",
				rawInput: `{"path":"projects/CT-26114/deliverables/person-qiu/never-created.md"}`,
				wantCode: "not_found",
			},
			{
				name:     "raw source immutable",
				rawInput: `{"path":"` + writeTestExistingSource + `"}`,
				wantCode: "source_immutable",
			},
			{
				name:     "company manual read-only",
				rawInput: `{"path":"company/product-manual.md"}`,
				wantCode: "read_only",
			},
			{
				name:     "project.json read-only",
				rawInput: `{"path":"projects/CT-26114/project.json"}`,
				wantCode: "read_only",
			},
			{
				name:     "hidden audits file rejected",
				rawInput: `{"path":"projects/CT-26114/.audits.json"}`,
				wantCode: "invalid_arguments",
			},
			{
				name:     "absolute host path rejected",
				rawInput: `{"path":"/etc/passwd"}`,
				wantCode: "invalid_arguments",
			},
			{
				name:     "traversal rejected",
				rawInput: `{"path":"projects/CT-26114/deliverables/../sources/2026-12-22_1709_微信-邱主任.md"}`,
				wantCode: "invalid_arguments",
			},
			{
				name:     "web url unsupported",
				rawInput: `{"path":"https://example.com/a.md"}`,
				wantCode: "unsupported_target",
			},
			{
				name:     "unknown json field rejected",
				rawInput: `{"path":"projects/CT-26114/deliverables/person-qiu/a.md","force":true}`,
				wantCode: "invalid_arguments",
			},
			{
				name:     "empty path rejected",
				rawInput: `{"path":""}`,
				wantCode: "invalid_arguments",
			},
			{
				name:     "malformed json rejected",
				rawInput: `{not-json`,
				wantCode: "invalid_arguments",
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				res, err := env.rmTool.Execute(context.Background(), core.Call{
					ToolUseID: "tu_rm",
					ToolName:  ToolNameRM,
					Input:     json.RawMessage(tc.rawInput),
				})
				if err != nil {
					t.Fatalf("rm.Execute returned fatal error: %v", err)
				}
				if !res.IsError {
					t.Fatalf("expected error result, got ok: %s", res.Output)
				}
				if res.Metadata["error_code"] != tc.wantCode {
					t.Fatalf("error_code = %q, want %q (output=%q)", res.Metadata["error_code"], tc.wantCode, res.Output)
				}
			})
		}

		if _, err := os.Stat(func() string {
			p, _ := env.mgr.ResolvePath(referencedRel)
			return p
		}()); err != nil {
			t.Fatalf("referenced deliverable should remain on disk: %v", err)
		}
	})

	t.Run("ClassifyCall and canceled context", func(t *testing.T) {
		meta, err := core.ResolveCallMetadata(context.Background(), env.rmTool, core.Call{
			ToolName: ToolNameRM,
			Input:    json.RawMessage(`{"path":"projects/CT-26114/deliverables/person-qiu/a.md"}`),
		})
		if err != nil {
			t.Fatalf("ResolveCallMetadata(rm): %v", err)
		}
		if meta.ResolvedTarget != "workspace:projects/CT-26114/deliverables/person-qiu/a.md" || meta.SideEffect != core.SideEffectMutating {
			t.Fatalf("unexpected rm metadata: %+v", meta)
		}

		canceledCtx, cancel := context.WithCancel(context.Background())
		cancel()
		if _, err := env.rmTool.Execute(canceledCtx, core.Call{
			ToolName: ToolNameRM,
			Input:    json.RawMessage(`{"path":"projects/CT-26114/deliverables/person-qiu/a.md"}`),
		}); !errors.Is(err, context.Canceled) {
			t.Fatalf("canceled rm.Execute err = %v, want context.Canceled", err)
		}
	})
}

type policyStubGuard struct {
	MutationGuard
	checkTargetErr error
	checkDeleteErr error
}

func (g *policyStubGuard) CheckTargetAllowed(string, bool) error { return g.checkTargetErr }
func (g *policyStubGuard) CheckDeleteAllowed(string) error       { return g.checkDeleteErr }

type rmBlockingGuard struct {
	MutationGuard
	onDelete func()
}

func (g *rmBlockingGuard) Delete(ctx context.Context, relPath string) error {
	if g.onDelete != nil {
		g.onDelete()
	}
	return g.MutationGuard.Delete(ctx, relPath)
}

func TestNewGuardPolicyHook_RootDotAndValidationPassThrough(t *testing.T) {
	env := writeNewTestEnv(t, nil)
	chain := core.NewPolicyChain(env.policy)

	for _, toolName := range []string{tools.ToolNameRead, tools.ToolNameWrite, tools.ToolNameEdit, ToolNameRM} {
		t.Run("deny root dot for "+toolName, func(t *testing.T) {
			dec, err := chain.Evaluate(context.Background(), core.PolicyRequest{
				Call:           core.Call{ToolName: toolName, Input: json.RawMessage(`{"path":"."}`)},
				ResolvedTarget: "workspace:.",
			})
			if err != nil {
				t.Fatalf("Evaluate error: %v", err)
			}
			if !dec.IsDenied() {
				t.Fatalf("expected PolicyDeny for %s on '.', got %+v", toolName, dec)
			}
		})
	}

	t.Run("allow ErrValidationFailed wrapping ErrInvalidPath to reach Execute for self-correction", func(t *testing.T) {
		wrappedErr := fmt.Errorf("%w: %w: unknown recipient alias qiu", guard.ErrValidationFailed, workspace.ErrInvalidPath)
		stubHook := NewGuardPolicyHook(&policyStubGuard{
			MutationGuard:  env.guard,
			checkTargetErr: wrappedErr,
			checkDeleteErr: fmt.Errorf("%w: referenced by board.json", guard.ErrValidationFailed),
		})
		stubChain := core.NewPolicyChain(stubHook)

		wDec, err := stubChain.Evaluate(context.Background(), core.PolicyRequest{
			Call:           core.Call{ToolName: tools.ToolNameWrite, Input: json.RawMessage(`{"path":"projects/CT-26114/deliverables/qiu/draft.md","content":"# x\n"}`)},
			ResolvedTarget: "workspace:projects/CT-26114/deliverables/qiu/draft.md",
		})
		if err != nil || !wDec.IsAllowed() {
			t.Fatalf("write ErrValidationFailed+ErrInvalidPath = (%+v, %v), want PolicyAllow", wDec, err)
		}

		rmDec, err := stubChain.Evaluate(context.Background(), core.PolicyRequest{
			Call:           core.Call{ToolName: ToolNameRM, Input: json.RawMessage(`{"path":"projects/CT-26114/deliverables/person-qiu/draft.md"}`)},
			ResolvedTarget: "workspace:projects/CT-26114/deliverables/person-qiu/draft.md",
		})
		if err != nil || !rmDec.IsAllowed() {
			t.Fatalf("rm ErrValidationFailed = (%+v, %v), want PolicyAllow", rmDec, err)
		}

		unknownBucketRel := "projects/CT-26114/deliverables/qiu/draft.md"
		realDec, err := chain.Evaluate(context.Background(), core.PolicyRequest{
			Call:           core.Call{ToolName: tools.ToolNameWrite, Input: json.RawMessage(`{"path":"` + unknownBucketRel + `","content":"# x\n"}`)},
			ResolvedTarget: "workspace:" + unknownBucketRel,
		})
		if err != nil || !realDec.IsAllowed() {
			t.Fatalf("real guard write unknown bucket policy = (%+v, %v), want PolicyAllow", realDec, err)
		}
		execRes := writeExecTool(t, env.writeTool, map[string]any{
			"path":    unknownBucketRel,
			"content": "# x\n",
		})
		if !execRes.IsError || !strings.Contains(execRes.Output, guard.ErrValidationFailed.Error()) {
			t.Fatalf("real guard write unknown bucket got (isErr=%v, out=%q), want ErrValidationFailed", execRes.IsError, execRes.Output)
		}
	})
}

func TestMutatingTools_ConcurrentSamePathLock(t *testing.T) {
	t.Run("write holding lock during slow review serializes ahead of rm", func(t *testing.T) {
		var reviewGate atomic.Bool
		inReview := make(chan struct{})
		releaseReview := make(chan struct{})
		reviewer := guard.ReviewerFunc(func(_ context.Context, _ guard.FirewallReviewInput) (guard.FirewallVerdict, error) {
			if reviewGate.Load() {
				close(inReview)
				<-releaseReview
			}
			return guard.FirewallVerdict{
				Passed: true,
				Checks: []workspace.FirewallRuleCheck{{RuleID: "rule-qiu-no-16w-framework", RuleSummary: "ok", Passed: true}},
			}, nil
		})
		env := writeNewTestEnv(t, reviewer)

		draftRel := "projects/CT-26114/deliverables/person-qiu/concurrent-w-rm.md"
		v1Content := "# v1\n\n初始版本。\n"
		seedRes := writeExecTool(t, env.writeTool, map[string]any{"path": draftRel, "content": v1Content})
		if seedRes.IsError {
			t.Fatalf("seed write failed: %s", seedRes.Output)
		}
		v1Ver := seedRes.Metadata["version"]

		reviewGate.Store(true)
		v2Content := "# v2\n\n更新版本。\n"
		var (
			wg       sync.WaitGroup
			writeRes core.Result
			rmRes    core.Result
			writeErr error
			rmErr    error
		)
		wg.Add(1)
		go func() {
			defer wg.Done()
			raw, _ := json.Marshal(map[string]any{
				"path":             draftRel,
				"content":          v2Content,
				"expected_version": v1Ver,
			})
			writeRes, writeErr = env.writeTool.Execute(context.Background(), core.Call{ToolName: tools.ToolNameWrite, Input: raw})
		}()

		<-inReview
		wg.Add(1)
		go func() {
			defer wg.Done()
			raw, _ := json.Marshal(map[string]any{"path": draftRel})
			rmRes, rmErr = env.rmTool.Execute(context.Background(), core.Call{ToolName: ToolNameRM, Input: raw})
		}()
		time.Sleep(20 * time.Millisecond)
		close(releaseReview)
		wg.Wait()

		if writeErr != nil || writeRes.IsError {
			t.Fatalf("concurrent write failed: err=%v out=%s", writeErr, writeRes.Output)
		}
		if gotVer, wantVer := writeRes.Metadata["version"], ComputeContentVersion(v2Content); gotVer != wantVer {
			t.Fatalf("write version = %q, want %q", gotVer, wantVer)
		}
		if rmErr != nil || rmRes.IsError {
			t.Fatalf("concurrent rm failed: err=%v out=%s", rmErr, rmRes.Output)
		}
		absPath, err := env.mgr.ResolvePath(draftRel)
		if err != nil {
			t.Fatalf("ResolvePath: %v", err)
		}
		if _, err := os.Stat(absPath); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("draft should be deleted after serialized rm, stat err = %v", err)
		}
		audits, err := env.mgr.ReadAudits(writeTestProjectID)
		if err != nil {
			t.Fatalf("ReadAudits: %v", err)
		}
		if _, exists := audits.Records["deliverables/person-qiu/concurrent-w-rm.md"]; exists {
			t.Fatal("audit record should be cleaned after serialized rm")
		}
	})

	t.Run("rm deleting first causes waiting write with expected_version to fail with version_conflict without resurrecting draft", func(t *testing.T) {
		var reviewCount atomic.Int32
		reviewer := guard.ReviewerFunc(func(_ context.Context, _ guard.FirewallReviewInput) (guard.FirewallVerdict, error) {
			reviewCount.Add(1)
			return guard.FirewallVerdict{
				Passed: true,
				Checks: []workspace.FirewallRuleCheck{{RuleID: "rule-qiu-no-16w-framework", RuleSummary: "ok", Passed: true}},
			}, nil
		})
		baseEnv := writeNewTestEnv(t, reviewer)

		inDelete := make(chan struct{})
		releaseDelete := make(chan struct{})
		blockingGuard := &rmBlockingGuard{
			MutationGuard: baseEnv.guard,
			onDelete: func() {
				close(inDelete)
				<-releaseDelete
			},
		}
		mutTools, err := NewMutatingTools(baseEnv.mgr, blockingGuard)
		if err != nil {
			t.Fatalf("NewMutatingTools: %v", err)
		}
		wTool, rTool := mutTools[0], mutTools[2]

		draftRel := "projects/CT-26114/deliverables/person-qiu/concurrent-rm-w.md"
		seedRes := writeExecTool(t, wTool, map[string]any{"path": draftRel, "content": "# v1\n\n初始。\n"})
		if seedRes.IsError {
			t.Fatalf("seed write failed: %s", seedRes.Output)
		}
		v1Ver := seedRes.Metadata["version"]
		reviewCount.Store(0)

		var (
			wg       sync.WaitGroup
			rmRes    core.Result
			writeRes core.Result
			rmErr    error
			writeErr error
		)
		wg.Add(1)
		go func() {
			defer wg.Done()
			raw, _ := json.Marshal(map[string]any{"path": draftRel})
			rmRes, rmErr = rTool.Execute(context.Background(), core.Call{ToolName: ToolNameRM, Input: raw})
		}()

		<-inDelete
		wg.Add(1)
		go func() {
			defer wg.Done()
			raw, _ := json.Marshal(map[string]any{
				"path":             draftRel,
				"content":          "# v2\n\n不应复活。\n",
				"expected_version": v1Ver,
			})
			writeRes, writeErr = wTool.Execute(context.Background(), core.Call{ToolName: tools.ToolNameWrite, Input: raw})
		}()
		time.Sleep(20 * time.Millisecond)
		close(releaseDelete)
		wg.Wait()

		if rmErr != nil || rmRes.IsError {
			t.Fatalf("rm failed: err=%v out=%s", rmErr, rmRes.Output)
		}
		if writeErr != nil {
			t.Fatalf("write returned fatal err: %v", writeErr)
		}
		if !writeRes.IsError || writeRes.Metadata["error_code"] != "version_conflict" || writeRes.Metadata["file_missing"] != "true" {
			t.Fatalf("expected version_conflict+file_missing, got isErr=%v meta=%v out=%q", writeRes.IsError, writeRes.Metadata, writeRes.Output)
		}
		if reviewCount.Load() != 0 {
			t.Fatalf("reviewer should not be invoked after missing version conflict, got %d calls", reviewCount.Load())
		}
		absPath, err := baseEnv.mgr.ResolvePath(draftRel)
		if err != nil {
			t.Fatalf("ResolvePath: %v", err)
		}
		if _, err := os.Stat(absPath); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("deleted draft must not be resurrected, stat err = %v", err)
		}
	})

	t.Run("edit holding lock during slow review returns non-empty version before rm deletes", func(t *testing.T) {
		var reviewGate atomic.Bool
		inReview := make(chan struct{})
		releaseReview := make(chan struct{})
		reviewer := guard.ReviewerFunc(func(_ context.Context, _ guard.FirewallReviewInput) (guard.FirewallVerdict, error) {
			if reviewGate.Load() {
				close(inReview)
				<-releaseReview
			}
			return guard.FirewallVerdict{
				Passed: true,
				Checks: []workspace.FirewallRuleCheck{{RuleID: "rule-qiu-no-16w-framework", RuleSummary: "ok", Passed: true}},
			}, nil
		})
		env := writeNewTestEnv(t, reviewer)

		draftRel := "projects/CT-26114/deliverables/person-qiu/concurrent-e-rm.md"
		seedRes := writeExecTool(t, env.writeTool, map[string]any{"path": draftRel, "content": "# 清单\n\n旧内容。\n"})
		if seedRes.IsError {
			t.Fatalf("seed write failed: %s", seedRes.Output)
		}

		reviewGate.Store(true)
		var (
			wg      sync.WaitGroup
			editRes core.Result
			rmRes   core.Result
			editErr error
			rmErr   error
		)
		wg.Add(1)
		go func() {
			defer wg.Done()
			raw, _ := json.Marshal(map[string]any{
				"path":     draftRel,
				"old_text": "旧内容。",
				"new_text": "新内容。",
			})
			editRes, editErr = env.editTool.Execute(context.Background(), core.Call{ToolName: tools.ToolNameEdit, Input: raw})
		}()

		<-inReview
		wg.Add(1)
		go func() {
			defer wg.Done()
			raw, _ := json.Marshal(map[string]any{"path": draftRel})
			rmRes, rmErr = env.rmTool.Execute(context.Background(), core.Call{ToolName: ToolNameRM, Input: raw})
		}()
		time.Sleep(20 * time.Millisecond)
		close(releaseReview)
		wg.Wait()

		if editErr != nil || editRes.IsError {
			t.Fatalf("concurrent edit failed: err=%v out=%s", editErr, editRes.Output)
		}
		if gotVer, wantVer := editRes.Metadata["version"], ComputeContentVersion("# 清单\n\n新内容。\n"); gotVer != wantVer {
			t.Fatalf("edit version = %q, want %q", gotVer, wantVer)
		}
		if rmErr != nil || rmRes.IsError {
			t.Fatalf("concurrent rm failed: err=%v out=%s", rmErr, rmRes.Output)
		}
	})

	t.Run("waiting caller canceled while blocked on path lock exits without mutating", func(t *testing.T) {
		var reviewGate atomic.Bool
		inReview := make(chan struct{})
		releaseReview := make(chan struct{})
		reviewer := guard.ReviewerFunc(func(_ context.Context, _ guard.FirewallReviewInput) (guard.FirewallVerdict, error) {
			if reviewGate.Load() {
				close(inReview)
				<-releaseReview
			}
			return guard.FirewallVerdict{
				Passed: true,
				Checks: []workspace.FirewallRuleCheck{{RuleID: "rule-qiu-no-16w-framework", RuleSummary: "ok", Passed: true}},
			}, nil
		})
		env := writeNewTestEnv(t, reviewer)

		draftRel := "projects/CT-26114/deliverables/person-qiu/cancel-wait.md"
		if res := writeExecTool(t, env.writeTool, map[string]any{"path": draftRel, "content": "# v1\n\n初始。\n"}); res.IsError {
			t.Fatalf("seed write failed: %s", res.Output)
		}

		reviewGate.Store(true)
		var (
			wg    sync.WaitGroup
			rmErr error
		)
		wg.Add(1)
		go func() {
			defer wg.Done()
			raw, _ := json.Marshal(map[string]any{"path": draftRel, "content": "# v2\n\n更新。\n"})
			_, _ = env.writeTool.Execute(context.Background(), core.Call{ToolName: tools.ToolNameWrite, Input: raw})
		}()

		<-inReview
		waitCtx, cancel := context.WithCancel(context.Background())
		wg.Add(1)
		go func() {
			defer wg.Done()
			raw, _ := json.Marshal(map[string]any{"path": draftRel})
			_, rmErr = env.rmTool.Execute(waitCtx, core.Call{ToolName: ToolNameRM, Input: raw})
		}()
		time.Sleep(20 * time.Millisecond)
		cancel()
		close(releaseReview)
		wg.Wait()

		if !errors.Is(rmErr, context.Canceled) {
			t.Fatalf("canceled waiting rm err = %v, want context.Canceled", rmErr)
		}
		if got := writeReadDiskFile(t, env.mgr, draftRel); got != "# v2\n\n更新。\n" {
			t.Fatalf("draft should remain intact after canceled rm, got %q", got)
		}
	})
}

func TestMutatingTools_WorkspacePrefixRoundTrip(t *testing.T) {
	env := writeNewTestEnv(t, nil)
	chain := core.NewPolicyChain(env.policy)

	plainRel := "projects/CT-26114/deliverables/person-qiu/prefixed-draft.md"
	prefixedPath := "workspace:" + plainRel

	writeInput, err := json.Marshal(map[string]any{
		"path":    prefixedPath,
		"content": "# 资料清单\n\n第1版内容。\n",
	})
	if err != nil {
		t.Fatalf("marshal write input: %v", err)
	}
	writeCall := core.Call{ToolName: tools.ToolNameWrite, Input: writeInput}
	wMeta, err := core.ResolveCallMetadata(context.Background(), env.writeTool, writeCall)
	if err != nil {
		t.Fatalf("ResolveCallMetadata(write): %v", err)
	}
	wDec, err := chain.Evaluate(context.Background(), core.PolicyRequest{
		Call:                writeCall,
		ResolvedTarget:      wMeta.ResolvedTarget,
		EffectiveSideEffect: wMeta.SideEffect,
	})
	if err != nil || !wDec.IsAllowed() {
		t.Fatalf("PolicyHook(write workspace:...) = (%+v, %v), want PolicyAllow", wDec, err)
	}
	wRes, err := env.writeTool.Execute(context.Background(), writeCall)
	if err != nil || wRes.IsError {
		t.Fatalf("write workspace:... failed: err=%v out=%s", err, wRes.Output)
	}
	v1 := wRes.Metadata["version"]

	editInput, err := json.Marshal(map[string]any{
		"path":             prefixedPath,
		"old_text":         "第1版内容。",
		"new_text":         "第2版内容。",
		"expected_version": v1,
	})
	if err != nil {
		t.Fatalf("marshal edit input: %v", err)
	}
	editCall := core.Call{ToolName: tools.ToolNameEdit, Input: editInput}
	eMeta, err := core.ResolveCallMetadata(context.Background(), env.editTool, editCall)
	if err != nil {
		t.Fatalf("ResolveCallMetadata(edit): %v", err)
	}
	eDec, err := chain.Evaluate(context.Background(), core.PolicyRequest{
		Call:                editCall,
		ResolvedTarget:      eMeta.ResolvedTarget,
		EffectiveSideEffect: eMeta.SideEffect,
	})
	if err != nil || !eDec.IsAllowed() {
		t.Fatalf("PolicyHook(edit workspace:...) = (%+v, %v), want PolicyAllow", eDec, err)
	}
	eRes, err := env.editTool.Execute(context.Background(), editCall)
	if err != nil || eRes.IsError {
		t.Fatalf("edit workspace:... failed: err=%v out=%s", err, eRes.Output)
	}
	if got := writeReadDiskFile(t, env.mgr, plainRel); !strings.Contains(got, "第2版内容。") {
		t.Fatalf("edited disk content missing update: %q", got)
	}

	rmInput, err := json.Marshal(map[string]any{"path": prefixedPath})
	if err != nil {
		t.Fatalf("marshal rm input: %v", err)
	}
	rmCall := core.Call{ToolName: ToolNameRM, Input: rmInput}
	rMeta, err := core.ResolveCallMetadata(context.Background(), env.rmTool, rmCall)
	if err != nil {
		t.Fatalf("ResolveCallMetadata(rm): %v", err)
	}
	rDec, err := chain.Evaluate(context.Background(), core.PolicyRequest{
		Call:                rmCall,
		ResolvedTarget:      rMeta.ResolvedTarget,
		EffectiveSideEffect: rMeta.SideEffect,
	})
	if err != nil || !rDec.IsAllowed() {
		t.Fatalf("PolicyHook(rm workspace:...) = (%+v, %v), want PolicyAllow", rDec, err)
	}
	rRes, err := env.rmTool.Execute(context.Background(), rmCall)
	if err != nil || rRes.IsError {
		t.Fatalf("rm workspace:... failed: err=%v out=%s", err, rRes.Output)
	}
	absPath, err := env.mgr.ResolvePath(plainRel)
	if err != nil {
		t.Fatalf("ResolvePath: %v", err)
	}
	if _, err := os.Stat(absPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("prefixed draft should be deleted, stat err = %v", err)
	}
	audits, err := env.mgr.ReadAudits(writeTestProjectID)
	if err != nil {
		t.Fatalf("ReadAudits: %v", err)
	}
	if _, exists := audits.Records["deliverables/person-qiu/prefixed-draft.md"]; exists {
		t.Fatal("prefixed draft audit record should be cleaned")
	}
}
