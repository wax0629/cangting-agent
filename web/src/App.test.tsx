import { act } from 'react';
import { createRoot, type Root } from 'react-dom/client';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { ApiError, apiClient } from './api/client';
import type {
  CompanyManualResponse,
  ModelsResponse,
  ProjectDetailResponse,
  ProjectDocResponse,
  ProjectListResponse,
} from './api/types';
import { App } from './App';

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
    {
      id: 'CT-26110',
      name: '北洄河桥梁巡查',
      client_org: '北洄河道处',
      status: 'active',
      stage: '样片确认',
      summary: '桥墩水下冲刷评估',
    },
  ],
};

function makeProjectDetail(id: string): ProjectDetailResponse {
  if (id === 'CT-26110') {
    return {
      project: {
        id: 'CT-26110',
        name: '北洄河桥梁巡查',
        client_org: '北洄河道处',
        status: 'active',
        stage: '样片确认',
        summary: '桥墩水下冲刷评估',
        workstreams: [],
        card_updates: [],
        conflicts: [],
        guardrails: [],
      },
      people: { people: [] },
      board: {
        items: [
          {
            id: 'b-bridge-1',
            title: '补发桥墩实测样片',
            description: '联系北洄河技术组确认清晰度',
            column: 'todo',
          },
        ],
      },
      audits: { records: {} },
      last_diff: null,
      agent_md: '# 北洄河项目记忆',
      sources: [],
      deliverables: [],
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
  }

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
      card_updates: [
        {
          id: 'cu-1',
          field: '采购方式',
          old_value: '公开招标',
          new_value: '16万以内可走单一来源',
          reason: '拜访邱工确认预算口径',
          status: 'pending',
          evidence: [
            {
              source_path: 'sources/2026-04-10-visit.md',
              quote: '十六万以内可以走单一来源',
            },
          ],
        },
      ],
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
    board: {
      items: [
        {
          id: 'b-1',
          title: '核实大坝水深基准',
          description: '确认最大作业深度是否超过 60 米',
          column: 'blocked',
          target_person_id: 'person-qiu',
          deliverable_path: 'deliverables/person-qiu/reply.md',
          raised_evidence: [
            {
              source_path: 'sources/2026-04-10-visit.md',
              quote: '十六万以内可以走单一来源，超过就必须公开招标',
            },
          ],
        },
      ],
    },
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
    last_diff: {
      computed_at: '2026-04-10T12:05:00Z',
      sources_changed: ['sources/2026-04-10-visit.md'],
      card_updates_added: ['cu-1'],
      people_changed: [],
      board_transitions: [
        {
          item_id: 'b-1',
          title: '核实大坝水深基准',
          from_column: '',
          to_column: 'blocked',
        },
      ],
      deliverables_updated: ['deliverables/person-qiu/reply.md'],
      agent_md_changed: false,
    },
    agent_md: '# 砚湖大坝项目守则\n- 严守单一来源限额',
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
      session_id: 'sess-26114',
      active_model: 'gemini/gemini-4-neon',
      status: 'idle',
      messages: [],
      actions: [],
      runs: [],
    },
  };
}

const MODELS_PAYLOAD: ModelsResponse = {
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
  ],
};

function jsonResponse(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { 'Content-Type': 'application/json' },
  });
}

async function flushUi(ms = 20) {
  await act(async () => {
    await new Promise((resolve) => setTimeout(resolve, ms));
  });
}

describe('Workbench shell integration', () => {
  let container: HTMLDivElement;
  let root: Root;
  let fetchMock: ReturnType<typeof vi.fn>;
  let manualContent: string;
  let projectGetCounts: Record<string, number>;

  beforeEach(() => {
    (globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
    MockEventSource.instances = [];
    vi.stubGlobal('EventSource', MockEventSource);
    manualContent = '# 沧汀产品手册\n- 蓝鲸-600 水下机器人';
    projectGetCounts = {};

    fetchMock = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = typeof input === 'string' ? input : input.toString();
      const method = (init?.method ?? 'GET').toUpperCase();

      if (url === '/api/projects' && method === 'GET') {
        return jsonResponse(PROJECTS_LIST);
      }
      if (url === '/api/models' && method === 'GET') {
        return jsonResponse(MODELS_PAYLOAD);
      }
      if (url === '/api/projects/CT-26114' && method === 'GET') {
        projectGetCounts['CT-26114'] = (projectGetCounts['CT-26114'] ?? 0) + 1;
        return jsonResponse(makeProjectDetail('CT-26114'));
      }
      if (url === '/api/projects/CT-26110' && method === 'GET') {
        projectGetCounts['CT-26110'] = (projectGetCounts['CT-26110'] ?? 0) + 1;
        return jsonResponse(makeProjectDetail('CT-26110'));
      }
      if (url.startsWith('/api/projects/CT-26114/docs') && method === 'GET') {
        const parsed = new URL(url, 'http://localhost');
        const docPath = parsed.searchParams.get('path') ?? '';
        if (docPath === 'sources/2026-04-10-visit.md') {
          const doc: ProjectDocResponse = {
            path: docPath,
            content: '邱工纪要：\n  十六万以内可以走\u3000单一来源，\n\t超过就必须公开招标。\n结束。',
            version: 'sha256:abc',
            latest_audit: null,
          };
          return jsonResponse(doc);
        }
        if (docPath === 'deliverables/person-qiu/reply.md') {
          const doc: ProjectDocResponse = {
            path: docPath,
            content: '邱工您好，附上巡检技术说明。',
            version: 'sha256:def',
            latest_audit: makeProjectDetail('CT-26114').audits.records[docPath],
          };
          return jsonResponse(doc);
        }
      }
      if (url === '/api/company/manual' && method === 'GET') {
        const res: CompanyManualResponse = {
          path: 'company/product-manual.md',
          content: manualContent,
          version: 'sha256:manual',
        };
        return jsonResponse(res);
      }
      if (url === '/api/company/manual' && method === 'PUT') {
        const body = JSON.parse(String(init?.body ?? '{}')) as { content: string };
        manualContent = body.content;
        return jsonResponse({
          path: 'company/product-manual.md',
          content: manualContent,
          version: 'sha256:manual2',
        });
      }
      if (url === '/api/reset' && method === 'POST') {
        return jsonResponse({ reset: true, projects: PROJECTS_LIST.projects });
      }
      return jsonResponse({ error: { code: 'not_found', message: `unhandled ${method} ${url}` } }, 404);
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

  it('renders three-column workbench, switches projects, expands LastDiff, opens SidePeek quote highlight, and closes on ESC', async () => {
    await act(async () => {
      root.render(<App />);
    });
    await flushUi(30);

    // 1. Three-column layout + project list + pending card update badge
    expect(container.querySelector('[data-testid="left-sidebar"]')).not.toBeNull();
    expect(container.querySelector('[data-testid="center-workspace-shell"]')).not.toBeNull();
    expect(container.querySelector('[data-testid="right-copilot-shell"]')).not.toBeNull();
    expect(container.textContent).toContain('砚湖大坝检查');
    expect(container.textContent).toContain('北洄河桥梁巡查');
    expect(
      container.querySelector('[data-testid="pending-card-updates-badge"]')?.textContent
    ).toBe('1');

    // 2. Expand LastDiff banner
    const diffBanner = container.querySelector('[data-testid="last-diff-banner"]');
    expect(diffBanner).not.toBeNull();
    const expandBtn = diffBanner?.querySelector('button[aria-expanded]') as HTMLButtonElement;
    await act(async () => {
      expandBtn.click();
    });
    expect(container.querySelector('[data-testid="last-diff-details"]')).not.toBeNull();

    // 3. Open evidence SidePeek inside CenterWorkspaceShell (not overlapping RightCopilot)
    const quoteBtn = Array.from(container.querySelectorAll('button')).find((b) =>
      b.textContent?.includes('查看原话')
    );
    expect(quoteBtn).toBeDefined();
    await act(async () => {
      quoteBtn!.click();
    });
    await flushUi(30);

    const centerShell = container.querySelector('[data-testid="center-workspace-shell"]')!;
    const canvasContainer = centerShell.querySelector('[data-testid="center-canvas-container"]')!;
    const drawer = canvasContainer.querySelector('[data-testid="side-peek-drawer"]');
    expect(drawer).not.toBeNull();
    expect(drawer?.className).toContain('absolute');
    // SidePeekDrawer is mounted below topbar & LastDiffBanner so topbar buttons stay uncovered.
    expect(centerShell.querySelector('header')?.contains(drawer!)).toBe(false);
    expect(container.querySelector('[data-testid="right-copilot-shell"]')).not.toBeNull();

    const mark = drawer?.querySelector('[data-testid="quote-highlight-mark"]') as HTMLElement;
    expect(mark?.textContent).toBe('十六万以内可以走\u3000单一来源，\n\t超过就必须公开招标');

    // Re-clicking the same evidence badge re-triggers scrollIntoView even when path & quote are unchanged.
    const scrollSpy = vi.fn();
    mark.scrollIntoView = scrollSpy;
    await act(async () => {
      quoteBtn!.click();
    });
    expect(scrollSpy).toHaveBeenCalledTimes(1);

    // 4. Press ESC closes SidePeek
    await act(async () => {
      window.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape' }));
    });
    expect(container.querySelector('[data-testid="side-peek-drawer"]')).toBeNull();

    // 5. Switch to second project CT-26110
    const proj2Btn = container.querySelector(
      'button[data-project-id="CT-26110"]'
    ) as HTMLButtonElement;
    await act(async () => {
      proj2Btn.click();
    });
    await flushUi(30);
    expect(centerShell.textContent).toContain('北洄河桥梁巡查');
    expect(centerShell.textContent).toContain('补发桥墩实测样片');
  });

  it('accumulates SSE run.stream drafts and debounces silent project refresh on completed write action', async () => {
    await act(async () => {
      root.render(<App />);
    });
    await flushUi(30);

    const beforeCount = projectGetCounts['CT-26114'] ?? 0;
    const sse = MockEventSource.instances[0];
    expect(sse).toBeDefined();

    await act(async () => {
      sse.emit({
        project_id: 'CT-26114',
        seq: 10,
        type: 'run.stream',
        timestamp: '2026-04-12T10:00:00Z',
        session_id: 'sess-26114',
        run_id: 'run-live',
        step_no: 1,
        stream: { type: 'text_delta', delta: '正在核对' },
      });
      sse.emit({
        project_id: 'CT-26114',
        seq: 11,
        type: 'run.stream',
        timestamp: '2026-04-12T10:00:01Z',
        session_id: 'sess-26114',
        run_id: 'run-live',
        step_no: 1,
        stream: { type: 'text_delta', delta: '大坝资料…' },
      });
    });

    expect(
      container.querySelector('[data-testid="copilot-stream-draft"]')?.textContent
    ).toBe('正在核对大坝资料…');

    // Emit two rapid write tool ACCEPTED events + run.finished; they should coalesce into a silent refresh.
    await act(async () => {
      sse.emit({
        project_id: 'CT-26114',
        seq: 12,
        type: 'action.updated',
        timestamp: '2026-04-12T10:00:02Z',
        session_id: 'sess-26114',
        run_id: 'run-live',
        step_no: 1,
        data: {
          action_id: 'act-1',
          action_index: 0,
          tool_use_id: 'tu-1',
          tool_name: 'write',
          resolved_target: 'projects/CT-26114/board.json',
          side_effect: true,
          state: 'ACCEPTED',
        },
      });
      sse.emit({
        project_id: 'CT-26114',
        seq: 13,
        type: 'run.finished',
        timestamp: '2026-04-12T10:00:03Z',
        session_id: 'sess-26114',
        run_id: 'run-live',
        data: {
          run_id: 'run-live',
          session_id: 'sess-26114',
          status: 'completed',
          current_step: 1,
          epoch: 1,
          stop_reason: 'stop',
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

    // Draft cleared on run.finished
    expect(container.querySelector('[data-testid="copilot-stream-draft"]')).toBeNull();

    // Debounced refresh fires once after 160ms
    await flushUi(220);
    expect(projectGetCounts['CT-26114']).toBe(beforeCount + 1);
  });

  it('edits company manual inside SidePeek, toggles sidebars, and confirms demo reset', async () => {
    await act(async () => {
      root.render(<App />);
    });
    await flushUi(30);

    // Open company manual in SidePeek
    const manualBtn = Array.from(container.querySelectorAll('button')).find((b) =>
      b.textContent?.includes('公司产品手册')
    );
    expect(manualBtn).toBeDefined();
    await act(async () => {
      manualBtn!.click();
    });
    await flushUi(30);

    const drawer = container.querySelector('[data-testid="side-peek-drawer"]');
    expect(drawer?.getAttribute('data-peek-kind')).toBe('company_manual');
    expect(drawer?.textContent).toContain('蓝鲸-600');

    // Collapse left sidebar and right copilot, then re-expand
    const collapseLeftBtn = container.querySelector(
      'button[aria-label="折叠左侧导航栏"]'
    ) as HTMLButtonElement;
    await act(async () => {
      collapseLeftBtn.click();
    });
    expect(
      container.querySelector('[data-testid="left-sidebar"]')?.getAttribute('data-collapsed')
    ).toBe('true');

    const collapseRightBtn = container.querySelector(
      'button[aria-label="收起 AI 助手"]'
    ) as HTMLButtonElement;
    await act(async () => {
      collapseRightBtn.click();
    });
    expect(container.querySelector('[data-testid="right-copilot-shell"]')).toBeNull();

    // Open reset dialog and confirm POST /api/reset
    const resetTrigger = container.querySelector(
      'button[aria-label="恢复初始演示状态"]'
    ) as HTMLButtonElement;
    await act(async () => {
      resetTrigger.click();
    });
    await flushUi(20);

    const confirmBtn = Array.from(document.querySelectorAll('button')).find((b) =>
      b.textContent?.includes('确认重置')
    );
    expect(confirmBtn).toBeDefined();
    await act(async () => {
      confirmBtn!.click();
    });
    await flushUi(30);

    const resetCall = fetchMock.mock.calls.find(
      ([url, init]) => url === '/api/reset' && (init as RequestInit | undefined)?.method === 'POST'
    );
    expect(resetCall).toBeDefined();
  });

  it('ignores rejected write actions for refresh and preserves newer SSE messages/status against stale GET snapshots', async () => {
    let resolveDelayedGet: ((res: Response) => void) | null = null;
    let holdNextGet = false;

    const baseImpl = fetchMock.getMockImplementation()!;
    fetchMock.mockImplementation(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = typeof input === 'string' ? input : input.toString();
      const method = (init?.method ?? 'GET').toUpperCase();
      if (url === '/api/projects/CT-26114' && method === 'GET' && holdNextGet) {
        holdNextGet = false;
        projectGetCounts['CT-26114'] = (projectGetCounts['CT-26114'] ?? 0) + 1;
        return new Promise<Response>((resolve) => {
          resolveDelayedGet = resolve;
        });
      }
      return baseImpl(input, init);
    });

    await act(async () => {
      root.render(<App />);
    });
    await flushUi(30);

    const sse = MockEventSource.instances[0];
    const countAfterInit = projectGetCounts['CT-26114'] ?? 0;

    // 1. A firewall-rejected write tool (ACCEPTED + error_message) must NOT trigger silent project refresh.
    await act(async () => {
      sse.emit({
        project_id: 'CT-26114',
        seq: 20,
        type: 'action.updated',
        timestamp: '2026-04-12T10:01:00Z',
        session_id: 'sess-26114',
        run_id: 'run-r1',
        step_no: 1,
        data: {
          action_id: 'act-fw-blocked',
          action_index: 0,
          tool_use_id: 'tu-fw',
          tool_name: 'write',
          side_effect: true,
          state: 'ACCEPTED',
          error_message: 'firewall rejected deliverable',
        },
      });
    });
    await flushUi(220);
    expect(projectGetCounts['CT-26114']).toBe(countAfterInit);

    // 2. Start a delayed silent refresh via a succeeded write tool, then receive newer SSE message + run.started before it resolves.
    holdNextGet = true;
    await act(async () => {
      sse.emit({
        project_id: 'CT-26114',
        seq: 21,
        type: 'action.updated',
        timestamp: '2026-04-12T10:01:01Z',
        session_id: 'sess-26114',
        run_id: 'run-r1',
        step_no: 1,
        data: {
          action_id: 'act-ok',
          action_index: 1,
          tool_use_id: 'tu-ok',
          tool_name: 'write',
          side_effect: true,
          state: 'ACCEPTED',
        },
      });
    });
    await flushUi(220);
    expect(resolveDelayedGet).not.toBeNull();

    // While the stale GET is in flight, newer run.started and message.appended arrive via SSE.
    await act(async () => {
      sse.emit({
        project_id: 'CT-26114',
        seq: 22,
        type: 'run.started',
        timestamp: '2026-04-12T10:01:02Z',
        session_id: 'sess-26114',
        run_id: 'run-r2',
        data: {
          run_id: 'run-r2',
          session_id: 'sess-26114',
          status: 'running',
          current_step: 1,
          epoch: 1,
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
      sse.emit({
        project_id: 'CT-26114',
        seq: 23,
        type: 'message.appended',
        timestamp: '2026-04-12T10:01:03Z',
        session_id: 'sess-26114',
        run_id: 'run-r2',
        step_no: 1,
        data: {
          message_id: 'msg-fresh',
          session_id: 'sess-26114',
          seq: 1,
          run_id: 'run-r2',
          step_no: 1,
          role: 'assistant',
          content: [{ type: 'text', text: '最新实时回复不会被旧快照抹掉' }],
        },
      });
    });

    // Now resolve the stale GET snapshot (idle + empty messages) and verify live SSE message and running status survive.
    await act(async () => {
      resolveDelayedGet!(jsonResponse(makeProjectDetail('CT-26114')));
    });
    await flushUi(30);

    const copilot = container.querySelector('[data-testid="copilot-panel"]')!;
    expect(copilot.textContent).toContain('最新实时回复不会被旧快照抹掉');
    expect(copilot.textContent).toContain('运行中');
  });

  it('throws ApiError when a 2xx response returns malformed non-JSON content', async () => {
    fetchMock.mockResolvedValueOnce(
      new Response('<html><body>unexpected fallback</body></html>', {
        status: 200,
        headers: { 'Content-Type': 'text/html' },
      })
    );

    await expect(apiClient.getHealth()).rejects.toBeInstanceOf(ApiError);
  });
});
