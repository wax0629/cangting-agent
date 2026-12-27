package server

import (
	"errors"
	"fmt"
	"net/http"
	"os"
	"path"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/wax0629/cangting-agent/internal/guard"
	"github.com/wax0629/cangting-agent/internal/workspace"
)

const (
	noticeNoCompanyManual  = "notice_company_manual_missing"
	noticeNoManualSummary  = "公司产品手册缺失提示"
	noticeNoManualNoteText = "未找到 company/product-manual.md，本次仅依据项目守则与个人沟通边界审校；请补充公司产品手册或由用户确认无需手册"
	companyManualRuleID    = "company_manual"
	companyManualScopedID  = "company:manual"
)

type projectDocKind int

const (
	projectDocAgentMD projectDocKind = iota + 1
	projectDocSource
	projectDocDeliverable
)

func (s *Server) handleGetProjectDoc(w http.ResponseWriter, r *http.Request) {
	projectID := r.PathValue("id")
	relPath := r.URL.Query().Get("path")

	kind, err := classifyProjectDocPath(relPath)
	if err != nil {
		writeError(w, http.StatusBadRequest, ErrCodeInvalidInput, err.Error())
		return
	}

	res := func() apiResult {
		s.resetMu.RLock()
		defer s.resetMu.RUnlock()

		s.mu.RLock()
		defer s.mu.RUnlock()

		if err := s.ensureExactProjectExistsLocked(projectID); err != nil {
			return apiResult{err: err}
		}

		if kind == projectDocSource || kind == projectDocDeliverable {
			exact, alias, cerr := s.findExactDocPathLocked(projectID, kind, relPath)
			if cerr != nil {
				return apiResult{err: cerr}
			}
			if !exact {
				if alias != "" {
					return apiResult{
						status:  http.StatusBadRequest,
						errCode: ErrCodeInvalidInput,
						errMsg:  fmt.Sprintf("path %q conflicts with %q differing only by case; use exact casing", relPath, alias),
					}
				}
				return apiResult{
					status:  http.StatusNotFound,
					errCode: ErrCodeNotFound,
					errMsg:  fmt.Sprintf("document %q not found in project %q", relPath, projectID),
				}
			}
		}

		content, err := s.mgr.ReadProjectMarkdown(projectID, relPath)
		if err != nil {
			return apiResult{err: err}
		}

		var latestAudit *workspace.FirewallAuditRecord
		if kind == projectDocDeliverable {
			audits, aerr := s.mgr.ReadAudits(projectID)
			if aerr != nil && !errors.Is(aerr, workspace.ErrNotFound) {
				return apiResult{err: aerr}
			}
			if aerr == nil {
				if rec, ok := audits.Records[relPath]; ok {
					evaluated, evalErr := s.evaluateSingleDeliverableAuditLocked(projectID, relPath, content, rec)
					if evalErr != nil {
						return apiResult{err: evalErr}
					}
					latestAudit = &evaluated
				}
			}
		}

		return apiResult{
			status: http.StatusOK,
			payload: ProjectDocResponse{
				Path:        relPath,
				Content:     content,
				Version:     computeContentVersion(content),
				LatestAudit: latestAudit,
			},
		}
	}()
	writeAPIResult(w, res)
}

func (s *Server) handlePutProjectDoc(w http.ResponseWriter, r *http.Request) {
	projectID := r.PathValue("id")
	var req PutProjectDocRequest
	if err := decodeStrictJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, ErrCodeInvalidInput, err.Error())
		return
	}
	if req.Content == nil {
		writeError(w, http.StatusBadRequest, ErrCodeInvalidInput, "content is required")
		return
	}
	kind, err := classifyProjectDocPath(req.Path)
	if err != nil {
		writeError(w, http.StatusBadRequest, ErrCodeInvalidInput, err.Error())
		return
	}
	allowEmpty := kind == projectDocAgentMD
	if err := validatePureMarkdown(*req.Content, allowEmpty); err != nil {
		writeError(w, http.StatusBadRequest, ErrCodeInvalidInput, err.Error())
		return
	}
	content := *req.Content
	expectedVersion := extractExpectedVersion(r, req.ExpectedVersion)

	res := func() apiResult {
		s.resetMu.RLock()
		defer s.resetMu.RUnlock()

		s.mu.Lock()
		defer s.mu.Unlock()

		if err := s.ensureExactProjectExistsLocked(projectID); err != nil {
			return apiResult{err: err}
		}
		proj, err := s.mgr.ReadProject(projectID)
		if err != nil {
			return apiResult{err: err}
		}

		switch kind {
		case projectDocAgentMD:
			if expectedVersion != "" {
				cur, rerr := s.mgr.ReadAgentMD(projectID)
				if rerr != nil && !errors.Is(rerr, workspace.ErrNotFound) {
					return apiResult{err: rerr}
				}
				if curVer := computeContentVersion(cur); curVer != expectedVersion {
					return versionConflictResult("项目记忆 AGENT.md", expectedVersion, curVer)
				}
			}
			if err := s.mgr.WriteAgentMD(projectID, content); err != nil {
				return apiResult{err: err}
			}
			return apiResult{
				status: http.StatusOK,
				payload: ProjectDocResponse{
					Path:        req.Path,
					Content:     content,
					Version:     computeContentVersion(content),
					LatestAudit: nil,
				},
			}

		case projectDocSource:
			exact, alias, cerr := s.findExactDocPathLocked(projectID, projectDocSource, req.Path)
			if cerr != nil {
				return apiResult{err: cerr}
			}
			if !exact && alias != "" {
				return apiResult{
					status:  http.StatusBadRequest,
					errCode: ErrCodeInvalidInput,
					errMsg:  fmt.Sprintf("source path %q conflicts with existing %q differing only by case", req.Path, alias),
				}
			}
			if expectedVersion != "" {
				if !exact {
					return versionConflictResult(req.Path, expectedVersion, "")
				}
				cur, rerr := s.mgr.ReadProjectMarkdown(projectID, req.Path)
				if rerr != nil {
					return apiResult{err: rerr}
				}
				if curVer := computeContentVersion(cur); curVer != expectedVersion {
					return versionConflictResult(req.Path, expectedVersion, curVer)
				}
			}

			people, err := s.readPeopleOrEmptyLocked(projectID)
			if err != nil {
				return apiResult{err: err}
			}
			board, err := s.readBoardOrEmptyLocked(projectID)
			if err != nil {
				return apiResult{err: err}
			}
			sources, err := s.loadProjectSourcesLocked(projectID)
			if err != nil {
				return apiResult{err: err}
			}
			sources[req.Path] = content

			if err := validateAllEvidenceLocked(projectID, proj, people, board, sources); err != nil {
				if isEvidenceBrokenError(err) {
					return apiResult{status: http.StatusConflict, errCode: ErrCodeEvidenceBroken, errMsg: err.Error()}
				}
				return apiResult{status: http.StatusBadRequest, errCode: ErrCodeInvalidInput, errMsg: err.Error()}
			}

			if err := s.mgr.WriteProjectMarkdown(projectID, req.Path, content); err != nil {
				return apiResult{err: err}
			}
			return apiResult{
				status: http.StatusOK,
				payload: ProjectDocResponse{
					Path:        req.Path,
					Content:     content,
					Version:     computeContentVersion(content),
					LatestAudit: nil,
				},
			}

		case projectDocDeliverable:
			people, err := s.readPeopleOrEmptyLocked(projectID)
			if err != nil {
				return apiResult{err: err}
			}
			if _, err := workspace.ValidateDeliverableRelPath(req.Path, people); err != nil {
				return apiResult{status: http.StatusBadRequest, errCode: ErrCodeInvalidInput, errMsg: err.Error()}
			}

			exact, alias, cerr := s.findExactDocPathLocked(projectID, projectDocDeliverable, req.Path)
			if cerr != nil {
				return apiResult{err: cerr}
			}
			if !exact && alias != "" {
				return apiResult{
					status:  http.StatusBadRequest,
					errCode: ErrCodeInvalidInput,
					errMsg:  fmt.Sprintf("deliverable path %q conflicts with existing %q differing only by case", req.Path, alias),
				}
			}
			if err := s.ensureDeliverableBucketCasingLocked(projectID, deliverableBucketFromPath(req.Path)); err != nil {
				return apiResult{err: err}
			}

			var existingContent string
			if exact {
				existingContent, err = s.mgr.ReadProjectMarkdown(projectID, req.Path)
				if err != nil {
					return apiResult{err: err}
				}
			}
			if expectedVersion != "" {
				if !exact {
					return versionConflictResult(req.Path, expectedVersion, "")
				}
				if curVer := computeContentVersion(existingContent); curVer != expectedVersion {
					return versionConflictResult(req.Path, expectedVersion, curVer)
				}
			}

			audits, aerr := s.mgr.ReadAudits(projectID)
			if aerr != nil && !errors.Is(aerr, workspace.ErrNotFound) {
				return apiResult{err: aerr}
			}

			contentChanged := !exact || existingContent != content
			if err := s.mgr.WriteProjectMarkdown(projectID, req.Path, content); err != nil {
				return apiResult{err: err}
			}

			var latestAudit *workspace.FirewallAuditRecord
			if aerr == nil {
				if contentChanged {
					if _, hasOld := audits.Records[req.Path]; hasOld {
						delete(audits.Records, req.Path)
						if saveErr := s.mgr.SaveAudits(projectID, audits); saveErr != nil {
							if exact {
								_ = s.mgr.WriteProjectMarkdown(projectID, req.Path, existingContent)
							} else {
								_ = s.mgr.DeleteProjectMarkdown(projectID, req.Path)
							}
							return apiResult{err: saveErr}
						}
					}
				} else if rec, ok := audits.Records[req.Path]; ok {
					evaluated, evalErr := s.evaluateSingleDeliverableAuditLocked(projectID, req.Path, content, rec)
					if evalErr != nil {
						return apiResult{err: evalErr}
					}
					latestAudit = &evaluated
				}
			}

			return apiResult{
				status: http.StatusOK,
				payload: ProjectDocResponse{
					Path:        req.Path,
					Content:     content,
					Version:     computeContentVersion(content),
					LatestAudit: latestAudit,
				},
			}
		}

		return apiResult{status: http.StatusBadRequest, errCode: ErrCodeInvalidInput, errMsg: "unsupported document kind"}
	}()
	writeAPIResult(w, res)
}

func (s *Server) handleDeleteProjectDoc(w http.ResponseWriter, r *http.Request) {
	projectID := r.PathValue("id")
	relPath := r.URL.Query().Get("path")

	kind, err := classifyProjectDocPath(relPath)
	if err != nil {
		writeError(w, http.StatusBadRequest, ErrCodeInvalidInput, err.Error())
		return
	}
	if kind == projectDocAgentMD {
		writeError(w, http.StatusBadRequest, ErrCodeInvalidInput, "AGENT.md cannot be deleted")
		return
	}

	res := func() apiResult {
		s.resetMu.RLock()
		defer s.resetMu.RUnlock()

		s.mu.Lock()
		defer s.mu.Unlock()

		if err := s.ensureExactProjectExistsLocked(projectID); err != nil {
			return apiResult{err: err}
		}
		proj, err := s.mgr.ReadProject(projectID)
		if err != nil {
			return apiResult{err: err}
		}

		exact, alias, cerr := s.findExactDocPathLocked(projectID, kind, relPath)
		if cerr != nil {
			return apiResult{err: cerr}
		}
		if !exact {
			if alias != "" {
				return apiResult{
					status:  http.StatusBadRequest,
					errCode: ErrCodeInvalidInput,
					errMsg:  fmt.Sprintf("path %q conflicts with %q differing only by case; use exact casing", relPath, alias),
				}
			}
			return apiResult{
				status:  http.StatusNotFound,
				errCode: ErrCodeNotFound,
				errMsg:  fmt.Sprintf("document %q not found in project %q", relPath, projectID),
			}
		}

		switch kind {
		case projectDocSource:
			people, err := s.readPeopleOrEmptyLocked(projectID)
			if err != nil {
				return apiResult{err: err}
			}
			board, err := s.readBoardOrEmptyLocked(projectID)
			if err != nil {
				return apiResult{err: err}
			}
			sources, err := s.loadProjectSourcesLocked(projectID)
			if err != nil {
				return apiResult{err: err}
			}
			delete(sources, relPath)

			if err := validateAllEvidenceLocked(projectID, proj, people, board, sources); err != nil {
				if isEvidenceBrokenError(err) {
					return apiResult{status: http.StatusConflict, errCode: ErrCodeEvidenceBroken, errMsg: err.Error()}
				}
				return apiResult{status: http.StatusBadRequest, errCode: ErrCodeInvalidInput, errMsg: err.Error()}
			}
			if err := s.mgr.DeleteProjectMarkdown(projectID, relPath); err != nil {
				return apiResult{err: err}
			}

			return apiResult{
				status: http.StatusOK,
				payload: DeleteProjectDocResponse{
					Deleted: true,
					Path:    relPath,
				},
			}

		case projectDocDeliverable:
			board, err := s.readBoardOrEmptyLocked(projectID)
			if err != nil {
				return apiResult{err: err}
			}
			var refs []string
			for _, item := range board.Items {
				if item.DeliverablePath == relPath {
					refs = append(refs, item.ID)
				}
			}
			if len(refs) > 0 {
				return apiResult{
					status:  http.StatusConflict,
					errCode: ErrCodeDeliverableReferenced,
					errMsg:  fmt.Sprintf("cannot delete deliverable %q still referenced by board.json item(s): %s", relPath, strings.Join(refs, ", ")),
				}
			}

			backupContent, err := s.mgr.ReadProjectMarkdown(projectID, relPath)
			if err != nil {
				return apiResult{err: err}
			}
			audits, aerr := s.mgr.ReadAudits(projectID)
			hasAudit := false
			if aerr != nil {
				if !errors.Is(aerr, workspace.ErrNotFound) {
					return apiResult{err: aerr}
				}
			} else if audits.Records != nil {
				_, hasAudit = audits.Records[relPath]
			}

			if err := s.mgr.DeleteProjectMarkdown(projectID, relPath); err != nil {
				return apiResult{err: err}
			}
			if hasAudit {
				delete(audits.Records, relPath)
				if saveErr := s.mgr.SaveAudits(projectID, audits); saveErr != nil {
					_ = s.mgr.WriteProjectMarkdown(projectID, relPath, backupContent)
					return apiResult{err: saveErr}
				}
			}
			s.pruneEmptyDeliverableBucketLocked(projectID, deliverableBucketFromPath(relPath))

			return apiResult{
				status: http.StatusOK,
				payload: DeleteProjectDocResponse{
					Deleted: true,
					Path:    relPath,
				},
			}
		}

		return apiResult{status: http.StatusBadRequest, errCode: ErrCodeInvalidInput, errMsg: "unsupported document kind"}
	}()
	writeAPIResult(w, res)
}

func (s *Server) handleReviewDeliverable(w http.ResponseWriter, r *http.Request) {
	projectID := r.PathValue("id")
	var req ReviewDeliverableRequest
	if err := decodeStrictJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, ErrCodeInvalidInput, err.Error())
		return
	}
	kind, err := classifyProjectDocPath(req.Path)
	if err != nil || kind != projectDocDeliverable {
		writeError(w, http.StatusBadRequest, ErrCodeInvalidInput, fmt.Sprintf("invalid deliverable path %q", req.Path))
		return
	}
	if s.reviewer == nil {
		writeError(w, http.StatusServiceUnavailable, ErrCodeModelUnavailable, "outbound firewall reviewer is not configured")
		return
	}

	// Capture isolated workspace facts and reset generation under RLock so the LLM review call runs outside locks.
	s.resetMu.RLock()
	snapResetGen, _, _ := s.resetState()
	s.mu.RLock()
	snap, status, code, msg := s.prepareManualReviewSnapshotLocked(projectID, req.Path)
	s.mu.RUnlock()
	s.resetMu.RUnlock()
	if status != 0 {
		writeError(w, status, code, msg)
		return
	}

	verdict, err := s.reviewer.ReviewDeliverable(r.Context(), snap.input)
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, ErrCodeModelUnavailable, fmt.Sprintf("firewall review failed: %v", err))
		return
	}

	res := func() apiResult {
		s.resetMu.RLock()
		defer s.resetMu.RUnlock()

		curResetGen, _, _ := s.resetState()
		if curResetGen != snapResetGen {
			return apiResult{
				status:  http.StatusConflict,
				errCode: ErrCodeConflict,
				errMsg:  fmt.Sprintf("workspace was reset during firewall review of %q; re-run review on the latest state", req.Path),
			}
		}

		s.mu.Lock()
		defer s.mu.Unlock()

		latestSnap, status, code, msg := s.prepareManualReviewSnapshotLocked(projectID, req.Path)
		if status != 0 {
			if status == http.StatusNotFound || status == http.StatusBadRequest {
				return apiResult{
					status:  http.StatusConflict,
					errCode: ErrCodeConflict,
					errMsg:  fmt.Sprintf("deliverable %q or its context became unavailable during firewall review: %s", req.Path, msg),
				}
			}
			return apiResult{status: status, errCode: code, errMsg: msg}
		}
		if latestSnap.recipientID != snap.recipientID || latestSnap.manualMissing != snap.manualMissing || !reviewInputsEqual(snap.input, latestSnap.input) {
			return apiResult{
				status:  http.StatusConflict,
				errCode: ErrCodeConflict,
				errMsg:  fmt.Sprintf("deliverable %q or workspace rules changed during firewall review; re-run review on the latest state", req.Path),
			}
		}

		record := buildManualAuditRecord(s.now(), latestSnap.recipientID, latestSnap.input, latestSnap.manualMissing, verdict)

		audits, aerr := s.mgr.ReadAudits(projectID)
		if aerr != nil {
			if !errors.Is(aerr, workspace.ErrNotFound) {
				return apiResult{err: aerr}
			}
			audits = workspace.AuditsFile{Records: map[string]workspace.FirewallAuditRecord{}}
		}
		if audits.Records == nil {
			audits.Records = map[string]workspace.FirewallAuditRecord{}
		}
		audits.Records[req.Path] = record

		if err := s.mgr.SaveAudits(projectID, audits); err != nil {
			return apiResult{err: err}
		}

		return apiResult{
			status: http.StatusOK,
			payload: ReviewDeliverableResponse{
				Audit:          record,
				ContentVersion: record.ContentVersion,
			},
		}
	}()
	writeAPIResult(w, res)
}

func (s *Server) evaluateAuditsFileLocked(
	projectID string,
	proj workspace.Project,
	people workspace.PeopleFile,
	agentMD string,
	audits workspace.AuditsFile,
) (workspace.AuditsFile, error) {
	if len(audits.Records) == 0 {
		return workspace.AuditsFile{Records: map[string]workspace.FirewallAuditRecord{}}, nil
	}

	manualMissing := false
	companyManual, err := s.mgr.ReadCompanyManual()
	if err != nil {
		if !errors.Is(err, workspace.ErrNotFound) {
			return workspace.AuditsFile{}, err
		}
		manualMissing = true
	}

	out := make(map[string]workspace.FirewallAuditRecord, len(audits.Records))
	for relPath, rec := range audits.Records {
		content, rerr := s.mgr.ReadProjectMarkdown(projectID, relPath)
		if rerr != nil {
			if errors.Is(rerr, workspace.ErrNotFound) {
				out[relPath] = markAuditStale(rec, "交付草稿文件缺失或已被替换，需重新审校")
				continue
			}
			return workspace.AuditsFile{}, rerr
		}
		out[relPath] = evaluateAuditWithContext(proj, people, agentMD, companyManual, manualMissing, relPath, content, rec)
	}
	return workspace.AuditsFile{Records: out}, nil
}

func (s *Server) evaluateSingleDeliverableAuditLocked(
	projectID, relPath, content string,
	rec workspace.FirewallAuditRecord,
) (workspace.FirewallAuditRecord, error) {
	proj, err := s.mgr.ReadProject(projectID)
	if err != nil {
		return workspace.FirewallAuditRecord{}, err
	}
	people, err := s.readPeopleOrEmptyLocked(projectID)
	if err != nil {
		return workspace.FirewallAuditRecord{}, err
	}
	agentMD, err := s.mgr.ReadAgentMD(projectID)
	if err != nil && !errors.Is(err, workspace.ErrNotFound) {
		return workspace.FirewallAuditRecord{}, err
	}
	manualMissing := false
	companyManual, err := s.mgr.ReadCompanyManual()
	if err != nil {
		if !errors.Is(err, workspace.ErrNotFound) {
			return workspace.FirewallAuditRecord{}, err
		}
		manualMissing = true
	}
	return evaluateAuditWithContext(proj, people, agentMD, companyManual, manualMissing, relPath, content, rec), nil
}

func evaluateAuditWithContext(
	proj workspace.Project,
	people workspace.PeopleFile,
	agentMD string,
	companyManual string,
	manualMissing bool,
	relPath string,
	content string,
	rec workspace.FirewallAuditRecord,
) workspace.FirewallAuditRecord {
	recCopy := rec
	recCopy.Checks = slices.Clone(rec.Checks)
	if recCopy.Checks == nil {
		recCopy.Checks = []workspace.FirewallRuleCheck{}
	}

	recipientID, err := workspace.ValidateDeliverableRelPath(relPath, people)
	if err != nil {
		return markAuditStale(recCopy, "草稿接收人档案或路径已变更，需重新审校")
	}

	in := guard.FirewallReviewInput{
		CompanyManual:     companyManual,
		ProjectID:         proj.ID,
		ProjectName:       proj.Name,
		ClientOrg:         proj.ClientOrg,
		PartnerOrg:        proj.PartnerOrg,
		ProjectSummary:    proj.Summary,
		AgentMD:           agentMD,
		ProjectGuardrails: cloneRuleItems(proj.Guardrails),
		DeliverablePath:   relPath,
		CandidateMarkdown: content,
	}
	if recipientID != "" {
		person, ok := findPersonByID(people, recipientID)
		if !ok {
			return markAuditStale(recCopy, "草稿对应接收人档案已变更，需重新审校")
		}
		cloned := clonePerson(person)
		in.Recipient = &cloned
		in.RoleTips = workspace.DefaultRoleTips(cloned.Role)
	}

	liveDigest := guard.ComputeFirewallInputDigest(in, manualMissing)
	if recCopy.InputDigest == "" || recCopy.InputDigest != liveDigest {
		return markAuditStale(recCopy, "草稿正文或适用审校规则已变更，需重新审校")
	}
	recCopy.Stale = false
	recCopy.StaleReason = ""
	return recCopy
}

func markAuditStale(rec workspace.FirewallAuditRecord, reason string) workspace.FirewallAuditRecord {
	rec.Checks = slices.Clone(rec.Checks)
	if rec.Checks == nil {
		rec.Checks = []workspace.FirewallRuleCheck{}
	}
	rec.Stale = true
	rec.StaleReason = reason
	return rec
}

type manualReviewSnapshot struct {
	recipientID   string
	manualMissing bool
	input         guard.FirewallReviewInput
}

func (s *Server) prepareManualReviewSnapshotLocked(projectID, relPath string) (manualReviewSnapshot, int, string, string) {
	if err := s.ensureExactProjectExistsLocked(projectID); err != nil {
		return manualReviewSnapshot{}, mapErrStatus(err), mapErrCode(err), err.Error()
	}
	proj, err := s.mgr.ReadProject(projectID)
	if err != nil {
		return manualReviewSnapshot{}, mapErrStatus(err), mapErrCode(err), err.Error()
	}
	people, err := s.readPeopleOrEmptyLocked(projectID)
	if err != nil {
		return manualReviewSnapshot{}, mapErrStatus(err), mapErrCode(err), err.Error()
	}
	recipientID, err := workspace.ValidateDeliverableRelPath(relPath, people)
	if err != nil {
		return manualReviewSnapshot{}, http.StatusBadRequest, ErrCodeInvalidInput, err.Error()
	}
	exact, alias, cerr := s.findExactDocPathLocked(projectID, projectDocDeliverable, relPath)
	if cerr != nil {
		return manualReviewSnapshot{}, mapErrStatus(cerr), mapErrCode(cerr), cerr.Error()
	}
	if !exact {
		if alias != "" {
			return manualReviewSnapshot{}, http.StatusBadRequest, ErrCodeInvalidInput, fmt.Sprintf("path %q conflicts with %q differing only by case; use exact casing", relPath, alias)
		}
		return manualReviewSnapshot{}, http.StatusNotFound, ErrCodeNotFound, fmt.Sprintf("deliverable %q not found in project %q", relPath, projectID)
	}

	content, err := s.mgr.ReadProjectMarkdown(projectID, relPath)
	if err != nil {
		return manualReviewSnapshot{}, mapErrStatus(err), mapErrCode(err), err.Error()
	}

	manualMissing := false
	companyManual, err := s.mgr.ReadCompanyManual()
	if err != nil {
		if !errors.Is(err, workspace.ErrNotFound) {
			return manualReviewSnapshot{}, mapErrStatus(err), mapErrCode(err), err.Error()
		}
		manualMissing = true
	}

	agentMD, err := s.mgr.ReadAgentMD(projectID)
	if err != nil && !errors.Is(err, workspace.ErrNotFound) {
		return manualReviewSnapshot{}, mapErrStatus(err), mapErrCode(err), err.Error()
	}

	in := guard.FirewallReviewInput{
		CompanyManual:     companyManual,
		ProjectID:         proj.ID,
		ProjectName:       proj.Name,
		ClientOrg:         proj.ClientOrg,
		PartnerOrg:        proj.PartnerOrg,
		ProjectSummary:    proj.Summary,
		AgentMD:           agentMD,
		ProjectGuardrails: cloneRuleItems(proj.Guardrails),
		DeliverablePath:   relPath,
		CandidateMarkdown: content,
	}

	if recipientID != "" {
		person, ok := findPersonByID(people, recipientID)
		if !ok {
			return manualReviewSnapshot{}, http.StatusBadRequest, ErrCodeInvalidInput, fmt.Sprintf("unknown person id %q", recipientID)
		}
		cloned := clonePerson(person)
		in.Recipient = &cloned
		in.RoleTips = workspace.DefaultRoleTips(cloned.Role)
	}

	return manualReviewSnapshot{
		recipientID:   recipientID,
		manualMissing: manualMissing,
		input:         in,
	}, 0, "", ""
}

func buildManualAuditRecord(
	now time.Time,
	recipientID string,
	in guard.FirewallReviewInput,
	manualMissing bool,
	verdict guard.FirewallVerdict,
) workspace.FirewallAuditRecord {
	redlineIDs := map[string]struct{}{
		companyManualRuleID:   {},
		companyManualScopedID: {},
	}
	guidelineCandidates := make(map[string]struct{})
	for _, r := range in.ProjectGuardrails {
		if r.ID == "" {
			continue
		}
		switch r.Level {
		case workspace.RuleLevelRedline:
			redlineIDs[r.ID] = struct{}{}
			redlineIDs["project:"+r.ID] = struct{}{}
		case workspace.RuleLevelGuideline:
			guidelineCandidates[r.ID] = struct{}{}
			guidelineCandidates["project:"+r.ID] = struct{}{}
		}
	}
	if in.Recipient != nil {
		for _, r := range in.Recipient.Boundaries {
			if r.ID == "" {
				continue
			}
			switch r.Level {
			case workspace.RuleLevelRedline:
				redlineIDs[r.ID] = struct{}{}
				redlineIDs["recipient:"+r.ID] = struct{}{}
			case workspace.RuleLevelGuideline:
				guidelineCandidates[r.ID] = struct{}{}
				guidelineCandidates["recipient:"+r.ID] = struct{}{}
			}
		}
	}
	isGuidelineOnly := func(ruleID string) bool {
		if _, isRedline := redlineIDs[ruleID]; isRedline {
			return false
		}
		_, isGuideline := guidelineCandidates[ruleID]
		return isGuideline
	}

	passed := verdict.Passed
	checks := make([]workspace.FirewallRuleCheck, 0, len(verdict.Checks)+len(verdict.Violations)+1)
	checkIndices := make(map[string][]int, len(verdict.Checks))
	hasManualNotice := false

	for _, chk := range verdict.Checks {
		idx := len(checks)
		checks = append(checks, chk)
		if chk.RuleID != "" {
			checkIndices[chk.RuleID] = append(checkIndices[chk.RuleID], idx)
		}
		if chk.RuleID == noticeNoCompanyManual {
			hasManualNotice = true
		}
		if !chk.Passed && !isGuidelineOnly(chk.RuleID) {
			passed = false
		}
	}

	for _, v := range verdict.Violations {
		ruleID := strings.TrimSpace(v.RuleID)
		level := resolveManualViolationLevel(ruleID, v.Level, redlineIDs)
		if level == workspace.RuleLevelRedline {
			passed = false
		}

		reason := strings.TrimSpace(v.Reason)
		excerpt := strings.TrimSpace(v.Excerpt)
		suggestion := strings.TrimSpace(v.Suggestion)

		if indices := checkIndices[ruleID]; len(indices) > 0 {
			targetIdx := indices[0]
			for _, idx := range indices {
				if !checks[idx].Passed {
					targetIdx = idx
					break
				}
			}
			if level == workspace.RuleLevelRedline {
				checks[targetIdx].Passed = false
			}
			if strings.TrimSpace(checks[targetIdx].RuleSummary) == "" && reason != "" {
				checks[targetIdx].RuleSummary = reason
			}
			checks[targetIdx].Note = mergeViolationNote(checks[targetIdx].RuleSummary, checks[targetIdx].Note, reason, excerpt, suggestion)
			continue
		}

		idx := len(checks)
		checks = append(checks, workspace.FirewallRuleCheck{
			RuleID:      ruleID,
			RuleSummary: reason,
			Passed:      level == workspace.RuleLevelGuideline,
			Note:        mergeViolationNote(reason, "", reason, excerpt, suggestion),
		})
		if ruleID != "" {
			checkIndices[ruleID] = append(checkIndices[ruleID], idx)
		}
	}

	if manualMissing && !hasManualNotice {
		checks = append(checks, workspace.FirewallRuleCheck{
			RuleID:      noticeNoCompanyManual,
			RuleSummary: noticeNoManualSummary,
			Passed:      true,
			Note:        noticeNoManualNoteText,
		})
	}

	if !passed && len(checks) == 0 {
		checks = append(checks, workspace.FirewallRuleCheck{
			RuleID:      "firewall_verdict",
			RuleSummary: "防火墙审校判定未通过",
			Passed:      false,
		})
	}

	return workspace.FirewallAuditRecord{
		CheckedAt:      now.UTC().Format(time.RFC3339),
		RecipientID:    recipientID,
		InputDigest:    guard.ComputeFirewallInputDigest(in, manualMissing),
		ContentVersion: computeContentVersion(in.CandidateMarkdown),
		Passed:         passed,
		Checks:         checks,
	}
}

func resolveManualViolationLevel(ruleID string, raw workspace.RuleLevel, redlineIDs map[string]struct{}) workspace.RuleLevel {
	if _, isRedline := redlineIDs[ruleID]; isRedline {
		return workspace.RuleLevelRedline
	}
	if workspace.RuleLevel(strings.ToLower(strings.TrimSpace(string(raw)))) == workspace.RuleLevelGuideline {
		return workspace.RuleLevelGuideline
	}
	return workspace.RuleLevelRedline
}

func mergeViolationNote(summary, existingNote, reason, excerpt, suggestion string) string {
	parts := make([]string, 0, 4)
	if base := strings.TrimSpace(existingNote); base != "" {
		parts = append(parts, base)
	}
	combined := summary + "\n" + existingNote
	if reason != "" && !strings.Contains(combined, reason) {
		parts = append(parts, "reason: "+reason)
	}
	if excerpt != "" && !strings.Contains(combined, excerpt) {
		parts = append(parts, fmt.Sprintf("excerpt: %q", excerpt))
	}
	if suggestion != "" && !strings.Contains(combined, suggestion) {
		parts = append(parts, "suggestion: "+suggestion)
	}
	return strings.Join(parts, " | ")
}

func deliverableBucketFromPath(relPath string) string {
	parts := strings.Split(relPath, "/")
	if len(parts) == 3 {
		return parts[1]
	}
	return ""
}

// ensureDeliverableBucketCasingLocked prevents case-insensitive filesystems from reusing
// a stale empty directory whose casing differs from the current person_id bucket.
func (s *Server) ensureDeliverableBucketCasingLocked(projectID, bucket string) error {
	if bucket == "" {
		return nil
	}
	delivDir, err := s.mgr.ResolvePath(path.Join("projects", projectID, "deliverables"))
	if err != nil {
		return err
	}
	entries, err := os.ReadDir(delivDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("server: read deliverables dir: %w", err)
	}
	for _, entry := range entries {
		name := entry.Name()
		if name == bucket {
			return nil
		}
		if strings.EqualFold(name, bucket) {
			stalePath, rerr := s.mgr.ResolvePath(path.Join("projects", projectID, "deliverables", name))
			if rerr != nil {
				return rerr
			}
			//nolint:gosec // Path is canonicalized and confined within workspace root by workspace.Manager.ResolvePath.
			if remErr := os.Remove(stalePath); remErr == nil || errors.Is(remErr, os.ErrNotExist) {
				return nil
			}
			return fmt.Errorf("%w: deliverable bucket %q conflicts with existing %q differing only by case", workspace.ErrInvalidInput, bucket, name)
		}
	}
	return nil
}

func (s *Server) pruneEmptyDeliverableBucketLocked(projectID, bucket string) {
	if bucket == "" {
		return
	}
	bucketPath, err := s.mgr.ResolvePath(path.Join("projects", projectID, "deliverables", bucket))
	if err != nil {
		return
	}
	//nolint:gosec // Path is canonicalized and confined within workspace root by workspace.Manager.ResolvePath.
	_ = os.Remove(bucketPath)
}

func validateAllEvidenceLocked(
	projectID string,
	proj workspace.Project,
	people workspace.PeopleFile,
	board workspace.BoardFile,
	sources map[string]string,
) error {
	if err := workspace.ValidateProject(proj, people, sources); err != nil {
		return err
	}
	if err := workspace.ValidatePeople(people, sources); err != nil {
		return err
	}
	if err := workspace.ValidateBoardForProject(projectID, board, people, sources); err != nil {
		return err
	}
	return nil
}

func (s *Server) findExactDocPathLocked(projectID string, kind projectDocKind, relPath string) (exact bool, alias string, err error) {
	var entries []workspace.FileEntry
	switch kind {
	case projectDocSource:
		entries, err = s.mgr.ListSources(projectID)
	case projectDocDeliverable:
		entries, err = s.mgr.ListDeliverables(projectID)
	default:
		return false, "", nil
	}
	if err != nil {
		return false, "", err
	}

	for _, entry := range entries {
		if entry.RelPath == relPath {
			return true, "", nil
		}
		if alias == "" && strings.EqualFold(entry.RelPath, relPath) {
			alias = entry.RelPath
		}
	}
	return false, alias, nil
}

func (s *Server) readBoardOrEmptyLocked(projectID string) (workspace.BoardFile, error) {
	board, err := s.mgr.ReadBoard(projectID)
	if err != nil {
		if errors.Is(err, workspace.ErrNotFound) {
			return workspace.BoardFile{Items: []workspace.BoardItem{}}, nil
		}
		return workspace.BoardFile{}, err
	}
	return board, nil
}

func classifyProjectDocPath(relPath string) (projectDocKind, error) {
	if relPath == "" ||
		strings.TrimSpace(relPath) != relPath ||
		strings.ContainsAny(relPath, "\\\x00") ||
		strings.HasPrefix(relPath, "/") ||
		strings.Contains(relPath, "..") ||
		path.Clean(relPath) != relPath {
		return 0, fmt.Errorf("invalid document path %q", relPath)
	}

	parts := strings.Split(relPath, "/")
	switch len(parts) {
	case 1:
		if parts[0] == "AGENT.md" {
			return projectDocAgentMD, nil
		}
	case 2:
		if parts[0] == "sources" && isValidDocMarkdownFilename(parts[1]) {
			return projectDocSource, nil
		}
	case 3:
		if parts[0] == "deliverables" && isSafeDocSegment(parts[1]) && isValidDocMarkdownFilename(parts[2]) {
			return projectDocDeliverable, nil
		}
	}
	return 0, fmt.Errorf("document path %q must be AGENT.md, sources/<name>.md, or deliverables/<bucket>/<name>.md", relPath)
}

func isSafeDocSegment(seg string) bool {
	return seg != "" &&
		seg != "." &&
		seg != ".." &&
		!strings.HasPrefix(seg, ".") &&
		strings.TrimSpace(seg) == seg &&
		!strings.ContainsAny(seg, "/\\\x00") &&
		!strings.Contains(seg, "..")
}

func isValidDocMarkdownFilename(name string) bool {
	if name == "" ||
		strings.HasPrefix(name, ".") ||
		strings.IndexByte(name, 0) >= 0 ||
		!utf8.ValidString(name) ||
		strings.TrimSpace(name) != name ||
		strings.ContainsAny(name, "/\\") ||
		strings.Contains(name, "..") {
		return false
	}
	if !strings.HasSuffix(name, ".md") {
		return false
	}
	stem := strings.TrimSuffix(name, ".md")
	return strings.TrimSpace(stem) != "" && stem != "."
}

func mapErrStatus(err error) int {
	switch {
	case errors.Is(err, workspace.ErrNotFound):
		return http.StatusNotFound
	case errors.Is(err, workspace.ErrAlreadyExists):
		return http.StatusConflict
	case isValidationInputError(err):
		return http.StatusBadRequest
	default:
		return http.StatusInternalServerError
	}
}

func mapErrCode(err error) string {
	switch {
	case errors.Is(err, workspace.ErrNotFound):
		return ErrCodeNotFound
	case errors.Is(err, workspace.ErrAlreadyExists):
		return ErrCodeConflict
	case isValidationInputError(err):
		return ErrCodeInvalidInput
	default:
		return ErrCodeInternal
	}
}

func findPersonByID(pf workspace.PeopleFile, id string) (workspace.Person, bool) {
	for _, p := range pf.People {
		if p.ID == id {
			return p, true
		}
	}
	return workspace.Person{}, false
}

func clonePerson(p workspace.Person) workspace.Person {
	if p.Concerns == nil {
		p.Concerns = []string{}
	} else {
		p.Concerns = slices.Clone(p.Concerns)
	}
	p.Boundaries = cloneRuleItems(p.Boundaries)
	return p
}

func cloneRuleItems(items []workspace.RuleItem) []workspace.RuleItem {
	if items == nil {
		return []workspace.RuleItem{}
	}
	out := make([]workspace.RuleItem, len(items))
	for i, item := range items {
		if item.Evidence == nil {
			item.Evidence = []workspace.EvidenceRef{}
		} else {
			item.Evidence = slices.Clone(item.Evidence)
		}
		out[i] = item
	}
	return out
}

func reviewInputsEqual(a, b guard.FirewallReviewInput) bool {
	if a.CompanyManual != b.CompanyManual ||
		a.ProjectID != b.ProjectID ||
		a.ProjectName != b.ProjectName ||
		a.ClientOrg != b.ClientOrg ||
		a.PartnerOrg != b.PartnerOrg ||
		a.ProjectSummary != b.ProjectSummary ||
		a.AgentMD != b.AgentMD ||
		a.DeliverablePath != b.DeliverablePath ||
		a.CandidateMarkdown != b.CandidateMarkdown ||
		!slices.Equal(a.RoleTips, b.RoleTips) ||
		!ruleItemsEqual(a.ProjectGuardrails, b.ProjectGuardrails) {
		return false
	}
	if (a.Recipient == nil) != (b.Recipient == nil) {
		return false
	}
	if a.Recipient != nil {
		return personsEqual(*a.Recipient, *b.Recipient)
	}
	return true
}

func personsEqual(a, b workspace.Person) bool {
	return a.ID == b.ID &&
		a.Name == b.Name &&
		a.Org == b.Org &&
		a.Role == b.Role &&
		a.Title == b.Title &&
		slices.Equal(a.Concerns, b.Concerns) &&
		ruleItemsEqual(a.Boundaries, b.Boundaries)
}

func ruleItemsEqual(a, b []workspace.RuleItem) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].ID != b[i].ID ||
			a[i].Level != b[i].Level ||
			a[i].Content != b[i].Content ||
			!slices.Equal(a[i].Evidence, b[i].Evidence) {
			return false
		}
	}
	return true
}
