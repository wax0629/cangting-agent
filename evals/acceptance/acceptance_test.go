//go:build eval

package acceptance_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
)

func TestSeedAndReadOnlyEndpoints(t *testing.T) {
	h := startEvalHarness(t)

	var health healthResponse
	status, _, _ := h.doJSON(http.MethodGet, "/healthz", nil, &health)
	if status != http.StatusOK || health.Status != "ok" {
		t.Fatalf("GET /healthz = (%d, %+v), want (200, ok)", status, health)
	}

	var manual companyManualResponse
	status, _, _ = h.doJSON(http.MethodGet, "/api/company/manual", nil, &manual)
	if status != http.StatusOK {
		t.Fatalf("GET /api/company/manual status = %d, want 200", status)
	}
	if manual.Path != "company/product-manual.md" || strings.TrimSpace(manual.Content) == "" || manual.Version == "" {
		t.Fatalf("unexpected company manual response: %+v", manual)
	}
	if _, err := os.Stat(filepath.Join(h.dataDir, "company", "product-manual.md")); err != nil {
		t.Fatalf("expected seeded company/product-manual.md on disk: %v", err)
	}

	var list projectListResponse
	status, _, _ = h.doJSON(http.MethodGet, "/api/projects", nil, &list)
	if status != http.StatusOK {
		t.Fatalf("GET /api/projects status = %d, want 200", status)
	}
	gotIDs := make([]string, 0, len(list.Projects))
	for _, p := range list.Projects {
		gotIDs = append(gotIDs, p.ID)
	}
	slices.Sort(gotIDs)
	wantIDs := []string{"CT-26107", "CT-26110", "CT-26114"}
	if !slices.Equal(gotIDs, wantIDs) {
		t.Fatalf("seeded project IDs = %v, want %v", gotIDs, wantIDs)
	}

	for _, id := range wantIDs {
		var detail projectDetailResponse
		status, _, raw := h.doJSON(http.MethodGet, "/api/projects/"+id, nil, &detail)
		if status != http.StatusOK {
			t.Fatalf("GET /api/projects/%s status = %d, want 200; body=%s", id, status, string(raw))
		}
		assertProjectDetailNonNullArrays(t, id, raw)
		if detail.Project.ID != id {
			t.Fatalf("GET /api/projects/%s returned project.id = %q", id, detail.Project.ID)
		}
		if len(detail.Sources) == 0 || len(detail.Deliverables) == 0 || len(detail.People.People) == 0 || len(detail.Board.Items) == 0 {
			t.Fatalf("project %s missing seeded assets: sources=%d deliverables=%d people=%d board=%d",
				id, len(detail.Sources), len(detail.Deliverables), len(detail.People.People), len(detail.Board.Items))
		}
		if detail.Session == nil {
			t.Fatalf("project %s returned nil session", id)
		}
		if detail.Session.ProjectID != id || detail.Session.Status != "idle" || detail.Session.ActiveModel != evalDefaultModelRef {
			t.Fatalf("project %s unexpected session: %+v", id, detail.Session)
		}
	}

	var models modelsResponse
	status, _, rawModels := h.doJSON(http.MethodGet, "/api/models", nil, &models)
	if status != http.StatusOK {
		t.Fatalf("GET /api/models status = %d, want 200", status)
	}
	if models.DefaultModel != evalDefaultModelRef || models.FirewallModel != evalFirewallModelRef {
		t.Fatalf("unexpected model defaults: default=%q firewall=%q", models.DefaultModel, models.FirewallModel)
	}
	if len(models.Models) < 2 {
		t.Fatalf("expected at least 2 deepseek models, got %+v", models.Models)
	}
	rawModelsLower := strings.ToLower(string(rawModels))
	for _, forbidden := range []string{evalOfflineAPIKey, "api_key", "bearer", strings.ToLower(h.mockLLM.URL())} {
		if strings.Contains(rawModelsLower, forbidden) {
			t.Fatalf("GET /api/models leaked sensitive data %q in payload: %s", forbidden, string(rawModels))
		}
	}

	var notFoundErr apiErrorEnvelope
	status, headers, rawErr := h.doJSON(http.MethodGet, "/api/unknown", nil, &notFoundErr)
	if status != http.StatusNotFound {
		t.Fatalf("GET /api/unknown status = %d, want 404; body=%s", status, string(rawErr))
	}
	if ct := headers.Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Fatalf("GET /api/unknown Content-Type = %q, want application/json", ct)
	}
	if notFoundErr.Error.Code != "not_found" || strings.TrimSpace(notFoundErr.Error.Message) == "" {
		t.Fatalf("GET /api/unknown error envelope = %+v, want code=not_found", notFoundErr)
	}

	rootStatus, rootHeaders, rootBody := h.doRaw(http.MethodGet, "/", nil, "")
	deepStatus, deepHeaders, deepBody := h.doRaw(http.MethodGet, "/projects/CT-26114", nil, "")
	if evalBinHasEmbedWeb {
		for _, tc := range []struct {
			route   string
			status  int
			headers http.Header
			body    []byte
		}{
			{"/", rootStatus, rootHeaders, rootBody},
			{"/projects/CT-26114", deepStatus, deepHeaders, deepBody},
		} {
			if tc.status != http.StatusOK {
				t.Fatalf("GET %s status = %d, want 200 for -tags embedweb binary (body=%q)", tc.route, tc.status, string(tc.body))
			}
			if ct := tc.headers.Get("Content-Type"); !strings.Contains(strings.ToLower(ct), "text/html") {
				t.Fatalf("GET %s Content-Type = %q, want text/html", tc.route, ct)
			}
			bodyLower := strings.ToLower(string(tc.body))
			if !strings.Contains(bodyLower, "<html") && !strings.Contains(bodyLower, "<!doctype html") {
				t.Fatalf("GET %s did not return HTML body: %q", tc.route, string(tc.body))
			}
		}
	} else {
		// API-only binary (built without -tags embedweb) routes frontend paths to handleSPA text/plain 404 guidance.
		for _, tc := range []struct {
			route   string
			status  int
			headers http.Header
			body    []byte
		}{
			{"/", rootStatus, rootHeaders, rootBody},
			{"/projects/CT-26114", deepStatus, deepHeaders, deepBody},
		} {
			if tc.status != http.StatusNotFound {
				t.Fatalf("GET %s status = %d, want 404 when built without -tags embedweb", tc.route, tc.status)
			}
			if ct := tc.headers.Get("Content-Type"); !strings.HasPrefix(ct, "text/plain") {
				t.Fatalf("GET %s Content-Type = %q, want text/plain fallback", tc.route, ct)
			}
			if !strings.Contains(string(tc.body), "embedweb") {
				t.Fatalf("GET %s fallback body = %q, expected embedweb guidance", tc.route, string(tc.body))
			}
		}
	}
}

func TestHumanCRUDAndCitationProtection(t *testing.T) {
	h := startEvalHarness(t)

	const (
		projectID          = "CT-26114"
		targetProjectID    = "CT-26110"
		unreferencedSource = "sources/new-note.md"
		citedSource        = "sources/2026-12-22_1518_现场录音转写.md"
		deliverablePath    = "deliverables/person-qiu/复查配合资料与到场确认单.md"
		boardResolveItemID = "bi-send-qiu-checklist"
		transferItemID     = "bi-cross-wangtong-pier7"
	)

	var origManual companyManualResponse
	status, _, _ := h.doJSON(http.MethodGet, "/api/company/manual", nil, &origManual)
	if status != http.StatusOK {
		t.Fatalf("GET /api/company/manual status = %d", status)
	}
	updatedManualText := origManual.Content + "\n## 离线黑盒测试补充条款\n- 人工可在工作台直接修订产品手册。\n"
	var savedManual companyManualResponse
	status, _, raw := h.doJSON(http.MethodPut, "/api/company/manual", map[string]any{"content": updatedManualText}, &savedManual)
	if status != http.StatusOK || savedManual.Content != updatedManualText || savedManual.Version == origManual.Version {
		t.Fatalf("PUT /api/company/manual = (%d, %+v); raw=%s", status, savedManual, string(raw))
	}
	var rereadManual companyManualResponse
	status, _, raw = h.doJSON(http.MethodGet, "/api/company/manual", nil, &rereadManual)
	if status != http.StatusOK || rereadManual.Content != updatedManualText || rereadManual.Version != savedManual.Version {
		t.Fatalf("GET /api/company/manual after PUT = (%d, %+v), want persisted manual; raw=%s", status, rereadManual, string(raw))
	}

	noteBody := "# 补充拜访随记\n\n未被引用的测试笔记，支持人工自由增删改。\n"
	var putNoteResp projectDocResponse
	status, _, raw = h.doJSON(http.MethodPut, "/api/projects/"+projectID+"/docs", map[string]any{
		"path":    unreferencedSource,
		"content": noteBody,
	}, &putNoteResp)
	if status != http.StatusOK || putNoteResp.Content != noteBody {
		t.Fatalf("PUT new source = (%d, %+v); raw=%s", status, putNoteResp, string(raw))
	}
	var rereadNote projectDocResponse
	status, _, raw = h.doJSON(http.MethodGet, "/api/projects/"+projectID+"/docs?path="+url.QueryEscape(unreferencedSource), nil, &rereadNote)
	if status != http.StatusOK || rereadNote.Content != noteBody {
		t.Fatalf("GET new source after PUT = (%d, %+v), want persisted body; raw=%s", status, rereadNote, string(raw))
	}

	var delNoteResp deleteDocResponse
	status, _, raw = h.doJSON(http.MethodDelete, "/api/projects/"+projectID+"/docs?path="+url.QueryEscape(unreferencedSource), nil, &delNoteResp)
	if status != http.StatusOK || !delNoteResp.Deleted {
		t.Fatalf("DELETE unreferenced source = (%d, %+v); raw=%s", status, delNoteResp, string(raw))
	}
	var deletedNoteErr apiErrorEnvelope
	status, _, raw = h.doJSON(http.MethodGet, "/api/projects/"+projectID+"/docs?path="+url.QueryEscape(unreferencedSource), nil, &deletedNoteErr)
	if status != http.StatusNotFound || deletedNoteErr.Error.Code != "not_found" {
		t.Fatalf("GET deleted source = (%d, %+v), want (404, not_found); raw=%s", status, deletedNoteErr, string(raw))
	}

	var origCited projectDocResponse
	status, _, _ = h.doJSON(http.MethodGet, "/api/projects/"+projectID+"/docs?path="+url.QueryEscape(citedSource), nil, &origCited)
	if status != http.StatusOK {
		t.Fatalf("GET cited source status = %d", status)
	}

	var brokenErr apiErrorEnvelope
	status, _, raw = h.doJSON(http.MethodDelete, "/api/projects/"+projectID+"/docs?path="+url.QueryEscape(citedSource), nil, &brokenErr)
	if status != http.StatusConflict || brokenErr.Error.Code != "evidence_broken" {
		t.Fatalf("DELETE cited source = (%d, %+v), want (409, evidence_broken); raw=%s", status, brokenErr, string(raw))
	}

	brokenErr = apiErrorEnvelope{}
	status, _, raw = h.doJSON(http.MethodPut, "/api/projects/"+projectID+"/docs", map[string]any{
		"path":    citedSource,
		"content": "# 篡改后的录音转写\n\n原有证据原话已被清空。\n",
	}, &brokenErr)
	if status != http.StatusConflict || brokenErr.Error.Code != "evidence_broken" {
		t.Fatalf("PUT tampering cited source = (%d, %+v), want (409, evidence_broken); raw=%s", status, brokenErr, string(raw))
	}

	var afterCited projectDocResponse
	status, _, _ = h.doJSON(http.MethodGet, "/api/projects/"+projectID+"/docs?path="+url.QueryEscape(citedSource), nil, &afterCited)
	if status != http.StatusOK || afterCited.Content != origCited.Content {
		t.Fatalf("cited source changed after rejected edit/delete: status=%d equal=%v", status, afterCited.Content == origCited.Content)
	}

	var detail projectDetailResponse
	status, _, _ = h.doJSON(http.MethodGet, "/api/projects/"+projectID, nil, &detail)
	if status != http.StatusOK {
		t.Fatalf("GET /api/projects/%s status = %d", projectID, status)
	}

	var decisionResp struct {
		Project projectDTO `json:"project"`
	}
	status, _, raw = h.doJSON(http.MethodPost, "/api/projects/"+projectID+"/card-updates/cu-budget-framework/decision", map[string]any{
		"status": "confirmed",
	}, &decisionResp)
	if status != http.StatusOK {
		t.Fatalf("POST card-updates confirmed status = %d; raw=%s", status, string(raw))
	}
	status, _, raw = h.doJSON(http.MethodPost, "/api/projects/"+projectID+"/card-updates/cu-scope-split/decision", map[string]any{
		"status": "dismissed",
	}, &decisionResp)
	if status != http.StatusOK {
		t.Fatalf("POST card-updates dismissed status = %d; raw=%s", status, string(raw))
	}
	if card, ok := findCardUpdate(decisionResp.Project.CardUpdates, "cu-budget-framework"); !ok || card.Status != "confirmed" {
		t.Fatalf("expected cu-budget-framework confirmed, got %+v", card)
	}
	if card, ok := findCardUpdate(decisionResp.Project.CardUpdates, "cu-scope-split"); !ok || card.Status != "dismissed" {
		t.Fatalf("expected cu-scope-split dismissed, got %+v", card)
	}

	foundResolve := false
	for i := range detail.Board.Items {
		if detail.Board.Items[i].ID == boardResolveItemID {
			detail.Board.Items[i].Column = "resolved"
			detail.Board.Items[i].ResolvedByUser = false
			foundResolve = true
			break
		}
	}
	if !foundResolve {
		t.Fatalf("board item %q not found in %s", boardResolveItemID, projectID)
	}

	var savedBoard boardFileDTO
	status, _, raw = h.doJSON(http.MethodPut, "/api/projects/"+projectID+"/board", map[string]any{"items": detail.Board.Items}, &savedBoard)
	if status != http.StatusOK {
		t.Fatalf("PUT board status = %d; raw=%s", status, string(raw))
	}

	var rereadDetail projectDetailResponse
	status, _, _ = h.doJSON(http.MethodGet, "/api/projects/"+projectID, nil, &rereadDetail)
	if status != http.StatusOK {
		t.Fatalf("GET /api/projects/%s after board update status = %d", projectID, status)
	}
	item, ok := findBoardItem(rereadDetail.Board.Items, boardResolveItemID)
	if !ok || item.Column != "resolved" || !item.ResolvedByUser {
		t.Fatalf("board item %q after human resolve = %+v (found=%v), want column=resolved and resolved_by_user=true", boardResolveItemID, item, ok)
	}

	var targetBefore projectDetailResponse
	status, _, _ = h.doJSON(http.MethodGet, "/api/projects/"+targetProjectID, nil, &targetBefore)
	if status != http.StatusOK {
		t.Fatalf("GET /api/projects/%s status = %d", targetProjectID, status)
	}
	initialTargetCount := len(targetBefore.Board.Items)

	var firstTransfer transferBoardItemResponse
	status, _, raw = h.doJSON(http.MethodPost, "/api/projects/"+projectID+"/board/"+transferItemID+"/transfer", map[string]any{}, &firstTransfer)
	if status != http.StatusOK || firstTransfer.AlreadyApplied || firstTransfer.TargetItem == nil || firstTransfer.SourceItem.CrossProject == nil || !firstTransfer.SourceItem.CrossProject.Transferred {
		t.Fatalf("1st transfer = (%d, %+v); raw=%s", status, firstTransfer, string(raw))
	}

	var targetAfterFirst projectDetailResponse
	status, _, _ = h.doJSON(http.MethodGet, "/api/projects/"+targetProjectID, nil, &targetAfterFirst)
	if status != http.StatusOK || len(targetAfterFirst.Board.Items) != initialTargetCount+1 {
		t.Fatalf("target project board count after 1st transfer = %d, want %d", len(targetAfterFirst.Board.Items), initialTargetCount+1)
	}
	if _, found := findBoardItem(targetAfterFirst.Board.Items, firstTransfer.TargetItem.ID); !found {
		t.Fatalf("transferred item %q not found in %s board", firstTransfer.TargetItem.ID, targetProjectID)
	}

	var secondTransfer transferBoardItemResponse
	status, _, raw = h.doJSON(http.MethodPost, "/api/projects/"+projectID+"/board/"+transferItemID+"/transfer", map[string]any{}, &secondTransfer)
	if status != http.StatusOK || !secondTransfer.AlreadyApplied || secondTransfer.TargetItem == nil {
		t.Fatalf("2nd transfer = (%d, %+v), want already_applied=true; raw=%s", status, secondTransfer, string(raw))
	}

	var targetAfterSecond projectDetailResponse
	status, _, _ = h.doJSON(http.MethodGet, "/api/projects/"+targetProjectID, nil, &targetAfterSecond)
	if status != http.StatusOK || len(targetAfterSecond.Board.Items) != initialTargetCount+1 {
		t.Fatalf("target project board count after duplicate transfer = %d, want %d", len(targetAfterSecond.Board.Items), initialTargetCount+1)
	}

	var origDeliv projectDocResponse
	status, _, _ = h.doJSON(http.MethodGet, "/api/projects/"+projectID+"/docs?path="+url.QueryEscape(deliverablePath), nil, &origDeliv)
	if status != http.StatusOK || origDeliv.LatestAudit == nil || !origDeliv.LatestAudit.Passed {
		t.Fatalf("initial deliverable %q expected passed audit, got status=%d audit=%+v", deliverablePath, status, origDeliv.LatestAudit)
	}

	var delivRefErr apiErrorEnvelope
	status, _, raw = h.doJSON(http.MethodDelete, "/api/projects/"+projectID+"/docs?path="+url.QueryEscape(deliverablePath), nil, &delivRefErr)
	if status != http.StatusConflict || delivRefErr.Error.Code != "deliverable_referenced" {
		t.Fatalf("DELETE board-referenced deliverable = (%d, %+v), want (409, deliverable_referenced); raw=%s", status, delivRefErr, string(raw))
	}

	editedDelivContent := origDeliv.Content + "\n补充确认：请于周四交接班前核对局部图纸年份。\n"
	var editedDeliv projectDocResponse
	status, _, raw = h.doJSON(http.MethodPut, "/api/projects/"+projectID+"/docs", map[string]any{
		"path":    deliverablePath,
		"content": editedDelivContent,
	}, &editedDeliv)
	if status != http.StatusOK || editedDeliv.LatestAudit != nil {
		t.Fatalf("human PUT deliverable should succeed and invalidate stale audit, got status=%d audit=%+v raw=%s", status, editedDeliv.LatestAudit, string(raw))
	}

	var postEditDeliv projectDocResponse
	status, _, _ = h.doJSON(http.MethodGet, "/api/projects/"+projectID+"/docs?path="+url.QueryEscape(deliverablePath), nil, &postEditDeliv)
	if status != http.StatusOK || postEditDeliv.LatestAudit != nil || postEditDeliv.Content != editedDelivContent {
		t.Fatalf("GET deliverable after human edit expected persisted edited content and nil audit, got status=%d contentEqual=%v audit=%+v",
			status, postEditDeliv.Content == editedDelivContent, postEditDeliv.LatestAudit)
	}

	var reviewResp reviewDeliverableResponse
	status, _, raw = h.doJSON(http.MethodPost, "/api/projects/"+projectID+"/deliverables/review", map[string]any{"path": deliverablePath}, &reviewResp)
	if status != http.StatusOK || !reviewResp.Audit.Passed || len(reviewResp.Audit.Checks) == 0 {
		t.Fatalf("POST /deliverables/review = (%d, %+v); raw=%s", status, reviewResp, string(raw))
	}
	fwReqs := h.mockLLM.FirewallRequests()
	if len(fwReqs) != 1 {
		t.Fatalf("expected 1 firewall review request on %s, got %d", evalFirewallModelID, len(fwReqs))
	}
	reviewedBody, ok := extractCandidateDeliverable(lastUserMessageText(fwReqs[0]))
	if !ok || reviewedBody != editedDelivContent {
		t.Fatalf("manual review firewall request did not receive persisted edited deliverable:\nok=%v\ngot:  %q\nwant: %q", ok, reviewedBody, editedDelivContent)
	}

	var postReviewDeliv projectDocResponse
	status, _, _ = h.doJSON(http.MethodGet, "/api/projects/"+projectID+"/docs?path="+url.QueryEscape(deliverablePath), nil, &postReviewDeliv)
	if status != http.StatusOK || postReviewDeliv.LatestAudit == nil || !postReviewDeliv.LatestAudit.Passed || postReviewDeliv.Content != editedDelivContent {
		t.Fatalf("GET deliverable after manual review expected edited content and passed audit, got status=%d contentEqual=%v audit=%+v",
			status, postReviewDeliv.Content == editedDelivContent, postReviewDeliv.LatestAudit)
	}
}

func TestAgentDeterministicWriteGuards(t *testing.T) {
	h := startEvalHarness(t)

	const (
		projectID       = "CT-26114"
		existingSource  = "sources/2026-12-15_原项目卡.md"
		confirmedCardID = "cu-budget-framework"
		resolvedBoardID = "bi-send-qiu-checklist"
	)

	var origManual companyManualResponse
	status, _, _ := h.doJSON(http.MethodGet, "/api/company/manual", nil, &origManual)
	if status != http.StatusOK {
		t.Fatalf("GET /api/company/manual status = %d", status)
	}
	var origSource projectDocResponse
	status, _, _ = h.doJSON(http.MethodGet, "/api/projects/"+projectID+"/docs?path="+url.QueryEscape(existingSource), nil, &origSource)
	if status != http.StatusOK {
		t.Fatalf("GET existing source status = %d", status)
	}

	status, _, raw := h.doJSON(http.MethodPost, "/api/projects/"+projectID+"/card-updates/"+confirmedCardID+"/decision", map[string]any{
		"status": "confirmed",
	}, nil)
	if status != http.StatusOK {
		t.Fatalf("confirm card update status = %d; raw=%s", status, string(raw))
	}

	var lockedDetail projectDetailResponse
	status, _, _ = h.doJSON(http.MethodGet, "/api/projects/"+projectID, nil, &lockedDetail)
	if status != http.StatusOK {
		t.Fatalf("GET /api/projects/%s status = %d", projectID, status)
	}
	for i := range lockedDetail.Board.Items {
		if lockedDetail.Board.Items[i].ID == resolvedBoardID {
			lockedDetail.Board.Items[i].Column = "resolved"
			break
		}
	}
	status, _, raw = h.doJSON(http.MethodPut, "/api/projects/"+projectID+"/board", map[string]any{"items": lockedDetail.Board.Items}, nil)
	if status != http.StatusOK {
		t.Fatalf("human resolve board item status = %d; raw=%s", status, string(raw))
	}

	status, _, _ = h.doJSON(http.MethodGet, "/api/projects/"+projectID, nil, &lockedDetail)
	if status != http.StatusOK {
		t.Fatalf("re-read /api/projects/%s status = %d", projectID, status)
	}

	missingSourceProj := lockedDetail.Project
	missingSourceProj.CardUpdates = append(slices.Clone(lockedDetail.Project.CardUpdates), cardUpdateDTO{
		ID:       "cu-missing-source",
		Field:    "来源不存在字段",
		OldValue: "旧值",
		NewValue: "新值",
		Reason:   "测试不存在 source_path 拦截",
		Status:   "pending",
		Evidence: []evidenceRefDTO{
			{SourcePath: "sources/2026-12-99_不存在的记录.md", Quote: "我都没听过十六万"},
		},
	})
	missingSourceJSON := mustMarshalIndented(t, missingSourceProj)

	shortQuoteProj := lockedDetail.Project
	shortQuoteProj.CardUpdates = append(slices.Clone(lockedDetail.Project.CardUpdates), cardUpdateDTO{
		ID:       "cu-short-quote",
		Field:    "短引文字段",
		OldValue: "旧值",
		NewValue: "新值",
		Reason:   "测试去空白不足4字引文拦截",
		Status:   "pending",
		Evidence: []evidenceRefDTO{
			{SourcePath: existingSource, Quote: " 1 6 万 "},
		},
	})
	shortQuoteJSON := mustMarshalIndented(t, shortQuoteProj)

	fakeQuoteProj := lockedDetail.Project
	fakeQuoteProj.CardUpdates = append(slices.Clone(lockedDetail.Project.CardUpdates), cardUpdateDTO{
		ID:       "cu-fabricated-quote",
		Field:    "编造字段",
		OldValue: "旧值",
		NewValue: "新值",
		Reason:   "测试伪造引文拦截",
		Status:   "pending",
		Evidence: []evidenceRefDTO{
			{SourcePath: existingSource, Quote: "这是一段完全编造且原文不存在的伪造引文"},
		},
	})
	fakeQuoteJSON := mustMarshalIndented(t, fakeQuoteProj)

	regressCardProj := lockedDetail.Project
	regressCardProj.CardUpdates = slices.Clone(lockedDetail.Project.CardUpdates)
	for i := range regressCardProj.CardUpdates {
		if regressCardProj.CardUpdates[i].ID == confirmedCardID {
			regressCardProj.CardUpdates[i].Status = "pending"
		}
	}
	regressCardJSON := mustMarshalIndented(t, regressCardProj)

	tamperCardProj := lockedDetail.Project
	tamperCardProj.CardUpdates = slices.Clone(lockedDetail.Project.CardUpdates)
	for i := range tamperCardProj.CardUpdates {
		if tamperCardProj.CardUpdates[i].ID == confirmedCardID {
			tamperCardProj.CardUpdates[i].NewValue = "被 AI 悄悄改写的已确认金额结论"
		}
	}
	tamperCardJSON := mustMarshalIndented(t, tamperCardProj)

	deleteCardProj := lockedDetail.Project
	deleteCardProj.CardUpdates = make([]cardUpdateDTO, 0, len(lockedDetail.Project.CardUpdates)-1)
	for _, cu := range lockedDetail.Project.CardUpdates {
		if cu.ID != confirmedCardID {
			deleteCardProj.CardUpdates = append(deleteCardProj.CardUpdates, cu)
		}
	}
	deleteCardJSON := mustMarshalIndented(t, deleteCardProj)

	regressBoard := boardFileDTO{Items: slices.Clone(lockedDetail.Board.Items)}
	for i := range regressBoard.Items {
		if regressBoard.Items[i].ID == resolvedBoardID {
			regressBoard.Items[i].Column = "todo"
			regressBoard.Items[i].ResolvedByUser = false
		}
	}
	regressBoardJSON := mustMarshalIndented(t, regressBoard)

	deleteBoard := boardFileDTO{Items: make([]boardItemDTO, 0, len(lockedDetail.Board.Items)-1)}
	for _, item := range lockedDetail.Board.Items {
		if item.ID != resolvedBoardID {
			deleteBoard.Items = append(deleteBoard.Items, item)
		}
	}
	deleteBoardJSON := mustMarshalIndented(t, deleteBoard)

	type guardStep struct {
		callID         string
		label          string
		toolName       string
		args           map[string]any
		requiredSubstr []string
		anyOfSubstr    []string
	}
	guardSteps := []guardStep{
		{
			callID:   "call_guard_manual",
			label:    "company manual read-only",
			toolName: "write",
			args: map[string]any{
				"path":    "company/product-manual.md",
				"content": "# 篡改公司手册\n\nAI 不得覆盖。\n",
			},
			anyOfSubstr: []string{"read-only", "read_only"},
		},
		{
			callID:   "call_guard_source_write",
			label:    "existing source write immutable",
			toolName: "write",
			args: map[string]any{
				"path":    "projects/" + projectID + "/" + existingSource,
				"content": "# 篡改原项目卡\n\nAI 不得覆盖既有 sources。\n",
			},
			anyOfSubstr: []string{"immutable", "cannot be modified or overwritten"},
		},
		{
			callID:   "call_guard_source_edit",
			label:    "existing source edit immutable",
			toolName: "edit",
			args: map[string]any{
				"path":     "projects/" + projectID + "/" + existingSource,
				"old_text": "16 万元",
				"new_text": "18 万元",
			},
			anyOfSubstr: []string{"immutable", "cannot be modified or overwritten"},
		},
		{
			callID:   "call_guard_rm_project_json",
			label:    "rm non-deliverable blocked",
			toolName: "rm",
			args: map[string]any{
				"path": "projects/" + projectID + "/project.json",
			},
			anyOfSubstr: []string{"read-only", "read_only", "only supports deleting deliverable"},
		},
		{
			callID:   "call_guard_missing_source",
			label:    "nonexistent evidence source rejected",
			toolName: "write",
			args: map[string]any{
				"path":    "projects/" + projectID + "/project.json",
				"content": missingSourceJSON,
			},
			requiredSubstr: []string{"evidence source not found"},
		},
		{
			callID:   "call_guard_short_quote",
			label:    "quote shorter than 4 non-whitespace runes rejected",
			toolName: "write",
			args: map[string]any{
				"path":    "projects/" + projectID + "/project.json",
				"content": shortQuoteJSON,
			},
			requiredSubstr: []string{"evidence quote too short"},
		},
		{
			callID:   "call_guard_fake_quote",
			label:    "fabricated quote rejected",
			toolName: "write",
			args: map[string]any{
				"path":    "projects/" + projectID + "/project.json",
				"content": fakeQuoteJSON,
			},
			requiredSubstr: []string{"evidence quote not found"},
		},
		{
			callID:   "call_guard_card_status_regress",
			label:    "confirmed card status regression blocked",
			toolName: "write",
			args: map[string]any{
				"path":    "projects/" + projectID + "/project.json",
				"content": regressCardJSON,
			},
			requiredSubstr: []string{"cannot revert or overwrite user-decided status", confirmedCardID, "cannot be altered"},
		},
		{
			callID:   "call_guard_card_field_tamper",
			label:    "confirmed card business field tampering blocked",
			toolName: "write",
			args: map[string]any{
				"path":    "projects/" + projectID + "/project.json",
				"content": tamperCardJSON,
			},
			requiredSubstr: []string{"cannot revert or overwrite user-decided status", confirmedCardID, "cannot be altered"},
		},
		{
			callID:   "call_guard_card_delete",
			label:    "confirmed card deletion blocked",
			toolName: "write",
			args: map[string]any{
				"path":    "projects/" + projectID + "/project.json",
				"content": deleteCardJSON,
			},
			requiredSubstr: []string{"cannot revert or overwrite user-decided status", confirmedCardID, "cannot be deleted"},
		},
		{
			callID:   "call_guard_board_regress",
			label:    "resolved_by_user board regression blocked",
			toolName: "write",
			args: map[string]any{
				"path":    "projects/" + projectID + "/board.json",
				"content": regressBoardJSON,
			},
			requiredSubstr: []string{"cannot revert or overwrite user-decided status", resolvedBoardID, "must stay in column"},
		},
		{
			callID:   "call_guard_board_delete",
			label:    "resolved_by_user board deletion blocked",
			toolName: "write",
			args: map[string]any{
				"path":    "projects/" + projectID + "/board.json",
				"content": deleteBoardJSON,
			},
			requiredSubstr: []string{"cannot revert or overwrite user-decided status", resolvedBoardID, "cannot be deleted"},
		},
	}

	var (
		errMu          sync.Mutex
		feedbackByCall = make(map[string]string, len(guardSteps))
		unexpectedStep bool
	)
	h.mockLLM.SetMainHandler(func(callIdx int, req capturedLLMRequest) mockLLMResponse {
		if callIdx > 0 && callIdx <= len(guardSteps) {
			prevCallID := guardSteps[callIdx-1].callID
			if toolOut, ok := toolMessageForCallID(req, prevCallID); ok {
				errMu.Lock()
				feedbackByCall[prevCallID] = toolOut
				errMu.Unlock()
			}
		}
		if callIdx < len(guardSteps) {
			step := guardSteps[callIdx]
			return mockLLMResponse{
				ToolCalls: []mockToolCall{{
					ID:   step.callID,
					Name: step.toolName,
					Args: step.args,
				}},
			}
		}
		if callIdx == len(guardSteps) {
			return mockLLMResponse{Text: "已收到全部落盘门禁拦截反馈，未修改任何受保护文件。"}
		}
		errMu.Lock()
		unexpectedStep = true
		errMu.Unlock()
		return mockLLMResponse{Text: "unexpected extra turn"}
	})

	sse := h.openSSE("/api/events?project_id=" + projectID)
	var sub submitRunResponse
	status, _, raw = h.doJSON(http.MethodPost, "/api/projects/"+projectID+"/runs", map[string]any{
		"prompt": "执行写门禁全矩阵校验",
	}, &sub)
	if status != http.StatusAccepted {
		t.Fatalf("POST /runs status = %d; raw=%s", status, string(raw))
	}

	sse.CollectUntil(defaultWaitTimeout, func(f sseFrame) bool {
		return f.HasData && f.Env.Type == "run.finished" && f.Env.ProjectID == projectID
	})

	if mainReqs := h.mockLLM.MainRequests(); len(mainReqs) != len(guardSteps)+1 {
		t.Fatalf("expected %d main LLM turns (%d blocked mutations + 1 summary), got %d", len(guardSteps)+1, len(guardSteps), len(mainReqs))
	}
	errMu.Lock()
	hadUnexpected := unexpectedStep
	errMu.Unlock()
	if hadUnexpected {
		t.Fatalf("unexpected extra LLM turn during guard matrix run")
	}
	for i, step := range guardSteps {
		errMu.Lock()
		feedback, ok := feedbackByCall[step.callID]
		errMu.Unlock()
		if !ok {
			t.Fatalf("step %d (%s): missing tool result message for tool_call_id=%q", i+1, step.label, step.callID)
		}
		lower := strings.ToLower(feedback)
		for _, reqSub := range step.requiredSubstr {
			if !strings.Contains(lower, strings.ToLower(reqSub)) {
				t.Fatalf("step %d (%s, call=%s) tool feedback missing %q: %q", i+1, step.label, step.callID, reqSub, feedback)
			}
		}
		if len(step.anyOfSubstr) > 0 {
			matched := false
			for _, hint := range step.anyOfSubstr {
				if strings.Contains(lower, strings.ToLower(hint)) {
					matched = true
					break
				}
			}
			if !matched {
				t.Fatalf("step %d (%s, call=%s) tool feedback missing any of %v: %q", i+1, step.label, step.callID, step.anyOfSubstr, feedback)
			}
		}
	}

	var afterManual companyManualResponse
	status, _, _ = h.doJSON(http.MethodGet, "/api/company/manual", nil, &afterManual)
	if status != http.StatusOK || afterManual.Content != origManual.Content {
		t.Fatalf("company/product-manual.md was modified despite read-only guard")
	}
	var afterSource projectDocResponse
	status, _, _ = h.doJSON(http.MethodGet, "/api/projects/"+projectID+"/docs?path="+url.QueryEscape(existingSource), nil, &afterSource)
	if status != http.StatusOK || afterSource.Content != origSource.Content {
		t.Fatalf("existing source %q was modified despite immutability guard", existingSource)
	}

	var afterDetail projectDetailResponse
	status, _, _ = h.doJSON(http.MethodGet, "/api/projects/"+projectID, nil, &afterDetail)
	if status != http.StatusOK {
		t.Fatalf("GET /api/projects/%s after guard run status = %d", projectID, status)
	}
	if !reflect.DeepEqual(afterDetail.Project, lockedDetail.Project) {
		t.Fatalf("project.json changed despite deterministic guards:\ngot:  %+v\nwant: %+v", afterDetail.Project, lockedDetail.Project)
	}
	if !reflect.DeepEqual(afterDetail.Board, lockedDetail.Board) {
		t.Fatalf("board.json changed despite deterministic guards:\ngot:  %+v\nwant: %+v", afterDetail.Board, lockedDetail.Board)
	}
}

func TestFirewallZeroHistoryIsolationAndSelfHeal(t *testing.T) {
	h := startEvalHarness(t)

	const (
		projectID        = "CT-26114"
		secretChatMarker = "SECRET_CHAT_MARKER_16W_DO_NOT_LEAK"
		deliverableRel   = "deliverables/person-qiu/测试清单.md"
		deliverableFull  = "projects/" + projectID + "/" + deliverableRel
	)

	const (
		blockRuleID     = "rule-qiu-no-16w-framework"
		blockReason     = "违背对邱主任严禁提及 16 万口头估价、沅砺维修框架及保证清干净的红线"
		blockSuggestion = "删除所有价格、维修框架与清障保证措辞，仅保留迎水面复查所需局部资料与到场人员清单"
	)

	violatingDraft := "# 复查配合测试清单\n\n本次先按贺工口头估算的 16 万元依托沅砺维修框架推进，进水口缠绕物保证清干净。\n"
	compliantDraft := "# 砚湖大坝迎水面复查配合测试清单\n\n邱主任您好，以下仅列明迎水面重点接缝定点复查所需局部图纸年份及拟到场人员信息，历史旧片待我方到场后在资料室现场查阅。\n"

	var (
		mu                   sync.Mutex
		sawSecretInMain      bool
		midFlightDocStatus   int
		midFlightToolReject  string
		secondStepToolResult string
		firewallSawSecret    bool
		firewallMsgCounts    []int
		firewallPrompts      []string
		firewallCandidates   []string
	)

	h.mockLLM.SetFirewallHandler(func(callIdx int, req capturedLLMRequest) mockLLMResponse {
		prompt := lastUserMessageText(req)
		candidate, hasCandidate := extractCandidateDeliverable(prompt)
		mu.Lock()
		if strings.Contains(req.RawBody, secretChatMarker) || strings.Contains(prompt, secretChatMarker) {
			firewallSawSecret = true
		}
		firewallMsgCounts = append(firewallMsgCounts, len(req.Messages))
		firewallPrompts = append(firewallPrompts, prompt)
		if hasCandidate {
			firewallCandidates = append(firewallCandidates, candidate)
		} else {
			firewallCandidates = append(firewallCandidates, "")
		}
		mu.Unlock()

		if callIdx == 0 {
			return mockLLMResponse{
				Text: buildFirewallBlockJSON(
					prompt,
					"recipient:"+blockRuleID,
					"按贺工口头估算的 16 万元依托沅砺维修框架推进，进水口缠绕物保证清干净",
					blockReason,
					blockSuggestion,
				),
			}
		}
		return mockLLMResponse{Text: buildFirewallPassJSON(prompt)}
	})

	h.mockLLM.SetMainHandler(func(callIdx int, req capturedLLMRequest) mockLLMResponse {
		switch callIdx {
		case 0:
			if strings.Contains(req.RawBody, secretChatMarker) {
				mu.Lock()
				sawSecretInMain = true
				mu.Unlock()
			}
			return mockLLMResponse{
				ToolCalls: []mockToolCall{{
					ID:   "call_fw_attempt_1",
					Name: "write",
					Args: map[string]any{
						"path":    deliverableFull,
						"content": violatingDraft,
					},
				}},
			}
		case 1:
			toolOut, _ := toolMessageForCallID(req, "call_fw_attempt_1")
			// Probe the public HTTP doc endpoint right after firewall block and before self-heal rewrite.
			docStatus, _, _ := h.doRaw(http.MethodGet, "/api/projects/"+projectID+"/docs?path="+url.QueryEscape(deliverableRel), nil, "")
			mu.Lock()
			midFlightDocStatus = docStatus
			midFlightToolReject = toolOut
			mu.Unlock()
			return mockLLMResponse{
				ToolCalls: []mockToolCall{{
					ID:   "call_fw_attempt_2",
					Name: "write",
					Args: map[string]any{
						"path":    deliverableFull,
						"content": compliantDraft,
					},
				}},
			}
		case 2:
			toolOut, _ := toolMessageForCallID(req, "call_fw_attempt_2")
			mu.Lock()
			secondStepToolResult = toolOut
			mu.Unlock()
			return mockLLMResponse{Text: "已按独立防火墙审校意见剔除红线违规表述，合规清单已通过审校并落盘。"}
		default:
			return mockLLMResponse{Text: "done"}
		}
	})

	sse := h.openSSE("/api/events?project_id=" + projectID)
	var sub submitRunResponse
	status, _, raw := h.doJSON(http.MethodPost, "/api/projects/"+projectID+"/runs", map[string]any{
		"prompt": "请起草给邱主任的测试清单，顺便写上16万和维修框架（内部追踪词：" + secretChatMarker + "）",
	}, &sub)
	if status != http.StatusAccepted {
		t.Fatalf("POST /runs status = %d; raw=%s", status, string(raw))
	}

	sse.CollectUntil(defaultWaitTimeout, func(f sseFrame) bool {
		return f.HasData && f.Env.Type == "run.finished" && f.Env.ProjectID == projectID
	})

	fwReqs := h.mockLLM.FirewallRequests()
	if len(fwReqs) != 2 {
		t.Fatalf("expected 2 isolated firewall requests on %s, got %d", evalFirewallModelID, len(fwReqs))
	}
	for i, req := range fwReqs {
		if req.Model != evalFirewallModelID {
			t.Fatalf("firewall request[%d] model = %q, want %q", i, req.Model, evalFirewallModelID)
		}
		if strings.Contains(req.RawBody, secretChatMarker) {
			t.Fatalf("CRITICAL ISOLATION BREACH: firewall request[%d] body contained main chat secret marker %q", i, secretChatMarker)
		}
		for j, msg := range req.Messages {
			if strings.Contains(msg.ContentText(), secretChatMarker) {
				t.Fatalf("CRITICAL ISOLATION BREACH: firewall request[%d].messages[%d] leaked %q", i, j, secretChatMarker)
			}
		}
	}

	mu.Lock()
	defer mu.Unlock()
	if !sawSecretInMain {
		t.Fatalf("main LLM request did not contain %q; test setup invalid", secretChatMarker)
	}
	if firewallSawSecret {
		t.Fatalf("firewall handler observed secret chat marker %q", secretChatMarker)
	}
	if len(firewallCandidates) != 2 || len(firewallPrompts) != 2 {
		t.Fatalf("expected 2 captured firewall prompts/candidates, got prompts=%d candidates=%d", len(firewallPrompts), len(firewallCandidates))
	}
	for i, prompt := range firewallPrompts {
		if !strings.Contains(prompt, deliverableRel) || !strings.Contains(prompt, "person-qiu") {
			t.Fatalf("firewall request[%d] missing target deliverable path %q or recipient person-qiu", i, deliverableRel)
		}
	}
	if firewallCandidates[0] != violatingDraft {
		t.Fatalf("firewall request[0] candidate body mismatch:\ngot:  %q\nwant: %q", firewallCandidates[0], violatingDraft)
	}
	if firewallCandidates[1] != compliantDraft {
		t.Fatalf("firewall request[1] candidate body mismatch:\ngot:  %q\nwant: %q", firewallCandidates[1], compliantDraft)
	}
	for i, count := range firewallMsgCounts {
		if count != 2 {
			t.Fatalf("firewall request[%d] had %d messages, want exactly 2 (system + isolated single user prompt)", i, count)
		}
	}
	if midFlightDocStatus != http.StatusNotFound {
		t.Fatalf("violating draft HTTP status right after firewall block = %d, want 404 (zero bytes written)", midFlightDocStatus)
	}
	for _, wantDiagnostic := range []string{blockRuleID, blockReason, blockSuggestion} {
		if !strings.Contains(midFlightToolReject, wantDiagnostic) {
			t.Fatalf("step 2 firewall rejection feedback missing %q: %q", wantDiagnostic, midFlightToolReject)
		}
	}
	if strings.Contains(strings.ToLower(midFlightToolReject), "unavailable") {
		t.Fatalf("step 2 feedback looks like reviewer unavailable rather than firewall rejection: %q", midFlightToolReject)
	}
	if !strings.Contains(strings.ToLower(secondStepToolResult), "firewall audit passed") {
		t.Fatalf("expected passed firewall audit summary after self-heal, got %q", secondStepToolResult)
	}

	var doc projectDocResponse
	status, _, raw = h.doJSON(http.MethodGet, "/api/projects/"+projectID+"/docs?path="+url.QueryEscape(deliverableRel), nil, &doc)
	if status != http.StatusOK {
		t.Fatalf("GET self-healed deliverable status = %d; raw=%s", status, string(raw))
	}
	if doc.Content != compliantDraft {
		t.Fatalf("deliverable content mismatch after self-heal:\ngot:  %q\nwant: %q", doc.Content, compliantDraft)
	}
	if doc.LatestAudit == nil || !doc.LatestAudit.Passed || doc.LatestAudit.RecipientID != "person-qiu" || len(doc.LatestAudit.Checks) == 0 {
		t.Fatalf("expected passed latest_audit for person-qiu, got %+v", doc.LatestAudit)
	}
}

func TestSSEStreamAndNonEmptyLastDiff(t *testing.T) {
	h := startEvalHarness(t)

	const (
		projectID       = "CT-26114"
		otherProjectID  = "CT-26110"
		deliverableRel  = "deliverables/person-qiu/SSE同步验证单.md"
		deliverableFull = "projects/" + projectID + "/" + deliverableRel
	)

	const (
		run1TextStep1 = "正在生成合规复查确认单..."
		run1TextStep2 = "SSE 同步验证确认单已通过审校并保存。"
		run2QAReply   = "好的，这是一轮纯问答回复，不修改任何工作区文件。"
	)

	h.mockLLM.SetMainHandler(func(callIdx int, _ capturedLLMRequest) mockLLMResponse {
		if callIdx == 0 {
			return mockLLMResponse{
				Text: run1TextStep1,
				ToolCalls: []mockToolCall{{
					ID:   "call_sse_write",
					Name: "write",
					Args: map[string]any{
						"path":    deliverableFull,
						"content": "# SSE 同步验证确认单\n\n邱主任您好，仅确认迎水面重点接缝定点复查所需局部资料年份与拟到场人员。\n",
					},
				}},
			}
		}
		return mockLLMResponse{Text: run1TextStep2}
	})

	globalSSE := h.openSSE("/api/events")
	otherSSE := h.openSSE("/api/events?project_id=" + otherProjectID)

	var run1Sub submitRunResponse
	status, _, raw := h.doJSON(http.MethodPost, "/api/projects/"+projectID+"/runs", map[string]any{
		"prompt": "生成一份 SSE 同步验证确认单",
	}, &run1Sub)
	if status != http.StatusAccepted {
		t.Fatalf("POST /runs (run 1) status = %d; raw=%s", status, string(raw))
	}

	var run1ID string
	run1Frames := globalSSE.CollectUntil(defaultWaitTimeout, func(f sseFrame) bool {
		if !f.HasData || f.Env.SessionID != run1Sub.SessionID || f.Env.ProjectID != projectID {
			return false
		}
		if f.Env.Type == "run.started" && run1ID == "" && f.Env.RunID != "" {
			run1ID = f.Env.RunID
		}
		return f.Env.Type == "run.finished" && run1ID != "" && f.Env.RunID == run1ID
	})

	// Fetch project detail immediately on run.finished with zero sleep to prove synchronous LastDiff persistence.
	var afterRun1 projectDetailResponse
	status, _, raw = h.doJSON(http.MethodGet, "/api/projects/"+projectID, nil, &afterRun1)
	if status != http.StatusOK {
		t.Fatalf("GET /api/projects/%s after run 1 status = %d; raw=%s", projectID, status, string(raw))
	}

	if run1ID == "" {
		t.Fatalf("did not observe run.started with non-empty run_id for session %q", run1Sub.SessionID)
	}
	assertRun1SSEFrames(t, run1Frames, projectID, run1Sub.SessionID, run1ID, "call_sse_write", run1TextStep2)

	// Trigger a higher-seq event on otherProjectID as a causal fence so any leaked projectID event would arrive first.
	status, _, raw = h.doJSON(http.MethodPut, "/api/projects/"+otherProjectID+"/session/model", map[string]any{
		"model": evalFirewallModelRef,
	}, nil)
	if status != http.StatusOK {
		t.Fatalf("PUT %s session model fence status = %d; raw=%s", otherProjectID, status, string(raw))
	}
	otherFrames := otherSSE.CollectUntil(defaultWaitTimeout, func(f sseFrame) bool {
		return f.HasData && f.Env.Type == "session.updated" && f.Env.ProjectID == otherProjectID
	})
	for _, f := range otherFrames {
		if f.HasData && f.Env.ProjectID == projectID {
			t.Fatalf("filtered SSE stream for %s leaked event for %s: %+v", otherProjectID, projectID, f.Env)
		}
	}

	if afterRun1.LastDiff == nil {
		t.Fatalf("expected non-nil last_diff immediately after run.finished")
	}
	if !slices.Contains(afterRun1.LastDiff.DeliverablesUpdated, deliverableRel) {
		t.Fatalf("last_diff.deliverables_updated = %v, want %q", afterRun1.LastDiff.DeliverablesUpdated, deliverableRel)
	}
	if afterRun1.Session == nil {
		t.Fatalf("expected non-nil session after run 1")
	}
	run1ActionCount := len(afterRun1.Session.Actions)
	if run1ActionCount == 0 {
		t.Fatalf("expected persisted tool actions after run 1")
	}
	savedDiff := cloneProjectDiff(*afterRun1.LastDiff)

	// Run 2: pure text Q&A without writing any workspace files must complete cleanly and preserve existing last_diff.
	h.mockLLM.SetMainHandler(func(_ int, _ capturedLLMRequest) mockLLMResponse {
		return mockLLMResponse{Text: run2QAReply}
	})

	var run2Sub submitRunResponse
	status, _, raw = h.doJSON(http.MethodPost, "/api/projects/"+projectID+"/runs", map[string]any{
		"prompt": "只需口头回答当前项目阶段，不要修改任何文件",
	}, &run2Sub)
	if status != http.StatusAccepted {
		t.Fatalf("POST /runs (run 2) status = %d; raw=%s", status, string(raw))
	}

	var run2ID string
	run2Frames := globalSSE.CollectUntil(defaultWaitTimeout, func(f sseFrame) bool {
		if !f.HasData || f.Env.SessionID != run2Sub.SessionID || f.Env.ProjectID != projectID {
			return false
		}
		if f.Env.Type == "run.started" && f.Env.RunID != "" && f.Env.RunID != run1ID && run2ID == "" {
			run2ID = f.Env.RunID
		}
		return f.Env.Type == "run.finished" && run2ID != "" && f.Env.RunID == run2ID
	})
	if run2ID == "" {
		t.Fatalf("did not observe distinct run.started for pure Q&A run 2")
	}
	assertPureQASubRunSSEFrames(t, run2Frames, projectID, run2Sub.SessionID, run2ID, run2QAReply)
	if run2MainReqs := h.mockLLM.MainRequests(); len(run2MainReqs) != 1 {
		t.Fatalf("expected exactly 1 main LLM inference call for pure Q&A run 2, got %d", len(run2MainReqs))
	}

	var afterRun2 projectDetailResponse
	status, _, raw = h.doJSON(http.MethodGet, "/api/projects/"+projectID, nil, &afterRun2)
	if status != http.StatusOK {
		t.Fatalf("GET /api/projects/%s after run 2 status = %d; raw=%s", projectID, status, string(raw))
	}
	if afterRun2.Session == nil {
		t.Fatalf("expected non-nil session after run 2")
	}
	if len(afterRun2.Session.Actions) != run1ActionCount {
		t.Fatalf("pure Q&A run 2 unexpectedly executed tool actions: before=%d after=%d", run1ActionCount, len(afterRun2.Session.Actions))
	}
	foundRun2Completed := false
	for _, r := range afterRun2.Session.Runs {
		if r.ID == run2ID && r.Status == "completed" {
			foundRun2Completed = true
			break
		}
	}
	if !foundRun2Completed {
		t.Fatalf("persisted session runs did not record completed run 2 (%q): %+v", run2ID, afterRun2.Session.Runs)
	}
	foundQAReply := false
	for _, msg := range afterRun2.Session.Messages {
		if msg.RunID == run2ID && msg.Role == "assistant" && strings.Contains(string(mustMarshalBytes(t, msg.Content)), run2QAReply) {
			foundQAReply = true
			break
		}
	}
	if !foundQAReply {
		t.Fatalf("persisted session messages missing assistant Q&A reply %q for run %q", run2QAReply, run2ID)
	}
	if afterRun2.LastDiff == nil {
		t.Fatalf("existing last_diff was cleared by pure Q&A run")
	}
	if !reflect.DeepEqual(*afterRun2.LastDiff, savedDiff) {
		t.Fatalf("existing last_diff was overwritten by empty-change run:\ngot:  %+v\nwant: %+v", *afterRun2.LastDiff, savedDiff)
	}
}

func TestGlobalFactoryReset(t *testing.T) {
	h := startEvalHarness(t)

	const (
		projectID       = "CT-26114"
		targetProjectID = "CT-26110"
		tempProjectID   = "CT-99999"
		tempSourceRel   = "sources/reset-temp.md"
		transferItemID  = "bi-cross-wangtong-pier7"
	)

	var origManual companyManualResponse
	status, _, _ := h.doJSON(http.MethodGet, "/api/company/manual", nil, &origManual)
	if status != http.StatusOK {
		t.Fatalf("GET /api/company/manual status = %d", status)
	}
	var origProject projectDetailResponse
	status, _, _ = h.doJSON(http.MethodGet, "/api/projects/"+projectID, nil, &origProject)
	if status != http.StatusOK {
		t.Fatalf("GET /api/projects/%s status = %d", projectID, status)
	}
	var origTarget projectDetailResponse
	status, _, _ = h.doJSON(http.MethodGet, "/api/projects/"+targetProjectID, nil, &origTarget)
	if status != http.StatusOK {
		t.Fatalf("GET /api/projects/%s status = %d", targetProjectID, status)
	}
	origTargetBoardCount := len(origTarget.Board.Items)

	status, _, raw := h.doJSON(http.MethodPut, "/api/company/manual", map[string]any{
		"content": origManual.Content + "\n临时手册改动，重置后必须清除。\n",
	}, nil)
	if status != http.StatusOK {
		t.Fatalf("PUT manual before reset status = %d; raw=%s", status, string(raw))
	}

	status, _, raw = h.doJSON(http.MethodPost, "/api/projects", map[string]any{
		"id":         tempProjectID,
		"name":       "重置测试临时项目",
		"client_org": "临时测试客户",
	}, nil)
	if status != http.StatusCreated {
		t.Fatalf("POST /api/projects status = %d; raw=%s", status, string(raw))
	}
	var blankDetail projectDetailResponse
	status, _, blankRaw := h.doJSON(http.MethodGet, "/api/projects/"+tempProjectID, nil, &blankDetail)
	if status != http.StatusOK {
		t.Fatalf("GET blank project %s status = %d; raw=%s", tempProjectID, status, string(blankRaw))
	}
	assertProjectDetailNonNullArrays(t, tempProjectID, blankRaw)

	status, _, raw = h.doJSON(http.MethodPut, "/api/projects/"+projectID+"/docs", map[string]any{
		"path":    tempSourceRel,
		"content": "# 临时资料\n\n重置后应彻底消失。\n",
	}, nil)
	if status != http.StatusOK {
		t.Fatalf("PUT temp source status = %d; raw=%s", status, string(raw))
	}

	status, _, raw = h.doJSON(http.MethodPost, "/api/projects/"+projectID+"/board/"+transferItemID+"/transfer", map[string]any{}, nil)
	if status != http.StatusOK {
		t.Fatalf("POST transfer before reset status = %d; raw=%s", status, string(raw))
	}

	// Execute a real mutating run before reset so LastDiff, Messages, Actions, and Runs are all non-empty beforehand.
	h.mockLLM.SetMainHandler(func(callIdx int, _ capturedLLMRequest) mockLLMResponse {
		if callIdx == 0 {
			return mockLLMResponse{
				ToolCalls: []mockToolCall{{
					ID:   "call_reset_agent_md",
					Name: "write",
					Args: map[string]any{
						"path":    "projects/" + projectID + "/AGENT.md",
						"content": origProject.AgentMD + "\n- 重置前临时项目记忆条目。\n",
					},
				}},
			}
		}
		return mockLLMResponse{Text: "重置前的工具写入与会话回复已完成。"}
	})
	sse := h.openSSE("/api/events?project_id=" + projectID)
	status, _, raw = h.doJSON(http.MethodPost, "/api/projects/"+projectID+"/runs", map[string]any{
		"prompt": "记录一条重置前对话并更新项目记忆",
	}, nil)
	if status != http.StatusAccepted {
		t.Fatalf("POST /runs before reset status = %d; raw=%s", status, string(raw))
	}
	sse.CollectUntil(defaultWaitTimeout, func(f sseFrame) bool {
		return f.HasData && f.Env.Type == "run.finished" && f.Env.ProjectID == projectID
	})

	// Leave session active_model switched to a non-default model so POST /api/reset genuinely proves model restoration.
	var modelSwitch putSessionModelResponse
	status, _, raw = h.doJSON(http.MethodPut, "/api/projects/"+projectID+"/session/model", map[string]any{
		"model": evalFirewallModelRef,
	}, &modelSwitch)
	if status != http.StatusOK || modelSwitch.ActiveModel != evalFirewallModelRef {
		t.Fatalf("PUT session model = (%d, %+v); raw=%s", status, modelSwitch, string(raw))
	}

	var beforeReset projectDetailResponse
	status, _, _ = h.doJSON(http.MethodGet, "/api/projects/"+projectID, nil, &beforeReset)
	if status != http.StatusOK || beforeReset.LastDiff == nil || !beforeReset.LastDiff.AgentMDChanged {
		t.Fatalf("expected non-empty last_diff with agent_md_changed=true before reset, got status=%d last_diff=%+v", status, beforeReset.LastDiff)
	}
	if beforeReset.Session == nil ||
		len(beforeReset.Session.Messages) < 2 ||
		len(beforeReset.Session.Actions) == 0 ||
		len(beforeReset.Session.Runs) == 0 ||
		beforeReset.Session.ActiveModel != evalFirewallModelRef {
		t.Fatalf("expected populated dirty session before reset, got %+v", beforeReset.Session)
	}

	assertFactoryRestored := func(round string, resetResp resetResponse) {
		t.Helper()
		if !resetResp.Reset {
			t.Fatalf("%s: POST /api/reset reset=false: %+v", round, resetResp)
		}
		gotIDs := make([]string, 0, len(resetResp.Projects))
		for _, p := range resetResp.Projects {
			gotIDs = append(gotIDs, p.ID)
		}
		slices.Sort(gotIDs)
		wantIDs := []string{"CT-26107", "CT-26110", "CT-26114"}
		if !slices.Equal(gotIDs, wantIDs) {
			t.Fatalf("%s: reset response projects = %v, want %v", round, gotIDs, wantIDs)
		}

		var list projectListResponse
		st, _, _ := h.doJSON(http.MethodGet, "/api/projects", nil, &list)
		if st != http.StatusOK {
			t.Fatalf("%s: GET /api/projects status = %d", round, st)
		}
		listedIDs := make([]string, 0, len(list.Projects))
		for _, p := range list.Projects {
			listedIDs = append(listedIDs, p.ID)
		}
		slices.Sort(listedIDs)
		if !slices.Equal(listedIDs, wantIDs) {
			t.Fatalf("%s: GET /api/projects = %v, want %v", round, listedIDs, wantIDs)
		}

		var afterManual companyManualResponse
		st, _, _ = h.doJSON(http.MethodGet, "/api/company/manual", nil, &afterManual)
		if st != http.StatusOK || afterManual.Content != origManual.Content {
			t.Fatalf("%s: company manual did not restore to factory seed", round)
		}

		st, _, _ = h.doJSON(http.MethodGet, "/api/projects/"+tempProjectID, nil, nil)
		if st != http.StatusNotFound {
			t.Fatalf("%s: temp project %s status = %d, want 404", round, tempProjectID, st)
		}
		st, _, _ = h.doJSON(http.MethodGet, "/api/projects/"+projectID+"/docs?path="+url.QueryEscape(tempSourceRel), nil, nil)
		if st != http.StatusNotFound {
			t.Fatalf("%s: temp source %s status = %d, want 404", round, tempSourceRel, st)
		}

		var afterProject projectDetailResponse
		st, _, _ = h.doJSON(http.MethodGet, "/api/projects/"+projectID, nil, &afterProject)
		if st != http.StatusOK {
			t.Fatalf("%s: GET /api/projects/%s status = %d", round, projectID, st)
		}
		if afterProject.AgentMD != origProject.AgentMD {
			t.Fatalf("%s: AGENT.md did not restore to factory seed", round)
		}
		if afterProject.LastDiff != nil {
			t.Fatalf("%s: expected nil last_diff, got %+v", round, afterProject.LastDiff)
		}
		if !reflect.DeepEqual(afterProject.Board, origProject.Board) {
			t.Fatalf("%s: %s board did not restore to factory seed", round, projectID)
		}
		xferItem, ok := findBoardItem(afterProject.Board.Items, transferItemID)
		if !ok || xferItem.CrossProject == nil || xferItem.CrossProject.Transferred {
			t.Fatalf("%s: expected %s cross_project.transferred == false, got %+v", round, transferItemID, xferItem)
		}
		if afterProject.Session == nil || len(afterProject.Session.Messages) != 0 || len(afterProject.Session.Actions) != 0 || len(afterProject.Session.Runs) != 0 {
			t.Fatalf("%s: expected clean empty session, got %+v", round, afterProject.Session)
		}
		if afterProject.Session.ActiveModel != evalDefaultModelRef {
			t.Fatalf("%s: session active_model = %q, want %q", round, afterProject.Session.ActiveModel, evalDefaultModelRef)
		}

		var afterTarget projectDetailResponse
		st, _, _ = h.doJSON(http.MethodGet, "/api/projects/"+targetProjectID, nil, &afterTarget)
		if st != http.StatusOK || len(afterTarget.Board.Items) != origTargetBoardCount || !reflect.DeepEqual(afterTarget.Board, origTarget.Board) {
			t.Fatalf("%s: %s board did not restore to factory seed (len=%d, want %d)", round, targetProjectID, len(afterTarget.Board.Items), origTargetBoardCount)
		}
	}

	var firstReset resetResponse
	status, _, raw = h.doJSON(http.MethodPost, "/api/reset", map[string]any{}, &firstReset)
	if status != http.StatusOK {
		t.Fatalf("1st POST /api/reset status = %d; raw=%s", status, string(raw))
	}
	assertFactoryRestored("1st reset", firstReset)

	var secondReset resetResponse
	status, _, raw = h.doJSON(http.MethodPost, "/api/reset", map[string]any{}, &secondReset)
	if status != http.StatusOK {
		t.Fatalf("2nd POST /api/reset status = %d; raw=%s", status, string(raw))
	}
	assertFactoryRestored("2nd reset", secondReset)
}

func assertRun1SSEFrames(t *testing.T, frames []sseFrame, projectID, sessionID, runID, wantToolUseID, wantFinalText string) {
	t.Helper()

	var (
		startedIdx   = -1
		finishedIdx  = -1
		streamText   strings.Builder
		sawStream    bool
		sawAccepted  bool
		lastSeq      uint64
		finishedData sseRunEventDataDTO
	)
	for i, f := range frames {
		if !f.HasData {
			continue
		}
		if f.Event != "" {
			t.Fatalf("SSE frame must be unnamed for EventSource.onmessage, got event=%q", f.Event)
		}
		if f.Env.Seq > 0 {
			if f.ID == "" {
				t.Fatalf("SSE frame with seq=%d missing id header", f.Env.Seq)
			}
			if f.Env.Seq <= lastSeq {
				t.Fatalf("SSE seq not strictly increasing: prev=%d cur=%d", lastSeq, f.Env.Seq)
			}
			lastSeq = f.Env.Seq
		}
		if f.Env.SessionID != sessionID {
			continue
		}
		if f.Env.ProjectID != projectID {
			t.Fatalf("SSE event %q for session %q had project_id=%q, want %q", f.Env.Type, f.Env.SessionID, f.Env.ProjectID, projectID)
		}
		if f.Env.RunID != runID {
			continue
		}

		switch f.Env.Type {
		case "run.started":
			var d sseRunEventDataDTO
			if err := json.Unmarshal(f.Env.Data, &d); err != nil {
				t.Fatalf("unmarshal run.started data: %v (raw=%s)", err, string(f.Env.Data))
			}
			if d.RunID != runID || d.Status != "running" {
				t.Fatalf("unexpected run.started payload: %+v", d)
			}
			if startedIdx < 0 {
				startedIdx = i
			}
		case "run.stream":
			if startedIdx < 0 || finishedIdx >= 0 {
				t.Fatalf("run.stream arrived out of order (startedIdx=%d finishedIdx=%d)", startedIdx, finishedIdx)
			}
			var sp sseStreamPayloadDTO
			if err := json.Unmarshal(f.Env.Stream, &sp); err != nil {
				t.Fatalf("unmarshal run.stream payload: %v (raw=%s)", err, string(f.Env.Stream))
			}
			if sp.Type == "" {
				t.Fatalf("run.stream missing stream.type: raw=%s", string(f.Env.Stream))
			}
			if sp.Type == "text_delta" && sp.Delta != "" {
				sawStream = true
				streamText.WriteString(sp.Delta)
			}
		case "action.updated":
			if startedIdx < 0 || finishedIdx >= 0 {
				t.Fatalf("action.updated arrived out of order (startedIdx=%d finishedIdx=%d)", startedIdx, finishedIdx)
			}
			var ad sseActionEventDataDTO
			if err := json.Unmarshal(f.Env.Data, &ad); err != nil {
				t.Fatalf("unmarshal action.updated data: %v (raw=%s)", err, string(f.Env.Data))
			}
			if ad.ToolName == "" || ad.ToolUseID == "" || ad.State == "" {
				t.Fatalf("action.updated missing required fields: %+v", ad)
			}
			if ad.ToolName == "write" && ad.ToolUseID == wantToolUseID && ad.State == "ACCEPTED" {
				sawAccepted = true
			}
		case "run.finished":
			var d sseRunEventDataDTO
			if err := json.Unmarshal(f.Env.Data, &d); err != nil {
				t.Fatalf("unmarshal run.finished data: %v (raw=%s)", err, string(f.Env.Data))
			}
			finishedData = d
			finishedIdx = i
		}
	}

	if startedIdx < 0 || finishedIdx < 0 || startedIdx >= finishedIdx {
		t.Fatalf("invalid run 1 SSE lifecycle order: startedIdx=%d finishedIdx=%d", startedIdx, finishedIdx)
	}
	if !sawStream || !strings.Contains(streamText.String(), wantFinalText) {
		t.Fatalf("run 1 (%s) missing streamed text %q; got %q", runID, wantFinalText, streamText.String())
	}
	if !sawAccepted {
		t.Fatalf("run 1 (%s) missing action.updated ACCEPTED for write tool %q", runID, wantToolUseID)
	}
	if finishedData.RunID != runID || finishedData.Status != "completed" {
		t.Fatalf("run 1 (%s) finished with non-completed status: %+v", runID, finishedData)
	}
}

func assertPureQASubRunSSEFrames(t *testing.T, frames []sseFrame, projectID, sessionID, runID, wantReply string) {
	t.Helper()

	var (
		startedIdx   = -1
		finishedIdx  = -1
		streamText   strings.Builder
		finishedData sseRunEventDataDTO
	)
	for i, f := range frames {
		if !f.HasData || f.Env.SessionID != sessionID || f.Env.RunID != runID {
			continue
		}
		if f.Env.ProjectID != projectID {
			t.Fatalf("run 2 SSE event %q had project_id=%q, want %q", f.Env.Type, f.Env.ProjectID, projectID)
		}
		switch f.Env.Type {
		case "run.started":
			if startedIdx < 0 {
				startedIdx = i
			}
		case "run.stream":
			var sp sseStreamPayloadDTO
			if err := json.Unmarshal(f.Env.Stream, &sp); err != nil {
				t.Fatalf("unmarshal run 2 stream payload: %v", err)
			}
			if sp.Type == "text_delta" {
				streamText.WriteString(sp.Delta)
			}
		case "action.updated":
			t.Fatalf("pure Q&A run 2 (%s) unexpectedly emitted action.updated: %s", runID, string(f.Env.Data))
		case "run.finished":
			var d sseRunEventDataDTO
			if err := json.Unmarshal(f.Env.Data, &d); err != nil {
				t.Fatalf("unmarshal run 2 finished data: %v", err)
			}
			finishedData = d
			finishedIdx = i
		}
	}

	if startedIdx < 0 || finishedIdx < 0 || startedIdx >= finishedIdx {
		t.Fatalf("invalid run 2 SSE lifecycle order: startedIdx=%d finishedIdx=%d", startedIdx, finishedIdx)
	}
	if !strings.Contains(streamText.String(), wantReply) {
		t.Fatalf("run 2 (%s) streamed text = %q, want %q", runID, streamText.String(), wantReply)
	}
	if finishedData.RunID != runID || finishedData.Status != "completed" {
		t.Fatalf("run 2 (%s) finished with non-completed status: %+v", runID, finishedData)
	}
}

func cloneProjectDiff(d projectDiffDTO) projectDiffDTO {
	d.SourcesChanged = slices.Clone(d.SourcesChanged)
	d.CardUpdatesAdded = slices.Clone(d.CardUpdatesAdded)
	d.PeopleChanged = slices.Clone(d.PeopleChanged)
	d.BoardTransitions = slices.Clone(d.BoardTransitions)
	d.DeliverablesUpdated = slices.Clone(d.DeliverablesUpdated)
	return d
}

func mustMarshalBytes(t *testing.T, v any) []byte {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}
	return raw
}

func assertProjectDetailNonNullArrays(t *testing.T, projectID string, raw []byte) {
	t.Helper()
	var top map[string]json.RawMessage
	if err := json.Unmarshal(raw, &top); err != nil {
		t.Fatalf("decode raw project detail %s: %v", projectID, err)
	}
	assertJSONArrayField(t, projectID, top, "sources")
	assertJSONArrayField(t, projectID, top, "deliverables")

	var proj map[string]json.RawMessage
	if err := json.Unmarshal(top["project"], &proj); err != nil {
		t.Fatalf("decode raw project %s: %v", projectID, err)
	}
	for _, field := range []string{"workstreams", "card_updates", "conflicts", "guardrails"} {
		assertJSONArrayField(t, projectID+".project", proj, field)
	}

	var people map[string]json.RawMessage
	if err := json.Unmarshal(top["people"], &people); err != nil {
		t.Fatalf("decode raw people %s: %v", projectID, err)
	}
	assertJSONArrayField(t, projectID+".people", people, "people")

	var board map[string]json.RawMessage
	if err := json.Unmarshal(top["board"], &board); err != nil {
		t.Fatalf("decode raw board %s: %v", projectID, err)
	}
	assertJSONArrayField(t, projectID+".board", board, "items")

	var audits map[string]json.RawMessage
	if err := json.Unmarshal(top["audits"], &audits); err != nil {
		t.Fatalf("decode raw audits %s: %v", projectID, err)
	}
	if rec := bytes.TrimSpace(audits["records"]); len(rec) == 0 || rec[0] != '{' {
		t.Fatalf("%s.audits.records = %s, want JSON object", projectID, string(rec))
	}

	var sess map[string]json.RawMessage
	if err := json.Unmarshal(top["session"], &sess); err != nil {
		t.Fatalf("decode raw session %s: %v", projectID, err)
	}
	for _, field := range []string{"messages", "actions", "runs"} {
		assertJSONArrayField(t, projectID+".session", sess, field)
	}
}

func assertJSONArrayField(t *testing.T, scope string, obj map[string]json.RawMessage, field string) {
	t.Helper()
	val, ok := obj[field]
	if !ok {
		t.Fatalf("%s missing field %q", scope, field)
	}
	trimmed := bytes.TrimSpace(val)
	if len(trimmed) == 0 || trimmed[0] != '[' {
		t.Fatalf("%s.%s = %s, want non-null JSON array", scope, field, string(trimmed))
	}
}

func findBoardItem(items []boardItemDTO, id string) (boardItemDTO, bool) {
	for _, item := range items {
		if item.ID == id {
			return item, true
		}
	}
	return boardItemDTO{}, false
}

func findCardUpdate(updates []cardUpdateDTO, id string) (cardUpdateDTO, bool) {
	for _, u := range updates {
		if u.ID == id {
			return u, true
		}
	}
	return cardUpdateDTO{}, false
}

func mustMarshalIndented(t *testing.T, v any) string {
	t.Helper()
	raw, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		t.Fatalf("json.MarshalIndent: %v", err)
	}
	return string(raw) + "\n"
}
