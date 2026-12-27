// Package workspace defines the Slice M1 domain schemas, directory layout,
// deterministic validation, and state diff contracts for Cangting sales projects.
package workspace

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
)

// EvidenceRef points to a verbatim quote (ignoring whitespace) inside a project source file.
type EvidenceRef struct {
	SourcePath string `json:"source_path"`
	Quote      string `json:"quote"`
}

// RuleLevel classifies whether a rule is a hard firewall redline or a communication guideline.
type RuleLevel string

// Supported RuleLevel values.
const (
	RuleLevelRedline   RuleLevel = "redline"
	RuleLevelGuideline RuleLevel = "guideline"
)

// IsValid reports whether l is a recognized RuleLevel.
func (l RuleLevel) IsValid() bool {
	return l == RuleLevelRedline || l == RuleLevelGuideline
}

// RuleItem describes a single project guardrail or person-specific communication boundary.
type RuleItem struct {
	ID       string        `json:"id"`
	Level    RuleLevel     `json:"level"`
	Content  string        `json:"content"`
	Evidence []EvidenceRef `json:"evidence,omitempty"`
}

// ProjectStatus tracks the high-level lifecycle state of a sales project.
type ProjectStatus string

// Supported ProjectStatus values.
const (
	ProjectStatusActive ProjectStatus = "active"
	ProjectStatusOnHold ProjectStatus = "on_hold"
	ProjectStatusClosed ProjectStatus = "closed"
)

// IsValid reports whether s is a recognized ProjectStatus.
func (s ProjectStatus) IsValid() bool {
	return s == ProjectStatusActive || s == ProjectStatusOnHold || s == ProjectStatusClosed
}

// WorkstreamStatus tracks the commitment readiness of an individual sub-scope within a project.
type WorkstreamStatus string

// Supported WorkstreamStatus values.
const (
	WorkstreamStatusActive    WorkstreamStatus = "active"
	WorkstreamStatusNeedsEval WorkstreamStatus = "needs_eval"
	WorkstreamStatusOptional  WorkstreamStatus = "optional"
	WorkstreamStatusOnHold    WorkstreamStatus = "on_hold"
)

// IsValid reports whether s is a recognized WorkstreamStatus.
func (s WorkstreamStatus) IsValid() bool {
	return s == WorkstreamStatusActive ||
		s == WorkstreamStatusNeedsEval ||
		s == WorkstreamStatusOptional ||
		s == WorkstreamStatusOnHold
}

// Workstream represents a distinct sub-deliverable or sub-opportunity inside a project.
type Workstream struct {
	ID      string           `json:"id"`
	Title   string           `json:"title"`
	Status  WorkstreamStatus `json:"status"`
	Summary string           `json:"summary"`
}

// CardUpdateStatus tracks salesperson review of a proposed project card update.
type CardUpdateStatus string

// Supported CardUpdateStatus values.
const (
	CardUpdateStatusPending   CardUpdateStatus = "pending"
	CardUpdateStatusConfirmed CardUpdateStatus = "confirmed"
	CardUpdateStatusDismissed CardUpdateStatus = "dismissed"
)

// IsValid reports whether s is a recognized CardUpdateStatus.
func (s CardUpdateStatus) IsValid() bool {
	return s == CardUpdateStatusPending ||
		s == CardUpdateStatusConfirmed ||
		s == CardUpdateStatusDismissed
}

// CardUpdate records an old-to-new fact update against the prior project card.
type CardUpdate struct {
	ID       string           `json:"id"`
	Field    string           `json:"field"`
	OldValue string           `json:"old_value"`
	NewValue string           `json:"new_value"`
	Reason   string           `json:"reason"`
	Status   CardUpdateStatus `json:"status"`
	Evidence []EvidenceRef    `json:"evidence"`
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

// Project represents project.json at the root of each project directory.
type Project struct {
	ID          string        `json:"id"`
	Name        string        `json:"name"`
	ClientOrg   string        `json:"client_org"`
	PartnerOrg  string        `json:"partner_org,omitempty"`
	Status      ProjectStatus `json:"status"`
	Stage       string        `json:"stage"`
	Summary     string        `json:"summary"`
	Workstreams []Workstream  `json:"workstreams"`
	CardUpdates []CardUpdate  `json:"card_updates"`
	Conflicts   []Conflict    `json:"conflicts"`
	Guardrails  []RuleItem    `json:"guardrails"`
}

// PersonRole categorizes a stakeholder's functional role in the deal.
type PersonRole string

// Supported PersonRole values.
const (
	PersonRoleClientDecision PersonRole = "client_decision"
	PersonRoleClientTech     PersonRole = "client_tech"
	PersonRoleChannelPartner PersonRole = "channel_partner"
	PersonRoleInternalTeam   PersonRole = "internal_team"
	PersonRoleOther          PersonRole = "other"
)

// IsValid reports whether r is a recognized PersonRole.
func (r PersonRole) IsValid() bool {
	return r == PersonRoleClientDecision ||
		r == PersonRoleClientTech ||
		r == PersonRoleChannelPartner ||
		r == PersonRoleInternalTeam ||
		r == PersonRoleOther
}

// DefaultRoleTips returns built-in common communication reminders for a given PersonRole.
func DefaultRoleTips(role PersonRole) []string {
	switch role {
	case PersonRoleClientDecision:
		return []string{
			"注意采购合规边界（如单一来源限额、立项名目匹配）",
			"不越界承诺非本方资质或许可范围的结论",
			"沟通直击交付范围与风险控制，少发泛泛公司宣传材料",
		}
	case PersonRoleClientTech:
		return []string{
			"优先提供可实测的样片、接口样例与准确技术参数",
			"提前对齐现场配合条件（水深、点位基准、数据格式与时间同步方式）",
		}
	case PersonRoleChannelPartner:
		return []string{
			"确认对外交付材料是否需隐去我方公司名（渠道白牌保护）及报价单抬头",
			"代理单方口头估价未获终端业主确认前，严禁直接向业主提及",
		}
	case PersonRoleInternalTeam:
		return []string{
			"请求研发或工程评估时，同步客户真实工况、具体实验用途及历史固件/设备背景",
			"请求商务核价时，明确服务范围增减及差旅费用是否单列",
		}
	default:
		return []string{}
	}
}

// Person represents a stakeholder profile and their communication boundaries.
type Person struct {
	ID         string     `json:"id"`
	Name       string     `json:"name"`
	Org        string     `json:"org"`
	Role       PersonRole `json:"role"`
	Title      string     `json:"title,omitempty"`
	Concerns   []string   `json:"concerns"`
	Boundaries []RuleItem `json:"boundaries"`
}

// PeopleFile represents people.json inside a project directory.
type PeopleFile struct {
	People []Person `json:"people"`
}

// BoardColumn represents the three Kanban states on the project board.
type BoardColumn string

// Supported BoardColumn values.
const (
	BoardColumnBlocked  BoardColumn = "blocked"
	BoardColumnTodo     BoardColumn = "todo"
	BoardColumnResolved BoardColumn = "resolved"
)

// IsValid reports whether c is a recognized BoardColumn.
func (c BoardColumn) IsValid() bool {
	return c == BoardColumnBlocked || c == BoardColumnTodo || c == BoardColumnResolved
}

// CrossProjectRef flags a board item that belongs to another project in the workspace.
type CrossProjectRef struct {
	TargetProjectID string `json:"target_project_id"`
	Reason          string `json:"reason"`
	Transferred     bool   `json:"transferred"`
}

// BoardItem represents a single blocker, action item, or resolved question on the project board.
type BoardItem struct {
	ID               string           `json:"id"`
	Title            string           `json:"title"`
	Description      string           `json:"description"`
	Column           BoardColumn      `json:"column"`
	TargetPersonID   string           `json:"target_person_id,omitempty"`
	Deadline         string           `json:"deadline,omitempty"`
	DeliverablePath  string           `json:"deliverable_path,omitempty"`
	CrossProject     *CrossProjectRef `json:"cross_project,omitempty"`
	RaisedEvidence   []EvidenceRef    `json:"raised_evidence,omitempty"`
	ResolvedEvidence []EvidenceRef    `json:"resolved_evidence,omitempty"`
	ResolutionNote   string           `json:"resolution_note,omitempty"`
	ResolvedByUser   bool             `json:"resolved_by_user,omitempty"`
}

// BoardFile represents board.json inside a project directory.
type BoardFile struct {
	Items []BoardItem `json:"items"`
}

// FirewallRuleCheck records the evaluation outcome of a single rule during outbound review.
type FirewallRuleCheck struct {
	RuleID      string `json:"rule_id"`
	RuleSummary string `json:"rule_summary"`
	Passed      bool   `json:"passed"`
	Note        string `json:"note,omitempty"`
}

// FirewallAuditRecord stores the latest system-managed firewall review for a deliverable file.
type FirewallAuditRecord struct {
	CheckedAt       string              `json:"checked_at"`
	RecipientID     string              `json:"recipient_id,omitempty"`
	InputDigest     string              `json:"input_digest,omitempty"`
	ContentVersion  string              `json:"content_version,omitempty"`
	Stale           bool                `json:"stale,omitempty"`
	StaleReason     string              `json:"stale_reason,omitempty"`
	Passed          bool                `json:"passed"`
	Checks          []FirewallRuleCheck `json:"checks"`
	AutoRevisedNote string              `json:"auto_revised_note,omitempty"`
}

// AuditsFile represents .audits.json keyed by project-relative deliverable path.
type AuditsFile struct {
	Records map[string]FirewallAuditRecord `json:"records"`
}

// BoardTransition records a column change (or creation) of a board item across a sync run.
type BoardTransition struct {
	ItemID     string      `json:"item_id"`
	Title      string      `json:"title"`
	FromColumn BoardColumn `json:"from_column"`
	ToColumn   BoardColumn `json:"to_column"`
}

// ProjectDiff summarizes workspace state changes produced by an Agent run (.last_diff.json).
type ProjectDiff struct {
	ComputedAt          string            `json:"computed_at"`
	SourcesChanged      []string          `json:"sources_changed"`
	CardUpdatesAdded    []string          `json:"card_updates_added"`
	PeopleChanged       []string          `json:"people_changed"`
	BoardTransitions    []BoardTransition `json:"board_transitions"`
	DeliverablesUpdated []string          `json:"deliverables_updated"`
	AgentMDChanged      bool              `json:"agent_md_changed"`
}

// FileEntry provides L0 progressive-disclosure metadata for pure Markdown files.
type FileEntry struct {
	RelPath   string `json:"rel_path"`
	SizeBytes int64  `json:"size_bytes"`
	Lines     int    `json:"lines"`
	UpdatedAt string `json:"updated_at"`
}

// ContentVersion returns the canonical SHA-256 fingerprint for optimistic concurrency checks.
func ContentVersion(content string) string {
	return ContentVersionBytes([]byte(content))
}

// ContentVersionBytes returns the canonical SHA-256 fingerprint of raw bytes.
func ContentVersionBytes(data []byte) string {
	sum := sha256.Sum256(data)
	return "sha256:" + hex.EncodeToString(sum[:8])
}

func canonicalJSONVersion(v any) string {
	raw, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return ""
	}
	raw = append(raw, '\n')
	return ContentVersionBytes(raw)
}

// ProjectVersion returns the canonical content version for a normalized Project.
func ProjectVersion(p Project) string {
	return canonicalJSONVersion(normalizeProject(p))
}

// PeopleVersion returns the canonical content version for a normalized PeopleFile.
func PeopleVersion(pf PeopleFile) string {
	return canonicalJSONVersion(normalizePeopleFile(pf))
}

// BoardVersion returns the canonical content version for a normalized BoardFile.
func BoardVersion(bf BoardFile) string {
	return canonicalJSONVersion(normalizeBoardFile(bf))
}

// CardUpdateVersion returns a deterministic fingerprint of a single CardUpdate entry
// so salesperson confirm/dismiss actions bind to the exact proposal and evidence reviewed.
func CardUpdateVersion(cu CardUpdate) string {
	if cu.Evidence == nil {
		cu.Evidence = []EvidenceRef{}
	}
	return canonicalJSONVersion(cu)
}
