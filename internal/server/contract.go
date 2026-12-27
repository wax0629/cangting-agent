package server

import (
	"context"
	"encoding/json"
	"io/fs"
	"time"

	"github.com/wax0629/cangting-agent/internal/agent"
	"github.com/wax0629/cangting-agent/internal/guard"
	"github.com/wax0629/cangting-agent/internal/workspace"
	"github.com/wax0629/eri/pkg/core"
	"github.com/wax0629/eri/pkg/core/model"
	"github.com/wax0629/eri/pkg/core/store"
)

// API error codes returned in the unified JSON error envelope.
const (
	ErrCodeNotFound              = "not_found"
	ErrCodeInvalidInput          = "invalid_input"
	ErrCodeConflict              = "conflict"
	ErrCodeVersionConflict       = "version_conflict"
	ErrCodeEvidenceBroken        = "evidence_broken"
	ErrCodeDeliverableReferenced = "deliverable_referenced"
	ErrCodeAgentBusy             = "agent_busy"
	ErrCodeModelUnavailable      = "model_unavailable"
	ErrCodeInternal              = "internal_error"
)

// SessionBackend abstracts the per-project Agent session view mounted by M4-1/M4-2.
type SessionBackend interface {
	GetProjectSession(ctx context.Context, projectID string) (any, error)
}

// AgentBackend extends SessionBackend with full Agent runtime capabilities wired in M4-2.
type AgentBackend interface {
	SessionBackend
	DefaultModel() string
	FirewallModel() string
	ListModels() []agent.ModelInfo
	SetProjectModel(ctx context.Context, projectID, modelRef string) (store.Session, error)
	SubmitPrompt(ctx context.Context, req agent.PromptRequest) (agent.PromptSubmission, error)
	AbortProject(ctx context.Context, projectID string) (bool, error)
	Events() *core.EventBus
	ResolveSessionProjectID(ctx context.Context, sessionID string) (string, bool)
	Reset(ctx context.Context) error
}

type agentServiceAdapter struct {
	svc *agent.Service
}

// NewAgentAdapter wraps an *agent.Service as an AgentBackend for server.Config.Agent.
func NewAgentAdapter(svc *agent.Service) AgentBackend {
	if svc == nil {
		return nil
	}
	return &agentServiceAdapter{svc: svc}
}

func (a *agentServiceAdapter) GetProjectSession(ctx context.Context, projectID string) (any, error) {
	return a.svc.GetProjectSessionView(ctx, projectID)
}

func (a *agentServiceAdapter) DefaultModel() string {
	return a.svc.DefaultModel()
}

func (a *agentServiceAdapter) FirewallModel() string {
	return a.svc.FirewallModel()
}

func (a *agentServiceAdapter) ListModels() []agent.ModelInfo {
	return a.svc.ListModels()
}

func (a *agentServiceAdapter) SetProjectModel(ctx context.Context, projectID, modelRef string) (store.Session, error) {
	return a.svc.SetProjectModel(ctx, projectID, modelRef)
}

func (a *agentServiceAdapter) SubmitPrompt(ctx context.Context, req agent.PromptRequest) (agent.PromptSubmission, error) {
	return a.svc.SubmitPrompt(ctx, req)
}

func (a *agentServiceAdapter) AbortProject(ctx context.Context, projectID string) (bool, error) {
	return a.svc.AbortProject(ctx, projectID)
}

func (a *agentServiceAdapter) Events() *core.EventBus {
	return a.svc.Events()
}

func (a *agentServiceAdapter) ResolveSessionProjectID(ctx context.Context, sessionID string) (string, bool) {
	return a.svc.ResolveSessionProjectID(ctx, sessionID)
}

func (a *agentServiceAdapter) Reset(ctx context.Context) error {
	return a.svc.Reset(ctx)
}

// Config configures a Cangting HTTP Server instance.
type Config struct {
	Workspace            *workspace.Manager
	Reviewer             guard.Reviewer
	Agent                SessionBackend
	WebFS                fs.FS
	Now                  func() time.Time
	SSEKeepAliveInterval time.Duration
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
	Content         *string `json:"content"`
	ExpectedVersion string  `json:"expected_version,omitempty"`
}

// ProjectListResponse is returned by GET /api/projects.
type ProjectListResponse struct {
	Projects []workspace.ProjectSummary `json:"projects"`
}

// ProjectResponse wraps a single Project for create/patch/decision endpoints.
type ProjectResponse struct {
	Project            workspace.Project `json:"project"`
	Version            string            `json:"version,omitempty"`
	CardUpdateVersions map[string]string `json:"card_update_versions,omitempty"`
}

// ProjectDetailResponse is the aggregated single-fetch payload for GET /api/projects/{id}.
type ProjectDetailResponse struct {
	Project            workspace.Project      `json:"project"`
	People             workspace.PeopleFile   `json:"people"`
	Board              workspace.BoardFile    `json:"board"`
	Audits             workspace.AuditsFile   `json:"audits"`
	LastDiff           *workspace.ProjectDiff `json:"last_diff"`
	AgentMD            string                 `json:"agent_md"`
	Sources            []workspace.FileEntry  `json:"sources"`
	Deliverables       []workspace.FileEntry  `json:"deliverables"`
	Session            any                    `json:"session"`
	ProjectVersion     string                 `json:"project_version,omitempty"`
	PeopleVersion      string                 `json:"people_version,omitempty"`
	BoardVersion       string                 `json:"board_version,omitempty"`
	AgentMDVersion     string                 `json:"agent_md_version,omitempty"`
	CardUpdateVersions map[string]string      `json:"card_update_versions,omitempty"`
}

// PatchProjectRequest supports partial updates to project header fields and top-level lists.
type PatchProjectRequest struct {
	Name            *string                  `json:"name,omitempty"`
	ClientOrg       *string                  `json:"client_org,omitempty"`
	PartnerOrg      *string                  `json:"partner_org,omitempty"`
	Status          *workspace.ProjectStatus `json:"status,omitempty"`
	Stage           *string                  `json:"stage,omitempty"`
	Summary         *string                  `json:"summary,omitempty"`
	Workstreams     *[]workspace.Workstream  `json:"workstreams,omitempty"`
	Conflicts       *[]workspace.Conflict    `json:"conflicts,omitempty"`
	Guardrails      *[]workspace.RuleItem    `json:"guardrails,omitempty"`
	ExpectedVersion string                   `json:"expected_version,omitempty"`
}

// CardUpdateDecisionRequest records a salesperson's final decision on a card update.
type CardUpdateDecisionRequest struct {
	Status              workspace.CardUpdateStatus `json:"status"`
	ExpectedVersion     string                     `json:"expected_version,omitempty"`
	ExpectedItemVersion string                     `json:"expected_item_version,omitempty"`
}

// PutPeopleRequest replaces a project's people.json list.
type PutPeopleRequest struct {
	People          *[]workspace.Person `json:"people"`
	ExpectedVersion string              `json:"expected_version,omitempty"`
}

// PutPeopleResponse returns the saved people list and its canonical content version.
type PutPeopleResponse struct {
	People  []workspace.Person `json:"people"`
	Version string             `json:"version,omitempty"`
}

// PutBoardRequest replaces a project's board.json item list.
type PutBoardRequest struct {
	Items           *[]workspace.BoardItem `json:"items"`
	ExpectedVersion string                 `json:"expected_version,omitempty"`
}

// PutBoardResponse returns the saved board items and canonical content version.
type PutBoardResponse struct {
	Items   []workspace.BoardItem `json:"items"`
	Version string                `json:"version,omitempty"`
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
	Path            string  `json:"path"`
	Content         *string `json:"content"`
	ExpectedVersion string  `json:"expected_version,omitempty"`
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
	Audit          workspace.FirewallAuditRecord `json:"audit"`
	ContentVersion string                        `json:"content_version,omitempty"`
}

// ModelsResponse is returned by GET /api/models with non-sensitive model metadata only.
type ModelsResponse struct {
	DefaultModel  string            `json:"default_model"`
	FirewallModel string            `json:"firewall_model"`
	Models        []agent.ModelInfo `json:"models"`
}

// PutSessionModelRequest is accepted by PUT /api/projects/{id}/session/model.
type PutSessionModelRequest struct {
	Model string `json:"model"`
}

// PutSessionModelResponse is returned by PUT /api/projects/{id}/session/model.
type PutSessionModelResponse struct {
	ProjectID   string `json:"project_id"`
	SessionID   string `json:"session_id"`
	ActiveModel string `json:"active_model"`
}

// SubmitRunRequest is accepted by POST /api/projects/{id}/runs.
type SubmitRunRequest struct {
	Prompt         string              `json:"prompt"`
	IdempotencyKey string              `json:"idempotency_key,omitempty"`
	ThinkingLevel  model.ThinkingLevel `json:"thinking_level,omitempty"`
}

// AbortProjectRunResponse is returned by POST /api/projects/{id}/runs/abort.
type AbortProjectRunResponse struct {
	ProjectID string `json:"project_id"`
	Aborted   bool   `json:"aborted"`
}

// ResetResponse is returned by POST /api/reset.
type ResetResponse struct {
	Reset    bool                       `json:"reset"`
	Projects []workspace.ProjectSummary `json:"projects"`
}

// SSEEventEnvelope is the JSON payload carried in each unnamed SSE data frame on GET /api/events.
type SSEEventEnvelope struct {
	ProjectID  string              `json:"project_id,omitempty"`
	InstanceID string              `json:"instance_id,omitempty"`
	Seq        uint64              `json:"seq"`
	Type       core.EventType      `json:"type"`
	Timestamp  time.Time           `json:"timestamp"`
	SessionID  string              `json:"session_id,omitempty"`
	RunID      string              `json:"run_id,omitempty"`
	StepNo     int                 `json:"step_no,omitempty"`
	Stream     *model.StreamEvent  `json:"stream,omitempty"`
	Resync     *core.ResyncPayload `json:"resync,omitempty"`
	Data       json.RawMessage     `json:"data,omitempty"`
}
