package server

import (
	"errors"
	"fmt"
	"net/http"
	"os"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/wax0629/cangting-agent/internal/workspace"
)

func (s *Server) handleGetCompanyManual(w http.ResponseWriter, _ *http.Request) {
	s.resetMu.RLock()
	s.mu.RLock()
	content, err := s.mgr.ReadCompanyManual()
	s.mu.RUnlock()
	s.resetMu.RUnlock()
	if err != nil {
		writeMappedError(w, err)
		return
	}

	writeJSON(w, http.StatusOK, CompanyManualResponse{
		Path:    companyManualRel,
		Content: content,
		Version: computeContentVersion(content),
	})
}

func (s *Server) handlePutCompanyManual(w http.ResponseWriter, r *http.Request) {
	var req PutCompanyManualRequest
	if err := decodeStrictJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, ErrCodeInvalidInput, err.Error())
		return
	}
	if req.Content == nil {
		writeError(w, http.StatusBadRequest, ErrCodeInvalidInput, "content is required")
		return
	}
	if err := validatePureMarkdown(*req.Content, false); err != nil {
		writeError(w, http.StatusBadRequest, ErrCodeInvalidInput, err.Error())
		return
	}
	expectedVersion := extractExpectedVersion(r, req.ExpectedVersion)

	res := func() apiResult {
		s.resetMu.RLock()
		defer s.resetMu.RUnlock()

		s.mu.Lock()
		defer s.mu.Unlock()

		if expectedVersion != "" {
			cur, rerr := s.mgr.ReadCompanyManual()
			if rerr != nil {
				if errors.Is(rerr, workspace.ErrNotFound) {
					return versionConflictResult("公司产品手册", expectedVersion, "")
				}
				return apiResult{err: rerr}
			}
			if curVer := computeContentVersion(cur); !versionConditionMatches(expectedVersion, curVer, true) {
				return versionConflictResult("公司产品手册", expectedVersion, curVer)
			}
		}

		if err := s.mgr.WriteCompanyManual(*req.Content); err != nil {
			return apiResult{err: err}
		}
		return apiResult{
			status: http.StatusOK,
			payload: CompanyManualResponse{
				Path:    companyManualRel,
				Content: *req.Content,
				Version: computeContentVersion(*req.Content),
			},
		}
	}()
	writeAPIResult(w, res)
}

func (s *Server) handleListProjects(w http.ResponseWriter, _ *http.Request) {
	s.resetMu.RLock()
	s.mu.RLock()
	projects, err := s.mgr.ListProjects()
	s.mu.RUnlock()
	s.resetMu.RUnlock()
	if err != nil {
		writeMappedError(w, err)
		return
	}
	if projects == nil {
		projects = []workspace.ProjectSummary{}
	}
	writeJSON(w, http.StatusOK, ProjectListResponse{Projects: projects})
}

func (s *Server) handleCreateProject(w http.ResponseWriter, r *http.Request) {
	var in workspace.CreateProjectInput
	if err := decodeStrictJSON(w, r, &in); err != nil {
		writeError(w, http.StatusBadRequest, ErrCodeInvalidInput, err.Error())
		return
	}
	if err := validateCreateProjectFields(in); err != nil {
		writeError(w, http.StatusBadRequest, ErrCodeInvalidInput, err.Error())
		return
	}

	res := func() apiResult {
		s.resetMu.RLock()
		defer s.resetMu.RUnlock()

		s.mu.Lock()
		defer s.mu.Unlock()

		if strings.TrimSpace(in.ID) == "" {
			existing, err := s.mgr.ListProjects()
			if err != nil {
				return apiResult{err: err}
			}
			dirNames, err := s.listProjectDirNamesLocked()
			if err != nil {
				return apiResult{err: err}
			}
			in.ID = s.nextProjectID(existing, dirNames)
		} else {
			if err := validateProjectIDParam(in.ID); err != nil {
				return apiResult{err: err}
			}
			conflictName, err := s.findCaseFoldProjectDirLocked(in.ID)
			if err != nil {
				return apiResult{err: err}
			}
			if conflictName != "" {
				return apiResult{
					status:  http.StatusConflict,
					errCode: ErrCodeConflict,
					errMsg:  fmt.Sprintf("project %q conflicts with existing project %q", in.ID, conflictName),
				}
			}
		}
		proj, err := s.mgr.CreateProject(in)
		if err != nil {
			return apiResult{err: err}
		}
		return apiResult{
			status: http.StatusCreated,
			payload: ProjectResponse{
				Project:            proj,
				Version:            workspace.ProjectVersion(proj),
				CardUpdateVersions: cardUpdateVersionsMap(proj.CardUpdates),
			},
		}
	}()
	writeAPIResult(w, res)
}

func (s *Server) handleGetProject(w http.ResponseWriter, r *http.Request) {
	projectID := r.PathValue("id")

	res := func() apiResult {
		s.resetMu.RLock()
		defer s.resetMu.RUnlock()

		s.mu.RLock()
		if err := s.ensureExactProjectExistsLocked(projectID); err != nil {
			s.mu.RUnlock()
			return apiResult{err: err}
		}
		bundle, err := s.mgr.GetProjectBundle(projectID)
		if err != nil {
			s.mu.RUnlock()
			return apiResult{err: err}
		}
		evaluatedAudits, aerr := s.evaluateAuditsFileLocked(projectID, bundle.Project, bundle.People, bundle.AgentMD, bundle.Audits)
		s.mu.RUnlock()
		if aerr != nil {
			return apiResult{err: aerr}
		}

		var session any
		if s.agent != nil {
			session, err = s.agent.GetProjectSession(r.Context(), projectID)
			if err != nil {
				return apiResult{err: err}
			}
		}

		sources := bundle.Sources
		if sources == nil {
			sources = []workspace.FileEntry{}
		}
		deliverables := bundle.Deliverables
		if deliverables == nil {
			deliverables = []workspace.FileEntry{}
		}

		return apiResult{
			status: http.StatusOK,
			payload: ProjectDetailResponse{
				Project:            bundle.Project,
				People:             bundle.People,
				Board:              bundle.Board,
				Audits:             evaluatedAudits,
				LastDiff:           bundle.LastDiff,
				AgentMD:            bundle.AgentMD,
				Sources:            sources,
				Deliverables:       deliverables,
				Session:            session,
				ProjectVersion:     workspace.ProjectVersion(bundle.Project),
				PeopleVersion:      workspace.PeopleVersion(bundle.People),
				BoardVersion:       workspace.BoardVersion(bundle.Board),
				AgentMDVersion:     computeContentVersion(bundle.AgentMD),
				CardUpdateVersions: cardUpdateVersionsMap(bundle.Project.CardUpdates),
			},
		}
	}()
	writeAPIResult(w, res)
}

func validateCreateProjectFields(in workspace.CreateProjectInput) error {
	for _, field := range []struct {
		name string
		val  string
	}{
		{"project.name", in.Name},
		{"project.client_org", in.ClientOrg},
		{"project.partner_org", in.PartnerOrg},
		{"project.stage", in.Stage},
		{"project.summary", in.Summary},
		{"agent_md", in.AgentMD},
	} {
		if field.val != "" {
			if err := validateTextUTF8(field.val, false); err != nil {
				return fmt.Errorf("%s: %w", field.name, err)
			}
		}
	}
	if strings.TrimSpace(in.Name) == "" {
		return fmt.Errorf("project.name: required")
	}
	if strings.TrimSpace(in.ClientOrg) == "" {
		return fmt.Errorf("project.client_org: required")
	}
	if in.Status != "" && !in.Status.IsValid() {
		return fmt.Errorf("project.status: invalid status %q", in.Status)
	}
	if stage := strings.TrimSpace(in.Stage); stage != "" {
		if n := utf8.RuneCountInString(stage); n > workspace.MaxProjectStageRunes {
			return fmt.Errorf("project.stage: %d runes exceeds maximum %d", n, workspace.MaxProjectStageRunes)
		}
	}
	if summary := strings.TrimSpace(in.Summary); summary != "" {
		if n := utf8.RuneCountInString(summary); n > workspace.MaxProjectSummaryRunes {
			return fmt.Errorf("project.summary: %d runes exceeds maximum %d", n, workspace.MaxProjectSummaryRunes)
		}
	}
	if in.AgentMD != "" {
		if err := validatePureMarkdown(in.AgentMD, true); err != nil {
			return fmt.Errorf("agent_md: %w", err)
		}
	}
	return nil
}

func (s *Server) listProjectDirNamesLocked() ([]string, error) {
	projectsRoot, err := s.mgr.ResolvePath("projects")
	if err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(projectsRoot)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("server: read projects dir: %w", err)
	}
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), ".") {
			continue
		}
		names = append(names, entry.Name())
	}
	return names, nil
}

func (s *Server) findCaseFoldProjectDirLocked(projectID string) (string, error) {
	names, err := s.listProjectDirNamesLocked()
	if err != nil {
		return "", err
	}
	for _, name := range names {
		if strings.EqualFold(name, projectID) {
			return name, nil
		}
	}
	return "", nil
}

func (s *Server) nextProjectID(existing []workspace.ProjectSummary, dirNames []string) string {
	usedFold := make(map[string]struct{}, len(existing)+len(dirNames))
	maxNum := 0
	maxWidth := 0
	foundNumeric := false

	consider := func(id string) {
		usedFold[strings.ToLower(id)] = struct{}{}
		upper := strings.ToUpper(id)
		rest, ok := strings.CutPrefix(upper, "CT-")
		if !ok || rest == "" {
			return
		}
		if n, err := strconv.Atoi(rest); err == nil && n >= 0 && isAllASCIIUint(rest) {
			if !foundNumeric || n > maxNum {
				maxNum = n
				maxWidth = len(rest)
				foundNumeric = true
			}
		}
	}

	for _, p := range existing {
		consider(p.ID)
	}
	for _, name := range dirNames {
		consider(name)
	}

	if foundNumeric {
		for candidateNum := maxNum + 1; ; candidateNum++ {
			id := fmt.Sprintf("CT-%0*d", maxWidth, candidateNum)
			if _, exists := usedFold[strings.ToLower(id)]; !exists {
				return id
			}
		}
	}

	base := "CT-" + s.now().UTC().Format("060102150405")
	if _, exists := usedFold[strings.ToLower(base)]; !exists {
		return base
	}
	for suffix := 1; ; suffix++ {
		id := fmt.Sprintf("%s-%d", base, suffix)
		if _, exists := usedFold[strings.ToLower(id)]; !exists {
			return id
		}
	}
}

func isAllASCIIUint(s string) bool {
	if s == "" {
		return false
	}
	for i := range len(s) {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}
