import type { ContentBlock, SessionActionView, SessionMessageView } from '../api/types';
import type { StreamDraft } from '../api/sse';
import { pathBasename } from '../lib/utils';
import type { SidePeekTarget } from '../store/WorkbenchContext';

export type ActionTone = 'pending' | 'running' | 'success' | 'intercepted' | 'error' | 'unknown';

export type InterceptionKind = 'firewall' | 'policy' | 'guard_lock' | 'guard_gate' | 'error';

export interface ToolContextEntry {
  toolName?: string;
  input?: unknown;
  output?: string;
  isError?: boolean;
}

export interface ActionDisplaySummary {
  tone: ActionTone;
  verb: string;
  targetLabel: string;
  queryLabel?: string;
  normalizedPath: string;
  suffix?: string;
  durationLabel?: string;
  title: string;
  isError: boolean;
  isIntercepted: boolean;
  interceptionKind?: InterceptionKind;
  interceptionTitle?: string;
  badgeText?: string;
  firewallPassed: boolean;
  sidePeekTarget: SidePeekTarget | null;
  errorDetail?: string;
  outputDetail?: string;
  argsObject: Record<string, unknown> | null;
}

const WORKSPACE_PREFIX = 'workspace:';

const FIREWALL_PATTERN =
  /firewall|防火墙|redline|违规|审校未通过|审校判定未通过|outbound deliverable blocked|fail-closed/i;
const GUARD_LOCK_PATTERN =
  /cannot revert|overwrite user-decided|decision regression|resolved_by_user|人工已锁定|不可回退|禁退回/i;
const GUARD_GATE_PATTERN =
  /guard:|cangting_guard|read-only|read_only|source_immutable|immutable|not permitted|outside visible workspace|reviewer unavailable|candidate content validation|evidence.*not found|quote.*not found/i;

const GUARD_ERROR_CODES = new Set([
  'read_only',
  'source_immutable',
  'validation_failed',
  'firewall_rejected',
  'decision_regression',
]);

/** Strips optional `workspace:` / `./` prefixes and normalizes slashes. */
export function normalizeWorkspacePath(raw?: string): string {
  if (!raw) return '';
  let s = raw.trim();
  if (!s) return '';
  if (s.toLowerCase().startsWith(WORKSPACE_PREFIX)) {
    s = s.slice(WORKSPACE_PREFIX.length);
  }
  s = s.replace(/\\/g, '/').replace(/^\/+/, '');
  while (s.startsWith('./')) {
    s = s.slice(2);
  }
  if (s.length > 1) {
    s = s.replace(/\/+$/, '');
  }
  return s;
}

function asRecord(val: unknown): Record<string, unknown> | null {
  if (val && typeof val === 'object' && !Array.isArray(val)) {
    return val as Record<string, unknown>;
  }
  if (typeof val === 'string') {
    const trimmed = val.trim();
    if (trimmed.startsWith('{') && trimmed.endsWith('}')) {
      try {
        const parsed: unknown = JSON.parse(trimmed);
        if (parsed && typeof parsed === 'object' && !Array.isArray(parsed)) {
          return parsed as Record<string, unknown>;
        }
      } catch {
        return null;
      }
    }
  }
  return null;
}

function getStringField(rec: Record<string, unknown> | null, keys: string[]): string {
  if (!rec) return '';
  for (const key of keys) {
    const val = rec[key];
    if (typeof val === 'string' && val.trim()) {
      return val.trim();
    }
  }
  return '';
}

/** Formats milliseconds into a compact human-readable duration string. */
export function formatActionDuration(startedAt?: string | null, finishedAt?: string | null): string {
  if (!startedAt || !finishedAt) return '';
  const startMs = Date.parse(startedAt);
  const endMs = Date.parse(finishedAt);
  if (!Number.isFinite(startMs) || !Number.isFinite(endMs) || endMs < startMs) {
    return '';
  }
  const ms = endMs - startMs;
  if (ms < 1000) return `${ms}ms`;
  if (ms < 60_000) return `${(ms / 1000).toFixed(1)}s`;
  const mins = Math.floor(ms / 60_000);
  const secs = Math.round((ms % 60_000) / 1000);
  return `${mins}m${secs}s`;
}

/**
 * Extracts a Side Peek target when a workspace path points to a previewable document
 * belonging to the active project (or the global company manual).
 */
export function resolveSidePeekTarget(
  normalizedPath: string,
  currentProjectId?: string | null
): SidePeekTarget | null {
  if (!normalizedPath) return null;

  if (normalizedPath === 'company/product-manual.md') {
    return { kind: 'company_manual' };
  }

  let projectRel = normalizedPath;
  const projMatch = /^projects\/([^/]+)\/(.+)$/.exec(normalizedPath);
  if (projMatch) {
    const [, pathProjectId, rest] = projMatch;
    if (currentProjectId && pathProjectId !== currentProjectId) {
      return null;
    }
    projectRel = rest;
  }

  if (projectRel === 'AGENT.md') {
    return { kind: 'agent_md' };
  }
  if (/^sources\/[^/]+\.md$/.test(projectRel)) {
    return { kind: 'evidence', sourcePath: projectRel, title: '原始资料预览' };
  }
  if (/^deliverables\/[^/]+\/[^/]+\.md$/.test(projectRel)) {
    return { kind: 'deliverable', path: projectRel };
  }
  return null;
}

/** Formats a workspace-relative path for compact single-row display. */
export function formatDisplayPath(normalizedPath: string, currentProjectId?: string | null): string {
  if (!normalizedPath) return '';
  if (normalizedPath === '.') return '.';

  let display = normalizedPath;
  if (currentProjectId) {
    const prefix = `projects/${currentProjectId}/`;
    if (display.startsWith(prefix)) {
      display = display.slice(prefix.length);
    } else if (display === `projects/${currentProjectId}`) {
      return display;
    }
  }

  if (
    display === 'board.json' ||
    display === 'project.json' ||
    display === 'people.json' ||
    display === 'AGENT.md'
  ) {
    return display;
  }
  return display;
}

function resolveSemanticVerb(toolName: string, normalizedPath: string): string {
  const lowerPath = normalizedPath.toLowerCase();
  const base = pathBasename(lowerPath);
  const isSource = /(?:^|\/)sources\//.test(lowerPath);
  const isDeliverable = /(?:^|\/)deliverables\//.test(lowerPath);
  const isCompany = lowerPath === 'company' || lowerPath.startsWith('company/');

  switch (toolName) {
    case 'ls':
      return '浏览目录';
    case 'grep':
      return '检索原文';
    case 'read':
      if (isSource) return '读取资料';
      if (isDeliverable) return '读取交付件';
      if (isCompany) return '读取公司手册';
      if (base === 'agent.md') return '读取项目记忆';
      if (base === 'project.json') return '读取项目卡';
      if (base === 'people.json') return '读取人物档案';
      if (base === 'board.json') return '读取看板';
      return '读取文件';
    case 'write':
      if (isSource) return '归档资料';
      if (isDeliverable) return '起草交付件';
      if (isCompany) return '写入公司手册';
      if (base === 'agent.md') return '更新项目记忆';
      if (base === 'project.json') return '更新项目卡';
      if (base === 'people.json') return '更新人物档案';
      if (base === 'board.json') return '更新看板';
      return '写入文件';
    case 'edit':
      if (isSource) return '编辑资料';
      if (isDeliverable) return '修订交付件';
      if (isCompany) return '编辑公司手册';
      if (base === 'agent.md') return '更新项目记忆';
      if (base === 'project.json') return '更新项目卡';
      if (base === 'people.json') return '更新人物档案';
      if (base === 'board.json') return '更新看板';
      return '修改文件';
    case 'rm':
      if (isDeliverable) return '清理交付件';
      return '删除文件';
    default:
      return toolName || '工具调用';
  }
}

function classifyFailure(
  action: SessionActionView,
  combinedError: string
): { kind: InterceptionKind; title: string; badgeText: string } {
  if (action.state === 'BLOCKED') {
    return {
      kind: 'policy',
      title: 'PolicyHook 权限门禁已拦截',
      badgeText: '防火墙/门禁已拦截',
    };
  }

  const errorCode = action.result_metadata?.error_code?.trim().toLowerCase() ?? '';
  if (FIREWALL_PATTERN.test(combinedError) || errorCode === 'firewall_rejected') {
    return {
      kind: 'firewall',
      title: '独立防火墙审校已拦截',
      badgeText: '防火墙/门禁已拦截',
    };
  }
  if (GUARD_LOCK_PATTERN.test(combinedError) || errorCode === 'decision_regression') {
    return {
      kind: 'guard_lock',
      title: '人工决策防回退门禁已拦截',
      badgeText: '防火墙/门禁已拦截',
    };
  }
  if (GUARD_GATE_PATTERN.test(combinedError) || GUARD_ERROR_CODES.has(errorCode)) {
    return {
      kind: 'guard_gate',
      title: '落盘确定性门禁已拦截',
      badgeText: '防火墙/门禁已拦截',
    };
  }

  return {
    kind: 'error',
    title: '工具执行失败',
    badgeText: '执行失败',
  };
}

/** Builds a lookup map of tool inputs and tool outputs indexed by `tool_use_id`. */
export function buildToolContextMap(
  messages: SessionMessageView[],
  drafts: StreamDraft[]
): Map<string, ToolContextEntry> {
  const map = new Map<string, ToolContextEntry>();

  const ingestBlocks = (blocks: ContentBlock[]) => {
    for (const block of blocks) {
      if (block.type === 'tool_use' && block.tool_use_id) {
        const prev = map.get(block.tool_use_id) ?? {};
        map.set(block.tool_use_id, {
          ...prev,
          toolName: block.tool_name ?? prev.toolName,
          input: block.tool_input ?? prev.input,
        });
      } else if (block.type === 'tool_result' && block.tool_use_id) {
        const prev = map.get(block.tool_use_id) ?? {};
        map.set(block.tool_use_id, {
          ...prev,
          toolName: block.tool_name ?? prev.toolName,
          output: block.tool_output ?? prev.output,
          isError: block.is_error ?? prev.isError,
        });
      }
    }
  };

  for (const msg of messages) {
    ingestBlocks(msg.content ?? []);
  }
  for (const draft of drafts) {
    ingestBlocks(draft.content ?? []);
  }
  return map;
}

/** Summarizes a single `SessionActionView` for compact high-density disclosure rendering. */
export function summarizeSessionAction(
  action: SessionActionView,
  currentProjectId?: string | null,
  toolContext?: ToolContextEntry
): ActionDisplaySummary {
  const argsObject = asRecord(action.args) ?? asRecord(toolContext?.input);
  const rawPath =
    action.resolved_target ||
    action.result_metadata?.path ||
    action.result_metadata?.target ||
    getStringField(argsObject, ['path']);
  const normalizedPath = normalizeWorkspacePath(rawPath);
  const query =
    action.tool_name === 'grep'
      ? action.result_metadata?.query || getStringField(argsObject, ['query', 'pattern'])
      : '';

  const verb = resolveSemanticVerb(action.tool_name, normalizedPath);
  const displayPath = formatDisplayPath(normalizedPath, currentProjectId);
  const targetLabel = action.tool_name === 'grep' ? '' : displayPath;
  const queryLabel = query ? `"${query}"` : undefined;

  const isRunning = action.state === 'running';
  const isPending = action.state === 'pending';
  const isUnknown = action.state === 'UNKNOWN';
  const isBlocked = action.state === 'BLOCKED';
  const isError =
    isBlocked ||
    Boolean(action.result_is_error) ||
    Boolean(action.error_message) ||
    Boolean(toolContext?.isError);

  const errorDetail = [action.error_message, toolContext?.isError ? toolContext.output : '']
    .filter((s): s is string => Boolean(s && s.trim()))
    .filter((val, idx, arr) => arr.indexOf(val) === idx)
    .join('\n') || (isError ? action.result_summary : undefined);

  const outputDetail = !isError
    ? toolContext?.output || action.result_summary
    : toolContext?.output && toolContext.output !== action.error_message
      ? toolContext.output
      : action.result_summary && action.result_summary !== action.error_message
        ? action.result_summary
        : undefined;

  const combinedFailureText = [errorDetail, action.result_summary].filter(Boolean).join('\n');
  const failureInfo = isError ? classifyFailure(action, combinedFailureText) : null;
  const isIntercepted = Boolean(failureInfo && failureInfo.kind !== 'error');

  let tone: ActionTone = 'success';
  if (isIntercepted) {
    tone = 'intercepted';
  } else if (isError) {
    tone = 'error';
  } else if (isRunning) {
    tone = 'running';
  } else if (isPending) {
    tone = 'pending';
  } else if (isUnknown) {
    tone = 'unknown';
  }

  const isDeliverableWrite =
    (action.tool_name === 'write' || action.tool_name === 'edit') &&
    /(?:^|\/)deliverables\//.test(normalizedPath.toLowerCase());
  const combinedSuccessText = [action.result_summary, toolContext?.output]
    .filter(Boolean)
    .join('\n');
  const firewallPassed =
    tone === 'success' &&
    (isDeliverableWrite || /firewall audit passed/i.test(combinedSuccessText));

  const suffixParts: string[] = [];
  if (action.tool_name === 'grep') {
    if (displayPath && displayPath !== '.') {
      suffixParts.push(displayPath);
    }
    if (action.result_metadata?.match_count) {
      suffixParts.push(`${action.result_metadata.match_count} 处匹配`);
    }
  } else if (action.tool_name === 'ls' && action.result_metadata?.entry_count) {
    suffixParts.push(`${action.result_metadata.entry_count} 项`);
  }

  const durationLabel = formatActionDuration(action.started_at, action.finished_at);
  const canPreviewTarget = !(action.tool_name === 'rm' && tone === 'success');
  const sidePeekTarget = canPreviewTarget
    ? resolveSidePeekTarget(normalizedPath, currentProjectId)
    : null;

  const title = [verb, queryLabel ?? (normalizedPath || undefined)].filter(Boolean).join(' · ');

  return {
    tone,
    verb,
    targetLabel,
    queryLabel,
    normalizedPath,
    suffix: suffixParts.length > 0 ? suffixParts.join(' · ') : undefined,
    durationLabel: durationLabel || undefined,
    title,
    isError,
    isIntercepted,
    interceptionKind: failureInfo?.kind,
    interceptionTitle: failureInfo?.title,
    badgeText: failureInfo?.badgeText,
    firewallPassed,
    sidePeekTarget,
    errorDetail: errorDetail || undefined,
    outputDetail: outputDetail || undefined,
    argsObject,
  };
}

/**
 * Identifies succeeded mutating actions that self-healed an earlier intercepted write/edit
 * to the exact same normalized workspace path within the same run.
 */
export function detectSelfHealedActions(
  actions: SessionActionView[],
  currentProjectId?: string | null,
  toolContextMap?: Map<string, ToolContextEntry>
): { healedByActionId: Set<string>; recoveredBlockedIds: Set<string> } {
  const healedByActionId = new Set<string>();
  const recoveredBlockedIds = new Set<string>();
  const pendingBlockedByKey = new Map<string, string[]>();

  for (const act of actions) {
    if (act.tool_name !== 'write' && act.tool_name !== 'edit') continue;
    const summary = summarizeSessionAction(
      act,
      currentProjectId,
      toolContextMap?.get(act.tool_use_id)
    );
    if (!summary.normalizedPath) continue;
    const key = `${act.run_id}::${summary.normalizedPath}`;
    if (summary.isIntercepted) {
      const list = pendingBlockedByKey.get(key) ?? [];
      list.push(act.id);
      pendingBlockedByKey.set(key, list);
    } else if (summary.tone === 'success') {
      const blockedList = pendingBlockedByKey.get(key);
      if (blockedList && blockedList.length > 0) {
        healedByActionId.add(act.id);
        for (const blockedId of blockedList) {
          recoveredBlockedIds.add(blockedId);
        }
        pendingBlockedByKey.delete(key);
      }
    }
  }

  return { healedByActionId, recoveredBlockedIds };
}

/** Formats tool arguments compactly while truncating bulky file bodies. */
export function formatCompactArgs(args: Record<string, unknown> | null): string {
  if (!args || Object.keys(args).length === 0) return '';
  const sanitized: Record<string, unknown> = {};
  for (const [k, v] of Object.entries(args)) {
    if (typeof v === 'string' && v.length > 260) {
      sanitized[k] = `${v.slice(0, 220)}…（共 ${v.length} 字符）`;
    } else {
      sanitized[k] = v;
    }
  }
  try {
    return JSON.stringify(sanitized, null, 2);
  } catch {
    return '';
  }
}
