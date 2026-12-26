package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/wax0629/cangting-agent/internal/workspace"
	"github.com/wax0629/cangting-agent/internal/workspace/seed"
	"github.com/wax0629/eri/pkg/core"
	"github.com/wax0629/eri/pkg/core/model"
	"github.com/wax0629/eri/pkg/core/store"
)

func ctxTestNewSeededManager(t *testing.T) *workspace.Manager {
	t.Helper()
	dir := t.TempDir()
	if _, err := seed.EnsureInitialized(dir); err != nil {
		t.Fatalf("seed.EnsureInitialized: %v", err)
	}
	mgr, err := workspace.New(dir)
	if err != nil {
		t.Fatalf("workspace.New: %v", err)
	}
	return mgr
}

func ctxTestCountLines(s string) int {
	if s == "" {
		return 0
	}
	return strings.Count(s, "\n") + 1
}

func TestBuildSystemPrompt(t *testing.T) {
	t.Parallel()

	got := BuildSystemPrompt()
	if strings.TrimSpace(got) == "" {
		t.Fatal("BuildSystemPrompt returned empty string")
	}

	requiredSnippets := []string{
		"read",
		"edit",
		"write",
		"ls",
		"grep",
		"rm",
		"600 行",
		"32 KiB",
		"先规则台账、后交付草稿",
		"增量最小改动",
		"并行",
		"truncated",
		"offset",
		"expected_version",
		"create_only",
		"projects/<project_id>/",
		"sources/<文件名>.md",
		"deliverables/<person_id|_shared>/<文件名>.md",
		"project.json",
		"people.json",
		"board.json",
		"[]",
		"null",
		"active | on_hold | closed",
		"active | needs_eval | optional | on_hold",
		"pending | confirmed | dismissed",
		"始终保持 \"pending\"",
		"大小写不敏感唯一",
		"redline | guideline",
		"blocked | todo | resolved",
		"[LOCKED]",
		"resolved_by_user",
		"cross_project",
		"ErrFirewallRejected",
		"YAML frontmatter",
	}
	for _, want := range requiredSnippets {
		if !strings.Contains(got, want) {
			t.Errorf("BuildSystemPrompt missing required guidance snippet %q", want)
		}
	}
	if strings.Contains(got, "返回带行号的正文") {
		t.Errorf("BuildSystemPrompt must not claim read returns line-numbered body text")
	}

	forbiddenSeedTerms := []string{
		"砚湖",
		"北洄河",
		"湾屿",
		"望桐",
		"汐眼",
		"沅砺",
		"兴海",
		"邱",
		"贺旭",
		"吕师傅",
		"温老师",
		"唐沐",
		"魏巍",
		"周总",
		"许工",
		"林可",
		"小方",
		"CT-26114",
		"CT-26110",
		"CT-26107",
	}
	for _, term := range forbiddenSeedTerms {
		if strings.Contains(got, term) {
			t.Errorf("BuildSystemPrompt must not hardcode seed proper noun %q", term)
		}
	}
}

func TestNewWorkspaceContextHook_NilManager(t *testing.T) {
	t.Parallel()

	hook, err := NewWorkspaceContextHook(nil)
	if err == nil {
		t.Fatal("expected error for nil workspace manager")
	}
	if hook != nil {
		t.Fatalf("expected nil hook on error, got %#v", hook)
	}
}

func TestResolveWorkspaceProjectID(t *testing.T) {
	t.Parallel()

	eriPrjID := store.NewProjectID()

	cases := []struct {
		name string
		sess store.Session
		want string
	}{
		{
			name: "workspace_project_id_wins_over_project_id_and_session",
			sess: store.Session{
				ProjectID: eriPrjID,
				Metadata:  json.RawMessage(`{"workspace_project_id":"CT-26114","project_id":"CT-26110"}`),
			},
			want: "CT-26114",
		},
		{
			name: "fallback_to_metadata_project_id_when_workspace_project_id_wrong_type",
			sess: store.Session{
				ProjectID: eriPrjID,
				Metadata:  json.RawMessage(`{"workspace_project_id":123,"project_id":"CT-26110"}`),
			},
			want: "CT-26110",
		},
		{
			name: "fallback_to_metadata_project_id_when_workspace_project_id_blank",
			sess: store.Session{
				ProjectID: "CT-26107",
				Metadata:  json.RawMessage(`{"workspace_project_id":"  ","project_id":"CT-26114"}`),
			},
			want: "CT-26114",
		},
		{
			name: "fallback_to_session_project_id_on_invalid_metadata_json",
			sess: store.Session{
				ProjectID: "CT-26114",
				Metadata:  json.RawMessage(`{invalid`),
			},
			want: "CT-26114",
		},
		{
			name: "eri_internal_prj_id_without_metadata_returns_empty",
			sess: store.Session{
				ProjectID: eriPrjID,
			},
			want: "",
		},
		{
			name: "direct_workspace_project_id_in_session",
			sess: store.Session{
				ProjectID: " CT-26114 ",
			},
			want: "CT-26114",
		},
		{
			name: "empty_session_returns_empty",
			sess: store.Session{},
			want: "",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := ResolveWorkspaceProjectID(tc.sess); got != tc.want {
				t.Fatalf("ResolveWorkspaceProjectID() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestWorkspaceContextHook_SeedCT26114(t *testing.T) {
	t.Parallel()

	mgr := ctxTestNewSeededManager(t)
	hook, err := NewWorkspaceContextHook(mgr)
	if err != nil {
		t.Fatalf("NewWorkspaceContextHook: %v", err)
	}

	contrib, err := hook.BuildContext(context.Background(), core.ContextHookInput{
		Session: store.Session{ID: "sess-1", ProjectID: "CT-26114"},
		StepNo:  1,
	})
	if err != nil {
		t.Fatalf("BuildContext: %v", err)
	}
	if len(contrib.Layer1Segments) != 3 {
		t.Fatalf("expected 3 Layer1Segments, got %d", len(contrib.Layer1Segments))
	}

	companySeg := contrib.Layer1Segments[0]
	indexSeg := contrib.Layer1Segments[1]
	briefSeg := contrib.Layer1Segments[2]

	manual, err := mgr.ReadCompanyManual()
	if err != nil {
		t.Fatalf("ReadCompanyManual: %v", err)
	}
	if !strings.Contains(companySeg, strings.TrimSpace(manual)) {
		t.Errorf("company segment does not contain full company/product-manual.md")
	}

	for _, want := range []string{"CT-26114 [CURRENT]", "CT-26110", "CT-26107"} {
		if !strings.Contains(indexSeg, want) {
			t.Errorf("project index segment missing %q:\n%s", want, indexSeg)
		}
	}
	if strings.Contains(indexSeg, "CT-26110 [CURRENT]") || strings.Contains(indexSeg, "CT-26107 [CURRENT]") {
		t.Errorf("only active project CT-26114 should be marked [CURRENT]:\n%s", indexSeg)
	}

	bundle, err := mgr.GetProjectBundle("CT-26114")
	if err != nil {
		t.Fatalf("GetProjectBundle: %v", err)
	}

	for _, want := range []string{
		"projects/CT-26114/project.json",
		"projects/CT-26114/people.json",
		"projects/CT-26114/board.json",
		fmt.Sprintf("projects/CT-26114/AGENT.md (%d lines)", readCountLines([]byte(bundle.AgentMD))),
		"ws-dam-inspection",
		"ws-intake-clearing",
		"cu-budget-framework",
		"cf-pack-and-framework",
		"cross_project=CT-26110(transferred=false)",
	} {
		if !strings.Contains(briefSeg, want) {
			t.Errorf("project brief missing %q", want)
		}
	}

	for _, g := range bundle.Project.Guardrails {
		if !strings.Contains(briefSeg, g.ID) || !strings.Contains(briefSeg, g.Content) {
			t.Errorf("project brief missing guardrail %s full content", g.ID)
		}
		wantLevel := "[GUIDELINE]"
		if g.Level == workspace.RuleLevelRedline {
			wantLevel = "[REDLINE]"
		}
		if !strings.Contains(briefSeg, g.ID+" "+wantLevel) {
			t.Errorf("project brief missing guardrail level tag %s %s", g.ID, wantLevel)
		}
	}
	for _, person := range bundle.People.People {
		if !strings.Contains(briefSeg, person.ID) || !strings.Contains(briefSeg, person.Name) {
			t.Errorf("project brief missing person %s", person.ID)
		}
		for _, rule := range person.Boundaries {
			if !strings.Contains(briefSeg, rule.ID) || !strings.Contains(briefSeg, rule.Content) {
				t.Errorf("project brief missing person %s boundary %s full content", person.ID, rule.ID)
			}
		}
	}
	for _, src := range bundle.Sources {
		want := "projects/CT-26114/" + src.RelPath
		if !strings.Contains(briefSeg, want) {
			t.Errorf("project brief missing source file %q", want)
		}
		if src.SizeBytes > 0 && !strings.Contains(briefSeg, fmt.Sprintf("%d B", src.SizeBytes)) {
			t.Errorf("project brief missing byte size for source %q", want)
		}
		if src.UpdatedAt != "" && !strings.Contains(briefSeg, "updated "+src.UpdatedAt) {
			t.Errorf("project brief missing updated timestamp for source %q", want)
		}
	}
	for _, deliv := range bundle.Deliverables {
		want := "projects/CT-26114/" + deliv.RelPath
		if !strings.Contains(briefSeg, want) {
			t.Errorf("project brief missing deliverable file %q", want)
		}
		if !strings.Contains(briefSeg, "[audit: pass]") {
			t.Errorf("project brief missing [audit: pass] tag for audited deliverable %q", want)
		}
	}

	rawJSONLines := 0
	for _, name := range []string{"project.json", "people.json", "board.json"} {
		abs, rerr := mgr.ResolvePath(filepath.Join("projects", "CT-26114", name))
		if rerr != nil {
			t.Fatalf("ResolvePath(%s): %v", name, rerr)
		}
		data, rerr := os.ReadFile(abs)
		if rerr != nil {
			t.Fatalf("ReadFile(%s): %v", name, rerr)
		}
		rawJSONLines += ctxTestCountLines(strings.TrimRight(string(data), "\n"))
	}
	briefLines := ctxTestCountLines(briefSeg)
	if rawJSONLines < 600 {
		t.Fatalf("expected raw CT-26114 JSON total lines >= 600, got %d", rawJSONLines)
	}
	if briefLines >= 220 {
		t.Errorf("compact brief has %d lines, want < 220 (raw JSON total %d lines)", briefLines, rawJSONLines)
	}

	foldedLongQuotes := []string{
		"咱那框架是维修那边，我们查坝子走的哪一个还不一定，这个话我不能在这儿说是你们接了",
		"哎，检查是检查，清是清。说句实话，看一眼你跟我讲能整我也不敢点头",
		"目前只要能跟我之前那几个点，那个每个点上次长什么样，这次长什么样",
		"小林，明天下午那个单子你直接发我，我好分给他们几个去找",
		"周四我们交接班碰一下，你不用专门跑过来",
		"别给我写一堆你们自己那个介绍，那个贺工给我转了两份了",
		"还有望桐7号墩那张表，许工说打出来最右边一列没了，你调一下再发我个 PDF 吧",
		"这个是我们测试那边自己拍的，矿泉水瓶，那个是剪过的。今天带的是演示的一个不是实际在水库的",
	}
	for _, quote := range foldedLongQuotes {
		if strings.Contains(briefSeg, quote) {
			t.Errorf("compact brief leaked verbatim quote %q", quote)
		}
	}
	if !strings.Contains(briefSeg, "[3 quotes]") || !strings.Contains(briefSeg, "[raised:3 quotes, resolved:0 quotes]") {
		t.Errorf("compact brief missing folded quote count tags")
	}
}

func TestWorkspaceContextHook_CompanyDocsSortedAndAuditBlock(t *testing.T) {
	t.Parallel()

	mgr := ctxTestNewSeededManager(t)
	extraPath, err := mgr.ResolvePath("company/a-pricing-policy.md")
	if err != nil {
		t.Fatalf("ResolvePath: %v", err)
	}
	if err := os.WriteFile(extraPath, []byte("# 报价审批原则\n\n未核价不得对外报数。\n"), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	audits, err := mgr.ReadAudits("CT-26114")
	if err != nil {
		t.Fatalf("ReadAudits: %v", err)
	}
	const targetDeliv = "deliverables/person-he/分项粗估与望桐表跟进回复.md"
	rec := audits.Records[targetDeliv]
	rec.Passed = false
	audits.Records[targetDeliv] = rec
	if err := mgr.SaveAudits("CT-26114", audits); err != nil {
		t.Fatalf("SaveAudits: %v", err)
	}

	hook, err := NewWorkspaceContextHook(mgr)
	if err != nil {
		t.Fatalf("NewWorkspaceContextHook: %v", err)
	}
	contrib, err := hook.BuildContext(context.Background(), core.ContextHookInput{
		Session: store.Session{ID: "sess-sort", ProjectID: "CT-26114"},
		StepNo:  1,
	})
	if err != nil {
		t.Fatalf("BuildContext: %v", err)
	}

	companySeg := contrib.Layer1Segments[0]
	idxFirst := strings.Index(companySeg, "### company/a-pricing-policy.md")
	idxSecond := strings.Index(companySeg, "### company/product-manual.md")
	if idxFirst < 0 || idxSecond < 0 || idxFirst >= idxSecond {
		t.Errorf("expected company docs sorted lexicographically, got:\n%s", companySeg)
	}
	if !strings.Contains(companySeg, "未核价不得对外报数。") {
		t.Errorf("company segment missing additional company doc body")
	}

	briefSeg := contrib.Layer1Segments[2]
	if !strings.Contains(briefSeg, "projects/CT-26114/"+targetDeliv) || !strings.Contains(briefSeg, "[audit: block]") {
		t.Errorf("expected [audit: block] marker for blocked deliverable:\n%s", briefSeg)
	}
}

func TestWorkspaceContextHook_CompanySecurityIsolation(t *testing.T) {
	t.Parallel()

	t.Run("skips_cross_subdomain_hidden_symlinks_and_binary_files", func(t *testing.T) {
		t.Parallel()
		mgr := ctxTestNewSeededManager(t)

		const (
			secretState  = "SECRET_STATE_DB_TOKEN"
			secretBinary = "SECRET_BINARY_PAYLOAD"
		)
		if err := os.WriteFile(filepath.Join(mgr.DataDir(), "state.db"), []byte(secretState), 0o600); err != nil {
			t.Fatalf("write state.db: %v", err)
		}

		companyDir := filepath.Join(mgr.DataDir(), "company")
		symlinks := map[string]string{
			"leak-state.md":   "../state.db",
			"leak-audits.md":  "../projects/CT-26114/.audits.json",
			"leak-project.md": "../projects/CT-26110/project.json",
			"leak-dir.md":     "../projects/CT-26114",
		}
		for name, target := range symlinks {
			if err := os.Symlink(target, filepath.Join(companyDir, name)); err != nil {
				t.Fatalf("Symlink(%s): %v", name, err)
			}
		}
		if err := os.WriteFile(filepath.Join(companyDir, "binary-nul.md"), []byte("header\x00"+secretBinary), 0o600); err != nil {
			t.Fatalf("write binary-nul.md: %v", err)
		}
		if err := os.WriteFile(filepath.Join(companyDir, "bad-utf8.md"), []byte{0xff, 0xfe, 'x', 'y'}, 0o600); err != nil {
			t.Fatalf("write bad-utf8.md: %v", err)
		}

		hook, err := NewWorkspaceContextHook(mgr)
		if err != nil {
			t.Fatalf("NewWorkspaceContextHook: %v", err)
		}
		contrib, err := hook.BuildContext(context.Background(), core.ContextHookInput{
			Session: store.Session{ID: "sess-sec", ProjectID: "CT-26114"},
		})
		if err != nil {
			t.Fatalf("BuildContext: %v", err)
		}
		if len(contrib.Layer1Segments) != 3 {
			t.Fatalf("expected 3 segments, got %d", len(contrib.Layer1Segments))
		}

		companySeg := contrib.Layer1Segments[0]
		if !strings.Contains(companySeg, "### company/product-manual.md") {
			t.Errorf("company segment missing legitimate product-manual.md")
		}
		for _, forbidden := range []string{
			"leak-state.md",
			"leak-audits.md",
			"leak-project.md",
			"leak-dir.md",
			"binary-nul.md",
			"bad-utf8.md",
			secretState,
			secretBinary,
			"rule-qiu-no-16w-framework",
		} {
			if strings.Contains(companySeg, forbidden) {
				t.Errorf("company segment leaked forbidden content %q", forbidden)
			}
		}
	})

	t.Run("rejects_symlinked_company_directory", func(t *testing.T) {
		t.Parallel()
		mgr, err := workspace.New(t.TempDir())
		if err != nil {
			t.Fatalf("workspace.New: %v", err)
		}
		targetDir := filepath.Join(mgr.DataDir(), "projects")
		if err := os.MkdirAll(targetDir, 0o750); err != nil {
			t.Fatalf("MkdirAll: %v", err)
		}
		if err := os.Symlink(targetDir, filepath.Join(mgr.DataDir(), "company")); err != nil {
			t.Fatalf("Symlink: %v", err)
		}

		hook, err := NewWorkspaceContextHook(mgr)
		if err != nil {
			t.Fatalf("NewWorkspaceContextHook: %v", err)
		}
		if _, err := hook.BuildContext(context.Background(), core.ContextHookInput{}); !errors.Is(err, ErrPathOutsideScope) {
			t.Fatalf("expected ErrPathOutsideScope for symlinked company dir, got %v", err)
		}
	})
}

func TestWorkspaceContextHook_LiveSyncAndLockedMarkers(t *testing.T) {
	t.Parallel()

	mgr := ctxTestNewSeededManager(t)
	hook, err := NewWorkspaceContextHook(mgr)
	if err != nil {
		t.Fatalf("NewWorkspaceContextHook: %v", err)
	}

	before, err := hook.BuildContext(context.Background(), core.ContextHookInput{
		Session: store.Session{ID: "sess-sync", ProjectID: "CT-26114"},
		StepNo:  1,
	})
	if err != nil {
		t.Fatalf("BuildContext before: %v", err)
	}
	if strings.Contains(before.Layer1Segments[2], "[LOCKED]") {
		t.Fatalf("initial seed CT-26114 should not have [LOCKED] markers")
	}

	proj, err := mgr.ReadProject("CT-26114")
	if err != nil {
		t.Fatalf("ReadProject: %v", err)
	}
	proj.CardUpdates[0].Status = workspace.CardUpdateStatusConfirmed
	proj.CardUpdates[1].Status = workspace.CardUpdateStatusDismissed
	if err := mgr.SaveProject("CT-26114", proj); err != nil {
		t.Fatalf("SaveProject: %v", err)
	}

	board, err := mgr.ReadBoard("CT-26114")
	if err != nil {
		t.Fatalf("ReadBoard: %v", err)
	}
	board.Items[0].Column = workspace.BoardColumnResolved
	board.Items[0].ResolvedByUser = true
	board.Items[0].ResolutionNote = "销售电话确认后人工勾选关闭"
	if err := mgr.SaveBoard("CT-26114", board); err != nil {
		t.Fatalf("SaveBoard: %v", err)
	}

	after, err := hook.BuildContext(context.Background(), core.ContextHookInput{
		Session: store.Session{ID: "sess-sync", ProjectID: "CT-26114"},
		StepNo:  2,
	})
	if err != nil {
		t.Fatalf("BuildContext after: %v", err)
	}
	brief := after.Layer1Segments[2]
	for _, want := range []string{
		proj.CardUpdates[0].ID + " [confirmed][LOCKED]",
		proj.CardUpdates[1].ID + " [dismissed][LOCKED]",
		board.Items[0].ID + " [resolved][LOCKED]",
		"销售电话确认后人工勾选关闭",
	} {
		if !strings.Contains(brief, want) {
			t.Errorf("updated brief missing %q:\n%s", want, brief)
		}
	}
}

func TestWorkspaceContextHook_GracefulDegradationAndErrors(t *testing.T) {
	t.Parallel()

	t.Run("empty_project_id_degrades_to_company_and_index", func(t *testing.T) {
		t.Parallel()
		mgr := ctxTestNewSeededManager(t)
		hook, err := NewWorkspaceContextHook(mgr)
		if err != nil {
			t.Fatalf("NewWorkspaceContextHook: %v", err)
		}
		contrib, err := hook.BuildContext(context.Background(), core.ContextHookInput{
			Session: store.Session{ID: "sess-empty", ProjectID: ""},
		})
		if err != nil {
			t.Fatalf("BuildContext: %v", err)
		}
		if len(contrib.Layer1Segments) != 2 {
			t.Fatalf("expected 2 segments, got %d", len(contrib.Layer1Segments))
		}
		if strings.Contains(contrib.Layer1Segments[1], "[CURRENT]") {
			t.Errorf("index should not mark any project [CURRENT] when ProjectID is empty")
		}
	})

	t.Run("missing_project_dir_degrades_without_error_or_current_marker", func(t *testing.T) {
		t.Parallel()
		mgr := ctxTestNewSeededManager(t)
		hook, err := NewWorkspaceContextHook(mgr)
		if err != nil {
			t.Fatalf("NewWorkspaceContextHook: %v", err)
		}
		contrib, err := hook.BuildContext(context.Background(), core.ContextHookInput{
			Session: store.Session{
				ID:        "sess-missing",
				ProjectID: store.NewProjectID(),
				Metadata:  json.RawMessage(`{"workspace_project_id":"CT-99999"}`),
			},
		})
		if err != nil {
			t.Fatalf("BuildContext: %v", err)
		}
		if len(contrib.Layer1Segments) != 2 {
			t.Fatalf("expected 2 segments on deleted project dir, got %d", len(contrib.Layer1Segments))
		}
		if strings.Contains(contrib.Layer1Segments[1], "[CURRENT]") {
			t.Errorf("index must not mark [CURRENT] when active project dir is missing:\n%s", contrib.Layer1Segments[1])
		}
	})

	for _, missingFile := range []string{"project.json", "people.json", "board.json"} {
		t.Run("missing_core_file_"+missingFile+"_returns_error", func(t *testing.T) {
			t.Parallel()
			mgr := ctxTestNewSeededManager(t)
			target, err := mgr.ResolvePath(filepath.Join("projects", "CT-26114", missingFile))
			if err != nil {
				t.Fatalf("ResolvePath: %v", err)
			}
			if err := os.Remove(target); err != nil {
				t.Fatalf("Remove(%s): %v", missingFile, err)
			}

			hook, err := NewWorkspaceContextHook(mgr)
			if err != nil {
				t.Fatalf("NewWorkspaceContextHook: %v", err)
			}
			_, err = hook.BuildContext(context.Background(), core.ContextHookInput{
				Session: store.Session{ID: "sess-corrupt", ProjectID: "CT-26114"},
			})
			if !errors.Is(err, workspace.ErrNotFound) {
				t.Fatalf("expected workspace.ErrNotFound when %s is missing from existing project dir, got %v", missingFile, err)
			}
		})
	}

	t.Run("corrupted_project_json_returns_error", func(t *testing.T) {
		t.Parallel()
		mgr := ctxTestNewSeededManager(t)
		badPath, err := mgr.ResolvePath("projects/CT-26114/project.json")
		if err != nil {
			t.Fatalf("ResolvePath: %v", err)
		}
		if err := os.WriteFile(badPath, []byte("{broken json"), 0o600); err != nil {
			t.Fatalf("WriteFile: %v", err)
		}
		hook, err := NewWorkspaceContextHook(mgr)
		if err != nil {
			t.Fatalf("NewWorkspaceContextHook: %v", err)
		}
		if _, err := hook.BuildContext(context.Background(), core.ContextHookInput{
			Session: store.Session{ID: "sess-bad", ProjectID: "CT-26114"},
		}); err == nil {
			t.Fatal("expected error for corrupted project.json")
		}
	})

	t.Run("canceled_context_returns_error", func(t *testing.T) {
		t.Parallel()
		mgr := ctxTestNewSeededManager(t)
		hook, err := NewWorkspaceContextHook(mgr)
		if err != nil {
			t.Fatalf("NewWorkspaceContextHook: %v", err)
		}
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if _, err := hook.BuildContext(ctx, core.ContextHookInput{
			Session: store.Session{ID: "sess-cancel", ProjectID: "CT-26114"},
		}); err == nil {
			t.Fatal("expected context cancellation error")
		}
	})

	t.Run("missing_company_dir_degrades_cleanly", func(t *testing.T) {
		t.Parallel()
		mgr, err := workspace.New(t.TempDir())
		if err != nil {
			t.Fatalf("workspace.New: %v", err)
		}
		hook, err := NewWorkspaceContextHook(mgr)
		if err != nil {
			t.Fatalf("NewWorkspaceContextHook: %v", err)
		}
		contrib, err := hook.BuildContext(context.Background(), core.ContextHookInput{
			Session: store.Session{ID: "sess-empty-ws"},
		})
		if err != nil {
			t.Fatalf("BuildContext: %v", err)
		}
		if len(contrib.Layer1Segments) != 1 || !strings.Contains(contrib.Layer1Segments[0], "暂无项目") {
			t.Fatalf("unexpected segments for empty workspace: %#v", contrib.Layer1Segments)
		}
	})
}

func TestWorkspaceContextHook_ConcurrentReadWriteRace(t *testing.T) {
	t.Parallel()

	mgr := ctxTestNewSeededManager(t)
	hook, err := NewWorkspaceContextHook(mgr)
	if err != nil {
		t.Fatalf("NewWorkspaceContextHook: %v", err)
	}

	origManual, err := mgr.ReadCompanyManual()
	if err != nil {
		t.Fatalf("ReadCompanyManual: %v", err)
	}
	origProj, err := mgr.ReadProject("CT-26114")
	if err != nil {
		t.Fatalf("ReadProject: %v", err)
	}
	origBoard, err := mgr.ReadBoard("CT-26114")
	if err != nil {
		t.Fatalf("ReadBoard: %v", err)
	}

	const (
		readers    = 4
		iterations = 20
	)
	var (
		wg    sync.WaitGroup
		errCh = make(chan error, (readers+3)*iterations)
	)

	for r := range readers {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := range iterations {
				contrib, berr := hook.BuildContext(context.Background(), core.ContextHookInput{
					Session: store.Session{ID: fmt.Sprintf("sess-%d", id), ProjectID: "CT-26114"},
					StepNo:  i + 1,
				})
				if berr != nil {
					errCh <- fmt.Errorf("reader %d iter %d: %w", id, i, berr)
					return
				}
				if len(contrib.Layer1Segments) != 3 {
					errCh <- fmt.Errorf("reader %d iter %d: got %d segments, want 3", id, i, len(contrib.Layer1Segments))
					return
				}
				if !strings.Contains(contrib.Layer1Segments[2], "gr-no-16w-to-client [REDLINE]") {
					errCh <- fmt.Errorf("reader %d iter %d: missing redline guardrail", id, i)
					return
				}
			}
		}(r)
	}

	wg.Add(3)
	go func() {
		defer wg.Done()
		for i := range iterations {
			p := origProj
			p.Stage = fmt.Sprintf("阶段同步-%02d", i)
			if serr := mgr.SaveProject("CT-26114", p); serr != nil {
				errCh <- fmt.Errorf("SaveProject iter %d: %w", i, serr)
				return
			}
		}
	}()
	go func() {
		defer wg.Done()
		for i := range iterations {
			b := origBoard
			items := append([]workspace.BoardItem(nil), origBoard.Items...)
			items[0].Deadline = fmt.Sprintf("第%d轮核实前", i)
			b.Items = items
			if serr := mgr.SaveBoard("CT-26114", b); serr != nil {
				errCh <- fmt.Errorf("SaveBoard iter %d: %w", i, serr)
				return
			}
		}
	}()
	go func() {
		defer wg.Done()
		for i := range iterations {
			if serr := mgr.WriteCompanyManual(fmt.Sprintf("%s\n<!-- rev %d -->\n", strings.TrimSpace(origManual), i)); serr != nil {
				errCh <- fmt.Errorf("WriteCompanyManual iter %d: %w", i, serr)
				return
			}
		}
	}()

	wg.Wait()
	close(errCh)
	for cerr := range errCh {
		t.Error(cerr)
	}
}

func TestRenderProjectBrief_DeterministicAndPeers(t *testing.T) {
	t.Parallel()

	bundleA := workspace.ProjectBundle{
		Project: workspace.Project{
			ID:        "CT-30001",
			Name:      "演示项目",
			ClientOrg: "甲单位",
			Status:    workspace.ProjectStatusActive,
			Stage:     "初访阶段",
			Summary:   "测试确定性输出",
		},
		Sources: []workspace.FileEntry{
			{RelPath: "sources/b.md", Lines: 20},
			{RelPath: "sources/a.md", Lines: 10},
		},
		Deliverables: []workspace.FileEntry{
			{RelPath: "deliverables/_shared/z.md", Lines: 15},
			{RelPath: "deliverables/_shared/a.md", Lines: 5},
		},
		Audits: workspace.AuditsFile{
			Records: map[string]workspace.FirewallAuditRecord{
				"deliverables/_shared/a.md": {Passed: true},
				"deliverables/_shared/z.md": {Passed: false},
			},
		},
	}
	bundleB := bundleA
	bundleB.Sources = []workspace.FileEntry{bundleA.Sources[1], bundleA.Sources[0]}
	bundleB.Deliverables = []workspace.FileEntry{bundleA.Deliverables[1], bundleA.Deliverables[0]}

	peersA := []workspace.Project{
		{ID: "CT-30001", Name: "应被过滤的当前项目"},
		{ID: "CT-30002", Name: "兄弟项目二", ClientOrg: "乙单位", Status: workspace.ProjectStatusActive, Stage: "方案中"},
		{ID: "CT-30003", Name: "兄弟项目三", ClientOrg: "丙单位", Status: workspace.ProjectStatusOnHold, Stage: "暂缓"},
	}
	peersB := []workspace.Project{peersA[2], peersA[0], peersA[1]}

	outA := RenderProjectBrief(bundleA, peersA)
	outB := RenderProjectBrief(bundleB, peersB)
	if outA != outB {
		t.Fatalf("RenderProjectBrief is not deterministic across input orderings:\n--- A ---\n%s\n--- B ---\n%s", outA, outB)
	}
	if !strings.Contains(outA, "projects/CT-30001/AGENT.md (未创建)") {
		t.Errorf("expected AGENT.md (未创建) label when AgentMD is empty:\n%s", outA)
	}
	if strings.Contains(outA, "应被过滤的当前项目") {
		t.Errorf("peers section must exclude current project")
	}
	if !strings.Contains(outA, "CT-30003") || !strings.Contains(outA, "CT-30002") {
		t.Errorf("peers section missing peer projects:\n%s", outA)
	}
	if strings.Index(outA, "sources/a.md") >= strings.Index(outA, "sources/b.md") {
		t.Errorf("sources must be sorted ascending:\n%s", outA)
	}
	if !strings.Contains(outA, "deliverables/_shared/a.md (5 lines) [audit: pass]") ||
		!strings.Contains(outA, "deliverables/_shared/z.md (15 lines) [audit: block]") {
		t.Errorf("deliverables audit tags mismatch:\n%s", outA)
	}
}

func TestWorkspaceContextHook_CoreRuntimeReplayIntegration(t *testing.T) {
	t.Parallel()

	mgr := ctxTestNewSeededManager(t)
	hook, err := NewWorkspaceContextHook(mgr)
	if err != nil {
		t.Fatalf("NewWorkspaceContextHook: %v", err)
	}

	replayProv := model.NewReplayProvider([]model.ReplayTurn{
		{
			Events: []model.StreamEvent{
				{Type: model.StreamEventTextDelta, Delta: "已核对当前项目简报与全部对外红线。"},
				{Type: model.StreamEventDone, StopReason: model.StopReasonStop},
			},
		},
	})

	var (
		wireMu     sync.Mutex
		wireEvents []model.WireRequestEvent
	)
	observer := model.WireObserverFunc(func(_ context.Context, ev model.WireRequestEvent) {
		wireMu.Lock()
		defer wireMu.Unlock()
		wireEvents = append(wireEvents, ev.Clone())
	})

	homeDir := t.TempDir()
	st, err := store.Open(filepath.Join(homeDir, "state.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	spec := model.ModelSpec{
		Provider:      "mock",
		Model:         "replay-v1",
		WireAPI:       model.WireAPIOpenAICompletions,
		ContextWindow: 128000,
		MaxOutput:     4096,
		SupportsTools: true,
	}

	rt, err := core.New(
		core.WithHome(homeDir),
		core.WithStore(st),
		core.WithDefaultModel("mock/replay-v1"),
		core.WithModelSpec("mock/replay-v1", spec),
		core.WithProvider("mock", replayProv),
		core.WithSystemPrompt(BuildSystemPrompt()),
		core.WithContextHooks(hook),
		core.WithWireObservers(observer),
	)
	if err != nil {
		t.Fatalf("core.New: %v", err)
	}
	t.Cleanup(func() { _ = rt.Close() })

	ctx := context.Background()
	prj, err := st.CreateProject(ctx, store.Project{Name: "CT-26114"})
	if err != nil {
		t.Fatalf("CreateProject: %v", err)
	}
	metaBytes, err := json.Marshal(map[string]string{SessionMetadataKeyWorkspaceProjectID: "CT-26114"})
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}
	sess, err := st.CreateSession(ctx, store.Session{
		ProjectID:   prj.ID,
		Title:       "CT-26114",
		ActiveModel: "mock/replay-v1",
		Metadata:    metaBytes,
	})
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	if _, err := st.AppendMessage(ctx, store.StoredMessage{
		SessionID: sess.ID,
		Role:      model.RoleUser,
		Content:   []model.ContentBlock{{Type: model.BlockTypeText, Text: "请总结当前项目的关键红线。"}},
	}); err != nil {
		t.Fatalf("AppendMessage: %v", err)
	}
	run, err := st.CreateRun(ctx, store.Run{
		SessionID:   sess.ID,
		ToolProfile: string(core.ToolProfileFull),
		Status:      store.RunStatusQueued,
	})
	if err != nil {
		t.Fatalf("CreateRun: %v", err)
	}

	finished, err := rt.ExecuteRun(ctx, run, core.RunExecOptions{})
	if err != nil {
		t.Fatalf("ExecuteRun: %v", err)
	}
	if finished.Status != store.RunStatusCompleted {
		t.Fatalf("expected run completed, got status=%s err=%q", finished.Status, finished.ErrorMessage)
	}

	calls := replayProv.Calls()
	if len(calls) != 1 {
		t.Fatalf("expected 1 replay provider call, got %d", len(calls))
	}
	sys := calls[0].Request.System
	for _, want := range []string{
		BuildSystemPrompt(),
		"## 公司知识与能力边界（只读）",
		"「汐眼 S2」",
		"## 工作区项目目录索引",
		"CT-26114 [CURRENT]",
		"CT-26110",
		"CT-26107",
		"## 当前项目紧凑业务简报：CT-26114",
		"gr-no-16w-to-client [REDLINE]",
		"projects/CT-26114/deliverables/person-qiu/复查配合资料与到场确认单.md",
	} {
		if !strings.Contains(sys, want) {
			t.Errorf("assembled Layer 1 System missing %q", want)
		}
	}

	wireMu.Lock()
	capturedWire := append([]model.WireRequestEvent(nil), wireEvents...)
	wireMu.Unlock()
	if len(capturedWire) != 1 {
		t.Fatalf("expected 1 WireRequestEvent, got %d", len(capturedWire))
	}
	var wirePayload map[string]any
	if err := json.Unmarshal(capturedWire[0].Body, &wirePayload); err != nil {
		t.Fatalf("unmarshal wire event body: %v", err)
	}
	if !strings.Contains(string(capturedWire[0].Body), "gr-no-16w-to-client") {
		t.Errorf("wire event body missing dynamically injected Layer 1 context")
	}

	msgs, err := st.ListMessages(ctx, sess.ID)
	if err != nil {
		t.Fatalf("ListMessages: %v", err)
	}
	if len(msgs) != 2 {
		t.Fatalf("expected 2 persisted messages (user + assistant), got %d", len(msgs))
	}
	for _, m := range msgs {
		for _, blk := range m.Content {
			if strings.Contains(blk.Text, "当前项目紧凑业务简报") {
				t.Errorf("Layer 1 dynamic brief must not be persisted into stored messages")
			}
		}
	}
}
