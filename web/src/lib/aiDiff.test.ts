import { describe, expect, it } from 'vitest';
import type { SessionActionView, SessionMessageView } from '../api/types';
import {
  buildToolContextMap,
  getToolContext,
  summarizeSessionAction,
} from '../copilot/actionUtils';
import {
  computeInlineHighlight,
  computeLineDiff,
  extractTurnFileDiffs,
} from './aiDiff';

describe('aiDiff engine', () => {
  it('computes line diffs with collapsed unchanged context and inline character highlights', () => {
    const before = [
      '第一行背景',
      '第二行背景',
      '第三行背景',
      '第四行背景',
      '进水口水深暂按 16 米估算',
      '第六行背景',
      '第七行背景',
      '第八行背景',
      '第九行背景',
    ].join('\n');
    const after = [
      '第一行背景',
      '第二行背景',
      '第三行背景',
      '第四行背景',
      '进水口水深待吕师傅现场核实（16 万为口头估价，非水深）',
      '第六行背景',
      '第七行背景',
      '第八行背景',
      '第九行背景',
    ].join('\n');

    const diff = computeLineDiff(before, after, { collapseContext: true });
    expect(diff.addedCount).toBe(1);
    expect(diff.removedCount).toBe(1);
    expect(diff.lines.some((l) => l.kind === 'ellipsis')).toBe(true);
    expect(diff.lines.find((l) => l.kind === 'remove')?.text).toContain('16 米');
    expect(diff.lines.find((l) => l.kind === 'add')?.text).toContain('吕师傅现场核实');

    const inline = computeInlineHighlight(
      '周四上午与邱主任确认到场清单',
      '周三下午与邱主任确认到场清单'
    );
    expect(inline.beforeSegs.find((s) => s.emphasized)?.text).toBe('四上');
    expect(inline.afterSegs.find((s) => s.emphasized)?.text).toBe('三下');
  });

  it('extracts edit hunks, prior-read write diffs, and human-readable JSON structured entries', () => {
    const messages: SessionMessageView[] = [
      {
        id: 'm-1',
        seq: 1,
        run_id: 'run-1',
        step_no: 1,
        role: 'assistant',
        content: [
          {
            type: 'tool_use',
            tool_use_id: 'tu-read-agent',
            tool_name: 'read',
            tool_input: { path: 'projects/CT-26114/AGENT.md' },
          },
        ],
        created_at: '2026-04-10T10:00:00Z',
      },
      {
        id: 'm-1-res',
        seq: 2,
        run_id: 'run-1',
        step_no: 1,
        role: 'tool_result',
        content: [
          {
            type: 'tool_result',
            tool_use_id: 'tu-read-agent',
            tool_output: '1: # 项目记忆\n2: - 12/22 初次拜访\n3: - 水深待确认',
          },
        ],
        created_at: '2026-04-10T10:00:01Z',
      },
      {
        id: 'm-2',
        seq: 3,
        run_id: 'run-1',
        step_no: 2,
        role: 'assistant',
        content: [
          {
            type: 'tool_use',
            tool_use_id: 'tu-write-agent',
            tool_name: 'write',
            tool_input: {
              path: 'projects/CT-26114/AGENT.md',
              content: '# 项目记忆\n- 12/22 初次拜访\n- 水深已确认需吕师傅现场复核，绝不提 16 万',
            },
          },
          {
            type: 'tool_use',
            tool_use_id: 'tu-edit-proj',
            tool_name: 'edit',
            tool_input: {
              path: 'projects/CT-26114/project.json',
              old_text: '      "stage": "初步接洽",\n      "content": "避免过度承诺"',
              new_text:
                '      "stage": "需求拆解与资料对齐",\n      "content": "严禁向邱主任提及16万口头估算"',
            },
          },
        ],
        created_at: '2026-04-10T10:00:02Z',
      },
    ];

    const actions: SessionActionView[] = [
      {
        id: 'act-w-agent',
        run_id: 'run-1',
        message_id: 'm-2',
        step_no: 2,
        action_index: 0,
        tool_use_id: 'tu-write-agent',
        tool_name: 'write',
        resolved_target: 'workspace:projects/CT-26114/AGENT.md',
        side_effect: true,
        state: 'ACCEPTED',
        created_at: '2026-04-10T10:00:02Z',
      },
      {
        id: 'act-e-proj',
        run_id: 'run-1',
        message_id: 'm-2',
        step_no: 2,
        action_index: 1,
        tool_use_id: 'tu-edit-proj',
        tool_name: 'edit',
        resolved_target: 'workspace:projects/CT-26114/project.json',
        side_effect: true,
        state: 'ACCEPTED',
        created_at: '2026-04-10T10:00:03Z',
      },
    ];

    const ctxMap = buildToolContextMap(messages, []);
    const summaries = actions.map((act) =>
      summarizeSessionAction(act, 'CT-26114', getToolContext(ctxMap, act))
    );
    const diffs = extractTurnFileDiffs({
      actions,
      summaries,
      allMessages: messages,
      toolContextMap: ctxMap,
      projectId: 'CT-26114',
    });

    const agentDiff = diffs.get('projects/ct-26114/agent.md');
    expect(agentDiff).toBeDefined();
    expect(agentDiff?.mode).toBe('write_diff');
    expect(agentDiff?.addedLines).toBe(1);
    expect(agentDiff?.removedLines).toBe(1);

    const projDiff = diffs.get('projects/ct-26114/project.json');
    expect(projDiff).toBeDefined();
    expect(projDiff?.fileKind).toBe('json');
    expect(projDiff?.structuredEntries).toHaveLength(2);
    expect(projDiff?.structuredEntries[0]).toMatchObject({
      fieldLabel: '当前阶段',
      before: '初步接洽',
      after: '需求拆解与资料对齐',
      kind: 'changed',
    });
    expect(projDiff?.structuredEntries[1]).toMatchObject({
      fieldLabel: '守则/边界内容',
      before: '避免过度承诺',
      after: '严禁向邱主任提及16万口头估算',
      kind: 'changed',
    });
  });

  it('builds card-driven board diffs for both full write diffs and partial edit snippets', () => {
    const beforeBoard = JSON.stringify(
      {
        items: [
          {
            id: 'bi-1',
            title: '核实进水口真实水深',
            description: '水深待确认',
            column: 'blocked',
            target_person_id: 'person-lv',
          },
        ],
      },
      null,
      2
    );
    const afterBoard = JSON.stringify(
      {
        items: [
          {
            id: 'bi-1',
            title: '核实进水口真实水深',
            description: '吕师傅已明确 16 万非水深，待现场复测',
            column: 'todo',
            target_person_id: 'person-lv',
            deadline: '节后现场前',
          },
          {
            id: 'bi-new',
            title: '发邱主任复查资料清单',
            description: '周三下午前直发邱主任微信',
            column: 'todo',
            target_person_id: 'person-qiu',
          },
        ],
      },
      null,
      2
    );

    const messages: SessionMessageView[] = [
      {
        id: 'mb-1',
        seq: 1,
        run_id: 'run-b',
        step_no: 1,
        role: 'assistant',
        content: [
          {
            type: 'tool_use',
            tool_use_id: 'tu-rb',
            tool_name: 'read',
            tool_input: { path: 'projects/CT-26114/board.json' },
          },
        ],
        created_at: '2026-04-10T10:00:00Z',
      },
      {
        id: 'mb-1-r',
        seq: 2,
        run_id: 'run-b',
        step_no: 1,
        role: 'tool_result',
        content: [
          {
            type: 'tool_result',
            tool_use_id: 'tu-rb',
            tool_output: `target: workspace:projects/CT-26114/board.json\nversion: sha256:abc\nlines: 1-20 of 20\n---\n${beforeBoard}`,
          },
        ],
        created_at: '2026-04-10T10:00:01Z',
      },
      {
        id: 'mb-2',
        seq: 3,
        run_id: 'run-b',
        step_no: 2,
        role: 'assistant',
        content: [
          {
            type: 'tool_use',
            tool_use_id: 'tu-wb',
            tool_name: 'write',
            tool_input: { path: 'projects/CT-26114/board.json', content: afterBoard },
          },
        ],
        created_at: '2026-04-10T10:00:02Z',
      },
    ];

    const actions: SessionActionView[] = [
      {
        id: 'act-wb',
        run_id: 'run-b',
        message_id: 'mb-2',
        step_no: 2,
        action_index: 0,
        tool_use_id: 'tu-wb',
        tool_name: 'write',
        resolved_target: 'workspace:projects/CT-26114/board.json',
        side_effect: true,
        state: 'ACCEPTED',
        created_at: '2026-04-10T10:00:02Z',
      },
    ];

    const ctxMap = buildToolContextMap(messages, []);
    const summaries = actions.map((act) =>
      summarizeSessionAction(act, 'CT-26114', getToolContext(ctxMap, act))
    );
    const diffs = extractTurnFileDiffs({
      actions,
      summaries,
      allMessages: messages,
      toolContextMap: ctxMap,
      projectDetail: {
        project: {
          id: 'CT-26114',
          name: '砚湖',
          client_org: '水库',
          status: 'active',
          stage: '跟进',
          summary: '',
          workstreams: [],
          card_updates: [],
          conflicts: [],
          guardrails: [],
        },
        people: {
          people: [
            { id: 'person-lv', name: '吕师傅', org: '水库', role: 'client_tech', concerns: [], boundaries: [] },
            { id: 'person-qiu', name: '邱主任', org: '水库', role: 'client_decision', concerns: [], boundaries: [] },
          ],
        },
        board: { items: [] },
        audits: { records: {} },
        last_diff: null,
        agent_md: '',
        sources: [],
        deliverables: [],
        session: null,
      },
      projectId: 'CT-26114',
    });

    const boardDiff = diffs.get('projects/ct-26114/board.json');
    expect(boardDiff).toBeDefined();
    expect(boardDiff?.boardCardDiffs).toHaveLength(2);
    expect(boardDiff?.changeCounts).toEqual({ added: 1, modified: 1, removed: 0 });
    // Sorted GitHub-style: added first, then modified/moved
    expect(boardDiff?.boardCardDiffs[0]).toMatchObject({
      itemId: 'bi-new',
      title: '发邱主任复查资料清单',
      kind: 'added',
      toColumn: 'todo',
    });
    expect(boardDiff?.boardCardDiffs[0].summaryLines[0]).toEqual({
      label: '关联人物',
      value: '邱主任',
    });
    expect(boardDiff?.boardCardDiffs[1]).toMatchObject({
      itemId: 'bi-1',
      title: '核实进水口真实水深',
      kind: 'moved',
      fromColumn: 'blocked',
      toColumn: 'todo',
    });
    expect(boardDiff?.boardCardDiffs[1].fieldChanges.map((f) => f.fieldLabel)).toEqual([
      '事项说明',
      '截止时间',
    ]);
  });
});
