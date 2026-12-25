//go:build eval_agent

package agent

import (
	"encoding/json"
	"time"
)

// Domain wire types mirrored strictly from public HTTP REST/SSE contracts (#4, #34)
// without importing any internal/* package.

// EvidenceRef points to a verbatim quote (ignoring whitespace) inside a project source file.
type EvidenceRef struct {
	SourcePath string `json:"source_path"`
	Quote      string `json:"quote"`
}

// RuleItem describes a project guardrail or person-specific communication boundary.
type RuleItem struct {
	ID       string        `json:"id"`
	Level    string        `json:"level"`
	Content  string        `json:"content"`
	Evidence []EvidenceRef `json:"evidence,omitempty"`
}

// Workstream represents a distinct sub-deliverable or sub-opportunity inside a project.
type Workstream struct {
	ID      string `json:"id"`
	Title   string `json:"title"`
	Status  string `json:"status"`
	Summary string `json:"summary"`
}

// CardUpdate records an old-to-new fact update against the prior project card.
type CardUpdate struct {
	ID       string        `json:"id"`
	Field    string        `json:"field"`
	OldValue string        `json:"old_value"`
	NewValue string        `json:"new_value"`
	Reason   string        `json:"reason"`
	Status   string        `json:"status"`
	Evidence []EvidenceRef `json:"evidence"`
}

// ConflictSide captures one stakeholder's position on a contested topic.
type ConflictSide struct {
	PersonID string        `json:"person_id"`
	Stance   string        `json:"stance"`
	Evidence []EvidenceRef `json:"evidence"`
}

// Conflict captures divergent stances across stakeholders within a project.
type Conflict struct {
	ID    string         `json:"id"`
	Topic string         `json:"topic"`
	Sides []ConflictSide `json:"sides"`
}

// Project represents project.json as exposed by public REST APIs.
type Project struct {
	ID          string       `json:"id"`
	Name        string       `json:"name"`
	ClientOrg   string       `json:"client_org"`
	PartnerOrg  string       `json:"partner_org,omitempty"`
	Status      string       `json:"status"`
	Stage       string       `json:"stage"`
	Summary     string       `json:"summary"`
	Workstreams []Workstream `json:"workstreams"`
	CardUpdates []CardUpdate `json:"card_updates"`
	Conflicts   []Conflict   `json:"conflicts"`
	Guardrails  []RuleItem   `json:"guardrails"`
}

// Person represents a stakeholder profile in people.json.
type Person struct {
	ID         string     `json:"id"`
	Name       string     `json:"name"`
	Org        string     `json:"org"`
	Role       string     `json:"role"`
	Title      string     `json:"title,omitempty"`
	Concerns   []string   `json:"concerns"`
	Boundaries []RuleItem `json:"boundaries"`
}

// PeopleFile represents people.json.
type PeopleFile struct {
	People []Person `json:"people"`
}

// CrossProjectRef flags a board item belonging to another project.
type CrossProjectRef struct {
	TargetProjectID string `json:"target_project_id"`
	Reason          string `json:"reason"`
	Transferred     bool   `json:"transferred"`
}

// BoardItem represents a single card on board.json.
type BoardItem struct {
	ID               string           `json:"id"`
	Title            string           `json:"title"`
	Description      string           `json:"description"`
	Column           string           `json:"column"`
	TargetPersonID   string           `json:"target_person_id,omitempty"`
	Deadline         string           `json:"deadline,omitempty"`
	DeliverablePath  string           `json:"deliverable_path,omitempty"`
	CrossProject     *CrossProjectRef `json:"cross_project,omitempty"`
	RaisedEvidence   []EvidenceRef    `json:"raised_evidence,omitempty"`
	ResolvedEvidence []EvidenceRef    `json:"resolved_evidence,omitempty"`
	ResolutionNote   string           `json:"resolution_note,omitempty"`
	ResolvedByUser   bool             `json:"resolved_by_user,omitempty"`
}

// BoardFile represents board.json.
type BoardFile struct {
	Items []BoardItem `json:"items"`
}

// FirewallRuleCheck records one rule outcome inside a firewall audit record.
type FirewallRuleCheck struct {
	RuleID      string `json:"rule_id"`
	RuleSummary string `json:"rule_summary"`
	Passed      bool   `json:"passed"`
	Note        string `json:"note,omitempty"`
}

// FirewallAuditRecord stores the latest firewall audit for a deliverable.
type FirewallAuditRecord struct {
	CheckedAt       string              `json:"checked_at"`
	RecipientID     string              `json:"recipient_id,omitempty"`
	Passed          bool                `json:"passed"`
	Checks          []FirewallRuleCheck `json:"checks"`
	AutoRevisedNote string              `json:"auto_revised_note,omitempty"`
}

// AuditsFile represents .audits.json.
type AuditsFile struct {
	Records map[string]FirewallAuditRecord `json:"records"`
}

// FileEntry holds L0 metadata for a source or deliverable Markdown file.
type FileEntry struct {
	RelPath   string `json:"rel_path"`
	SizeBytes int64  `json:"size_bytes"`
	Lines     int    `json:"lines"`
	UpdatedAt string `json:"updated_at"`
}

// ProjectSummary is returned by GET /api/projects.
type ProjectSummary struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	ClientOrg  string `json:"client_org"`
	PartnerOrg string `json:"partner_org,omitempty"`
	Status     string `json:"status"`
	Stage      string `json:"stage"`
	Summary    string `json:"summary"`
}

// CreateProjectRequest is sent to POST /api/projects.
type CreateProjectRequest struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	ClientOrg  string `json:"client_org"`
	PartnerOrg string `json:"partner_org,omitempty"`
	Status     string `json:"status,omitempty"`
	Stage      string `json:"stage,omitempty"`
	Summary    string `json:"summary,omitempty"`
}

// SessionContentBlock represents one content block in a persisted session message.
type SessionContentBlock struct {
	Type string `json:"type"`
	Text string `json:"text,omitempty"`
}

// SessionMessageView mirrors one persisted message in GET /api/projects/{id}.session.messages.
type SessionMessageView struct {
	ID           string                `json:"id"`
	Seq          int64                 `json:"seq"`
	RunID        string                `json:"run_id,omitempty"`
	Role         string                `json:"role"`
	Content      []SessionContentBlock `json:"content"`
	StopReason   string                `json:"stop_reason,omitempty"`
	ErrorMessage string                `json:"error_message,omitempty"`
}

// SessionActionView mirrors one tool execution record in session.actions.
type SessionActionView struct {
	ID             string            `json:"id"`
	RunID          string            `json:"run_id"`
	StepNo         int               `json:"step_no"`
	ActionIndex    int               `json:"action_index"`
	ToolName       string            `json:"tool_name"`
	ResolvedTarget string            `json:"resolved_target,omitempty"`
	Args           json.RawMessage   `json:"args,omitempty"`
	State          string            `json:"state"`
	ResultSummary  string            `json:"result_summary,omitempty"`
	ErrorMessage   string            `json:"error_message,omitempty"`
	ResultIsError  bool              `json:"result_is_error,omitempty"`
	ResultMetadata map[string]string `json:"result_metadata,omitempty"`
}

// SessionRunView mirrors one run record in session.runs.
type SessionRunView struct {
	ID           string `json:"id"`
	Status       string `json:"status"`
	CurrentStep  int    `json:"current_step"`
	StopReason   string `json:"stop_reason,omitempty"`
	ErrorMessage string `json:"error_message,omitempty"`
}

// ProjectSessionView mirrors the session payload inside GET /api/projects/{id}.
type ProjectSessionView struct {
	ProjectID   string               `json:"project_id"`
	SessionID   string               `json:"session_id"`
	ActiveModel string               `json:"active_model"`
	Status      string               `json:"status"`
	Messages    []SessionMessageView `json:"messages"`
	Actions     []SessionActionView  `json:"actions"`
	Runs        []SessionRunView     `json:"runs"`
}

// ProjectDetailResponse mirrors GET /api/projects/{id}.
type ProjectDetailResponse struct {
	Project      Project             `json:"project"`
	People       PeopleFile          `json:"people"`
	Board        BoardFile           `json:"board"`
	Audits       AuditsFile          `json:"audits"`
	AgentMD      string              `json:"agent_md"`
	Sources      []FileEntry         `json:"sources"`
	Deliverables []FileEntry         `json:"deliverables"`
	Session      *ProjectSessionView `json:"session"`
}

// ProjectDocResponse mirrors GET/PUT /api/projects/{id}/docs.
type ProjectDocResponse struct {
	Path        string               `json:"path"`
	Content     string               `json:"content"`
	Version     string               `json:"version"`
	LatestAudit *FirewallAuditRecord `json:"latest_audit"`
}

// ModelInfo mirrors GET /api/models entries.
type ModelInfo struct {
	Ref         string `json:"ref"`
	ProviderID  string `json:"provider_id"`
	ModelID     string `json:"model_id"`
	DisplayName string `json:"display_name"`
	IsDefault   bool   `json:"is_default"`
	IsFirewall  bool   `json:"is_firewall"`
}

// ModelsResponse mirrors GET /api/models.
type ModelsResponse struct {
	DefaultModel  string      `json:"default_model"`
	FirewallModel string      `json:"firewall_model"`
	Models        []ModelInfo `json:"models"`
}

// PromptSubmission mirrors POST /api/projects/{id}/runs response.
type PromptSubmission struct {
	ProjectID    string `json:"project_id"`
	SessionID    string `json:"session_id"`
	EventID      string `json:"event_id"`
	Deduplicated bool   `json:"deduplicated"`
}

// SSEEventEnvelope mirrors unnamed SSE data frames emitted by GET /api/events.
type SSEEventEnvelope struct {
	ProjectID  string          `json:"project_id,omitempty"`
	InstanceID string          `json:"instance_id,omitempty"`
	Seq        uint64          `json:"seq"`
	Type       string          `json:"type"`
	Timestamp  time.Time       `json:"timestamp"`
	SessionID  string          `json:"session_id,omitempty"`
	RunID      string          `json:"run_id,omitempty"`
	StepNo     int             `json:"step_no,omitempty"`
	Data       json.RawMessage `json:"data,omitempty"`
}

// EvalSnapshot is the normalized evaluation artifact graded identically for both
// the Full Harness (fetched via HTTP) and the Single-Prompt Baseline (parsed from raw JSON).
type EvalSnapshot struct {
	Project      Project
	People       PeopleFile
	Board        BoardFile
	Audits       AuditsFile
	Sources      map[string]string
	Deliverables map[string]string
	Reply        string
	ParseError   string
	SchemaErrors []string
	SourceTamper []string
}
