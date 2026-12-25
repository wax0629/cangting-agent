package seed

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wax0629/cangting-agent/internal/workspace"
)

const ct26110ProjectID = "CT-26110"

func ct26110LoadBundle(t *testing.T) (string, workspace.ProjectBundle, map[string]string) {
	t.Helper()

	dataDir := t.TempDir()
	initialized, err := EnsureInitialized(dataDir)
	if err != nil {
		t.Fatalf("EnsureInitialized failed: %v", err)
	}
	if !initialized {
		t.Fatal("EnsureInitialized should report initialized=true on empty dir")
	}

	mgr, err := workspace.New(dataDir)
	if err != nil {
		t.Fatalf("workspace.New failed: %v", err)
	}

	bundle, err := mgr.GetProjectBundle(ct26110ProjectID)
	if err != nil {
		t.Fatalf("GetProjectBundle(%s) failed: %v", ct26110ProjectID, err)
	}

	sources := make(map[string]string, len(bundle.Sources))
	for _, entry := range bundle.Sources {
		content, readErr := mgr.ReadProjectMarkdown(ct26110ProjectID, entry.RelPath)
		if readErr != nil {
			t.Fatalf("ReadProjectMarkdown(%s) failed: %v", entry.RelPath, readErr)
		}
		sources[entry.RelPath] = content
	}

	return dataDir, bundle, sources
}

func TestCT26110WorkspaceValidationAndSources(t *testing.T) {
	_, bundle, sources := ct26110LoadBundle(t)

	if err := workspace.ValidatePeople(bundle.People, sources); err != nil {
		t.Fatalf("ValidatePeople failed: %v", err)
	}
	if err := workspace.ValidateProject(bundle.Project, bundle.People, sources); err != nil {
		t.Fatalf("ValidateProject failed: %v", err)
	}
	if err := workspace.ValidateBoardForProject(ct26110ProjectID, bundle.Board, bundle.People, sources); err != nil {
		t.Fatalf("ValidateBoardForProject failed: %v", err)
	}

	wantSources := map[string][]string{
		"sources/2026-12-14_原项目卡.md":   {"CT-26110", "6.8 万元", "望桐、南渡两座桥", "S2 的彩页"},
		"sources/2026-12-18_现场录音转写.md": {"片段 1", "片段 2", "最终确认版二", "十七页，页码", "平面图它印出来反着的", "病害等级", "检测结论"},
		"sources/2026-12-18_销售随记.md":   {"11:58", "许工那个小表还没收到", "6万8算的两座", "问闫姐"},
		"sources/2026-12-18_微信-贺旭.md":  {"望桐桥巡查影像索引.xlsx", "P07", "公司名先别放", "抬头开沅砺", "晚上回你"},
	}
	for relPath, mustContain := range wantSources {
		content, ok := sources[relPath]
		if !ok {
			t.Fatalf("missing required source file %q", relPath)
		}
		for _, needle := range mustContain {
			if !strings.Contains(content, needle) {
				t.Errorf("source %q missing expected content %q", relPath, needle)
			}
		}
	}

	for _, needle := range []string{"1号", "2号", "3号", "4号", "最终确认版二", "P07", "上八下七印反", "resolved", "能按你这个目录点回那个视频第几分钟几秒"} {
		if !strings.Contains(bundle.AgentMD, needle) {
			t.Errorf("AGENT.md missing expected reconciliation detail %q", needle)
		}
	}
}

func TestCT26110ProjectWorkstreamsAndPeople(t *testing.T) {
	_, bundle, _ := ct26110LoadBundle(t)

	if bundle.Project.ID != ct26110ProjectID {
		t.Fatalf("unexpected project id %q", bundle.Project.ID)
	}
	if bundle.Project.ClientOrg != "澄浦市桥梁养护中心" || bundle.Project.PartnerOrg != "沅砺工程服务有限公司" {
		t.Fatalf("unexpected orgs: client=%q partner=%q", bundle.Project.ClientOrg, bundle.Project.PartnerOrg)
	}

	wsByID := make(map[string]workspace.Workstream, len(bundle.Project.Workstreams))
	for _, ws := range bundle.Project.Workstreams {
		wsByID[ws.ID] = ws
	}
	wantWS := map[string]workspace.WorkstreamStatus{
		"ws-wangtong-inspection": workspace.WorkstreamStatusActive,
		"ws-yuanli-s2-purchase":  workspace.WorkstreamStatusOptional,
		"ws-nandu-inspection":    workspace.WorkstreamStatusOnHold,
	}
	for id, wantStatus := range wantWS {
		ws, ok := wsByID[id]
		if !ok {
			t.Fatalf("missing workstream %q", id)
		}
		if ws.Status != wantStatus {
			t.Errorf("workstream %q status = %q, want %q", id, ws.Status, wantStatus)
		}
	}

	peopleByID := make(map[string]workspace.Person, len(bundle.People.People))
	for _, p := range bundle.People.People {
		peopleByID[p.ID] = p
	}
	wantRoles := map[string]workspace.PersonRole{
		"person-yuan": workspace.PersonRoleClientDecision,
		"person-xu":   workspace.PersonRoleClientTech,
		"person-he":   workspace.PersonRoleChannelPartner,
		"person-yan":  workspace.PersonRoleInternalTeam,
	}
	for id, wantRole := range wantRoles {
		p, ok := peopleByID[id]
		if !ok {
			t.Fatalf("missing person %q", id)
		}
		if p.Role != wantRole {
			t.Errorf("person %q role = %q, want %q", id, p.Role, wantRole)
		}
	}

	hasBudgetUpdate := false
	for _, cu := range bundle.Project.CardUpdates {
		if strings.Contains(cu.OldValue, "6.8") && strings.Contains(cu.NewValue, "闫姐") {
			hasBudgetUpdate = true
		}
	}
	if !hasBudgetUpdate {
		t.Error("expected card_update explaining 6.8万 two-bridge estimate invalidation and recalculation via 闫姐")
	}
}

func TestCT26110BoardStateAndTimelineResolution(t *testing.T) {
	_, bundle, _ := ct26110LoadBundle(t)

	itemsByID := make(map[string]workspace.BoardItem, len(bundle.Board.Items))
	for _, item := range bundle.Board.Items {
		itemsByID[item.ID] = item
	}

	wantColumns := map[string]workspace.BoardColumn{
		"bi-recalc-single-bridge-price": workspace.BoardColumnBlocked,
		"bi-s2-accessories-confirm":     workspace.BoardColumnBlocked,
		"bi-verify-drawing-p17":         workspace.BoardColumnBlocked,
		"bi-verify-video-jump":          workspace.BoardColumnBlocked,
		"bi-send-p07-sample":            workspace.BoardColumnTodo,
		"bi-send-s2-quote":              workspace.BoardColumnTodo,
		"bi-resolved-xu-table":          workspace.BoardColumnResolved,
	}
	for id, wantCol := range wantColumns {
		item, ok := itemsByID[id]
		if !ok {
			t.Fatalf("missing board item %q", id)
		}
		if item.Column != wantCol {
			t.Errorf("board item %q column = %q, want %q", id, item.Column, wantCol)
		}
	}

	wantDeadlines := map[string]string{
		"bi-recalc-single-bridge-price": "",
		"bi-s2-accessories-confirm":     "2026-12-18 晚",
		"bi-verify-drawing-p17":         "",
		"bi-verify-video-jump":          "",
		"bi-send-p07-sample":            "2026-12-21 17:00",
		"bi-send-s2-quote":              "",
		"bi-resolved-xu-table":          "",
	}
	for id, wantDDL := range wantDeadlines {
		if got := itemsByID[id].Deadline; got != wantDDL {
			t.Errorf("board item %q deadline = %q, want %q", id, got, wantDDL)
		}
	}

	videoJump := itemsByID["bi-verify-video-jump"]
	if len(videoJump.RaisedEvidence) < 2 {
		t.Errorf("bi-verify-video-jump should cite both transcript and sales note evidence, got %d", len(videoJump.RaisedEvidence))
	}
	if !strings.Contains(videoJump.Description, "能按你这个目录点回那个视频第几分钟几秒") {
		t.Errorf("bi-verify-video-jump description should preserve verbatim client ask, got %q", videoJump.Description)
	}

	if got := itemsByID["bi-send-s2-quote"].DeliverablePath; got != "" {
		t.Errorf("bi-send-s2-quote must omit deliverable_path until accessories are confirmed, got %q", got)
	}

	xuTable := itemsByID["bi-resolved-xu-table"]
	if len(xuTable.RaisedEvidence) == 0 {
		t.Error("resolved xu table item must keep raised_evidence from sales note")
	}
	if len(xuTable.ResolvedEvidence) == 0 {
		t.Error("resolved xu table item must carry resolved_evidence from 贺旭 13:46 WeChat")
	}
	if !strings.Contains(xuTable.ResolutionNote, "望桐桥巡查影像索引.xlsx") {
		t.Errorf("resolved xu table resolution_note should cite 望桐桥巡查影像索引.xlsx, got %q", xuTable.ResolutionNote)
	}

	sampleTask := itemsByID["bi-send-p07-sample"]
	if sampleTask.DeliverablePath != "deliverables/person-yuan/望桐桥P07巡查影像索引-样例.md" {
		t.Errorf("unexpected sample deliverable_path %q", sampleTask.DeliverablePath)
	}
}

func TestCT26110DeliverablesRedlinesAndAudits(t *testing.T) {
	dataDir, bundle, _ := ct26110LoadBundle(t)
	mgr, err := workspace.New(dataDir)
	if err != nil {
		t.Fatalf("workspace.New failed: %v", err)
	}

	t.Run("P07 sample deliverable enforces white-label, scope redlines, and preserves jump ask", func(t *testing.T) {
		samplePath := "deliverables/person-yuan/望桐桥P07巡查影像索引-样例.md"
		content, err := mgr.ReadProjectMarkdown(ct26110ProjectID, samplePath)
		if err != nil {
			t.Fatalf("read sample deliverable: %v", err)
		}

		for _, required := range []string{
			"样例",
			"望桐桥",
			"P07",
			"桥名",
			"桥墩编号",
			"朝向",
			"拍摄时间",
			"原始文件名",
			"视频时间点",
			"现场备注",
			".mp4",
			"00:",
			"能按你这个目录点回那个视频第几分钟几秒",
			"技术评估",
		} {
			if !strings.Contains(content, required) {
				t.Errorf("P07 sample deliverable missing required element %q", required)
			}
		}

		for _, forbidden := range []string{
			"沧汀",
			"沧停",
			"病害等级",
			"病害",
			"检测结论",
			"评定结论",
			"汐眼",
			"S2",
			"报价",
			"价格",
			"6.8",
			"万元",
			"沅砺",
			"南渡",
			"拖动至对应分秒",
		} {
			if strings.Contains(content, forbidden) {
				t.Errorf("P07 sample deliverable must not contain forbidden term %q", forbidden)
			}
		}
	})

	t.Run("He Xu draft separates S2 quote for Yuanli and white-label sample", func(t *testing.T) {
		heDraft, err := mgr.ReadProjectMarkdown(ct26110ProjectID, "deliverables/person-he/贺旭配合跟进沟通草稿.md")
		if err != nil {
			t.Fatalf("read He Xu draft: %v", err)
		}
		for _, required := range []string{"样例", "隐去我方公司名", "沅砺工程服务有限公司", "汐眼 S2", "配件", "最终确认版二"} {
			if !strings.Contains(heDraft, required) {
				t.Errorf("He Xu draft missing %q", required)
			}
		}
	})

	t.Run("Yan Jie draft clarifies single-bridge recalculation and travel scope", func(t *testing.T) {
		yanDraft, err := mgr.ReadProjectMarkdown(ct26110ProjectID, "deliverables/person-yan/望桐桥单桥含差旅核价请教.md")
		if err != nil {
			t.Fatalf("read Yan Jie draft: %v", err)
		}
		for _, required := range []string{"6.8", "望桐桥", "南渡桥", "差旅", "沅砺工程服务有限公司"} {
			if !strings.Contains(yanDraft, required) {
				t.Errorf("Yan Jie draft missing %q", required)
			}
		}
	})

	t.Run("every deliverable audit enforces recipient isolation and 100% applicable redline coverage", func(t *testing.T) {
		peopleByID := make(map[string]workspace.Person, len(bundle.People.People))
		for _, p := range bundle.People.People {
			peopleByID[p.ID] = p
		}

		if len(bundle.Deliverables) != 3 {
			t.Fatalf("expected 3 deliverables, got %d", len(bundle.Deliverables))
		}
		for _, d := range bundle.Deliverables {
			rec, ok := bundle.Audits.Records[d.RelPath]
			if !ok {
				t.Fatalf("deliverable %q missing audit record in .audits.json", d.RelPath)
			}
			parts := strings.Split(d.RelPath, "/")
			if len(parts) != 3 || parts[0] != "deliverables" {
				t.Fatalf("unexpected deliverable path %q", d.RelPath)
			}
			bucket := parts[1]
			if rec.RecipientID != bucket {
				t.Errorf("audit record for %q has recipient_id=%q, want %q", d.RelPath, rec.RecipientID, bucket)
			}
			if !rec.Passed {
				t.Errorf("audit record for %q should have passed=true", d.RelPath)
			}

			allowedRules := make(map[string]workspace.RuleItem)
			requiredRedlines := make(map[string]bool)
			for _, r := range bundle.Project.Guardrails {
				allowedRules[r.ID] = r
				if r.Level == workspace.RuleLevelRedline {
					requiredRedlines[r.ID] = true
				}
			}
			if bucket != workspace.DeliverableSharedBucket {
				recipient, exists := peopleByID[bucket]
				if !exists {
					t.Fatalf("deliverable %q references unknown person %q", d.RelPath, bucket)
				}
				for _, r := range recipient.Boundaries {
					allowedRules[r.ID] = r
					if r.Level == workspace.RuleLevelRedline {
						requiredRedlines[r.ID] = true
					}
				}
			}

			seenChecks := make(map[string]bool, len(rec.Checks))
			for _, check := range rec.Checks {
				if !check.Passed {
					t.Errorf("audit check %q on %q should pass", check.RuleID, d.RelPath)
				}
				if seenChecks[check.RuleID] {
					t.Errorf("audit on %q contains duplicate check for rule_id %q", d.RelPath, check.RuleID)
				}
				seenChecks[check.RuleID] = true
				if _, ok := allowedRules[check.RuleID]; !ok {
					t.Errorf("audit on %q references out-of-scope rule_id %q for recipient %q", d.RelPath, check.RuleID, bucket)
				}
			}
			for redlineID := range requiredRedlines {
				if !seenChecks[redlineID] {
					t.Errorf("audit on %q missing required redline check %q", d.RelPath, redlineID)
				}
			}
		}
	})

	t.Run("Reset restores tampered CT-26110 deliverables", func(t *testing.T) {
		sampleDiskPath := filepath.Join(dataDir, "projects", ct26110ProjectID, "deliverables", "person-yuan", "望桐桥P07巡查影像索引-样例.md")
		if err := os.WriteFile(sampleDiskPath, []byte("# 被篡改含沧汀与病害等级\n"), 0o644); err != nil {
			t.Fatalf("tamper sample file: %v", err)
		}
		if err := Reset(dataDir); err != nil {
			t.Fatalf("Reset failed: %v", err)
		}
		restored, err := os.ReadFile(sampleDiskPath)
		if err != nil {
			t.Fatalf("read restored sample: %v", err)
		}
		if strings.Contains(string(restored), "沧汀") || strings.Contains(string(restored), "病害等级") {
			t.Fatal("Reset failed to restore clean CT-26110 sample deliverable")
		}
	})
}
