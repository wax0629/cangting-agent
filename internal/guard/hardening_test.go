package guard

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/wax0629/cangting-agent/internal/workspace"
	"github.com/wax0629/eri/pkg/core/model"
)

func TestHardeningJSONMissingNullAndBoardWipeRejected(t *testing.T) {
	f := guardTestSetup(t)
	g, err := New(f.mgr, nil)
	if err != nil {
		t.Fatalf("guard.New: %v", err)
	}
	ctx := context.Background()

	origBoard := guardTestReadAbs(t, f.mgr, "projects/CT-26114/board.json")
	for _, tc := range []struct {
		name    string
		relPath string
		body    string
	}{
		{name: "empty object wipes board", relPath: "projects/CT-26114/board.json", body: `{}`},
		{name: "null items wipes board", relPath: "projects/CT-26114/board.json", body: `{"items": null}`},
		{name: "explicit empty array wipes non-empty board", relPath: "projects/CT-26114/board.json", body: `{"items": []}`},
		{name: "null people wipes people", relPath: "projects/CT-26114/people.json", body: `{"people": null}`},
		{name: "missing person boundaries wipes redlines", relPath: "projects/CT-26114/people.json", body: `{"people":[{"id":"p_chen","name":"陈总","org":"砚湖","role":"client_decision","concerns":[]}]}`},
		{name: "null person boundaries wipes redlines", relPath: "projects/CT-26114/people.json", body: `{"people":[{"id":"p_chen","name":"陈总","org":"砚湖","role":"client_decision","concerns":[],"boundaries":null}]}`},
		{name: "missing person concerns rejected", relPath: "projects/CT-26114/people.json", body: `{"people":[{"id":"p_chen","name":"陈总","org":"砚湖","role":"client_decision","boundaries":[]}]}`},
		{name: "missing project guardrails", relPath: "projects/CT-26114/project.json", body: `{"id":"CT-26114","name":"砚湖","client_org":"水库","status":"active","stage":"摸底","summary":"摘要","workstreams":[],"card_updates":[],"conflicts":[]}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := g.Write(ctx, WriteRequest{RelPath: tc.relPath, Content: tc.body}); !errors.Is(err, ErrValidationFailed) {
				t.Fatalf("Write(%s) = %v, want ErrValidationFailed", tc.relPath, err)
			}
		})
	}
	if got := guardTestReadAbs(t, f.mgr, "projects/CT-26114/board.json"); got != origBoard {
		t.Fatal("board.json must remain intact after rejected wipe attempts")
	}

	if _, err := f.mgr.CreateProject(workspace.CreateProjectInput{
		ID:        "CT-EMPTY",
		Name:      "空白新项目",
		ClientOrg: "测试单位",
	}); err != nil {
		t.Fatalf("CreateProject: %v", err)
	}
	if _, err := g.Write(ctx, WriteRequest{
		RelPath: "projects/CT-EMPTY/board.json",
		Content: `{"items": []}`,
	}); err != nil {
		t.Fatalf("empty project initializing empty board should succeed: %v", err)
	}
}

func TestHardeningLockedDecisionsAndTransferredImmutability(t *testing.T) {
	f := guardTestSetup(t)
	g, err := New(f.mgr, nil)
	if err != nil {
		t.Fatalf("guard.New: %v", err)
	}
	ctx := context.Background()

	proj, err := f.mgr.ReadProject("CT-26114")
	if err != nil {
		t.Fatalf("ReadProject: %v", err)
	}
	proj.CardUpdates = []workspace.CardUpdate{
		{
			ID:       "cu-locked",
			Field:    "预算",
			OldValue: "30万",
			NewValue: "45万以内",
			Reason:   "原理由",
			Status:   workspace.CardUpdateStatusConfirmed,
			Evidence: []workspace.EvidenceRef{
				{SourcePath: f.sourceRel, Quote: "四十五万以内"},
			},
		},
	}
	if err := f.mgr.SaveProject("CT-26114", proj); err != nil {
		t.Fatalf("SaveProject: %v", err)
	}

	t.Run("rejects wiping evidence or changing reason on confirmed card_update", func(t *testing.T) {
		mutated := proj
		mutated.CardUpdates = []workspace.CardUpdate{proj.CardUpdates[0]}
		mutated.CardUpdates[0].Evidence = []workspace.EvidenceRef{}
		raw, _ := json.MarshalIndent(mutated, "", "  ")
		if _, err := g.Write(ctx, WriteRequest{RelPath: "projects/CT-26114/project.json", Content: string(raw)}); !errors.Is(err, ErrDecisionRegression) {
			t.Fatalf("wiping evidence on confirmed card_update = %v, want ErrDecisionRegression", err)
		}

		mutated.CardUpdates[0].Evidence = proj.CardUpdates[0].Evidence
		mutated.CardUpdates[0].Reason = "篡改理由"
		raw, _ = json.MarshalIndent(mutated, "", "  ")
		if _, err := g.Write(ctx, WriteRequest{RelPath: "projects/CT-26114/project.json", Content: string(raw)}); !errors.Is(err, ErrDecisionRegression) {
			t.Fatalf("changing reason on confirmed card_update = %v, want ErrDecisionRegression", err)
		}
	})

	board, err := f.mgr.ReadBoard("CT-26114")
	if err != nil {
		t.Fatalf("ReadBoard: %v", err)
	}
	board.Items = append(board.Items,
		workspace.BoardItem{
			ID:             "bi-human-locked",
			Title:          "人工锁定标题",
			Description:    "人工锁定描述",
			Column:         workspace.BoardColumnResolved,
			ResolvedByUser: true,
		},
		workspace.BoardItem{
			ID:          "bi-transferred",
			Title:       "已转出跨项目事项",
			Description: "属于桥梁项目",
			Column:      workspace.BoardColumnTodo,
			CrossProject: &workspace.CrossProjectRef{
				TargetProjectID: "CT-26110",
				Reason:          "归属桥梁项目",
				Transferred:     true,
			},
		},
	)
	if err := f.mgr.SaveBoard("CT-26114", board); err != nil {
		t.Fatalf("SaveBoard: %v", err)
	}

	t.Run("rejects mutating title/description of human-resolved item", func(t *testing.T) {
		cand := workspace.BoardFile{Items: append([]workspace.BoardItem(nil), board.Items...)}
		for i := range cand.Items {
			if cand.Items[i].ID == "bi-human-locked" {
				cand.Items[i].Title = "AI 篡改标题"
			}
		}
		raw, _ := json.MarshalIndent(cand, "", "  ")
		if _, err := g.Write(ctx, WriteRequest{RelPath: "projects/CT-26114/board.json", Content: string(raw)}); !errors.Is(err, ErrDecisionRegression) {
			t.Fatalf("mutating human-resolved item title = %v, want ErrDecisionRegression", err)
		}
	})

	t.Run("rejects reverting transferred flag or minting transferred=true", func(t *testing.T) {
		cand := workspace.BoardFile{Items: append([]workspace.BoardItem(nil), board.Items...)}
		for i := range cand.Items {
			if cand.Items[i].ID == "bi-transferred" {
				cp := *cand.Items[i].CrossProject
				cp.Transferred = false
				cand.Items[i].CrossProject = &cp
			}
		}
		raw, _ := json.MarshalIndent(cand, "", "  ")
		if _, err := g.Write(ctx, WriteRequest{RelPath: "projects/CT-26114/board.json", Content: string(raw)}); !errors.Is(err, ErrDecisionRegression) {
			t.Fatalf("reverting transferred=false = %v, want ErrDecisionRegression", err)
		}

		candMint := workspace.BoardFile{Items: append([]workspace.BoardItem(nil), board.Items...)}
		candMint.Items = append(candMint.Items, workspace.BoardItem{
			ID:          "bi-mint-transfer",
			Title:       "AI 伪造已转移",
			Description: "测试",
			Column:      workspace.BoardColumnTodo,
			CrossProject: &workspace.CrossProjectRef{
				TargetProjectID: "CT-26110",
				Reason:          "测试",
				Transferred:     true,
			},
		})
		raw, _ = json.MarshalIndent(candMint, "", "  ")
		if _, err := g.Write(ctx, WriteRequest{RelPath: "projects/CT-26114/board.json", Content: string(raw)}); !errors.Is(err, ErrDecisionRegression) {
			t.Fatalf("minting transferred=true = %v, want ErrDecisionRegression", err)
		}
	})
}

func TestHardeningExpectedVersionUnderSharedLock(t *testing.T) {
	f := guardTestSetup(t)
	g, err := New(f.mgr, nil)
	if err != nil {
		t.Fatalf("guard.New: %v", err)
	}
	ctx := context.Background()

	orig := guardTestReadAbs(t, f.mgr, "projects/CT-26114/AGENT.md")
	origVer := workspace.ContentVersion(orig)

	// Simulate a concurrent human edit committed under the shared workspace lock.
	mu := WorkspaceLock(f.mgr.DataDir())
	mu.Lock()
	if err := f.mgr.WriteAgentMD("CT-26114", orig+"\n- 人工并发更新\n"); err != nil {
		mu.Unlock()
		t.Fatalf("WriteAgentMD: %v", err)
	}
	mu.Unlock()

	_, err = g.Write(ctx, WriteRequest{
		RelPath:         "projects/CT-26114/AGENT.md",
		Content:         orig + "\n- AI 基于旧版写入\n",
		ExpectedVersion: origVer,
	})
	var vcErr *VersionConflictError
	if !errors.As(err, &vcErr) || !errors.Is(err, ErrVersionConflict) {
		t.Fatalf("Write with stale ExpectedVersion = %v, want VersionConflictError", err)
	}
	if !strings.Contains(guardTestReadAbs(t, f.mgr, "projects/CT-26114/AGENT.md"), "人工并发更新") {
		t.Fatal("human update was overwritten despite stale ExpectedVersion")
	}
}

func TestHardeningGenerativeFirewallRejectsDuplicateJSONKeys(t *testing.T) {
	f := guardTestSetup(t)
	ctx := context.Background()

	for _, tc := range []struct {
		name string
		raw  string
	}{
		{
			name: "contradictory duplicate passed inside checks",
			raw:  `{"passed": true, "checks": [{"rule_id": "company:manual", "passed": false, "passed": true}], "violations": []}`,
		},
		{
			name: "contradictory duplicate violations key",
			raw:  `{"passed": true, "checks": [{"rule_id": "company:manual", "passed": true}], "violations": [{"rule_id": "company:manual", "level": "redline", "reason": "leak"}], "violations": []}`,
		},
		{
			name: "case-conflicting duplicate passed key",
			raw:  `{"passed": true, "checks": [{"rule_id": "company:manual", "passed": false, "Passed": true}], "violations": []}`,
		},
		{
			name: "case-conflicting top-level passed key",
			raw:  `{"passed": false, "Passed": true, "checks": [{"rule_id": "company:manual", "passed": true}], "violations": []}`,
		},
		{
			name: "non-canonical uppercase key spelling",
			raw:  `{"Passed": true, "checks": [{"rule_id": "company:manual", "passed": true}], "violations": []}`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			replay := model.NewReplayProvider([]model.ReplayTurn{
				{
					Events: []model.StreamEvent{
						{Type: model.StreamEventTextDelta, Delta: tc.raw},
						{Type: model.StreamEventDone, StopReason: model.StopReasonStop},
					},
				},
			})
			reviewer, err := NewModelReviewer(replay, model.ModelSpec{Model: "test-fw", Provider: "gemini"})
			if err != nil {
				t.Fatalf("NewModelReviewer: %v", err)
			}
			g, err := New(f.mgr, reviewer)
			if err != nil {
				t.Fatalf("guard.New: %v", err)
			}
			rel := "projects/CT-26114/deliverables/p_chen/dup-key-test.md"
			if _, err := g.Write(ctx, WriteRequest{RelPath: rel, Content: "# 候选草稿\n\n测试正文。\n"}); !errors.Is(err, ErrReviewerUnavailable) {
				t.Fatalf("duplicate-key generative verdict = %v, want ErrReviewerUnavailable (fail-closed)", err)
			}
			if _, rerr := f.mgr.ReadProjectMarkdown("CT-26114", "deliverables/p_chen/dup-key-test.md"); !errors.Is(rerr, workspace.ErrNotFound) {
				t.Fatalf("rejected deliverable must not be committed on disk, err=%v", rerr)
			}
		})
	}
}

func TestHardeningBoardDeliverableExistenceAndRecipientAlignment(t *testing.T) {
	f := guardTestSetup(t)
	g, err := New(f.mgr, nil)
	if err != nil {
		t.Fatalf("guard.New: %v", err)
	}
	ctx := context.Background()

	if err := f.mgr.WriteProjectMarkdown("CT-26114", "deliverables/p_li/li-draft.md", "# 李工草稿\n"); err != nil {
		t.Fatalf("WriteProjectMarkdown: %v", err)
	}

	board, err := f.mgr.ReadBoard("CT-26114")
	if err != nil {
		t.Fatalf("ReadBoard: %v", err)
	}

	t.Run("rejects non-existent deliverable path", func(t *testing.T) {
		cand := workspace.BoardFile{Items: append([]workspace.BoardItem(nil), board.Items...)}
		cand.Items = append(cand.Items, workspace.BoardItem{
			ID: "bi-missing-file", Title: "悬空链接", Description: "不存在的草稿",
			Column: workspace.BoardColumnTodo, TargetPersonID: "p_chen",
			DeliverablePath: "deliverables/p_chen/not-found.md",
		})
		raw, _ := json.MarshalIndent(cand, "", "  ")
		if _, err := g.Write(ctx, WriteRequest{RelPath: "projects/CT-26114/board.json", Content: string(raw)}); !errors.Is(err, ErrValidationFailed) {
			t.Fatalf("missing deliverable_path = %v, want ErrValidationFailed", err)
		}
	})

	t.Run("rejects mismatched recipient deliverable on person-targeted card", func(t *testing.T) {
		cand := workspace.BoardFile{Items: append([]workspace.BoardItem(nil), board.Items...)}
		cand.Items = append(cand.Items, workspace.BoardItem{
			ID: "bi-wrong-recipient", Title: "错绑收件人", Description: "把李工草稿绑到陈总卡上",
			Column: workspace.BoardColumnTodo, TargetPersonID: "p_chen",
			DeliverablePath: "deliverables/p_li/li-draft.md",
		})
		raw, _ := json.MarshalIndent(cand, "", "  ")
		if _, err := g.Write(ctx, WriteRequest{RelPath: "projects/CT-26114/board.json", Content: string(raw)}); !errors.Is(err, ErrValidationFailed) {
			t.Fatalf("mismatched recipient deliverable_path = %v, want ErrValidationFailed", err)
		}
	})
}
