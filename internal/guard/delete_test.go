package guard

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"

	"github.com/wax0629/cangting-agent/internal/workspace"
)

// Compile-time check that *Guard satisfies the exact method set of agent.MutationGuard
// without importing the upper internal/agent package.
var _ interface {
	CheckTargetAllowed(relPath string, isEdit bool) error
	Write(ctx context.Context, req WriteRequest) (MutationResult, error)
	Edit(ctx context.Context, req EditRequest) (MutationResult, error)
	CheckDeleteAllowed(relPath string) error
	Delete(ctx context.Context, relPath string) error
} = (*Guard)(nil)

func TestDeleteBlockedTargets(t *testing.T) {
	f := guardTestSetup(t)
	g := guardTestNewGuard(t, f, nil)

	if err := f.mgr.SaveAudits(f.projectID, workspace.AuditsFile{Records: map[string]workspace.FirewallAuditRecord{}}); err != nil {
		t.Fatalf("SaveAudits: %v", err)
	}
	if err := f.mgr.SaveLastDiff(f.projectID, workspace.ProjectDiff{ComputedAt: "2026-12-25T00:00:00Z"}); err != nil {
		t.Fatalf("SaveLastDiff: %v", err)
	}

	projectDir, err := f.mgr.ResolvePath("projects/" + f.projectID)
	if err != nil {
		t.Fatalf("ResolvePath projectDir: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(projectDir, "deliverables", "p_chen", "dir-as-md.md"), 0o750); err != nil {
		t.Fatalf("MkdirAll dir-as-md.md: %v", err)
	}

	cases := []struct {
		name         string
		relPath      string
		wantErr      error
		alsoWrapErr  error
		verifyIntact bool
	}{
		{name: "company manual", relPath: "company/product-manual.md", wantErr: ErrReadOnlyTarget, verifyIntact: true},
		{name: "company other file", relPath: "company/pricing.md", wantErr: ErrReadOnlyTarget},
		{name: "audits metadata", relPath: "projects/CT-26114/.audits.json", wantErr: ErrReadOnlyTarget, verifyIntact: true},
		{name: "last diff metadata", relPath: "projects/CT-26114/.last_diff.json", wantErr: ErrReadOnlyTarget, verifyIntact: true},
		{name: "transfer journal metadata", relPath: "projects/CT-26114/.transfer_journal.json", wantErr: ErrReadOnlyTarget},
		{name: "project AGENT.md", relPath: "projects/CT-26114/AGENT.md", wantErr: ErrReadOnlyTarget, verifyIntact: true},
		{name: "project.json", relPath: "projects/CT-26114/project.json", wantErr: ErrReadOnlyTarget, verifyIntact: true},
		{name: "people.json", relPath: "projects/CT-26114/people.json", wantErr: ErrReadOnlyTarget, verifyIntact: true},
		{name: "board.json", relPath: "projects/CT-26114/board.json", wantErr: ErrReadOnlyTarget, verifyIntact: true},
		{name: "unknown project file", relPath: "projects/CT-26114/notes.md", wantErr: ErrReadOnlyTarget},
		{name: "workspace root file", relPath: "README.md", wantErr: ErrReadOnlyTarget},
		{name: "shallow deliverable", relPath: "projects/CT-26114/deliverables/draft.md", wantErr: ErrReadOnlyTarget},
		{name: "nested deliverable", relPath: "projects/CT-26114/deliverables/p_chen/sub/draft.md", wantErr: ErrReadOnlyTarget},
		{name: "non-markdown deliverable", relPath: "projects/CT-26114/deliverables/p_chen/draft.txt", wantErr: ErrReadOnlyTarget},
		{name: "hidden bucket deliverable", relPath: "projects/CT-26114/deliverables/.hidden/draft.md", wantErr: ErrReadOnlyTarget},
		{name: "hidden deliverable file", relPath: "projects/CT-26114/deliverables/p_chen/.secret.md", wantErr: ErrReadOnlyTarget},
		{name: "directory matching deliverable pattern", relPath: "projects/CT-26114/deliverables/p_chen/dir-as-md.md", wantErr: ErrReadOnlyTarget},
		{name: "parent traversal", relPath: "../outside.md", wantErr: ErrReadOnlyTarget, alsoWrapErr: workspace.ErrPathEscape},
		{name: "mid traversal", relPath: "projects/CT-26114/../../company/product-manual.md", wantErr: ErrReadOnlyTarget, alsoWrapErr: workspace.ErrPathEscape},
		{name: "absolute path", relPath: "/etc/passwd", wantErr: ErrReadOnlyTarget, alsoWrapErr: workspace.ErrPathEscape},
		{name: "home relative path", relPath: "~/secret.md", wantErr: ErrReadOnlyTarget},
		{name: "backslash path", relPath: `projects\CT-26114\deliverables\p_chen\draft.md`, wantErr: ErrReadOnlyTarget},
		{name: "trailing slash", relPath: "projects/CT-26114/deliverables/p_chen/draft.md/", wantErr: ErrReadOnlyTarget, alsoWrapErr: workspace.ErrPathEscape},
		{name: "missing project", relPath: "projects/CT-99999/deliverables/p_chen/draft.md", wantErr: ErrReadOnlyTarget, alsoWrapErr: workspace.ErrNotFound},
		{name: "existing raw source", relPath: "projects/CT-26114/sources/01-visit.md", wantErr: ErrSourceImmutable, verifyIntact: true},
		{name: "nonexistent raw source", relPath: "projects/CT-26114/sources/99-missing.md", wantErr: ErrSourceImmutable},
	}

	ctx := context.Background()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var origContent string
			if tc.verifyIntact {
				origContent = guardTestReadAbs(t, f.mgr, tc.relPath)
			}

			checkErr := g.CheckDeleteAllowed(tc.relPath)
			if !errors.Is(checkErr, tc.wantErr) {
				t.Fatalf("CheckDeleteAllowed(%q) = %v, want %v", tc.relPath, checkErr, tc.wantErr)
			}
			if tc.alsoWrapErr != nil && !errors.Is(checkErr, tc.alsoWrapErr) {
				t.Fatalf("CheckDeleteAllowed(%q) = %v, also want %v", tc.relPath, checkErr, tc.alsoWrapErr)
			}

			delErr := g.Delete(ctx, tc.relPath)
			if !errors.Is(delErr, tc.wantErr) {
				t.Fatalf("Delete(%q) = %v, want %v", tc.relPath, delErr, tc.wantErr)
			}
			if tc.alsoWrapErr != nil && !errors.Is(delErr, tc.alsoWrapErr) {
				t.Fatalf("Delete(%q) = %v, also want %v", tc.relPath, delErr, tc.alsoWrapErr)
			}

			if tc.verifyIntact {
				if got := guardTestReadAbs(t, f.mgr, tc.relPath); got != origContent {
					t.Fatalf("protected file %q was modified after rejected delete", tc.relPath)
				}
			}
		})
	}
}

func TestDeleteSymlinkEscapeBlocked(t *testing.T) {
	f := guardTestSetup(t)
	g := guardTestNewGuard(t, f, nil)

	projectDir, err := f.mgr.ResolvePath("projects/" + f.projectID)
	if err != nil {
		t.Fatalf("ResolvePath projectDir: %v", err)
	}
	bucketDir := filepath.Join(projectDir, "deliverables", "p_chen")
	if err := os.MkdirAll(bucketDir, 0o750); err != nil {
		t.Fatalf("MkdirAll bucketDir: %v", err)
	}

	companyManual, err := f.mgr.ResolvePath("company/product-manual.md")
	if err != nil {
		t.Fatalf("ResolvePath company manual: %v", err)
	}
	outsideFile := filepath.Join(t.TempDir(), "outside.md")
	if err := os.WriteFile(outsideFile, []byte("# outside\n"), 0o600); err != nil {
		t.Fatalf("WriteFile outside: %v", err)
	}

	links := []struct {
		name     string
		linkPath string
		target   string
		relPath  string
	}{
		{
			name:     "symlink to company manual",
			linkPath: filepath.Join(bucketDir, "to-company.md"),
			target:   companyManual,
			relPath:  "projects/CT-26114/deliverables/p_chen/to-company.md",
		},
		{
			name:     "symlink to sibling project.json",
			linkPath: filepath.Join(bucketDir, "to-project-json.md"),
			target:   filepath.Join(projectDir, "project.json"),
			relPath:  "projects/CT-26114/deliverables/p_chen/to-project-json.md",
		},
		{
			name:     "symlink to sibling source file",
			linkPath: filepath.Join(bucketDir, "to-source.md"),
			target:   filepath.Join(projectDir, "sources", "01-visit.md"),
			relPath:  "projects/CT-26114/deliverables/p_chen/to-source.md",
		},
		{
			name:     "symlink outside workspace root",
			linkPath: filepath.Join(bucketDir, "to-outside.md"),
			target:   outsideFile,
			relPath:  "projects/CT-26114/deliverables/p_chen/to-outside.md",
		},
		{
			name:     "bucket directory symlink to sources",
			linkPath: filepath.Join(projectDir, "deliverables", "p_escape"),
			target:   filepath.Join(projectDir, "sources"),
			relPath:  "projects/CT-26114/deliverables/p_escape/01-visit.md",
		},
	}

	for _, tc := range links {
		if err := os.Symlink(tc.target, tc.linkPath); err != nil {
			t.Skipf("symlink creation unsupported: %v", err)
		}
	}

	ctx := context.Background()
	for _, tc := range links {
		t.Run(tc.name, func(t *testing.T) {
			if err := g.CheckDeleteAllowed(tc.relPath); !errors.Is(err, ErrReadOnlyTarget) || !errors.Is(err, workspace.ErrPathEscape) {
				t.Fatalf("CheckDeleteAllowed(%q) = %v, want ErrReadOnlyTarget + ErrPathEscape", tc.relPath, err)
			}
			if err := g.Delete(ctx, tc.relPath); !errors.Is(err, ErrReadOnlyTarget) || !errors.Is(err, workspace.ErrPathEscape) {
				t.Fatalf("Delete(%q) = %v, want ErrReadOnlyTarget + ErrPathEscape", tc.relPath, err)
			}
			if _, err := os.Stat(tc.target); err != nil {
				t.Fatalf("symlink target %q should remain intact: %v", tc.target, err)
			}
		})
	}
}

func TestDeleteBoardReferenceProtection(t *testing.T) {
	f := guardTestSetup(t)
	passReviewer := ReviewerFunc(func(context.Context, FirewallReviewInput) (FirewallVerdict, error) {
		return FirewallVerdict{
			Passed: true,
			Checks: []workspace.FirewallRuleCheck{{RuleID: "ok", RuleSummary: "pass", Passed: true}},
		}, nil
	})
	g := guardTestNewGuard(t, f, passReviewer)
	ctx := context.Background()

	chenRel := "projects/CT-26114/deliverables/p_chen/proposal.md"
	chenBody := "# 给陈总的阶段同步\n合规推进。\n"
	if _, err := g.Write(ctx, WriteRequest{RelPath: chenRel, Content: chenBody}); err != nil {
		t.Fatalf("Write chen proposal: %v", err)
	}

	sharedRel := "projects/CT-26114/deliverables/_shared/summary.md"
	sharedBody := "# 项目公共汇总\n供内部复盘。\n"
	if _, err := g.Write(ctx, WriteRequest{RelPath: sharedRel, Content: sharedBody}); err != nil {
		t.Fatalf("Write shared summary: %v", err)
	}

	board, err := f.mgr.ReadBoard(f.projectID)
	if err != nil {
		t.Fatalf("ReadBoard: %v", err)
	}
	board.Items[2].DeliverablePath = "deliverables/p_chen/proposal.md"
	board.Items[1].DeliverablePath = "deliverables/_shared/summary.md"
	if err := f.mgr.SaveBoard(f.projectID, board); err != nil {
		t.Fatalf("SaveBoard: %v", err)
	}

	refCases := []struct {
		name       string
		relPath    string
		projectRel string
		wantBody   string
		wantItemID string
	}{
		{
			name:       "referenced by todo board item",
			relPath:    chenRel,
			projectRel: "deliverables/p_chen/proposal.md",
			wantBody:   chenBody,
			wantItemID: "b_todo",
		},
		{
			name:       "referenced by resolved board item",
			relPath:    sharedRel,
			projectRel: "deliverables/_shared/summary.md",
			wantBody:   sharedBody,
			wantItemID: "b_ai_resolved",
		},
	}

	for _, tc := range refCases {
		t.Run(tc.name, func(t *testing.T) {
			if err := g.CheckDeleteAllowed(tc.relPath); err != nil {
				t.Fatalf("CheckDeleteAllowed(%q) = %v, want nil (board ref check belongs to Delete)", tc.relPath, err)
			}

			err := g.Delete(ctx, tc.relPath)
			if !errors.Is(err, ErrValidationFailed) {
				t.Fatalf("Delete(%q) = %v, want ErrValidationFailed", tc.relPath, err)
			}
			if !strings.Contains(err.Error(), tc.wantItemID) || !strings.Contains(err.Error(), "deliverable_path") {
				t.Fatalf("expected error to mention referencing item %q and deliverable_path, got: %v", tc.wantItemID, err)
			}
			if got := guardTestReadAbs(t, f.mgr, tc.relPath); got != tc.wantBody {
				t.Fatalf("referenced deliverable %q modified on rejected delete", tc.relPath)
			}

			audits, aerr := f.mgr.ReadAudits(f.projectID)
			if aerr != nil {
				t.Fatalf("ReadAudits: %v", aerr)
			}
			if _, ok := audits.Records[tc.projectRel]; !ok {
				t.Fatalf("audit record for %q should remain intact after rejected delete", tc.projectRel)
			}
		})
	}

	board.Items[2].DeliverablePath = ""
	if err := f.mgr.SaveBoard(f.projectID, board); err != nil {
		t.Fatalf("SaveBoard clear deliverable_path: %v", err)
	}
	if err := g.Delete(ctx, chenRel); err != nil {
		t.Fatalf("Delete after clearing board reference failed: %v", err)
	}
	abs, _ := f.mgr.ResolvePath(chenRel)
	if _, err := os.Stat(abs); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected %q to be deleted, stat err = %v", chenRel, err)
	}
	audits, err := f.mgr.ReadAudits(f.projectID)
	if err != nil {
		t.Fatalf("ReadAudits after delete: %v", err)
	}
	if _, ok := audits.Records["deliverables/p_chen/proposal.md"]; ok {
		t.Fatalf("deleted deliverable audit record should be removed")
	}
	if _, ok := audits.Records["deliverables/_shared/summary.md"]; !ok {
		t.Fatalf("other deliverable audit record should be preserved")
	}
}

func TestDeleteDeliverableSuccessAndEdgeCases(t *testing.T) {
	passReviewer := ReviewerFunc(func(context.Context, FirewallReviewInput) (FirewallVerdict, error) {
		return FirewallVerdict{
			Passed: true,
			Checks: []workspace.FirewallRuleCheck{{RuleID: "ok", RuleSummary: "pass", Passed: true}},
		}, nil
	})
	ctx := context.Background()

	t.Run("missing deliverable returns ErrNotFound", func(t *testing.T) {
		f := guardTestSetup(t)
		g := guardTestNewGuard(t, f, passReviewer)

		missingRel := "projects/CT-26114/deliverables/p_chen/nonexistent.md"
		if err := g.CheckDeleteAllowed(missingRel); !errors.Is(err, workspace.ErrNotFound) {
			t.Fatalf("CheckDeleteAllowed(missing) = %v, want workspace.ErrNotFound", err)
		}
		if err := g.Delete(ctx, missingRel); !errors.Is(err, workspace.ErrNotFound) {
			t.Fatalf("Delete(missing) = %v, want workspace.ErrNotFound", err)
		}
	})

	t.Run("canceled context stops before deleting", func(t *testing.T) {
		f := guardTestSetup(t)
		g := guardTestNewGuard(t, f, passReviewer)

		rel := "projects/CT-26114/deliverables/p_chen/draft.md"
		body := "# 草稿\n待取消测试。\n"
		if _, err := g.Write(ctx, WriteRequest{RelPath: rel, Content: body}); err != nil {
			t.Fatalf("Write draft: %v", err)
		}

		canceledCtx, cancel := context.WithCancel(context.Background())
		cancel()
		if err := g.Delete(canceledCtx, rel); !errors.Is(err, context.Canceled) {
			t.Fatalf("Delete(canceled ctx) = %v, want context.Canceled", err)
		}
		if got := guardTestReadAbs(t, f.mgr, rel); got != body {
			t.Fatalf("draft should remain intact on canceled context")
		}
	})

	t.Run("delete person and shared drafts cleans only matching audit entries", func(t *testing.T) {
		f := guardTestSetup(t)
		g := guardTestNewGuard(t, f, passReviewer)

		chenRel := "projects/CT-26114/deliverables/p_chen/obsolete.md"
		sharedRel := "projects/CT-26114/deliverables/_shared/old-notes.md"
		keepRel := "projects/CT-26114/deliverables/p_li/keep.md"

		for _, rel := range []string{chenRel, sharedRel, keepRel} {
			if _, err := g.Write(ctx, WriteRequest{RelPath: rel, Content: "# 交付件\n正文。\n"}); err != nil {
				t.Fatalf("Write(%q): %v", rel, err)
			}
		}

		for _, rel := range []string{chenRel, sharedRel} {
			if err := g.CheckDeleteAllowed(rel); err != nil {
				t.Fatalf("CheckDeleteAllowed(%q): %v", rel, err)
			}
			if err := g.Delete(ctx, rel); err != nil {
				t.Fatalf("Delete(%q): %v", rel, err)
			}
			abs, _ := f.mgr.ResolvePath(rel)
			if _, err := os.Stat(abs); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("expected %q removed from disk, stat err = %v", rel, err)
			}
		}

		audits, err := f.mgr.ReadAudits(f.projectID)
		if err != nil {
			t.Fatalf("ReadAudits: %v", err)
		}
		if len(audits.Records) != 1 {
			t.Fatalf("expected 1 remaining audit record, got %d: %+v", len(audits.Records), audits.Records)
		}
		if _, ok := audits.Records["deliverables/p_li/keep.md"]; !ok {
			t.Fatalf("expected keep.md audit record to remain, got %+v", audits.Records)
		}
		if got := guardTestReadAbs(t, f.mgr, keepRel); !strings.Contains(got, "正文") {
			t.Fatalf("kept deliverable corrupted: %q", got)
		}
	})

	t.Run("delete unaudited draft succeeds without creating audits file", func(t *testing.T) {
		f := guardTestSetup(t)
		g := guardTestNewGuard(t, f, nil)

		if err := f.mgr.WriteProjectMarkdown(f.projectID, "deliverables/_shared/manual.md", "# 手工草稿\n内容。\n"); err != nil {
			t.Fatalf("WriteProjectMarkdown: %v", err)
		}
		rel := "projects/CT-26114/deliverables/_shared/manual.md"
		if err := g.Delete(ctx, rel); err != nil {
			t.Fatalf("Delete(unaudited draft): %v", err)
		}
		abs, _ := f.mgr.ResolvePath(rel)
		if _, err := os.Stat(abs); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("expected manual.md deleted, stat err = %v", err)
		}
		if _, err := f.mgr.ReadAudits(f.projectID); !errors.Is(err, workspace.ErrNotFound) {
			t.Fatalf("Delete should not create .audits.json when absent, got err = %v", err)
		}
	})

	t.Run("case-alias path rejected without deleting exact-case file", func(t *testing.T) {
		f := guardTestSetup(t)
		g := guardTestNewGuard(t, f, passReviewer)

		origRel := "projects/CT-26114/deliverables/p_chen/Brief.md"
		origBody := "# 大写简报\n给陈总。\n"
		if _, err := g.Write(ctx, WriteRequest{RelPath: origRel, Content: origBody}); err != nil {
			t.Fatalf("Write Brief.md: %v", err)
		}

		aliasRel := "projects/CT-26114/deliverables/p_chen/brief.md"
		if err := g.CheckDeleteAllowed(aliasRel); !errors.Is(err, ErrValidationFailed) {
			t.Fatalf("CheckDeleteAllowed(case alias) = %v, want ErrValidationFailed", err)
		}
		if err := g.Delete(ctx, aliasRel); !errors.Is(err, ErrValidationFailed) {
			t.Fatalf("Delete(case alias) = %v, want ErrValidationFailed", err)
		}
		if got := guardTestReadAbs(t, f.mgr, origRel); got != origBody {
			t.Fatalf("Brief.md should remain intact after case-alias delete rejection")
		}
		audits, err := f.mgr.ReadAudits(f.projectID)
		if err != nil {
			t.Fatalf("ReadAudits: %v", err)
		}
		if _, ok := audits.Records["deliverables/p_chen/Brief.md"]; !ok {
			t.Fatalf("Brief.md audit record should remain intact")
		}
	})
}

func TestDeleteAuditSaveFailureRollsBackDraft(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores directory permission restrictions")
	}

	f := guardTestSetup(t)
	g := guardTestNewGuard(t, f, ReviewerFunc(func(context.Context, FirewallReviewInput) (FirewallVerdict, error) {
		return FirewallVerdict{
			Passed: true,
			Checks: []workspace.FirewallRuleCheck{{RuleID: "ok", RuleSummary: "pass", Passed: true}},
		}, nil
	}))
	ctx := context.Background()

	rel := "projects/CT-26114/deliverables/p_chen/rollback-draft.md"
	origBody := "# 回滚验证草稿\n若签章保存失败必须完整恢复。\n"
	if _, err := g.Write(ctx, WriteRequest{RelPath: rel, Content: origBody}); err != nil {
		t.Fatalf("Write rollback-draft.md: %v", err)
	}

	projectDir, err := f.mgr.ResolvePath("projects/" + f.projectID)
	if err != nil {
		t.Fatalf("ResolvePath projectDir: %v", err)
	}
	if err := os.Chmod(projectDir, 0o555); err != nil {
		t.Fatalf("chmod projectDir read-only: %v", err)
	}
	defer func() { _ = os.Chmod(projectDir, 0o750) }()

	if err := g.Delete(ctx, rel); err == nil {
		t.Fatal("expected Delete to fail when .audits.json cannot be saved in read-only project dir")
	}

	if got := guardTestReadAbs(t, f.mgr, rel); got != origBody {
		t.Fatalf("deleted draft not restored on audit save failure: got %q, want %q", got, origBody)
	}
	audits, err := f.mgr.ReadAudits(f.projectID)
	if err != nil {
		t.Fatalf("ReadAudits: %v", err)
	}
	if _, ok := audits.Records["deliverables/p_chen/rollback-draft.md"]; !ok {
		t.Fatalf("audit record should remain intact when SaveAudits fails")
	}
}

func TestDeleteConcurrency(t *testing.T) {
	f := guardTestSetup(t)
	g := guardTestNewGuard(t, f, ReviewerFunc(func(context.Context, FirewallReviewInput) (FirewallVerdict, error) {
		return FirewallVerdict{
			Passed: true,
			Checks: []workspace.FirewallRuleCheck{{RuleID: "ok", RuleSummary: "pass", Passed: true}},
		}, nil
	}))
	ctx := context.Background()

	t.Run("concurrent double delete yields one success and one ErrNotFound", func(t *testing.T) {
		rel := "projects/CT-26114/deliverables/_shared/race-delete.md"
		if _, err := g.Write(ctx, WriteRequest{RelPath: rel, Content: "# 并发删除\n正文。\n"}); err != nil {
			t.Fatalf("Write race-delete.md: %v", err)
		}

		errs := make([]error, 2)
		var wg sync.WaitGroup
		for i := range 2 {
			wg.Add(1)
			go func(idx int) {
				defer wg.Done()
				errs[idx] = g.Delete(ctx, rel)
			}(i)
		}
		wg.Wait()

		nilCount := 0
		notFoundCount := 0
		for _, err := range errs {
			switch {
			case err == nil:
				nilCount++
			case errors.Is(err, workspace.ErrNotFound):
				notFoundCount++
			default:
				t.Fatalf("unexpected concurrent delete error: %v", err)
			}
		}
		if nilCount != 1 || notFoundCount != 1 {
			t.Fatalf("expected 1 success and 1 ErrNotFound, got errs=%v", errs)
		}
	})

	t.Run("concurrent deletes and writes preserve consistent audits", func(t *testing.T) {
		toDelete := []string{
			"projects/CT-26114/deliverables/_shared/del-0.md",
			"projects/CT-26114/deliverables/_shared/del-1.md",
			"projects/CT-26114/deliverables/_shared/del-2.md",
		}
		for _, rel := range toDelete {
			if _, err := g.Write(ctx, WriteRequest{RelPath: rel, Content: "# 待删草稿\n内容。\n"}); err != nil {
				t.Fatalf("seed %q: %v", rel, err)
			}
		}

		toCreate := []string{
			"projects/CT-26114/deliverables/_shared/add-0.md",
			"projects/CT-26114/deliverables/_shared/add-1.md",
			"projects/CT-26114/deliverables/_shared/add-2.md",
		}

		var wg sync.WaitGroup
		errCh := make(chan error, len(toDelete)+len(toCreate))
		for _, rel := range toDelete {
			wg.Add(1)
			go func(p string) {
				defer wg.Done()
				if err := g.Delete(ctx, p); err != nil {
					errCh <- err
				}
			}(rel)
		}
		for _, rel := range toCreate {
			wg.Add(1)
			go func(p string) {
				defer wg.Done()
				if _, err := g.Write(ctx, WriteRequest{RelPath: p, Content: "# 新增草稿\n内容。\n"}); err != nil {
					errCh <- err
				}
			}(rel)
		}
		wg.Wait()
		close(errCh)

		for err := range errCh {
			t.Fatalf("concurrent delete/write failed: %v", err)
		}

		audits, err := f.mgr.ReadAudits(f.projectID)
		if err != nil {
			t.Fatalf("ReadAudits: %v", err)
		}
		gotKeys := make([]string, 0, len(audits.Records))
		for k := range audits.Records {
			gotKeys = append(gotKeys, k)
		}
		slices.Sort(gotKeys)
		wantKeys := []string{
			"deliverables/_shared/add-0.md",
			"deliverables/_shared/add-1.md",
			"deliverables/_shared/add-2.md",
		}
		if !slices.Equal(gotKeys, wantKeys) {
			t.Fatalf("audit keys = %v, want %v", gotKeys, wantKeys)
		}
	})
}

func TestDeleteInternalSymlinksAndNonRegularFilesBlocked(t *testing.T) {
	f := guardTestSetup(t)
	passReviewer := ReviewerFunc(func(context.Context, FirewallReviewInput) (FirewallVerdict, error) {
		return FirewallVerdict{
			Passed: true,
			Checks: []workspace.FirewallRuleCheck{{RuleID: "ok", RuleSummary: "pass", Passed: true}},
		}, nil
	})
	g := guardTestNewGuard(t, f, passReviewer)
	ctx := context.Background()

	proposalRel := "projects/CT-26114/deliverables/p_chen/proposal.md"
	proposalBody := "# 给陈总的合规方案\n受看板引用的正式草稿。\n"
	if _, err := g.Write(ctx, WriteRequest{RelPath: proposalRel, Content: proposalBody}); err != nil {
		t.Fatalf("Write proposal.md: %v", err)
	}
	board, err := f.mgr.ReadBoard(f.projectID)
	if err != nil {
		t.Fatalf("ReadBoard: %v", err)
	}
	board.Items[2].DeliverablePath = "deliverables/p_chen/proposal.md"
	if err := f.mgr.SaveBoard(f.projectID, board); err != nil {
		t.Fatalf("SaveBoard: %v", err)
	}

	projectDir, err := f.mgr.ResolvePath("projects/" + f.projectID)
	if err != nil {
		t.Fatalf("ResolvePath projectDir: %v", err)
	}
	delivDir := filepath.Join(projectDir, "deliverables")
	sharedDir := filepath.Join(delivDir, "_shared")
	if err := os.MkdirAll(sharedDir, 0o750); err != nil {
		t.Fatalf("MkdirAll _shared: %v", err)
	}

	symlinkCases := []struct {
		name     string
		linkPath string
		target   string
		relPath  string
	}{
		{
			name:     "intra-deliverables directory symlink alias",
			linkPath: filepath.Join(delivDir, "p_alias"),
			target:   "p_chen",
			relPath:  "projects/CT-26114/deliverables/p_alias/proposal.md",
		},
		{
			name:     "intra-deliverables file symlink",
			linkPath: filepath.Join(sharedDir, "link.md"),
			target:   filepath.Join("..", "p_chen", "proposal.md"),
			relPath:  "projects/CT-26114/deliverables/_shared/link.md",
		},
		{
			name:     "dangling symlink inside deliverables",
			linkPath: filepath.Join(delivDir, "p_chen", "dangling.md"),
			target:   "missing.md",
			relPath:  "projects/CT-26114/deliverables/p_chen/dangling.md",
		},
	}

	for _, tc := range symlinkCases {
		if err := os.Symlink(tc.target, tc.linkPath); err != nil {
			t.Skipf("symlink creation unsupported: %v", err)
		}
	}

	for _, tc := range symlinkCases {
		t.Run(tc.name, func(t *testing.T) {
			if err := g.CheckDeleteAllowed(tc.relPath); !errors.Is(err, ErrReadOnlyTarget) || !errors.Is(err, workspace.ErrPathEscape) {
				t.Fatalf("CheckDeleteAllowed(%q) = %v, want ErrReadOnlyTarget + ErrPathEscape", tc.relPath, err)
			}
			if err := g.Delete(ctx, tc.relPath); !errors.Is(err, ErrReadOnlyTarget) || !errors.Is(err, workspace.ErrPathEscape) {
				t.Fatalf("Delete(%q) = %v, want ErrReadOnlyTarget + ErrPathEscape", tc.relPath, err)
			}
			if got := guardTestReadAbs(t, f.mgr, proposalRel); got != proposalBody {
				t.Fatalf("referenced proposal.md altered after %s rejection", tc.name)
			}
			audits, aerr := f.mgr.ReadAudits(f.projectID)
			if aerr != nil {
				t.Fatalf("ReadAudits: %v", aerr)
			}
			if _, ok := audits.Records["deliverables/p_chen/proposal.md"]; !ok {
				t.Fatalf("proposal.md audit record lost after %s rejection", tc.name)
			}
		})
	}

	t.Run("non-directory bucket parent file rejected", func(t *testing.T) {
		fileAsBucket := filepath.Join(delivDir, "p_file_bucket")
		if err := os.WriteFile(fileAsBucket, []byte("not a dir"), 0o600); err != nil {
			t.Fatalf("WriteFile p_file_bucket: %v", err)
		}
		rel := "projects/CT-26114/deliverables/p_file_bucket/draft.md"
		if err := g.CheckDeleteAllowed(rel); !errors.Is(err, ErrReadOnlyTarget) {
			t.Fatalf("CheckDeleteAllowed(%q) = %v, want ErrReadOnlyTarget", rel, err)
		}
		if err := g.Delete(ctx, rel); !errors.Is(err, ErrReadOnlyTarget) {
			t.Fatalf("Delete(%q) = %v, want ErrReadOnlyTarget", rel, err)
		}
	})

	t.Run("non-regular FIFO file rejected without blocking", func(t *testing.T) {
		fifoPath := filepath.Join(delivDir, "p_chen", "pipe.md")
		if err := syscall.Mkfifo(fifoPath, 0o600); err != nil {
			t.Skipf("mkfifo unsupported: %v", err)
		}
		rel := "projects/CT-26114/deliverables/p_chen/pipe.md"
		if err := g.CheckDeleteAllowed(rel); !errors.Is(err, ErrReadOnlyTarget) {
			t.Fatalf("CheckDeleteAllowed(FIFO) = %v, want ErrReadOnlyTarget", err)
		}
		if err := g.Delete(ctx, rel); !errors.Is(err, ErrReadOnlyTarget) {
			t.Fatalf("Delete(FIFO) = %v, want ErrReadOnlyTarget", err)
		}
	})
}

func TestDeleteCorruptMetadataFailClosed(t *testing.T) {
	passReviewer := ReviewerFunc(func(context.Context, FirewallReviewInput) (FirewallVerdict, error) {
		return FirewallVerdict{
			Passed: true,
			Checks: []workspace.FirewallRuleCheck{{RuleID: "ok", RuleSummary: "pass", Passed: true}},
		}, nil
	})
	ctx := context.Background()

	cases := []struct {
		name        string
		corruptRel  string
		corruptBody string
	}{
		{
			name:        "corrupt board.json aborts before deleting draft",
			corruptRel:  "projects/CT-26114/board.json",
			corruptBody: `{"items": [`,
		},
		{
			name:        "corrupt .audits.json aborts before deleting draft",
			corruptRel:  "projects/CT-26114/.audits.json",
			corruptBody: `{"records": {`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := guardTestSetup(t)
			g := guardTestNewGuard(t, f, passReviewer)

			draftRel := "projects/CT-26114/deliverables/p_chen/draft.md"
			draftBody := "# 未引用草稿\n元数据损坏时不得误删。\n"
			if _, err := g.Write(ctx, WriteRequest{RelPath: draftRel, Content: draftBody}); err != nil {
				t.Fatalf("Write draft.md: %v", err)
			}

			corruptAbs, err := f.mgr.ResolvePath(tc.corruptRel)
			if err != nil {
				t.Fatalf("ResolvePath(%q): %v", tc.corruptRel, err)
			}
			if err := os.WriteFile(corruptAbs, []byte(tc.corruptBody), 0o600); err != nil {
				t.Fatalf("WriteFile corrupt %q: %v", tc.corruptRel, err)
			}

			if err := g.Delete(ctx, draftRel); err == nil {
				t.Fatalf("expected Delete to fail when %s is corrupt", tc.corruptRel)
			}
			if got := guardTestReadAbs(t, f.mgr, draftRel); got != draftBody {
				t.Fatalf("draft.md must remain intact on corrupt %s, got %q", tc.corruptRel, got)
			}
		})
	}
}

func TestCheckDeleteAllowedErrorIsolation(t *testing.T) {
	f := guardTestSetup(t)
	g := guardTestNewGuard(t, f, ReviewerFunc(func(context.Context, FirewallReviewInput) (FirewallVerdict, error) {
		return FirewallVerdict{Passed: true}, nil
	}))

	if _, err := g.Write(context.Background(), WriteRequest{
		RelPath: "projects/CT-26114/deliverables/p_chen/Brief.md",
		Content: "# 简报\n给陈总。\n",
	}); err != nil {
		t.Fatalf("Write Brief.md: %v", err)
	}

	t.Run("missing project wraps both ErrReadOnlyTarget and ErrNotFound", func(t *testing.T) {
		err := g.CheckDeleteAllowed("projects/CT-99999/deliverables/p_chen/draft.md")
		if !errors.Is(err, ErrReadOnlyTarget) || !errors.Is(err, workspace.ErrNotFound) {
			t.Fatalf("missing project err = %v, want ErrReadOnlyTarget + workspace.ErrNotFound", err)
		}
	})

	t.Run("missing deliverable under existing project does not wrap ErrReadOnlyTarget", func(t *testing.T) {
		err := g.CheckDeleteAllowed("projects/CT-26114/deliverables/p_chen/nonexistent.md")
		if !errors.Is(err, workspace.ErrNotFound) {
			t.Fatalf("missing deliverable err = %v, want workspace.ErrNotFound", err)
		}
		if errors.Is(err, ErrReadOnlyTarget) || errors.Is(err, ErrSourceImmutable) {
			t.Fatalf("missing deliverable must not wrap policy-deny sentinels, got %v", err)
		}
	})

	t.Run("case-alias deliverable does not wrap ErrReadOnlyTarget", func(t *testing.T) {
		err := g.CheckDeleteAllowed("projects/CT-26114/deliverables/p_chen/brief.md")
		if !errors.Is(err, ErrValidationFailed) {
			t.Fatalf("case-alias err = %v, want ErrValidationFailed", err)
		}
		if errors.Is(err, ErrReadOnlyTarget) || errors.Is(err, ErrSourceImmutable) {
			t.Fatalf("case-alias err must not wrap policy-deny sentinels, got %v", err)
		}
	})
}
