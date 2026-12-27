import { describe, expect, it } from 'vitest';
import type { ProjectDetailResponse } from '../api/types';
import {
  AI_AGENT_MD_KEY,
  aiBoardKey,
  aiCardUpdateKey,
  aiDeliverableKey,
  aiGuardrailKey,
  aiPersonKey,
  buildAiChangeSummary,
  computeLiveExtraChanges,
} from './aiChangeTracker';

function makeDetail(): ProjectDetailResponse {
  return {
    project: {
      id: 'CT-26114',
      name: '砚湖大坝水下检查',
      client_org: '砚湖水库运行中心',
      status: 'active',
      stage: '需求拆解',
      summary: '摘要',
      workstreams: [
        { id: 'ws-1', title: '复查', status: 'active', summary: '旧摘要' },
      ],
      card_updates: [
        {
          id: 'cu-1',
          field: '金额',
          old_value: '16万',
          new_value: '未定',
          reason: '核实',
          status: 'pending',
          evidence: [],
        },
      ],
      conflicts: [],
      guardrails: [
        { id: 'gr-1', level: 'redline', content: '禁提16万', evidence: [] },
      ],
    },
    people: {
      people: [
        {
          id: 'person-qiu',
          name: '邱主任',
          org: '水库',
          role: 'client_decision',
          concerns: ['接缝复查'],
          boundaries: [],
        },
      ],
    },
    board: {
      items: [
        {
          id: 'bi-new',
          title: '报备车牌号',
          description: '进库区前一天报备',
          column: 'todo',
        },
        {
          id: 'bi-moved',
          title: '核实真实水深',
          description: '已核实 4.2 米',
          column: 'resolved',
        },
      ],
    },
    audits: { records: {} },
    last_diff: {
      computed_at: '2026-12-23T10:00:00Z',
      sources_changed: [],
      card_updates_added: ['cu-1', 'cu-deleted'],
      people_changed: ['person-qiu'],
      board_transitions: [
        { item_id: 'bi-new', title: '报备车牌号', from_column: '', to_column: 'todo' },
        { item_id: 'bi-moved', title: '核实真实水深', from_column: 'blocked', to_column: 'resolved' },
      ],
      deliverables_updated: ['deliverables/person-qiu/确认单.md'],
      agent_md_changed: true,
    },
    agent_md: '# 备忘',
    sources: [],
    deliverables: [
      {
        rel_path: 'deliverables/person-qiu/确认单.md',
        size_bytes: 120,
        lines: 4,
        updated_at: '2026-12-23T10:00:00Z',
      },
    ],
    session: null,
  };
}

describe('aiChangeTracker', () => {
  it('builds pruned per-view unseen summary from last_diff and respects seen keys', () => {
    const detail = makeDetail();
    const summary = buildAiChangeSummary(detail, [], [aiBoardKey('bi-new')]);

    expect(summary.generationKey).toBe('CT-26114::2026-12-23T10:00:00Z');
    expect(summary.allByKey.has(aiCardUpdateKey('cu-deleted'))).toBe(false);
    expect(summary.unseenByKey.has(aiBoardKey('bi-new'))).toBe(false);

    const movedBadge = summary.unseenByKey.get(aiBoardKey('bi-moved'));
    expect(movedBadge?.label).toBe('AI 流转');
    expect(movedBadge?.detail).toBe('原「待核实卡点」');

    expect(summary.unseenViewCounts).toEqual({
      board: 1,
      card: 1,
      people: 1,
      docs: 1,
    });
    expect(summary.agentMdUnseen).toBe(true);
    expect(summary.unseenCount).toBe(5);
    expect(summary.unseenByKey.has(aiPersonKey('person-qiu'))).toBe(true);
    expect(summary.unseenByKey.has(aiDeliverableKey('deliverables/person-qiu/确认单.md'))).toBe(
      true
    );
    expect(summary.unseenByKey.has(AI_AGENT_MD_KEY)).toBe(true);
  });

  it('captures live in-place board and guardrail edits while ignoring user resolution locks', () => {
    const prev = makeDetail();
    const next = structuredClone(prev);
    next.board.items[0].description = '更新后的描述：提前一天报备车牌与身份证后四位';
    next.board.items[1].resolved_by_user = true;
    next.project.guardrails.push({
      id: 'gr-2',
      level: 'redline',
      content: '新增红线',
      evidence: [],
    });

    const extras = computeLiveExtraChanges(prev, next);
    const keys = extras.map((e) => e.key);
    expect(keys).toContain(aiBoardKey('bi-new'));
    expect(keys).toContain(aiGuardrailKey('gr-2'));
    expect(keys).not.toContain(aiBoardKey('bi-moved'));
  });
});
