import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import {
  appendStream,
  createEventStream,
  isCompletedWriteAction,
  stepKey,
  type CangtingSseEvent,
  type SseConnectionStatus,
  type StreamDraft,
} from './sse';

class FakeEventSource {
  static CONNECTING = 0;
  static OPEN = 1;
  static CLOSED = 2;
  static instances: FakeEventSource[] = [];

  readonly url: string;
  readyState = FakeEventSource.CONNECTING;
  onopen: ((ev: Event) => void) | null = null;
  onmessage: ((ev: MessageEvent<string>) => void) | null = null;
  onerror: ((ev: Event) => void) | null = null;
  closed = false;

  constructor(url: string) {
    this.url = url;
    FakeEventSource.instances.push(this);
  }

  emitOpen() {
    this.readyState = FakeEventSource.OPEN;
    this.onopen?.(new Event('open'));
  }

  emitMessage(data: string) {
    this.onmessage?.(new MessageEvent('message', { data }));
  }

  emitError(nextReadyState = FakeEventSource.CLOSED) {
    this.readyState = nextReadyState;
    this.onerror?.(new Event('error'));
  }

  close() {
    this.closed = true;
    this.readyState = FakeEventSource.CLOSED;
  }
}

describe('sse stream helpers', () => {
  it('accumulates streaming text, thinking, and interleaved tool_use blocks immutably', () => {
    const initial: StreamDraft = {
      project_id: 'CT-26114',
      session_id: 'sess-1',
      run_id: 'run-1',
      step_no: 1,
      content: [],
    };

    let draft = appendStream(initial, { type: 'thinking_delta', delta: '先核对' });
    draft = appendStream(draft, { type: 'thinking_delta', delta: '红线规则' });
    draft = appendStream(draft, { type: 'thinking_signature', signature: 'sig-1' });
    draft = appendStream(draft, {
      type: 'tool_use_start',
      tool_use_id: 'tu-1',
      tool_name: 'read',
    });
    draft = appendStream(draft, {
      type: 'tool_use_delta',
      tool_use_id: 'tu-1',
      delta: '{"path":"board.json"}',
    });
    draft = appendStream(draft, {
      type: 'tool_use_end',
      tool_use_id: 'tu-1',
      tool_input: { path: 'board.json' },
    });
    draft = appendStream(draft, { type: 'text_delta', delta: '已完成' });
    draft = appendStream(draft, { type: 'text_delta', delta: '同步。' });
    draft = appendStream(draft, { type: 'done', stop_reason: 'stop' });

    expect(initial.content).toEqual([]);
    expect(draft.stop_reason).toBe('stop');
    expect(draft.content).toEqual([
      { type: 'thinking', text: '先核对红线规则', signature: 'sig-1', thought_signature: undefined },
      {
        type: 'tool_use',
        ended: true,
        tool_use_id: 'tu-1',
        tool_name: 'read',
        thought_signature: undefined,
        tool_input: { path: 'board.json' },
        arguments_delta: '{"path":"board.json"}',
      },
      { type: 'text', text: '已完成同步。', thought_signature: undefined },
    ]);
    expect(stepKey(draft)).toBe('["sess-1","run-1",1]');
  });

  it('merges Gemini trailing thought_signature chunk into active text block without splitting', () => {
    const initial: StreamDraft = {
      project_id: 'CT-26114',
      session_id: 'sess-1',
      run_id: 'run-2',
      step_no: 1,
      content: [],
    };
    let draft = appendStream(initial, { type: 'text_delta', delta: '```ts\nconst x = 1;' });
    draft = appendStream(draft, { type: 'text_delta', delta: '' });
    draft = appendStream(draft, {
      type: 'text_delta',
      delta: '\n```',
      thought_signature: 'gem-sig-1',
    });

    expect(draft.content).toEqual([
      {
        type: 'text',
        text: '```ts\nconst x = 1;\n```',
        thought_signature: 'gem-sig-1',
      },
    ]);
  });

  it('identifies completed side-effect write actions using Eri ActionState ACCEPTED without error_message', () => {
    expect(
      isCompletedWriteAction({
        action_id: 'a1',
        action_index: 0,
        tool_use_id: 'tu-1',
        tool_name: 'write',
        side_effect: true,
        state: 'ACCEPTED',
      })
    ).toBe(true);

    // Guard / firewall rejections arrive as state=ACCEPTED with error_message set; they did not mutate disk.
    expect(
      isCompletedWriteAction({
        action_id: 'a-fw-reject',
        action_index: 1,
        tool_use_id: 'tu-fw',
        tool_name: 'write',
        side_effect: true,
        state: 'ACCEPTED',
        error_message: 'firewall rejected deliverable: leaked channel quote',
      })
    ).toBe(false);

    expect(
      isCompletedWriteAction({
        action_id: 'a2',
        action_index: 2,
        tool_use_id: 'tu-2',
        tool_name: 'write',
        side_effect: true,
        state: 'BLOCKED',
      })
    ).toBe(false);

    expect(
      isCompletedWriteAction({
        action_id: 'a3',
        action_index: 3,
        tool_use_id: 'tu-3',
        tool_name: 'read',
        side_effect: false,
        state: 'ACCEPTED',
      })
    ).toBe(false);
  });
});

describe('createEventStream lifecycle & reconnection', () => {
  const originalEventSource = globalThis.EventSource;

  beforeEach(() => {
    vi.useFakeTimers();
    FakeEventSource.instances = [];
    vi.stubGlobal('EventSource', FakeEventSource);
  });

  afterEach(() => {
    vi.useRealTimers();
    if (originalEventSource) {
      vi.stubGlobal('EventSource', originalEventSource);
    } else {
      vi.unstubAllGlobals();
    }
  });

  it('parses frames, recovers from CLOSED errors with backoff, notifies onReconnect, and cleans up on close', () => {
    const received: CangtingSseEvent[] = [];
    const statuses: SseConnectionStatus[] = [];
    const onReconnect = vi.fn();

    const handle = createEventStream({
      url: '/api/events',
      onEvent: (ev) => received.push(ev),
      onStatusChange: (status) => statuses.push(status),
      onReconnect,
      initialRetryMs: 500,
      maxRetryMs: 4000,
    });

    expect(FakeEventSource.instances).toHaveLength(1);
    const first = FakeEventSource.instances[0];
    expect(first.url).toBe('/api/events');

    first.emitOpen();
    first.emitMessage('{not-valid-json');
    first.emitMessage(
      JSON.stringify({
        project_id: 'CT-26114',
        seq: 1,
        type: 'run.started',
        timestamp: '2026-04-12T10:00:00Z',
        session_id: 's1',
        run_id: 'r1',
        data: {
          run_id: 'r1',
          session_id: 's1',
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
      })
    );

    expect(received).toHaveLength(1);
    expect(onReconnect).not.toHaveBeenCalled();

    // Simulate server closure triggering manual backoff reconnect (cursor lost).
    first.emitError(FakeEventSource.CLOSED);
    expect(first.closed).toBe(true);
    expect(FakeEventSource.instances).toHaveLength(1);

    vi.advanceTimersByTime(500);
    expect(FakeEventSource.instances).toHaveLength(2);
    const second = FakeEventSource.instances[1];
    second.emitOpen();
    expect(onReconnect).toHaveBeenCalledTimes(1);
    expect(onReconnect).toHaveBeenLastCalledWith({ cursorPreserved: false });

    // Native EventSource transient disconnect (stays CONNECTING with Last-Event-ID preserved).
    second.emitError(FakeEventSource.CONNECTING);
    second.emitOpen();
    expect(onReconnect).toHaveBeenCalledTimes(2);
    expect(onReconnect).toHaveBeenLastCalledWith({ cursorPreserved: true });

    // Closing cleans up handlers and prevents any further timers.
    handle.close();
    expect(second.closed).toBe(true);
    expect(second.onmessage).toBeNull();
    expect(statuses.at(-1)).toBe('closed');

    vi.advanceTimersByTime(10000);
    expect(FakeEventSource.instances).toHaveLength(2);
  });

  it('notifies onReconnect with cursorPreserved=false when initial cold-start connection fails and later recovers', () => {
    const onReconnect = vi.fn();
    const handle = createEventStream({
      url: '/api/events',
      onEvent: () => {},
      onReconnect,
      initialRetryMs: 300,
    });

    const first = FakeEventSource.instances[0];
    first.emitError(FakeEventSource.CLOSED);
    vi.advanceTimersByTime(300);

    const second = FakeEventSource.instances[1];
    second.emitOpen();
    expect(onReconnect).toHaveBeenCalledTimes(1);
    expect(onReconnect).toHaveBeenLastCalledWith({ cursorPreserved: false });

    handle.close();
  });
});
