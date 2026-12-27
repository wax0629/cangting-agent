package server

import (
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/wax0629/cangting-agent/internal/workspace"
)

func (s *Server) handlePatchProject(w http.ResponseWriter, r *http.Request) {
	projectID := r.PathValue("id")
	var req PatchProjectRequest
	if err := decodeStrictJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, ErrCodeInvalidInput, err.Error())
		return
	}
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
		if expectedVersion != "" {
			if curVer := workspace.ProjectVersion(proj); !versionConditionMatches(expectedVersion, curVer, true) {
				return versionConflictResult("项目卡", expectedVersion, curVer)
			}
		}
		people, err := s.readPeopleOrEmptyLocked(projectID)
		if err != nil {
			return apiResult{err: err}
		}
		sources, err := s.loadProjectSourcesLocked(projectID)
		if err != nil {
			return apiResult{err: err}
		}

		if req.Name != nil {
			proj.Name = *req.Name
		}
		if req.ClientOrg != nil {
			proj.ClientOrg = *req.ClientOrg
		}
		if req.PartnerOrg != nil {
			proj.PartnerOrg = *req.PartnerOrg
		}
		if req.Status != nil {
			proj.Status = *req.Status
		}
		if req.Stage != nil {
			proj.Stage = *req.Stage
		}
		if req.Summary != nil {
			proj.Summary = *req.Summary
		}
		if req.Workstreams != nil {
			proj.Workstreams = slices.Clone(*req.Workstreams)
		}
		if req.Conflicts != nil {
			proj.Conflicts = slices.Clone(*req.Conflicts)
		}
		if req.Guardrails != nil {
			proj.Guardrails = slices.Clone(*req.Guardrails)
		}

		if err := workspace.ValidateProject(proj, people, sources); err != nil {
			return apiResult{status: http.StatusBadRequest, errCode: ErrCodeInvalidInput, errMsg: err.Error()}
		}
		if err := s.mgr.SaveProject(projectID, proj); err != nil {
			return apiResult{err: err}
		}
		saved, err := s.mgr.ReadProject(projectID)
		if err != nil {
			return apiResult{err: err}
		}

		return apiResult{
			status: http.StatusOK,
			payload: ProjectResponse{
				Project:            saved,
				Version:            workspace.ProjectVersion(saved),
				CardUpdateVersions: cardUpdateVersionsMap(saved.CardUpdates),
			},
		}
	}()
	writeAPIResult(w, res)
}

func (s *Server) handleCardUpdateDecision(w http.ResponseWriter, r *http.Request) {
	projectID := r.PathValue("id")
	updateID := r.PathValue("updateID")

	var req CardUpdateDecisionRequest
	if err := decodeStrictJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, ErrCodeInvalidInput, err.Error())
		return
	}
	if req.Status != workspace.CardUpdateStatusConfirmed && req.Status != workspace.CardUpdateStatusDismissed {
		writeError(w, http.StatusBadRequest, ErrCodeInvalidInput, `status must be "confirmed" or "dismissed"`)
		return
	}
	expectedVersion := extractExpectedVersion(r, req.ExpectedVersion)
	expectedItemVersion := strings.TrimSpace(req.ExpectedItemVersion)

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
		if expectedVersion != "" {
			if curVer := workspace.ProjectVersion(proj); !versionConditionMatches(expectedVersion, curVer, true) {
				return versionConflictResult("项目卡", expectedVersion, curVer)
			}
		}
		people, err := s.readPeopleOrEmptyLocked(projectID)
		if err != nil {
			return apiResult{err: err}
		}
		sources, err := s.loadProjectSourcesLocked(projectID)
		if err != nil {
			return apiResult{err: err}
		}

		foundIdx := -1
		for i := range proj.CardUpdates {
			if proj.CardUpdates[i].ID == updateID {
				foundIdx = i
				break
			}
		}
		if foundIdx < 0 {
			return apiResult{
				status:  http.StatusNotFound,
				errCode: ErrCodeNotFound,
				errMsg:  fmt.Sprintf("card update %q not found in project %q", updateID, projectID),
			}
		}
		if expectedItemVersion != "" {
			if curItemVer := workspace.CardUpdateVersion(proj.CardUpdates[foundIdx]); curItemVer != expectedItemVersion {
				return versionConflictResult("该条项目卡更新建议", expectedItemVersion, curItemVer)
			}
		}

		proj.CardUpdates[foundIdx].Status = req.Status
		if err := workspace.ValidateProject(proj, people, sources); err != nil {
			return apiResult{status: http.StatusBadRequest, errCode: ErrCodeInvalidInput, errMsg: err.Error()}
		}
		if err := s.mgr.SaveProject(projectID, proj); err != nil {
			return apiResult{err: err}
		}
		saved, err := s.mgr.ReadProject(projectID)
		if err != nil {
			return apiResult{err: err}
		}

		return apiResult{
			status: http.StatusOK,
			payload: ProjectResponse{
				Project:            saved,
				Version:            workspace.ProjectVersion(saved),
				CardUpdateVersions: cardUpdateVersionsMap(saved.CardUpdates),
			},
		}
	}()
	writeAPIResult(w, res)
}

func (s *Server) handlePutPeople(w http.ResponseWriter, r *http.Request) {
	projectID := r.PathValue("id")
	var req PutPeopleRequest
	if err := decodeStrictJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, ErrCodeInvalidInput, err.Error())
		return
	}
	if req.People == nil {
		writeError(w, http.StatusBadRequest, ErrCodeInvalidInput, "people list is required")
		return
	}
	expectedVersion := extractExpectedVersion(r, req.ExpectedVersion)

	candidate := workspace.PeopleFile{People: slices.Clone(*req.People)}

	res := func() apiResult {
		s.resetMu.RLock()
		defer s.resetMu.RUnlock()

		s.mu.Lock()
		defer s.mu.Unlock()

		if err := s.ensureExactProjectExistsLocked(projectID); err != nil {
			return apiResult{err: err}
		}
		if expectedVersion != "" {
			curPeople, perr := s.readPeopleOrEmptyLocked(projectID)
			if perr != nil {
				return apiResult{err: perr}
			}
			if curVer := workspace.PeopleVersion(curPeople); !versionConditionMatches(expectedVersion, curVer, true) {
				return versionConflictResult("人物档案", expectedVersion, curVer)
			}
		}
		proj, err := s.mgr.ReadProject(projectID)
		if err != nil {
			return apiResult{err: err}
		}
		sources, err := s.loadProjectSourcesLocked(projectID)
		if err != nil {
			return apiResult{err: err}
		}
		if err := workspace.ValidatePeople(candidate, sources); err != nil {
			return apiResult{status: http.StatusBadRequest, errCode: ErrCodeInvalidInput, errMsg: err.Error()}
		}
		if err := checkCaseFoldPersonIDs(candidate); err != nil {
			return apiResult{status: http.StatusBadRequest, errCode: ErrCodeInvalidInput, errMsg: err.Error()}
		}
		if conflictMsg, err := s.checkPeopleReferencesLocked(projectID, proj, candidate); err != nil {
			return apiResult{err: err}
		} else if conflictMsg != "" {
			return apiResult{status: http.StatusConflict, errCode: ErrCodeConflict, errMsg: conflictMsg}
		}

		if err := s.mgr.SavePeople(projectID, candidate); err != nil {
			return apiResult{err: err}
		}
		saved, err := s.mgr.ReadPeople(projectID)
		if err != nil {
			return apiResult{err: err}
		}

		return apiResult{
			status: http.StatusOK,
			payload: PutPeopleResponse{
				People:  saved.People,
				Version: workspace.PeopleVersion(saved),
			},
		}
	}()
	writeAPIResult(w, res)
}

func (s *Server) handlePutBoard(w http.ResponseWriter, r *http.Request) {
	projectID := r.PathValue("id")
	var req PutBoardRequest
	if err := decodeStrictJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, ErrCodeInvalidInput, err.Error())
		return
	}
	if req.Items == nil {
		writeError(w, http.StatusBadRequest, ErrCodeInvalidInput, "items list is required")
		return
	}
	expectedVersion := extractExpectedVersion(r, req.ExpectedVersion)

	res := func() apiResult {
		s.resetMu.RLock()
		defer s.resetMu.RUnlock()

		s.mu.Lock()
		defer s.mu.Unlock()

		if err := s.ensureExactProjectExistsLocked(projectID); err != nil {
			return apiResult{err: err}
		}
		oldBoard, err := s.mgr.ReadBoard(projectID)
		if err != nil {
			return apiResult{err: err}
		}
		if expectedVersion != "" {
			if curVer := workspace.BoardVersion(oldBoard); !versionConditionMatches(expectedVersion, curVer, true) {
				return versionConflictResult("推进看板", expectedVersion, curVer)
			}
		}
		people, err := s.readPeopleOrEmptyLocked(projectID)
		if err != nil {
			return apiResult{err: err}
		}
		sources, err := s.loadProjectSourcesLocked(projectID)
		if err != nil {
			return apiResult{err: err}
		}

		candidate := applyUserBoardResolutionLocks(oldBoard, workspace.BoardFile{Items: slices.Clone(*req.Items)})
		if msg, err := s.checkTransferredBoardItemsLocked(projectID, oldBoard, candidate); err != nil {
			return apiResult{err: err}
		} else if msg != "" {
			return apiResult{status: http.StatusBadRequest, errCode: ErrCodeInvalidInput, errMsg: msg}
		}
		if err := workspace.ValidateBoardForProject(projectID, candidate, people, sources); err != nil {
			return apiResult{status: http.StatusBadRequest, errCode: ErrCodeInvalidInput, errMsg: err.Error()}
		}
		for _, item := range candidate.Items {
			if item.DeliverablePath == "" {
				continue
			}
			exact, alias, cerr := s.findExactDocPathLocked(projectID, projectDocDeliverable, item.DeliverablePath)
			if cerr != nil {
				return apiResult{err: cerr}
			}
			if !exact {
				if alias != "" {
					return apiResult{
						status:  http.StatusBadRequest,
						errCode: ErrCodeInvalidInput,
						errMsg:  fmt.Sprintf("board item %q deliverable_path %q conflicts with %q differing only by case", item.ID, item.DeliverablePath, alias),
					}
				}
				return apiResult{
					status:  http.StatusBadRequest,
					errCode: ErrCodeInvalidInput,
					errMsg:  fmt.Sprintf("board item %q deliverable_path %q does not exist in project %q", item.ID, item.DeliverablePath, projectID),
				}
			}
		}
		if err := s.mgr.SaveBoard(projectID, candidate); err != nil {
			return apiResult{err: err}
		}
		saved, err := s.mgr.ReadBoard(projectID)
		if err != nil {
			return apiResult{err: err}
		}

		return apiResult{
			status: http.StatusOK,
			payload: PutBoardResponse{
				Items:   saved.Items,
				Version: workspace.BoardVersion(saved),
			},
		}
	}()
	writeAPIResult(w, res)
}

func (s *Server) handleTransferBoardItem(w http.ResponseWriter, r *http.Request) {
	projectID := r.PathValue("id")
	itemID := r.PathValue("itemID")

	var req TransferBoardItemRequest
	if err := decodeOptionalStrictJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, ErrCodeInvalidInput, err.Error())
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
		fromBoard, err := s.mgr.ReadBoard(projectID)
		if err != nil {
			return apiResult{err: err}
		}
		srcItem, ok := findBoardItemByID(fromBoard.Items, itemID)
		if !ok {
			return apiResult{
				status:  http.StatusNotFound,
				errCode: ErrCodeNotFound,
				errMsg:  fmt.Sprintf("board item %q not found in project %q", itemID, projectID),
			}
		}
		if srcItem.CrossProject == nil {
			return apiResult{
				status:  http.StatusBadRequest,
				errCode: ErrCodeInvalidInput,
				errMsg:  fmt.Sprintf("board item %q is not marked as cross-project", itemID),
			}
		}

		targetProjectID := strings.TrimSpace(req.TargetProjectID)
		if targetProjectID == "" {
			targetProjectID = strings.TrimSpace(srcItem.CrossProject.TargetProjectID)
		}
		if targetProjectID == "" {
			return apiResult{status: http.StatusBadRequest, errCode: ErrCodeInvalidInput, errMsg: "target_project_id is required"}
		}
		if srcItem.CrossProject.TargetProjectID != "" && srcItem.CrossProject.TargetProjectID != targetProjectID {
			return apiResult{
				status:  http.StatusBadRequest,
				errCode: ErrCodeInvalidInput,
				errMsg:  fmt.Sprintf("board item %q targets project %q, not %q", itemID, srcItem.CrossProject.TargetProjectID, targetProjectID),
			}
		}
		if projectID == targetProjectID {
			return apiResult{
				status:  http.StatusBadRequest,
				errCode: ErrCodeInvalidInput,
				errMsg:  fmt.Sprintf("source and target project must differ (%q)", projectID),
			}
		}
		if err := s.ensureExactProjectExistsLocked(targetProjectID); err != nil {
			return apiResult{err: err}
		}

		targetItem, err := s.mgr.TransferBoardItem(projectID, itemID, targetProjectID)
		if err != nil {
			if errors.Is(err, workspace.ErrAlreadyTransferred) {
				repairedFromBoard, fromErr := s.mgr.ReadBoard(projectID)
				if fromErr != nil {
					return apiResult{err: fromErr}
				}
				repairedSrc, found := findBoardItemByID(repairedFromBoard.Items, itemID)
				if !found {
					repairedSrc = srcItem
				}
				toBoard, toErr := s.mgr.ReadBoard(targetProjectID)
				if toErr != nil {
					return apiResult{err: toErr}
				}
				existingTarget := workspace.FindTransferredTargetItem(toBoard.Items, projectID, itemID)
				return apiResult{
					status: http.StatusOK,
					payload: TransferBoardItemResponse{
						SourceItem:     repairedSrc,
						TargetItem:     existingTarget,
						AlreadyApplied: true,
					},
				}
			}
			return apiResult{err: err}
		}

		updatedFromBoard, err := s.mgr.ReadBoard(projectID)
		if err != nil {
			return apiResult{err: err}
		}
		updatedSrc, ok := findBoardItemByID(updatedFromBoard.Items, itemID)
		if !ok {
			updatedSrc = srcItem
		}

		targetCopy := targetItem
		return apiResult{
			status: http.StatusOK,
			payload: TransferBoardItemResponse{
				SourceItem:     updatedSrc,
				TargetItem:     &targetCopy,
				AlreadyApplied: false,
			},
		}
	}()
	writeAPIResult(w, res)
}

func applyUserBoardResolutionLocks(oldBoard, candidate workspace.BoardFile) workspace.BoardFile {
	oldByID := make(map[string]workspace.BoardItem, len(oldBoard.Items))
	for _, item := range oldBoard.Items {
		oldByID[item.ID] = item
	}

	items := slices.Clone(candidate.Items)
	for i := range items {
		if items[i].Column != workspace.BoardColumnResolved {
			items[i].ResolvedByUser = false
			continue
		}
		old, existed := oldByID[items[i].ID]
		if !existed || old.Column != workspace.BoardColumnResolved {
			items[i].ResolvedByUser = true
			continue
		}
		items[i].ResolvedByUser = old.ResolvedByUser || items[i].ResolvedByUser
	}
	return workspace.BoardFile{Items: items}
}

func checkCaseFoldPersonIDs(pf workspace.PeopleFile) error {
	seenFold := make(map[string]string, len(pf.People))
	for i, p := range pf.People {
		fold := strings.ToLower(p.ID)
		if prev, dup := seenFold[fold]; dup {
			return fmt.Errorf("people[%d].id %q conflicts case-insensitively with existing person id %q", i, p.ID, prev)
		}
		seenFold[fold] = p.ID
	}
	return nil
}

func (s *Server) checkPeopleReferencesLocked(projectID string, proj workspace.Project, candidate workspace.PeopleFile) (string, error) {
	nextIDs := make(map[string]struct{}, len(candidate.People))
	for _, p := range candidate.People {
		nextIDs[p.ID] = struct{}{}
	}

	for _, conflict := range proj.Conflicts {
		for _, side := range conflict.Sides {
			if _, ok := nextIDs[side.PersonID]; !ok {
				return fmt.Sprintf("cannot remove person %q still referenced by project.json conflict %q", side.PersonID, conflict.ID), nil
			}
		}
	}

	board, err := s.mgr.ReadBoard(projectID)
	if err != nil && !errors.Is(err, workspace.ErrNotFound) {
		return "", err
	}
	if err == nil {
		for _, item := range board.Items {
			if item.TargetPersonID != "" {
				if _, ok := nextIDs[item.TargetPersonID]; !ok {
					return fmt.Sprintf("cannot remove person %q still referenced by board.json item %q target_person_id", item.TargetPersonID, item.ID), nil
				}
			}
			if item.DeliverablePath != "" {
				if _, verr := workspace.ValidateDeliverableRelPath(item.DeliverablePath, candidate); verr != nil {
					return fmt.Sprintf("cannot remove person still referenced by board.json item %q deliverable_path %q: %v", item.ID, item.DeliverablePath, verr), nil
				}
			}
		}
	}

	deliverables, err := s.mgr.ListDeliverables(projectID)
	if err != nil {
		return "", err
	}
	for _, entry := range deliverables {
		if _, verr := workspace.ValidateDeliverableRelPath(entry.RelPath, candidate); verr != nil {
			return fmt.Sprintf("cannot remove person still owning deliverable %q: %v", entry.RelPath, verr), nil
		}
	}

	return "", nil
}

func (s *Server) checkTransferredBoardItemsLocked(projectID string, oldBoard, candidate workspace.BoardFile) (string, error) {
	nextByID := make(map[string]workspace.BoardItem, len(candidate.Items))
	for _, item := range candidate.Items {
		nextByID[item.ID] = item
	}
	for _, old := range oldBoard.Items {
		actualTarget := ""
		transferred := false
		if old.CrossProject != nil && old.CrossProject.Transferred {
			transferred = true
			actualTarget = old.CrossProject.TargetProjectID
		}
		if recordedTarget, ok, err := s.mgr.CompletedTransferTarget(projectID, old.ID); err != nil {
			return "", err
		} else if ok {
			transferred = true
			actualTarget = recordedTarget
		}
		if !transferred {
			continue
		}
		next, exists := nextByID[old.ID]
		if !exists {
			continue
		}
		if next.CrossProject == nil || !next.CrossProject.Transferred || next.CrossProject.TargetProjectID != actualTarget {
			return fmt.Sprintf(
				"board item %q was already transferred to project %q and cannot be reassigned or unmarked",
				old.ID, actualTarget,
			), nil
		}
	}
	return "", nil
}

func findBoardItemByID(items []workspace.BoardItem, itemID string) (workspace.BoardItem, bool) {
	for _, item := range items {
		if item.ID == itemID {
			return item, true
		}
	}
	return workspace.BoardItem{}, false
}

func (s *Server) readPeopleOrEmptyLocked(projectID string) (workspace.PeopleFile, error) {
	people, err := s.mgr.ReadPeople(projectID)
	if err != nil {
		if errors.Is(err, workspace.ErrNotFound) {
			return workspace.PeopleFile{People: []workspace.Person{}}, nil
		}
		return workspace.PeopleFile{}, err
	}
	return people, nil
}

func (s *Server) loadProjectSourcesLocked(projectID string) (map[string]string, error) {
	entries, err := s.mgr.ListSources(projectID)
	if err != nil {
		return nil, err
	}
	sources := make(map[string]string, len(entries))
	for _, entry := range entries {
		text, err := s.mgr.ReadProjectMarkdown(projectID, entry.RelPath)
		if err != nil {
			return nil, err
		}
		sources[entry.RelPath] = text
	}
	return sources, nil
}
