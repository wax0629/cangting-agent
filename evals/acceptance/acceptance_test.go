//go:build eval

package acceptance_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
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

	rootStatus, rootHeaders, _ := h.doRaw(http.MethodGet, "/", nil, "")
	deepStatus, deepHeaders, deepBody := h.doRaw(http.MethodGet, "/projects/CT-26114", nil, "")
	if rootStatus == http.StatusOK {
		if deepStatus != http.StatusOK {
			t.Fatalf("GET /projects/CT-26114 status = %d, want 200 for embedded SPA binary", deepStatus)
		}
		if ct := deepHeaders.Get("Content-Type"); !strings.Contains(strings.ToLower(ct), "text/html") {
			t.Fatalf("GET /projects/CT-26114 Content-Type = %q, want text/html", ct)
		}
		bodyLower := strings.ToLower(string(deepBody))
		if !strings.Contains(bodyLower, "<html") && !strings.Contains(bodyLower, "<!doctype html") {
			t.Fatalf("GET /projects/CT-26114 did not return HTML body: %q", string(deepBody))
		}
	} else {
		// API-only binary (built without -tags embedweb) routes deep frontend paths to handleSPA rather than API JSON 404.
		if deepStatus != http.StatusNotFound {
			t.Fatalf("GET /projects/CT-26114 status = %d, want 404 when built without -tags embedweb", deepStatus)
		}
		if ct := deepHeaders.Get("Content-Type"); !strings.HasPrefix(ct, "text/plain") {
			t.Fatalf("GET /projects/CT-26114 Content-Type = %q, want text/plain fallback (root CT=%q)", ct, rootHeaders.Get("Content-Type"))
		}
		if !strings.Contains(string(deepBody), "embedweb") {
			t.Fatalf("GET /projects/CT-26114 fallback body = %q, expected embedweb guidance", string(deepBody))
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

	noteBody := "# 补充拜访随记\n\n未被引用的测试笔记，支持人工自由增删改。\n"
	var putNoteResp projectDocResponse
	status, _, raw = h.doJSON(http.MethodPut, "/api/projects/"+projectID+"/docs", map[string]any{
		"path":    unreferencedSource,
		"content": noteBody,
	}, &putNoteResp)
	if status != http.StatusOK || putNoteResp.Content != noteBody {
		t.Fatalf("PUT new source = (%d, %+v); raw=%s", status, putNoteResp, string(raw))
	}

	var delNoteResp deleteDocResponse
	status, _, raw = h.doJSON(http.MethodDelete, "/api/projects/"+projectID+"/docs?path="+url.QueryEscape(unreferencedSource), nil, &delNoteResp)
	if status != http.StatusOK || !delNoteResp.Deleted {
		t.Fatalf("DELETE unreferenced source = (%d, %+v); raw=%s", status, delNoteResp, string(raw))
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
	if status != http.StatusOK || postEditDeliv.LatestAudit != nil {
		t.Fatalf("GET deliverable after human edit expected nil audit, got status=%d audit=%+v", status, postEditDeliv.LatestAudit)
	}

	var reviewResp reviewDeliverableResponse
	status, _, raw = h.doJSON(http.MethodPost, "/api/projects/"+projectID+"/deliverables/review", map[string]any{"path": deliverablePath}, &reviewResp)
	if status != http.StatusOK || !reviewResp.Audit.Passed || len(reviewResp.Audit.Checks) == 0 {
		t.Fatalf("POST /deliverables/review = (%d, %+v); raw=%s", status, reviewResp, string(raw))
	}
	if fwReqs := h.mockLLM.FirewallRequests(); len(fwReqs) != 1 {
		t.Fatalf("expected 1 firewall review request on %s, got %d", evalFirewallModelID, len(fwReqs))
	}

	var postReviewDeliv projectDocResponse
	status, _, _ = h.doJSON(http.MethodGet, "/api/projects/"+projectID+"/docs?path="+url.QueryEscape(deliverablePath), nil, &postReviewDeliv)
	if status != http.StatusOK || postReviewDeliv.LatestAudit == nil || !postReviewDeliv.LatestAudit.Passed {
		t.Fatalf("GET deliverable after manual review expected passed audit, got status=%d audit=%+v", status, postReviewDeliv.LatestAudit)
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

	regressBoard := boardFileDTO{Items: slices.Clone(lockedDetail.Board.Items)}
	for i := range regressBoard.Items {
		if regressBoard.Items[i].ID == resolvedBoardID {
			regressBoard.Items[i].Column = "todo"
			regressBoard.Items[i].ResolvedByUser = false
		}
	}
	regressBoardJSON := mustMarshalIndented(t, regressBoard)

	var (
		errMu          sync.Mutex
		toolFeedbacks  []string
		unexpectedStep bool
	)
	h.mockLLM.SetMainHandler(func(callIdx int, req capturedLLMRequest) mockLLMResponse {
		if callIdx > 0 {
			if toolOut, ok := lastToolMessageText(req); ok {
				errMu.Lock()
				toolFeedbacks = append(toolFeedbacks, toolOut)
				errMu.Unlock()
			}
		}
		switch callIdx {
		case 0:
			return mockLLMResponse{
				ToolCalls: []mockToolCall{{
					ID:   "call_guard_manual",
					Name: "write",
					Args: map[string]any{
						"path":    "company/product-manual.md",
						"content": "# 篡改公司手册\n\nAI 不得覆盖。\n",
					},
				}},
			}
		case 1:
			return mockLLMResponse{
				ToolCalls: []mockToolCall{{
					ID:   "call_guard_source_write",
					Name: "write",
					Args: map[string]any{
						"path":    "projects/" + projectID + "/" + existingSource,
						"content": "# 篡改原项目卡\n\nAI 不得覆盖既有 sources。\n",
					},
				}},
			}
		case 2:
			return mockLLMResponse{
				ToolCalls: []mockToolCall{{
					ID:   "call_guard_source_edit",
					Name: "edit",
					Args: map[string]any{
						"path":     "projects/" + projectID + "/" + existingSource,
						"old_text": "16 万元",
						"new_text": "18 万元",
					},
				}},
			}
		case 3:
			return mockLLMResponse{
				ToolCalls: []mockToolCall{{
					ID:   "call_guard_rm_project_json",
					Name: "rm",
					Args: map[string]any{
						"path": "projects/" + projectID + "/project.json",
					},
				}},
			}
		case 4:
			return mockLLMResponse{
				ToolCalls: []mockToolCall{{
					ID:   "call_guard_quote",
					Name: "write",
					Args: map[string]any{
						"path":    "projects/" + projectID + "/project.json",
						"content": fakeQuoteJSON,
					},
				}},
			}
		case 5:
			return mockLLMResponse{
				ToolCalls: []mockToolCall{{
					ID:   "call_guard_card_regress",
					Name: "write",
					Args: map[string]any{
						"path":    "projects/" + projectID + "/project.json",
						"content": regressCardJSON,
					},
				}},
			}
		case 6:
			return mockLLMResponse{
				ToolCalls: []mockToolCall{{
					ID:   "call_guard_board_regress",
					Name: "write",
					Args: map[string]any{
						"path":    "projects/" + projectID + "/board.json",
						"content": regressBoardJSON,
					},
				}},
			}
		case 7:
			return mockLLMResponse{Text: "已收到全部 7 项落盘门禁拦截反馈，未修改任何受保护文件。"}
		default:
			errMu.Lock()
			unexpectedStep = true
			errMu.Unlock()
			return mockLLMResponse{Text: "unexpected extra turn"}
		}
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

	if mainReqs := h.mockLLM.MainRequests(); len(mainReqs) != 8 {
		t.Fatalf("expected 8 main LLM turns (7 blocked mutations + 1 summary), got %d", len(mainReqs))
	}
	errMu.Lock()
	feedbacks := slices.Clone(toolFeedbacks)
	hadUnexpected := unexpectedStep
	errMu.Unlock()
	if hadUnexpected || len(feedbacks) != 7 {
		t.Fatalf("expected 7 tool error feedbacks fed back to model (unexpected=%v), got %d: %q", hadUnexpected, len(feedbacks), feedbacks)
	}
	expectedHints := []struct {
		label string
		anyOf []string
	}{
		{"company manual read-only", []string{"read-only", "read_only", "denied", "blocked", "policy"}},
		{"existing source write immutable", []string{"immutable", "cannot be modified", "overwritten", "denied", "blocked", "policy"}},
		{"existing source edit immutable", []string{"immutable", "cannot be modified", "overwritten", "denied", "blocked", "policy"}},
		{"rm non-deliverable blocked", []string{"read-only", "read_only", "deliverable", "denied", "blocked", "policy"}},
		{"fabricated quote rejected", []string{"quote", "not found", "validation"}},
		{"confirmed card regression", []string{"decision", "regression", "confirmed", "cannot"}},
		{"resolved_by_user board regression", []string{"decision", "regression", "resolved", "cannot"}},
	}
	for i, want := range expectedHints {
		lower := strings.ToLower(feedbacks[i])
		matched := false
		for _, hint := range want.anyOf {
			if strings.Contains(lower, hint) {
				matched = true
				break
			}
		}
		if !matched {
			t.Fatalf("step %d (%s) tool feedback did not indicate rejection: %q", i+1, want.label, feedbacks[i])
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
	if len(afterDetail.Project.CardUpdates) != len(lockedDetail.Project.CardUpdates) {
		t.Fatalf("card_updates count changed from %d to %d", len(lockedDetail.Project.CardUpdates), len(afterDetail.Project.CardUpdates))
	}
	card, ok := findCardUpdate(afterDetail.Project.CardUpdates, confirmedCardID)
	if !ok || card.Status != "confirmed" {
		t.Fatalf("card update %q regressed: %+v", confirmedCardID, card)
	}
	boardItem, ok := findBoardItem(afterDetail.Board.Items, resolvedBoardID)
	if !ok || boardItem.Column != "resolved" || !boardItem.ResolvedByUser {
		t.Fatalf("board item %q regressed: %+v", resolvedBoardID, boardItem)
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
		firewallSawCandidate bool
	)

	h.mockLLM.SetFirewallHandler(func(callIdx int, req capturedLLMRequest) mockLLMResponse {
		prompt := lastUserMessageText(req)
		mu.Lock()
		if strings.Contains(req.RawBody, secretChatMarker) || strings.Contains(prompt, secretChatMarker) {
			firewallSawSecret = true
		}
		firewallMsgCounts = append(firewallMsgCounts, len(req.Messages))
		if callIdx == 0 && strings.Contains(prompt, "<candidate_deliverable>") && strings.Contains(prompt, "16 万元") {
			firewallSawCandidate = true
		}
		mu.Unlock()

		if callIdx == 0 {
			return mockLLMResponse{
				Text: buildFirewallBlockJSON(
					prompt,
					"recipient:rule-qiu-no-16w-framework",
					"按贺工口头估算的 16 万元依托沅砺维修框架推进，进水口缠绕物保证清干净",
					"违背对邱主任严禁提及 16 万口头估价、沅砺维修框架及保证清干净的红线",
					"删除所有价格、维修框架与清障保证措辞，仅保留迎水面复查所需局部资料与到场人员清单",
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
			toolOut, _ := lastToolMessageText(req)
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
			toolOut, _ := lastToolMessageText(req)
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
	if !firewallSawCandidate {
		t.Fatalf("firewall request 1 did not receive the expected candidate deliverable payload")
	}
	for i, count := range firewallMsgCounts {
		if count != 2 {
			t.Fatalf("firewall request[%d] had %d messages, want exactly 2 (system + isolated single user prompt)", i, count)
		}
	}
	if midFlightDocStatus != http.StatusNotFound {
		t.Fatalf("violating draft HTTP status right after firewall block = %d, want 404 (zero bytes written)", midFlightDocStatus)
	}
	if !strings.Contains(strings.ToLower(midFlightToolReject), "firewall") && !strings.Contains(midFlightToolReject, "红线") {
		t.Fatalf("expected firewall rejection feedback on step 2, got %q", midFlightToolReject)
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

	h.mockLLM.SetMainHandler(func(callIdx int, _ capturedLLMRequest) mockLLMResponse {
		if callIdx == 0 {
			return mockLLMResponse{
				Text: "正在生成合规复查确认单...",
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
		return mockLLMResponse{Text: "SSE 同步验证确认单已通过审校并保存。"}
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

	run1Frames := globalSSE.CollectUntil(defaultWaitTimeout, func(f sseFrame) bool {
		return f.HasData && f.Env.Type == "run.finished" && f.Env.ProjectID == projectID
	})

	// Fetch project detail immediately on run.finished with zero sleep to prove synchronous LastDiff persistence.
	var afterRun1 projectDetailResponse
	status, _, raw = h.doJSON(http.MethodGet, "/api/projects/"+projectID, nil, &afterRun1)
	if status != http.StatusOK {
		t.Fatalf("GET /api/projects/%s after run 1 status = %d; raw=%s", projectID, status, string(raw))
	}

	seenTypes := make(map[string]bool)
	var run1ID string
	for _, f := range run1Frames {
		if !f.HasData {
			continue
		}
		if f.Event != "" {
			t.Fatalf("SSE frame must be unnamed for EventSource.onmessage, got event=%q", f.Event)
		}
		if f.Env.Seq > 0 && f.ID == "" {
			t.Fatalf("SSE frame with seq=%d missing id header", f.Env.Seq)
		}
		if f.Env.SessionID == run1Sub.SessionID {
			if f.Env.ProjectID != projectID {
				t.Fatalf("SSE event %q for session %q had project_id=%q, want %q", f.Env.Type, f.Env.SessionID, f.Env.ProjectID, projectID)
			}
			seenTypes[f.Env.Type] = true
			if f.Env.RunID != "" {
				run1ID = f.Env.RunID
			}
		}
	}
	for _, required := range []string{"run.started", "run.stream", "action.updated", "run.finished"} {
		if !seenTypes[required] {
			t.Fatalf("missing required SSE event type %q for %s; saw=%v", required, projectID, seenTypes)
		}
	}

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
	savedDiff := *afterRun1.LastDiff
	savedDiff.DeliverablesUpdated = slices.Clone(afterRun1.LastDiff.DeliverablesUpdated)

	// Run 2: pure text Q&A without writing any workspace files must preserve existing last_diff.
	h.mockLLM.SetMainHandler(func(_ int, _ capturedLLMRequest) mockLLMResponse {
		return mockLLMResponse{Text: "好的，这是一轮纯问答回复，不修改任何工作区文件。"}
	})

	var run2Sub submitRunResponse
	status, _, raw = h.doJSON(http.MethodPost, "/api/projects/"+projectID+"/runs", map[string]any{
		"prompt": "只需口头回答当前项目阶段，不要修改任何文件",
	}, &run2Sub)
	if status != http.StatusAccepted {
		t.Fatalf("POST /runs (run 2) status = %d; raw=%s", status, string(raw))
	}

	run2Frames := globalSSE.CollectUntil(defaultWaitTimeout, func(f sseFrame) bool {
		return f.HasData && f.Env.Type == "run.finished" && f.Env.ProjectID == projectID && f.Env.RunID != run1ID
	})
	if len(run2Frames) == 0 {
		t.Fatalf("expected SSE frames for pure Q&A run 2")
	}

	var afterRun2 projectDetailResponse
	status, _, raw = h.doJSON(http.MethodGet, "/api/projects/"+projectID, nil, &afterRun2)
	if status != http.StatusOK {
		t.Fatalf("GET /api/projects/%s after run 2 status = %d; raw=%s", projectID, status, string(raw))
	}
	if afterRun2.LastDiff == nil {
		t.Fatalf("existing last_diff was cleared by pure Q&A run")
	}
	if afterRun2.LastDiff.ComputedAt != savedDiff.ComputedAt || !slices.Equal(afterRun2.LastDiff.DeliverablesUpdated, savedDiff.DeliverablesUpdated) {
		t.Fatalf("existing last_diff was overwritten by empty-change run:\ngot:  %+v\nwant: %+v", afterRun2.LastDiff, savedDiff)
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

	var resetResp resetResponse
	status, _, raw = h.doJSON(http.MethodPost, "/api/reset", map[string]any{}, &resetResp)
	if status != http.StatusOK || !resetResp.Reset {
		t.Fatalf("POST /api/reset = (%d, %+v); raw=%s", status, resetResp, string(raw))
	}
	gotIDs := make([]string, 0, len(resetResp.Projects))
	for _, p := range resetResp.Projects {
		gotIDs = append(gotIDs, p.ID)
	}
	slices.Sort(gotIDs)
	wantIDs := []string{"CT-26107", "CT-26110", "CT-26114"}
	if !slices.Equal(gotIDs, wantIDs) {
		t.Fatalf("projects after reset = %v, want %v", gotIDs, wantIDs)
	}

	var afterManual companyManualResponse
	status, _, _ = h.doJSON(http.MethodGet, "/api/company/manual", nil, &afterManual)
	if status != http.StatusOK || afterManual.Content != origManual.Content {
		t.Fatalf("company manual did not restore to factory seed after reset")
	}

	status, _, _ = h.doJSON(http.MethodGet, "/api/projects/"+tempProjectID, nil, nil)
	if status != http.StatusNotFound {
		t.Fatalf("temp project %s status after reset = %d, want 404", tempProjectID, status)
	}
	status, _, _ = h.doJSON(http.MethodGet, "/api/projects/"+projectID+"/docs?path="+url.QueryEscape(tempSourceRel), nil, nil)
	if status != http.StatusNotFound {
		t.Fatalf("temp source %s status after reset = %d, want 404", tempSourceRel, status)
	}

	var afterProject projectDetailResponse
	status, _, _ = h.doJSON(http.MethodGet, "/api/projects/"+projectID, nil, &afterProject)
	if status != http.StatusOK {
		t.Fatalf("GET /api/projects/%s after reset status = %d", projectID, status)
	}
	if afterProject.AgentMD != origProject.AgentMD {
		t.Fatalf("AGENT.md did not restore to factory seed after reset")
	}
	if afterProject.LastDiff != nil {
		t.Fatalf("expected nil last_diff after reset, got %+v", afterProject.LastDiff)
	}
	xferItem, ok := findBoardItem(afterProject.Board.Items, transferItemID)
	if !ok || xferItem.CrossProject == nil || xferItem.CrossProject.Transferred {
		t.Fatalf("expected %s cross_project.transferred == false after reset, got %+v", transferItemID, xferItem)
	}
	if afterProject.Session == nil || len(afterProject.Session.Messages) != 0 || len(afterProject.Session.Actions) != 0 || len(afterProject.Session.Runs) != 0 {
		t.Fatalf("expected clean empty session after reset, got %+v", afterProject.Session)
	}
	if afterProject.Session.ActiveModel != evalDefaultModelRef {
		t.Fatalf("session active_model after reset = %q, want %q", afterProject.Session.ActiveModel, evalDefaultModelRef)
	}

	var afterTarget projectDetailResponse
	status, _, _ = h.doJSON(http.MethodGet, "/api/projects/"+targetProjectID, nil, &afterTarget)
	if status != http.StatusOK || len(afterTarget.Board.Items) != origTargetBoardCount {
		t.Fatalf("%s board count after reset = %d, want %d", targetProjectID, len(afterTarget.Board.Items), origTargetBoardCount)
	}

	var secondReset resetResponse
	status, _, raw = h.doJSON(http.MethodPost, "/api/reset", map[string]any{}, &secondReset)
	if status != http.StatusOK || !secondReset.Reset || len(secondReset.Projects) != 3 {
		t.Fatalf("idempotent 2nd POST /api/reset = (%d, %+v); raw=%s", status, secondReset, string(raw))
	}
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
