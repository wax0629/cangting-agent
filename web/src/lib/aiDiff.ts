import type {
  BoardColumn,
  BoardItem,
  ProjectDetailResponse,
  SessionActionView,
  SessionMessageView,
} from '../api/types';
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

export interface BoardCardDiffEntry {
  itemId?: string;
  title: string;
  kind: 'added' | 'moved' | 'updated' | 'removed';
  fromColumn?: BoardColumn;
  toColumn?: BoardColumn;
  summaryLines: { label: string; value: string }[];
  fieldChanges: StructuredDiffEntry[];
}

export interface DiffChangeCounts {
  added: number;
  modified: number;
  removed: number;
}

export interface AiFileDiff {
  path: string;
  title: string;
  fileKind: 'markdown' | 'json';
  targetView?: WorkbenchView;
  mode: 'edit' | 'write_diff' | 'write_new';
  hunks: DiffHunk[];
  structuredEntries: StructuredDiffEntry[];
  boardCardDiffs: BoardCardDiffEntry[];
  changeCounts?: DiffChangeCounts;
  addedLines: number;
  removedLines: number;
}

export interface InlineHighlightSegment {
  text: string;
  emphasized: boolean;
}

const MAX_LCS_CELLS = 160_000;
const CONTEXT_RADIUS = 2;

export const BOARD_COLUMN_TEXT: Record<BoardColumn, string> = {
  blocked: '待核实卡点',
  todo: '待推进',
  resolved: '已解决',
};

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

/** Strips Eri read-tool metadata headers (`target: ...\n...\n---\n`) and optional line numbers. */
export function cleanReadToolOutput(raw: string): string {
  let body = raw.replace(/\r\n/g, '\n').replace(/\r/g, '\n');

  if (body.startsWith('target:')) {
    const sepIdx = body.indexOf('\n---\n');
    if (sepIdx >= 0) {
      body = body.slice(sepIdx + '\n---\n'.length);
    }
  }

  const lines = body.split('\n');
  const nonEmpty = lines.filter((l) => l.trim().length > 0);
  if (nonEmpty.length === 0) return body;

  const numberedPattern = /^\s*\d+(?:\t|: |\s?\|\s?)(.*)$/;
  const matchedCount = nonEmpty.filter((l) => numberedPattern.test(l)).length;
  if (matchedCount / nonEmpty.length >= 0.8) {
    return lines
      .map((line) => {
        const m = numberedPattern.exec(line);
        return m ? m[1] : line;
      })
      .join('\n');
  }
  return body;
}

function humanizeJsonValue(
  rawVal: string,
  fieldKey?: string,
  personNamesById?: ReadonlyMap<string, string>
): string {
  const trimmed = rawVal.trim().replace(/,$/, '').trim();
  let val = trimmed;
  if (trimmed.startsWith('"') && trimmed.endsWith('"')) {
    try {
      const parsed = JSON.parse(trimmed);
      if (typeof parsed === 'string') {
        val = parsed;
      }
    } catch {
      val = trimmed.slice(1, -1);
    }
  }
  if (fieldKey === 'target_person_id' && personNamesById?.has(val)) {
    return personNamesById.get(val)!;
  }
  if (fieldKey === 'deliverable_path' && val.includes('/')) {
    return pathBasename(val);
  }
  return ENUM_VALUE_LABELS[val] ?? val;
}

function parseJsonKeyValueLine(
  line: string,
  personNamesById?: ReadonlyMap<string, string>
): { fieldKey: string; fieldLabel: string; rawValue: string; value: string } | null {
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
    rawValue: humanizeJsonValue(rawVal),
    value: humanizeJsonValue(rawVal, fieldKey, personNamesById),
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
export function extractStructuredJsonEntries(
  hunks: readonly DiffHunk[],
  personNamesById?: ReadonlyMap<string, string>
): StructuredDiffEntry[] {
  const entries: StructuredDiffEntry[] = [];

  for (const hunk of hunks) {
    const removedFields: { key: string; label: string; value: string; matched?: boolean }[] = [];
    const addedFields: { key: string; label: string; value: string; matched?: boolean }[] = [];
    const removedItems: string[] = [];
    const addedItems: string[] = [];

    for (const line of hunk.lines) {
      if (line.kind !== 'remove' && line.kind !== 'add') continue;
      const kv = parseJsonKeyValueLine(line.text, personNamesById);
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

function isBoardColumn(val: unknown): val is BoardColumn {
  return val === 'blocked' || val === 'todo' || val === 'resolved';
}

function isBoardItemLike(obj: unknown): obj is BoardItem {
  if (!obj || typeof obj !== 'object' || Array.isArray(obj)) return false;
  const rec = obj as Record<string, unknown>;
  return typeof rec.id === 'string' && typeof rec.title === 'string' && isBoardColumn(rec.column);
}

/** Extracts top-level BoardItem objects from either a full board.json or a JSON edit snippet. */
function extractBoardItemsFromJsonText(raw: string): BoardItem[] {
  const trimmed = raw.trim();
  if (!trimmed) return [];

  try {
    const parsed: unknown = JSON.parse(trimmed);
    if (parsed && typeof parsed === 'object' && !Array.isArray(parsed)) {
      const rec = parsed as Record<string, unknown>;
      if (Array.isArray(rec.items)) {
        return rec.items.filter(isBoardItemLike);
      }
      if (isBoardItemLike(parsed)) {
        return [parsed];
      }
    } else if (Array.isArray(parsed)) {
      return parsed.filter(isBoardItemLike);
    }
  } catch {
    // Partial JSON snippet: fall through to balanced-brace scanning
  }

  const found: BoardItem[] = [];
  let depth = 0;
  let start = -1;
  let inString = false;
  let escape = false;

  for (let i = 0; i < raw.length; i += 1) {
    const ch = raw[i];
    if (inString) {
      if (escape) {
        escape = false;
      } else if (ch === '\\') {
        escape = true;
      } else if (ch === '"') {
        inString = false;
      }
      continue;
    }
    if (ch === '"') {
      inString = true;
      continue;
    }
    if (ch === '{') {
      if (depth === 0) start = i;
      depth += 1;
    } else if (ch === '}') {
      depth -= 1;
      if (depth === 0 && start >= 0) {
        const candidate = raw.slice(start, i + 1);
        try {
          const parsed: unknown = JSON.parse(candidate);
          if (isBoardItemLike(parsed)) {
            found.push(parsed);
          }
        } catch {
          // ignore non-item fragment
        }
        start = -1;
      } else if (depth < 0) {
        depth = 0;
        start = -1;
      }
    }
  }

  return found;
}

function buildBoardItemSummaryLines(
  item: BoardItem,
  personNamesById: ReadonlyMap<string, string>
): { label: string; value: string }[] {
  const lines: { label: string; value: string }[] = [];
  if (item.target_person_id) {
    lines.push({
      label: '关联人物',
      value: personNamesById.get(item.target_person_id) ?? item.target_person_id,
    });
  }
  if (item.deadline) {
    lines.push({ label: '截止时间', value: item.deadline });
  }
  if (item.deliverable_path) {
    lines.push({ label: '关联草稿', value: pathBasename(item.deliverable_path) });
  }
  if (item.description) {
    lines.push({ label: '事项说明', value: item.description });
  }
  if (item.resolution_note) {
    lines.push({ label: '解决说明', value: item.resolution_note });
  }
  return lines;
}

function diffBoardItemPair(
  before: BoardItem,
  after: BoardItem,
  personNamesById: ReadonlyMap<string, string>
): BoardCardDiffEntry | null {
  const fieldChanges: StructuredDiffEntry[] = [];

  const compareText = (label: string, prev?: string, next?: string) => {
    const a = (prev ?? '').trim();
    const b = (next ?? '').trim();
    if (a === b) return;
    if (!a && b) {
      fieldChanges.push({ fieldLabel: label, after: b, kind: 'added' });
    } else if (a && !b) {
      fieldChanges.push({ fieldLabel: label, before: a, kind: 'removed' });
    } else {
      fieldChanges.push({ fieldLabel: label, before: a, after: b, kind: 'changed' });
    }
  };

  compareText('标题', before.title, after.title);
  compareText('事项说明', before.description, after.description);
  compareText(
    '关联人物',
    before.target_person_id
      ? (personNamesById.get(before.target_person_id) ?? before.target_person_id)
      : '',
    after.target_person_id
      ? (personNamesById.get(after.target_person_id) ?? after.target_person_id)
      : ''
  );
  compareText('截止时间', before.deadline, after.deadline);
  compareText(
    '关联草稿',
    before.deliverable_path ? pathBasename(before.deliverable_path) : '',
    after.deliverable_path ? pathBasename(after.deliverable_path) : ''
  );
  compareText('解决说明', before.resolution_note, after.resolution_note);

  const beforeEvCount =
    (before.raised_evidence?.length ?? 0) + (before.resolved_evidence?.length ?? 0);
  const afterEvCount =
    (after.raised_evidence?.length ?? 0) + (after.resolved_evidence?.length ?? 0);
  if (afterEvCount > beforeEvCount) {
    fieldChanges.push({
      fieldLabel: '原话证据',
      after: `补充 ${afterEvCount - beforeEvCount} 条原文依据`,
      kind: 'added',
    });
  }

  const columnChanged = before.column !== after.column;
  if (!columnChanged && fieldChanges.length === 0) {
    return null;
  }

  return {
    itemId: after.id,
    title: after.title,
    kind: columnChanged ? 'moved' : 'updated',
    fromColumn: before.column,
    toColumn: after.column,
    summaryLines: [],
    fieldChanges,
  };
}

function compareBoardItemLists(
  beforeItems: readonly BoardItem[],
  afterItems: readonly BoardItem[],
  personNamesById: ReadonlyMap<string, string>
): BoardCardDiffEntry[] {
  const beforeById = new Map(beforeItems.map((it) => [it.id, it]));
  const afterById = new Map(afterItems.map((it) => [it.id, it]));
  const entries: BoardCardDiffEntry[] = [];

  for (const after of afterItems) {
    const before = beforeById.get(after.id);
    if (!before) {
      entries.push({
        itemId: after.id,
        title: after.title,
        kind: 'added',
        toColumn: after.column,
        summaryLines: buildBoardItemSummaryLines(after, personNamesById),
        fieldChanges: [],
      });
      continue;
    }
    const diff = diffBoardItemPair(before, after, personNamesById);
    if (diff) {
      entries.push(diff);
    }
  }

  for (const before of beforeItems) {
    if (!afterById.has(before.id)) {
      entries.push({
        itemId: before.id,
        title: before.title,
        kind: 'removed',
        fromColumn: before.column,
        summaryLines: buildBoardItemSummaryLines(before, personNamesById),
        fieldChanges: [],
      });
    }
  }

  return entries;
}

function parseRawBoardColumn(rawLineValue: string): BoardColumn | undefined {
  if (rawLineValue === 'blocked' || rawLineValue === '待核实卡点') return 'blocked';
  if (rawLineValue === 'todo' || rawLineValue === '待推进') return 'todo';
  if (rawLineValue === 'resolved' || rawLineValue === '已解决') return 'resolved';
  return undefined;
}

function inferBoardItemFromPartialSnippet(
  oldText: string,
  newText: string,
  currentItems: readonly BoardItem[]
): BoardItem | null {
  const combined = `${newText}\n${oldText}`;
  const idMatch = /"id"\s*:\s*"([^"]+)"/.exec(combined);
  if (idMatch) {
    const byId = currentItems.find((it) => it.id === idMatch[1]);
    if (byId) return byId;
  }

  const fieldCandidates: { key: keyof BoardItem; regex: RegExp }[] = [
    { key: 'title', regex: /"title"\s*:\s*"([^"]+)"/ },
    { key: 'description', regex: /"description"\s*:\s*"([^"]+)"/ },
    { key: 'resolution_note', regex: /"resolution_note"\s*:\s*"([^"]+)"/ },
    { key: 'deadline', regex: /"deadline"\s*:\s*"([^"]+)"/ },
    { key: 'deliverable_path', regex: /"deliverable_path"\s*:\s*"([^"]+)"/ },
  ];

  for (const text of [newText, oldText]) {
    for (const { key, regex } of fieldCandidates) {
      const m = regex.exec(text);
      if (!m) continue;
      let needle = m[1];
      try {
        needle = JSON.parse(`"${m[1]}"`);
      } catch {
        // keep raw
      }
      const matched = currentItems.find((it) => {
        const val = it[key];
        return typeof val === 'string' && val.length > 0 && (val === needle || val.includes(needle));
      });
      if (matched) return matched;
    }
  }

  return null;
}

function mergeBoardCardDiffEntries(entries: readonly BoardCardDiffEntry[]): BoardCardDiffEntry[] {
  const byKey = new Map<string, BoardCardDiffEntry>();
  for (const entry of entries) {
    const key = entry.itemId ? `id:${entry.itemId}` : `title:${entry.title}`;
    const existing = byKey.get(key);
    if (!existing) {
      byKey.set(key, {
        ...entry,
        summaryLines: [...entry.summaryLines],
        fieldChanges: [...entry.fieldChanges],
      });
      continue;
    }
    if (entry.toColumn) existing.toColumn = entry.toColumn;
    if (!existing.fromColumn && entry.fromColumn) existing.fromColumn = entry.fromColumn;
    if (existing.kind === 'updated' && entry.kind === 'moved') existing.kind = 'moved';
    for (const fc of entry.fieldChanges) {
      const dup = existing.fieldChanges.find(
        (cur) =>
          cur.fieldLabel === fc.fieldLabel &&
          cur.before === fc.before &&
          cur.after === fc.after
      );
      if (!dup) existing.fieldChanges.push(fc);
    }
  }
  return Array.from(byKey.values());
}

function computeBoardChangeCounts(entries: readonly BoardCardDiffEntry[]): DiffChangeCounts {
  let added = 0;
  let modified = 0;
  let removed = 0;
  for (const e of entries) {
    if (e.kind === 'added') added += 1;
    else if (e.kind === 'removed') removed += 1;
    else modified += 1;
  }
  return { added, modified, removed };
}

function computeStructuredChangeCounts(
  entries: readonly StructuredDiffEntry[]
): DiffChangeCounts {
  let added = 0;
  let modified = 0;
  let removed = 0;
  for (const e of entries) {
    if (e.kind === 'added') added += 1;
    else if (e.kind === 'removed') removed += 1;
    else modified += 1;
  }
  return { added, modified, removed };
}

function sortBoardCardDiffs(entries: readonly BoardCardDiffEntry[]): BoardCardDiffEntry[] {
  const rank = (kind: BoardCardDiffEntry['kind']) =>
    kind === 'added' ? 0 : kind === 'moved' || kind === 'updated' ? 1 : 2;
  return entries
    .map((entry, idx) => ({ entry, idx }))
    .sort((a, b) => rank(a.entry.kind) - rank(b.entry.kind) || a.idx - b.idx)
    .map((x) => x.entry);
}

function extractBoardCardDiffsFromAction(
  act: SessionActionView,
  args: Record<string, unknown>,
  hunk: DiffHunk,
  priorWriteContent: string | null,
  projectDetail: ProjectDetailResponse | null | undefined,
  personNamesById: ReadonlyMap<string, string>,
  isLatestBoardMutationTurn: boolean
): BoardCardDiffEntry[] {
  const currentItems = projectDetail?.board.items ?? [];

  if (act.tool_name === 'write') {
    const content = getStringProp(args, ['content', 'text']) ?? '';
    const afterItems = extractBoardItemsFromJsonText(content);
    const beforeItems = priorWriteContent ? extractBoardItemsFromJsonText(priorWriteContent) : [];

    if (beforeItems.length > 0) {
      return compareBoardItemLists(beforeItems, afterItems, personNamesById);
    }

    // When AI overwrote board.json via write without a readable prior snapshot in history,
    // use `.last_diff.json` transitions when available instead of flagging every existing card as added.
    const transitions =
      isLatestBoardMutationTurn ? projectDetail?.last_diff?.board_transitions ?? [] : [];
    if (transitions.length > 0) {
      const afterById = new Map(afterItems.map((it) => [it.id, it]));
      return transitions.map((tr): BoardCardDiffEntry => {
        const matched = afterById.get(tr.item_id) ?? currentItems.find((it) => it.id === tr.item_id);
        if (tr.from_column === '') {
          return {
            itemId: tr.item_id,
            title: matched?.title ?? tr.title,
            kind: 'added',
            toColumn: tr.to_column,
            summaryLines: matched ? buildBoardItemSummaryLines(matched, personNamesById) : [],
            fieldChanges: [],
          };
        }
        return {
          itemId: tr.item_id,
          title: matched?.title ?? tr.title,
          kind: 'moved',
          fromColumn: tr.from_column,
          toColumn: tr.to_column,
          summaryLines: [],
          fieldChanges: [],
        };
      });
    }

    if (afterItems.length > 0) {
      return compareBoardItemLists([], afterItems, personNamesById);
    }
    return [];
  }

  if (act.tool_name === 'edit') {
    const oldText = getStringProp(args, ['old_text', 'old_string']) ?? '';
    const newText = getStringProp(args, ['new_text', 'new_string']) ?? '';
    const beforeItems = extractBoardItemsFromJsonText(oldText);
    const afterItems = extractBoardItemsFromJsonText(newText);

    if (beforeItems.length > 0 || afterItems.length > 0) {
      const compared = compareBoardItemLists(beforeItems, afterItems, personNamesById);
      if (compared.length > 0) return compared;
    }

    // Partial snippet edit inside a single board card: resolve which card it belongs to.
    const rawEntries = extractStructuredJsonEntries([hunk], personNamesById);
    if (rawEntries.length === 0) return [];

    const colChange = rawEntries.find((e) => e.fieldLabel === '状态列');
    const fromColumn = colChange?.before ? parseRawBoardColumn(colChange.before) : undefined;
    const toColumn = colChange?.after ? parseRawBoardColumn(colChange.after) : undefined;
    const nonColChanges = rawEntries.filter((e) => e.fieldLabel !== '状态列');

    const matchedItem = inferBoardItemFromPartialSnippet(oldText, newText, currentItems);
    const titleFromChange = rawEntries.find((e) => e.fieldLabel === '标题')?.after;
    const cardTitle = matchedItem?.title ?? titleFromChange ?? '已更新的看板事项';

    return [
      {
        itemId: matchedItem?.id,
        title: cardTitle,
        kind: fromColumn && toColumn && fromColumn !== toColumn ? 'moved' : 'updated',
        fromColumn: fromColumn ?? matchedItem?.column,
        toColumn: toColumn ?? matchedItem?.column,
        summaryLines: [],
        fieldChanges: nonColChanges,
      },
    ];
  }

  return [];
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

function findPriorContentForWrite(
  targetNormPath: string,
  beforeAction: SessionActionView,
  allMessages: readonly SessionMessageView[],
  toolContextMap: ReadonlyMap<string, ToolContextEntry> | undefined
): string | null {
  if (!allMessages.length) return null;
  const targetLower = targetNormPath.toLowerCase();

  // Fallback index of tool_result outputs by tool_use_id in case step_no differs between tool_use and tool_result.
  const outputByToolUseId = new Map<string, { output: string; isError?: boolean }>();
  for (const msg of allMessages) {
    for (const block of msg.content ?? []) {
      if (block.type === 'tool_result' && block.tool_use_id && typeof block.tool_output === 'string') {
        outputByToolUseId.set(block.tool_use_id, {
          output: block.tool_output,
          isError: block.is_error,
        });
      }
    }
  }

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
        const ctx =
          toolContextMap?.get(makeToolUseKey(msg.run_id, msg.step_no, block.tool_use_id)) ??
          outputByToolUseId.get(block.tool_use_id);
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
  projectDetail?: ProjectDetailResponse | null;
  projectId: string | null;
  isLatestBoardMutationTurn?: boolean;
}

/**
 * Extracts deterministic line-level, structured, and card-driven board diffs for every
 * successfully mutated workspace file within a single AI turn.
 */
export function extractTurnFileDiffs({
  actions,
  summaries,
  allMessages = [],
  toolContextMap,
  projectDetail,
  projectId,
  isLatestBoardMutationTurn = false,
}: ExtractTurnFileDiffsParams): Map<string, AiFileDiff> {
  const result = new Map<string, AiFileDiff>();
  const personNamesById = new Map<string, string>(
    (projectDetail?.people.people ?? []).map((p) => [p.id, p.name])
  );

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
    let priorWriteContent: string | null = null;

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
      priorWriteContent = findPriorContentForWrite(
        normalizedPath,
        act,
        allMessages,
        toolContextMap
      );
      if (priorWriteContent !== null) {
        const computed = computeLineDiff(priorWriteContent, content, { collapseContext: true });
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

    const meta = describeWorkspaceFile(normalizedPath, projectId);
    const isBoardFile = pathBasename(pathKey) === 'board.json';
    const cardDiffs = isBoardFile
      ? extractBoardCardDiffsFromAction(
          act,
          args,
          hunk,
          priorWriteContent,
          projectDetail,
          personNamesById,
          isLatestBoardMutationTurn
        )
      : [];

    const existing = result.get(pathKey);
    if (existing) {
      existing.hunks.push(hunk);
      existing.addedLines += hunk.addedCount;
      existing.removedLines += hunk.removedCount;
      if (existing.fileKind === 'json') {
        existing.structuredEntries = extractStructuredJsonEntries(
          existing.hunks,
          personNamesById
        );
      }
      if (cardDiffs.length > 0) {
        existing.boardCardDiffs = sortBoardCardDiffs(
          mergeBoardCardDiffEntries([...existing.boardCardDiffs, ...cardDiffs])
        );
      }
      existing.changeCounts =
        existing.boardCardDiffs.length > 0
          ? computeBoardChangeCounts(existing.boardCardDiffs)
          : existing.structuredEntries.length > 0
            ? computeStructuredChangeCounts(existing.structuredEntries)
            : undefined;
    } else {
      const hunks = [hunk];
      const structuredEntries =
        meta.fileKind === 'json'
          ? extractStructuredJsonEntries(hunks, personNamesById)
          : [];
      const boardCardDiffs = sortBoardCardDiffs(mergeBoardCardDiffEntries(cardDiffs));
      const changeCounts =
        boardCardDiffs.length > 0
          ? computeBoardChangeCounts(boardCardDiffs)
          : structuredEntries.length > 0
            ? computeStructuredChangeCounts(structuredEntries)
            : undefined;
      result.set(pathKey, {
        path: normalizedPath,
        title: meta.title,
        fileKind: meta.fileKind,
        targetView: meta.targetView,
        mode: hunk.kind,
        hunks,
        structuredEntries,
        boardCardDiffs,
        changeCounts,
        addedLines: hunk.addedCount,
        removedLines: hunk.removedCount,
      });
    }
  }

  return result;
}
