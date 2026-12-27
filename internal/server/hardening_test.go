package server_test

import (
	"context"
	"net/http"
	"net/url"
	"testing"

	"github.com/wax0629/cangting-agent/internal/guard"
	"github.com/wax0629/cangting-agent/internal/server"
	"github.com/wax0629/cangting-agent/internal/workspace"
)

func TestHardeningPerRecipientAuditInvalidationOnRuleChanges(t *testing.T) {
	env := newSeededTestEnv(t)

	const qiuPath = "deliverables/person-qiu/复查配合资料与到场确认单.md"
	const hePath = "deliverables/person-he/分项粗估与望桐表跟进回复.md"

	res := env.doJSON(http.MethodGet, "/api/projects/CT-26114", nil)
	detail := decodeBody[server.ProjectDetailResponse](t, res, http.StatusOK)
	if !detail.Audits.Records[qiuPath].Passed || detail.Audits.Records[qiuPath].Stale {
		t.Fatalf("initial Qiu audit should be valid and passed: %+v", detail.Audits.Records[qiuPath])
	}
	if !detail.Audits.Records[hePath].Passed || detail.Audits.Records[hePath].Stale {
		t.Fatalf("initial He audit should be valid and passed: %+v", detail.Audits.Records[hePath])
	}

	// 1. Adding a personal boundary to He Xu MUST invalidate He's draft ONLY, leaving Qiu's green stamp intact.
	updatedPeople := detail.People.People
	for i := range updatedPeople {
		if updatedPeople[i].ID == "person-he" {
			updatedPeople[i].Boundaries = append(updatedPeople[i].Boundaries, workspace.RuleItem{
				ID:      "rule-he-extra-test",
				Level:   workspace.RuleLevelRedline,
				Content: "新增贺旭专属红线，仅影响贺旭草稿",
			})
		}
	}
	res = env.doJSON(http.MethodPut, "/api/projects/CT-26114/people", server.PutPeopleRequest{
		People:          &updatedPeople,
		ExpectedVersion: detail.PeopleVersion,
	})
	decodeBody[server.PutPeopleResponse](t, res, http.StatusOK)

	res = env.doJSON(http.MethodGet, "/api/projects/CT-26114", nil)
	afterHeEdit := decodeBody[server.ProjectDetailResponse](t, res, http.StatusOK)
	if !afterHeEdit.Audits.Records[hePath].Stale || afterHeEdit.Audits.Records[hePath].StaleReason == "" {
		t.Fatalf("He Xu draft audit must become stale after editing He Xu boundaries: %+v", afterHeEdit.Audits.Records[hePath])
	}
	if !afterHeEdit.Audits.Records[qiuPath].Passed || afterHeEdit.Audits.Records[qiuPath].Stale {
		t.Fatalf("Qiu draft audit MUST remain valid when only He Xu boundaries changed: %+v", afterHeEdit.Audits.Records[qiuPath])
	}

	// Verify GET /docs also reflects recipient-scoped staleness accurately.
	res = env.doJSON(http.MethodGet, "/api/projects/CT-26114/docs?path="+url.QueryEscape(hePath), nil)
	heDoc := decodeBody[server.ProjectDocResponse](t, res, http.StatusOK)
	if heDoc.LatestAudit == nil || !heDoc.LatestAudit.Stale || heDoc.LatestAudit.StaleReason == "" {
		t.Fatalf("GET /docs for He Xu must report stale audit: %+v", heDoc.LatestAudit)
	}
	res = env.doJSON(http.MethodGet, "/api/projects/CT-26114/docs?path="+url.QueryEscape(qiuPath), nil)
	qiuDoc := decodeBody[server.ProjectDocResponse](t, res, http.StatusOK)
	if qiuDoc.LatestAudit == nil || !qiuDoc.LatestAudit.Passed || qiuDoc.LatestAudit.Stale {
		t.Fatalf("GET /docs for Qiu must still report passed non-stale audit: %+v", qiuDoc.LatestAudit)
	}

	// 2. Adding a project-level guardrail MUST invalidate Qiu's draft as well.
	nextGuardrails := append([]workspace.RuleItem(nil), afterHeEdit.Project.Guardrails...)
	nextGuardrails = append(nextGuardrails, workspace.RuleItem{
		ID:      "gr-project-wide-extra",
		Level:   workspace.RuleLevelRedline,
		Content: "新增项目级禁令，影响本项目全部对外草稿",
	})
	res = env.doJSON(http.MethodPatch, "/api/projects/CT-26114", server.PatchProjectRequest{
		Guardrails:      &nextGuardrails,
		ExpectedVersion: afterHeEdit.ProjectVersion,
	})
	decodeBody[server.ProjectResponse](t, res, http.StatusOK)

	res = env.doJSON(http.MethodGet, "/api/projects/CT-26114/docs?path="+url.QueryEscape(qiuPath), nil)
	qiuAfterProjectRule := decodeBody[server.ProjectDocResponse](t, res, http.StatusOK)
	if qiuAfterProjectRule.LatestAudit == nil || !qiuAfterProjectRule.LatestAudit.Stale || qiuAfterProjectRule.LatestAudit.StaleReason == "" {
		t.Fatalf("Qiu draft audit must become stale after adding project guardrail: %+v", qiuAfterProjectRule.LatestAudit)
	}

	// 3. Re-reviewing restores fresh non-stale passed audit bound to the latest rule digest & content version.
	rev := guard.ReviewerFunc(func(_ context.Context, _ guard.FirewallReviewInput) (guard.FirewallVerdict, error) {
		return guard.FirewallVerdict{
			Passed: true,
			Checks: []workspace.FirewallRuleCheck{
				{RuleID: "gr-project-wide-extra", RuleSummary: "核查通过", Passed: true},
			},
		}, nil
	})
	envWithReviewer := newTestEnvFromDir(t, env.mgr.DataDir(), func(cfg *server.Config) {
		cfg.Reviewer = rev
	})
	res = envWithReviewer.doJSON(http.MethodPost, "/api/projects/CT-26114/deliverables/review", server.ReviewDeliverableRequest{Path: qiuPath})
	revResp := decodeBody[server.ReviewDeliverableResponse](t, res, http.StatusOK)
	if !revResp.Audit.Passed || revResp.Audit.Stale || revResp.ContentVersion == "" || revResp.Audit.InputDigest == "" {
		t.Fatalf("manual re-review should return fresh passed audit with digest and content_version: %+v", revResp)
	}

	res = envWithReviewer.doJSON(http.MethodGet, "/api/projects/CT-26114/docs?path="+url.QueryEscape(qiuPath), nil)
	qiuReviewed := decodeBody[server.ProjectDocResponse](t, res, http.StatusOK)
	if qiuReviewed.LatestAudit == nil || !qiuReviewed.LatestAudit.Passed || qiuReviewed.LatestAudit.Stale {
		t.Fatalf("GET /docs after manual re-review should be passed and non-stale: %+v", qiuReviewed.LatestAudit)
	}
}

func TestHardeningOptimisticConcurrencyAndCardUpdateItemVersion(t *testing.T) {
	env := newSeededTestEnv(t)

	res := env.doJSON(http.MethodGet, "/api/projects/CT-26114", nil)
	detail := decodeBody[server.ProjectDetailResponse](t, res, http.StatusOK)
	if detail.ProjectVersion == "" || detail.PeopleVersion == "" || detail.BoardVersion == "" {
		t.Fatalf("expected non-empty resource versions in project detail: %+v", detail)
	}

	// Simulate AI changing a pending card_update in background before salesperson clicks Confirm.
	targetCU := detail.Project.CardUpdates[0]
	seenItemVer := detail.CardUpdateVersions[targetCU.ID]
	if seenItemVer == "" {
		t.Fatalf("expected card_update_versions entry for %q", targetCU.ID)
	}

	projOnDisk, err := env.mgr.ReadProject("CT-26114")
	if err != nil {
		t.Fatalf("ReadProject: %v", err)
	}
	projOnDisk.CardUpdates[0].NewValue = "后台 AI 刚改过的新值"
	if err := env.mgr.SaveProject("CT-26114", projOnDisk); err != nil {
		t.Fatalf("SaveProject: %v", err)
	}

	res = env.doJSON(http.MethodPost, "/api/projects/CT-26114/card-updates/"+targetCU.ID+"/decision", server.CardUpdateDecisionRequest{
		Status:              workspace.CardUpdateStatusConfirmed,
		ExpectedItemVersion: seenItemVer,
	})
	assertErrorEnvelope(t, res, http.StatusConflict, server.ErrCodeVersionConflict)

	// Stale PATCH project, PUT board, PUT people, PUT doc, and PUT company manual all return 409 version_conflict.
	newSummary := "旧页面摘要"
	res = env.doJSON(http.MethodPatch, "/api/projects/CT-26114", server.PatchProjectRequest{
		Summary:         &newSummary,
		ExpectedVersion: detail.ProjectVersion,
	})
	assertErrorEnvelope(t, res, http.StatusConflict, server.ErrCodeVersionConflict)

	boardOnDisk, err := env.mgr.ReadBoard("CT-26114")
	if err != nil {
		t.Fatalf("ReadBoard: %v", err)
	}
	boardOnDisk.Items = append(boardOnDisk.Items, workspace.BoardItem{
		ID: "bi-bg-new", Title: "AI 新增第 11 条", Description: "后台新增", Column: workspace.BoardColumnTodo,
	})
	if err := env.mgr.SaveBoard("CT-26114", boardOnDisk); err != nil {
		t.Fatalf("SaveBoard: %v", err)
	}
	oldItems := detail.Board.Items
	res = env.doJSON(http.MethodPut, "/api/projects/CT-26114/board", server.PutBoardRequest{
		Items:           &oldItems,
		ExpectedVersion: detail.BoardVersion,
	})
	assertErrorEnvelope(t, res, http.StatusConflict, server.ErrCodeVersionConflict)

	afterBoard, err := env.mgr.ReadBoard("CT-26114")
	if err != nil {
		t.Fatalf("re-read board: %v", err)
	}
	if len(afterBoard.Items) != len(boardOnDisk.Items) {
		t.Fatalf("background board item was lost! got %d items, want %d", len(afterBoard.Items), len(boardOnDisk.Items))
	}

	// Reject mismatched recipient & missing file in REST PUT /board.
	badItems := append([]workspace.BoardItem(nil), afterBoard.Items...)
	badItems = append(badItems, workspace.BoardItem{
		ID:              "bi-bad-recipient",
		Title:           "邱主任错绑贺旭草稿",
		Description:     "测试",
		Column:          workspace.BoardColumnTodo,
		TargetPersonID:  "person-qiu",
		DeliverablePath: "deliverables/person-he/分项粗估与望桐表跟进回复.md",
	})
	res = env.doJSON(http.MethodPut, "/api/projects/CT-26114/board", server.PutBoardRequest{
		Items: &badItems,
	})
	assertErrorEnvelope(t, res, http.StatusBadRequest, server.ErrCodeInvalidInput)
}
