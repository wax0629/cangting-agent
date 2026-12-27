import type {
  ProjectDetailResponse,
  SessionActionView,
  SessionMessageView,
} from '../api/types';
import {
  getFirewallBadgeState,
  type FirewallBadgeState,
} from '../components/ui/status-icon';
import { extractTurnFileDiffs, type AiFileDiff } from '../lib/aiDiff';
import { pathBasename } from '../lib/utils';
import type { SidePeekTarget, WorkbenchView } from '../store/WorkbenchContext';
import type { ActionDisplaySummary, ToolContextEntry } from './actionUtils';

export type CopilotNavAction =
  | { kind: 'side_peek'; target: SidePeekTarget }
  | { kind: 'view'; view: WorkbenchView }
  | { kind: 'view_with_diff'; view: WorkbenchView; diff: AiFileDiff }
  | { kind: 'person'; personId: string }
  | { kind: 'board_item'; itemId: string };

export interface TurnRelatedLink {
  key: string;
  label: string;
  category:
    | 'deliverable'
    | 'board'
    | 'board_item'
    | 'card'
    | 'people'
    | 'source'
    | 'company_manual'
    | 'agent_md';
  mutated: boolean;
  auditState?: FirewallBadgeState;
  diffStats?: {
    added: number;
    removed: number;
    changeCounts?: { added: number; modified: number; removed: number };
  };
  title: string;
  action: CopilotNavAction;
}

export interface TurnProcessSummary {
  headline: string;
  totalActions: number;
  interceptedCount: number;
  selfHealedCount: number;
  errorCount: number;
  firewallPassCount: number;
  hasAttentionIssue: boolean;
  hasRunningAction: boolean;
}

export interface EntityMatchEntry {
  term: string;
  label: string;
  tooltip: string;
  action: CopilotNavAction;
  isAsciiWord: boolean;
}

export interface EntityMatcher {
  entriesByLower: Map<string, EntityMatchEntry>;
  regex: RegExp | null;
}

export type TextEntitySegment =
  | { type: 'text'; value: string }
  | { type: 'entity'; value: string; entry: EntityMatchEntry };

function escapeRegExp(str: string): string {
  return str.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
}

function stripMdExt(filename: string): string {
  return filename.replace(/\.md$/i, '');
}

function isPureAsciiIdentifier(str: string): boolean {
  return /^[A-Za-z0-9._-]+$/.test(str);
}

/** Summarizes all tool actions within a consolidated assistant turn into one readable Chinese line. */
export function buildTurnProcessSummary(
  actions: SessionActionView[],
  summaries: ActionDisplaySummary[],
  healedByActionId: ReadonlySet<string>,
  isStreaming: boolean,
  pendingToolNames: string[]
): TurnProcessSummary {
  let interceptedCount = 0;
  let selfHealedCount = 0;
  let errorCount = 0;
  let firewallPassCount = 0;
  let hasAttentionIssue = false;
  let hasRunningAction = pendingToolNames.length > 0;
  let runningVerb = '';

  const readSources = new Set<string>();
  const readOther = new Set<string>();
  let grepCount = 0;
  let lsCount = 0;
  let mutatedBoard = false;
  let mutatedProject = false;
  let mutatedPeople = false;
  let mutatedAgentMd = false;
  const passedDeliverables = new Set<string>();
  const mutatedDeliverables = new Set<string>();
  const mutatedSources = new Set<string>();

  for (let i = 0; i < actions.length; i += 1) {
    const act = actions[i];
    const summary = summaries[i];
    if (!summary) continue;

    if (summary.tone === 'running' || summary.tone === 'pending') {
      hasRunningAction = true;
      runningVerb = summary.verb;
    }
    if (summary.isIntercepted) {
      interceptedCount += 1;
      hasAttentionIssue = true;
    } else if (
      summary.tone === 'error' ||
      summary.tone === 'unknown' ||
      summary.tone === 'aborted'
    ) {
      if (summary.tone === 'error') errorCount += 1;
      hasAttentionIssue = true;
    }
    if (healedByActionId.has(act.id)) {
      selfHealedCount += 1;
    }
    if (summary.firewallPassed) {
      firewallPassCount += 1;
    }

    const lowerPath = summary.normalizedPath.toLowerCase();
    const base = pathBasename(lowerPath);
    const succeeded = summary.tone === 'success';

    if (act.tool_name === 'grep') {
      grepCount += 1;
    } else if (act.tool_name === 'ls') {
      lsCount += 1;
    } else if (act.tool_name === 'read' && succeeded) {
      if (/(?:^|\/)sources\//.test(lowerPath)) {
        readSources.add(summary.normalizedPath);
      } else if (summary.normalizedPath) {
        readOther.add(summary.normalizedPath);
      }
    } else if ((act.tool_name === 'write' || act.tool_name === 'edit') && succeeded) {
      if (base === 'board.json') mutatedBoard = true;
      else if (base === 'project.json') mutatedProject = true;
      else if (base === 'people.json') mutatedPeople = true;
      else if (base === 'agent.md') mutatedAgentMd = true;
      else if (/(?:^|\/)deliverables\//.test(lowerPath)) {
        mutatedDeliverables.add(summary.normalizedPath);
        if (summary.firewallPassed) passedDeliverables.add(summary.normalizedPath);
      } else if (/(?:^|\/)sources\//.test(lowerPath)) {
        mutatedSources.add(summary.normalizedPath);
      }
    }
  }

  if (isStreaming || hasRunningAction) {
    const activeLabel = runningVerb
      ? `正在${runningVerb}…`
      : pendingToolNames.length > 0
        ? '正在准备调用工具…'
        : '正在梳理资料与生成结论…';
    const progressSuffix = actions.length > 0 ? `（已执行 ${actions.length} 步）` : '';
    return {
      headline: `${activeLabel}${progressSuffix}`,
      totalActions: actions.length,
      interceptedCount,
      selfHealedCount,
      errorCount,
      firewallPassCount,
      hasAttentionIssue,
      hasRunningAction,
    };
  }

  const parts: string[] = [];
  const totalChecked = readSources.size + readOther.size;
  if (readSources.size > 0 && readOther.size > 0) {
    parts.push(`已核对 ${totalChecked} 份资料与档案`);
  } else if (readSources.size > 0) {
    parts.push(`已查阅 ${readSources.size} 份资料`);
  } else if (readOther.size > 0) {
    parts.push(`已查阅 ${readOther.size} 项项目档案`);
  } else if (grepCount > 0) {
    parts.push('已检索原文');
  } else if (lsCount > 0) {
    parts.push('已查看项目目录');
  }

  if (mutatedProject) parts.push('更新项目卡');
  if (mutatedPeople) parts.push('更新人物档案');
  if (mutatedBoard) parts.push('更新看板');
  if (mutatedAgentMd) parts.push('更新项目记忆');
  if (mutatedSources.size > 0) parts.push(`归档 ${mutatedSources.size} 份资料`);

  if (passedDeliverables.size > 0) {
    parts.push(`${passedDeliverables.size} 份草稿已过审`);
  } else if (mutatedDeliverables.size > 0) {
    parts.push(`更新 ${mutatedDeliverables.size} 份草稿`);
  }

  const headline =
    parts.length > 0
      ? parts.join(' · ')
      : actions.length > 0
        ? `已完成 ${actions.length} 步工作过程`
        : '查看思考与工作过程';

  return {
    headline,
    totalActions: actions.length,
    interceptedCount,
    selfHealedCount,
    errorCount,
    firewallPassCount,
    hasAttentionIssue,
    hasRunningAction,
  };
}

/**
 * Extracts deduplicated, strictly grounded shortcut capsules for files/views actually
 * touched during a turn (zero hallucinated targets).
 */
export function extractTurnRelatedLinks({
  actions,
  summaries,
  allMessages,
  toolContextMap,
  projectDetail,
  isLatestBoardMutationTurn,
}: {
  actions: SessionActionView[];
  summaries: ActionDisplaySummary[];
  allMessages?: readonly SessionMessageView[];
  toolContextMap?: ReadonlyMap<string, ToolContextEntry>;
  projectDetail: ProjectDetailResponse | null;
  isLatestBoardMutationTurn: boolean;
}): TurnRelatedLink[] {
  const byKey = new Map<string, { link: TurnRelatedLink; priority: number }>();

  const upsert = (link: TurnRelatedLink, priority: number) => {
    const prev = byKey.get(link.key);
    if (!prev || priority < prev.priority || (link.mutated && !prev.link.mutated)) {
      byKey.set(link.key, {
        link: prev
          ? {
              ...link,
              mutated: prev.link.mutated || link.mutated,
              auditState: link.auditState ?? prev.link.auditState,
              diffStats: link.diffStats ?? prev.link.diffStats,
            }
          : link,
        priority: prev ? Math.min(prev.priority, priority) : priority,
      });
    }
  };

  let mutatedBoard = false;
  const projectId = projectDetail?.project.id ?? null;
  const turnDiffs = extractTurnFileDiffs({
    actions,
    summaries,
    allMessages,
    toolContextMap,
    projectDetail,
    projectId,
    isLatestBoardMutationTurn,
  });

  for (let i = 0; i < actions.length; i += 1) {
    const act = actions[i];
    const summary = summaries[i];
    if (!summary) continue;
    if (summary.tone !== 'success' || act.tool_name === 'rm') continue;

    const isMutation = act.tool_name === 'write' || act.tool_name === 'edit';
    const normalized = summary.normalizedPath;
    const lower = normalized.toLowerCase();
    const base = pathBasename(lower);
    const fileDiff = isMutation ? turnDiffs.get(lower) : undefined;
    const diffStats = fileDiff
      ? {
          added: fileDiff.addedLines,
          removed: fileDiff.removedLines,
          changeCounts: fileDiff.changeCounts,
        }
      : undefined;

    if (summary.sidePeekTarget) {
      const target = summary.sidePeekTarget;
      if (target.kind === 'deliverable') {
        const audit = projectDetail?.audits.records[target.path];
        const auditState: FirewallBadgeState = audit
          ? getFirewallBadgeState(audit)
          : summary.firewallPassed
            ? 'pass'
            : 'unreviewed';
        const name = pathBasename(target.path);
        upsert(
          {
            key: `deliverable:${target.path}`,
            label: `${isMutation ? '打开草稿' : '草稿'} · ${name}`,
            category: 'deliverable',
            mutated: isMutation,
            auditState,
            diffStats,
            title: fileDiff
              ? `点击查看本轮 AI 对「${name}」的改动对比`
              : `点击在侧栏审阅「${name}」`,
            action: {
              kind: 'side_peek',
              target: fileDiff ? { ...target, aiDiff: fileDiff } : target,
            },
          },
          isMutation ? 10 : 50
        );
      } else if (target.kind === 'company_manual') {
        upsert(
          {
            key: 'company_manual',
            label: '公司产品手册',
            category: 'company_manual',
            mutated: false,
            title: '点击查阅公司产品手册',
            action: { kind: 'side_peek', target },
          },
          40
        );
      } else if (target.kind === 'agent_md') {
        upsert(
          {
            key: 'agent_md',
            label: '项目记忆',
            category: 'agent_md',
            mutated: isMutation,
            diffStats,
            title: fileDiff
              ? '点击查看本轮 AI 对项目记忆的改动对比'
              : '点击查阅项目记忆与跟进纪要',
            action: {
              kind: 'side_peek',
              target: fileDiff ? { ...target, aiDiff: fileDiff } : target,
            },
          },
          isMutation ? 35 : 55
        );
      } else if (target.kind === 'evidence') {
        const name = pathBasename(target.sourcePath);
        upsert(
          {
            key: `source:${target.sourcePath}`,
            label: `资料 · ${name}`,
            category: 'source',
            mutated: isMutation,
            diffStats,
            title: fileDiff
              ? `点击查看本轮 AI 对「${name}」的改动对比`
              : `点击预览原始资料「${name}」`,
            action: fileDiff
              ? { kind: 'side_peek', target: { kind: 'ai_diff', diff: fileDiff } }
              : { kind: 'side_peek', target },
          },
          isMutation ? 38 : 65
        );
      }
      continue;
    }

    // Structured JSON project views (strictly scoped to current project).
    const belongsToCurrent =
      projectId !== null && lower === `projects/${projectId.toLowerCase()}/${base}`;
    if (!belongsToCurrent || !isMutation) continue;

    if (base === 'board.json') {
      mutatedBoard = true;
      upsert(
        {
          key: 'view:board',
          label: '查看推进看板',
          category: 'board',
          mutated: true,
          diffStats,
          title: fileDiff
            ? '点击查看本轮 AI 对推进看板的改动对比'
            : '切换到推进看板查看最新事项',
          action: fileDiff
            ? { kind: 'view_with_diff', view: 'board', diff: fileDiff }
            : { kind: 'view', view: 'board' },
        },
        20
      );
    } else if (base === 'project.json') {
      upsert(
        {
          key: 'view:card',
          label: '查看项目卡与守则',
          category: 'card',
          mutated: true,
          diffStats,
          title: fileDiff
            ? '点击查看本轮 AI 对项目卡与守则的改动对比'
            : '切换到项目卡与守则审阅变更',
          action: fileDiff
            ? { kind: 'view_with_diff', view: 'card', diff: fileDiff }
            : { kind: 'view', view: 'card' },
        },
        25
      );
    } else if (base === 'people.json') {
      upsert(
        {
          key: 'view:people',
          label: '查看人物与沟通边界',
          category: 'people',
          mutated: true,
          diffStats,
          title: fileDiff
            ? '点击查看本轮 AI 对人物与沟通边界的改动对比'
            : '切换到人物与沟通边界查看档案',
          action: fileDiff
            ? { kind: 'view_with_diff', view: 'people', diff: fileDiff }
            : { kind: 'view', view: 'people' },
        },
        30
      );
    }
  }

  if (
    mutatedBoard &&
    isLatestBoardMutationTurn &&
    projectDetail?.last_diff?.board_transitions?.length
  ) {
    const existingItemIds = new Set(projectDetail.board.items.map((item) => item.id));
    let addedTransitions = 0;
    for (const tr of projectDetail.last_diff.board_transitions) {
      if (addedTransitions >= 2) break;
      if (!existingItemIds.has(tr.item_id)) continue;
      upsert(
        {
          key: `board_item:${tr.item_id}`,
          label: `事项 · ${tr.title}`,
          category: 'board_item',
          mutated: true,
          title: `直达看板事项「${tr.title}」`,
          action: { kind: 'board_item', itemId: tr.item_id },
        },
        22 + addedTransitions
      );
      addedTransitions += 1;
    }
  }

  return Array.from(byKey.values())
    .sort((a, b) => a.priority - b.priority)
    .slice(0, 6)
    .map((entry) => entry.link);
}

/** Builds a longest-first entity matcher from real current-project files, docs, and stakeholders. */
export function buildEntityMatcher(projectDetail: ProjectDetailResponse | null): EntityMatcher {
  const entriesByLower = new Map<string, EntityMatchEntry>();

  const register = (term: string, entry: Omit<EntityMatchEntry, 'term' | 'isAsciiWord'>) => {
    const trimmed = term.trim();
    if (!trimmed) return;
    const key = trimmed.toLowerCase();
    if (entriesByLower.has(key)) return;
    entriesByLower.set(key, {
      ...entry,
      term: trimmed,
      isAsciiWord: isPureAsciiIdentifier(trimmed),
    });
  };

  if (projectDetail) {
    const projectId = projectDetail.project.id;

    // 1. Deliverables (full workspace path, relative path, basename, and stem >= 3 chars)
    for (const entry of projectDetail.deliverables ?? []) {
      const rel = entry.rel_path;
      const base = pathBasename(rel);
      const stem = stripMdExt(base);
      const target: SidePeekTarget = { kind: 'deliverable', path: rel };
      const meta = {
        label: base,
        tooltip: `点击打开交付草稿「${base}」`,
        action: { kind: 'side_peek' as const, target },
      };
      register(`projects/${projectId}/${rel}`, meta);
      register(rel, meta);
      register(base, meta);
      if (Array.from(stem).length >= 3) {
        register(stem, meta);
      }
    }

    // 2. Sources (full workspace path, relative path, basename, and stem >= 4 chars)
    for (const entry of projectDetail.sources ?? []) {
      const rel = entry.rel_path;
      const base = pathBasename(rel);
      const stem = stripMdExt(base);
      const target: SidePeekTarget = {
        kind: 'evidence',
        sourcePath: rel,
        title: '原始资料预览',
      };
      const meta = {
        label: base,
        tooltip: `点击预览原始资料「${base}」`,
        action: { kind: 'side_peek' as const, target },
      };
      register(`projects/${projectId}/${rel}`, meta);
      register(rel, meta);
      register(base, meta);
      if (Array.from(stem).length >= 4) {
        register(stem, meta);
      }
    }

    // 3. Real stakeholders in people.json (name >= 2 chars)
    for (const person of projectDetail.people.people ?? []) {
      if (Array.from(person.name.trim()).length < 2) continue;
      register(person.name, {
        label: person.name,
        tooltip: `点击查看「${person.name}」档案与沟通边界`,
        action: { kind: 'person', personId: person.id },
      });
    }
  }

  // 4. Company manual & project memory
  const manualMeta = {
    label: '公司产品手册',
    tooltip: '点击查阅公司产品手册',
    action: { kind: 'side_peek' as const, target: { kind: 'company_manual' as const } },
  };
  register('《沧汀产品与业务手册》', manualMeta);
  register('《公司产品手册》', manualMeta);
  register('沧汀产品与业务手册', manualMeta);
  register('公司产品手册', manualMeta);
  register('company/product-manual.md', manualMeta);

  if (projectDetail) {
    const memoryMeta = {
      label: '项目记忆',
      tooltip: '点击查阅项目记忆与跟进纪要',
      action: { kind: 'side_peek' as const, target: { kind: 'agent_md' as const } },
    };
    register('《项目记忆》', memoryMeta);
    register('项目记忆', memoryMeta);
    register('AGENT.md', memoryMeta);
  }

  const sortedTerms = Array.from(entriesByLower.values())
    .map((e) => e.term)
    .sort((a, b) => b.length - a.length);

  if (sortedTerms.length === 0) {
    return { entriesByLower, regex: null };
  }

  const pattern = sortedTerms.map(escapeRegExp).join('|');
  return {
    entriesByLower,
    regex: new RegExp(pattern, 'gi'),
  };
}

/** Splits a plain text string into plain segments and matched real project entity segments. */
export function splitTextWithEntities(
  text: string,
  matcher: EntityMatcher
): TextEntitySegment[] {
  if (!text || !matcher.regex) {
    return [{ type: 'text', value: text }];
  }

  const segments: TextEntitySegment[] = [];
  const regex = new RegExp(matcher.regex.source, matcher.regex.flags);
  let lastIndex = 0;
  let match: RegExpExecArray | null;

  while ((match = regex.exec(text)) !== null) {
    const matchedText = match[0];
    if (!matchedText) {
      regex.lastIndex += 1;
      continue;
    }
    const start = match.index;
    const end = start + matchedText.length;
    const entry = matcher.entriesByLower.get(matchedText.toLowerCase());
    if (!entry) continue;

    if (entry.isAsciiWord) {
      const prevChar = start > 0 ? text[start - 1] : '';
      const nextChar = end < text.length ? text[end] : '';
      if (/[A-Za-z0-9_]/.test(prevChar) || /[A-Za-z0-9_]/.test(nextChar)) {
        continue;
      }
    }

    if (start > lastIndex) {
      segments.push({ type: 'text', value: text.slice(lastIndex, start) });
    }
    segments.push({ type: 'entity', value: matchedText, entry });
    lastIndex = end;
  }

  if (lastIndex === 0) {
    return [{ type: 'text', value: text }];
  }
  if (lastIndex < text.length) {
    segments.push({ type: 'text', value: text.slice(lastIndex) });
  }
  return segments;
}

/** Checks whether an inline code token exactly matches a real project document or file path. */
export function matchExactCodeEntity(
  rawCode: string,
  matcher: EntityMatcher
): EntityMatchEntry | null {
  const cleaned = rawCode.trim().replace(/^workspace:/i, '').replace(/^\.\//, '');
  if (!cleaned) return null;
  const entry = matcher.entriesByLower.get(cleaned.toLowerCase());
  if (!entry) return null;
  // Only turn inline code into clickable links for documents/files (not arbitrary person names in code).
  if (entry.action.kind !== 'side_peek') return null;
  return entry;
}
