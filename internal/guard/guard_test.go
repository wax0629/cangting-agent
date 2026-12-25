package guard

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/wax0629/cangting-agent/internal/workspace"
)

type guardTestFixture struct {
	mgr       *workspace.Manager
	projectID string
	sourceRel string
	clockNow  time.Time
}

func guardTestSetup(t *testing.T) *guardTestFixture {
	t.Helper()

	mgr, err := workspace.New(t.TempDir())
	if err != nil {
		t.Fatalf("workspace.New: %v", err)
	}
	if err := mgr.WriteCompanyManual("# 沧汀产品制度\n- 严禁未经研发确认承诺交付时间\n- 单一来源采购须满足合规门槛\n"); err != nil {
		t.Fatalf("WriteCompanyManual: %v", err)
	}

	const projectID = "CT-26114"
	if _, err := mgr.CreateProject(workspace.CreateProjectInput{
		ID:         projectID,
		Name:       "砚湖水库大坝水下巡检",
		ClientOrg:  "砚湖水库管理处",
		PartnerOrg: "澄澜代理",
		Stage:      "方案评估",
		Summary:    "水库大坝水下裂缝检测初步需求已确认，待核实渠道报备与交付边界。",
		AgentMD:    "# 砚湖水库项目守则\n- 与业主直联沟通不得提及代理口头估价\n",
	}); err != nil {
		t.Fatalf("CreateProject: %v", err)
	}

	const sourceRel = "sources/01-visit.md"
	sourceContent := "# 现场拜访纪要\n\n" +
		"陈总明确表示：\n" +
		"本次巡检预算大概在\n" +
		"四十五万以内，不能走超额单一来源。\n\n" +
		"李工补充：样片和接口文档下周二前先发一版测试。\n" +
		"王经理提醒：对外交付材料不得透漏代理口头估价。\n"
	if err := mgr.WriteProjectMarkdown(projectID, sourceRel, sourceContent); err != nil {
		t.Fatalf("WriteProjectMarkdown source: %v", err)
	}

	people := workspace.PeopleFile{
		People: []workspace.Person{
			{
				ID:       "p_chen",
				Name:     "陈总",
				Org:      "砚湖水库管理处",
				Role:     workspace.PersonRoleClientDecision,
				Title:    "分管副主任",
				Concerns: []string{"采购合规", "工期风险"},
				Boundaries: []workspace.RuleItem{
					{
						ID:      "pb_no_agent_price",
						Level:   workspace.RuleLevelRedline,
						Content: "严禁向陈总提及代理口头估价",
						Evidence: []workspace.EvidenceRef{
							{SourcePath: sourceRel, Quote: "不得透漏代理口头估价"},
						},
					},
					{
						ID:      "pb_concise",
						Level:   workspace.RuleLevelGuideline,
						Content: "沟通尽量聚焦风险控制与交付范围",
					},
				},
			},
			{
				ID:       "p_li",
				Name:     "李工",
				Org:      "砚湖水库管理处",
				Role:     workspace.PersonRoleClientTech,
				Title:    "技术负责人",
				Concerns: []string{"接口格式", "样片质量"},
			},
			{
				ID:       "p_unused",
				Name:     "周顾问",
				Org:      "外部咨询",
				Role:     workspace.PersonRoleOther,
				Concerns: []string{},
			},
		},
	}
	if err := mgr.SavePeople(projectID, people); err != nil {
		t.Fatalf("SavePeople: %v", err)
	}

	proj, err := mgr.ReadProject(projectID)
	if err != nil {
		t.Fatalf("ReadProject: %v", err)
	}
	proj.CardUpdates = []workspace.CardUpdate{
		{
			ID:       "cu_confirmed",
			Field:    "预算上限",
			OldValue: "30万",
			NewValue: "45万以内",
			Reason:   "陈总现场明确预算范围",
			Status:   workspace.CardUpdateStatusConfirmed,
			Evidence: []workspace.EvidenceRef{
				{SourcePath: sourceRel, Quote: "本次巡检预算大概在 四十五万以内"},
			},
		},
		{
			ID:       "cu_dismissed",
			Field:    "采购方式",
			OldValue: "公开招标",
			NewValue: "单一来源",
			Reason:   "需核实合规门槛",
			Status:   workspace.CardUpdateStatusDismissed,
			Evidence: []workspace.EvidenceRef{
				{SourcePath: sourceRel, Quote: "不能走超额单一来源"},
			},
		},
		{
			ID:       "cu_pending",
			Field:    "交付物样例",
			OldValue: "无",
			NewValue: "样片和接口文档",
			Reason:   "李工提出先看测试样片",
			Status:   workspace.CardUpdateStatusPending,
			Evidence: []workspace.EvidenceRef{
				{SourcePath: sourceRel, Quote: "样片和接口文档下周二前先发一版测试"},
			},
		},
	}
	proj.Conflicts = []workspace.Conflict{
		{
			ID:    "cf_scope",
			Topic: "首期验证节奏",
			Sides: []workspace.ConflictSide{
				{
					PersonID: "p_chen",
					Stance:   "优先把控预算与合规",
					Evidence: []workspace.EvidenceRef{
						{SourcePath: sourceRel, Quote: "不能走超额单一来源"},
					},
				},
			},
		},
	}
	proj.Guardrails = []workspace.RuleItem{
		{
			ID:      "pg_no_unverified_eta",
			Level:   workspace.RuleLevelRedline,
			Content: "未经研发确认不得书面承诺硬交付日期",
		},
	}
	if err := mgr.SaveProject(projectID, proj); err != nil {
		t.Fatalf("SaveProject: %v", err)
	}

	board := workspace.BoardFile{
		Items: []workspace.BoardItem{
			{
				ID:               "b_user_resolved",
				Title:            "确认是否走单一来源",
				Description:      "人工已向客户确认不走超额单一来源",
				Column:           workspace.BoardColumnResolved,
				TargetPersonID:   "p_chen",
				ResolvedByUser:   true,
				ResolutionNote:   "陈总已明确不走超额单一来源",
				ResolvedEvidence: []workspace.EvidenceRef{{SourcePath: sourceRel, Quote: "不能走超额单一来源"}},
			},
			{
				ID:               "b_ai_resolved",
				Title:            "核实技术对接人",
				Description:      "明确由李工负责技术对接",
				Column:           workspace.BoardColumnResolved,
				TargetPersonID:   "p_li",
				ResolvedByUser:   false,
				ResolvedEvidence: []workspace.EvidenceRef{{SourcePath: sourceRel, Quote: "李工补充：样片和接口文档"}},
			},
			{
				ID:             "b_todo",
				Title:          "发送测试样片与接口文档",
				Description:    "下周二前发给李工",
				Column:         workspace.BoardColumnTodo,
				TargetPersonID: "p_li",
				Deadline:       "2026-12-29",
				RaisedEvidence: []workspace.EvidenceRef{{SourcePath: sourceRel, Quote: "样片和接口文档下周二前先发一版测试"}},
			},
		},
	}
	if err := mgr.SaveBoard(projectID, board); err != nil {
		t.Fatalf("SaveBoard: %v", err)
	}

	return &guardTestFixture{
		mgr:       mgr,
		projectID: projectID,
		sourceRel: sourceRel,
		clockNow:  time.Date(2026, 12, 25, 10, 30, 0, 0, time.UTC),
	}
}

func guardTestNewGuard(t *testing.T, f *guardTestFixture, reviewer Reviewer) *Guard {
	t.Helper()
	g, err := New(f.mgr, reviewer, WithClock(func() time.Time { return f.clockNow }))
	if err != nil {
		t.Fatalf("guard.New: %v", err)
	}
	return g
}

func guardTestMustMarshal(t *testing.T, v any) string {
	t.Helper()
	raw, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		t.Fatalf("json.MarshalIndent: %v", err)
	}
	return string(raw) + "\n"
}

func guardTestReadAbs(t *testing.T, mgr *workspace.Manager, relPath string) string {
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

func TestNewValidation(t *testing.T) {
	if _, err := New(nil, nil); err == nil {
		t.Fatal("expected error when workspace manager is nil")
	}

	f := guardTestSetup(t)
	g := guardTestNewGuard(t, f, nil)

	canceledCtx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := g.Write(canceledCtx, WriteRequest{RelPath: "projects/CT-26114/AGENT.md", Content: "# x\n"}); !errors.Is(err, context.Canceled) {
		t.Fatalf("Write(canceled ctx) = %v, want context.Canceled", err)
	}
	if _, err := g.Edit(canceledCtx, EditRequest{RelPath: "projects/CT-26114/AGENT.md", OldText: "a", NewText: "b"}); !errors.Is(err, context.Canceled) {
		t.Fatalf("Edit(canceled ctx) = %v, want context.Canceled", err)
	}
	if _, err := g.Edit(context.Background(), EditRequest{
		RelPath: "projects/CT-26114/deliverables/p_chen/missing.md",
		OldText: "a",
		NewText: "b",
	}); !errors.Is(err, workspace.ErrNotFound) {
		t.Fatalf("Edit(missing deliverable) = %v, want workspace.ErrNotFound", err)
	}
}

func TestReadOnlyAndUnmanagedPathsBlocked(t *testing.T) {
	f := guardTestSetup(t)
	g := guardTestNewGuard(t, f, nil)

	if err := f.mgr.SaveAudits(f.projectID, workspace.AuditsFile{Records: map[string]workspace.FirewallAuditRecord{}}); err != nil {
		t.Fatalf("SaveAudits: %v", err)
	}
	if err := f.mgr.SaveLastDiff(f.projectID, workspace.ProjectDiff{ComputedAt: "2026-12-25T00:00:00Z"}); err != nil {
		t.Fatalf("SaveLastDiff: %v", err)
	}

	cases := []struct {
		name    string
		relPath string
		wantErr error
	}{
		{name: "company manual", relPath: "company/product-manual.md", wantErr: ErrReadOnlyTarget},
		{name: "company new file", relPath: "company/pricing.md", wantErr: ErrReadOnlyTarget},
		{name: "audits metadata", relPath: "projects/CT-26114/.audits.json", wantErr: ErrReadOnlyTarget},
		{name: "last diff metadata", relPath: "projects/CT-26114/.last_diff.json", wantErr: ErrReadOnlyTarget},
		{name: "root readme", relPath: "README.md", wantErr: ErrReadOnlyTarget},
		{name: "unknown project file", relPath: "projects/CT-26114/notes.md", wantErr: ErrReadOnlyTarget},
		{name: "nested source file", relPath: "projects/CT-26114/sources/sub/a.md", wantErr: ErrReadOnlyTarget},
		{name: "non markdown source", relPath: "projects/CT-26114/sources/a.txt", wantErr: ErrReadOnlyTarget},
		{name: "hidden source", relPath: "projects/CT-26114/sources/.secret.md", wantErr: ErrReadOnlyTarget},
		{name: "shallow deliverable", relPath: "projects/CT-26114/deliverables/draft.md", wantErr: ErrReadOnlyTarget},
		{name: "nested deliverable", relPath: "projects/CT-26114/deliverables/p_chen/sub/draft.md", wantErr: ErrReadOnlyTarget},
		{name: "parent traversal", relPath: "../outside.md", wantErr: ErrReadOnlyTarget},
		{name: "mid traversal", relPath: "projects/CT-26114/../../company/product-manual.md", wantErr: ErrReadOnlyTarget},
		{name: "absolute path", relPath: "/etc/passwd", wantErr: ErrReadOnlyTarget},
		{name: "backslash path", relPath: `projects\CT-26114\AGENT.md`, wantErr: ErrReadOnlyTarget},
		{name: "trailing slash", relPath: "projects/CT-26114/AGENT.md/", wantErr: ErrReadOnlyTarget},
		{name: "missing project", relPath: "projects/CT-99999/AGENT.md", wantErr: ErrReadOnlyTarget},
	}

	ctx := context.Background()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := g.CheckTargetAllowed(tc.relPath, false); !errors.Is(err, tc.wantErr) {
				t.Fatalf("CheckTargetAllowed(write, %q) = %v, want %v", tc.relPath, err, tc.wantErr)
			}
			if err := g.CheckTargetAllowed(tc.relPath, true); !errors.Is(err, tc.wantErr) {
				t.Fatalf("CheckTargetAllowed(edit, %q) = %v, want %v", tc.relPath, err, tc.wantErr)
			}
			if _, err := g.Write(ctx, WriteRequest{RelPath: tc.relPath, Content: "# blocked\n"}); !errors.Is(err, tc.wantErr) {
				t.Fatalf("Write(%q) = %v, want %v", tc.relPath, err, tc.wantErr)
			}
			if _, err := g.Edit(ctx, EditRequest{RelPath: tc.relPath, OldText: "a", NewText: "b"}); !errors.Is(err, tc.wantErr) {
				t.Fatalf("Edit(%q) = %v, want %v", tc.relPath, err, tc.wantErr)
			}
		})
	}

	if err := g.CheckTargetAllowed("projects/CT-99999/AGENT.md", false); !errors.Is(err, workspace.ErrNotFound) {
		t.Fatalf("missing project error should also wrap workspace.ErrNotFound, got %v", err)
	}
}

func TestSymlinkEscapeBlocked(t *testing.T) {
	f := guardTestSetup(t)
	g := guardTestNewGuard(t, f, nil)

	companyManual, err := f.mgr.ResolvePath("company/product-manual.md")
	if err != nil {
		t.Fatalf("ResolvePath company manual: %v", err)
	}
	projectDir, err := f.mgr.ResolvePath("projects/CT-26114")
	if err != nil {
		t.Fatalf("ResolvePath project dir: %v", err)
	}
	linkPath := filepath.Join(projectDir, "sources", "linked.md")
	if err := os.Symlink(companyManual, linkPath); err != nil {
		t.Skipf("symlink creation unsupported: %v", err)
	}

	err = g.CheckTargetAllowed("projects/CT-26114/sources/linked.md", false)
	if !errors.Is(err, ErrReadOnlyTarget) || !errors.Is(err, workspace.ErrPathEscape) {
		t.Fatalf("expected ErrReadOnlyTarget + ErrPathEscape for cross-boundary symlink, got %v", err)
	}
}

func TestSourcesAppendOnlyAndMarkdownChecks(t *testing.T) {
	f := guardTestSetup(t)
	g := guardTestNewGuard(t, f, nil)
	ctx := context.Background()

	existingRel := "projects/CT-26114/sources/01-visit.md"
	origContent := guardTestReadAbs(t, f.mgr, existingRel)

	if err := g.CheckTargetAllowed(existingRel, false); !errors.Is(err, ErrSourceImmutable) {
		t.Fatalf("CheckTargetAllowed(existing source write) = %v, want ErrSourceImmutable", err)
	}
	if err := g.CheckTargetAllowed(existingRel, true); !errors.Is(err, ErrSourceImmutable) {
		t.Fatalf("CheckTargetAllowed(existing source edit) = %v, want ErrSourceImmutable", err)
	}
	if _, err := g.Write(ctx, WriteRequest{RelPath: existingRel, Content: "# tampered\n"}); !errors.Is(err, ErrSourceImmutable) {
		t.Fatalf("Write(existing source) = %v, want ErrSourceImmutable", err)
	}
	if _, err := g.Edit(ctx, EditRequest{RelPath: existingRel, OldText: "四十五万", NewText: "八十万"}); !errors.Is(err, ErrSourceImmutable) {
		t.Fatalf("Edit(existing source) = %v, want ErrSourceImmutable", err)
	}
	if got := guardTestReadAbs(t, f.mgr, existingRel); got != origContent {
		t.Fatalf("existing source was modified on rejected attempts")
	}

	newSourceRel := "projects/CT-26114/sources/02-wechat.md"
	if err := g.CheckTargetAllowed(newSourceRel, false); err != nil {
		t.Fatalf("CheckTargetAllowed(new source write) = %v, want nil", err)
	}
	if err := g.CheckTargetAllowed(newSourceRel, true); !errors.Is(err, ErrSourceImmutable) {
		t.Fatalf("CheckTargetAllowed(new source edit) = %v, want ErrSourceImmutable", err)
	}

	invalidContents := []struct {
		name    string
		content string
	}{
		{name: "empty", content: ""},
		{name: "whitespace only", content: "  \n\t\n"},
		{name: "nul byte", content: "# 微信记录\x00内容\n"},
		{name: "yaml frontmatter", content: "---\ntitle: test\n---\n# 微信记录\n"},
		{name: "bom yaml frontmatter", content: "\uFEFF\n---\ntitle: test\n---\n# 微信记录\n"},
	}
	for _, tc := range invalidContents {
		t.Run("invalid_"+tc.name, func(t *testing.T) {
			if _, err := g.Write(ctx, WriteRequest{RelPath: newSourceRel, Content: tc.content}); !errors.Is(err, ErrValidationFailed) {
				t.Fatalf("Write(%s) = %v, want ErrValidationFailed", tc.name, err)
			}
			abs, _ := f.mgr.ResolvePath(newSourceRel)
			if _, err := os.Stat(abs); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("rejected source file should not exist on disk")
			}
		})
	}

	validContent := "# 补充微信记录\n\n---\n\n李工：样片尽量用 1080P 格式。\n"
	res, err := g.Write(ctx, WriteRequest{RelPath: newSourceRel, Content: validContent})
	if err != nil {
		t.Fatalf("Write(valid new source): %v", err)
	}
	if !res.Created || res.RelPath != newSourceRel || res.BytesWritten != len(validContent) || res.TotalLines != 5 {
		t.Fatalf("unexpected MutationResult: %+v", res)
	}

	if _, err := g.Write(ctx, WriteRequest{RelPath: newSourceRel, Content: "# second write\n"}); !errors.Is(err, ErrSourceImmutable) {
		t.Fatalf("second Write on newly created source = %v, want ErrSourceImmutable", err)
	}
}

func TestAgentMDWriteAndEdit(t *testing.T) {
	f := guardTestSetup(t)
	g := guardTestNewGuard(t, f, nil)
	ctx := context.Background()

	relPath := "projects/CT-26114/AGENT.md"
	orig := guardTestReadAbs(t, f.mgr, relPath)

	if _, err := g.Write(ctx, WriteRequest{RelPath: relPath, Content: "# new\n", CreateOnly: true}); !errors.Is(err, workspace.ErrAlreadyExists) {
		t.Fatalf("Write(CreateOnly) on existing AGENT.md = %v, want ErrAlreadyExists", err)
	}

	if _, err := g.Write(ctx, WriteRequest{RelPath: relPath, Content: "---\nrole: agent\n---\n# bad\n"}); !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("Write(YAML frontmatter) = %v, want ErrValidationFailed", err)
	}
	if got := guardTestReadAbs(t, f.mgr, relPath); got != orig {
		t.Fatalf("AGENT.md changed after rejected write")
	}

	if _, err := g.Edit(ctx, EditRequest{RelPath: relPath, OldText: "", NewText: "x"}); !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("Edit(empty old_text) = %v, want ErrValidationFailed", err)
	}
	if _, err := g.Edit(ctx, EditRequest{RelPath: relPath, OldText: "砚湖", NewText: "砚湖"}); !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("Edit(identical text) = %v, want ErrValidationFailed", err)
	}
	if _, err := g.Edit(ctx, EditRequest{RelPath: relPath, OldText: "不存在的片段", NewText: "替换"}); !errors.Is(err, ErrValidationFailed) || !strings.Contains(err.Error(), "not found") {
		t.Fatalf("Edit(not found) = %v, want ErrValidationFailed containing 'not found'", err)
	}

	res, err := g.Write(ctx, WriteRequest{
		RelPath: relPath,
		Content: "# 砚湖水库项目守则\n- 规则A：待确认\n- 规则B：待确认\n",
	})
	if err != nil {
		t.Fatalf("Write(valid AGENT.md): %v", err)
	}
	if res.Created {
		t.Fatalf("expected Created=false when overwriting AGENT.md")
	}

	if _, err := g.Edit(ctx, EditRequest{RelPath: relPath, OldText: "待确认", NewText: "已落实"}); !errors.Is(err, ErrValidationFailed) || !strings.Contains(err.Error(), "ambiguous match (2 occurrences)") {
		t.Fatalf("Edit(ambiguous) = %v, want ErrValidationFailed containing ambiguous match count", err)
	}

	editRes, err := g.Edit(ctx, EditRequest{
		RelPath:    relPath,
		OldText:    "待确认",
		NewText:    "已落实",
		ReplaceAll: true,
	})
	if err != nil {
		t.Fatalf("Edit(ReplaceAll): %v", err)
	}
	if editRes.Replacements != 2 || editRes.Created {
		t.Fatalf("unexpected edit result: %+v", editRes)
	}

	beforeBadEdit := guardTestReadAbs(t, f.mgr, relPath)
	if _, err := g.Edit(ctx, EditRequest{
		RelPath: relPath,
		OldText: "# 砚湖水库项目守则",
		NewText: "---\nowner: ai\n---\n# 砚湖水库项目守则",
	}); !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("Edit introducing YAML frontmatter = %v, want ErrValidationFailed", err)
	}
	if got := guardTestReadAbs(t, f.mgr, relPath); got != beforeBadEdit {
		t.Fatalf("AGENT.md modified after rejected Edit")
	}
}

func TestStructuredJSONValidationAndPeopleReferences(t *testing.T) {
	f := guardTestSetup(t)
	g := guardTestNewGuard(t, f, nil)
	ctx := context.Background()

	t.Run("project.json schema, quotes, and id checks", func(t *testing.T) {
		relPath := "projects/CT-26114/project.json"
		orig := guardTestReadAbs(t, f.mgr, relPath)

		baseProj, err := f.mgr.ReadProject(f.projectID)
		if err != nil {
			t.Fatalf("ReadProject: %v", err)
		}

		badCases := []struct {
			name    string
			content string
		}{
			{
				name:    "unknown field",
				content: strings.Replace(orig, `"status":`, `"extra_field": true, "status":`, 1),
			},
			{
				name:    "trailing garbage",
				content: orig + `{"extra":1}`,
			},
			{
				name: "mismatched project id",
				content: func() string {
					p := baseProj
					p.ID = "CT-99999"
					return guardTestMustMarshal(t, p)
				}(),
			},
			{
				name: "fabricated quote",
				content: func() string {
					p := baseProj
					p.CardUpdates = append(slices.Clone(p.CardUpdates), workspace.CardUpdate{
						ID:       "cu_fake",
						Field:    "交付周期",
						OldValue: "未知",
						NewValue: "两天交付",
						Status:   workspace.CardUpdateStatusPending,
						Evidence: []workspace.EvidenceRef{
							{SourcePath: f.sourceRel, Quote: "原文里根本没有这句话"},
						},
					})
					return guardTestMustMarshal(t, p)
				}(),
			},
			{
				name: "quote shorter than 4 runes",
				content: func() string {
					p := baseProj
					p.CardUpdates = append(slices.Clone(p.CardUpdates), workspace.CardUpdate{
						ID:       "cu_short",
						Field:    "联系人",
						OldValue: "无",
						NewValue: "陈总",
						Status:   workspace.CardUpdateStatusPending,
						Evidence: []workspace.EvidenceRef{
							{SourcePath: f.sourceRel, Quote: "陈总明"},
						},
					})
					return guardTestMustMarshal(t, p)
				}(),
			},
		}

		for _, tc := range badCases {
			t.Run(tc.name, func(t *testing.T) {
				if _, err := g.Write(ctx, WriteRequest{RelPath: relPath, Content: tc.content}); !errors.Is(err, ErrValidationFailed) {
					t.Fatalf("Write(%s) = %v, want ErrValidationFailed", tc.name, err)
				}
				if got := guardTestReadAbs(t, f.mgr, relPath); got != orig {
					t.Fatalf("project.json mutated after rejected write (%s)", tc.name)
				}
			})
		}
	})

	t.Run("people.json referential integrity across project, board, and deliverables", func(t *testing.T) {
		relPath := "projects/CT-26114/people.json"
		if err := f.mgr.WriteProjectMarkdown(f.projectID, "deliverables/p_unused/brief.md", "# 简报\n给周顾问的背景说明。\n"); err != nil {
			t.Fatalf("seed deliverable for p_unused: %v", err)
		}

		origPeople, err := f.mgr.ReadPeople(f.projectID)
		if err != nil {
			t.Fatalf("ReadPeople: %v", err)
		}
		origRaw := guardTestReadAbs(t, f.mgr, relPath)

		removePerson := func(removeID string) string {
			filtered := make([]workspace.Person, 0, len(origPeople.People))
			for _, p := range origPeople.People {
				if p.ID != removeID {
					filtered = append(filtered, p)
				}
			}
			return guardTestMustMarshal(t, workspace.PeopleFile{People: filtered})
		}

		refCases := []struct {
			name     string
			removeID string
			wantSub  string
		}{
			{name: "referenced by project conflict", removeID: "p_chen", wantSub: "conflict"},
			{name: "referenced by board target_person_id", removeID: "p_li", wantSub: "board.json"},
			{name: "referenced by deliverable directory", removeID: "p_unused", wantSub: "deliverables/p_unused/brief.md"},
		}
		for _, tc := range refCases {
			t.Run(tc.name, func(t *testing.T) {
				_, err := g.Write(ctx, WriteRequest{RelPath: relPath, Content: removePerson(tc.removeID)})
				if !errors.Is(err, ErrValidationFailed) || !strings.Contains(err.Error(), tc.wantSub) {
					t.Fatalf("Write(remove %s) = %v, want ErrValidationFailed mentioning %q", tc.removeID, err, tc.wantSub)
				}
				if got := guardTestReadAbs(t, f.mgr, relPath); got != origRaw {
					t.Fatalf("people.json mutated after rejected delete of %s", tc.removeID)
				}
			})
		}

		if err := f.mgr.DeleteProjectMarkdown(f.projectID, "deliverables/p_unused/brief.md"); err != nil {
			t.Fatalf("DeleteProjectMarkdown: %v", err)
		}

		boardWithDeliv, err := f.mgr.ReadBoard(f.projectID)
		if err != nil {
			t.Fatalf("ReadBoard: %v", err)
		}
		origBoard := boardWithDeliv
		boardWithDeliv.Items = append(slices.Clone(boardWithDeliv.Items), workspace.BoardItem{
			ID:              "b_deliv_ref",
			Title:           "审阅外部顾问简报",
			Description:     "仅通过 deliverable_path 引用周顾问",
			Column:          workspace.BoardColumnTodo,
			DeliverablePath: "deliverables/p_unused/brief.md",
		})
		if err := f.mgr.SaveBoard(f.projectID, boardWithDeliv); err != nil {
			t.Fatalf("SaveBoard with deliverable_path ref: %v", err)
		}
		if _, err := g.Write(ctx, WriteRequest{RelPath: relPath, Content: removePerson("p_unused")}); !errors.Is(err, ErrValidationFailed) || !strings.Contains(err.Error(), "deliverable_path") {
			t.Fatalf("Write(remove person referenced by board deliverable_path) = %v, want ErrValidationFailed mentioning deliverable_path", err)
		}
		if err := f.mgr.SaveBoard(f.projectID, origBoard); err != nil {
			t.Fatalf("restore SaveBoard: %v", err)
		}

		if _, err := g.Write(ctx, WriteRequest{RelPath: relPath, Content: removePerson("p_unused")}); err != nil {
			t.Fatalf("Write(remove unreferenced person) failed: %v", err)
		}
	})

	t.Run("board.json validation", func(t *testing.T) {
		relPath := "projects/CT-26114/board.json"
		orig := guardTestReadAbs(t, f.mgr, relPath)
		board, err := f.mgr.ReadBoard(f.projectID)
		if err != nil {
			t.Fatalf("ReadBoard: %v", err)
		}

		selfCross := board
		selfCross.Items = append(slices.Clone(board.Items), workspace.BoardItem{
			ID:          "b_self_cross",
			Title:       "错误自引用跨项目",
			Description: "测试禁止指向本项目",
			Column:      workspace.BoardColumnTodo,
			CrossProject: &workspace.CrossProjectRef{
				TargetProjectID: f.projectID,
				Reason:          "测试",
			},
		})
		if _, err := g.Write(ctx, WriteRequest{RelPath: relPath, Content: guardTestMustMarshal(t, selfCross)}); !errors.Is(err, ErrValidationFailed) {
			t.Fatalf("Write(self cross_project) = %v, want ErrValidationFailed", err)
		}
		if got := guardTestReadAbs(t, f.mgr, relPath); got != orig {
			t.Fatalf("board.json mutated after validation failure")
		}
	})
}

func TestUserDecisionRegressionProtection(t *testing.T) {
	f := guardTestSetup(t)
	g := guardTestNewGuard(t, f, nil)
	ctx := context.Background()

	t.Run("project.json CardUpdate confirmed/dismissed protection", func(t *testing.T) {
		relPath := "projects/CT-26114/project.json"
		origRaw := guardTestReadAbs(t, f.mgr, relPath)
		baseProj, err := f.mgr.ReadProject(f.projectID)
		if err != nil {
			t.Fatalf("ReadProject: %v", err)
		}

		cloneProj := func() workspace.Project {
			p := baseProj
			p.CardUpdates = slices.Clone(baseProj.CardUpdates)
			return p
		}

		regressionCases := []struct {
			name   string
			mutate func(*workspace.Project)
		}{
			{
				name: "revert confirmed to pending",
				mutate: func(p *workspace.Project) {
					p.CardUpdates[0].Status = workspace.CardUpdateStatusPending
				},
			},
			{
				name: "flip confirmed to dismissed",
				mutate: func(p *workspace.Project) {
					p.CardUpdates[0].Status = workspace.CardUpdateStatusDismissed
				},
			},
			{
				name: "alter confirmed field",
				mutate: func(p *workspace.Project) {
					p.CardUpdates[0].Field = "总预算"
				},
			},
			{
				name: "alter confirmed old_value",
				mutate: func(p *workspace.Project) {
					p.CardUpdates[0].OldValue = "25万"
				},
			},
			{
				name: "alter confirmed new_value",
				mutate: func(p *workspace.Project) {
					p.CardUpdates[0].NewValue = "50万以内"
				},
			},
			{
				name: "delete confirmed entry",
				mutate: func(p *workspace.Project) {
					p.CardUpdates = p.CardUpdates[1:]
				},
			},
			{
				name: "revert dismissed to pending",
				mutate: func(p *workspace.Project) {
					p.CardUpdates[1].Status = workspace.CardUpdateStatusPending
				},
			},
			{
				name: "delete dismissed entry",
				mutate: func(p *workspace.Project) {
					p.CardUpdates = []workspace.CardUpdate{p.CardUpdates[0], p.CardUpdates[2]}
				},
			},
		}

		for _, tc := range regressionCases {
			t.Run(tc.name, func(t *testing.T) {
				cand := cloneProj()
				tc.mutate(&cand)
				_, err := g.Write(ctx, WriteRequest{RelPath: relPath, Content: guardTestMustMarshal(t, cand)})
				if !errors.Is(err, ErrDecisionRegression) {
					t.Fatalf("Write(%s) = %v, want ErrDecisionRegression", tc.name, err)
				}
				if !strings.Contains(err.Error(), "新增独立 id") {
					t.Fatalf("expected actionable guidance in error, got: %v", err)
				}
				if got := guardTestReadAbs(t, f.mgr, relPath); got != origRaw {
					t.Fatalf("project.json changed after decision regression (%s)", tc.name)
				}
			})
		}

		if _, err := g.Edit(ctx, EditRequest{
			RelPath: relPath,
			OldText: `"status": "confirmed"`,
			NewText: `"status": "pending"`,
		}); !errors.Is(err, ErrDecisionRegression) {
			t.Fatalf("Edit reverting confirmed card update = %v, want ErrDecisionRegression", err)
		}

		candAllowed := cloneProj()
		candAllowed.CardUpdates[2].NewValue = "样片和接口文档（下周二前）"
		candAllowed.CardUpdates = append(candAllowed.CardUpdates, workspace.CardUpdate{
			ID:       "cu_followup_2",
			Field:    "预算上限",
			OldValue: "45万以内",
			NewValue: "45万以内含测试",
			Reason:   "保留原裁定并追加独立新记录",
			Status:   workspace.CardUpdateStatusPending,
			Evidence: []workspace.EvidenceRef{
				{SourcePath: f.sourceRel, Quote: "本次巡检预算大概在 四十五万以内"},
			},
		})
		if _, err := g.Write(ctx, WriteRequest{RelPath: relPath, Content: guardTestMustMarshal(t, candAllowed)}); err != nil {
			t.Fatalf("Write keeping decided updates and appending new ID failed: %v", err)
		}
	})

	t.Run("board.json resolved_by_user protection", func(t *testing.T) {
		relPath := "projects/CT-26114/board.json"
		origRaw := guardTestReadAbs(t, f.mgr, relPath)
		baseBoard, err := f.mgr.ReadBoard(f.projectID)
		if err != nil {
			t.Fatalf("ReadBoard: %v", err)
		}

		cloneBoard := func() workspace.BoardFile {
			return workspace.BoardFile{Items: slices.Clone(baseBoard.Items)}
		}

		regressionCases := []struct {
			name   string
			mutate func(*workspace.BoardFile)
		}{
			{
				name: "move resolved_by_user back to todo",
				mutate: func(b *workspace.BoardFile) {
					b.Items[0].Column = workspace.BoardColumnTodo
				},
			},
			{
				name: "move resolved_by_user back to blocked",
				mutate: func(b *workspace.BoardFile) {
					b.Items[0].Column = workspace.BoardColumnBlocked
				},
			},
			{
				name: "unset resolved_by_user flag",
				mutate: func(b *workspace.BoardFile) {
					b.Items[0].ResolvedByUser = false
				},
			},
			{
				name: "delete resolved_by_user item",
				mutate: func(b *workspace.BoardFile) {
					b.Items = b.Items[1:]
				},
			},
		}

		for _, tc := range regressionCases {
			t.Run(tc.name, func(t *testing.T) {
				cand := cloneBoard()
				tc.mutate(&cand)
				_, err := g.Write(ctx, WriteRequest{RelPath: relPath, Content: guardTestMustMarshal(t, cand)})
				if !errors.Is(err, ErrDecisionRegression) {
					t.Fatalf("Write(%s) = %v, want ErrDecisionRegression", tc.name, err)
				}
				if !strings.Contains(err.Error(), "新增独立 id") {
					t.Fatalf("expected actionable guidance in error, got: %v", err)
				}
				if got := guardTestReadAbs(t, f.mgr, relPath); got != origRaw {
					t.Fatalf("board.json changed after decision regression (%s)", tc.name)
				}
			})
		}

		if _, err := g.Edit(ctx, EditRequest{
			RelPath: relPath,
			OldText: `"resolved_by_user": true`,
			NewText: `"resolved_by_user": false`,
		}); !errors.Is(err, ErrDecisionRegression) {
			t.Fatalf("Edit unsetting resolved_by_user = %v, want ErrDecisionRegression", err)
		}

		candAllowed := cloneBoard()
		candAllowed.Items[1].Column = workspace.BoardColumnTodo
		candAllowed.Items = append(candAllowed.Items, workspace.BoardItem{
			ID:             "b_new_followup",
			Title:          "复核最新采购流程变更",
			Description:    "保留原人工已解决项并新增独立事项",
			Column:         workspace.BoardColumnTodo,
			TargetPersonID: "p_chen",
			RaisedEvidence: []workspace.EvidenceRef{{SourcePath: f.sourceRel, Quote: "不能走超额单一来源"}},
		})
		if _, err := g.Write(ctx, WriteRequest{RelPath: relPath, Content: guardTestMustMarshal(t, candAllowed)}); err != nil {
			t.Fatalf("Write keeping resolved_by_user and adding independent item failed: %v", err)
		}
	})
}

func TestDeliverableFirewallOrchestration(t *testing.T) {
	ctx := context.Background()

	t.Run("unknown recipient and invalid markdown rejected before reviewer", func(t *testing.T) {
		f := guardTestSetup(t)
		called := false
		reviewer := ReviewerFunc(func(context.Context, FirewallReviewInput) (FirewallVerdict, error) {
			called = true
			return FirewallVerdict{Passed: true}, nil
		})
		g := guardTestNewGuard(t, f, reviewer)

		if _, err := g.Write(ctx, WriteRequest{
			RelPath: "projects/CT-26114/deliverables/p_ghost/msg.md",
			Content: "# 沟通草稿\n你好\n",
		}); !errors.Is(err, ErrValidationFailed) || !errors.Is(err, workspace.ErrUnknownPerson) {
			t.Fatalf("unknown recipient err = %v, want ErrValidationFailed + ErrUnknownPerson", err)
		}
		if _, err := g.Write(ctx, WriteRequest{
			RelPath: "projects/CT-26114/deliverables/p_chen/msg.md",
			Content: "---\nto: p_chen\n---\n# 沟通草稿\n",
		}); !errors.Is(err, ErrValidationFailed) {
			t.Fatalf("frontmatter deliverable err = %v, want ErrValidationFailed", err)
		}
		if called {
			t.Fatalf("reviewer must not be called when preflight validation fails")
		}
	})

	t.Run("fail-closed when reviewer is nil or errors", func(t *testing.T) {
		f := guardTestSetup(t)
		relPath := "projects/CT-26114/deliverables/p_chen/msg.md"

		gNil := guardTestNewGuard(t, f, nil)
		if _, err := gNil.Write(ctx, WriteRequest{RelPath: relPath, Content: "# 给陈总的说明\n合规推进。\n"}); !errors.Is(err, ErrReviewerUnavailable) {
			t.Fatalf("nil reviewer err = %v, want ErrReviewerUnavailable", err)
		}
		abs, _ := f.mgr.ResolvePath(relPath)
		if _, err := os.Stat(abs); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("deliverable must not be written when reviewer is nil")
		}

		boom := errors.New("upstream timeout")
		gErr := guardTestNewGuard(t, f, ReviewerFunc(func(context.Context, FirewallReviewInput) (FirewallVerdict, error) {
			return FirewallVerdict{}, boom
		}))
		if _, err := gErr.Write(ctx, WriteRequest{RelPath: relPath, Content: "# 给陈总的说明\n合规推进。\n"}); !errors.Is(err, ErrReviewerUnavailable) || !errors.Is(err, boom) {
			t.Fatalf("reviewer error = %v, want ErrReviewerUnavailable wrapping upstream error", err)
		}
		if _, err := os.Stat(abs); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("deliverable must not be written when reviewer returns error")
		}
	})

	t.Run("redline rejection writes zero bytes and returns structured linter feedback", func(t *testing.T) {
		cases := []struct {
			name     string
			verdict  FirewallVerdict
			wantSubs []string
		}{
			{
				name: "explicit redline violation",
				verdict: FirewallVerdict{
					Passed: false,
					Checks: []workspace.FirewallRuleCheck{
						{RuleID: "pb_no_agent_price", RuleSummary: "严禁提及代理口头估价", Passed: false, Note: "正文提及代理报35万"},
					},
					Violations: []FirewallViolation{
						{
							RuleID:     "pb_no_agent_price",
							Level:      workspace.RuleLevelRedline,
							Excerpt:    "代理那边口头估价35万",
							Reason:     "向业主泄露渠道代理口头估价",
							Suggestion: "删除代理估价表述，改为说明以正式商务报价为准",
						},
					},
				},
				wantSubs: []string{"pb_no_agent_price", "代理那边口头估价35万", "删除代理估价表述"},
			},
			{
				name: "passed true contradicted by redline violation",
				verdict: FirewallVerdict{
					Passed: true,
					Violations: []FirewallViolation{
						{
							RuleID:     "pg_no_unverified_eta",
							Level:      workspace.RuleLevelRedline,
							Reason:     "未经研发确认承诺周五交付",
							Suggestion: "改为研发评估后确认周期",
						},
					},
				},
				wantSubs: []string{"pg_no_unverified_eta", "未经研发确认承诺周五交付"},
			},
			{
				name: "passed true contradicted by failed redline check",
				verdict: FirewallVerdict{
					Passed: true,
					Checks: []workspace.FirewallRuleCheck{
						{RuleID: "pb_no_agent_price", RuleSummary: "严禁向陈总提及代理口头估价", Passed: false, Note: "命中红线"},
					},
				},
				wantSubs: []string{"pb_no_agent_price", "命中红线"},
			},
			{
				name: "passed false without itemized violations",
				verdict: FirewallVerdict{
					Passed: false,
				},
				wantSubs: []string{"passed=false"},
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				f := guardTestSetup(t)
				g := guardTestNewGuard(t, f, ReviewerFunc(func(context.Context, FirewallReviewInput) (FirewallVerdict, error) {
					return tc.verdict, nil
				}))
				relPath := "projects/CT-26114/deliverables/p_chen/draft.md"
				_, err := g.Write(ctx, WriteRequest{RelPath: relPath, Content: "# 给陈总的沟通草稿\n代理那边口头估价35万。\n"})
				if !errors.Is(err, ErrFirewallRejected) {
					t.Fatalf("Write = %v, want ErrFirewallRejected", err)
				}
				for _, sub := range tc.wantSubs {
					if !strings.Contains(err.Error(), sub) {
						t.Fatalf("rejection error missing %q: %v", sub, err)
					}
				}
				abs, _ := f.mgr.ResolvePath(relPath)
				if _, statErr := os.Stat(abs); !errors.Is(statErr, os.ErrNotExist) {
					t.Fatalf("rejected deliverable must not exist on disk")
				}
				if _, auditErr := f.mgr.ReadAudits(f.projectID); !errors.Is(auditErr, workspace.ErrNotFound) {
					t.Fatalf("rejected deliverable must not create .audits.json, got %v", auditErr)
				}
			})
		}
	})

	t.Run("passing write, edit re-review, and shared bucket audit stamping", func(t *testing.T) {
		f := guardTestSetup(t)
		var captured []FirewallReviewInput
		blockNext := false
		reviewer := ReviewerFunc(func(_ context.Context, in FirewallReviewInput) (FirewallVerdict, error) {
			captured = append(captured, in)
			if blockNext {
				return FirewallVerdict{
					Passed: false,
					Violations: []FirewallViolation{
						{
							RuleID:     "pb_no_agent_price",
							Level:      workspace.RuleLevelRedline,
							Reason:     "编辑后新增代理估价内容",
							Suggestion: "移除代理估价表述",
						},
					},
				}, nil
			}
			return FirewallVerdict{
				Passed: true,
				Checks: []workspace.FirewallRuleCheck{
					{RuleID: "pb_no_agent_price", RuleSummary: "不提及代理口头估价", Passed: true},
					{RuleID: "pg_no_unverified_eta", RuleSummary: "不承诺未确认工期", Passed: true},
				},
				Violations: []FirewallViolation{
					{
						RuleID:     "pb_concise",
						Level:      workspace.RuleLevelGuideline,
						Reason:     "可进一步精简开头寒暄",
						Suggestion: "直接切入交付范围",
					},
				},
			}, nil
		})
		g := guardTestNewGuard(t, f, reviewer)

		chenRel := "projects/CT-26114/deliverables/p_chen/proposal.md"
		chenBody := "# 给陈总的阶段同步\n聚焦水库巡检交付范围与合规路径。\n"
		res, err := g.Write(ctx, WriteRequest{RelPath: chenRel, Content: chenBody})
		if err != nil {
			t.Fatalf("Write(p_chen deliverable): %v", err)
		}
		if !res.Created || res.AuditRecord == nil || !res.AuditRecord.Passed || res.AuditRecord.RecipientID != "p_chen" {
			t.Fatalf("unexpected deliverable MutationResult: %+v", res)
		}
		wantStamp := f.clockNow.UTC().Format(time.RFC3339)
		if res.AuditRecord.CheckedAt != wantStamp || len(res.AuditRecord.Checks) != 2 {
			t.Fatalf("unexpected AuditRecord: %+v", res.AuditRecord)
		}

		if len(captured) != 1 {
			t.Fatalf("expected 1 review call, got %d", len(captured))
		}
		in := captured[0]
		if !strings.Contains(in.CompanyManual, "沧汀产品制度") ||
			in.ProjectID != f.projectID ||
			in.ProjectName != "砚湖水库大坝水下巡检" ||
			in.PartnerOrg != "澄澜代理" ||
			!strings.Contains(in.AgentMD, "不得提及代理口头估价") ||
			in.DeliverablePath != "deliverables/p_chen/proposal.md" ||
			in.Recipient == nil || in.Recipient.ID != "p_chen" ||
			len(in.ProjectGuardrails) != 1 ||
			!slices.Equal(in.RoleTips, workspace.DefaultRoleTips(workspace.PersonRoleClientDecision)) ||
			in.CandidateMarkdown != chenBody {
			t.Fatalf("unexpected FirewallReviewInput assembled from disk: %+v", in)
		}

		audits, err := f.mgr.ReadAudits(f.projectID)
		if err != nil {
			t.Fatalf("ReadAudits: %v", err)
		}
		rec, ok := audits.Records["deliverables/p_chen/proposal.md"]
		if !ok || !rec.Passed || rec.CheckedAt != wantStamp || rec.RecipientID != "p_chen" {
			t.Fatalf("unexpected persisted audit record: %+v", audits.Records)
		}

		blockNext = true
		if _, err := g.Edit(ctx, EditRequest{
			RelPath: chenRel,
			OldText: "合规路径",
			NewText: "代理口头估价35万",
		}); !errors.Is(err, ErrFirewallRejected) {
			t.Fatalf("Edit introducing redline violation = %v, want ErrFirewallRejected", err)
		}
		if got := guardTestReadAbs(t, f.mgr, chenRel); got != chenBody {
			t.Fatalf("existing deliverable modified after rejected Edit")
		}

		blockNext = false
		f.clockNow = f.clockNow.Add(5 * time.Minute)
		editRes, err := g.Edit(ctx, EditRequest{
			RelPath: chenRel,
			OldText: "合规路径",
			NewText: "风险控制与合规路径",
		})
		if err != nil {
			t.Fatalf("Edit(clean deliverable update): %v", err)
		}
		if editRes.Created || editRes.Replacements != 1 || editRes.AuditRecord == nil || editRes.AuditRecord.CheckedAt != f.clockNow.UTC().Format(time.RFC3339) {
			t.Fatalf("unexpected clean Edit result: %+v", editRes)
		}

		sharedRel := "projects/CT-26114/deliverables/_shared/overview.md"
		sharedRes, err := g.Write(ctx, WriteRequest{RelPath: sharedRel, Content: "# 内部同步纪要\n仅汇总公共事实。\n"})
		if err != nil {
			t.Fatalf("Write(_shared deliverable): %v", err)
		}
		if sharedRes.AuditRecord == nil || sharedRes.AuditRecord.RecipientID != "" {
			t.Fatalf("expected empty recipient_id for _shared deliverable, got %+v", sharedRes.AuditRecord)
		}
		lastIn := captured[len(captured)-1]
		if lastIn.Recipient != nil || len(lastIn.RoleTips) != 0 || lastIn.DeliverablePath != "deliverables/_shared/overview.md" {
			t.Fatalf("unexpected _shared FirewallReviewInput: %+v", lastIn)
		}
	})
}

func TestGuardConcurrentMutations(t *testing.T) {
	f := guardTestSetup(t)
	g := guardTestNewGuard(t, f, ReviewerFunc(func(context.Context, FirewallReviewInput) (FirewallVerdict, error) {
		return FirewallVerdict{
			Passed: true,
			Checks: []workspace.FirewallRuleCheck{{RuleID: "ok", RuleSummary: "pass", Passed: true}},
		}, nil
	}))
	ctx := context.Background()

	var wg sync.WaitGroup
	errCh := make(chan error, 16)

	for i := range 8 {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			if err := g.CheckTargetAllowed("projects/CT-26114/AGENT.md", false); err != nil {
				errCh <- err
				return
			}
			rel := "projects/CT-26114/deliverables/_shared/item-" + string(rune('a'+idx)) + ".md"
			if _, err := g.Write(ctx, WriteRequest{RelPath: rel, Content: "# 同步\n并发写入验证。\n"}); err != nil {
				errCh <- err
			}
		}(i)
	}
	wg.Wait()
	close(errCh)

	for err := range errCh {
		t.Fatalf("concurrent guard operation failed: %v", err)
	}

	audits, err := f.mgr.ReadAudits(f.projectID)
	if err != nil {
		t.Fatalf("ReadAudits: %v", err)
	}
	if len(audits.Records) != 8 {
		t.Fatalf("expected 8 persisted audit records, got %d", len(audits.Records))
	}
}

func TestDeliverableAuditFailureRollsBackBody(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores directory permission restrictions")
	}

	ctx := context.Background()
	passReviewer := ReviewerFunc(func(context.Context, FirewallReviewInput) (FirewallVerdict, error) {
		return FirewallVerdict{
			Passed: true,
			Checks: []workspace.FirewallRuleCheck{{RuleID: "ok", RuleSummary: "pass", Passed: true}},
		}, nil
	})

	t.Run("create rollback removes newly written deliverable", func(t *testing.T) {
		f := guardTestSetup(t)
		g := guardTestNewGuard(t, f, passReviewer)

		projectDir, err := f.mgr.ResolvePath("projects/" + f.projectID)
		if err != nil {
			t.Fatalf("ResolvePath projectDir: %v", err)
		}
		bucketDir := filepath.Join(projectDir, "deliverables", "p_chen")
		if err := os.MkdirAll(bucketDir, 0o750); err != nil {
			t.Fatalf("MkdirAll bucketDir: %v", err)
		}
		if err := os.Chmod(projectDir, 0o555); err != nil {
			t.Fatalf("chmod projectDir read-only: %v", err)
		}
		defer func() { _ = os.Chmod(projectDir, 0o750) }()

		rel := "projects/CT-26114/deliverables/p_chen/new-draft.md"
		if _, err := g.Write(ctx, WriteRequest{RelPath: rel, Content: "# 新草稿\n正文\n"}); err == nil {
			t.Fatal("expected Write to fail when .audits.json cannot be created in read-only project dir")
		}

		abs, _ := f.mgr.ResolvePath(rel)
		if _, err := os.Stat(abs); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("new deliverable should be rolled back after audit save failure, stat err = %v", err)
		}
	})

	t.Run("edit rollback restores previous deliverable body", func(t *testing.T) {
		f := guardTestSetup(t)
		g := guardTestNewGuard(t, f, passReviewer)

		rel := "projects/CT-26114/deliverables/p_chen/existing.md"
		origBody := "# 原版草稿\n保持合规。\n"
		if _, err := g.Write(ctx, WriteRequest{RelPath: rel, Content: origBody}); err != nil {
			t.Fatalf("initial Write: %v", err)
		}

		projectDir, err := f.mgr.ResolvePath("projects/" + f.projectID)
		if err != nil {
			t.Fatalf("ResolvePath projectDir: %v", err)
		}
		if err := os.Chmod(projectDir, 0o555); err != nil {
			t.Fatalf("chmod projectDir read-only: %v", err)
		}
		defer func() { _ = os.Chmod(projectDir, 0o750) }()

		if _, err := g.Edit(ctx, EditRequest{RelPath: rel, OldText: "保持合规", NewText: "更新后合规"}); err == nil {
			t.Fatal("expected Edit to fail when .audits.json cannot be updated")
		}
		if got := guardTestReadAbs(t, f.mgr, rel); got != origBody {
			t.Fatalf("deliverable body not restored after audit save failure: got %q, want %q", got, origBody)
		}
	})
}

func TestDeliverableStaleContextAndSharedWorkspaceLock(t *testing.T) {
	ctx := context.Background()

	t.Run("rejects commit when human updates boundaries during review", func(t *testing.T) {
		f := guardTestSetup(t)
		g := guardTestNewGuard(t, f, ReviewerFunc(func(context.Context, FirewallReviewInput) (FirewallVerdict, error) {
			people, err := f.mgr.ReadPeople(f.projectID)
			if err != nil {
				return FirewallVerdict{}, err
			}
			people.People[0].Boundaries = append(people.People[0].Boundaries, workspace.RuleItem{
				ID:      "pb_new_redline",
				Level:   workspace.RuleLevelRedline,
				Content: "严禁承诺下周现场演示",
			})
			if err := f.mgr.SavePeople(f.projectID, people); err != nil {
				return FirewallVerdict{}, err
			}
			return FirewallVerdict{Passed: true}, nil
		}))

		rel := "projects/CT-26114/deliverables/p_chen/stale-rule.md"
		if _, err := g.Write(ctx, WriteRequest{RelPath: rel, Content: "# 给陈总的说明\n下周安排现场演示。\n"}); !errors.Is(err, ErrValidationFailed) {
			t.Fatalf("Write during rule update = %v, want ErrValidationFailed", err)
		}
		abs, _ := f.mgr.ResolvePath(rel)
		if _, err := os.Stat(abs); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("stale-reviewed deliverable must not be committed")
		}
	})

	t.Run("rejects commit when recipient deleted by another Guard during review", func(t *testing.T) {
		f := guardTestSetup(t)
		gOther := guardTestNewGuard(t, f, nil)
		g := guardTestNewGuard(t, f, ReviewerFunc(func(context.Context, FirewallReviewInput) (FirewallVerdict, error) {
			people, err := f.mgr.ReadPeople(f.projectID)
			if err != nil {
				return FirewallVerdict{}, err
			}
			kept := make([]workspace.Person, 0, len(people.People))
			for _, p := range people.People {
				if p.ID != "p_unused" {
					kept = append(kept, p)
				}
			}
			if _, err := gOther.Write(ctx, WriteRequest{
				RelPath: "projects/CT-26114/people.json",
				Content: guardTestMustMarshal(t, workspace.PeopleFile{People: kept}),
			}); err != nil {
				return FirewallVerdict{}, err
			}
			return FirewallVerdict{Passed: true}, nil
		}))

		rel := "projects/CT-26114/deliverables/p_unused/note.md"
		if _, err := g.Write(ctx, WriteRequest{RelPath: rel, Content: "# 给周顾问的说明\n测试。\n"}); !errors.Is(err, ErrValidationFailed) || !errors.Is(err, workspace.ErrUnknownPerson) {
			t.Fatalf("Write when recipient deleted mid-review = %v, want ErrValidationFailed + ErrUnknownPerson", err)
		}
		abs, _ := f.mgr.ResolvePath(rel)
		if _, err := os.Stat(abs); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("dangling deliverable for deleted recipient must not exist")
		}
	})

	t.Run("CreateOnly rejects file created by human during review", func(t *testing.T) {
		f := guardTestSetup(t)
		rel := "projects/CT-26114/deliverables/p_chen/race-create.md"
		humanBody := "# 人工抢先创建的正文\n"
		g := guardTestNewGuard(t, f, ReviewerFunc(func(context.Context, FirewallReviewInput) (FirewallVerdict, error) {
			if err := f.mgr.WriteProjectMarkdown(f.projectID, "deliverables/p_chen/race-create.md", humanBody); err != nil {
				return FirewallVerdict{}, err
			}
			return FirewallVerdict{Passed: true}, nil
		}))

		if _, err := g.Write(ctx, WriteRequest{RelPath: rel, Content: "# AI草稿\n", CreateOnly: true}); !errors.Is(err, workspace.ErrAlreadyExists) {
			t.Fatalf("Write(CreateOnly) after concurrent human create = %v, want ErrAlreadyExists", err)
		}
		if got := guardTestReadAbs(t, f.mgr, rel); got != humanBody {
			t.Fatalf("human-created deliverable overwritten: got %q", got)
		}
	})

	t.Run("multiple Guard instances share workspace lock", func(t *testing.T) {
		f := guardTestSetup(t)
		pass := ReviewerFunc(func(context.Context, FirewallReviewInput) (FirewallVerdict, error) {
			return FirewallVerdict{Passed: true}, nil
		})
		g1 := guardTestNewGuard(t, f, pass)
		g2 := guardTestNewGuard(t, f, pass)

		var wg sync.WaitGroup
		errCh := make(chan error, 6)
		for i := range 6 {
			wg.Add(1)
			go func(idx int) {
				defer wg.Done()
				g := g1
				if idx%2 == 1 {
					g = g2
				}
				rel := "projects/CT-26114/deliverables/_shared/shared-" + string(rune('0'+idx)) + ".md"
				if _, err := g.Write(ctx, WriteRequest{RelPath: rel, Content: "# 共享锁测试\n内容\n"}); err != nil {
					errCh <- err
				}
			}(i)
		}
		wg.Wait()
		close(errCh)
		for err := range errCh {
			t.Fatalf("multi-guard write failed: %v", err)
		}

		audits, err := f.mgr.ReadAudits(f.projectID)
		if err != nil {
			t.Fatalf("ReadAudits: %v", err)
		}
		if len(audits.Records) != 6 {
			t.Fatalf("expected 6 audit records across two Guard instances, got %d", len(audits.Records))
		}
	})
}

func TestAgentCannotMintUserDecisions(t *testing.T) {
	f := guardTestSetup(t)
	g := guardTestNewGuard(t, f, nil)
	ctx := context.Background()

	t.Run("project.json rejects agent promoting or creating confirmed/dismissed", func(t *testing.T) {
		rel := "projects/CT-26114/project.json"
		orig := guardTestReadAbs(t, f.mgr, rel)
		baseProj, err := f.mgr.ReadProject(f.projectID)
		if err != nil {
			t.Fatalf("ReadProject: %v", err)
		}

		cases := []struct {
			name   string
			mutate func(*workspace.Project)
		}{
			{
				name: "promote pending to confirmed",
				mutate: func(p *workspace.Project) {
					p.CardUpdates[2].Status = workspace.CardUpdateStatusConfirmed
				},
			},
			{
				name: "promote pending to dismissed",
				mutate: func(p *workspace.Project) {
					p.CardUpdates[2].Status = workspace.CardUpdateStatusDismissed
				},
			},
			{
				name: "create new confirmed card_update",
				mutate: func(p *workspace.Project) {
					p.CardUpdates = append(p.CardUpdates, workspace.CardUpdate{
						ID:       "cu_agent_confirmed",
						Field:    "交付物",
						OldValue: "无",
						NewValue: "样片",
						Status:   workspace.CardUpdateStatusConfirmed,
						Evidence: []workspace.EvidenceRef{{SourcePath: f.sourceRel, Quote: "样片和接口文档下周二前先发一版测试"}},
					})
				},
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				cand := baseProj
				cand.CardUpdates = slices.Clone(baseProj.CardUpdates)
				tc.mutate(&cand)
				if _, err := g.Write(ctx, WriteRequest{RelPath: rel, Content: guardTestMustMarshal(t, cand)}); !errors.Is(err, ErrDecisionRegression) {
					t.Fatalf("Write(%s) = %v, want ErrDecisionRegression", tc.name, err)
				}
				if got := guardTestReadAbs(t, f.mgr, rel); got != orig {
					t.Fatalf("project.json mutated after rejected minting (%s)", tc.name)
				}
			})
		}
	})

	t.Run("board.json rejects agent setting resolved_by_user=true", func(t *testing.T) {
		rel := "projects/CT-26114/board.json"
		orig := guardTestReadAbs(t, f.mgr, rel)
		baseBoard, err := f.mgr.ReadBoard(f.projectID)
		if err != nil {
			t.Fatalf("ReadBoard: %v", err)
		}

		cases := []struct {
			name   string
			mutate func(*workspace.BoardFile)
		}{
			{
				name: "promote ai_resolved to resolved_by_user",
				mutate: func(b *workspace.BoardFile) {
					b.Items[1].ResolvedByUser = true
				},
			},
			{
				name: "create todo with resolved_by_user=true",
				mutate: func(b *workspace.BoardFile) {
					b.Items = append(b.Items, workspace.BoardItem{
						ID:             "b_bad_todo",
						Title:          "矛盾事项",
						Description:    "todo 且人工解决",
						Column:         workspace.BoardColumnTodo,
						ResolvedByUser: true,
					})
				},
			},
			{
				name: "create resolved with resolved_by_user=true",
				mutate: func(b *workspace.BoardFile) {
					b.Items = append(b.Items, workspace.BoardItem{
						ID:             "b_bad_resolved",
						Title:          "越权事项",
						Description:    "AI 自标人工解决",
						Column:         workspace.BoardColumnResolved,
						ResolvedByUser: true,
					})
				},
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				cand := workspace.BoardFile{Items: slices.Clone(baseBoard.Items)}
				tc.mutate(&cand)
				if _, err := g.Write(ctx, WriteRequest{RelPath: rel, Content: guardTestMustMarshal(t, cand)}); !errors.Is(err, ErrDecisionRegression) {
					t.Fatalf("Write(%s) = %v, want ErrDecisionRegression", tc.name, err)
				}
				if got := guardTestReadAbs(t, f.mgr, rel); got != orig {
					t.Fatalf("board.json mutated after rejected minting (%s)", tc.name)
				}
			})
		}

		allowed := workspace.BoardFile{Items: slices.Clone(baseBoard.Items)}
		allowed.Items[2].Column = workspace.BoardColumnResolved
		allowed.Items[2].ResolvedByUser = false
		allowed.Items[2].ResolvedEvidence = []workspace.EvidenceRef{{SourcePath: f.sourceRel, Quote: "样片和接口文档下周二前先发一版测试"}}
		if _, err := g.Write(ctx, WriteRequest{RelPath: rel, Content: guardTestMustMarshal(t, allowed)}); err != nil {
			t.Fatalf("agent marking board item resolved with resolved_by_user=false should succeed: %v", err)
		}
	})
}

func TestMissingCompanyManualAddsAuditNoticeWithoutBlocking(t *testing.T) {
	f := guardTestSetup(t)
	manualAbs, err := f.mgr.ResolvePath("company/product-manual.md")
	if err != nil {
		t.Fatalf("ResolvePath company manual: %v", err)
	}
	if err := os.Remove(manualAbs); err != nil {
		t.Fatalf("Remove company manual: %v", err)
	}

	g := guardTestNewGuard(t, f, ReviewerFunc(func(_ context.Context, in FirewallReviewInput) (FirewallVerdict, error) {
		if in.CompanyManual != "" {
			t.Fatalf("expected empty CompanyManual when file missing, got %q", in.CompanyManual)
		}
		return FirewallVerdict{
			Passed: true,
			Checks: []workspace.FirewallRuleCheck{
				{RuleID: "pb_no_agent_price", RuleSummary: "不提代理估价", Passed: true},
			},
		}, nil
	}))

	res, err := g.Write(context.Background(), WriteRequest{
		RelPath: "projects/CT-26114/deliverables/p_chen/no-manual.md",
		Content: "# 给陈总的进展同步\n聚焦交付范围。\n",
	})
	if err != nil {
		t.Fatalf("Write without company manual should succeed with notice, got %v", err)
	}
	if res.AuditRecord == nil || !res.AuditRecord.Passed {
		t.Fatalf("expected passing AuditRecord, got %+v", res.AuditRecord)
	}

	foundNotice := false
	for _, chk := range res.AuditRecord.Checks {
		if chk.RuleID == noticeNoCompanyManual && chk.Passed && strings.Contains(chk.Note, "company/product-manual.md") {
			foundNotice = true
		}
	}
	if !foundNotice {
		t.Fatalf("expected missing company manual notice in AuditRecord.Checks, got %+v", res.AuditRecord.Checks)
	}

	audits, err := f.mgr.ReadAudits(f.projectID)
	if err != nil {
		t.Fatalf("ReadAudits: %v", err)
	}
	persisted := audits.Records["deliverables/p_chen/no-manual.md"]
	if len(persisted.Checks) != 2 {
		t.Fatalf("expected persisted checks to include notice, got %+v", persisted.Checks)
	}
}

func TestEditOverlappingMatchDetection(t *testing.T) {
	f := guardTestSetup(t)
	g := guardTestNewGuard(t, f, nil)
	ctx := context.Background()

	rel := "projects/CT-26114/AGENT.md"
	orig := "# 预算备注\n预算为 1000 元，哈哈哈。\n"
	if _, err := g.Write(ctx, WriteRequest{RelPath: rel, Content: orig}); err != nil {
		t.Fatalf("Write AGENT.md: %v", err)
	}

	if _, err := g.Edit(ctx, EditRequest{RelPath: rel, OldText: "00", NewText: "50"}); !errors.Is(err, ErrValidationFailed) || !strings.Contains(err.Error(), "ambiguous match (2 occurrences)") {
		t.Fatalf("single Edit overlapping ASCII = %v, want ambiguous match (2 occurrences)", err)
	}
	if _, err := g.Edit(ctx, EditRequest{RelPath: rel, OldText: "哈哈", NewText: "呵呵"}); !errors.Is(err, ErrValidationFailed) || !strings.Contains(err.Error(), "ambiguous match (2 occurrences)") {
		t.Fatalf("single Edit overlapping UTF-8 = %v, want ambiguous match (2 occurrences)", err)
	}
	if got := guardTestReadAbs(t, f.mgr, rel); got != orig {
		t.Fatalf("AGENT.md modified after overlapping ambiguity rejection")
	}

	res, err := g.Edit(ctx, EditRequest{RelPath: rel, OldText: "00", NewText: "50", ReplaceAll: true})
	if err != nil {
		t.Fatalf("ReplaceAll Edit: %v", err)
	}
	if res.Replacements != 1 {
		t.Fatalf("expected ReplaceAll non-overlapping count=1, got %d", res.Replacements)
	}
	if got := guardTestReadAbs(t, f.mgr, rel); !strings.Contains(got, "1500") {
		t.Fatalf("unexpected ReplaceAll output: %q", got)
	}
}

func TestCaseInsensitiveCollisionProtection(t *testing.T) {
	f := guardTestSetup(t)
	pass := ReviewerFunc(func(context.Context, FirewallReviewInput) (FirewallVerdict, error) {
		return FirewallVerdict{Passed: true}, nil
	})
	g := guardTestNewGuard(t, f, pass)
	ctx := context.Background()

	origDeliv := "projects/CT-26114/deliverables/p_chen/Brief.md"
	origBody := "# 原始简报\n给陈总。\n"
	if _, err := g.Write(ctx, WriteRequest{RelPath: origDeliv, Content: origBody}); err != nil {
		t.Fatalf("Write Brief.md: %v", err)
	}

	aliasDeliv := "projects/CT-26114/deliverables/p_chen/brief.md"
	if _, err := g.Edit(ctx, EditRequest{RelPath: aliasDeliv, OldText: "原始简报", NewText: "篡改简报"}); !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("Edit via case alias brief.md = %v, want ErrValidationFailed", err)
	}
	if _, err := g.Write(ctx, WriteRequest{RelPath: aliasDeliv, Content: "# 覆盖\n"}); !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("Write via case alias brief.md = %v, want ErrValidationFailed", err)
	}
	if got := guardTestReadAbs(t, f.mgr, origDeliv); got != origBody {
		t.Fatalf("Brief.md body modified via case alias")
	}
	audits, err := f.mgr.ReadAudits(f.projectID)
	if err != nil {
		t.Fatalf("ReadAudits: %v", err)
	}
	if len(audits.Records) != 1 {
		t.Fatalf("expected exactly 1 audit record for Brief.md, got %+v", audits.Records)
	}

	if _, err := g.Write(ctx, WriteRequest{RelPath: "projects/CT-26114/sources/01-VISIT.md", Content: "# 覆盖原资料\n"}); !errors.Is(err, ErrSourceImmutable) {
		t.Fatalf("Write source case alias = %v, want ErrSourceImmutable", err)
	}

	people, err := f.mgr.ReadPeople(f.projectID)
	if err != nil {
		t.Fatalf("ReadPeople: %v", err)
	}
	withDupCase := workspace.PeopleFile{
		People: append(slices.Clone(people.People), workspace.Person{
			ID:   "P_CHEN",
			Name: "陈副总",
			Org:  "砚湖水库管理处",
			Role: workspace.PersonRoleClientDecision,
		}),
	}
	if _, err := g.Write(ctx, WriteRequest{
		RelPath: "projects/CT-26114/people.json",
		Content: guardTestMustMarshal(t, withDupCase),
	}); !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("Write people.json with case-colliding IDs = %v, want ErrValidationFailed", err)
	}

	if err := f.mgr.SavePeople(f.projectID, withDupCase); err != nil {
		t.Fatalf("seed case-colliding people via Manager: %v", err)
	}
	if _, err := g.Write(ctx, WriteRequest{
		RelPath: "projects/CT-26114/deliverables/P_CHEN/Brief.md",
		Content: "# 碰撞目录交付件\n",
	}); !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("Write to case-colliding person bucket P_CHEN = %v, want ErrValidationFailed", err)
	}
}

func TestJSONMutationResultStatsMatchPersistedBytes(t *testing.T) {
	f := guardTestSetup(t)
	g := guardTestNewGuard(t, f, nil)
	ctx := context.Background()

	proj, err := f.mgr.ReadProject(f.projectID)
	if err != nil {
		t.Fatalf("ReadProject: %v", err)
	}
	proj.Stage = "商务确认"
	res, err := g.Write(ctx, WriteRequest{
		RelPath: "projects/CT-26114/project.json",
		Content: guardTestMustMarshal(t, proj),
	})
	if err != nil {
		t.Fatalf("Write project.json: %v", err)
	}

	onDisk := guardTestReadAbs(t, f.mgr, "projects/CT-26114/project.json")
	if res.BytesWritten != len(onDisk) || res.TotalLines != countTextLines(onDisk) {
		t.Fatalf("JSON stats mismatch: got (%d bytes, %d lines), disk has (%d bytes, %d lines)",
			res.BytesWritten, res.TotalLines, len(onDisk), countTextLines(onDisk))
	}
}
