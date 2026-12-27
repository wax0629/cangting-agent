import type { SessionActionView, SessionMessageView } from '../api/types';
import {
  normalizeWorkspacePath,
  type ActionDisplaySummary,
  type ToolContextEntry,
  makeToolUseKey,
} from '../copilot/actionUtils';
import type { WorkbenchView } from '../store/WorkbenchContext';
import { pathBasename } from './utils';

export type DiffLineKind = 'context' | 'add' | 'remove' | 'ellipsis';

export interface DiffLine {
  kind: DiffLineKind;
  text: string;
  omittedCount?: number;
}

export interface DiffHunk {
  kind: 'edit' | 'write_diff' | 'write_new';
  title?: string;
  lines: DiffLine[];
  addedCount: number;
  removedCount: number;
}

export interface StructuredDiffEntry {
  fieldLabel: string;
  before?: string;
  after?: string;
  kind: 'added' | 'removed' | 'changed';
}

export interface AiFileDiff {
  path: string;
  title: string;
  fileKind: 'markdown' | 'json';
  targetView?: WorkbenchView;
  mode: 'edit' | 'write_diff' | 'write_new';
  hunks: DiffHunk[];
  structuredEntries: StructuredDiffEntry[];
  addedLines: number;
  removedLines: number;
}

export interface InlineHighlightSegment {
  text: string;
  emphasized: boolean;
}

const MAX_LCS_CELLS = 160_000;
const CONTEXT_RADIUS = 2;

const JSON_FIELD_LABELS: Record<string, string> = {
  name: '项目名称',
  client_org: '客户单位',
  partner_org: '合作方',
  status: '状态',
  stage: '当前阶段',
  summary: '项目摘要',
  title: '标题',
  description: '说明',
  column: '状态列',
  deadline: '截止时间',
  deliverable_path: '关联草稿',
  resolution_note: '解决说明',
  target_person_id: '关联人物',
  reason: '原因',
  field: '变更字段',
  old_value: '原记录',
  new_value: '最新核实',
  content: '守则/边界内容',
  level: '约束级别',
  topic: '分歧议题',
  stance: '立场说明',
  quote: '依据原话',
  source_path: '证据来源',
  org: '所属单位',
  role: '角色',
  concerns: '核心关注点',
  boundaries: '个人沟通边界',
};

const ENUM_VALUE_LABELS: Record<string, string> = {
  blocked: '待核实卡点',
  todo: '待推进',
  resolved: '已解决',
  redline: '硬红线',
  guideline: '沟通建议',
  active: '推进中',
  needs_eval: '待评估',
  optional: '可选',
  on_hold: '暂缓',
  closed: '已结项',
  pending: '待拍板',
  confirmed: '已采纳',
  dismissed: '已忽略',
};

function splitLines(text: string): string[] {
  if (!text) return [];
  return text.replace(/\r\n/g, '\n').replace(/\r/g, '\n').split('\n');
}

function getStringProp(rec: Record<string, unknown> | null, keys: string[]): string | undefined {
  if (!rec) return undefined;
  for (const k of keys) {
    const val = rec[k];
    if (typeof val === 'string') return val;
  }
  return undefined;
}

/**
 * Computes line-level diff between `before` and `after` using LCS for normal files
 * and trimmed common prefix/suffix fallback for very large files.
 */
export function computeLineDiff(
  before: string,
  after: string,
  options?: { collapseContext?: boolean }
): { lines: DiffLine[]; addedCount: number; removedCount: number } {
  const a = splitLines(before);
  const b = splitLines(after);

  let prefix = 0;
  while (prefix < a.length && prefix < b.length && a[prefix] === b[prefix]) {
    prefix += 1;
  }

  let suffix = 0;
  while (
    suffix < a.length - prefix &&
    suffix < b.length - prefix &&
    a[a.length - 1 - suffix] === b[b.length - 1 - suffix]
  ) {
    suffix += 1;
  }

  const aMid = a.slice(prefix, a.length - suffix);
  const bMid = b.slice(prefix, b.length - suffix);

  const raw: DiffLine[] = [];
  for (let i = 0; i < prefix; i += 1) {
    raw.push({ kind: 'context', text: a[i] });
  }

  if (aMid.length === 0 && bMid.length === 0) {
    // identical
  } else if (aMid.length * bMid.length > MAX_LCS_CELLS) {
    for (const line of aMid) raw.push({ kind: 'remove', text: line });
    for (const line of bMid) raw.push({ kind: 'add', text: line });
  } else {
    const m = aMid.length;
    const n = bMid.length;
    const dp = new Int32Array((m + 1) * (n + 1));
    const stride = n + 1;
    for (let i = m - 1; i >= 0; i -= 1) {
      for (let j = n - 1; j >= 0; j -= 1) {
        if (aMid[i] === bMid[j]) {
          dp[i * stride + j] = dp[(i + 1) * stride + (j + 1)] + 1;
        } else {
          const down = dp[(i + 1) * stride + j];
          const right = dp[i * stride + (j + 1)];
          dp[i * stride + j] = down >= right ? down : right;
        }
      }
    }

    let i = 0;
    let j = 0;
    while (i < m && j < n) {
      if (aMid[i] === bMid[j]) {
        raw.push({ kind: 'context', text: aMid[i] });
        i += 1;
        j += 1;
      } else if (dp[(i + 1) * stride + j] >= dp[i * stride + (j + 1)]) {
        raw.push({ kind: 'remove', text: aMid[i] });
        i += 1;
      } else {
        raw.push({ kind: 'add', text: bMid[j] });
        j += 1;
      }
    }
    while (i < m) {
      raw.push({ kind: 'remove', text: aMid[i] });
      i += 1;
    }
    while (j < n) {
      raw.push({ kind: 'add', text: bMid[j] });
      j += 1;
    }
  }

  for (let i = a.length - suffix; i < a.length; i += 1) {
    raw.push({ kind: 'context', text: a[i] });
  }

  let addedCount = 0;
  let removedCount = 0;
  for (const line of raw) {
    if (line.kind === 'add') addedCount += 1;
    if (line.kind === 'remove') removedCount += 1;
  }

  if (!options?.collapseContext) {
    return { lines: raw, addedCount, removedCount };
  }

  // Collapse long unchanged context spans, keeping CONTEXT_RADIUS lines around changes.
  const keep = new Uint8Array(raw.length);
  for (let idx = 0; idx < raw.length; idx += 1) {
    if (raw[idx].kind !== 'context') {
      const start = Math.max(0, idx - CONTEXT_RADIUS);
      const end = Math.min(raw.length - 1, idx + CONTEXT_RADIUS);
      for (let k = start; k <= end; k += 1) {
        keep[k] = 1;
      }
    }
  }

  const collapsed: DiffLine[] = [];
  let omitted = 0;
  for (let idx = 0; idx < raw.length; idx += 1) {
    if (keep[idx]) {
      if (omitted > 0) {
        collapsed.push({
          kind: 'ellipsis',
          text: `已省略 ${omitted} 行未改动内容`,
          omittedCount: omitted,
        });
        omitted = 0;
      }
      collapsed.push(raw[idx]);
    } else {
      omitted += 1;
    }
  }
  if (omitted > 0) {
    collapsed.push({
      kind: 'ellipsis',
      text: `已省略 ${omitted} 行未改动内容`,
      omittedCount: omitted,
    });
  }

  return { lines: collapsed, addedCount, removedCount };
}

/** Computes character-level common prefix/suffix highlight for a single modified line pair. */
export function computeInlineHighlight(
  before: string,
  after: string
): { beforeSegs: InlineHighlightSegment[]; afterSegs: InlineHighlightSegment[] } {
  if (!before || !after || before === after) {
    return {
      beforeSegs: [{ text: before, emphasized: false }],
      afterSegs: [{ text: after, emphasized: false }],
    };
  }
  const aChars = Array.from(before);
  const bChars = Array.from(after);
  let prefix = 0;
  while (prefix < aChars.length && prefix < bChars.length && aChars[prefix] === bChars[prefix]) {
    prefix += 1;
  }
  let suffix = 0;
  while (
    suffix < aChars.length - prefix &&
    suffix < bChars.length - prefix &&
    aChars[aChars.length - 1 - suffix] === bChars[bChars.length - 1 - suffix]
  ) {
    suffix += 1;
  }
  const unchangedChars = prefix + suffix;
  const maxLen = Math.max(aChars.length, bChars.length);
  // Skip noisy inline highlights when the entire sentence was rewritten.
  if (unchangedChars === 0 || unchangedChars / maxLen < 0.2) {
    return {
      beforeSegs: [{ text: before, emphasized: false }],
      afterSegs: [{ text: after, emphasized: false }],
    };
  }

  const buildSegs = (chars: string[]): InlineHighlightSegment[] => {
    const segs: InlineHighlightSegment[] = [];
    const pre = chars.slice(0, prefix).join('');
    const mid = chars.slice(prefix, chars.length - suffix).join('');
    const suf = chars.slice(chars.length - suffix).join('');
    if (pre) segs.push({ text: pre, emphasized: false });
    if (mid) segs.push({ text: mid, emphasized: true });
    if (suf) segs.push({ text: suf, emphasized: false });
    return segs;
  };

  return {
    beforeSegs: buildSegs(aChars),
    afterSegs: buildSegs(bChars),
  };
}

/** Strips optional line-number prefixes produced by Eri's read tool so diffs match raw content. */
function cleanReadToolOutput(raw: string): string {
  const normalized = raw.replace(/\r\n/g, '\n').replace(/\r/g, '\n');
  const lines = normalized.split('\n');
  const nonEmpty = lines.filter((l) => l.trim().length > 0);
  if (nonEmpty.length === 0) return normalized;

  // Match patterns like "1: text", "  12\ttext", "12 | text"
  const numberedPattern = /^\s*\d+(?:\t|: |\s\|\s)(.*)$/;
  const matchedCount = nonEmpty.filter((l) => numberedPattern.test(l)).length;
  if (matchedCount / nonEmpty.length >= 0.8) {
    return lines
      .map((line) => {
        const m = numberedPattern.exec(line);
        return m ? m[1] : line;
      })
      .join('\n');
  }
  return normalized;
}

function humanizeJsonValue(rawVal: string): string {
  const trimmed = rawVal.trim().replace(/,$/, '').trim();
  if (trimmed.startsWith('"') && trimmed.endsWith('"')) {
    try {
      const parsed = JSON.parse(trimmed);
      if (typeof parsed === 'string') {
        return ENUM_VALUE_LABELS[parsed] ?? parsed;
      }
    } catch {
      const inner = trimmed.slice(1, -1);
      return ENUM_VALUE_LABELS[inner] ?? inner;
    }
  }
  return ENUM_VALUE_LABELS[trimmed] ?? trimmed;
}

function parseJsonKeyValueLine(
  line: string
): { fieldKey: string; fieldLabel: string; value: string } | null {
  const m = /^\s*"([a-zA-Z0-9_]+)"\s*:\s*(.+?)\s*,?\s*$/.exec(line);
  if (!m) return null;
  const fieldKey = m[1];
  const rawVal = m[2].trim();
  if (rawVal === '{' || rawVal === '[' || rawVal === '[]' || rawVal === '{}') {
    return null;
  }
  if (fieldKey === 'id' || fieldKey === 'resolved_by_user') {
    return null;
  }
  const fieldLabel = JSON_FIELD_LABELS[fieldKey];
  if (!fieldLabel) return null;
  return {
    fieldKey,
    fieldLabel,
    value: humanizeJsonValue(rawVal),
  };
}

function parseStandaloneQuotedLine(line: string): string | null {
  const trimmed = line.trim().replace(/,$/, '').trim();
  if (trimmed.startsWith('"') && trimmed.endsWith('"') && trimmed.length > 2) {
    return humanizeJsonValue(trimmed);
  }
  return null;
}

/** Extracts human-readable Chinese field/sentence diffs from JSON edit/write hunks. */
export function extractStructuredJsonEntries(hunks: readonly DiffHunk[]): StructuredDiffEntry[] {
  const entries: StructuredDiffEntry[] = [];

  for (const hunk of hunks) {
    const removedFields: { key: string; label: string; value: string; matched?: boolean }[] = [];
    const addedFields: { key: string; label: string; value: string; matched?: boolean }[] = [];
    const removedItems: string[] = [];
    const addedItems: string[] = [];

    for (const line of hunk.lines) {
      if (line.kind !== 'remove' && line.kind !== 'add') continue;
      const kv = parseJsonKeyValueLine(line.text);
      if (kv) {
        if (line.kind === 'remove') {
          removedFields.push({ key: kv.fieldKey, label: kv.fieldLabel, value: kv.value });
        } else {
          addedFields.push({ key: kv.fieldKey, label: kv.fieldLabel, value: kv.value });
        }
        continue;
      }
      const standalone = parseStandaloneQuotedLine(line.text);
      if (standalone) {
        if (line.kind === 'remove') {
          removedItems.push(standalone);
        } else {
          addedItems.push(standalone);
        }
      }
    }

    // Pair removed & added entries sharing the same JSON field key in order.
    for (const rem of removedFields) {
      const match = addedFields.find((add) => !add.matched && add.key === rem.key);
      if (match) {
        rem.matched = true;
        match.matched = true;
        if (rem.value !== match.value) {
          entries.push({
            fieldLabel: rem.label,
            before: rem.value,
            after: match.value,
            kind: 'changed',
          });
        }
      } else {
        entries.push({
          fieldLabel: rem.label,
          before: rem.value,
          kind: 'removed',
        });
      }
    }

    for (const add of addedFields) {
      if (add.matched) continue;
      entries.push({
        fieldLabel: add.label,
        after: add.value,
        kind: 'added',
      });
    }

    const pairCount = Math.min(removedItems.length, addedItems.length);
    for (let i = 0; i < pairCount; i += 1) {
      if (removedItems[i] !== addedItems[i]) {
        entries.push({
          fieldLabel: '条目内容',
          before: removedItems[i],
          after: addedItems[i],
          kind: 'changed',
        });
      }
    }
    for (let i = pairCount; i < removedItems.length; i += 1) {
      entries.push({ fieldLabel: '条目内容', before: removedItems[i], kind: 'removed' });
    }
    for (let i = pairCount; i < addedItems.length; i += 1) {
      entries.push({ fieldLabel: '条目内容', after: addedItems[i], kind: 'added' });
    }
  }

  return entries;
}

function describeWorkspaceFile(
  normalizedPath: string,
  projectId: string | null
): { title: string; fileKind: 'markdown' | 'json'; targetView?: WorkbenchView } {
  const lower = normalizedPath.toLowerCase();
  const base = pathBasename(normalizedPath);
  const baseLower = base.toLowerCase();

  if (baseLower === 'agent.md') {
    return { title: '项目记忆', fileKind: 'markdown' };
  }
  if (baseLower === 'board.json') {
    return { title: '推进看板', fileKind: 'json', targetView: 'board' };
  }
  if (baseLower === 'project.json') {
    return { title: '项目卡与守则', fileKind: 'json', targetView: 'card' };
  }
  if (baseLower === 'people.json') {
    return { title: '人物与沟通边界', fileKind: 'json', targetView: 'people' };
  }
  if (projectId && lower.includes('/deliverables/')) {
    return { title: base, fileKind: 'markdown', targetView: 'docs' };
  }
  return {
    title: base || normalizedPath,
    fileKind: baseLower.endsWith('.json') ? 'json' : 'markdown',
  };
}

/**
 * Finds the most recent prior read/write text of `targetNormPath` from session history
 * occurring before `beforeRunId`/`beforeStepNo` so full `write` overwrites still yield a line diff.
 */
function findPriorContentForWrite(
  targetNormPath: string,
  beforeAction: SessionActionView,
  allMessages: readonly SessionMessageView[],
  toolContextMap: ReadonlyMap<string, ToolContextEntry> | undefined
): string | null {
  if (!allMessages.length) return null;
  const targetLower = targetNormPath.toLowerCase();
  let priorContent: string | null = null;

  for (const msg of allMessages) {
    if (msg.role !== 'assistant') continue;
    const isSameRun = msg.run_id && beforeAction.run_id && msg.run_id === beforeAction.run_id;
    if (isSameRun && msg.step_no >= beforeAction.step_no) {
      break;
    }

    for (const block of msg.content ?? []) {
      if (block.type !== 'tool_use' || !block.tool_use_id || !block.tool_name) continue;
      if (block.tool_name !== 'read' && block.tool_name !== 'write') continue;
      const input =
        block.tool_input && typeof block.tool_input === 'object'
          ? (block.tool_input as Record<string, unknown>)
          : null;
      const rawPath = getStringProp(input, ['path', 'file_path', 'target']);
      if (!rawPath) continue;
      if (normalizeWorkspacePath(rawPath).toLowerCase() !== targetLower) continue;

      if (block.tool_name === 'write') {
        const written = getStringProp(input, ['content', 'text']);
        if (written !== undefined) {
          priorContent = written;
        }
      } else if (block.tool_name === 'read') {
        const ctx = toolContextMap?.get(
          makeToolUseKey(msg.run_id, msg.step_no, block.tool_use_id)
        );
        if (ctx?.output && !ctx.isError) {
          priorContent = cleanReadToolOutput(ctx.output);
        }
      }
    }
  }

  return priorContent;
}

export interface ExtractTurnFileDiffsParams {
  actions: readonly SessionActionView[];
  summaries: readonly ActionDisplaySummary[];
  allMessages?: readonly SessionMessageView[];
  toolContextMap?: ReadonlyMap<string, ToolContextEntry>;
  projectId: string | null;
}

/**
 * Extracts deterministic line-level and structured diffs for every successfully mutated
 * workspace file within a single AI turn (`edit` old_text->new_text and `write` content).
 */
export function extractTurnFileDiffs({
  actions,
  summaries,
  allMessages = [],
  toolContextMap,
  projectId,
}: ExtractTurnFileDiffsParams): Map<string, AiFileDiff> {
  const result = new Map<string, AiFileDiff>();

  for (let i = 0; i < actions.length; i += 1) {
    const act = actions[i];
    const summary = summaries[i];
    if (!summary || summary.tone !== 'success') continue;
    if (act.tool_name !== 'edit' && act.tool_name !== 'write') continue;

    const normalizedPath = summary.normalizedPath;
    if (!normalizedPath) continue;
    const pathKey = normalizedPath.toLowerCase();
    const args = summary.argsObject;
    if (!args) continue;

    let hunk: DiffHunk | null = null;
    if (act.tool_name === 'edit') {
      const oldText = getStringProp(args, ['old_text', 'old_string']);
      const newText = getStringProp(args, ['new_text', 'new_string']);
      if (oldText === undefined || newText === undefined) continue;
      const computed = computeLineDiff(oldText, newText, { collapseContext: true });
      hunk = {
        kind: 'edit',
        lines: computed.lines,
        addedCount: computed.addedCount,
        removedCount: computed.removedCount,
      };
    } else if (act.tool_name === 'write') {
      const content = getStringProp(args, ['content', 'text']);
      if (content === undefined) continue;
      const prior = findPriorContentForWrite(
        normalizedPath,
        act,
        allMessages,
        toolContextMap
      );
      if (prior !== null) {
        const computed = computeLineDiff(prior, content, { collapseContext: true });
        hunk = {
          kind: 'write_diff',
          lines: computed.lines,
          addedCount: computed.addedCount,
          removedCount: computed.removedCount,
        };
      } else {
        const addedLines = splitLines(content).map((text): DiffLine => ({ kind: 'add', text }));
        hunk = {
          kind: 'write_new',
          lines: addedLines,
          addedCount: addedLines.length,
          removedCount: 0,
        };
      }
    }

    if (!hunk) continue;

    const existing = result.get(pathKey);
    if (existing) {
      existing.hunks.push(hunk);
      existing.addedLines += hunk.addedCount;
      existing.removedLines += hunk.removedCount;
      if (existing.fileKind === 'json') {
        existing.structuredEntries = extractStructuredJsonEntries(existing.hunks);
      }
    } else {
      const meta = describeWorkspaceFile(normalizedPath, projectId);
      const hunks = [hunk];
      result.set(pathKey, {
        path: normalizedPath,
        title: meta.title,
        fileKind: meta.fileKind,
        targetView: meta.targetView,
        mode: hunk.kind,
        hunks,
        structuredEntries:
          meta.fileKind === 'json' ? extractStructuredJsonEntries(hunks) : [],
        addedLines: hunk.addedCount,
        removedLines: hunk.removedCount,
      });
    }
  }

  return result;
}
