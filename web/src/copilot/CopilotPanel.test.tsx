import { act } from 'react';
import { createRoot, type Root } from 'react-dom/client';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type {
  ModelsResponse,
  ProjectDetailResponse,
  ProjectDocResponse,
  ProjectListResponse,
  SessionActionView,
  SessionMessageView,
  SessionRunView,
} from '../api/types';
import { App } from '../App';
import { QUICK_PROMPT_CAPSULES } from './Composer';
import {
  buildExistingDocPaths,
  detectSelfHealedActions,
  normalizeWorkspacePath,
  resolveSidePeekTarget,
  summarizeSessionAction,
} from './actionUtils';

class MockEventSource {
  static CONNECTING = 0;
  static OPEN = 1;
  static CLOSED = 2;
  static instances: MockEventSource[] = [];

  readonly url: string;
  readyState = MockEventSource.OPEN;
  onopen: ((ev: Event) => void) | null = null;
  onmessage: ((ev: MessageEvent<string>) => void) | null = null;
  onerror: ((ev: Event) => void) | null = null;

  constructor(url: string) {
    this.url = url;
    MockEventSource.instances.push(this);
    queueMicrotask(() => {
      this.onopen?.(new Event('open'));
    });
  }

  emit(payload: unknown) {
    this.onmessage?.(new MessageEvent('message', { data: JSON.stringify(payload) }));
  }

  close() {
    this.readyState = MockEventSource.CLOSED;
  }
}

const PROJECTS_LIST: ProjectListResponse = {
  projects: [
    {
      id: 'CT-26114',
      name: '砚湖大坝检查',
      client_org: '砚湖水利枢纽中心',
      partner_org: '海澜工程代理',
      status: 'active',
      stage: '方案核对',
      summary: '水下大坝坝面巡检与裂缝测量跟进',
    },
  ],
};

const TWO_MODELS: ModelsResponse = {
  default_model: 'gemini/gemini-4-neon',
  firewall_model: 'gemini/gemini-helium',
  models: [
    {
      ref: 'gemini/gemini-4-neon',
      provider_id: 'gemini',
      model_id: 'gemini-4-neon',
      display_name: 'Gemini 4 Neon',
      is_default: true,
      is_firewall: false,
      supports_thinking: true,
      supports_tools: true,
    },
    {
      ref: 'deepseek/deepseek-chat',
      provider_id: 'deepseek',
      model_id: 'deepseek-chat',
      display_name: 'DeepSeek Chat',
      is_default: false,
      is_firewall: true,
      supports_thinking: false,
      supports_tools: true,
    },
  ],
};

function makeProjectDetail(overrides?: {
  status?: 'idle' | 'running';
  activeModel?: string;
  sessionId?: string;
  messages?: SessionMessageView[];
  actions?: SessionActionView[];
  runs?: SessionRunView[];
}): ProjectDetailResponse {
  return {
    project: {
      id: 'CT-26114',
      name: '砚湖大坝检查',
      client_org: '砚湖水利枢纽中心',
      partner_org: '海澜工程代理',
      status: 'active',
      stage: '方案核对',
      summary: '水下大坝坝面巡检与裂缝测量跟进',
      workstreams: [],
      card_updates: [],
      conflicts: [],
      guardrails: [
        {
          id: 'g-1',
          level: 'redline',
          content: '严禁向业主泄露代理口头估价',
        },
      ],
    },
    people: {
      people: [
        {
          id: 'person-qiu',
          name: '邱工',
          org: '砚湖水利枢纽中心',
          role: 'client_decision',
          title: '副总工',
          concerns: ['合规采购限额'],
          boundaries: [],
        },
      ],
    },
    board: { items: [] },
    audits: {
      records: {
        'deliverables/person-qiu/reply.md': {
          checked_at: '2026-04-10T12:00:00Z',
          recipient_id: 'person-qiu',
          passed: true,
          checks: [{ rule_id: 'g-1', rule_summary: '未泄露代理估价', passed: true }],
        },
      },
    },
    last_diff: null,
    agent_md: '# 砚湖大坝项目记忆',
    sources: [
      {
        rel_path: 'sources/2026-04-10-visit.md',
        size_bytes: 256,
        lines: 6,
        updated_at: '2026-04-10T11:00:00Z',
      },
    ],
    deliverables: [
      {
        rel_path: 'deliverables/person-qiu/reply.md',
        size_bytes: 128,
        lines: 4,
        updated_at: '2026-04-10T12:00:00Z',
      },
    ],
    session: {
      project_id: 'CT-26114',
      session_id: overrides?.sessionId ?? 'sess-26114',
      active_model: overrides?.activeModel ?? 'gemini/gemini-4-neon',
      status: overrides?.status ?? 'idle',
      active_run_id: overrides?.status === 'running' ? 'run-active' : undefined,
      messages: overrides?.messages ?? [],
      actions: overrides?.actions ?? [],
      runs: overrides?.runs ?? [],
    },
  };
}

function jsonResponse(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { 'Content-Type': 'application/json' },
  });
}

async function flushUi(ms = 25) {
  await act(async () => {
    await new Promise((resolve) => setTimeout(resolve, ms));
  });
}

function setTextareaValue(el: HTMLTextAreaElement, val: string) {
  const setter = Object.getOwnPropertyDescriptor(
    HTMLTextAreaElement.prototype,
    'value'
  )?.set;
  setter?.call(el, val);
  el.dispatchEvent(new Event('input', { bubbles: true }));
}

describe('actionUtils', () => {
  it('normalizes workspace paths and resolves SidePeek targets strictly for current project or company manual', () => {
    expect(normalizeWorkspacePath('workspace:projects/CT-26114/sources/visit.md')).toBe(
      'projects/CT-26114/sources/visit.md'
    );
    expect(normalizeWorkspacePath('./deliverables/person-qiu/reply.md/')).toBe(
      'deliverables/person-qiu/reply.md'
    );

    expect(
      resolveSidePeekTarget('projects/CT-26114/sources/2026-04-10-visit.md', 'CT-26114')
    ).toEqual({
      kind: 'evidence',
      sourcePath: 'sources/2026-04-10-visit.md',
      title: '原始资料预览',
    });
    expect(
      resolveSidePeekTarget('projects/CT-26114/deliverables/person-qiu/reply.md', 'CT-26114')
    ).toEqual({
      kind: 'deliverable',
      path: 'deliverables/person-qiu/reply.md',
    });
    expect(resolveSidePeekTarget('company/product-manual.md', 'CT-26114')).toEqual({
      kind: 'company_manual',
    });
    expect(resolveSidePeekTarget('projects/CT-26114/AGENT.md', 'CT-26114')).toEqual({
      kind: 'agent_md',
    });
    // Cross-project, missing project context, bare paths, and traversal/hidden segments must return null.
    expect(
      resolveSidePeekTarget('projects/CT-26110/sources/bridge.md', 'CT-26114')
    ).toBeNull();
    expect(
      resolveSidePeekTarget('projects/CT-26114/sources/2026-04-10-visit.md', null)
    ).toBeNull();
    expect(resolveSidePeekTarget('sources/2026-04-10-visit.md', 'CT-26114')).toBeNull();
    expect(
      resolveSidePeekTarget('projects/CT-26114/deliverables/../AGENT.md', 'CT-26114')
    ).toBeNull();
    expect(
      resolveSidePeekTarget('projects/CT-26114/deliverables/.hidden/reply.md', 'CT-26114')
    ).toBeNull();
    expect(resolveSidePeekTarget('projects/CT-26114/board.json', 'CT-26114')).toBeNull();
  });

  it('classifies firewall vs deterministic guard vs generic errors accurately and suppresses broken SidePeek links', () => {
    const actions: SessionActionView[] = [
      {
        id: 'a-blocked',
        run_id: 'run-1',
        message_id: 'm-1',
        step_no: 1,
        action_index: 0,
        tool_use_id: 'tu-1',
        tool_name: 'write',
        resolved_target: 'workspace:projects/CT-26114/deliverables/person-qiu/reply.md',
        side_effect: true,
        state: 'ACCEPTED',
        result_is_error: true,
        error_message:
          'guard: outbound deliverable blocked by firewall review: redline g-1 泄露代理口头估价',
        created_at: '2026-04-10T12:00:00Z',
      },
      {
        id: 'a-healed',
        run_id: 'run-1',
        message_id: 'm-2',
        step_no: 2,
        action_index: 0,
        tool_use_id: 'tu-2',
        tool_name: 'write',
        resolved_target: 'workspace:projects/CT-26114/deliverables/person-qiu/reply.md',
        side_effect: true,
        state: 'ACCEPTED',
        result_summary: 'firewall audit passed (3 checks)',
        created_at: '2026-04-10T12:00:05Z',
      },
      {
        id: 'a-policy',
        run_id: 'run-1',
        message_id: 'm-2',
        step_no: 2,
        action_index: 1,
        tool_use_id: 'tu-3',
        tool_name: 'edit',
        resolved_target: 'workspace:company/product-manual.md',
        side_effect: true,
        state: 'BLOCKED',
        error_message: 'guard: target path is read-only for agent',
        created_at: '2026-04-10T12:00:06Z',
      },
      {
        id: 'a-json-gate',
        run_id: 'run-1',
        message_id: 'm-2',
        step_no: 2,
        action_index: 2,
        tool_use_id: 'tu-4',
        tool_name: 'write',
        resolved_target: 'workspace:projects/CT-26114/project.json',
        side_effect: true,
        state: 'ACCEPTED',
        result_is_error: true,
        error_message:
          'guard: candidate content validation failed: guardrails[0] redline 违规原文证据未匹配',
        created_at: '2026-04-10T12:00:07Z',
      },
      {
        id: 'a-read-missing',
        run_id: 'run-1',
        message_id: 'm-2',
        step_no: 2,
        action_index: 3,
        tool_use_id: 'tu-5',
        tool_name: 'read',
        resolved_target: 'workspace:projects/CT-26114/sources/redline-notes.md',
        side_effect: false,
        state: 'ACCEPTED',
        result_is_error: true,
        error_message: 'open redline-notes.md: no such file or directory',
        created_at: '2026-04-10T12:00:08Z',
      },
      {
        id: 'a-write-running',
        run_id: 'run-1',
        message_id: 'm-2',
        step_no: 2,
        action_index: 4,
        tool_use_id: 'tu-6',
        tool_name: 'write',
        resolved_target: 'workspace:projects/CT-26114/deliverables/person-qiu/new-draft.md',
        side_effect: true,
        state: 'running',
        created_at: '2026-04-10T12:00:09Z',
      },
    ];

    const existingPaths = new Set(['deliverables/person-qiu/reply.md']);

    const blockedSummary = summarizeSessionAction(actions[0], 'CT-26114', undefined, existingPaths);
    expect(blockedSummary.isIntercepted).toBe(true);
    expect(blockedSummary.interceptionKind).toBe('firewall');
    expect(blockedSummary.badgeText).toBe('防火墙/门禁已拦截');
    expect(blockedSummary.sidePeekTarget).toBeNull();

    const healedSummary = summarizeSessionAction(actions[1], 'CT-26114', undefined, existingPaths);
    expect(healedSummary.firewallPassed).toBe(true);
    expect(healedSummary.isIntercepted).toBe(false);
    expect(healedSummary.sidePeekTarget).toEqual({
      kind: 'deliverable',
      path: 'deliverables/person-qiu/reply.md',
    });

    const policySummary = summarizeSessionAction(actions[2], 'CT-26114', undefined, existingPaths);
    expect(policySummary.isIntercepted).toBe(true);
    expect(policySummary.interceptionKind).toBe('policy');
    expect(policySummary.sidePeekTarget).toBeNull();

    // JSON validation errors mentioning "redline" / "违规" must stay guard_gate, not firewall.
    const jsonGateSummary = summarizeSessionAction(actions[3], 'CT-26114', undefined, existingPaths);
    expect(jsonGateSummary.isIntercepted).toBe(true);
    expect(jsonGateSummary.interceptionKind).toBe('guard_gate');
    expect(jsonGateSummary.interceptionTitle).toBe('落盘确定性门禁已拦截');

    // Missing file read mentioning "redline" in filename stays plain tool error without SidePeek link.
    const readMissingSummary = summarizeSessionAction(
      actions[4],
      'CT-26114',
      undefined,
      existingPaths
    );
    expect(readMissingSummary.isIntercepted).toBe(false);
    expect(readMissingSummary.tone).toBe('error');
    expect(readMissingSummary.sidePeekTarget).toBeNull();

    // In-flight write must not expose a SidePeek link before commit succeeds.
    const runningWriteSummary = summarizeSessionAction(
      actions[5],
      'CT-26114',
      undefined,
      existingPaths
    );
    expect(runningWriteSummary.tone).toBe('running');
    expect(runningWriteSummary.sidePeekTarget).toBeNull();

    // Live write adds to existingDocPaths while live rm removes it.
    const detail = makeProjectDetail();
    const livePaths = buildExistingDocPaths(detail, [
      {
        id: 'live-write',
        run_id: 'run-live',
        message_id: 'm-live',
        step_no: 1,
        action_index: 0,
        tool_use_id: 'tu-lw',
        tool_name: 'write',
        resolved_target: 'workspace:projects/CT-26114/deliverables/person-qiu/fresh.md',
        side_effect: true,
        state: 'ACCEPTED',
        created_at: '2026-04-10T12:05:00Z',
      },
      {
        id: 'live-rm',
        run_id: 'run-live',
        message_id: 'm-live',
        step_no: 1,
        action_index: 1,
        tool_use_id: 'tu-lr',
        tool_name: 'rm',
        resolved_target: 'workspace:projects/CT-26114/deliverables/person-qiu/reply.md',
        side_effect: true,
        state: 'ACCEPTED',
        created_at: '2026-04-10T12:05:01Z',
      },
    ]);
    expect(livePaths.has('deliverables/person-qiu/fresh.md')).toBe(true);
    expect(livePaths.has('deliverables/person-qiu/reply.md')).toBe(false);

    const { healedByActionId, recoveredBlockedIds } = detectSelfHealedActions(
      actions,
      'CT-26114'
    );
    expect(healedByActionId.has('a-healed')).toBe(true);
    expect(recoveredBlockedIds.has('a-blocked')).toBe(true);
  });
});

describe('CopilotPanel integration', () => {
  let container: HTMLDivElement;
  let root: Root;
  let fetchMock: ReturnType<typeof vi.fn>;
  let detailPayload: ProjectDetailResponse;
  let modelsResponseFn: () => Response;
  let submitRequests: Array<{ url: string; body: Record<string, unknown> }>;
  let abortRequests: string[];
  let submitResponseOverride: (() => Response) | null;

  beforeEach(() => {
    (globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
    MockEventSource.instances = [];
    vi.stubGlobal('EventSource', MockEventSource);
    detailPayload = makeProjectDetail();
    modelsResponseFn = () => jsonResponse(TWO_MODELS);
    submitRequests = [];
    abortRequests = [];
    submitResponseOverride = null;

    fetchMock = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = typeof input === 'string' ? input : input.toString();
      const method = (init?.method ?? 'GET').toUpperCase();

      if (url === '/api/projects' && method === 'GET') {
        return jsonResponse(PROJECTS_LIST);
      }
      if (url === '/api/models' && method === 'GET') {
        return modelsResponseFn();
      }
      if (url === '/api/projects/CT-26114' && method === 'GET') {
        return jsonResponse(detailPayload);
      }
      if (url.startsWith('/api/projects/CT-26114/docs') && method === 'GET') {
        const parsed = new URL(url, 'http://localhost');
        const docPath = parsed.searchParams.get('path') ?? '';
        if (docPath === 'sources/2026-04-10-visit.md') {
          const doc: ProjectDocResponse = {
            path: docPath,
            content: '邱工纪要：十六万以内可以走单一来源。',
            version: 'sha256:visit',
            latest_audit: null,
          };
          return jsonResponse(doc);
        }
        if (docPath === 'deliverables/person-qiu/reply.md') {
          const doc: ProjectDocResponse = {
            path: docPath,
            content: '邱工您好，附上巡检技术说明（已剔除敏感估价）。',
            version: 'sha256:reply',
            latest_audit: detailPayload.audits.records[docPath] ?? null,
          };
          return jsonResponse(doc);
        }
      }
      if (url === '/api/projects/CT-26114/runs' && method === 'POST') {
        const body = JSON.parse(String(init?.body ?? '{}')) as Record<string, unknown>;
        submitRequests.push({ url, body });
        if (submitResponseOverride) {
          return submitResponseOverride();
        }
        return jsonResponse(
          {
            project_id: 'CT-26114',
            session_id: 'sess-26114',
            event_id: `ev-${submitRequests.length}`,
            deduplicated: false,
          },
          202
        );
      }
      if (url === '/api/projects/CT-26114/runs/abort' && method === 'POST') {
        abortRequests.push(url);
        return jsonResponse({
          project_id: 'CT-26114',
          aborted: true,
        });
      }
      return jsonResponse(
        { error: { code: 'not_found', message: `unhandled ${method} ${url}` } },
        404
      );
    });

    vi.stubGlobal('fetch', fetchMock);
    container = document.createElement('div');
    document.body.appendChild(container);
    root = createRoot(container);
  });

  afterEach(async () => {
    await act(async () => {
      root.unmount();
    });
    container.remove();
    vi.unstubAllGlobals();
  });

  it('renders history messages, streaming thinking_delta + text_delta, and respects manual upward scroll', async () => {
    detailPayload = makeProjectDetail({
      messages: [
        {
          id: 'm-user-1',
          seq: 1,
          run_id: 'run-hist',
          step_no: 0,
          role: 'user',
          content: [{ type: 'text', text: '请帮我核对邱工预算口径' }],
          created_at: '2026-04-10T10:00:00Z',
        },
        {
          id: 'm-asst-1',
          seq: 2,
          run_id: 'run-hist',
          step_no: 1,
          role: 'assistant',
          content: [
            { type: 'thinking', text: '先检查拜访纪要里的单一来源限额。' },
            {
              type: 'text',
              text: '已核对：**16 万以内**可走单一来源。\n\n| 项 | 结论 |\n| --- | --- |\n| 限额 | 16 万 |',
            },
          ],
          created_at: '2026-04-10T10:00:05Z',
        },
      ],
    });

    await act(async () => {
      await import('../components/ui/markdown-renderer');
      root.render(<App />);
    });
    await flushUi(40);

    const copilot = container.querySelector('[data-testid="copilot-panel"]')!;
    expect(copilot.textContent).toContain('请帮我核对邱工预算口径');
    expect(copilot.querySelector('strong')?.textContent).toBe('16 万以内');
    expect(copilot.querySelector('table')).not.toBeNull();

    // Historical thinking block starts collapsed and expands on click.
    const histThinkingBtn = copilot.querySelector(
      '[data-testid="copilot-thinking-block"] button'
    ) as HTMLButtonElement;
    expect(histThinkingBtn.getAttribute('aria-expanded')).toBe('false');
    await act(async () => {
      histThinkingBtn.click();
    });
    expect(copilot.textContent).toContain('先检查拜访纪要里的单一来源限额');

    // Stream live thinking_delta then text_delta via SSE.
    const sse = MockEventSource.instances[0];
    await act(async () => {
      sse.emit({
        project_id: 'CT-26114',
        seq: 10,
        type: 'run.stream',
        timestamp: '2026-04-10T10:05:00Z',
        session_id: 'sess-26114',
        run_id: 'run-live',
        step_no: 1,
        stream: { type: 'thinking_delta', delta: '正在比对最新水深记录…' },
      });
    });
    const thinkingBtns = copilot.querySelectorAll('[data-testid="copilot-thinking-block"] button');
    const liveThinkingBtn = thinkingBtns[thinkingBtns.length - 1] as HTMLButtonElement;
    expect(liveThinkingBtn.getAttribute('aria-expanded')).toBe('true');
    expect(copilot.textContent).toContain('正在思考…');
    expect(copilot.textContent).toContain('正在比对最新水深记录…');

    // Simulate user manually scrolling up far from bottom; subsequent text_delta must NOT yank scrollTop back.
    const listEl = copilot.querySelector('[data-testid="copilot-message-list"]') as HTMLDivElement;
    Object.defineProperty(listEl, 'scrollHeight', { value: 1200, configurable: true });
    Object.defineProperty(listEl, 'clientHeight', { value: 400, configurable: true });
    listEl.scrollTop = 100;
    await act(async () => {
      listEl.dispatchEvent(new Event('scroll'));
    });

    const jumpBtn = copilot.querySelector('[data-testid="copilot-jump-bottom"]') as HTMLButtonElement;
    expect(jumpBtn).not.toBeNull();

    await act(async () => {
      sse.emit({
        project_id: 'CT-26114',
        seq: 11,
        type: 'run.stream',
        timestamp: '2026-04-10T10:05:01Z',
        session_id: 'sess-26114',
        run_id: 'run-live',
        step_no: 1,
        stream: { type: 'text_delta', delta: '已完成水深核查。' },
      });
    });

    expect(
      copilot.querySelector('[data-testid="copilot-stream-draft"]')?.textContent
    ).toBe('已完成水深核查。');
    expect(liveThinkingBtn.getAttribute('aria-expanded')).toBe('false');
    expect(listEl.scrollTop).toBe(100);

    // Clicking jump-to-bottom scrolls back to bottom.
    await act(async () => {
      jumpBtn.click();
    });
    expect(listEl.scrollTop).toBe(1200);
  });

  it('renders 6-tool ActionTrace with firewall interception details, self-healing badge, and SidePeek path linking', async () => {
    detailPayload = makeProjectDetail({
      messages: [
        {
          id: 'm-asst-trace',
          seq: 1,
          run_id: 'run-trace',
          step_no: 1,
          role: 'assistant',
          content: [{ type: 'text', text: '已完成资料梳理与待发草稿审校。' }],
          created_at: '2026-04-10T12:00:00Z',
        },
      ],
      actions: [
        {
          id: 'act-ls',
          run_id: 'run-trace',
          message_id: 'm-asst-trace',
          step_no: 1,
          action_index: 0,
          tool_use_id: 'tu-ls',
          tool_name: 'ls',
          resolved_target: 'workspace:projects/CT-26114/sources',
          side_effect: false,
          state: 'ACCEPTED',
          result_metadata: { entry_count: '2' },
          created_at: '2026-04-10T12:00:00Z',
        },
        {
          id: 'act-grep',
          run_id: 'run-trace',
          message_id: 'm-asst-trace',
          step_no: 1,
          action_index: 1,
          tool_use_id: 'tu-grep',
          tool_name: 'grep',
          resolved_target: 'workspace:projects/CT-26114/sources',
          args: { query: '十六万', path: 'projects/CT-26114/sources' },
          side_effect: false,
          state: 'ACCEPTED',
          result_metadata: { query: '十六万', match_count: '1' },
          created_at: '2026-04-10T12:00:01Z',
        },
        {
          id: 'act-read',
          run_id: 'run-trace',
          message_id: 'm-asst-trace',
          step_no: 1,
          action_index: 2,
          tool_use_id: 'tu-read',
          tool_name: 'read',
          resolved_target: 'workspace:projects/CT-26114/sources/2026-04-10-visit.md',
          side_effect: false,
          state: 'ACCEPTED',
          created_at: '2026-04-10T12:00:02Z',
        },
        {
          id: 'act-board',
          run_id: 'run-trace',
          message_id: 'm-asst-trace',
          step_no: 1,
          action_index: 3,
          tool_use_id: 'tu-board',
          tool_name: 'write',
          resolved_target: 'workspace:projects/CT-26114/board.json',
          side_effect: true,
          state: 'ACCEPTED',
          created_at: '2026-04-10T12:00:03Z',
        },
        {
          id: 'act-fw-block',
          run_id: 'run-trace',
          message_id: 'm-asst-trace',
          step_no: 1,
          action_index: 4,
          tool_use_id: 'tu-fw-block',
          tool_name: 'write',
          resolved_target: 'workspace:projects/CT-26114/deliverables/person-qiu/reply.md',
          side_effect: true,
          state: 'ACCEPTED',
          result_is_error: true,
          error_message:
            'guard: outbound deliverable blocked by firewall review: 违规触碰 redline g-1（泄露代理估价）',
          created_at: '2026-04-10T12:00:04Z',
        },
        {
          id: 'act-fw-pass',
          run_id: 'run-trace',
          message_id: 'm-asst-trace',
          step_no: 1,
          action_index: 5,
          tool_use_id: 'tu-fw-pass',
          tool_name: 'edit',
          resolved_target: 'workspace:projects/CT-26114/deliverables/person-qiu/reply.md',
          side_effect: true,
          state: 'ACCEPTED',
          result_summary: 'firewall audit passed (3 checks)',
          created_at: '2026-04-10T12:00:06Z',
        },
        {
          id: 'act-write-obsolete',
          run_id: 'run-trace',
          message_id: 'm-asst-trace',
          step_no: 1,
          action_index: 6,
          tool_use_id: 'tu-write-obs',
          tool_name: 'write',
          resolved_target: 'workspace:projects/CT-26114/deliverables/person-qiu/obsolete.md',
          side_effect: true,
          state: 'ACCEPTED',
          result_summary: 'firewall audit passed (1 checks)',
          created_at: '2026-04-10T12:00:06Z',
        },
        {
          id: 'act-rm',
          run_id: 'run-trace',
          message_id: 'm-asst-trace',
          step_no: 1,
          action_index: 7,
          tool_use_id: 'tu-rm',
          tool_name: 'rm',
          resolved_target: 'workspace:projects/CT-26114/deliverables/person-qiu/obsolete.md',
          side_effect: true,
          state: 'ACCEPTED',
          created_at: '2026-04-10T12:00:07Z',
        },
      ],
    });

    await act(async () => {
      root.render(<App />);
    });
    await flushUi(40);

    const copilot = container.querySelector('[data-testid="copilot-panel"]')!;
    expect(copilot.textContent).toContain('浏览目录');
    expect(copilot.textContent).toContain('检索原文');
    expect(copilot.textContent).toContain('"十六万"');
    expect(copilot.textContent).toContain('读取资料');
    expect(copilot.textContent).toContain('更新看板');
    expect(copilot.textContent).toContain('board.json');
    expect(copilot.textContent).toContain('起草交付件');
    expect(copilot.textContent).toContain('修订交付件');
    expect(copilot.textContent).toContain('清理交付件');

    // Firewall-blocked row suppresses SidePeek link (never committed) and expands to reveal details + auto-recovery note.
    const blockedRow = copilot.querySelector('[data-action-id="act-fw-block"]')!;
    expect(blockedRow.querySelector('[data-testid="action-trace-path-link"]')).toBeNull();
    expect(
      blockedRow.querySelector('[data-testid="action-intercept-badge"]')?.textContent
    ).toContain('防火墙/门禁已拦截');

    const expandBlockedBtn = blockedRow.querySelector('button[aria-expanded]') as HTMLButtonElement;
    await act(async () => {
      expandBlockedBtn.click();
    });
    const details = blockedRow.querySelector('[data-testid="action-trace-details"]')!;
    expect(details.textContent).toContain('独立防火墙审校已拦截');
    expect(details.textContent).toContain('泄露代理估价');
    expect(details.textContent).toContain('后续已自动修正重写');

    // Subsequent edit row shows both firewall pass badge and self-healed badge.
    const passRow = copilot.querySelector('[data-action-id="act-fw-pass"]')!;
    expect(
      passRow.querySelector('[data-testid="action-firewall-pass-badge"]')?.textContent
    ).toContain('已过审');
    expect(
      passRow.querySelector('[data-testid="action-self-healed-badge"]')?.textContent
    ).toContain('自动修正重写');

    // Both the rm row and the earlier write row targeting a subsequently deleted file suppress SidePeek links.
    const obsoleteWriteRow = copilot.querySelector('[data-action-id="act-write-obsolete"]')!;
    expect(obsoleteWriteRow.querySelector('[data-testid="action-trace-path-link"]')).toBeNull();
    const rmRow = copilot.querySelector('[data-action-id="act-rm"]')!;
    expect(rmRow.querySelector('[data-testid="action-trace-path-link"]')).toBeNull();

    // Clicking sources/... path opens evidence SidePeek in center canvas.
    const readLink = copilot.querySelector(
      '[data-action-id="act-read"] [data-testid="action-trace-path-link"]'
    ) as HTMLButtonElement;
    await act(async () => {
      readLink.click();
    });
    await flushUi(40);
    const drawer1 = container.querySelector('[data-testid="side-peek-drawer"]');
    expect(drawer1?.getAttribute('data-peek-kind')).toBe('evidence');
    expect(drawer1?.textContent).toContain('邱工纪要：十六万以内可以走单一来源。');

    // Clicking deliverables/... path switches SidePeek to deliverable preview.
    const delivLink = copilot.querySelector(
      '[data-action-id="act-fw-pass"] [data-testid="action-trace-path-link"]'
    ) as HTMLButtonElement;
    await act(async () => {
      delivLink.click();
    });
    await flushUi(40);
    const drawer2 = container.querySelector('[data-testid="side-peek-drawer"]');
    expect(drawer2?.getAttribute('data-peek-kind')).toBe('deliverable');
    expect(drawer2?.textContent).toContain('已剔除敏感估价');

    // Live SSE action.updated transitions cleanly from running breathing state to ACCEPTED.
    const sse = MockEventSource.instances[0];
    await act(async () => {
      sse.emit({
        project_id: 'CT-26114',
        seq: 40,
        type: 'action.updated',
        timestamp: '2026-04-10T12:01:00Z',
        session_id: 'sess-26114',
        run_id: 'run-live-act',
        step_no: 1,
        data: {
          action_id: 'act-live-read',
          action_index: 0,
          tool_use_id: 'tu-live-read',
          tool_name: 'read',
          resolved_target: 'workspace:projects/CT-26114/sources/2026-04-10-visit.md',
          side_effect: false,
          state: 'running',
        },
      });
    });
    const liveRowRunning = copilot.querySelector('[data-action-id="act-live-read"]')!;
    expect(liveRowRunning.getAttribute('data-action-state')).toBe('running');
    expect(liveRowRunning.innerHTML).toContain('animate-pulse');

    await act(async () => {
      sse.emit({
        project_id: 'CT-26114',
        seq: 41,
        type: 'action.updated',
        timestamp: '2026-04-10T12:01:01Z',
        session_id: 'sess-26114',
        run_id: 'run-live-act',
        step_no: 1,
        data: {
          action_id: 'act-live-read',
          action_index: 0,
          tool_use_id: 'tu-live-read',
          tool_name: 'read',
          resolved_target: 'workspace:projects/CT-26114/sources/2026-04-10-visit.md',
          side_effect: false,
          state: 'ACCEPTED',
        },
      });
    });
    const liveRowDone = copilot.querySelector('[data-action-id="act-live-read"]')!;
    expect(liveRowDone.getAttribute('data-action-state')).toBe('ACCEPTED');
    expect(liveRowDone.innerHTML).not.toContain('animate-pulse');
  });

  it('sends quick prompt capsules, supports Enter vs Shift+Enter, hides user-facing model picker, and aborts running session', async () => {
    await act(async () => {
      root.render(<App />);
    });
    await flushUi(40);

    const copilot = container.querySelector('[data-testid="copilot-panel"]')!;

    // 1. User-facing model switcher dropdown is intentionally hidden from end users.
    expect(copilot.querySelector('[data-testid="model-switcher-trigger"]')).toBeNull();

    // 2. Shift+Enter does NOT submit; Enter submits typed prompt and clears input.
    const textarea = copilot.querySelector('textarea') as HTMLTextAreaElement;
    await act(async () => {
      setTextareaValue(textarea, '第一行内容');
      textarea.dispatchEvent(
        new KeyboardEvent('keydown', { key: 'Enter', shiftKey: true, bubbles: true })
      );
    });
    expect(submitRequests).toHaveLength(0);

    await act(async () => {
      textarea.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter', bubbles: true }));
    });
    await flushUi(30);
    expect(submitRequests).toHaveLength(1);
    expect(submitRequests[0].body.prompt).toBe('第一行内容');
    expect(textarea.value).toBe('');

    // Session is now running -> Send switches to Abort button; clicking calls POST /runs/abort.
    const abortBtn = copilot.querySelector(
      '[data-testid="copilot-abort-button"]'
    ) as HTMLButtonElement;
    expect(abortBtn).not.toBeNull();
    expect(abortBtn.textContent).toContain('停止');

    await act(async () => {
      abortBtn.click();
    });
    await flushUi(30);
    expect(abortRequests).toEqual(['/api/projects/CT-26114/runs/abort']);

    // Finish the run via SSE so session returns to idle, then test quick prompt capsule click.
    const sse = MockEventSource.instances[0];
    await act(async () => {
      sse.emit({
        project_id: 'CT-26114',
        seq: 50,
        type: 'run.finished',
        timestamp: '2026-04-10T12:10:00Z',
        session_id: 'sess-26114',
        run_id: 'run-1',
        data: {
          run_id: 'run-1',
          session_id: 'sess-26114',
          status: 'aborted',
          current_step: 1,
          epoch: 1,
          stop_reason: 'aborted',
          usage_total: {
            tokens: {
              uncached_input_tokens: 0,
              cache_read_tokens: 0,
              cache_write_tokens: 0,
              output_tokens: 0,
              reasoning_tokens: 0,
            },
            cost: { status: 'unknown', cost_usd: null },
            known_cost_usd: 0,
            unknown_cost_count: 0,
            main_cache_read_tokens: 0,
            main_cache_input_tokens: 0,
            main_cache_hit_rate: null,
            call_count: 0,
          },
        },
      });
    });
    await flushUi(20);

    const capsuleBtn = copilot.querySelector(
      '[data-testid="quick-capsule-sync-sources"]'
    ) as HTMLButtonElement;
    expect(capsuleBtn.disabled).toBe(false);
    await act(async () => {
      capsuleBtn.click();
    });
    await flushUi(30);

    expect(submitRequests).toHaveLength(2);
    expect(submitRequests[1].body.prompt).toBe(QUICK_PROMPT_CAPSULES[0].prompt);
  });

  it('displays readable error cards on 503 model_unavailable and SSE stream errors', async () => {
    modelsResponseFn = () =>
      jsonResponse(
        { error: { code: 'model_unavailable', message: 'no provider configured' } },
        503
      );
    submitResponseOverride = () =>
      jsonResponse(
        { error: { code: 'model_unavailable', message: '请配置 GEMINI_API_KEY 后重试' } },
        503
      );

    await act(async () => {
      root.render(<App />);
    });
    await flushUi(40);

    const copilot = container.querySelector('[data-testid="copilot-panel"]')!;
    expect(copilot.querySelector('[data-testid="copilot-model-unavailable"]')).not.toBeNull();
    expect(copilot.textContent).toContain('503 model_unavailable');
    expect(copilot.textContent).toContain('服务暂未配置模型凭证');
    const capsuleOn503 = copilot.querySelector(
      '[data-testid="quick-capsule-sync-sources"]'
    ) as HTMLButtonElement;
    expect(capsuleOn503.disabled).toBe(true);

    // Submitting while backend returns 503 displays readable error card and keeps unsent text.
    const textarea = copilot.querySelector('textarea') as HTMLTextAreaElement;
    await act(async () => {
      setTextareaValue(textarea, '请生成汇报提纲');
    });
    const sendBtn = copilot.querySelector(
      '[data-testid="copilot-send-button"]'
    ) as HTMLButtonElement;
    await act(async () => {
      sendBtn.click();
    });
    await flushUi(30);

    const errorCard = copilot.querySelector('[data-testid="copilot-error-card"]')!;
    expect(errorCard).not.toBeNull();
    expect(errorCard.textContent).toContain('请配置 GEMINI_API_KEY 后重试');
    expect(textarea.value).toBe('请生成汇报提纲');

    // Emitting SSE stream error renders inline stream error card and pins scroll to bottom.
    const listEl = copilot.querySelector('[data-testid="copilot-message-list"]') as HTMLDivElement;
    Object.defineProperty(listEl, 'scrollHeight', { value: 900, configurable: true });
    Object.defineProperty(listEl, 'clientHeight', { value: 400, configurable: true });
    listEl.scrollTop = 0;

    const sse = MockEventSource.instances[0];
    await act(async () => {
      sse.emit({
        project_id: 'CT-26114',
        seq: 60,
        type: 'run.stream',
        timestamp: '2026-04-10T12:15:00Z',
        session_id: 'sess-26114',
        run_id: 'run-err',
        step_no: 1,
        stream: { type: 'error', error: '上游模型连接超时' },
      });
    });
    const streamErr = copilot.querySelector('[data-testid="copilot-stream-error"]')!;
    expect(streamErr).not.toBeNull();
    expect(streamErr.textContent).toContain('上游模型连接超时');
    expect(listEl.scrollTop).toBe(900);
  });

  it('clears unsent draft and transient error on project switch and same-project workspace reset, while isolating per-project sending state', async () => {
    const secondProjectDetail: ProjectDetailResponse = {
      ...makeProjectDetail(),
      project: {
        ...makeProjectDetail().project,
        id: 'CT-26110',
        name: '北洄港口桥墩巡检',
        client_org: '北洄港务局',
      },
      session: {
        project_id: 'CT-26110',
        session_id: 'sess-26110',
        active_model: 'gemini/gemini-4-neon',
        status: 'idle',
        messages: [],
        actions: [],
        runs: [],
      },
    };

    let resolveSlowSubmit: ((res: Response) => void) | null = null;
    const twoProjects: ProjectListResponse = {
      projects: [
        PROJECTS_LIST.projects[0],
        {
          id: 'CT-26110',
          name: '北洄港口桥墩巡检',
          client_org: '北洄港务局',
          status: 'active',
          stage: '商务推进',
          summary: '桥墩水下结构检测',
        },
      ],
    };

    const customFetch = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = typeof input === 'string' ? input : input.toString();
      const method = (init?.method ?? 'GET').toUpperCase();

      if (url === '/api/projects' && method === 'GET') {
        return jsonResponse(twoProjects);
      }
      if (url === '/api/models' && method === 'GET') {
        return jsonResponse(TWO_MODELS);
      }
      if (url === '/api/projects/CT-26114' && method === 'GET') {
        return jsonResponse(detailPayload);
      }
      if (url === '/api/projects/CT-26110' && method === 'GET') {
        return jsonResponse(secondProjectDetail);
      }
      if (url === '/api/projects/CT-26114/runs' && method === 'POST') {
        if (!resolveSlowSubmit) {
          return new Promise<Response>((resolve) => {
            resolveSlowSubmit = resolve;
          });
        }
        return jsonResponse(
          { error: { code: 'agent_busy', message: '请稍后重试' } },
          409
        );
      }
      if (url === '/api/projects/CT-26110/runs' && method === 'POST') {
        return jsonResponse(
          { error: { code: 'agent_busy', message: '请稍后重试' } },
          409
        );
      }
      if (url === '/api/reset' && method === 'POST') {
        return jsonResponse({ reset: true, projects: twoProjects.projects });
      }
      return jsonResponse({ error: { code: 'not_found', message: url } }, 404);
    });
    vi.stubGlobal('fetch', customFetch);

    await act(async () => {
      root.render(<App />);
    });
    await flushUi(40);

    const copilot = container.querySelector('[data-testid="copilot-panel"]')!;
    const textarea = copilot.querySelector('textarea') as HTMLTextAreaElement;

    // Start a slow send on CT-26114 and immediately switch to CT-26110 before it settles.
    await act(async () => {
      setTextareaValue(textarea, '留在项目 A 的草稿');
    });
    const sendBtnA = copilot.querySelector(
      '[data-testid="copilot-send-button"]'
    ) as HTMLButtonElement;
    await act(async () => {
      sendBtnA.click();
    });

    const projectBBtn = container.querySelector(
      'button[data-project-id="CT-26110"]'
    ) as HTMLButtonElement;
    await act(async () => {
      projectBBtn.click();
    });
    await flushUi(40);

    // Switching projects clears draft and does NOT inherit project A's in-flight sending lock.
    expect(textarea.value).toBe('');
    await act(async () => {
      setTextareaValue(textarea, '项目 B 的新指令');
    });
    const sendBtnB = copilot.querySelector(
      '[data-testid="copilot-send-button"]'
    ) as HTMLButtonElement;
    expect(sendBtnB.disabled).toBe(false);

    // Trigger an error card on CT-26110, then switch back to CT-26114 and test same-project reset cleanup.
    await act(async () => {
      sendBtnB.click();
    });
    await flushUi(30);
    expect(copilot.querySelector('[data-testid="copilot-error-card"]')).not.toBeNull();

    // Settle project A's old request cleanly, then switch back to CT-26114 so reset stays on the same project ID.
    await act(async () => {
      resolveSlowSubmit?.(
        jsonResponse(
          {
            project_id: 'CT-26114',
            session_id: 'sess-26114',
            event_id: 'ev-a',
            deduplicated: false,
          },
          202
        )
      );
    });
    await flushUi(20);

    const projectABtn = container.querySelector(
      'button[data-project-id="CT-26114"]'
    ) as HTMLButtonElement;
    await act(async () => {
      projectABtn.click();
    });
    await flushUi(40);

    // Populate draft + error card on CT-26114, then trigger workspace reset staying on CT-26114.
    await act(async () => {
      setTextareaValue(textarea, '重置前残留草稿');
    });
    const sendBtnA2 = copilot.querySelector(
      '[data-testid="copilot-send-button"]'
    ) as HTMLButtonElement;
    await act(async () => {
      sendBtnA2.click();
    });
    await flushUi(30);
    expect(textarea.value).toBe('重置前残留草稿');
    expect(copilot.querySelector('[data-testid="copilot-error-card"]')).not.toBeNull();

    const resetTrigger = Array.from(container.querySelectorAll('button')).find((b) =>
      b.textContent?.includes('恢复初始演示状态')
    ) as HTMLButtonElement;
    await act(async () => {
      resetTrigger.click();
    });
    await flushUi(20);
    const confirmResetBtn = Array.from(document.querySelectorAll('button')).find((b) =>
      b.textContent?.includes('确认重置')
    ) as HTMLButtonElement;
    await act(async () => {
      confirmResetBtn.click();
    });
    await flushUi(40);

    expect(textarea.value).toBe('');
    expect(copilot.querySelector('[data-testid="copilot-error-card"]')).toBeNull();
  });

  it('isolates reused tool_use_id across steps, prevents forged firewall badges on read, and renders aborted/UNKNOWN states neutrally', async () => {
    detailPayload = makeProjectDetail({
      messages: [
        {
          id: 'm-step-1',
          seq: 1,
          run_id: 'run-reused',
          step_no: 1,
          role: 'assistant',
          content: [
            {
              type: 'tool_use',
              tool_use_id: 'call_1',
              tool_name: 'write',
              tool_input: { path: 'projects/CT-26114/deliverables/person-qiu/reply.md' },
            },
          ],
          created_at: '2026-04-10T12:00:00Z',
        },
        {
          id: 'm-tr-1',
          seq: 2,
          run_id: 'run-reused',
          step_no: 1,
          role: 'tool_result',
          content: [
            {
              type: 'tool_result',
              tool_use_id: 'call_1',
              tool_name: 'write',
              tool_output:
                'guard: outbound deliverable blocked by firewall review: 违规触碰 redline g-1',
              is_error: true,
            },
          ],
          created_at: '2026-04-10T12:00:01Z',
        },
        {
          id: 'm-step-2',
          seq: 3,
          run_id: 'run-reused',
          step_no: 2,
          role: 'assistant',
          content: [
            {
              type: 'tool_use',
              tool_use_id: 'call_1',
              tool_name: 'write',
              tool_input: { path: 'projects/CT-26114/deliverables/person-qiu/reply.md' },
            },
            {
              type: 'tool_use',
              tool_use_id: 'call_2',
              tool_name: 'read',
              tool_input: { path: 'projects/CT-26114/sources/2026-04-10-visit.md' },
            },
          ],
          created_at: '2026-04-10T12:00:02Z',
        },
        {
          id: 'm-tr-2',
          seq: 4,
          run_id: 'run-reused',
          step_no: 2,
          role: 'tool_result',
          content: [
            {
              type: 'tool_result',
              tool_use_id: 'call_1',
              tool_name: 'write',
              tool_output: 'wrote deliverables/person-qiu/reply.md (firewall audit passed: 11 checks)',
              is_error: false,
            },
            {
              type: 'tool_result',
              tool_use_id: 'call_2',
              tool_name: 'read',
              tool_output: '客户记录提到 firewall audit passed 字样，但这是普通原始资料。',
              is_error: false,
            },
          ],
          created_at: '2026-04-10T12:00:03Z',
        },
        {
          id: 'm-aborted',
          seq: 5,
          run_id: 'run-aborted-1',
          step_no: 1,
          role: 'assistant',
          content: [{ type: 'text', text: '正在整理方案要点…' }],
          stop_reason: 'aborted',
          error_message: 'context canceled',
          created_at: '2026-04-10T12:05:00Z',
        },
      ],
      actions: [
        {
          id: 'act-step1-blocked',
          run_id: 'run-reused',
          message_id: 'm-step-1',
          step_no: 1,
          action_index: 0,
          tool_use_id: 'call_1',
          tool_name: 'write',
          resolved_target: 'workspace:projects/CT-26114/deliverables/person-qiu/reply.md',
          side_effect: true,
          state: 'ACCEPTED',
          result_is_error: true,
          error_message:
            'guard: outbound deliverable blocked by firewall review: 违规触碰 redline g-1',
          created_at: '2026-04-10T12:00:00Z',
        },
        {
          id: 'act-step2-passed',
          run_id: 'run-reused',
          message_id: 'm-step-2',
          step_no: 2,
          action_index: 0,
          tool_use_id: 'call_1',
          tool_name: 'write',
          resolved_target: 'workspace:projects/CT-26114/deliverables/person-qiu/reply.md',
          side_effect: true,
          state: 'ACCEPTED',
          result_summary: 'firewall audit passed (11 checks)',
          created_at: '2026-04-10T12:00:02Z',
        },
        {
          id: 'act-read-spoof',
          run_id: 'run-reused',
          message_id: 'm-step-2',
          step_no: 2,
          action_index: 1,
          tool_use_id: 'call_2',
          tool_name: 'read',
          resolved_target: 'workspace:projects/CT-26114/sources/2026-04-10-visit.md',
          side_effect: false,
          state: 'ACCEPTED',
          result_summary: 'firewall audit passed (quoted inside source)',
          created_at: '2026-04-10T12:00:03Z',
        },
        {
          id: 'act-abort-unknown',
          run_id: 'run-aborted-2',
          message_id: 'm-aborted',
          step_no: 1,
          action_index: 0,
          tool_use_id: 'call_u1',
          tool_name: 'write',
          resolved_target: 'workspace:projects/CT-26114/deliverables/person-qiu/reply.md',
          side_effect: true,
          state: 'UNKNOWN',
          result_is_error: true,
          error_message: 'tool execution aborted while running; side effect unknown',
          created_at: '2026-04-10T12:06:00Z',
        },
        {
          id: 'act-abort-queued',
          run_id: 'run-aborted-2',
          message_id: 'm-aborted',
          step_no: 1,
          action_index: 1,
          tool_use_id: 'call_q1',
          tool_name: 'write',
          resolved_target: 'workspace:projects/CT-26114/deliverables/person-qiu/reply.md',
          side_effect: true,
          state: 'BLOCKED',
          result_is_error: true,
          error_message: 'tool execution aborted before dispatch',
          created_at: '2026-04-10T12:06:01Z',
        },
      ],
      runs: [
        {
          id: 'run-aborted-2',
          status: 'aborted',
          current_step: 1,
          stop_reason: 'aborted',
          error_message: 'context canceled',
          created_at: '2026-04-10T12:06:00Z',
        },
      ],
    });

    await act(async () => {
      root.render(<App />);
    });
    await flushUi(40);

    const copilot = container.querySelector('[data-testid="copilot-panel"]')!;

    // Step 1 call_1 stays intercepted and does NOT leak step 2's success output.
    const step1Row = copilot.querySelector('[data-action-id="act-step1-blocked"]')!;
    expect(step1Row.querySelector('[data-testid="action-intercept-badge"]')).not.toBeNull();
    expect(step1Row.querySelector('[data-testid="action-firewall-pass-badge"]')).toBeNull();
    await act(async () => {
      (step1Row.querySelector('button[aria-expanded]') as HTMLButtonElement).click();
    });
    const step1Details = step1Row.querySelector('[data-testid="action-trace-details"]')!;
    expect(step1Details.textContent).toContain('违规触碰 redline g-1');
    expect(step1Details.textContent).not.toContain('11 checks');

    // Step 2 call_1 is NOT poisoned by step 1's error: shows firewall pass + self-healed badges.
    const step2Row = copilot.querySelector('[data-action-id="act-step2-passed"]')!;
    expect(step2Row.querySelector('[data-testid="action-intercept-badge"]')).toBeNull();
    expect(step2Row.querySelector('[data-testid="action-firewall-pass-badge"]')).not.toBeNull();
    expect(step2Row.querySelector('[data-testid="action-self-healed-badge"]')).not.toBeNull();

    // Reading an ordinary source file containing "firewall audit passed" never gets a pass badge.
    const readSpoofRow = copilot.querySelector('[data-action-id="act-read-spoof"]')!;
    expect(readSpoofRow.querySelector('[data-testid="action-firewall-pass-badge"]')).toBeNull();

    // Aborted message with "context canceled" shows neutral stop indicator, NOT red error card.
    expect(copilot.querySelector('[data-testid="copilot-message-aborted"]')).not.toBeNull();
    expect(copilot.querySelector('[data-testid="copilot-message-error"]')).toBeNull();

    // Aborted run without its own aborted message displays terminal stop status.
    expect(copilot.querySelector('[data-testid="copilot-run-aborted"]')).not.toBeNull();

    // UNKNOWN side-effect action renders warning "待核实" rather than red error.
    const unknownRow = copilot.querySelector('[data-action-id="act-abort-unknown"]')!;
    expect(unknownRow.querySelector('[data-testid="action-unknown-badge"]')?.textContent).toContain(
      '待核实'
    );
    expect(unknownRow.querySelector('[data-testid="action-intercept-badge"]')).toBeNull();
    expect(unknownRow.textContent).not.toContain('执行失败');

    // Queued action canceled by abort renders neutral "已中止未执行", NOT policy interception.
    const queuedAbortRow = copilot.querySelector('[data-action-id="act-abort-queued"]')!;
    expect(
      queuedAbortRow.querySelector('[data-testid="action-aborted-badge"]')?.textContent
    ).toContain('已中止未执行');
    expect(queuedAbortRow.querySelector('[data-testid="action-intercept-badge"]')).toBeNull();

    // Streaming step 3 reusing call_1 is NOT hidden by step 1/2's completed call_1 actions.
    const sse = MockEventSource.instances[0];
    await act(async () => {
      sse.emit({
        project_id: 'CT-26114',
        seq: 80,
        type: 'run.stream',
        timestamp: '2026-04-10T12:07:00Z',
        session_id: 'sess-26114',
        run_id: 'run-reused',
        step_no: 3,
        stream: {
          type: 'tool_use_start',
          tool_use_id: 'call_1',
          tool_name: 'write',
        },
      });
    });
    expect(copilot.textContent).toContain('准备调用 write');
  });

  it('prevents duplicate prompt submission while POST /runs is in flight, survives A->B->A switch, preserves draft on SSE resync, and handles 502 /api/models neutrally', async () => {
    const projectBDetail: ProjectDetailResponse = {
      ...makeProjectDetail(),
      project: {
        ...makeProjectDetail().project,
        id: 'CT-26110',
        name: '北洄港口桥墩巡检',
        client_org: '北洄港务局',
      },
      session: {
        project_id: 'CT-26110',
        session_id: 'sess-26110',
        active_model: 'gemini/gemini-4-neon',
        status: 'idle',
        messages: [],
        actions: [],
        runs: [],
      },
    };

    const twoProjects: ProjectListResponse = {
      projects: [
        PROJECTS_LIST.projects[0],
        {
          id: 'CT-26110',
          name: '北洄港口桥墩巡检',
          client_org: '北洄港务局',
          status: 'active',
          stage: '商务推进',
          summary: '桥墩水下结构检测',
        },
      ],
    };

    let resolveRunPost: ((res: Response) => void) | null = null;
    let resolveDelayedProjectAGet: ((res: Response) => void) | null = null;
    let projectAGetCount = 0;
    let currentProjectADetail = makeProjectDetail();
    const runPosts: string[] = [];

    const raceFetch = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = typeof input === 'string' ? input : input.toString();
      const method = (init?.method ?? 'GET').toUpperCase();

      if (url === '/api/projects' && method === 'GET') {
        return jsonResponse(twoProjects);
      }
      if (url === '/api/models' && method === 'GET') {
        return jsonResponse(TWO_MODELS);
      }
      if (url === '/api/projects/CT-26114' && method === 'GET') {
        projectAGetCount += 1;
        if (projectAGetCount === 2) {
          return new Promise<Response>((resolve, reject) => {
            init?.signal?.addEventListener('abort', () => {
              reject(new DOMException('Aborted', 'AbortError'));
            });
            resolveDelayedProjectAGet = resolve;
          });
        }
        return jsonResponse(currentProjectADetail);
      }
      if (url === '/api/projects/CT-26110' && method === 'GET') {
        return jsonResponse(projectBDetail);
      }
      if (url === '/api/projects/CT-26114/runs' && method === 'POST') {
        runPosts.push(url);
        return new Promise<Response>((resolve) => {
          resolveRunPost = resolve;
        });
      }
      return jsonResponse({ error: { code: 'not_found', message: url } }, 404);
    });
    vi.stubGlobal('fetch', raceFetch);

    await act(async () => {
      root.render(<App />);
    });
    await flushUi(40);

    const copilot = container.querySelector('[data-testid="copilot-panel"]')!;
    const textarea = copilot.querySelector('textarea') as HTMLTextAreaElement;
    const sendBtn = copilot.querySelector(
      '[data-testid="copilot-send-button"]'
    ) as HTMLButtonElement;
    const capsuleBtn = copilot.querySelector(
      '[data-testid="quick-capsule-sync-sources"]'
    ) as HTMLButtonElement;

    // 1. Trigger slow POST /runs, then try duplicate sending via Enter and capsule while POST is in flight.
    await act(async () => {
      setTextareaValue(textarea, '未发送的客户微信纪要');
    });
    await act(async () => {
      sendBtn.click();
    });
    expect(runPosts).toHaveLength(1);
    expect(sendBtn.disabled).toBe(true);
    expect(capsuleBtn.disabled).toBe(true);

    await act(async () => {
      textarea.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter', bubbles: true }));
      capsuleBtn.click();
    });
    expect(runPosts).toHaveLength(1);

    // 2. While POST is still pending, switch A -> B -> A so project A's foreground GET is in flight.
    await act(async () => {
      (container.querySelector('button[data-project-id="CT-26110"]') as HTMLButtonElement).click();
    });
    await flushUi(30);
    await act(async () => {
      (container.querySelector('button[data-project-id="CT-26114"]') as HTMLButtonElement).click();
    });
    await flushUi(20);

    // Release delayed POST response before A's foreground GET resolves; it must NOT abort the foreground GET.
    await act(async () => {
      resolveRunPost?.(
        jsonResponse(
          {
            project_id: 'CT-26114',
            session_id: 'sess-26114',
            event_id: 'ev-race',
            deduplicated: false,
          },
          202
        )
      );
    });
    await flushUi(20);

    await act(async () => {
      resolveDelayedProjectAGet?.(jsonResponse(currentProjectADetail));
    });
    await flushUi(40);

    // Simulate run finishing back to idle so composer recovers cleanly.
    const sse = MockEventSource.instances[0];
    await act(async () => {
      sse.emit({
        project_id: 'CT-26114',
        seq: 55,
        type: 'run.finished',
        timestamp: '2026-04-10T12:19:00Z',
        session_id: 'sess-26114',
        run_id: 'run-race',
        data: { run_id: 'run-race', session_id: 'sess-26114', status: 'completed' },
      });
    });
    await flushUi(40);
    expect(textarea.disabled).toBe(false);

    // 3. Routine SSE resync_required (slow_consumer & cursor_evicted) must NOT wipe unsent draft.
    await act(async () => {
      setTextareaValue(textarea, '邱工最新补充：水深 25 米，周五前给方案');
    });
    await act(async () => {
      sse.emit({
        seq: 0,
        type: 'resync_required',
        timestamp: '2026-04-10T12:20:00Z',
        resync: { reason: 'slow_consumer' },
      });
    });
    await flushUi(220);
    expect(textarea.value).toBe('邱工最新补充：水深 25 米，周五前给方案');

    await act(async () => {
      sse.emit({
        seq: 0,
        type: 'resync_required',
        timestamp: '2026-04-10T12:21:00Z',
        resync: { reason: 'cursor_evicted' },
      });
    });
    await flushUi(220);
    expect(textarea.value).toBe('邱工最新补充：水深 25 米，周五前给方案');

    // Remote reset changing session_id clears the stale draft.
    currentProjectADetail = makeProjectDetail({ sessionId: 'sess-26114-reset-v2' });
    await act(async () => {
      sse.emit({
        seq: 0,
        type: 'resync_required',
        timestamp: '2026-04-10T12:22:00Z',
        resync: { reason: 'workspace_reset' },
      });
    });
    await flushUi(220);
    expect(textarea.value).toBe('');
  });

  it('shows neutral warning instead of 503 model_unavailable when /api/models fails with 502', async () => {
    modelsResponseFn = () =>
      jsonResponse({ error: { code: 'bad_gateway', message: 'upstream gateway timeout' } }, 502);

    await act(async () => {
      root.render(<App />);
    });
    await flushUi(40);

    const copilot = container.querySelector('[data-testid="copilot-panel"]')!;
    expect(copilot.querySelector('[data-testid="copilot-model-unavailable"]')).toBeNull();
    const loadWarn = copilot.querySelector('[data-testid="copilot-models-load-error"]');
    expect(loadWarn).not.toBeNull();
    expect(copilot.textContent).not.toContain('503 model_unavailable');
    expect(copilot.textContent).not.toContain('未检测到可用模型凭证');
    expect(copilot.textContent).not.toContain('服务暂未配置模型凭证');

    const capsuleOn502 = copilot.querySelector(
      '[data-testid="quick-capsule-sync-sources"]'
    ) as HTMLButtonElement;
    expect(capsuleOn502.disabled).toBe(false);

    // User can still submit directly and transition to running without contradictory 503 or unconfigured-key notice.
    const textarea = copilot.querySelector('textarea') as HTMLTextAreaElement;
    await act(async () => {
      setTextareaValue(textarea, '请整理下一步行动');
    });
    const sendBtn = copilot.querySelector(
      '[data-testid="copilot-send-button"]'
    ) as HTMLButtonElement;
    await act(async () => {
      sendBtn.click();
    });
    await flushUi(30);
    expect(submitRequests).toHaveLength(1);
    expect(copilot.querySelector('[data-testid="copilot-model-unavailable"]')).toBeNull();
    expect(copilot.textContent).not.toContain('服务暂未配置模型凭证');
  });

  it('consolidates multi-step assistant replies into one cohesive turn with collapsible work process, footer links, and safe inline entity navigation', async () => {
    detailPayload = makeProjectDetail({
      messages: [
        {
          id: 'm-u-multi',
          seq: 1,
          run_id: 'run-multi',
          step_no: 0,
          role: 'user',
          content: [{ type: 'text', text: '请帮我核对邱工的口径并更新看板与待发草稿' }],
          created_at: '2026-04-10T10:00:00Z',
        },
        {
          id: 'm-a-step1',
          seq: 2,
          run_id: 'run-multi',
          step_no: 1,
          role: 'assistant',
          content: [
            { type: 'thinking', text: '先查看现场资料和公司产品手册。' },
            { type: 'text', text: '我先去查一下现场纪要和手册。' },
            {
              type: 'tool_use',
              tool_use_id: 'tu-m-1',
              tool_name: 'read',
              tool_input: { path: 'projects/CT-26114/sources/2026-04-10-visit.md' },
            },
          ],
          created_at: '2026-04-10T10:00:01Z',
        },
        {
          id: 'm-a-step2',
          seq: 3,
          run_id: 'run-multi',
          step_no: 2,
          role: 'assistant',
          content: [
            {
              type: 'tool_use',
              tool_use_id: 'tu-m-2',
              tool_name: 'write',
              tool_input: { path: 'projects/CT-26114/board.json' },
            },
            {
              type: 'tool_use',
              tool_use_id: 'tu-m-3',
              tool_name: 'edit',
              tool_input: { path: 'projects/CT-26114/deliverables/person-qiu/reply.md' },
            },
          ],
          created_at: '2026-04-10T10:00:02Z',
        },
        {
          id: 'm-a-step3',
          seq: 4,
          run_id: 'run-multi',
          step_no: 3,
          role: 'assistant',
          content: [
            {
              type: 'text',
              text: [
                '已根据《公司产品手册》完成核对，给 邱工 的草稿 `deliverables/person-qiu/reply.md` 已过审。',
                '',
                '外部参考：[官网链接](https://example.com)',
                '',
                '```txt',
                '邱工 deliverables/person-qiu/reply.md',
                '```',
              ].join('\n'),
            },
          ],
          created_at: '2026-04-10T10:00:04Z',
        },
      ],
      actions: [
        {
          id: 'act-m-read',
          run_id: 'run-multi',
          message_id: 'm-a-step1',
          step_no: 1,
          action_index: 0,
          tool_use_id: 'tu-m-1',
          tool_name: 'read',
          resolved_target: 'workspace:projects/CT-26114/sources/2026-04-10-visit.md',
          side_effect: false,
          state: 'ACCEPTED',
          created_at: '2026-04-10T10:00:01Z',
        },
        {
          id: 'act-m-board',
          run_id: 'run-multi',
          message_id: 'm-a-step2',
          step_no: 2,
          action_index: 0,
          tool_use_id: 'tu-m-2',
          tool_name: 'write',
          resolved_target: 'workspace:projects/CT-26114/board.json',
          side_effect: true,
          state: 'ACCEPTED',
          created_at: '2026-04-10T10:00:02Z',
        },
        {
          id: 'act-m-deliv',
          run_id: 'run-multi',
          message_id: 'm-a-step2',
          step_no: 2,
          action_index: 1,
          tool_use_id: 'tu-m-3',
          tool_name: 'edit',
          resolved_target: 'workspace:projects/CT-26114/deliverables/person-qiu/reply.md',
          side_effect: true,
          state: 'ACCEPTED',
          result_summary: 'firewall audit passed (1 check)',
          created_at: '2026-04-10T10:00:03Z',
        },
      ],
    });

    await act(async () => {
      await import('../components/ui/markdown-renderer');
      root.render(<App />);
    });
    await flushUi(40);

    const copilot = container.querySelector('[data-testid="copilot-panel"]')!;

    // 3 consecutive assistant steps consolidate into ONE assistant turn block (not 3 boxes).
    const assistantTurns = copilot.querySelectorAll('[data-testid="copilot-assistant-message"]');
    expect(assistantTurns).toHaveLength(1);

    // Work process disclosure starts collapsed with a concise natural Chinese summary.
    const processToggle = copilot.querySelector(
      '[data-testid="copilot-work-process-toggle"]'
    ) as HTMLButtonElement;
    expect(processToggle).not.toBeNull();
    expect(processToggle.getAttribute('aria-expanded')).toBe('false');
    expect(processToggle.textContent).toContain('已查阅 1 份资料');
    expect(processToggle.textContent).toContain('更新看板');
    expect(processToggle.textContent).toContain('1 份草稿已过审');

    // Main answer only contains the final conclusion (step 1 transition text stays tucked inside work process).
    const answerEl = copilot.querySelector('[data-testid="copilot-turn-answer"]')!;
    expect(answerEl.textContent).toContain('完成核对');
    expect(answerEl.textContent).not.toContain('我先去查一下现场纪要和手册');

    // Expanding work process reveals step 1 transition note and full ActionTrace.
    await act(async () => {
      processToggle.click();
    });
    expect(processToggle.getAttribute('aria-expanded')).toBe('true');
    expect(copilot.querySelector('[data-testid="copilot-intermediate-note"]')?.textContent).toContain(
      '我先去查一下现场纪要和手册'
    );
    expect(copilot.querySelectorAll('[data-testid="action-trace-row"]')).toHaveLength(3);

    // Grounded turn footer shortcut links navigate directly to deliverable SidePeek and board view.
    const linksBar = copilot.querySelector('[data-testid="copilot-turn-links"]')!;
    expect(linksBar).not.toBeNull();
    const delivShortcut = linksBar.querySelector(
      '[data-testid="copilot-turn-link-deliverable"]'
    ) as HTMLButtonElement;
    expect(delivShortcut.textContent).toContain('reply.md');
    await act(async () => {
      delivShortcut.click();
    });
    await flushUi(30);
    expect(
      container.querySelector('[data-testid="side-peek-drawer"]')?.getAttribute('data-peek-kind')
    ).toBe('deliverable');

    // Inline entities in Markdown navigate safely without breaking <a> links or fenced <pre><code>.
    const externalAnchor = answerEl.querySelector('a[href="https://example.com"]');
    expect(externalAnchor).not.toBeNull();
    expect(externalAnchor?.querySelector('[data-testid="copilot-entity-link"]')).toBeNull();
    const fencedPre = answerEl.querySelector('pre');
    expect(fencedPre).not.toBeNull();
    expect(fencedPre?.querySelector('[data-testid="copilot-entity-link"]')).toBeNull();

    // Clicking inline stakeholder name navigates to PeopleView and selects 邱工.
    const entityButtons = Array.from(
      answerEl.querySelectorAll('[data-testid="copilot-entity-link"]')
    ) as HTMLButtonElement[];
    const personEntityBtn = entityButtons.find((b) => b.textContent === '邱工');
    expect(personEntityBtn).toBeDefined();
    await act(async () => {
      personEntityBtn!.click();
    });
    await flushUi(30);
    expect(container.querySelector('[data-testid="people-view"]')).not.toBeNull();
    expect(container.querySelector('[data-testid="person-card-person-qiu"]')).not.toBeNull();

    // Clicking inline 《公司产品手册》 opens company manual modal.
    const manualEntityBtn = entityButtons.find((b) => b.textContent === '《公司产品手册》');
    expect(manualEntityBtn).toBeDefined();
    await act(async () => {
      manualEntityBtn!.click();
    });
    await flushUi(30);
    expect(
      document.querySelector('[data-testid="doc-modal-dialog"]')?.getAttribute('data-peek-kind')
    ).toBe('company_manual');
  });

  it('renders structured context tags cleanly above user message bubble when prompt carries attached context', async () => {
    detailPayload = makeProjectDetail({
      messages: [
        {
          id: 'm-u-ctx',
          seq: 1,
          run_id: 'run-ctx',
          step_no: 0,
          role: 'user',
          content: [
            {
              type: 'text',
              text: '【引用上下文】\n- [看板事项] 核实进水口真实水深（待核实卡点 · 关联人物：吕师傅）\n\n用户要求：帮我核对一下录音里吕师傅的原话',
            },
          ],
          created_at: '2026-04-10T10:05:00Z',
        },
      ],
    });

    await act(async () => {
      root.render(<App />);
    });
    await flushUi(40);

    const userMsg = container.querySelector('[data-testid="copilot-user-message"]')!;
    expect(userMsg).not.toBeNull();
    const ctxTags = userMsg.querySelectorAll('[data-testid="copilot-user-context-tag"]');
    expect(ctxTags.length).toBe(1);
    expect(ctxTags[0]?.textContent).toContain('看板事项');
    expect(ctxTags[0]?.textContent).toContain('核实进水口真实水深');
    expect(userMsg.textContent).toContain('帮我核对一下录音里吕师傅的原话');
    expect(userMsg.textContent).not.toContain('【引用上下文】');
  });

  it('opens line-level AI diff directly when clicking mutated file capsules in a Copilot turn', async () => {
    detailPayload = makeProjectDetail({
      messages: [
        {
          id: 'm-u-diff',
          seq: 1,
          run_id: 'run-diff',
          step_no: 0,
          role: 'user',
          content: [{ type: 'text', text: '同步项目记忆、守则与给邱工的草稿' }],
          created_at: '2026-04-10T10:10:00Z',
        },
        {
          id: 'm-a-diff',
          seq: 2,
          run_id: 'run-diff',
          step_no: 1,
          role: 'assistant',
          content: [
            {
              type: 'tool_use',
              tool_use_id: 'tu-d-agent',
              tool_name: 'edit',
              tool_input: {
                path: 'projects/CT-26114/AGENT.md',
                old_text: '- 待确认水深 16 米',
                new_text: '- 水深待吕师傅现场复测（16 万为估价）',
              },
            },
            {
              type: 'tool_use',
              tool_use_id: 'tu-d-deliv',
              tool_name: 'edit',
              tool_input: {
                path: 'projects/CT-26114/deliverables/person-qiu/reply.md',
                old_text: '附公司简介与 16 万估算。',
                new_text: '附上复查配合资料清单与拟到场人员。',
              },
            },
            {
              type: 'tool_use',
              tool_use_id: 'tu-d-proj',
              tool_name: 'edit',
              tool_input: {
                path: 'projects/CT-26114/project.json',
                old_text: '"content": "不要提及价格"',
                new_text: '"content": "严禁向邱工提及口头估算 16 万"',
              },
            },
            {
              type: 'tool_use',
              tool_use_id: 'tu-d-board',
              tool_name: 'edit',
              tool_input: {
                path: 'projects/CT-26114/board.json',
                old_text:
                  '{\n  "id": "bi-1",\n  "title": "核实进水口水深",\n  "description": "水深待确认",\n  "column": "blocked"\n}',
                new_text:
                  '{\n  "id": "bi-1",\n  "title": "核实进水口水深",\n  "description": "已确认 16 万非水深，待现场复核",\n  "column": "todo"\n}',
              },
            },
            { type: 'text', text: '已完成项目记忆、项目卡守则、看板与草稿同步。' },
          ],
          created_at: '2026-04-10T10:10:02Z',
        },
      ],
      actions: [
        {
          id: 'act-d-agent',
          run_id: 'run-diff',
          message_id: 'm-a-diff',
          step_no: 1,
          action_index: 0,
          tool_use_id: 'tu-d-agent',
          tool_name: 'edit',
          resolved_target: 'workspace:projects/CT-26114/AGENT.md',
          side_effect: true,
          state: 'ACCEPTED',
          created_at: '2026-04-10T10:10:01Z',
        },
        {
          id: 'act-d-deliv',
          run_id: 'run-diff',
          message_id: 'm-a-diff',
          step_no: 1,
          action_index: 1,
          tool_use_id: 'tu-d-deliv',
          tool_name: 'edit',
          resolved_target: 'workspace:projects/CT-26114/deliverables/person-qiu/reply.md',
          side_effect: true,
          state: 'ACCEPTED',
          result_summary: 'firewall audit passed (1 check)',
          created_at: '2026-04-10T10:10:02Z',
        },
        {
          id: 'act-d-proj',
          run_id: 'run-diff',
          message_id: 'm-a-diff',
          step_no: 1,
          action_index: 2,
          tool_use_id: 'tu-d-proj',
          tool_name: 'edit',
          resolved_target: 'workspace:projects/CT-26114/project.json',
          side_effect: true,
          state: 'ACCEPTED',
          created_at: '2026-04-10T10:10:02Z',
        },
        {
          id: 'act-d-board',
          run_id: 'run-diff',
          message_id: 'm-a-diff',
          step_no: 1,
          action_index: 3,
          tool_use_id: 'tu-d-board',
          tool_name: 'edit',
          resolved_target: 'workspace:projects/CT-26114/board.json',
          side_effect: true,
          state: 'ACCEPTED',
          created_at: '2026-04-10T10:10:03Z',
        },
      ],
    });
    detailPayload.board = {
      items: [
        {
          id: 'bi-1',
          title: '核实进水口水深',
          description: '已确认 16 万非水深，待现场复核',
          column: 'todo',
          target_person_id: 'person-qiu',
        },
      ],
    };
    detailPayload.last_diff = {
      computed_at: '2026-04-10T10:10:03Z',
      sources_changed: [],
      card_updates_added: [],
      people_changed: [],
      board_transitions: [
        {
          item_id: 'bi-1',
          title: '核实进水口水深',
          from_column: 'blocked',
          to_column: 'todo',
        },
      ],
      deliverables_updated: [],
      agent_md_changed: false,
    };

    await act(async () => {
      await import('../components/ui/markdown-renderer');
      root.render(<App />);
    });
    await flushUi(40);

    const linksBar = container.querySelector('[data-testid="copilot-turn-links"]')!;
    expect(linksBar).not.toBeNull();
    expect(
      linksBar.querySelectorAll('[data-testid="copilot-turn-link-diff-stats"]').length
    ).toBeGreaterThanOrEqual(4);

    // 1. Clicking mutated AGENT.md capsule opens doc modal directly on "本次改动" diff tab without strikethrough
    const agentBtn = linksBar.querySelector(
      '[data-testid="copilot-turn-link-agent_md"]'
    ) as HTMLButtonElement;
    await act(async () => {
      agentBtn.click();
    });
    await flushUi(30);
    const docModal = document.querySelector('[data-testid="doc-modal-dialog"]')!;
    expect(docModal.getAttribute('data-peek-kind')).toBe('agent_md');
    expect(docModal.querySelector('[data-testid="doc-tab-diff"]')?.getAttribute('aria-selected')).toBe('true');
    expect(docModal.querySelector('[data-testid="ai-diff-view"]')?.textContent).toContain(
      '水深待吕师傅现场复测'
    );
    expect(docModal.querySelector('[data-testid="ai-diff-view"] .line-through')).toBeNull();

    // Switching to 完整正文 works seamlessly
    await act(async () => {
      (docModal.querySelector('[data-testid="doc-tab-full"]') as HTMLButtonElement).click();
    });
    await flushUi(20);
    expect(docModal.querySelector('[data-testid="ai-diff-view"]')).toBeNull();

    // 2. Clicking mutated deliverable capsule opens SidePeek directly on "本次改动" diff tab
    const delivBtn = linksBar.querySelector(
      '[data-testid="copilot-turn-link-deliverable"]'
    ) as HTMLButtonElement;
    await act(async () => {
      delivBtn.click();
    });
    await flushUi(30);
    const delivPeek = container.querySelector('[data-testid="side-peek-drawer"]')!;
    expect(delivPeek.getAttribute('data-peek-kind')).toBe('deliverable');
    expect(
      delivPeek.querySelector('[data-testid="deliverable-tab-diff"]')?.getAttribute('aria-selected')
    ).toBe('true');
    expect(delivPeek.querySelector('[data-testid="ai-diff-view"]')?.textContent).toContain(
      '附上复查配合资料清单'
    );

    // 3. Clicking mutated project.json capsule switches to ProjectCardView and opens structured AI diff SidePeek
    const cardBtn = linksBar.querySelector(
      '[data-testid="copilot-turn-link-card"]'
    ) as HTMLButtonElement;
    await act(async () => {
      cardBtn.click();
    });
    await flushUi(30);
    expect(container.querySelector('[data-testid="project-card-view"]')).not.toBeNull();
    const diffPeek = container.querySelector('[data-testid="ai-diff-peek-panel"]')!;
    expect(diffPeek).not.toBeNull();
    expect(diffPeek.textContent).toContain('守则/边界内容');
    expect(diffPeek.textContent).toContain('严禁向邱工提及口头估算 16 万');
    expect(diffPeek.querySelector('.line-through')).toBeNull();

    // 4. Clicking mutated board.json capsule opens card-driven board diff with GitHub-style +/~/- breakdown,
    // without rendering duplicate `事项 · ...` board_item capsules in the footer.
    expect(linksBar.querySelector('[data-testid="copilot-turn-link-board_item"]')).toBeNull();
    const boardBtn = linksBar.querySelector(
      '[data-testid="copilot-turn-link-board"]'
    ) as HTMLButtonElement;
    expect(boardBtn.textContent).toContain('~1');
    await act(async () => {
      boardBtn.click();
    });
    await flushUi(30);
    const boardDiffCard = container.querySelector(
      '[data-testid="ai-board-card-diff"]'
    ) as HTMLButtonElement;
    expect(boardDiffCard).not.toBeNull();
    expect(boardDiffCard.tagName).toBe('BUTTON');
    expect(boardDiffCard.textContent).not.toContain('查看卡片');
    expect(boardDiffCard.textContent).toContain('核实进水口水深');
    expect(boardDiffCard.textContent).toContain('待核实卡点');
    expect(boardDiffCard.textContent).toContain('待推进');
    expect(boardDiffCard.textContent).toContain('已确认 16 万非水深');
    expect(boardDiffCard.querySelector('.line-through')).toBeNull();
    expect(container.querySelector('[data-testid="ai-diff-filter-modified"]')?.textContent).toContain(
      '~1 修改'
    );

    // Clicking the diff card directly opens BoardItemPeekPanel, with a back button returning to the diff list.
    await act(async () => {
      boardDiffCard.click();
    });
    await flushUi(30);
    expect(
      container.querySelector('[data-testid="side-peek-drawer"]')?.getAttribute('data-peek-kind')
    ).toBe('board_item');
    const backBtn = container.querySelector(
      '[data-testid="side-peek-back-to-diff"]'
    ) as HTMLButtonElement;
    expect(backBtn).not.toBeNull();
    await act(async () => {
      backBtn.click();
    });
    await flushUi(20);
    expect(
      container.querySelector('[data-testid="side-peek-drawer"]')?.getAttribute('data-peek-kind')
    ).toBe('ai_diff');
  });
});
