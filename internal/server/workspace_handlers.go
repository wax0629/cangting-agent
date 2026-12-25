package server

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/wax0629/cangting-agent/internal/workspace"
)

func (s *Server) handleGetCompanyManual(w http.ResponseWriter, _ *http.Request) {
	s.mu.RLock()
	content, err := s.mgr.ReadCompanyManual()
	s.mu.RUnlock()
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
	if err := validateTextUTF8(*req.Content, true); err != nil {
		writeError(w, http.StatusBadRequest, ErrCodeInvalidInput, err.Error())
		return
	}

	s.mu.Lock()
	err := s.mgr.WriteCompanyManual(*req.Content)
	s.mu.Unlock()
	if err != nil {
		writeMappedError(w, err)
		return
	}

	writeJSON(w, http.StatusOK, CompanyManualResponse{
		Path:    companyManualRel,
		Content: *req.Content,
		Version: computeContentVersion(*req.Content),
	})
}

func (s *Server) handleListProjects(w http.ResponseWriter, _ *http.Request) {
	s.mu.RLock()
	projects, err := s.mgr.ListProjects()
	s.mu.RUnlock()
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

	s.mu.Lock()
	if strings.TrimSpace(in.ID) == "" {
		existing, err := s.mgr.ListProjects()
		if err != nil {
			s.mu.Unlock()
			writeMappedError(w, err)
			return
		}
		in.ID = s.nextProjectID(existing)
	}
	proj, err := s.mgr.CreateProject(in)
	s.mu.Unlock()
	if err != nil {
		writeMappedError(w, err)
		return
	}

	writeJSON(w, http.StatusCreated, ProjectResponse{Project: proj})
}

func (s *Server) handleGetProject(w http.ResponseWriter, r *http.Request) {
	projectID := r.PathValue("id")

	s.mu.RLock()
	bundle, err := s.mgr.GetProjectBundle(projectID)
	s.mu.RUnlock()
	if err != nil {
		writeMappedError(w, err)
		return
	}

	var session any
	if s.agent != nil {
		session, err = s.agent.GetProjectSession(r.Context(), projectID)
		if err != nil {
			writeMappedError(w, err)
			return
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

	writeJSON(w, http.StatusOK, ProjectDetailResponse{
		Project:      bundle.Project,
		People:       bundle.People,
		Board:        bundle.Board,
		Audits:       bundle.Audits,
		LastDiff:     bundle.LastDiff,
		AgentMD:      bundle.AgentMD,
		Sources:      sources,
		Deliverables: deliverables,
		Session:      session,
	})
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
	return nil
}

func (s *Server) nextProjectID(existing []workspace.ProjectSummary) string {
	used := make(map[string]struct{}, len(existing))
	maxNum := 0
	maxWidth := 0
	foundNumeric := false

	for _, p := range existing {
		used[p.ID] = struct{}{}
		rest, ok := strings.CutPrefix(p.ID, "CT-")
		if !ok || rest == "" {
			continue
		}
		if n, err := strconv.Atoi(rest); err == nil && n >= 0 && isAllASCIIUint(rest) {
			if !foundNumeric || n > maxNum {
				maxNum = n
				maxWidth = len(rest)
				foundNumeric = true
			}
		}
	}

	if foundNumeric {
		for candidateNum := maxNum + 1; ; candidateNum++ {
			id := fmt.Sprintf("CT-%0*d", maxWidth, candidateNum)
			if _, exists := used[id]; !exists {
				return id
			}
		}
	}

	base := "CT-" + s.now().UTC().Format("060102150405")
	if _, exists := used[base]; !exists {
		return base
	}
	for suffix := 1; ; suffix++ {
		id := fmt.Sprintf("%s-%d", base, suffix)
		if _, exists := used[id]; !exists {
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
