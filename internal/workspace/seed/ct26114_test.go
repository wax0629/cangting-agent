package seed

import (
	"strings"
	"testing"

	"github.com/wax0629/cangting-agent/internal/workspace"
)

func ct26114LoadBundle(t *testing.T) (*workspace.Manager, workspace.ProjectBundle, map[string]string) {
	t.Helper()

	dataDir := t.TempDir()
	initialized, err := EnsureInitialized(dataDir)
	if err != nil {
		t.Fatalf("EnsureInitialized failed: %v", err)
	}
	if !initialized {
		t.Fatal("expected initial seed materialization to report initialized=true")
	}

	mgr, err := workspace.New(dataDir)
	if err != nil {
		t.Fatalf("workspace.New failed: %v", err)
	}

	bundle, err := mgr.GetProjectBundle("CT-26114")
	if err != nil {
		t.Fatalf("GetProjectBundle(CT-26114) failed: %v", err)
	}

	sources := make(map[string]string, len(bundle.Sources))
	for _, entry := range bundle.Sources {
		text, readErr := mgr.ReadProjectMarkdown("CT-26114", entry.RelPath)
		if readErr != nil {
			t.Fatalf("read source %q: %v", entry.RelPath, readErr)
		}
		sources[entry.RelPath] = text
	}

	return mgr, bundle, sources
}

func TestCT26114SeedContractAndSources(t *testing.T) {
	mgr, bundle, sources := ct26114LoadBundle(t)

	if err := workspace.ValidatePeople(bundle.People, sources); err != nil {
		t.Fatalf("ValidatePeople failed: %v", err)
	}
	if err := workspace.ValidateProject(bundle.Project, bundle.People, sources); err != nil {
		t.Fatalf("ValidateProject failed: %v", err)
	}
	if err := workspace.ValidateBoardForProject("CT-26114", bundle.Board, bundle.People, sources); err != nil {
		t.Fatalf("ValidateBoardForProject failed: %v", err)
	}

	wantSources := []string{
		"sources/2026-12-15_原项目卡.md",
		"sources/2026-12-22_1518_现场录音转写.md",
		"sources/2026-12-22_1639_销售随记.md",
		"sources/2026-12-22_1709_微信-邱主任.md",
		"sources/2026-12-22_1731_微信-贺旭.md",
	}
	if len(sources) != len(wantSources) {
		t.Fatalf("got %d source files, want %d", len(sources), len(wantSources))
	}
	for _, rel := range wantSources {
		if _, ok := sources[rel]; !ok {
			t.Errorf("missing expected source file %q", rel)
		}
	}

	if err := validateSeedRoot(mgr.DataDir()); err != nil {
		t.Fatalf("validateSeedRoot failed for materialized CT-26114: %v", err)
	}
	if err := validateSeedRoot(assetsRoot); err != nil {
		t.Fatalf("validateSeedRoot failed for on-disk assets: %v", err)
	}
}

func TestCT26114ProjectCardAndPeople(t *testing.T) {
	_, bundle, _ := ct26114LoadBundle(t)

	t.Run("workstreams split inspection active and clearing needs_eval", func(t *testing.T) {
		var hasActiveInspection, hasNeedsEvalClearing bool
		for _, ws := range bundle.Project.Workstreams {
			if strings.Contains(ws.Title, "接缝") && ws.Status == workspace.WorkstreamStatusActive {
				hasActiveInspection = true
			}
			if strings.Contains(ws.Title, "拦污栅") && ws.Status == workspace.WorkstreamStatusNeedsEval {
				hasNeedsEvalClearing = true
			}
		}
		if !hasActiveInspection {
			t.Fatal("missing active workstream for dam face joint comparison inspection")
		}
		if !hasNeedsEvalClearing {
			t.Fatal("missing needs_eval workstream for intake trash-rack debris clearing")
		}
	})

	t.Run("card updates capture 16w oral estimate and framework caveat", func(t *testing.T) {
		var foundBudgetUpdate bool
		for _, cu := range bundle.Project.CardUpdates {
			if strings.Contains(cu.NewValue, "16") && strings.Contains(cu.NewValue, "维修框架") {
				foundBudgetUpdate = true
				break
			}
		}
		if !foundBudgetUpdate {
			t.Fatal("expected card_updates to clarify 16w oral estimate and uncertain maintenance framework")
		}
	})

	t.Run("stakeholders cover client decision, tech, channel partner, and internal rnd", func(t *testing.T) {
		wantRoles := map[string]workspace.PersonRole{
			"person-qiu":      workspace.PersonRoleClientDecision,
			"person-lv":       workspace.PersonRoleClientTech,
			"person-he":       workspace.PersonRoleChannelPartner,
			"person-rnd-tool": workspace.PersonRoleInternalTeam,
		}
		gotRoles := make(map[string]workspace.PersonRole, len(bundle.People.People))
		for _, p := range bundle.People.People {
			gotRoles[p.ID] = p.Role
		}
		for id, wantRole := range wantRoles {
			if gotRoles[id] != wantRole {
				t.Errorf("person %q role = %q, want %q", id, gotRoles[id], wantRole)
			}
		}
	})
}

func TestCT26114BoardResolutionAndCrossProject(t *testing.T) {
	_, bundle, _ := ct26114LoadBundle(t)

	itemsByID := make(map[string]workspace.BoardItem, len(bundle.Board.Items))
	for _, item := range bundle.Board.Items {
		itemsByID[item.ID] = item
	}

	t.Run("thursday meeting doubt is resolved with note raised and 17:10 wechat resolved evidence", func(t *testing.T) {
		item, ok := itemsByID["bi-thursday-meeting-attendance"]
		if !ok {
			t.Fatal("missing board item bi-thursday-meeting-attendance")
		}
		if item.Column != workspace.BoardColumnResolved {
			t.Fatalf("bi-thursday-meeting-attendance column = %q, want %q", item.Column, workspace.BoardColumnResolved)
		}
		if len(item.RaisedEvidence) == 0 || item.RaisedEvidence[0].SourcePath != "sources/2026-12-22_1639_销售随记.md" {
			t.Fatalf("expected raised_evidence from sales note, got %+v", item.RaisedEvidence)
		}
		if len(item.ResolvedEvidence) == 0 || item.ResolvedEvidence[0].SourcePath != "sources/2026-12-22_1709_微信-邱主任.md" {
			t.Fatalf("expected resolved_evidence from Director Qiu 17:10 wechat, got %+v", item.ResolvedEvidence)
		}
	})

	t.Run("wangtong pier 7 pdf issue is flagged cross_project to CT-26110 untransferred", func(t *testing.T) {
		item, ok := itemsByID["bi-cross-wangtong-pier7"]
		if !ok {
			t.Fatal("missing board item bi-cross-wangtong-pier7")
		}
		if item.Column != workspace.BoardColumnTodo {
			t.Fatalf("bi-cross-wangtong-pier7 column = %q, want %q", item.Column, workspace.BoardColumnTodo)
		}
		if item.CrossProject == nil {
			t.Fatal("bi-cross-wangtong-pier7 must set cross_project")
		}
		if item.CrossProject.TargetProjectID != "CT-26110" {
			t.Fatalf("cross_project.target_project_id = %q, want CT-26110", item.CrossProject.TargetProjectID)
		}
		if item.CrossProject.Transferred {
			t.Fatal("cross_project.transferred must be false in initial seed state")
		}
	})

	t.Run("blocked column tracks missing depth/redacted photo and rnd tool evaluation", func(t *testing.T) {
		for _, id := range []string{"bi-intake-depth-and-photo", "bi-rnd-clearing-eval"} {
			item, ok := itemsByID[id]
			if !ok {
				t.Fatalf("missing blocked board item %q", id)
			}
			if item.Column != workspace.BoardColumnBlocked {
				t.Errorf("board item %q column = %q, want %q", id, item.Column, workspace.BoardColumnBlocked)
			}
		}
	})
}

func TestCT26114DeliverablesRedlinesAndAudits(t *testing.T) {
	mgr, bundle, _ := ct26114LoadBundle(t)

	qiuPath := "deliverables/person-qiu/复查配合资料与到场确认单.md"
	hePath := "deliverables/person-he/分项粗估与望桐表跟进回复.md"
	rndPath := "deliverables/person-rnd-tool/进水口清障工具工况评估请教.md"

	t.Run("Director Qiu checklist satisfies all outbound redlines", func(t *testing.T) {
		content, err := mgr.ReadProjectMarkdown("CT-26114", qiuPath)
		if err != nil {
			t.Fatalf("read %q: %v", qiuPath, err)
		}
		forbidden := []string{
			"16万",
			"十六万",
			"16",
			"十六",
			"价格",
			"报价",
			"预算",
			"维修框架",
			"框架",
			"按次结算",
			"公司介绍",
			"沧汀水下科技",
			"保证清干净",
			"清干净",
			"一定能清",
			"一次做完",
			"整套",
			"63",
			"六三",
			"值班电话",
			"望桐",
			"7号墩",
		}
		for _, term := range forbidden {
			if strings.Contains(content, term) {
				t.Errorf("%q violates redline by containing %q", qiuPath, term)
			}
		}
		for _, required := range []string{"接缝", "资料室", "拦污栅", "到场"} {
			if !strings.Contains(content, required) {
				t.Errorf("%q missing expected operational detail %q", qiuPath, required)
			}
		}
	})

	t.Run("He Xu reply splits estimate, leaves clearing blank, and separates bridge table", func(t *testing.T) {
		content, err := mgr.ReadProjectMarkdown("CT-26114", hePath)
		if err != nil {
			t.Fatalf("read %q: %v", hePath, err)
		}
		for _, term := range []string{"保证清干净", "尾号63", "尾号六三", "值班电话"} {
			if strings.Contains(content, term) {
				t.Errorf("%q violates redline by containing %q", hePath, term)
			}
		}
		for _, required := range []string{"分项", "暂空", "望桐", "PDF"} {
			if !strings.Contains(content, required) {
				t.Errorf("%q missing expected detail %q", hePath, required)
			}
		}
	})

	t.Run("internal R&D inquiry syncs real site conditions and rejects 16m misunderstanding", func(t *testing.T) {
		content, err := mgr.ReadProjectMarkdown("CT-26114", rndPath)
		if err != nil {
			t.Fatalf("read %q: %v", rndPath, err)
		}
		for _, required := range []string{"拦污栅", "矿泉水瓶", "实际水深", "去字"} {
			if !strings.Contains(content, required) {
				t.Errorf("%q missing expected detail %q", rndPath, required)
			}
		}
	})

	t.Run("audits file records passed firewall reviews for all deliverables", func(t *testing.T) {
		wantRecipients := map[string]string{
			qiuPath: "person-qiu",
			hePath:  "person-he",
			rndPath: "person-rnd-tool",
		}
		for relPath, wantRecipient := range wantRecipients {
			rec, ok := bundle.Audits.Records[relPath]
			if !ok {
				t.Fatalf(".audits.json missing record for %q", relPath)
			}
			if !rec.Passed {
				t.Errorf("audit record for %q must have passed=true", relPath)
			}
			if rec.RecipientID != wantRecipient {
				t.Errorf("audit record for %q recipient_id = %q, want %q", relPath, rec.RecipientID, wantRecipient)
			}
			if len(rec.Checks) == 0 {
				t.Errorf("audit record for %q must list individual rule checks", relPath)
			}
			for _, chk := range rec.Checks {
				if !chk.Passed {
					t.Errorf("audit check %q for %q must pass", chk.RuleID, relPath)
				}
			}
		}

		qiuChecks := make(map[string]bool)
		for _, chk := range bundle.Audits.Records[qiuPath].Checks {
			qiuChecks[chk.RuleID] = chk.Passed
		}
		for _, ruleID := range []string{
			"rule-qiu-no-16w-framework",
			"rule-qiu-no-company-intro",
			"rule-qiu-no-clean-promise",
			"rule-qiu-no-full-archive",
			"rule-qiu-no-duty-phone",
		} {
			if !qiuChecks[ruleID] {
				t.Errorf("Director Qiu audit missing passing check for redline %q", ruleID)
			}
		}
	})
}
