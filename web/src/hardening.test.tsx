import { act } from 'react';
import { createRoot, type Root } from 'react-dom/client';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { ApiError, apiClient } from './api/client';
import type {
  ModelsResponse,
  PatchProjectRequest,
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

  emitOpen() {
    this.readyState = MockEventSource.OPEN;
    this.onopen?.(new Event('open'));
  }

  emitError(nextReadyState = MockEventSource.CONNECTING) {
    this.readyState = nextReadyState;
    this.onerror?.(new Event('error'));
  }

  close() {
    this.readyState = MockEventSource.CLOSED;
  }
}

const PROJECTS: ProjectListResponse = {
  projects: [
    {
      id: 'CT-26114',
      name: '砚湖大坝检查',
      client_org: '砚湖水库运行中心',
      status: 'active',
      stage: '需求对齐',
      summary: '初始摘要',
    },
    {
      id: 'CT-26110',
      name: '北洄河桥梁巡查',
      client_org: '北洄河道处',
      status: 'active',
      stage: '样片确认',
      summary: '桥梁项目摘要',
    },
  ],
};

const MODELS: ModelsResponse = {
  default_model: 'gemini/gemini-helium',
  firewall_model: 'gemini/gemini-helium',
  models: [
    {
      ref: 'gemini/gemini-helium',
      provider_id: 'gemini',
      model_id: 'gemini-helium',
      display_name: 'Gemini Helium',
      is_default: true,
      is_firewall: true,
      supports_thinking: true,
      supports_tools: true,
    },
  ],
};

function makeDetail(id: string, overrides?: Partial<ProjectDetailResponse>): ProjectDetailResponse {
  const base: ProjectDetailResponse = {
    project: {
      id,
      name: id === 'CT-26114' ? '砚湖大坝检查' : '北洄河桥梁巡查',
      client_org: id === 'CT-26114' ? '砚湖水库运行中心' : '北洄河道处',
      status: 'active',
      stage: id === 'CT-26114' ? '需求对齐' : '样片确认',
      summary: id === 'CT-26114' ? '初始摘要' : '桥梁项目摘要',
      workstreams: [],
      card_updates:
        id === 'CT-26114'
          ? [
              {
                id: 'cu-1',
                field: '预算',
                old_value: '16万',
                new_value: '待核',
                reason: '需核实',
                status: 'pending',
                evidence: [],
              },
            ]
          : [],
      conflicts: [],
      guardrails: [],
    },
    people: {
      people: [
        {
          id: 'person-qiu',
          name: '邱主任',
          org: '砚湖水库运行中心',
          role: 'client_decision',
          concerns: [],
          boundaries: [],
        },
        {
          id: 'person-he',
          name: '贺旭',
          org: '沅砺工程',
          role: 'channel_partner',
          concerns: [],
          boundaries: [],
        },
      ],
    },
    board: {
      items:
        id === 'CT-26114'
          ? [
              {
                id: 'bi-pm',
                title: '下午三点事项',
                description: '下午3点截止',
                column: 'todo',
                deadline: '2026年12月25日下午3:00',
              },
              {
                id: 'bi-am',
                title: '上午九点事项',
                description: '上午9点截止',
                column: 'todo',
                deadline: '2026年12月25日上午9:00',
              },
              {
                id: 'bi-eve',
                title: '晚上八点事项',
                description: '晚上8点截止',
                column: 'todo',
                deadline: '2026年12月25日晚上8:00',
              },
            ]
          : [],
    },
    audits: {
      records: {
        'deliverables/person-qiu/清单.md': {
          checked_at: '2026-12-25T10:00:00Z',
          recipient_id: 'person-qiu',
          passed: true,
          stale: true,
          stale_reason: '该接收人沟通边界已变更，需重新审校',
          checks: [{ rule_id: 'r1', rule_summary: '红线核查', passed: true }],
        },
      },
    },
    last_diff: null,
    agent_md: '# 记忆',
    sources: [
      {
        rel_path: 'sources/note.md',
        size_bytes: 20,
        lines: 2,
        updated_at: '2026-12-25T10:00:00Z',
      },
    ],
    deliverables: [
      {
        rel_path: 'deliverables/person-qiu/清单.md',
        size_bytes: 32,
        lines: 3,
        updated_at: '2026-12-25T10:00:00Z',
      },
      {
        rel_path: 'deliverables/person-he/回复.md',
        size_bytes: 32,
        lines: 3,
        updated_at: '2026-12-25T10:00:00Z',
      },
    ],
    session: {
      project_id: id,
      session_id: `sess-${id}`,
      active_model: 'gemini/gemini-helium',
      status: 'idle',
      messages: [],
      actions: [],
      runs: [],
    },
    project_version: `sha256:proj-${id}`,
    people_version: `sha256:people-${id}`,
    board_version: `sha256:board-${id}`,
    agent_md_version: `sha256:agent-${id}`,
    card_update_versions: id === 'CT-26114' ? { 'cu-1': 'sha256:cu-1-v1' } : {},
  };
  return { ...base, ...overrides };
}

(globalThis as unknown as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

function findButtonByText(root: ParentNode, text: string): HTMLButtonElement {
  const btn = Array.from(root.querySelectorAll('button')).find((el) =>
    el.textContent?.includes(text)
  );
  if (!btn) {
    throw new Error(`button containing "${text}" not found`);
  }
  return btn;
}

function getCopilotTextarea(root: ParentNode): HTMLTextAreaElement {
  const el = root.querySelector('[data-testid="copilot-panel"] textarea');
  if (!el) throw new Error('copilot textarea not found');
  return el as HTMLTextAreaElement;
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

async function flush(ticks = 8) {
  for (let i = 0; i < ticks; i += 1) {
    await act(async () => {
      await Promise.resolve();
    });
  }
}

describe('Hardening regressions (#2, #3, #5, #8, #13-#16, #19)', () => {
  let container: HTMLDivElement;
  let root: Root;
  const origEventSource = globalThis.EventSource;

  beforeEach(() => {
    MockEventSource.instances = [];
    (globalThis as unknown as { EventSource: unknown }).EventSource = MockEventSource;
    container = document.createElement('div');
    document.body.appendChild(container);
    root = createRoot(container);
    vi.spyOn(apiClient, 'listProjects').mockResolvedValue(PROJECTS);
    vi.spyOn(apiClient, 'listModels').mockResolvedValue(MODELS);
  });

  afterEach(async () => {
    await act(async () => {
      root.unmount();
    });
    container.remove();
    (globalThis as unknown as { EventSource: unknown }).EventSource = origEventSource;
    vi.restoreAllMocks();
    vi.useRealTimers();
  });

  it('#19 sorts Chinese AM/PM/Evening deadlines chronologically in 24-hour order', async () => {
    vi.spyOn(apiClient, 'getProject').mockImplementation(async (id) => makeDetail(id));
    await act(async () => {
      root.render(<App />);
    });
    await flush();

    const todoCol = container.querySelector('[data-testid="board-column-todo"]')!;
    const cardIds = Array.from(todoCol.querySelectorAll('[data-testid^="card-body-"]')).map((el) =>
      el.getAttribute('data-testid')
    );
    expect(cardIds).toEqual(['card-body-bi-am', 'card-body-bi-pm', 'card-body-bi-eve']);
  });

  it('#5 renders stale audit badge (never green) and syncs newer reviewed body before copy', async () => {
    const writeText = vi.fn(async () => {});
    Object.defineProperty(navigator, 'clipboard', {
      configurable: true,
      value: { writeText },
    });

    const detail = makeDetail('CT-26114');
    vi.spyOn(apiClient, 'getProject').mockResolvedValue(detail);

    let docFetchCount = 0;
    vi.spyOn(apiClient, 'getProjectDoc').mockImplementation(async (_pid, relPath) => {
      docFetchCount += 1;
      if (docFetchCount === 1) {
        return {
          path: relPath,
          content: '# 旧正文 A',
          version: 'sha256:verA',
          latest_audit: detail.audits.records[relPath] ?? null,
        } satisfies ProjectDocResponse;
      }
      return {
        path: relPath,
        content: '# 新正文 B',
        version: 'sha256:verB',
        latest_audit: {
          checked_at: '2026-12-25T10:05:00Z',
          recipient_id: 'person-qiu',
          content_version: 'sha256:verB',
          passed: true,
          stale: false,
          checks: [{ rule_id: 'r1', rule_summary: '红线核查', passed: true }],
        },
      } satisfies ProjectDocResponse;
    });

    vi.spyOn(apiClient, 'reviewDeliverable').mockResolvedValue({
      content_version: 'sha256:verB',
      audit: {
        checked_at: '2026-12-25T10:05:00Z',
        recipient_id: 'person-qiu',
        content_version: 'sha256:verB',
        passed: true,
        stale: false,
        checks: [{ rule_id: 'r1', rule_summary: '红线核查', passed: true }],
      },
    });

    await act(async () => {
      root.render(<App />);
    });
    await flush();

    // Navigate to Docs view and inspect stale badge.
    const docsNav = findButtonByText(container, '资料库与交付件');
    await act(async () => {
      docsNav.click();
    });
    await flush();

    const staleBadge = container.querySelector('[data-firewall-state="stale"]');
    expect(staleBadge).not.toBeNull();
    expect(staleBadge?.textContent).toContain('规则变更');

    // Trigger manual re-review when server actually reviewed newer body B: editor must fetch B before copying.
    const reviewBtn = container.querySelector(
      '[data-testid="review-deliverable-btn"]'
    ) as HTMLButtonElement;
    await act(async () => {
      reviewBtn.click();
    });
    await flush();

    const copyBtn = container.querySelector(
      '[data-testid="copy-deliverable-btn"]'
    ) as HTMLButtonElement;
    await act(async () => {
      copyBtn.click();
    });
    await flush();

    expect(writeText).toHaveBeenCalledWith('# 新正文 B');
  });

  it('#3 & #2 sends only dirty project meta fields with expected_version and card_update expected_item_version', async () => {
    const detail = makeDetail('CT-26114');
    vi.spyOn(apiClient, 'getProject').mockResolvedValue(detail);
    const patchSpy = vi
      .spyOn(apiClient, 'patchProject')
      .mockImplementation(async (_pid, patch: PatchProjectRequest) => ({
        project: { ...detail.project, ...patch },
        version: 'sha256:proj-CT-26114-v2',
        card_update_versions: detail.card_update_versions,
      }));
    const decideSpy = vi.spyOn(apiClient, 'decideCardUpdate').mockResolvedValue({
      project: {
        ...detail.project,
        card_updates: [{ ...detail.project.card_updates[0], status: 'confirmed' }],
      },
      version: 'sha256:proj-CT-26114-v3',
    });

    await act(async () => {
      root.render(<App />);
    });
    await flush();

    const cardNav = findButtonByText(container, '项目卡与守则');
    await act(async () => {
      cardNav.click();
    });
    await flush();

    // Confirm card update sends expected_item_version.
    const confirmBtn = container.querySelector(
      '[data-testid="confirm-update-cu-1"]'
    ) as HTMLButtonElement;
    await act(async () => {
      confirmBtn.click();
    });
    await flush();
    expect(decideSpy).toHaveBeenCalledWith('CT-26114', 'cu-1', {
      status: 'confirmed',
      expected_item_version: 'sha256:cu-1-v1',
    });

    // Edit ONLY summary -> PATCH must NOT include stage/name/client_org.
    const editMetaBtn = container.querySelector(
      '[data-testid="edit-project-basics-btn"]'
    ) as HTMLButtonElement;
    await act(async () => {
      editMetaBtn.click();
    });
    await flush();

    const basicsSection = container.querySelector('[data-testid="project-basics-section"]')!;
    const summaryInput = basicsSection.querySelector('textarea') as HTMLTextAreaElement;
    await act(async () => {
      setInputValue(summaryInput, '仅改摘要的新值');
    });

    const saveMetaBtn = findButtonByText(basicsSection, '保存基础信息');
    await act(async () => {
      saveMetaBtn.click();
    });
    await flush();

    expect(patchSpy).toHaveBeenCalledTimes(1);
    const sentPatch = patchSpy.mock.calls[0][1];
    expect(sentPatch.summary).toBe('仅改摘要的新值');
    expect(sentPatch.stage).toBeUndefined();
    expect(sentPatch.expected_version).toBe('sha256:proj-CT-26114-v3');
  });

  it('#13 keeps foreground reload alive when an earlier project save resolves after A->B->A switch', async () => {
    let resolveBoardSave!: (val: { items: ProjectDetailResponse['board']['items'] }) => void;
    let resolveSecondALoad!: (val: ProjectDetailResponse) => void;
    let getProjectACalls = 0;

    vi.spyOn(apiClient, 'getProject').mockImplementation(async (id, opts) => {
      if (id === 'CT-26114') {
        getProjectACalls += 1;
        if (getProjectACalls === 1) return makeDetail('CT-26114');
        return await new Promise<ProjectDetailResponse>((resolve, reject) => {
          resolveSecondALoad = resolve;
          opts?.signal?.addEventListener('abort', () => reject(new DOMException('aborted', 'AbortError')));
        });
      }
      return makeDetail(id);
    });

    vi.spyOn(apiClient, 'putBoard').mockImplementation(
      () =>
        new Promise((resolve) => {
          resolveBoardSave = resolve;
        })
    );

    await act(async () => {
      root.render(<App />);
    });
    await flush();

    // Start board mutation on A.
    const resolveBtn = container.querySelector(
      '[data-testid="resolve-item-bi-am"]'
    ) as HTMLButtonElement;
    await act(async () => {
      resolveBtn.click();
    });
    await flush(2);

    // Switch A -> B -> A while save is still in flight.
    const projBBtn = findButtonByText(container, '北洄河桥梁巡查');
    const projABtn = findButtonByText(container, '砚湖大坝检查');
    await act(async () => {
      projBBtn.click();
    });
    await flush();
    await act(async () => {
      projABtn.click();
    });
    await flush(2);

    // Now the stale save on A resolves — it MUST NOT abort the active foreground GET for A!
    await act(async () => {
      resolveBoardSave({ items: makeDetail('CT-26114').board.items });
    });
    await flush(2);

    await act(async () => {
      resolveSecondALoad(makeDetail('CT-26114'));
    });
    await flush();

    // Composer textarea must be enabled and board visible (not stuck loading).
    const textarea = getCopilotTextarea(container);
    expect(textarea.disabled).toBe(false);
    expect(container.querySelector('[data-testid="board-view"]')).not.toBeNull();
  });

  it('#14 does not regress idle session to running or wipe newly typed input on delayed 202 after A->B->A', async () => {
    let resolveSubmit!: (val: {
      project_id: string;
      session_id: string;
      event_id: string;
      deduplicated: boolean;
    }) => void;

    vi.spyOn(apiClient, 'getProject').mockImplementation(async (id) => makeDetail(id));
    vi.spyOn(apiClient, 'submitPrompt').mockImplementation(
      () =>
        new Promise((resolve) => {
          resolveSubmit = resolve;
        })
    );

    await act(async () => {
      root.render(<App />);
    });
    await flush();

    const textarea = getCopilotTextarea(container);
    const sendBtn = container.querySelector(
      '[data-testid="copilot-send-button"]'
    ) as HTMLButtonElement;

    await act(async () => {
      setInputValue(textarea, '第一条旧消息');
    });
    await act(async () => {
      sendBtn.click();
    });
    await flush(2);

    // Switch A -> B -> A, then type brand-new text before delayed 202 resolves.
    const projBBtn = findButtonByText(container, '北洄河桥梁巡查');
    const projABtn = findButtonByText(container, '砚湖大坝检查');
    await act(async () => {
      projBBtn.click();
    });
    await flush();
    await act(async () => {
      projABtn.click();
    });
    await flush();

    const freshTextarea = getCopilotTextarea(container);
    await act(async () => {
      setInputValue(freshTextarea, '切回后刚打的新输入');
    });

    await act(async () => {
      resolveSubmit({
        project_id: 'CT-26114',
        session_id: 'sess-CT-26114',
        event_id: 'ev-1',
        deduplicated: false,
      });
    });
    await flush();

    expect(freshTextarea.value).toBe('切回后刚打的新输入');
    expect(container.querySelector('[data-testid="copilot-abort-button"]')).toBeNull();
  });

  it('#15 retries silent detail refresh after SSE reconnect 502 and recovers idle state', async () => {
    vi.useFakeTimers();
    let callCount = 0;
    vi.spyOn(apiClient, 'getProject').mockImplementation(async (id) => {
      callCount += 1;
      if (callCount === 1) {
        const running = makeDetail(id);
        running.session!.status = 'running';
        running.session!.active_run_id = 'run-1';
        return running;
      }
      if (callCount === 2) {
        throw new ApiError(502, 'internal_error', 'Bad Gateway');
      }
      return makeDetail(id);
    });

    await act(async () => {
      root.render(<App />);
    });
    await flush();

    expect(container.querySelector('[data-testid="copilot-abort-button"]')).not.toBeNull();

    // Simulate SSE disconnect -> reconnect (triggers silent refresh -> 502 -> backoff retry -> idle).
    const es = MockEventSource.instances[0];
    await act(async () => {
      es.emitError(MockEventSource.CONNECTING);
    });
    await act(async () => {
      es.emitOpen();
    });

    // Advance debounce (160ms) -> hits 502; then advance 1000ms backoff retry -> succeeds idle!
    await act(async () => {
      vi.advanceTimersByTime(250);
    });
    await flush();
    await act(async () => {
      vi.advanceTimersByTime(1100);
    });
    await flush();

    expect(callCount).toBeGreaterThanOrEqual(3);
    expect(container.querySelector('[data-testid="copilot-abort-button"]')).toBeNull();
  });

  it('#16 guards unsaved deliverable edits against SidePeek Escape and DocsView file switch', async () => {
    const detail = makeDetail('CT-26114');
    detail.board.items[0].deliverable_path = 'deliverables/person-qiu/清单.md';
    vi.spyOn(apiClient, 'getProject').mockResolvedValue(detail);
    vi.spyOn(apiClient, 'getProjectDoc').mockImplementation(async (_pid, relPath) => ({
      path: relPath,
      content: `# ${relPath}\n\n原始正文`,
      version: 'sha256:doc-v1',
      latest_audit: null,
    }));

    await act(async () => {
      root.render(<App />);
    });
    await flush();

    // 1. SidePeek deliverable Escape guard.
    const delivPill = container.querySelector(
      '[data-testid="deliverable-pill-bi-pm"]'
    ) as HTMLButtonElement;
    await act(async () => {
      delivPill.click();
    });
    await flush();

    const peekEditBtn = container.querySelector(
      '[data-testid="side-peek-drawer"] [data-testid="edit-deliverable-btn"]'
    ) as HTMLButtonElement;
    await act(async () => {
      peekEditBtn.click();
    });
    await flush();

    const peekTextarea = container.querySelector(
      '[data-testid="side-peek-drawer"] textarea[aria-label="交付草稿 Markdown 正文"]'
    ) as HTMLTextAreaElement;
    await act(async () => {
      setInputValue(peekTextarea, '# 抽屉内未保存修改');
    });
    await act(async () => {
      window.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }));
    });
    await flush();

    // Drawer must stay open with unsaved edits preserved!
    expect(container.querySelector('[data-testid="side-peek-drawer"]')).not.toBeNull();
    expect(peekTextarea.value).toBe('# 抽屉内未保存修改');

    // Cancel editing -> Escape now closes cleanly.
    const peekCancelBtn = findButtonByText(
      container.querySelector('[data-testid="side-peek-drawer"]')!,
      '取消'
    );
    await act(async () => {
      peekCancelBtn.click();
    });
    await flush();
    await act(async () => {
      window.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }));
    });
    await flush();
    expect(container.querySelector('[data-testid="side-peek-drawer"]')).toBeNull();

    // 2. DocsView tree switch guard while editing deliverable.
    const docsNav = findButtonByText(container, '资料库与交付件');
    await act(async () => {
      docsNav.click();
    });
    await flush();

    const editBtn = container.querySelector(
      '[data-testid="edit-deliverable-btn"]'
    ) as HTMLButtonElement;
    await act(async () => {
      editBtn.click();
    });
    await flush();

    const editorArea = container.querySelector(
      'textarea[aria-label="交付草稿 Markdown 正文"]'
    ) as HTMLTextAreaElement;
    await act(async () => {
      setInputValue(editorArea, '# 未保存的重要草稿修改');
    });

    const otherFileBtn = container.querySelector(
      '[data-testid="doc-tree-item-sources/note.md"]'
    ) as HTMLButtonElement;
    await act(async () => {
      otherFileBtn.click();
    });
    await flush();

    // Must remain on deliverable editor with unsaved text intact!
    expect(
      (container.querySelector('textarea[aria-label="交付草稿 Markdown 正文"]') as HTMLTextAreaElement)
        ?.value
    ).toBe('# 未保存的重要草稿修改');
  });
});
