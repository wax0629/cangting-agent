// Wire contracts mirrored 1:1 from Go backend schemas:
// - internal/workspace/schema.go & manager.go
// - internal/server/contract.go & M4-2 agent endpoints
// - internal/agent/service.go & models.go
// - eri/pkg/core/events.go, action_exec.go, loop.go, store/types.go, model/types.go & ir.go

export interface EvidenceRef {
  source_path: string;
  quote: string;
}

export type RuleLevel = 'redline' | 'guideline';

export interface RuleItem {
  id: string;
  level: RuleLevel;
  content: string;
  evidence?: EvidenceRef[];
}

export type ProjectStatus = 'active' | 'on_hold' | 'closed';

export type WorkstreamStatus = 'active' | 'needs_eval' | 'optional' | 'on_hold';

export interface Workstream {
  id: string;
  title: string;
  status: WorkstreamStatus;
  summary: string;
}

export type CardUpdateStatus = 'pending' | 'confirmed' | 'dismissed';

export interface CardUpdate {
  id: string;
  field: string;
  old_value: string;
  new_value: string;
  reason: string;
  status: CardUpdateStatus;
  evidence: EvidenceRef[];
}

export interface ConflictSide {
  person_id: string;
  stance: string;
  evidence: EvidenceRef[];
}

export interface Conflict {
  id: string;
  topic: string;
  sides: ConflictSide[];
}

export interface Project {
  id: string;
  name: string;
  client_org: string;
  partner_org?: string;
  status: ProjectStatus;
  stage: string;
  summary: string;
  workstreams: Workstream[];
  card_updates: CardUpdate[];
  conflicts: Conflict[];
  guardrails: RuleItem[];
}

export type PersonRole =
  | 'client_decision'
  | 'client_tech'
  | 'channel_partner'
  | 'internal_team'
  | 'other';

export interface Person {
  id: string;
  name: string;
  org: string;
  role: PersonRole;
  title?: string;
  concerns: string[];
  boundaries: RuleItem[];
}

export interface PeopleFile {
  people: Person[];
  version?: string;
}

export type BoardColumn = 'blocked' | 'todo' | 'resolved';

export interface CrossProjectRef {
  target_project_id: string;
  reason: string;
  transferred: boolean;
}

export interface BoardItem {
  id: string;
  title: string;
  description: string;
  column: BoardColumn;
  target_person_id?: string;
  deadline?: string;
  deliverable_path?: string;
  cross_project?: CrossProjectRef;
  raised_evidence?: EvidenceRef[];
  resolved_evidence?: EvidenceRef[];
  resolution_note?: string;
  resolved_by_user?: boolean;
}

export interface BoardFile {
  items: BoardItem[];
  version?: string;
}

export interface FirewallRuleCheck {
  rule_id: string;
  rule_summary: string;
  passed: boolean;
  note?: string;
}

export interface FirewallAuditRecord {
  checked_at: string;
  recipient_id?: string;
  input_digest?: string;
  content_version?: string;
  stale?: boolean;
  stale_reason?: string;
  passed: boolean;
  checks: FirewallRuleCheck[];
  auto_revised_note?: string;
}

export interface AuditsFile {
  records: Record<string, FirewallAuditRecord>;
}

export interface BoardTransition {
  item_id: string;
  title: string;
  from_column: BoardColumn | '';
  to_column: BoardColumn;
}

export interface ProjectDiff {
  computed_at: string;
  sources_changed: string[];
  card_updates_added: string[];
  people_changed: string[];
  board_transitions: BoardTransition[];
  deliverables_updated: string[];
  agent_md_changed: boolean;
}

export interface FileEntry {
  rel_path: string;
  size_bytes: number;
  lines: number;
  updated_at: string;
}

export interface ProjectSummary {
  id: string;
  name: string;
  client_org: string;
  partner_org?: string;
  status: ProjectStatus;
  stage: string;
  summary: string;
}

export interface CreateProjectInput {
  id?: string;
  name: string;
  client_org: string;
  partner_org?: string;
  status?: ProjectStatus;
  stage?: string;
  summary?: string;
  agent_md?: string;
}

// --- Eri / Agent Runtime Types ---

export type SessionStatus = 'idle' | 'running';
export type MessageRole = 'user' | 'assistant' | 'tool_result';
export type BlockType =
  | 'text'
  | 'thinking'
  | 'redacted_thinking'
  | 'tool_use'
  | 'tool_result'
  | 'media';
export type StopReason = 'stop' | 'toolUse' | 'length' | 'aborted' | 'error';
export type WireAPI =
  | 'openai-completions'
  | 'openai-responses'
  | 'anthropic-messages'
  | 'google-gemini';
export type ThinkingLevel = 'off' | 'low' | 'medium' | 'high' | 'xhigh' | 'max' | 'ultra';
export type ActionState = 'pending' | 'running' | 'ACCEPTED' | 'BLOCKED' | 'UNKNOWN';
export type RunStatus = 'queued' | 'running' | 'completed' | 'aborted' | 'failed';
export type InboxEventStatus = 'pending' | 'claimed' | 'discarded';

export interface Media {
  mime?: string;
  url?: string;
  data?: string;
}

export interface ContentBlock {
  type: BlockType;
  text?: string;
  signature?: string;
  redacted_data?: string;
  tool_use_id?: string;
  tool_name?: string;
  tool_input?: unknown;
  thought_signature?: string;
  tool_output?: string;
  is_error?: boolean;
  media?: Media;
}

export interface Usage {
  uncached_input_tokens: number;
  cache_read_tokens: number;
  cache_write_tokens: number;
  output_tokens: number;
  reasoning_tokens: number;
  has_cache_breakdown: boolean;
}

export interface Cost {
  status: 'exact' | 'estimated' | 'unknown';
  cost_usd: number | null;
}

export interface UsageSummary {
  tokens: Omit<Usage, 'has_cache_breakdown'>;
  cost: Cost;
  known_cost_usd: number;
  unknown_cost_count: number;
  main_cache_read_tokens: number;
  main_cache_input_tokens: number;
  main_cache_hit_rate: number | null;
  call_count: number;
}

export interface SessionMessageView {
  id: string;
  seq: number;
  run_id?: string;
  step_no: number;
  role: MessageRole;
  content: ContentBlock[];
  model?: string;
  stop_reason?: StopReason;
  error_message?: string;
  created_at: string;
}

export interface SessionActionView {
  id: string;
  run_id: string;
  message_id: string;
  step_no: number;
  action_index: number;
  tool_use_id: string;
  tool_name: string;
  resolved_target?: string;
  args?: unknown;
  side_effect: boolean;
  state: ActionState;
  result_summary?: string;
  error_message?: string;
  result_is_error?: boolean;
  result_metadata?: Record<string, string>;
  started_at?: string | null;
  finished_at?: string | null;
  created_at: string;
}

export interface SessionRunView {
  id: string;
  status: RunStatus;
  current_step: number;
  stop_reason?: StopReason;
  error_message?: string;
  created_at: string;
  finished_at?: string | null;
}

export interface ProjectSessionView {
  project_id: string;
  session_id: string;
  active_model: string;
  status: SessionStatus;
  active_run_id?: string;
  messages: SessionMessageView[];
  actions: SessionActionView[];
  runs: SessionRunView[];
}

export interface ModelInfo {
  ref: string;
  provider_id: string;
  model_id: string;
  display_name: string;
  is_default: boolean;
  is_firewall: boolean;
  supports_thinking: boolean;
  supports_tools: boolean;
  context_window?: number;
  max_output?: number;
}

// --- HTTP REST Request / Response Envelopes ---

export type ApiErrorCode =
  | 'not_found'
  | 'invalid_input'
  | 'conflict'
  | 'version_conflict'
  | 'evidence_broken'
  | 'deliverable_referenced'
  | 'agent_busy'
  | 'model_unavailable'
  | 'internal_error';

export interface ErrorDetail {
  code: ApiErrorCode | (string & {});
  message: string;
}

export interface ErrorResponse {
  error: ErrorDetail;
}

export interface HealthResponse {
  status: string;
}

export interface CompanyManualResponse {
  path: string;
  content: string;
  version: string;
}

export interface PutCompanyManualRequest {
  content: string;
  expected_version?: string;
}

export interface ProjectListResponse {
  projects: ProjectSummary[];
}

export interface ProjectResponse {
  project: Project;
  version?: string;
  card_update_versions?: Record<string, string>;
}

export interface ProjectDetailResponse {
  project: Project;
  people: PeopleFile;
  board: BoardFile;
  audits: AuditsFile;
  last_diff: ProjectDiff | null;
  agent_md: string;
  sources: FileEntry[];
  deliverables: FileEntry[];
  session: ProjectSessionView | null;
  project_version?: string;
  people_version?: string;
  board_version?: string;
  agent_md_version?: string;
  card_update_versions?: Record<string, string>;
}

export interface PatchProjectRequest {
  name?: string;
  client_org?: string;
  partner_org?: string;
  status?: ProjectStatus;
  stage?: string;
  summary?: string;
  workstreams?: Workstream[];
  conflicts?: Conflict[];
  guardrails?: RuleItem[];
  expected_version?: string;
}

export interface CardUpdateDecisionRequest {
  status: Extract<CardUpdateStatus, 'confirmed' | 'dismissed'>;
  expected_version?: string;
  expected_item_version?: string;
}

export interface PutPeopleRequest {
  people: Person[];
  expected_version?: string;
}

export interface PutBoardRequest {
  items: BoardItem[];
  expected_version?: string;
}

export interface TransferBoardItemRequest {
  target_project_id?: string;
}

export interface TransferBoardItemResponse {
  source_item: BoardItem;
  target_item: BoardItem | null;
  already_applied: boolean;
}

export interface ProjectDocResponse {
  path: string;
  content: string;
  version: string;
  latest_audit: FirewallAuditRecord | null;
}

export interface PutProjectDocRequest {
  path: string;
  content: string;
  expected_version?: string;
}

export interface DeleteProjectDocResponse {
  deleted: boolean;
  path: string;
}

export interface ReviewDeliverableRequest {
  path: string;
}

export interface ReviewDeliverableResponse {
  audit: FirewallAuditRecord;
  content_version?: string;
}

export interface ModelsResponse {
  default_model: string;
  firewall_model: string;
  models: ModelInfo[];
}

export interface SetSessionModelRequest {
  model: string;
}

export interface SetSessionModelResponse {
  project_id: string;
  session_id: string;
  active_model: string;
}

export interface SubmitPromptRequest {
  prompt: string;
  idempotency_key?: string;
  thinking_level?: ThinkingLevel | '';
}

export interface PromptSubmissionResponse {
  project_id: string;
  session_id: string;
  event_id: string;
  deduplicated: boolean;
}

export interface AbortRunResponse {
  project_id: string;
  aborted: boolean;
}

export interface ResetWorkspaceResponse {
  reset: boolean;
  projects: ProjectSummary[];
}

// --- Built-in Role Communication Tips (mirroring workspace.DefaultRoleTips) ---

export const DEFAULT_ROLE_TIPS: Record<PersonRole, readonly string[]> = {
  client_decision: [
    '注意采购合规边界（如单一来源限额、立项名目匹配）',
    '不越界承诺非本方资质或许可范围的结论',
    '沟通直击交付范围与风险控制，少发泛泛公司宣传材料',
  ],
  client_tech: [
    '优先提供可实测的样片、接口样例与准确技术参数',
    '提前对齐现场配合条件（水深、点位基准、数据格式与时间同步方式）',
  ],
  channel_partner: [
    '确认对外交付材料是否需隐去我方公司名（渠道白牌保护）及报价单抬头',
    '代理单方口头估价未获终端业主确认前，严禁直接向业主提及',
  ],
  internal_team: [
    '请求研发或工程评估时，同步客户真实工况、具体实验用途及历史固件/设备背景',
    '请求商务核价时，明确服务范围增减及差旅费用是否单列',
  ],
  other: [],
};
