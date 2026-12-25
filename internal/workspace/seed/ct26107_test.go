package seed

import (
	"strings"
	"testing"

	"github.com/wax0629/cangting-agent/internal/workspace"
)

const ct26107ProjectID = "CT-26107"

func TestCT26107SeedAssetsContractAndScenarios(t *testing.T) {
	dataDir := t.TempDir()
	initialized, err := EnsureInitialized(dataDir)
	if err != nil {
		t.Fatalf("EnsureInitialized failed: %v", err)
	}
	if !initialized {
		t.Fatal("expected EnsureInitialized to report initialized=true")
	}

	mgr, err := workspace.New(dataDir)
	if err != nil {
		t.Fatalf("workspace.New failed: %v", err)
	}
	bundle, err := mgr.GetProjectBundle(ct26107ProjectID)
	if err != nil {
		t.Fatalf("GetProjectBundle(%s) failed: %v", ct26107ProjectID, err)
	}

	sourcesMap := make(map[string]string, len(bundle.Sources))
	for _, entry := range bundle.Sources {
		content, readErr := mgr.ReadProjectMarkdown(ct26107ProjectID, entry.RelPath)
		if readErr != nil {
			t.Fatalf("ReadProjectMarkdown(%s) failed: %v", entry.RelPath, readErr)
		}
		sourcesMap[entry.RelPath] = content
	}

	t.Run("workspace validators and complete source archive", func(t *testing.T) {
		wantSources := []string{
			"sources/2026-12-08_原项目卡.md",
			"sources/2026-12-16_现场录音转写.md",
			"sources/2026-12-16_1422_销售随记.md",
			"sources/2026-12-16_1516_微信-唐沐.md",
			"sources/2026-12-16_1524_微信-魏巍.md",
		}
		if len(bundle.Sources) != len(wantSources) {
			t.Fatalf("expected %d source files, got %d", len(wantSources), len(bundle.Sources))
		}
		for _, rel := range wantSources {
			if _, ok := sourcesMap[rel]; !ok {
				t.Errorf("missing expected source file %q", rel)
			}
		}

		if err := workspace.ValidatePeople(bundle.People, sourcesMap); err != nil {
			t.Errorf("ValidatePeople failed: %v", err)
		}
		if err := workspace.ValidateProject(bundle.Project, bundle.People, sourcesMap); err != nil {
			t.Errorf("ValidateProject failed: %v", err)
		}
		if err := workspace.ValidateBoardForProject(ct26107ProjectID, bundle.Board, bundle.People, sourcesMap); err != nil {
			t.Errorf("ValidateBoardForProject failed: %v", err)
		}
	})

	t.Run("anti single-source budget split, workstreams, and no stale conflict", func(t *testing.T) {
		if len(bundle.Project.Conflicts) != 0 {
			t.Errorf("expected no unresolved conflicts when loan timing is not a live disagreement, got %d", len(bundle.Project.Conflicts))
		}

		var hasUnit1Active, hasUnit2Optional bool
		for _, ws := range bundle.Project.Workstreams {
			if ws.Status == workspace.WorkstreamStatusActive && strings.Contains(ws.Title, "1 号机") && strings.Contains(ws.Title, "S2") {
				hasUnit1Active = true
			}
			if ws.Status == workspace.WorkstreamStatusOptional && strings.Contains(ws.Title, "2 号机") {
				hasUnit2Optional = true
			}
		}
		if !hasUnit1Active {
			t.Error("expected active workstream for unit 1 S2 main quote")
		}
		if !hasUnit2Optional {
			t.Error("expected optional workstream for unit 2")
		}

		var hasBudgetCardUpdate bool
		for _, cu := range bundle.Project.CardUpdates {
			if strings.Contains(cu.NewValue, "48 万") &&
				strings.Contains(cu.NewValue, "单一来源") &&
				strings.Contains(cu.NewValue, "相机") &&
				strings.Contains(cu.NewValue, "标定架") &&
				strings.Contains(cu.NewValue, "隔振台") {
				hasBudgetCardUpdate = true
				break
			}
		}
		if !hasBudgetCardUpdate {
			t.Error("expected card_updates to clarify 480k total lab budget and single-source risk")
		}

		var hasSingleSourceRedline, hasNoEncryptRedline bool
		for _, rule := range bundle.Project.Guardrails {
			if rule.Level == workspace.RuleLevelRedline && strings.Contains(rule.Content, "48 万") && strings.Contains(rule.Content, "单一来源") {
				hasSingleSourceRedline = true
			}
			if rule.Level == workspace.RuleLevelRedline && strings.Contains(rule.Content, "加密") {
				hasNoEncryptRedline = true
			}
		}
		if !hasSingleSourceRedline {
			t.Error("expected project redline prohibiting direct 480k quote")
		}
		if !hasNoEncryptRedline {
			t.Error("expected project redline prohibiting encrypted attachments")
		}
	})

	t.Run("watermark-free video, frame timestamp blocker, loan timeline, and resolved facts", func(t *testing.T) {
		var (
			hasTimestampBlocked   bool
			hasLoanFollowupTodo   bool
			hasPoolVideoResolved  bool
			hasInGroupResolved    bool
			hasCompetitorResolved bool
			hasROS2Resolved       bool
		)
		for _, item := range bundle.Board.Items {
			combined := item.Title + " " + item.Description + " " + item.ResolutionNote
			switch item.Column {
			case workspace.BoardColumnBlocked:
				if strings.Contains(combined, "两版固件") &&
					strings.Contains(combined, "历史展会原片") &&
					strings.Contains(combined, "逐帧时间戳") &&
					strings.Contains(combined, "设备采集时间") &&
					strings.Contains(combined, "电脑接收时间") {
					hasTimestampBlocked = true
				}
				if strings.Contains(item.Title, "拉林工进群") || strings.Contains(item.Title, "是否有无水印原片") {
					t.Errorf("resolved fact misclassified as blocked: %s (%s)", item.ID, item.Title)
				}
			case workspace.BoardColumnTodo:
				if strings.Contains(item.Title, "拉林工进群") || strings.Contains(item.Title, "拉入") {
					t.Errorf("already-in-group fact misclassified as todo: %s (%s)", item.ID, item.Title)
				}
				if item.ID == "bi-todo-schedule-loan" {
					hasLoanFollowupTodo = true
					if !strings.Contains(item.Deadline, "数据读通后") || !strings.Contains(item.Deadline, "12 月 28 日当周跟进") {
						t.Errorf("unexpected loan follow-up deadline: %q", item.Deadline)
					}
					if strings.Contains(item.Deadline, "当周前确认") {
						t.Errorf("loan follow-up deadline must not precede 12/28 week: %q", item.Deadline)
					}
				}
			case workspace.BoardColumnResolved:
				if strings.Contains(combined, "15:27") && strings.Contains(combined, "展会") && strings.Contains(combined, "原片") {
					hasPoolVideoResolved = true
				}
				if strings.Contains(combined, "小海豹头像") && strings.Contains(combined, "群") {
					hasInGroupResolved = true
				}
				if strings.Contains(combined, "隔壁学院") && strings.Contains(combined, "白色") {
					hasCompetitorResolved = true
				}
				if strings.Contains(combined, "ROS2") && strings.Contains(combined, "Python") {
					hasROS2Resolved = true
				}
			}
		}
		if !hasTimestampBlocked {
			t.Error("expected blocked board item for historical footage & two-firmware frame timestamp verification")
		}
		if !hasLoanFollowupTodo {
			t.Error("expected todo board item for post-validation loan follow-up")
		}
		if !hasPoolVideoResolved {
			t.Error("expected resolved board item recording Wei Wei 15:27 confirmation of exhibition pool video")
		}
		if !hasInGroupResolved {
			t.Error("expected resolved board item recording Lin Ke is already in the WeChat group")
		}
		if !hasCompetitorResolved {
			t.Error("expected resolved board item clarifying competitor white machine watermark")
		}
		if !hasROS2Resolved {
			t.Error("expected resolved board item clarifying ROS2 is not a hard blocker")
		}
	})

	t.Run("deliverables content, non-overclaiming boundaries, and firewall audit sign-offs", func(t *testing.T) {
		deliverableChecks := []struct {
			relPath        string
			recipientID    string
			mustContain    []string
			mustNotContain []string
		}{
			{
				relPath:     "deliverables/person-wei/技术背景同步与核查请求.md",
				recipientID: "person-wei",
				mustContain: []string{
					"惯导",
					"水听器",
					"逐帧时间同步对齐",
					"历史原片是否留存",
					"两版固件",
					"设备采集",
					"接收时间",
					"接口清单",
					"几行接口返回的数据样例",
					"20~30 秒",
					"无烧字水印",
				},
			},
			{
				relPath:     "deliverables/person-tang/技术跟进与样片接口回复.md",
				recipientID: "person-tang",
				mustContain: []string{
					"几行接口返回数据样例",
					"Python",
					"已有原片确认",
					"筛选条件待核",
					"20~30 秒",
					"池底走板",
					"无烧字水印",
					"微信压缩",
					"有人游泳",
					"接口清单",
				},
				mustNotContain: []string{
					"我已把你们",
					"目前研发正在",
					"同事正在按你的要求筛选",
					"保证清晰度可直接用于",
				},
			},
			{
				relPath:     "deliverables/person-zhou/拆分报价说明框架.md",
				recipientID: "person-zhou",
				mustContain: []string{
					"不按 48 万",
					"单一来源",
					"1 号机",
					"2 号机单机独立选配",
					"另行提交我司研发/技术团队评估",
					"非加密",
					"课题组群",
					"开票名目待核实",
					"工程团队统一排期确认",
				},
				mustNotContain: []string{
					"同步/扩展附件",
					"我已提交公司财务",
					"可按实验室借用/押金流程办理",
					"全力保障下月开题展示",
				},
			},
		}

		validRuleIDs := ct26107CollectRuleIDs(bundle.Project, bundle.People)
		if len(bundle.Deliverables) != len(deliverableChecks) {
			t.Fatalf("expected %d deliverables, got %d", len(deliverableChecks), len(bundle.Deliverables))
		}

		for _, tc := range deliverableChecks {
			content, readErr := mgr.ReadProjectMarkdown(ct26107ProjectID, tc.relPath)
			if readErr != nil {
				t.Fatalf("ReadProjectMarkdown(%s) failed: %v", tc.relPath, readErr)
			}
			for _, substr := range tc.mustContain {
				if !strings.Contains(content, substr) {
					t.Errorf("deliverable %q missing required content %q", tc.relPath, substr)
				}
			}
			for _, forbidden := range tc.mustNotContain {
				if strings.Contains(content, forbidden) {
					t.Errorf("deliverable %q must not contain unverified claim %q", tc.relPath, forbidden)
				}
			}

			rec, ok := bundle.Audits.Records[tc.relPath]
			if !ok {
				t.Errorf("missing firewall audit record for %q", tc.relPath)
				continue
			}
			if !rec.Passed {
				t.Errorf("expected passed=true audit record for %q", tc.relPath)
			}
			if rec.RecipientID != tc.recipientID {
				t.Errorf("audit record for %q has recipient_id %q, want %q", tc.relPath, rec.RecipientID, tc.recipientID)
			}
			if len(rec.Checks) == 0 {
				t.Errorf("audit record for %q must contain at least one rule check", tc.relPath)
			}
			for _, chk := range rec.Checks {
				if !chk.Passed {
					t.Errorf("audit check %q for %q should be passed=true", chk.RuleID, tc.relPath)
				}
				if !validRuleIDs[chk.RuleID] {
					t.Errorf("audit check rule_id %q for %q not found in project guardrails or people boundaries", chk.RuleID, tc.relPath)
				}
			}
		}
	})
}

func ct26107CollectRuleIDs(proj workspace.Project, people workspace.PeopleFile) map[string]bool {
	ids := make(map[string]bool, len(proj.Guardrails))
	for _, r := range proj.Guardrails {
		ids[r.ID] = true
	}
	for _, p := range people.People {
		for _, b := range p.Boundaries {
			ids[b.ID] = true
		}
	}
	return ids
}
