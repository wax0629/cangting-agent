import type {
  BoardColumn,
  BoardItem,
  ProjectDetailResponse,
} from '../api/types';

export type AiChangeView = 'board' | 'card' | 'people' | 'docs';
export type AiChangeKind = 'added' | 'moved' | 'updated';

export interface AiChangeBadge {
  key: string;
  view: AiChangeView | 'agent_md';
  kind: AiChangeKind;
  label: string;
  detail?: string;
}

export interface AiChangeSummary {
  generationKey: string | null;
  allByKey: ReadonlyMap<string, AiChangeBadge>;
  unseenByKey: ReadonlyMap<string, AiChangeBadge>;
  unseenCount: number;
  unseenViewCounts: Record<AiChangeView, number>;
  agentMdUnseen: boolean;
}

export const AI_AGENT_MD_KEY = 'agent_md';

export const EMPTY_AI_CHANGE_SUMMARY: AiChangeSummary = {
  generationKey: null,
  allByKey: new Map(),
  unseenByKey: new Map(),
  unseenCount: 0,
  unseenViewCounts: { board: 0, card: 0, people: 0, docs: 0 },
  agentMdUnseen: false,
};

const COLUMN_LABEL: Record<BoardColumn, string> = {
  blocked: '待核实卡点',
  todo: '待推进',
  resolved: '已解决',
};

export function aiBoardKey(itemId: string): string {
  return `board:${itemId}`;
}

export function aiCardUpdateKey(updateId: string): string {
  return `card_update:${updateId}`;
}

export function aiGuardrailKey(ruleId: string): string {
  return `guardrail:${ruleId}`;
}

export function aiConflictKey(conflictId: string): string {
  return `conflict:${conflictId}`;
}

export function aiWorkstreamKey(workstreamId: string): string {
  return `workstream:${workstreamId}`;
}

export function aiPersonKey(personId: string): string {
  return `person:${personId}`;
}

export function aiDeliverableKey(relPath: string): string {
  return `deliverable:${relPath}`;
}

export function aiSourceKey(relPath: string): string {
  return `source:${relPath}`;
}

export function getAiChangeGenerationKey(
  detail: ProjectDetailResponse | null | undefined
): string | null {
  const computedAt = detail?.last_diff?.computed_at?.trim();
  if (!detail || !computedAt) return null;
  return `${detail.project.id}::${computedAt}`;
}

function boardItemContentSignature(item: BoardItem): string {
  return JSON.stringify({
    title: item.title,
    description: item.description,
    target_person_id: item.target_person_id ?? '',
    deadline: item.deadline ?? '',
    deliverable_path: item.deliverable_path ?? '',
    cross_project: item.cross_project ?? null,
    raised_evidence: item.raised_evidence ?? [],
    resolved_evidence: item.resolved_evidence ?? [],
    resolution_note: item.resolution_note ?? '',
  });
}

/**
 * Captures in-place edits made during a live AI sync run that `.last_diff.json` does not
 * enumerate individually (such as same-column board card edits or new/updated guardrails).
 */
export function computeLiveExtraChanges(
  prev: ProjectDetailResponse,
  next: ProjectDetailResponse
): AiChangeBadge[] {
  if (prev.project.id !== next.project.id) return [];
  const extras: AiChangeBadge[] = [];

  const prevBoardById = new Map(prev.board.items.map((item) => [item.id, item]));
  for (const item of next.board.items) {
    const before = prevBoardById.get(item.id);
    if (!before || before.column !== item.column) continue;
    // AI cannot flip resolved_by_user to true; skip pure user-lock transitions.
    if (!before.resolved_by_user && item.resolved_by_user) continue;
    if (boardItemContentSignature(before) !== boardItemContentSignature(item)) {
      extras.push({
        key: aiBoardKey(item.id),
        view: 'board',
        kind: 'updated',
        label: 'AI 已更新',
      });
    }
  }

  const prevGuardrails = new Map(prev.project.guardrails.map((g) => [g.id, g]));
  for (const rule of next.project.guardrails) {
    const before = prevGuardrails.get(rule.id);
    if (!before) {
      extras.push({
        key: aiGuardrailKey(rule.id),
        view: 'card',
        kind: 'added',
        label: 'AI 新增',
      });
    } else if (JSON.stringify(before) !== JSON.stringify(rule)) {
      extras.push({
        key: aiGuardrailKey(rule.id),
        view: 'card',
        kind: 'updated',
        label: 'AI 已更新',
      });
    }
  }

  const prevConflicts = new Map(prev.project.conflicts.map((c) => [c.id, c]));
  for (const conflict of next.project.conflicts) {
    const before = prevConflicts.get(conflict.id);
    if (!before) {
      extras.push({
        key: aiConflictKey(conflict.id),
        view: 'card',
        kind: 'added',
        label: 'AI 新增',
      });
    } else if (JSON.stringify(before) !== JSON.stringify(conflict)) {
      extras.push({
        key: aiConflictKey(conflict.id),
        view: 'card',
        kind: 'updated',
        label: 'AI 已更新',
      });
    }
  }

  const prevWorkstreams = new Map(prev.project.workstreams.map((w) => [w.id, w]));
  for (const ws of next.project.workstreams) {
    const before = prevWorkstreams.get(ws.id);
    if (!before) {
      extras.push({
        key: aiWorkstreamKey(ws.id),
        view: 'card',
        kind: 'added',
        label: 'AI 新增',
      });
    } else if (JSON.stringify(before) !== JSON.stringify(ws)) {
      extras.push({
        key: aiWorkstreamKey(ws.id),
        view: 'card',
        kind: 'updated',
        label: 'AI 已更新',
      });
    }
  }

  const prevPeople = new Map(prev.people.people.map((p) => [p.id, p]));
  for (const person of next.people.people) {
    const before = prevPeople.get(person.id);
    if (!before) {
      extras.push({
        key: aiPersonKey(person.id),
        view: 'people',
        kind: 'added',
        label: 'AI 新增',
      });
    } else if (JSON.stringify(before) !== JSON.stringify(person)) {
      extras.push({
        key: aiPersonKey(person.id),
        view: 'people',
        kind: 'updated',
        label: 'AI 已更新',
      });
    }
  }

  return extras;
}

/** Builds a pruned per-entity and per-view AI change summary from `.last_diff.json` plus live extras. */
export function buildAiChangeSummary(
  detail: ProjectDetailResponse | null | undefined,
  extraChanges: readonly AiChangeBadge[],
  seenKeys: readonly string[]
): AiChangeSummary {
  const generationKey = getAiChangeGenerationKey(detail);
  const diff = detail?.last_diff;
  if (!detail || !diff || !generationKey) {
    return EMPTY_AI_CHANGE_SUMMARY;
  }

  const existingBoardIds = new Set(detail.board.items.map((item) => item.id));
  const existingCardUpdateIds = new Set(detail.project.card_updates.map((cu) => cu.id));
  const existingGuardrailIds = new Set(detail.project.guardrails.map((g) => g.id));
  const existingConflictIds = new Set(detail.project.conflicts.map((c) => c.id));
  const existingWorkstreamIds = new Set(detail.project.workstreams.map((w) => w.id));
  const existingPersonIds = new Set(detail.people.people.map((p) => p.id));
  const existingDeliverables = new Set(detail.deliverables.map((d) => d.rel_path));
  const existingSources = new Set(detail.sources.map((s) => s.rel_path));

  const allByKey = new Map<string, AiChangeBadge>();

  for (const tr of diff.board_transitions) {
    if (!existingBoardIds.has(tr.item_id)) continue;
    const key = aiBoardKey(tr.item_id);
    if (tr.from_column === '') {
      allByKey.set(key, {
        key,
        view: 'board',
        kind: 'added',
        label: 'AI 新增',
      });
    } else {
      allByKey.set(key, {
        key,
        view: 'board',
        kind: 'moved',
        label: 'AI 流转',
        detail: `原「${COLUMN_LABEL[tr.from_column]}」`,
      });
    }
  }

  for (const updateId of diff.card_updates_added) {
    if (!existingCardUpdateIds.has(updateId)) continue;
    const key = aiCardUpdateKey(updateId);
    allByKey.set(key, {
      key,
      view: 'card',
      kind: 'added',
      label: 'AI 新增',
    });
  }

  for (const personId of diff.people_changed) {
    if (!existingPersonIds.has(personId)) continue;
    const key = aiPersonKey(personId);
    allByKey.set(key, {
      key,
      view: 'people',
      kind: 'updated',
      label: 'AI 已更新',
    });
  }

  for (const relPath of diff.deliverables_updated) {
    if (!existingDeliverables.has(relPath)) continue;
    const key = aiDeliverableKey(relPath);
    allByKey.set(key, {
      key,
      view: 'docs',
      kind: 'updated',
      label: 'AI 已更新',
    });
  }

  for (const relPath of diff.sources_changed) {
    if (!existingSources.has(relPath)) continue;
    const key = aiSourceKey(relPath);
    allByKey.set(key, {
      key,
      view: 'docs',
      kind: 'added',
      label: '新资料',
    });
  }

  if (diff.agent_md_changed) {
    allByKey.set(AI_AGENT_MD_KEY, {
      key: AI_AGENT_MD_KEY,
      view: 'agent_md',
      kind: 'updated',
      label: 'AI 已更新',
    });
  }

  for (const extra of extraChanges) {
    if (extra.key.startsWith('board:') && !existingBoardIds.has(extra.key.slice(6))) continue;
    if (extra.key.startsWith('guardrail:') && !existingGuardrailIds.has(extra.key.slice(10))) {
      continue;
    }
    if (extra.key.startsWith('conflict:') && !existingConflictIds.has(extra.key.slice(9))) {
      continue;
    }
    if (extra.key.startsWith('workstream:') && !existingWorkstreamIds.has(extra.key.slice(11))) {
      continue;
    }
    if (extra.key.startsWith('person:') && !existingPersonIds.has(extra.key.slice(7))) continue;
    // Prefer live 'added' distinction for newly created people over generic 'updated' from last_diff.
    if (extra.key.startsWith('person:') && extra.kind === 'added') {
      allByKey.set(extra.key, extra);
      continue;
    }
    if (!allByKey.has(extra.key)) {
      allByKey.set(extra.key, extra);
    }
  }

  const seenSet = new Set(seenKeys);
  const unseenByKey = new Map<string, AiChangeBadge>();
  const unseenViewCounts: Record<AiChangeView, number> = {
    board: 0,
    card: 0,
    people: 0,
    docs: 0,
  };
  let agentMdUnseen = false;

  for (const [key, badge] of allByKey.entries()) {
    if (seenSet.has(key)) continue;
    unseenByKey.set(key, badge);
    if (badge.view === 'agent_md') {
      agentMdUnseen = true;
    } else {
      unseenViewCounts[badge.view] += 1;
    }
  }

  return {
    generationKey,
    allByKey,
    unseenByKey,
    unseenCount: unseenByKey.size,
    unseenViewCounts,
    agentMdUnseen,
  };
}
