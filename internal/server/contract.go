package server

import (
	"context"
	"io/fs"
	"time"

	"github.com/wax0629/cangting-agent/internal/guard"
	"github.com/wax0629/cangting-agent/internal/workspace"
)

// API error codes returned in the unified JSON error envelope.
const (
	ErrCodeNotFound              = "not_found"
	ErrCodeInvalidInput          = "invalid_input"
	ErrCodeConflict              = "conflict"
	ErrCodeEvidenceBroken        = "evidence_broken"
	ErrCodeDeliverableReferenced = "deliverable_referenced"
	ErrCodeAgentBusy             = "agent_busy"
	ErrCodeModelUnavailable      = "model_unavailable"
	ErrCodeInternal              = "internal_error"
)

// SessionBackend abstracts the per-project Agent session view mounted by M4-2.
type SessionBackend interface {
	GetProjectSession(ctx context.Context, projectID string) (any, error)
}

// Config configures a Cangting HTTP Server instance.
type Config struct {
	Workspace *workspace.Manager
	Reviewer  guard.Reviewer
	Agent     SessionBackend
	WebFS     fs.FS
	Now       func() time.Time
}

// ErrorDetail carries a machine-readable error code and human-readable message.
type ErrorDetail struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// ErrorResponse is the unified JSON error envelope for all non-2xx API responses.
type ErrorResponse struct {
	Error ErrorDetail `json:"error"`
}

// HealthResponse is returned by GET /healthz.
type HealthResponse struct {
	Status string `json:"status"`
}

// CompanyManualResponse is returned by GET/PUT /api/company/manual.
type CompanyManualResponse struct {
	Path    string `json:"path"`
	Content string `json:"content"`
	Version string `json:"version"`
}

// PutCompanyManualRequest is accepted by PUT /api/company/manual.
type PutCompanyManualRequest struct {
	Content *string `json:"content"`
}

// ProjectListResponse is returned by GET /api/projects.
type ProjectListResponse struct {
	Projects []workspace.ProjectSummary `json:"projects"`
}

// ProjectResponse wraps a single Project for create/patch/decision endpoints.
type ProjectResponse struct {
	Project workspace.Project `json:"project"`
}

// ProjectDetailResponse is the aggregated single-fetch payload for GET /api/projects/{id}.
type ProjectDetailResponse struct {
	Project      workspace.Project      `json:"project"`
	People       workspace.PeopleFile   `json:"people"`
	Board        workspace.BoardFile    `json:"board"`
	Audits       workspace.AuditsFile   `json:"audits"`
	LastDiff     *workspace.ProjectDiff `json:"last_diff"`
	AgentMD      string                 `json:"agent_md"`
	Sources      []workspace.FileEntry  `json:"sources"`
	Deliverables []workspace.FileEntry  `json:"deliverables"`
	Session      any                    `json:"session"`
}

// PatchProjectRequest supports partial updates to project header fields and top-level lists.
type PatchProjectRequest struct {
	Name        *string                  `json:"name,omitempty"`
	ClientOrg   *string                  `json:"client_org,omitempty"`
	PartnerOrg  *string                  `json:"partner_org,omitempty"`
	Status      *workspace.ProjectStatus `json:"status,omitempty"`
	Stage       *string                  `json:"stage,omitempty"`
	Summary     *string                  `json:"summary,omitempty"`
	Workstreams *[]workspace.Workstream  `json:"workstreams,omitempty"`
	Conflicts   *[]workspace.Conflict    `json:"conflicts,omitempty"`
	Guardrails  *[]workspace.RuleItem    `json:"guardrails,omitempty"`
}

// CardUpdateDecisionRequest records a salesperson's final decision on a card update.
type CardUpdateDecisionRequest struct {
	Status workspace.CardUpdateStatus `json:"status"`
}

// PutPeopleRequest replaces a project's people.json list.
type PutPeopleRequest struct {
	People *[]workspace.Person `json:"people"`
}

// PutBoardRequest replaces a project's board.json item list.
type PutBoardRequest struct {
	Items *[]workspace.BoardItem `json:"items"`
}

// TransferBoardItemRequest optionally specifies the target project for a cross-project board transfer.
type TransferBoardItemRequest struct {
	TargetProjectID string `json:"target_project_id,omitempty"`
}

// TransferBoardItemResponse is returned by POST /api/projects/{id}/board/{itemID}/transfer.
type TransferBoardItemResponse struct {
	SourceItem     workspace.BoardItem  `json:"source_item"`
	TargetItem     *workspace.BoardItem `json:"target_item"`
	AlreadyApplied bool                 `json:"already_applied"`
}

// ProjectDocResponse is returned by GET/PUT /api/projects/{id}/docs.
type ProjectDocResponse struct {
	Path        string                         `json:"path"`
	Content     string                         `json:"content"`
	Version     string                         `json:"version"`
	LatestAudit *workspace.FirewallAuditRecord `json:"latest_audit"`
}

// PutProjectDocRequest is accepted by PUT /api/projects/{id}/docs.
type PutProjectDocRequest struct {
	Path    string  `json:"path"`
	Content *string `json:"content"`
}

// DeleteProjectDocResponse is returned by DELETE /api/projects/{id}/docs.
type DeleteProjectDocResponse struct {
	Deleted bool   `json:"deleted"`
	Path    string `json:"path"`
}

// ReviewDeliverableRequest is accepted by POST /api/projects/{id}/deliverables/review.
type ReviewDeliverableRequest struct {
	Path string `json:"path"`
}

// ReviewDeliverableResponse is returned by POST /api/projects/{id}/deliverables/review.
type ReviewDeliverableResponse struct {
	Audit workspace.FirewallAuditRecord `json:"audit"`
}
