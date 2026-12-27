import type {
  BoardColumn,
  BoardItem,
  CardUpdate,
  Conflict,
  FirewallAuditRecord,
  Person,
  PersonRole,
} from '../api/types';
import { pathBasename } from './utils';

export const BOARD_DRAG_MIME = 'application/x-cangting-board-item';

export type CopilotContextKind =
  | 'board_item'
  | 'deliverable'
  | 'person'
  | 'card_update'
  | 'conflict';

export interface CopilotContextItem {
  key: string;
  projectId: string;
  kind: CopilotContextKind;
  label: string;
  subtitle?: string;
  /** Grounded single-line context summary injected into the prompt at send time. */
  contextLine: string;
}

const BOARD_COLUMN_TEXT: Record<BoardColumn, string> = {
  blocked: '待核实卡点',
  todo: '待推进',
  resolved: '已解决',
};

const ROLE_TEXT: Record<PersonRole, string> = {
  client_decision: '业主决策人',
  client_tech: '一线技术/执行',
  channel_partner: '渠道/合作方',
  internal_team: '内部协作',
  other: '其他干系人',
};

const CONTEXT_HEADER = '【引用上下文】';
const USER_REQUEST_PREFIX = '用户要求：';

function cleanSnippet(raw: string | undefined, maxLen = 120): string {
  if (!raw) return '';
  const compact = raw.replace(/\s+/g, ' ').trim();
  if (compact.length <= maxLen) return compact;
  return `${compact.slice(0, maxLen)}…`;
}

export function buildBoardItemContext(
  projectId: string,
  item: BoardItem,
  personName?: string
): CopilotContextItem {
  const metaParts: string[] = [BOARD_COLUMN_TEXT[item.column]];
  if (personName) metaParts.push(`关联人物：${personName}`);
  if (item.deadline) metaParts.push(`截止：${item.deadline}`);
  if (item.deliverable_path) {
    metaParts.push(`关联草稿：${item.deliverable_path}`);
  }
  const desc = cleanSnippet(item.description, 140);
  const contextLine = `[看板事项] ${item.title}（${metaParts.join(' · ')}）${desc ? `｜说明：${desc}` : ''}`;

  return {
    key: `board_item:${item.id}`,
    projectId,
    kind: 'board_item',
    label: item.title,
    subtitle: BOARD_COLUMN_TEXT[item.column],
    contextLine,
  };
}

export function isDeliverableAlignedWithRecipient(
  relPath: string,
  targetPersonId?: string
): boolean {
  if (!targetPersonId || !relPath) return true;
  const parts = relPath.split('/');
  if (parts.length < 3) return true;
  const bucket = parts[1];
  return bucket === '_shared' || bucket === targetPersonId;
}

export function buildDeliverableContext(
  projectId: string,
  relPath: string,
  audit?: FirewallAuditRecord
): CopilotContextItem {
  const filename = pathBasename(relPath);
  const failedCount = audit ? audit.checks.filter((c) => !c.passed).length : 0;
  const auditLabel = audit
    ? audit.stale
      ? '规则或正文已变更 · 待重审'
      : audit.passed
        ? '已过审'
        : `审校拦截（${failedCount} 项待修）`
    : '待审校';
  const contextLine = `[交付草稿] ${filename}（路径：${relPath} · 状态：${auditLabel}）`;
  return {
    key: `deliverable:${relPath}`,
    projectId,
    kind: 'deliverable',
    label: filename,
    subtitle: auditLabel,
    contextLine,
  };
}

export function buildPersonContext(projectId: string, person: Person): CopilotContextItem {
  const roleLabel = ROLE_TEXT[person.role] ?? person.role;
  const meta = [roleLabel, person.org, person.title].filter(Boolean).join(' · ');
  const redlineCount = person.boundaries.filter((b) => b.level === 'redline').length;
  const contextLine = `[干系人] ${person.name}（${meta}${redlineCount > 0 ? ` · ${redlineCount} 条沟通红线` : ''}）`;
  return {
    key: `person:${person.id}`,
    projectId,
    kind: 'person',
    label: person.name,
    subtitle: roleLabel,
    contextLine,
  };
}

export function buildCardUpdateContext(
  projectId: string,
  update: CardUpdate,
  fieldLabel: string
): CopilotContextItem {
  const summary = cleanSnippet(update.new_value || update.reason, 120);
  const contextLine = `[项目卡变更] ${fieldLabel}：${summary}`;
  return {
    key: `card_update:${update.id}`,
    projectId,
    kind: 'card_update',
    label: `${fieldLabel}变更`,
    subtitle: cleanSnippet(update.new_value, 36),
    contextLine,
  };
}

export function buildConflictContext(
  projectId: string,
  conflict: Conflict
): CopilotContextItem {
  const stances = conflict.sides
    .map((s) => cleanSnippet(s.stance, 48))
    .filter(Boolean)
    .join(' vs ');
  const contextLine = `[口径分歧] ${conflict.topic}${stances ? `（${stances}）` : ''}`;
  return {
    key: `conflict:${conflict.id}`,
    projectId,
    kind: 'conflict',
    label: cleanSnippet(conflict.topic, 28) || '口径分歧',
    subtitle: '口径分歧',
    contextLine,
  };
}

export function composePromptWithContexts(
  userText: string,
  contexts: readonly CopilotContextItem[]
): string {
  const trimmed = userText.trim();
  if (contexts.length === 0) return trimmed;
  const lines = contexts.map((ctx) => `- ${ctx.contextLine}`).join('\n');
  return `${CONTEXT_HEADER}\n${lines}\n\n${USER_REQUEST_PREFIX}${trimmed}`;
}

export interface ParsedContextBadge {
  kindLabel: string;
  label: string;
  fullLine: string;
}

export interface ParsedUserPrompt {
  contexts: ParsedContextBadge[];
  userText: string;
}

/** Parses prompts sent with attached context chips so MessageList renders clean context pills. */
export function parsePromptWithContexts(raw: string): ParsedUserPrompt | null {
  if (!raw.startsWith(`${CONTEXT_HEADER}\n`)) return null;
  const splitToken = `\n\n${USER_REQUEST_PREFIX}`;
  const splitIdx = raw.indexOf(splitToken);
  if (splitIdx < 0) return null;

  const headerBody = raw.slice(CONTEXT_HEADER.length + 1, splitIdx);
  const userText = raw.slice(splitIdx + splitToken.length);
  const contexts: ParsedContextBadge[] = [];

  for (const rawLine of headerBody.split('\n')) {
    const line = rawLine.replace(/^- /, '').trim();
    if (!line) continue;
    const match = /^\[([^\]]+)\]\s*(.+)$/.exec(line);
    if (match) {
      const kindLabel = match[1];
      const rest = match[2];
      const titleEnd = rest.search(/[（｜]/);
      const label = (titleEnd > 0 ? rest.slice(0, titleEnd) : rest).trim();
      contexts.push({ kindLabel, label, fullLine: line });
    } else {
      contexts.push({ kindLabel: '引用', label: cleanSnippet(line, 40), fullLine: line });
    }
  }

  if (contexts.length === 0) return null;
  return { contexts, userText };
}
