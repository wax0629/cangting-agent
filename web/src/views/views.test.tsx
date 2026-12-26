import { act } from 'react';
import { createRoot, type Root } from 'react-dom/client';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type {
  BoardFile,
  FirewallAuditRecord,
  ModelsResponse,
  PatchProjectRequest,
  PeopleFile,
  ProjectDetailResponse,
  ProjectDocResponse,
  ProjectListResponse,
} from '../api/types';
import { App } from '../App';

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

const PROJECTS: ProjectListResponse = {
  projects: [
    {
      id: 'CT-26114',
      name: '砚湖大坝水下检查',
      client_org: '砚湖水库运行中心',
      partner_org: '沅砺工程服务有限公司',
      status: 'active',
      stage: '需求拆解与对齐',
      summary: '迎水面复查先发清单，清障转研发评估。',
    },
    {
      id: 'CT-26110',
      name: '北洄河桥梁巡查',
      client_org: '北洄河道处',
      status: 'active',
      stage: '样片确认',
      summary: '望桐桥 7 号墩冲刷评估。',
    },
  ],
};

const MODELS: ModelsResponse = {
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

function createInitialDetail(): ProjectDetailResponse {
  return {
    project: {
      id: 'CT-26114',
      name: '砚湖大坝水下检查',
      client_org: '砚湖水库运行中心',
      partner_org: '沅砺工程服务有限公司',
      status: 'active',
      stage: '需求拆解与对齐',
      summary: '迎水面复查先发清单，清障转研发评估。',
      workstreams: [
        {
          id: 'ws-dam',
          title: '大坝迎水面复查',
          status: 'active',
          summary: '按原有点位做新旧画面对比留底。',
        },
      ],
      card_updates: [
        {
          id: 'cu-budget',
          field: '预估金额与结算路径',
          old_value: '预估 16 万元（维修框架）',
          new_value: '邱主任否认听过 16 万，采购路径未定',
          reason: '现场面谈核实 16 万仅系代理单方估算',
          status: 'pending',
          evidence: [
            {
              source_path: 'sources/2026-12-22_现场录音转写.md',
              quote: '我都没听过十六万',
            },
          ],
        },
        {
          id: 'cu-scope',
          field: '项目范围拆分',
          old_value: '检查与清障打包一次做完',
          new_value: '检查与清障拆分为两条独立工作线',
          reason: '业主明确检查是检查，清是清',
          status: 'pending',
          evidence: [
            {
              source_path: 'sources/2026-12-22_现场录音转写.md',
              quote: '检查是检查，清是清',
            },
          ],
        },
      ],
      conflicts: [
        {
          id: 'cf-1',
          topic: '是否走维修框架',
          sides: [
            {
              person_id: 'person-qiu',
              stance: '查坝未必走维修框架',
              evidence: [
                {
                  source_path: 'sources/2026-12-22_现场录音转写.md',
                  quote: '我都没听过十六万',
                },
              ],
            },
          ],
        },
      ],
      guardrails: [
        {
          id: 'gr-no-16w',
          level: 'redline',
          content: '严禁向业主提及贺旭单方口头估算的 16 万元',
          evidence: [
            {
              source_path: 'sources/2026-12-22_现场录音转写.md',
              quote: '我都没听过十六万',
            },
          ],
        },
      ],
    },
    people: {
      people: [
        {
          id: 'person-qiu',
          name: '邱主任',
          org: '砚湖水库运行中心',
          role: 'client_decision',
          title: '主任',
          concerns: ['迎水面重点接缝对比留底'],
          boundaries: [
            {
              id: 'rule-qiu-1',
              level: 'redline',
              content: '不附公司介绍，不提 16 万',
            },
          ],
        },
        {
          id: 'person-he',
          name: '贺旭',
          org: '沅砺工程服务有限公司',
          role: 'channel_partner',
          title: '工程部',
          concerns: ['12/25 中午前拿到分项粗估'],
          boundaries: [],
        },
      ],
    },
    board: {
      items: [
        {
          id: 'bi-blocked',
          title: '核实进水口真实水深',
          description: '录音误将 16 万听成 16 米，待吕师傅核实真实水深。',
          column: 'blocked',
          target_person_id: 'person-qiu',
          raised_evidence: [
            {
              source_path: 'sources/2026-12-22_现场录音转写.md',
              quote: '我都没听过十六万，检查是检查，清是清',
            },
          ],
        },
        {
          id: 'bi-todo-late',
          title: '回复贺旭分项粗估',
          description: '12/25 中午前给贺旭大坝复查分项粗估。',
          column: 'todo',
          target_person_id: 'person-he',
          deadline: '2026-12-25 12:00 前',
        },
        {
          id: 'bi-todo-early',
          title: '直发邱主任复查资料清单',
          description: '12/23 下午前直发邱主任微信。',
          column: 'todo',
          target_person_id: 'person-qiu',
          deadline: '2026-12-23 15:00 前',
          deliverable_path: 'deliverables/person-qiu/复查配合清单.md',
        },
        {
          id: 'bi-cross',
          title: '重发望桐7号墩巡查表 PDF',
          description: '属于北洄河桥梁项目（CT-26110），需转入跟进。',
          column: 'todo',
          target_person_id: 'person-he',
          cross_project: {
            target_project_id: 'CT-26110',
            reason: '望桐7号墩属北洄河桥梁项目',
            transferred: false,
          },
        },
        {
          id: 'bi-resolved',
          title: '确认周四短会无需前往',
          description: '邱主任微信确认周四为内部短会，林可无需前往。',
          column: 'resolved',
          target_person_id: 'person-qiu',
          resolution_note: '12/22 微信已确认无需前往',
          resolved_evidence: [
            {
              source_path: 'sources/2026-12-22_现场录音转写.md',
              quote: '检查是检查，清是清',
            },
          ],
        },
      ],
    },
    audits: {
      records: {
        'deliverables/person-qiu/复查配合清单.md': {
          checked_at: '2026-12-22T18:30:00Z',
          recipient_id: 'person-qiu',
          passed: true,
          checks: [
            {
              rule_id: 'gr-no-16w',
              rule_summary: '未提及 16 万口头估价',
              passed: true,
            },
          ],
        },
      },
    },
    last_diff: null,
    agent_md: '# 砚湖大坝守则',
    sources: [
      {
        rel_path: 'sources/2026-12-22_现场录音转写.md',
        size_bytes: 320,
        lines: 8,
        updated_at: '2026-12-22T16:00:00Z',
      },
    ],
    deliverables: [
      {
        rel_path: 'deliverables/person-qiu/复查配合清单.md',
        size_bytes: 210,
        lines: 6,
        updated_at: '2026-12-22T18:30:00Z',
      },
      {
        rel_path: 'deliverables/person-he/分项粗估回复.md',
        size_bytes: 140,
        lines: 4,
        updated_at: '2026-12-22T18:35:00Z',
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

function jsonResponse(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { 'Content-Type': 'application/json' },
  });
}

function setInputValue(el: HTMLInputElement | HTMLTextAreaElement, value: string) {
  const proto =
    el instanceof HTMLTextAreaElement
      ? HTMLTextAreaElement.prototype
      : HTMLInputElement.prototype;
  const setter = Object.getOwnPropertyDescriptor(proto, 'value')?.set;
  setter?.call(el, value);
  el.dispatchEvent(new Event('input', { bubbles: true }));
}

async function flushUi(ms = 25) {
  await act(async () => {
    await new Promise((resolve) => setTimeout(resolve, ms));
  });
}

async function clickNavTab(container: HTMLElement, label: string) {
  const btn = Array.from(
    container.querySelectorAll('[data-testid="left-sidebar"] button')
  ).find((el) => el.textContent?.includes(label)) as HTMLButtonElement | undefined;
  if (!btn) {
    throw new Error(`Left nav button "${label}" not found`);
  }
  await act(async () => {
    btn.click();
  });
  await flushUi(30);
}

describe('M5-2 four workbench views and SidePeek draft review', () => {
  let container: HTMLDivElement;
  let root: Root;
  let state: ProjectDetailResponse;
  let docs: Record<string, string>;
  let nextReviewAudit: FirewallAuditRecord;
  let runPrompts: string[];
  let fetchMock: ReturnType<typeof vi.fn>;

  beforeEach(() => {
    (globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
    MockEventSource.instances = [];
    vi.stubGlobal('EventSource', MockEventSource);

    state = createInitialDetail();
    docs = {
      'sources/2026-12-22_现场录音转写.md':
        '邱主任：\n  我都没听过\u3000十六万，\n\t检查是检查，清是清。\n结束。',
      'deliverables/person-qiu/复查配合清单.md': '# 复查配合清单\n\n邱主任您好，附上资料清单。',
      'deliverables/person-he/分项粗估回复.md': '# 分项粗估回复\n\n贺工您好，先对齐排查范围。',
    };
    nextReviewAudit = {
      checked_at: '2026-12-23T09:00:00Z',
      recipient_id: 'person-qiu',
      passed: false,
      checks: [
        {
          rule_id: 'gr-no-16w',
          rule_summary: '禁止向业主提及 16 万口头估价',
          passed: false,
          note: 'excerpt: "约 16 万" | suggestion: 删除金额表述',
        },
      ],
    };
    runPrompts = [];

    fetchMock = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = typeof input === 'string' ? input : input.toString();
      const method = (init?.method ?? 'GET').toUpperCase();

      if (url === '/api/projects' && method === 'GET') {
        return jsonResponse(PROJECTS);
      }
      if (url === '/api/models' && method === 'GET') {
        return jsonResponse(MODELS);
      }
      if (url === '/api/projects/CT-26114' && method === 'GET') {
        return jsonResponse(structuredClone(state));
      }
      if (url === '/api/projects/CT-26110' && method === 'GET') {
        const base = createInitialDetail();
        return jsonResponse({
          ...base,
          project: {
            ...base.project,
            id: 'CT-26110',
            name: '北洄河桥梁巡查',
            client_org: '北洄河道处',
            partner_org: undefined,
            stage: '样片确认',
            summary: '望桐桥 7 号墩冲刷评估。',
          },
          sources: [],
          deliverables: [],
          session: {
            ...base.session!,
            project_id: 'CT-26110',
            session_id: 'sess-26110',
          },
        });
      }
      if (url === '/api/projects/CT-26114' && method === 'PATCH') {
        const patch = JSON.parse(String(init?.body ?? '{}')) as PatchProjectRequest;
        state.project = {
          ...state.project,
          ...patch,
        };
        return jsonResponse({ project: structuredClone(state.project) });
      }
      if (url.startsWith('/api/projects/CT-26114/card-updates/') && method === 'POST') {
        const updateId = decodeURIComponent(
          url.split('/card-updates/')[1].replace('/decision', '')
        );
        const body = JSON.parse(String(init?.body ?? '{}')) as {
          status: 'confirmed' | 'dismissed';
        };
        state.project.card_updates = state.project.card_updates.map((cu) =>
          cu.id === updateId ? { ...cu, status: body.status } : cu
        );
        return jsonResponse({ project: structuredClone(state.project) });
      }
      if (url === '/api/projects/CT-26114/board' && method === 'PUT') {
        const body = JSON.parse(String(init?.body ?? '{}')) as BoardFile;
        const oldById = new Map(state.board.items.map((it) => [it.id, it]));
        state.board.items = body.items.map((it) => {
          const prev = oldById.get(it.id);
          if (it.column !== 'resolved') {
            return { ...it, resolved_by_user: false };
          }
          if (!prev || prev.column !== 'resolved') {
            return { ...it, resolved_by_user: true };
          }
          return it;
        });
        return jsonResponse(structuredClone(state.board));
      }
      if (url.startsWith('/api/projects/CT-26114/board/') && url.endsWith('/transfer') && method === 'POST') {
        const itemId = decodeURIComponent(url.split('/board/')[1].replace('/transfer', ''));
        state.board.items = state.board.items.map((it) =>
          it.id === itemId && it.cross_project
            ? { ...it, cross_project: { ...it.cross_project, transferred: true } }
            : it
        );
        const updated = state.board.items.find((it) => it.id === itemId)!;
        return jsonResponse({
          source_item: structuredClone(updated),
          target_item: { ...structuredClone(updated), id: `transferred-CT-26114-${itemId}` },
          already_applied: false,
        });
      }
      if (url === '/api/projects/CT-26114/people' && method === 'PUT') {
        const body = JSON.parse(String(init?.body ?? '{}')) as PeopleFile;
        const nextIds = new Set(body.people.map((p) => p.id));
        if (!nextIds.has('person-qiu')) {
          return jsonResponse(
            {
              error: {
                code: 'conflict',
                message:
                  'cannot remove person "person-qiu" still referenced by board.json item "bi-todo-early"',
              },
            },
            409
          );
        }
        state.people = body;
        return jsonResponse(structuredClone(state.people));
      }
      if (url.startsWith('/api/projects/CT-26114/docs') && method === 'GET') {
        const parsed = new URL(url, 'http://localhost');
        const docPath = parsed.searchParams.get('path') ?? '';
        const content = docs[docPath];
        if (content === undefined) {
          return jsonResponse({ error: { code: 'not_found', message: 'not found' } }, 404);
        }
        const doc: ProjectDocResponse = {
          path: docPath,
          content,
          version: `sha256:${content.length}`,
          latest_audit: state.audits.records[docPath] ?? null,
        };
        return jsonResponse(doc);
      }
      if (url === '/api/projects/CT-26114/docs' && method === 'PUT') {
        const body = JSON.parse(String(init?.body ?? '{}')) as { path: string; content: string };
        const changed = docs[body.path] !== body.content;
        docs[body.path] = body.content;
        if (body.path.startsWith('sources/')) {
          if (!state.sources.some((s) => s.rel_path === body.path)) {
            state.sources.push({
              rel_path: body.path,
              size_bytes: body.content.length,
              lines: body.content.split('\n').length,
              updated_at: '2026-12-23T10:00:00Z',
            });
          }
        }
        if (body.path.startsWith('deliverables/') && changed) {
          delete state.audits.records[body.path];
        }
        const res: ProjectDocResponse = {
          path: body.path,
          content: body.content,
          version: `sha256:${body.content.length}`,
          latest_audit: state.audits.records[body.path] ?? null,
        };
        return jsonResponse(res);
      }
      if (url.startsWith('/api/projects/CT-26114/docs') && method === 'DELETE') {
        const parsed = new URL(url, 'http://localhost');
        const docPath = parsed.searchParams.get('path') ?? '';
        if (docPath === 'sources/2026-12-22_现场录音转写.md') {
          return jsonResponse(
            {
              error: {
                code: 'evidence_broken',
                message:
                  'project.card_updates[0] (cu-budget).evidence[0]: evidence source not found: "sources/2026-12-22_现场录音转写.md"',
              },
            },
            409
          );
        }
        if (docPath === 'deliverables/person-qiu/复查配合清单.md') {
          return jsonResponse(
            {
              error: {
                code: 'deliverable_referenced',
                message:
                  'cannot delete deliverable "deliverables/person-qiu/复查配合清单.md" still referenced by board.json item(s): bi-todo-early',
              },
            },
            409
          );
        }
        delete docs[docPath];
        state.sources = state.sources.filter((entry) => entry.rel_path !== docPath);
        state.deliverables = state.deliverables.filter((entry) => entry.rel_path !== docPath);
        delete state.audits.records[docPath];
        return jsonResponse({ deleted: true, path: docPath });
      }
      if (url === '/api/projects/CT-26114/deliverables/review' && method === 'POST') {
        const body = JSON.parse(String(init?.body ?? '{}')) as { path: string };
        state.audits.records[body.path] = structuredClone(nextReviewAudit);
        return jsonResponse({ audit: structuredClone(nextReviewAudit) });
      }
      if (url === '/api/projects/CT-26114/runs' && method === 'POST') {
        const body = JSON.parse(String(init?.body ?? '{}')) as { prompt: string };
        runPrompts.push(body.prompt);
        return jsonResponse(
          {
            project_id: 'CT-26114',
            session_id: 'sess-26114',
            event_id: 'ev-sync-1',
            deduplicated: false,
          },
          202
        );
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

  it('renders 3-column board sorted by DDL, transfers cross-project item, locks resolved item, edits in SidePeek, and highlights verbatim quote', async () => {
    await act(async () => {
      root.render(<App />);
    });
    await flushUi(40);

    const todoCol = container.querySelector('[data-testid="board-column-todo"]')!;
    const todoCards = Array.from(todoCol.querySelectorAll('[data-testid^="board-card-"]'));
    expect(todoCards[0].getAttribute('data-testid')).toBe('board-card-bi-todo-early');
    expect(todoCards[1].getAttribute('data-testid')).toBe('board-card-bi-todo-late');

    const quoteBtn = container.querySelector(
      '[data-testid="evidence-quote-trigger"]'
    ) as HTMLButtonElement;
    await act(async () => {
      quoteBtn.click();
    });
    await flushUi(40);
    const mark = container.querySelector('[data-testid="quote-highlight-mark"]');
    expect(mark?.textContent).toBe('我都没听过\u3000十六万，\n\t检查是检查，清是清');

    const transferBtn = container.querySelector(
      '[data-testid="transfer-item-bi-cross"]'
    ) as HTMLButtonElement;
    await act(async () => {
      transferBtn.click();
    });
    await flushUi(40);
    expect(
      container.querySelector('[data-testid="cross-project-box-bi-cross"]')?.textContent
    ).toContain('已转入');

    const resolveBtn = container.querySelector(
      '[data-testid="resolve-item-bi-todo-early"]'
    ) as HTMLButtonElement;
    await act(async () => {
      resolveBtn.click();
    });
    await flushUi(40);
    expect(
      container.querySelector('[data-testid="board-column-resolved"]')?.textContent
    ).toContain('直发邱主任复查资料清单');
    expect(container.querySelector('[data-testid="user-locked-bi-todo-early"]')).not.toBeNull();

    const itemTitleBtn = Array.from(
      container.querySelectorAll('[data-testid="board-card-bi-blocked"] button')
    ).find((b) => b.textContent?.includes('核实进水口真实水深')) as HTMLButtonElement;
    await act(async () => {
      itemTitleBtn.click();
    });
    await flushUi(30);
    expect(container.querySelector('[data-testid="board-item-peek-panel"]')).not.toBeNull();

    const editItemBtn = container.querySelector(
      '[data-testid="edit-board-item-btn"]'
    ) as HTMLButtonElement;
    await act(async () => {
      editItemBtn.click();
    });
    const titleInput = document.getElementById('edit-board-title') as HTMLInputElement;
    await act(async () => {
      setInputValue(titleInput, '核实进水口真实水深（已追问吕师傅）');
    });
    const saveItemBtn = container.querySelector(
      '[data-testid="save-board-item-btn"]'
    ) as HTMLButtonElement;
    await act(async () => {
      saveItemBtn.click();
    });
    await flushUi(40);
    expect(container.querySelector('[data-testid="board-view"]')?.textContent).toContain(
      '核实进水口真实水深（已追问吕师傅）'
    );
  });

  it('navigates both phases of a board item across documents, including unmatched quotes', async () => {
    const item = state.board.items.find((entry) => entry.id === 'bi-resolved')!;
    const source = 'sources/2026-12-22_现场录音转写.md';
    const reply = 'sources/微信.md';
    docs[reply] = '周四交接班碰一下，你不用\n专门跑过来。';
    item.raised_evidence = [
      { source_path: source, quote: '检查是检查，清是清' },
      { source_path: source, quote: '周四是现场会吗' },
    ];
    item.resolved_evidence = [{ source_path: reply, quote: '你不用专门跑过来' }];
    await act(async () => root.render(<App />));
    await flushUi(40);

    const trigger = container.querySelector<HTMLButtonElement>(
      '[data-testid="board-card-bi-resolved"] [data-testid="evidence-quote-trigger"]'
    )!;
    expect(trigger.getAttribute('aria-label')).toBe('查看原话 (3)');
    trigger.focus();
    await act(async () => trigger.click());
    await flushUi();
    const drawer = container.querySelector('[data-testid="side-peek-drawer"]')!;
    const previous = drawer.querySelector<HTMLButtonElement>('[aria-label="上一条原话"]')!;
    const next = drawer.querySelector<HTMLButtonElement>('[aria-label="下一条原话"]')!;
    expect(previous.disabled).toBe(true);
    expect(drawer.querySelector('mark')?.textContent).toBe('检查是检查，清是清');
    await act(async () => next.click());
    expect(drawer.textContent).toContain('2 / 3');
    expect(drawer.textContent).toContain('未在当前原文匹配');
    expect(drawer.textContent).toContain('周四是现场会吗');
    expect(drawer.querySelector('mark')).toBeNull();
    await act(async () => next.click());
    await flushUi();
    expect(drawer.querySelector('[aria-pressed="true"]')?.textContent).toContain('解决依据');
    expect(drawer.querySelector('mark')?.textContent).toBe('你不用\n专门跑过来');
    expect(next.disabled).toBe(true);
    await act(async () => previous.click());
    await flushUi();
    expect(drawer.textContent).toContain('2 / 3');
    expect(drawer.textContent).not.toContain('微信.md');
    await act(async () => {
      window.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape' }));
    });
    expect(document.activeElement).toBe(trigger);
  });

  it('decides project card updates, validates stage/summary rune limits, and adds a new REDLINE guardrail', async () => {
    await act(async () => {
      root.render(<App />);
    });
    await flushUi(40);

    await clickNavTab(container, '项目卡');
    expect(container.querySelector('[data-testid="project-card-view"]')).not.toBeNull();
    const pending = container.querySelector('[data-testid="card-update-cu-budget"]')!;
    expect(pending.textContent).toContain('建议更新');
    expect(pending.querySelector('.line-through')).toBeNull();

    const confirmBtn = container.querySelector(
      '[data-testid="confirm-update-cu-budget"]'
    ) as HTMLButtonElement;
    await act(async () => {
      confirmBtn.click();
    });
    await flushUi(40);
    const cuBudget = container.querySelector('[data-testid="card-update-cu-budget"]');
    expect(cuBudget?.getAttribute('data-update-status')).toBe('confirmed');
    expect(cuBudget?.textContent).toContain('已采纳 · 人工已锁定');
    expect(cuBudget?.querySelector('.line-through')?.textContent).toContain('预估 16 万元');
    expect(container.querySelector('[data-testid="confirm-update-cu-budget"]')).toBeNull();

    const dismissBtn = container.querySelector(
      '[data-testid="dismiss-update-cu-scope"]'
    ) as HTMLButtonElement;
    await act(async () => {
      dismissBtn.click();
    });
    await flushUi(40);
    const cuScope = container.querySelector('[data-testid="card-update-cu-scope"]');
    expect(cuScope?.getAttribute('data-update-status')).toBe('dismissed');
    expect(cuScope?.textContent).toContain('已忽略 · 人工已锁定');
    expect(cuScope?.querySelector('.line-through')).toBeNull();

    const editMetaBtn = container.querySelector(
      '[data-testid="edit-project-basics-btn"]'
    ) as HTMLButtonElement;
    await act(async () => {
      editMetaBtn.click();
    });
    const stageInput = document.getElementById('proj-edit-stage') as HTMLInputElement;
    const summaryInput = document.getElementById('proj-edit-summary') as HTMLTextAreaElement;
    const saveMetaBtn = Array.from(
      container.querySelectorAll('[data-testid="project-basics-section"] button')
    ).find((b) => b.textContent?.includes('保存基础信息')) as HTMLButtonElement;

    const patchCallsBefore = fetchMock.mock.calls.filter(
      ([url, init]) =>
        String(url) === '/api/projects/CT-26114' && (init?.method ?? 'GET').toUpperCase() === 'PATCH'
    ).length;

    await act(async () => {
      setInputValue(stageInput, '一二三四五六七八九十十一十二十三十四十五十六');
    });
    await act(async () => {
      saveMetaBtn.click();
    });
    await flushUi(20);
    expect(container.textContent).toContain('当前阶段需为 1–15 个字符');

    await act(async () => {
      setInputValue(stageInput, '需求对齐');
      setInputValue(summaryInput, '摘'.repeat(161));
    });
    await act(async () => {
      saveMetaBtn.click();
    });
    await flushUi(20);
    expect(container.textContent).toContain('项目摘要需为 1–160 个字符');

    const patchCallsAfter = fetchMock.mock.calls.filter(
      ([url, init]) =>
        String(url) === '/api/projects/CT-26114' && (init?.method ?? 'GET').toUpperCase() === 'PATCH'
    ).length;
    expect(patchCallsAfter).toBe(patchCallsBefore);

    const addRuleBtn = container.querySelector(
      '[data-testid="add-guardrail-btn"]'
    ) as HTMLButtonElement;
    await act(async () => {
      addRuleBtn.click();
    });
    const ruleTextarea = container.querySelector(
      'textarea[aria-label="新增项目守则内容"]'
    ) as HTMLTextAreaElement;
    await act(async () => {
      setInputValue(ruleTextarea, '严禁外传资料室整套历史照片');
    });
    const saveRuleBtn = container.querySelector(
      '[data-testid="save-new-guardrail-btn"]'
    ) as HTMLButtonElement;
    await act(async () => {
      saveRuleBtn.click();
    });
    await flushUi(40);
    expect(container.querySelector('[data-testid="guardrails-section"]')?.textContent).toContain(
      '严禁外传资料室整套历史照片'
    );
  });

  it('displays 409 conflict banner when deleting a referenced person and normalizes leading-dot custom person IDs', async () => {
    await act(async () => {
      root.render(<App />);
    });
    await flushUi(40);

    await clickNavTab(container, '人物');
    expect(container.querySelector('[data-testid="people-view"]')).not.toBeNull();
    expect(container.textContent).toContain('角色通用沟通提示');

    const delBtn = container.querySelector(
      '[data-testid="delete-person-person-qiu"]'
    ) as HTMLButtonElement;
    await act(async () => {
      delBtn.click();
    });
    const confirmDelBtn = container.querySelector(
      '[data-testid="confirm-delete-person-person-qiu"]'
    ) as HTMLButtonElement;
    await act(async () => {
      confirmDelBtn.click();
    });
    await flushUi(40);

    const conflictBanner = container.querySelector('[data-testid="people-conflict-banner"]');
    expect(conflictBanner).not.toBeNull();
    expect(conflictBanner?.textContent).toContain('409');
    expect(conflictBanner?.textContent).toContain('bi-todo-early');

    // Switching to another stakeholder clears the previous person's 409 error banner.
    const selectHeBtn = container.querySelector(
      '[data-testid="person-list-item-person-he"]'
    ) as HTMLButtonElement;
    await act(async () => {
      selectHeBtn.click();
    });
    await flushUi(20);
    expect(container.querySelector('[data-testid="people-conflict-banner"]')).toBeNull();
    expect(container.querySelector('[data-testid="person-card-person-he"]')).not.toBeNull();

    // Filtering by role auto-selects the first matching stakeholder when current selection is filtered out.
    const decisionFilterBtn = Array.from(
      container.querySelectorAll('[data-testid="people-directory"] button')
    ).find((b) => b.textContent?.includes('业主决策人')) as HTMLButtonElement;
    await act(async () => {
      decisionFilterBtn.click();
    });
    await flushUi(20);
    expect(container.querySelector('[data-testid="person-card-person-qiu"]')).not.toBeNull();

    const addPersonBtn = container.querySelector(
      '[data-testid="add-person-btn"]'
    ) as HTMLButtonElement;
    await act(async () => {
      addPersonBtn.click();
    });
    await flushUi(20);
    const idInput = document.getElementById('person-form-id') as HTMLInputElement;
    const nameInput = document.getElementById('person-form-name') as HTMLInputElement;
    const orgInput = document.getElementById('person-form-org') as HTMLInputElement;
    await act(async () => {
      setInputValue(idInput, '.lv-shifu');
      setInputValue(nameInput, '吕师傅');
      setInputValue(orgInput, '砚湖水库运行中心');
    });
    const submitPersonBtn = document.querySelector(
      '[data-testid="save-person-submit-btn"]'
    ) as HTMLButtonElement;
    await act(async () => {
      submitPersonBtn.click();
    });
    await flushUi(40);
    expect(container.querySelector('[data-testid="person-card-lv-shifu"]')).not.toBeNull();
    expect(state.people.people.find((p) => p.name === '吕师傅')?.id).toBe('lv-shifu');
  });

  it('surfaces current audit notes in both views and keeps the original filenames selectable', async () => {
    const path = 'deliverables/person-qiu/复查配合清单.md';
    const note = '发送前再确认到场名单';
    state.audits.records[path].checks[0].note = note;
    state.audits.records[path].checks.push({ rule_id: 'other', rule_summary: '说明', passed: true, note: '  ' });
    for (const filename of ['2026-12-22_1709_微信_追加.md', '补充_资料.md', '2026-02-30_原文.md']) {
      state.sources.push({ ...state.sources[0], rel_path: `sources/${filename}` });
    }
    await act(async () => root.render(<App />));
    await flushUi(40);
    const pill = container.querySelector<HTMLButtonElement>('[data-testid="deliverable-pill-bi-todo-early"]')!;
    expect(pill.textContent).toContain('审校备注 1 条');
    expect(pill.textContent).not.toContain(note);
    await act(async () => pill.click());
    await flushUi();
    const peek = container.querySelector('[data-testid="deliverable-peek-panel"]')!;
    expect(peek.querySelector('[data-testid="deliverable-audit-notes"]')?.textContent).toContain(note);
    expect(peek.querySelector('[data-testid="deliverable-audit-checks"]')).toBeNull();
    await act(async () => container.querySelector<HTMLButtonElement>('[aria-label="关闭侧边抽屉"]')!.click());
    await clickNavTab(container, '资料');
    const docsView = container.querySelector('[data-testid="docs-view"]')!;
    expect(docsView.querySelector('[data-testid="deliverable-audit-notes"]')?.textContent).toContain(note);
    const dated = docsView.querySelector('[title="2026-12-22_1709_微信_追加.md"]')!;
    expect(dated.textContent).toMatch(/^微信_追加.*2026-12-22 17:09/);
    expect(docsView.textContent).toContain('补充_资料.md');
    expect(docsView.textContent).toContain('2026-02-30_原文.md');
    const otherDraft = docsView.querySelector<HTMLButtonElement>(
      '[data-testid="doc-tree-item-deliverables/person-he/分项粗估回复.md"]'
    )!;
    await act(async () => otherDraft.click());
    await flushUi();
    expect(docsView.querySelector('[data-testid="deliverable-audit-notes"]')).toBeNull();
  });

  it('copies pure Markdown, edits & re-reviews deliverable with violation breakdown, and surfaces 409 errors on deleting referenced docs', async () => {
    state.audits.records['deliverables/person-qiu/复查配合清单.md'].checks[0].note = '内部核对提醒';
    const writeTextMock = vi.fn(async () => {});
    const originalClipboard = navigator.clipboard;
    Object.defineProperty(navigator, 'clipboard', {
      value: { writeText: writeTextMock },
      configurable: true,
    });

    try {
      await act(async () => {
        root.render(<App />);
      });
      await flushUi(40);

      await clickNavTab(container, '资料');
      expect(container.querySelector('[data-testid="docs-view"]')).not.toBeNull();

      const copyBtn = container.querySelector(
        '[data-testid="copy-deliverable-btn"]'
      ) as HTMLButtonElement;
      await act(async () => {
        copyBtn.click();
      });
      expect(writeTextMock).toHaveBeenCalledWith('# 复查配合清单\n\n邱主任您好，附上资料清单。');

      const editBtn = container.querySelector(
        '[data-testid="edit-deliverable-btn"]'
      ) as HTMLButtonElement;
      await act(async () => {
        editBtn.click();
      });
      const editor = container.querySelector(
        'textarea[aria-label="交付草稿 Markdown 正文"]'
      ) as HTMLTextAreaElement;
      await act(async () => {
        setInputValue(editor, '# 复查配合清单\n\n预算约 16 万。');
      });
      expect(container.querySelector('[data-testid="deliverable-audit-header"]')?.textContent).not.toContain('内部核对提醒');
      const saveBtn = container.querySelector(
        '[data-testid="save-deliverable-btn"]'
      ) as HTMLButtonElement;
      await act(async () => {
        saveBtn.click();
      });
      await flushUi(40);
      expect(
        container.querySelector('[data-testid="deliverable-pending-review-notice"]')?.textContent
      ).toContain('重新过审');

      const reviewBtn = container.querySelector(
        '[data-testid="review-deliverable-btn"]'
      ) as HTMLButtonElement;
      await act(async () => {
        reviewBtn.click();
      });
      await flushUi(40);
      const checksList = container.querySelector('[data-testid="deliverable-audit-checks"]');
      expect(checksList?.textContent).toContain('gr-no-16w');
      expect(checksList?.textContent).toContain('删除金额表述');

      const delDelivBtn = container.querySelector(
        '[data-testid="delete-deliverable-btn"]'
      ) as HTMLButtonElement;
      await act(async () => {
        delDelivBtn.click();
      });
      const confirmDelDelivBtn = container.querySelector(
        '[data-testid="confirm-delete-deliverable-btn"]'
      ) as HTMLButtonElement;
      await act(async () => {
        confirmDelDelivBtn.click();
      });
      await flushUi(40);
      expect(container.textContent).toContain('无法删除草稿：仍被看板事项引用（409）');
      expect(container.textContent).toContain('bi-todo-early');

      const sourceTreeBtn = container.querySelector(
        '[data-testid="doc-tree-item-sources/2026-12-22_现场录音转写.md"]'
      ) as HTMLButtonElement;
      await act(async () => {
        sourceTreeBtn.click();
      });
      await flushUi(40);

      const delSourceBtn = container.querySelector(
        '[data-testid="delete-source-btn"]'
      ) as HTMLButtonElement;
      await act(async () => {
        delSourceBtn.click();
      });
      const confirmDelSourceBtn = container.querySelector(
        '[data-testid="confirm-delete-source-btn"]'
      ) as HTMLButtonElement;
      await act(async () => {
        confirmDelSourceBtn.click();
      });
      await flushUi(40);

      const conflictBanner = container.querySelector('[data-testid="doc-conflict-banner"]');
      expect(conflictBanner).not.toBeNull();
      expect(conflictBanner?.textContent).toContain('会破坏现有原文证据引用（409）');
      expect(conflictBanner?.textContent).toContain('cu-budget');
    } finally {
      Object.defineProperty(navigator, 'clipboard', {
        value: originalClipboard,
        configurable: true,
      });
    }
  });

  it('keeps actions unlocked when switching deliverables mid-review, blocks duplicate deliverable creation, and closes stale SidePeek on doc deletion', async () => {
    let resolvePendingReview: ((res: Response) => void) | null = null;
    const baseImpl = fetchMock.getMockImplementation()!;
    fetchMock.mockImplementation(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = typeof input === 'string' ? input : input.toString();
      const method = (init?.method ?? 'GET').toUpperCase();
      if (url === '/api/projects/CT-26114/deliverables/review' && method === 'POST') {
        const body = JSON.parse(String(init?.body ?? '{}')) as { path: string };
        return new Promise<Response>((resolve) => {
          resolvePendingReview = (res) => {
            state.audits.records[body.path] = structuredClone(nextReviewAudit);
            resolve(res);
          };
        });
      }
      return baseImpl(input, init);
    });

    await act(async () => {
      root.render(<App />);
    });
    await flushUi(40);

    await clickNavTab(container, '资料');

    const reviewBtnA = container.querySelector(
      '[data-testid="review-deliverable-btn"]'
    ) as HTMLButtonElement;
    await act(async () => {
      reviewBtnA.click();
    });
    await flushUi(15);
    expect(resolvePendingReview).not.toBeNull();

    const docBTreeBtn = container.querySelector(
      '[data-testid="doc-tree-item-deliverables/person-he/分项粗估回复.md"]'
    ) as HTMLButtonElement;
    await act(async () => {
      docBTreeBtn.click();
    });
    await flushUi(40);

    const editBtnB = container.querySelector(
      '[data-testid="edit-deliverable-btn"]'
    ) as HTMLButtonElement;
    const reviewBtnB = container.querySelector(
      '[data-testid="review-deliverable-btn"]'
    ) as HTMLButtonElement;
    expect(editBtnB.disabled).toBe(false);
    expect(reviewBtnB.disabled).toBe(false);

    await act(async () => {
      resolvePendingReview!(jsonResponse({ audit: structuredClone(nextReviewAudit) }));
    });
    await flushUi(30);
    expect(
      (container.querySelector('[data-testid="edit-deliverable-btn"]') as HTMLButtonElement)
        .disabled
    ).toBe(false);
    expect(
      (container.querySelector('[data-testid="review-deliverable-btn"]') as HTMLButtonElement)
        .disabled
    ).toBe(false);

    const newDelivBtn = Array.from(container.querySelectorAll('button')).find(
      (b) => b.textContent?.trim() === '新建'
    ) as HTMLButtonElement;
    await act(async () => {
      newDelivBtn.click();
    });
    await flushUi(20);
    const nameInput = document.getElementById('new-deliv-name') as HTMLInputElement;
    const contentInput = document.getElementById('new-deliv-content') as HTMLTextAreaElement;
    await act(async () => {
      setInputValue(nameInput, '复查配合清单.md');
      setInputValue(contentInput, '# 试图覆盖同名草稿');
    });
    const putCountBefore = fetchMock.mock.calls.filter(
      ([url, init]) =>
        String(url) === '/api/projects/CT-26114/docs' &&
        (init?.method ?? 'GET').toUpperCase() === 'PUT'
    ).length;
    const submitNewDelivBtn = Array.from(document.querySelectorAll('[role="dialog"] button')).find(
      (b) => b.textContent?.includes('保存草稿')
    ) as HTMLButtonElement;
    await act(async () => {
      submitNewDelivBtn.click();
    });
    await flushUi(20);
    expect(document.body.textContent).toContain('已存在同名草稿');
    const putCountAfter = fetchMock.mock.calls.filter(
      ([url, init]) =>
        String(url) === '/api/projects/CT-26114/docs' &&
        (init?.method ?? 'GET').toUpperCase() === 'PUT'
    ).length;
    expect(putCountAfter).toBe(putCountBefore);

    const cancelNewBtn = Array.from(document.querySelectorAll('[role="dialog"] button')).find((b) =>
      b.textContent?.includes('取消')
    ) as HTMLButtonElement;
    await act(async () => {
      cancelNewBtn.click();
    });
    await flushUi(20);

    await clickNavTab(container, '人物');
    const selectHeBtn = container.querySelector(
      '[data-testid="person-list-item-person-he"]'
    ) as HTMLButtonElement;
    expect(selectHeBtn).not.toBeNull();
    await act(async () => {
      selectHeBtn.click();
    });
    await flushUi(20);
    const delivPeekBtn = Array.from(container.querySelectorAll('button')).find((b) =>
      b.textContent?.includes('分项粗估回复.md')
    ) as HTMLButtonElement;
    await act(async () => {
      delivPeekBtn.click();
    });
    await flushUi(40);
    expect(container.querySelector('[data-testid="deliverable-peek-panel"]')).not.toBeNull();

    await clickNavTab(container, '资料');
    const docBBtn2 = container.querySelector(
      '[data-testid="doc-tree-item-deliverables/person-he/分项粗估回复.md"]'
    ) as HTMLButtonElement;
    await act(async () => {
      docBBtn2.click();
    });
    await flushUi(40);

    const delDocBBtn = container.querySelector(
      '[data-testid="docs-deliverable-editor"] [data-testid="delete-deliverable-btn"]'
    ) as HTMLButtonElement;
    await act(async () => {
      delDocBBtn.click();
    });
    const confirmDelDocBBtn = container.querySelector(
      '[data-testid="docs-deliverable-editor"] [data-testid="confirm-delete-deliverable-btn"]'
    ) as HTMLButtonElement;
    await act(async () => {
      confirmDelDocBBtn.click();
    });
    await flushUi(40);
    expect(container.querySelector('[data-testid="side-peek-drawer"]')).toBeNull();
  });

  it('imports local .txt file via AddSourceModal, resets unfinished draft across project switch, and formats 409 overwrite conflicts', async () => {
    const baseImpl = fetchMock.getMockImplementation()!;
    fetchMock.mockImplementation(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = typeof input === 'string' ? input : input.toString();
      const method = (init?.method ?? 'GET').toUpperCase();
      if (url === '/api/projects/CT-26114/docs' && method === 'PUT') {
        const body = JSON.parse(String(init?.body ?? '{}')) as { path: string; content: string };
        if (body.path === 'sources/2026-12-22_现场录音转写.md') {
          return jsonResponse(
            {
              error: {
                code: 'evidence_broken',
                message: 'quote "我都没听过十六万" no longer found in source',
              },
            },
            409
          );
        }
      }
      return baseImpl(input, init);
    });

    await act(async () => {
      root.render(<App />);
    });
    await flushUi(40);

    const addSourceBtn = Array.from(container.querySelectorAll('button')).find((b) =>
      b.textContent?.includes('添加资料')
    ) as HTMLButtonElement;
    await act(async () => {
      addSourceBtn.click();
    });
    await flushUi(20);

    const filenameInput0 = document.getElementById('add-source-filename') as HTMLInputElement;
    const contentInput0 = document.getElementById('add-source-content') as HTMLTextAreaElement;
    await act(async () => {
      setInputValue(filenameInput0, '2026-12-22_现场录音转写.md');
      setInputValue(contentInput0, '篡改后的正文');
    });
    const overwriteBox = document.querySelector(
      '[data-testid="confirm-overwrite-source"]'
    ) as HTMLInputElement;
    await act(async () => {
      overwriteBox.click();
    });
    const overwriteSaveBtn = Array.from(document.querySelectorAll('button')).find((b) =>
      b.textContent?.includes('确认覆盖并保存')
    ) as HTMLButtonElement;
    await act(async () => {
      overwriteSaveBtn.click();
    });
    await flushUi(30);
    expect(document.querySelector('[data-testid="add-source-error-banner"]')?.textContent).toContain(
      '会破坏现有原文证据引用（409）'
    );

    await act(async () => {
      window.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }));
    });
    await flushUi(20);

    const proj2Btn = container.querySelector(
      'button[data-project-id="CT-26110"]'
    ) as HTMLButtonElement;
    await act(async () => {
      proj2Btn.click();
    });
    await flushUi(40);

    await act(async () => {
      addSourceBtn.click();
    });
    await flushUi(20);
    expect((document.getElementById('add-source-filename') as HTMLInputElement).value).toBe('');
    expect((document.getElementById('add-source-content') as HTMLTextAreaElement).value).toBe('');

    await act(async () => {
      window.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }));
    });
    await flushUi(20);

    const proj1Btn = container.querySelector(
      'button[data-project-id="CT-26114"]'
    ) as HTMLButtonElement;
    await act(async () => {
      proj1Btn.click();
    });
    await flushUi(40);

    const collapseRightBtn = container.querySelector(
      'button[aria-label="收起 AI 助手"]'
    ) as HTMLButtonElement;
    await act(async () => {
      collapseRightBtn.click();
    });
    expect(container.querySelector('[data-testid="right-copilot-shell"]')).toBeNull();

    await act(async () => {
      addSourceBtn.click();
    });
    await flushUi(20);

    const dropzone = document.querySelector('[data-testid="add-source-dropzone"]')!;
    const txtFile = new File(['客户微信补充：水深实测为 11 米。'], '2026-12-23_微信补充.txt', {
      type: 'text/plain',
    });
    await act(async () => {
      const dropEvent = new Event('drop', { bubbles: true, cancelable: true }) as DragEvent;
      Object.defineProperty(dropEvent, 'dataTransfer', {
        value: { files: [txtFile] },
      });
      dropzone.dispatchEvent(dropEvent);
    });
    await flushUi(30);

    const filenameInput = document.getElementById('add-source-filename') as HTMLInputElement;
    const contentInput = document.getElementById('add-source-content') as HTMLTextAreaElement;
    expect(filenameInput.value).toBe('2026-12-23_微信补充.md');
    expect(contentInput.value).toContain('水深实测为 11 米');

    const syncBtn = Array.from(document.querySelectorAll('button')).find((b) =>
      b.textContent?.includes('保存并让助手同步项目')
    ) as HTMLButtonElement;
    await act(async () => {
      syncBtn.click();
    });
    await flushUi(40);

    expect(docs['sources/2026-12-23_微信补充.md']).toContain('水深实测为 11 米');
    expect(runPrompts).toHaveLength(1);
    expect(runPrompts[0]).toContain('sources/2026-12-23_微信补充.md');
    expect(container.querySelector('[data-testid="right-copilot-shell"]')).not.toBeNull();
  });

  it('serializes concurrent board & SidePeek mutations and preserves user lock and transfer flags', async () => {
    let releaseFirstPut: (() => void) | null = null;
    let releaseTransfer: (() => void) | null = null;
    let putCallIndex = 0;

    const baseImpl = fetchMock.getMockImplementation()!;
    fetchMock.mockImplementation(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = typeof input === 'string' ? input : input.toString();
      const method = (init?.method ?? 'GET').toUpperCase();
      if (url === '/api/projects/CT-26114/board' && method === 'PUT') {
        putCallIndex += 1;
        if (putCallIndex === 1) {
          return new Promise<Response>((resolve) => {
            releaseFirstPut = () => {
              void Promise.resolve(baseImpl(input, init)).then(resolve);
            };
          });
        }
      }
      if (url === '/api/projects/CT-26114/board/bi-cross/transfer' && method === 'POST') {
        return new Promise<Response>((resolve) => {
          releaseTransfer = () => {
            void Promise.resolve(baseImpl(input, init)).then(resolve);
          };
        });
      }
      return baseImpl(input, init);
    });

    await act(async () => {
      root.render(<App />);
    });
    await flushUi(40);

    const openItemB = Array.from(
      container.querySelectorAll('[data-testid="board-card-bi-todo-late"] button')
    ).find((b) => b.textContent?.includes('回复贺旭分项粗估')) as HTMLButtonElement;
    await act(async () => {
      openItemB.click();
    });
    await flushUi(30);

    const resolveAOnBoard = container.querySelector(
      '[data-testid="resolve-item-bi-blocked"]'
    ) as HTMLButtonElement;
    await act(async () => {
      resolveAOnBoard.click();
    });
    await flushUi(15);
    expect(releaseFirstPut).not.toBeNull();

    const resolveBInPeek = Array.from(
      container.querySelectorAll('[data-testid="board-item-peek-panel"] button')
    ).find((b) => b.textContent?.includes('标记已解决')) as HTMLButtonElement;
    await act(async () => {
      resolveBInPeek.click();
    });
    await flushUi(15);
    expect(putCallIndex).toBe(1);

    await act(async () => {
      releaseFirstPut!();
    });
    await flushUi(60);

    const itemA = state.board.items.find((it) => it.id === 'bi-blocked')!;
    const itemB = state.board.items.find((it) => it.id === 'bi-todo-late')!;
    expect(itemA.column).toBe('resolved');
    expect(itemA.resolved_by_user).toBe(true);
    expect(itemB.column).toBe('resolved');
    expect(itemB.resolved_by_user).toBe(true);

    const transferBtn = container.querySelector(
      '[data-testid="transfer-item-bi-cross"]'
    ) as HTMLButtonElement;
    await act(async () => {
      transferBtn.click();
    });
    await flushUi(15);
    expect(releaseTransfer).not.toBeNull();

    const resolveEarly = container.querySelector(
      '[data-testid="resolve-item-bi-todo-early"]'
    ) as HTMLButtonElement;
    await act(async () => {
      resolveEarly.click();
    });
    await flushUi(15);

    await act(async () => {
      releaseTransfer!();
    });
    await flushUi(60);

    expect(state.board.items.find((it) => it.id === 'bi-cross')?.cross_project?.transferred).toBe(
      true
    );
    expect(state.board.items.find((it) => it.id === 'bi-todo-early')?.column).toBe('resolved');
  });

  it('preserves concurrent user lock when editing board item title and blocks conflicting column edits', async () => {
    await act(async () => {
      root.render(<App />);
    });
    await flushUi(40);

    const openBlockedBtn = Array.from(
      container.querySelectorAll('[data-testid="board-card-bi-blocked"] button')
    ).find((b) => b.textContent?.includes('核实进水口真实水深')) as HTMLButtonElement;
    await act(async () => {
      openBlockedBtn.click();
    });
    await flushUi(30);

    await act(async () => {
      (container.querySelector('[data-testid="edit-board-item-btn"]') as HTMLButtonElement).click();
    });
    const titleInput = document.getElementById('edit-board-title') as HTMLInputElement;
    await act(async () => {
      setInputValue(titleInput, '核实进水口真实水深（标题微调）');
    });

    await act(async () => {
      (container.querySelector('[data-testid="resolve-item-bi-blocked"]') as HTMLButtonElement).click();
    });
    await flushUi(40);
    expect(state.board.items.find((it) => it.id === 'bi-blocked')?.resolved_by_user).toBe(true);

    await act(async () => {
      (container.querySelector('[data-testid="save-board-item-btn"]') as HTMLButtonElement).click();
    });
    await flushUi(40);

    const saved = state.board.items.find((it) => it.id === 'bi-blocked')!;
    expect(saved.title).toBe('核实进水口真实水深（标题微调）');
    expect(saved.column).toBe('resolved');
    expect(saved.resolved_by_user).toBe(true);

    await act(async () => {
      (container.querySelector('[data-testid="edit-board-item-btn"]') as HTMLButtonElement).click();
    });
    const colSelect = document.getElementById('edit-board-col') as HTMLSelectElement;
    await act(async () => {
      colSelect.value = 'blocked';
      colSelect.dispatchEvent(new Event('change', { bubbles: true }));
    });
    await act(async () => {
      (container.querySelector('[data-testid="reopen-item-bi-blocked"]') as HTMLButtonElement).click();
    });
    await flushUi(40);

    await act(async () => {
      (container.querySelector('[data-testid="save-board-item-btn"]') as HTMLButtonElement).click();
    });
    await flushUi(30);
    expect(container.querySelector('[data-testid="board-item-peek-panel"]')?.textContent).toContain(
      '以下字段已在后台更新'
    );
    expect(state.board.items.find((it) => it.id === 'bi-blocked')?.column).toBe('todo');
  });

  it('merges background-added person redlines on edit and serializes quick-boundary with person deletion', async () => {
    let releaseFirstPeoplePut: (() => void) | null = null;
    let peoplePutCount = 0;

    const baseImpl = fetchMock.getMockImplementation()!;
    fetchMock.mockImplementation(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = typeof input === 'string' ? input : input.toString();
      const method = (init?.method ?? 'GET').toUpperCase();
      if (url === '/api/projects/CT-26114/people' && method === 'PUT') {
        peoplePutCount += 1;
        if (peoplePutCount === 2) {
          return new Promise<Response>((resolve) => {
            releaseFirstPeoplePut = () => {
              void Promise.resolve(baseImpl(input, init)).then(resolve);
            };
          });
        }
      }
      return baseImpl(input, init);
    });

    await act(async () => {
      root.render(<App />);
    });
    await flushUi(40);
    await clickNavTab(container, '人物');

    const editQiuBtn = container.querySelector(
      '[data-testid="edit-person-person-qiu"]'
    ) as HTMLButtonElement;
    await act(async () => {
      editQiuBtn.click();
    });
    await flushUi(20);

    state.people.people[0].boundaries.push({
      id: 'rule-qiu-sse',
      level: 'redline',
      content: 'SSE 后台新增红线：严禁外传内部底价',
    });
    await act(async () => {
      MockEventSource.instances[0].emit({
        project_id: 'CT-26114',
        seq: 10,
        type: 'action.updated',
        timestamp: '2026-12-23T11:00:00Z',
        session_id: 'sess-26114',
        run_id: 'run-sse',
        step_no: 1,
        data: {
          action_id: 'act-1',
          action_index: 0,
          tool_use_id: 'tu-1',
          tool_name: 'write_file',
          resolved_target: 'people.json',
          side_effect: true,
          state: 'ACCEPTED',
        },
      });
    });
    await flushUi(220);

    const titleInput = document.getElementById('person-form-title') as HTMLInputElement;
    await act(async () => {
      setInputValue(titleInput, '运行中心主任');
    });
    const submitBtn = document.querySelector(
      '[data-testid="save-person-submit-btn"]'
    ) as HTMLButtonElement;
    await act(async () => {
      submitBtn.click();
    });
    await flushUi(40);

    const updatedQiu = state.people.people.find((p) => p.id === 'person-qiu')!;
    expect(updatedQiu.title).toBe('运行中心主任');
    expect(updatedQiu.boundaries.some((b) => b.id === 'rule-qiu-sse')).toBe(true);

    const quickAddTrigger = Array.from(
      container.querySelectorAll('[data-testid="person-card-person-qiu"] button')
    ).find((b) => b.textContent?.includes('添加边界')) as HTMLButtonElement;
    await act(async () => {
      quickAddTrigger.click();
    });
    const quickRuleInput = container.querySelector(
      'textarea[aria-label="新个人沟通边界内容"]'
    ) as HTMLTextAreaElement;
    await act(async () => {
      setInputValue(quickRuleInput, '严禁周末电话打扰');
    });
    const saveQuickBtn = Array.from(
      container.querySelectorAll('[data-testid="person-card-person-qiu"] button')
    ).find((b) => b.textContent?.includes('保存边界')) as HTMLButtonElement;
    await act(async () => {
      saveQuickBtn.click();
    });
    await flushUi(15);
    expect(releaseFirstPeoplePut).not.toBeNull();

    const selectHeBtn = container.querySelector(
      '[data-testid="person-list-item-person-he"]'
    ) as HTMLButtonElement;
    await act(async () => {
      selectHeBtn.click();
    });
    await flushUi(15);

    const deleteHeBtn = container.querySelector(
      '[data-testid="delete-person-person-he"]'
    ) as HTMLButtonElement;
    await act(async () => {
      deleteHeBtn.click();
    });
    const confirmDeleteHeBtn = container.querySelector(
      '[data-testid="confirm-delete-person-person-he"]'
    ) as HTMLButtonElement;
    await act(async () => {
      confirmDeleteHeBtn.click();
    });
    await flushUi(15);

    await act(async () => {
      releaseFirstPeoplePut!();
    });
    await flushUi(60);

    expect(state.people.people.some((p) => p.id === 'person-he')).toBe(false);
    expect(
      state.people.people
        .find((p) => p.id === 'person-qiu')
        ?.boundaries.some((b) => b.content === '严禁周末电话打扰')
    ).toBe(true);
  });

  it('guards AddSourceModal against stale async file imports across project switches and preserves draft on cursor_evicted resync', async () => {
    await act(async () => {
      root.render(<App />);
    });
    await flushUi(40);

    const addSourceBtn = Array.from(container.querySelectorAll('button')).find((b) =>
      b.textContent?.includes('添加资料')
    ) as HTMLButtonElement;
    await act(async () => {
      addSourceBtn.click();
    });
    await flushUi(20);

    let resolveFileText: ((text: string) => void) | null = null;
    const slowFile = new File(['unused'], '项目A绝密纪要.txt', { type: 'text/plain' });
    Object.defineProperty(slowFile, 'text', {
      value: () =>
        new Promise<string>((resolve) => {
          resolveFileText = resolve;
        }),
    });

    const dropzone = document.querySelector('[data-testid="add-source-dropzone"]')!;
    await act(async () => {
      const dropEvent = new Event('drop', { bubbles: true, cancelable: true }) as DragEvent;
      Object.defineProperty(dropEvent, 'dataTransfer', {
        value: { files: [slowFile] },
      });
      dropzone.dispatchEvent(dropEvent);
    });
    await flushUi(10);
    expect(resolveFileText).not.toBeNull();

    await act(async () => {
      window.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }));
    });
    await flushUi(15);

    const proj2Btn = container.querySelector(
      'button[data-project-id="CT-26110"]'
    ) as HTMLButtonElement;
    await act(async () => {
      proj2Btn.click();
    });
    await flushUi(40);

    await act(async () => {
      addSourceBtn.click();
    });
    await flushUi(20);

    await act(async () => {
      resolveFileText!('来自 CT-26114 的迟到文件内容');
    });
    await flushUi(30);

    const nameInput = document.getElementById('add-source-filename') as HTMLInputElement;
    const contentInput = document.getElementById('add-source-content') as HTMLTextAreaElement;
    expect(nameInput.value).toBe('');
    expect(contentInput.value).toBe('');

    await act(async () => {
      setInputValue(nameInput, '北洄河现场补充.md');
      setInputValue(contentInput, '尚未提交的北洄河正文');
    });

    await act(async () => {
      MockEventSource.instances[0].emit({
        seq: 0,
        type: 'resync_required',
        timestamp: '2026-12-23T11:10:00Z',
        resync: {
          reason: 'cursor_evicted',
          requested_after_seq: 1,
          latest_seq: 100,
          oldest_buffered_seq: 50,
        },
      });
    });
    await flushUi(40);
    expect(nameInput.value).toBe('北洄河现场补充.md');
    expect(contentInput.value).toBe('尚未提交的北洄河正文');

    await act(async () => {
      MockEventSource.instances[0].emit({
        seq: 0,
        type: 'resync_required',
        timestamp: '2026-12-23T11:11:00Z',
        resync: {
          reason: 'server_restarted',
          requested_after_seq: 100,
          latest_seq: 0,
          oldest_buffered_seq: 0,
        },
      });
    });
    await flushUi(40);
    expect(nameInput.value).toBe('');
    expect(contentInput.value).toBe('');
  });

  it('discards stale deliverable review after save and marks dirty deliverable draft as pending review', async () => {
    let releaseStaleReview: (() => void) | null = null;
    const passedAudit: FirewallAuditRecord = {
      checked_at: '2026-12-23T09:10:00Z',
      recipient_id: 'person-qiu',
      passed: true,
      checks: [
        {
          rule_id: 'gr-no-16w',
          rule_summary: '未提及 16 万口头估价',
          passed: true,
        },
      ],
    };

    const baseImpl = fetchMock.getMockImplementation()!;
    fetchMock.mockImplementation(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = typeof input === 'string' ? input : input.toString();
      const method = (init?.method ?? 'GET').toUpperCase();
      if (url === '/api/projects/CT-26114/deliverables/review' && method === 'POST') {
        return new Promise<Response>((resolve) => {
          releaseStaleReview = () => {
            resolve(jsonResponse({ audit: structuredClone(passedAudit) }));
          };
        });
      }
      return baseImpl(input, init);
    });

    await act(async () => {
      root.render(<App />);
    });
    await flushUi(40);

    const openPill = container.querySelector(
      '[data-testid="deliverable-pill-bi-todo-early"]'
    ) as HTMLButtonElement;
    await act(async () => {
      openPill.click();
    });
    await flushUi(40);

    await act(async () => {
      (
        container.querySelector(
          '[data-testid="deliverable-peek-panel"] [data-testid="review-deliverable-btn"]'
        ) as HTMLButtonElement
      ).click();
    });
    await flushUi(15);
    expect(releaseStaleReview).not.toBeNull();

    await act(async () => {
      window.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }));
    });
    await flushUi(20);
    await act(async () => {
      openPill.click();
    });
    await flushUi(40);

    await act(async () => {
      (
        container.querySelector(
          '[data-testid="deliverable-peek-panel"] [data-testid="edit-deliverable-btn"]'
        ) as HTMLButtonElement
      ).click();
    });
    const editor = container.querySelector(
      '[data-testid="deliverable-peek-panel"] textarea[aria-label="交付草稿 Markdown 正文"]'
    ) as HTMLTextAreaElement;
    await act(async () => {
      setInputValue(editor, '# 复查配合清单\n\n未保存的新草稿内容，包含 16 万。');
    });

    const headerText =
      container.querySelector('[data-testid="deliverable-audit-header"]')?.textContent ?? '';
    expect(headerText).toContain('待审校');
    expect(headerText).not.toContain('已过审');
    expect(
      container.querySelector('[data-testid="deliverable-audit-summary"]')?.textContent
    ).toContain('上一已保存版本审校记录');

    await act(async () => {
      (
        container.querySelector(
          '[data-testid="deliverable-peek-panel"] [data-testid="save-deliverable-btn"]'
        ) as HTMLButtonElement
      ).click();
    });
    await flushUi(40);

    await act(async () => {
      releaseStaleReview!();
    });
    await flushUi(40);

    expect(
      container
        .querySelector('[data-testid="deliverable-pill-bi-todo-early"] [data-firewall-state]')
        ?.getAttribute('data-firewall-state')
    ).toBe('unreviewed');
    expect(
      container.querySelector('[data-testid="deliverable-peek-panel"]')?.textContent
    ).toContain('待审校');
    expect(container.textContent).not.toContain('防火墙审校已通过');
  });

  it('serializes project PATCH with card-update decision, clears evidence on conflict person change, protects late deletes, and sorts ISO/Chinese DDL times', async () => {
    state.board.items.push(
      {
        id: 'bi-ddl-1500',
        title: 'DDL 15:00',
        description: '下午三点',
        column: 'todo',
        deadline: '2026-12-25 15:00',
      },
      {
        id: 'bi-ddl-1800',
        title: 'DDL 18:00',
        description: 'ISO 晚上六点',
        column: 'todo',
        deadline: '2026-12-25T18:00:00+08:00',
      },
      {
        id: 'bi-ddl-0700',
        title: 'DDL 07:00',
        description: 'ISO 早上七点',
        column: 'todo',
        deadline: '2026-12-25T07:00:00+08:00',
      },
      {
        id: 'bi-ddl-0800',
        title: 'DDL 08:00',
        description: '中文早上八点',
        column: 'todo',
        deadline: '2026年12月25日 08:00',
      }
    );
    state.sources.push({
      rel_path: 'sources/2026-12-23_临时草记.md',
      size_bytes: 32,
      lines: 1,
      updated_at: '2026-12-23T08:00:00Z',
    });
    docs['sources/2026-12-23_临时草记.md'] = '临时备忘，无任何证据引用。';

    let releaseMetaPatch: (() => void) | null = null;
    let releaseSourceDelete: (() => void) | null = null;
    let releaseBoardDelete: (() => void) | null = null;

    const baseImpl = fetchMock.getMockImplementation()!;
    fetchMock.mockImplementation(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = typeof input === 'string' ? input : input.toString();
      const method = (init?.method ?? 'GET').toUpperCase();
      if (url === '/api/projects/CT-26114' && method === 'PATCH') {
        const body = JSON.parse(String(init?.body ?? '{}')) as PatchProjectRequest;
        if (body.stage === '并发新阶段') {
          return new Promise<Response>((resolve) => {
            releaseMetaPatch = () => {
              void Promise.resolve(baseImpl(input, init)).then(resolve);
            };
          });
        }
      }
      if (
        url.startsWith('/api/projects/CT-26114/docs') &&
        url.includes(encodeURIComponent('sources/2026-12-23_临时草记.md')) &&
        method === 'DELETE'
      ) {
        return new Promise<Response>((resolve) => {
          releaseSourceDelete = () => {
            void Promise.resolve(baseImpl(input, init)).then(resolve);
          };
        });
      }
      if (url === '/api/projects/CT-26114/board' && method === 'PUT') {
        const body = JSON.parse(String(init?.body ?? '{}')) as BoardFile;
        if (!body.items.some((it) => it.id === 'bi-ddl-1500')) {
          return new Promise<Response>((resolve) => {
            releaseBoardDelete = () => {
              void Promise.resolve(baseImpl(input, init)).then(resolve);
            };
          });
        }
      }
      if (url === '/api/company/manual' && method === 'GET') {
        return jsonResponse({
          path: 'company/product-manual.md',
          content: '# 公司产品手册',
          version: 'sha256:m',
        });
      }
      return baseImpl(input, init);
    });

    await act(async () => {
      root.render(<App />);
    });
    await flushUi(40);

    const todoCards = Array.from(
      container.querySelectorAll('[data-testid="board-column-todo"] [data-testid^="board-card-"]')
    ).map((el) => el.getAttribute('data-testid'));
    const ddlSubset = todoCards.filter((id) => id?.startsWith('board-card-bi-ddl-'));
    expect(ddlSubset).toEqual([
      'board-card-bi-ddl-0700',
      'board-card-bi-ddl-0800',
      'board-card-bi-ddl-1500',
      'board-card-bi-ddl-1800',
    ]);

    await clickNavTab(container, '项目卡');

    await act(async () => {
      (
        container.querySelector('[data-testid="edit-project-basics-btn"]') as HTMLButtonElement
      ).click();
    });
    await act(async () => {
      setInputValue(document.getElementById('proj-edit-stage') as HTMLInputElement, '并发新阶段');
    });
    const saveBasicsBtn = Array.from(
      container.querySelectorAll('[data-testid="project-basics-section"] button')
    ).find((b) => b.textContent?.includes('保存基础信息')) as HTMLButtonElement;
    await act(async () => {
      saveBasicsBtn.click();
    });
    await flushUi(15);
    expect(releaseMetaPatch).not.toBeNull();

    await act(async () => {
      (
        container.querySelector('[data-testid="confirm-update-cu-budget"]') as HTMLButtonElement
      ).click();
    });
    await flushUi(15);

    await act(async () => {
      releaseMetaPatch!();
    });
    await flushUi(60);

    expect(
      container
        .querySelector('[data-testid="card-update-cu-budget"]')
        ?.getAttribute('data-update-status')
    ).toBe('confirmed');
    expect(container.querySelector('[data-testid="dismiss-update-cu-budget"]')).toBeNull();

    const editConflictBtn = Array.from(
      container.querySelectorAll('[data-testid="conflicts-section"] button')
    ).find((b) => b.getAttribute('aria-label')?.startsWith('编辑分歧')) as HTMLButtonElement;
    await act(async () => {
      editConflictBtn.click();
    });
    const personSelect = container.querySelector(
      'select[aria-label="立场 1 干系人"]'
    ) as HTMLSelectElement;
    await act(async () => {
      personSelect.value = 'person-he';
      personSelect.dispatchEvent(new Event('change', { bubbles: true }));
    });
    expect(container.textContent).toContain('自动清空原说话人引用');
    const saveConflictBtn = Array.from(
      container.querySelectorAll('[data-testid="conflicts-section"] button')
    ).find((b) => b.textContent?.includes('保存分歧')) as HTMLButtonElement;
    await act(async () => {
      saveConflictBtn.click();
    });
    await flushUi(40);
    expect(state.project.conflicts[0].sides[0].person_id).toBe('person-he');
    expect(state.project.conflicts[0].sides[0].evidence).toEqual([]);

    await clickNavTab(container, '资料');
    await act(async () => {
      (
        container.querySelector(
          '[data-testid="doc-tree-item-sources/2026-12-23_临时草记.md"]'
        ) as HTMLButtonElement
      ).click();
    });
    await flushUi(40);
    await act(async () => {
      (container.querySelector('[data-testid="delete-source-btn"]') as HTMLButtonElement).click();
    });
    await act(async () => {
      (
        container.querySelector('[data-testid="confirm-delete-source-btn"]') as HTMLButtonElement
      ).click();
    });
    await flushUi(15);
    expect(releaseSourceDelete).not.toBeNull();

    await act(async () => {
      (
        container.querySelector(
          '[data-testid="doc-tree-item-sources/2026-12-22_现场录音转写.md"]'
        ) as HTMLButtonElement
      ).click();
    });
    await flushUi(40);
    await act(async () => {
      (container.querySelector('[data-testid="edit-source-btn"]') as HTMLButtonElement).click();
    });
    const sourceTextarea = container.querySelector(
      'textarea[aria-label="原始资料 Markdown 正文"]'
    ) as HTMLTextAreaElement;
    await act(async () => {
      setInputValue(sourceTextarea, '正在编辑的录音转写未保存正文');
    });

    await act(async () => {
      releaseSourceDelete!();
    });
    await flushUi(40);
    expect(
      (
        container.querySelector(
          'textarea[aria-label="原始资料 Markdown 正文"]'
        ) as HTMLTextAreaElement
      )?.value
    ).toBe('正在编辑的录音转写未保存正文');

    await clickNavTab(container, '推进看板');
    const openDdlItem = Array.from(
      container.querySelectorAll('[data-testid="board-card-bi-ddl-1500"] button')
    ).find((b) => b.textContent?.includes('DDL 15:00')) as HTMLButtonElement;
    await act(async () => {
      openDdlItem.click();
    });
    await flushUi(30);
    const delItemBtn = Array.from(
      container.querySelectorAll('[data-testid="board-item-peek-panel"] button')
    ).find((b) => b.getAttribute('aria-label') === '删除事项') as HTMLButtonElement;
    await act(async () => {
      delItemBtn.click();
    });
    const confirmDelItemBtn = Array.from(
      container.querySelectorAll('[data-testid="board-item-peek-panel"] button')
    ).find((b) => b.textContent?.includes('确认删除')) as HTMLButtonElement;
    await act(async () => {
      confirmDelItemBtn.click();
    });
    await flushUi(15);
    expect(releaseBoardDelete).not.toBeNull();

    const proj2Btn = container.querySelector(
      'button[data-project-id="CT-26110"]'
    ) as HTMLButtonElement;
    await act(async () => {
      proj2Btn.click();
    });
    await flushUi(40);
    const manualBtn = Array.from(container.querySelectorAll('button')).find((b) =>
      b.textContent?.includes('公司产品手册')
    ) as HTMLButtonElement;
    await act(async () => {
      manualBtn.click();
    });
    await flushUi(40);
    expect(document.querySelector('[data-testid="doc-modal-dialog"]')).not.toBeNull();

    await act(async () => {
      releaseBoardDelete!();
    });
    await flushUi(40);
    expect(document.querySelector('[data-testid="doc-modal-dialog"]')).not.toBeNull();
  });

  it('wraps full deadlines and places personal boundaries before general role tips', async () => {
    state.board.items[0].deadline =
      '2026-12-25 12:00 前向客户与代理同步最终水深测量基准和初步排期判断';

    await act(async () => {
      root.render(<App />);
    });
    await flushUi(40);

    const blockedCard = container.querySelector('[data-testid="board-card-bi-blocked"]')!;
    const ddlEl = Array.from(blockedCard.querySelectorAll('span')).find(
      (el) => el.textContent === `截止 ${state.board.items[0].deadline}`
    )!;
    expect(ddlEl.parentElement?.className).toContain('max-w-full');
    expect(ddlEl.className).toContain('min-w-0');
    expect(ddlEl.className).toContain('wrap-anywhere');
    expect(ddlEl.closest('.truncate')).toBeNull();

    // Switch to PeopleView and verify Master-Detail split layout & selection
    await clickNavTab(container, '人物');
    expect(container.querySelector('[data-testid="people-directory"]')).not.toBeNull();
    expect(container.querySelector('[data-testid="people-detail-pane"]')).not.toBeNull();
    // First person (邱主任) is auto-selected by default
    expect(
      container.querySelector('[data-testid="person-card-person-qiu"]')
    ).not.toBeNull();
    expect(container.querySelector('[data-testid="person-card-person-he"]')).toBeNull();

    const personRedlineBadge = Array.from(
      container.querySelectorAll('[data-testid="people-detail-pane"] [data-slot="badge"]')
    ).find((el) => el.textContent?.includes('REDLINE'));
    expect(personRedlineBadge).toBeDefined();
    expect(personRedlineBadge?.className).toContain('shrink-0');
    const profile = container.querySelector('[data-testid="people-detail-pane"]')!;
    expect(profile.textContent!.indexOf('REDLINE')).toBeLessThan(profile.textContent!.indexOf('核心关注点'));
    expect(profile.querySelector('details')?.open).toBe(false);

    // Selecting second person switches right detail pane
    const heItem = container.querySelector(
      '[data-testid="person-list-item-person-he"]'
    ) as HTMLButtonElement;
    await act(async () => {
      heItem.click();
    });
    await flushUi(20);
    expect(container.querySelector('[data-testid="person-card-person-he"]')).not.toBeNull();
    expect(
      container.querySelector('[data-testid="people-detail-pane"]')?.textContent
    ).toContain('分项粗估回复.md');
  });

  it('opens board detail when clicking card body, preserves inner button propagation guards, uses 已解决 copy, and prevents REDLINE shrinking', async () => {
    state.board.items.push({
      id: 'bi-resolved-note',
      title: '确认周四短会是否需要到场',
      description: '已由业主回复确认。',
      column: 'resolved',
      resolution_note: '邱主任微信确认无需前往，只需周三下午前直发资料清单即可。',
      raised_evidence: [{ source_path: 'sources/note.md', quote: '实际水深尚未核实' }],
    });

    await act(async () => {
      root.render(<App />);
    });
    await flushUi(40);

    const resolvedCol = container.querySelector('[data-testid="board-column-resolved"]')!;
    expect(resolvedCol.textContent).toContain('已解决');
    expect(resolvedCol.textContent).not.toContain('已消解');
    expect(resolvedCol.textContent).toContain('解决说明：');

    const resolvedCard = container.querySelector('[data-testid="board-card-bi-resolved-note"]')!;
    const noteParagraph = Array.from(resolvedCard.querySelectorAll('p')).find((p) =>
      p.textContent?.includes('解决说明：')
    );
    expect(noteParagraph?.textContent).toContain('只需周三下午前直发资料清单即可。');
    expect(noteParagraph?.className).toContain('wrap-anywhere');
    expect(noteParagraph?.className).not.toContain('line-clamp');
    expect(noteParagraph?.parentElement?.className).not.toContain('line-clamp-2');

    // Clicking card description body opens BoardItemPeekPanel
    const blockedCard = container.querySelector('[data-testid="board-card-bi-blocked"]')!;
    const cardDesc = blockedCard.querySelector('p') as HTMLParagraphElement;
    await act(async () => {
      cardDesc.click();
    });
    await flushUi(30);
    expect(container.querySelector('[data-testid="board-item-peek-panel"]')).not.toBeNull();
    expect(container.querySelector('[data-testid="board-item-peek-panel"]')?.textContent).toContain(
      '核实进水口真实水深'
    );

    // Clicking inner evidence button opens evidence viewer instead of BoardItemPeekPanel
    const quoteTrigger = blockedCard.querySelector(
      '[data-testid="evidence-quote-trigger"]'
    ) as HTMLButtonElement;
    await act(async () => {
      quoteTrigger.click();
    });
    await flushUi(30);
    expect(container.querySelector('[data-testid="source-quote-viewer"]')).not.toBeNull();
    expect(container.querySelector('[data-testid="board-item-peek-panel"]')).toBeNull();

    // REDLINE badge in ProjectCardView carries shrink-0 so long rules never clip it
    await clickNavTab(container, '项目卡');
    const redlineBadge = Array.from(
      container.querySelectorAll('[data-testid="guardrails-section"] [data-slot="badge"]')
    ).find((el) => el.textContent?.includes('REDLINE'));
    expect(redlineBadge).toBeDefined();
    expect(redlineBadge?.className).toContain('shrink-0');
  });
});
