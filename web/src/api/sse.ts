import type {
  ActionState,
  ContentBlock,
  Cost,
  InboxEventStatus,
  MessageRole,
  RunStatus,
  StopReason,
  ThinkingLevel,
  Usage,
  UsageSummary,
  WireAPI,
} from './types';

export interface StreamEvent {
  type:
    | 'text_delta'
    | 'thinking_delta'
    | 'thinking_signature'
    | 'redacted_thinking'
    | 'tool_use_start'
    | 'tool_use_delta'
    | 'tool_use_end'
    | 'usage'
    | 'done'
    | 'error';
  delta?: string;
  signature?: string;
  redacted_data?: string;
  tool_use_id?: string;
  tool_name?: string;
  tool_input?: unknown;
  thought_signature?: string;
  usage?: Usage;
  stop_reason?: StopReason;
  error?: string;
}

export interface ResyncPayload {
  reason: 'cursor_evicted' | 'server_restarted' | 'slow_consumer';
  requested_after_seq: number;
  latest_seq: number;
  oldest_buffered_seq: number;
  expected_instance_id?: string;
  current_instance_id?: string;
}

export interface SessionEventData {
  action: string;
  session_id: string;
  project_id?: string;
  parent_session_id?: string;
  forked_up_to_seq?: number;
  title?: string;
  active_model?: string;
  thinking_level?: ThinkingLevel | '';
  paused?: boolean;
  archived_at?: string | null;
  version?: number;
  updated_at?: string;
}

export interface InboxEventData {
  event_id: string;
  session_id: string;
  run_id?: string;
  status: InboxEventStatus;
}

export interface RunEventData {
  run_id: string;
  session_id: string;
  status: RunStatus;
  current_step: number;
  epoch: number;
  stop_reason?: StopReason;
  error_code?: string;
  error_message?: string;
  usage_total: UsageSummary;
}

export interface RunStepEventData {
  run_id: string;
  session_id: string;
  step_no: number;
  provider?: string;
  wire_api?: WireAPI;
  model?: string;
  thinking_level?: ThinkingLevel | '';
}

export interface MessageEventData {
  message_id: string;
  session_id: string;
  seq: number;
  run_id?: string;
  step_no: number;
  role: MessageRole;
  content: ContentBlock[];
  provider?: string;
  wire_api?: WireAPI;
  model?: string;
  thinking_level?: ThinkingLevel | '';
  stop_reason?: StopReason;
  error_message?: string;
  usage?: Usage;
  cost?: Cost;
  metadata?: unknown;
}

export interface ActionEventData {
  action_id: string;
  action_index: number;
  tool_use_id: string;
  tool_name: string;
  resolved_target?: string;
  side_effect: boolean;
  state: ActionState;
  result_summary?: string;
  error_message?: string;
  edit_diff_ref?: string;
}

export interface StepCoords {
  project_id?: string;
  session_id: string;
  run_id: string;
  step_no: number;
}

interface EnvelopeBase {
  project_id?: string;
  instance_id?: string;
  seq: number;
  timestamp: string;
}

export type CangtingSseEvent = EnvelopeBase &
  (
    | { type: 'resync_required'; seq: 0; resync: ResyncPayload; session_id?: string }
    | { type: 'session.updated'; session_id: string; data: SessionEventData }
    | { type: 'inbox.updated'; session_id: string; run_id?: string; data: InboxEventData }
    | { type: 'run.started' | 'run.finished'; session_id: string; run_id: string; data: RunEventData }
    | { type: 'message.appended'; session_id: string; run_id?: string; step_no?: number; data: MessageEventData }
    | { type: 'run.step.started'; session_id: string; run_id: string; step_no: number; data: RunStepEventData }
    | { type: 'run.stream'; session_id: string; run_id: string; step_no: number; stream: StreamEvent }
    | { type: 'action.updated'; session_id: string; run_id: string; step_no: number; data: ActionEventData }
  );

export type StreamContentBlock = ContentBlock & {
  arguments_delta?: string;
  ended?: boolean;
};

export interface StreamDraft extends StepCoords {
  content: StreamContentBlock[];
  activeTool?: number;
  usage?: Usage;
  stop_reason?: StopReason;
  error?: string;
}

/** Builds a deterministic map key for an active streaming step. */
export function stepKey(step: Pick<StepCoords, 'session_id' | 'run_id' | 'step_no'>): string {
  return JSON.stringify([step.session_id, step.run_id, step.step_no]);
}

/** Immutably folds an incremental `run.stream` chunk into a step draft. */
export function appendStream(draft: StreamDraft, stream: StreamEvent): StreamDraft {
  const content = draft.content.slice();
  const next: StreamDraft = {
    ...draft,
    content,
    usage: stream.usage ?? draft.usage,
  };
  const last = content.at(-1);
  const { type, delta = '', thought_signature } = stream;

  switch (type) {
    case 'text_delta':
    case 'thinking_delta': {
      if (!delta && !thought_signature) {
        break;
      }
      const kind = type === 'text_delta' ? 'text' : 'thinking';
      if (
        last?.type === kind &&
        !last.signature &&
        (last.thought_signature === thought_signature ||
          (!last.thought_signature && delta !== ''))
      ) {
        content[content.length - 1] = {
          ...last,
          text: (last.text ?? '') + delta,
          thought_signature: thought_signature ?? last.thought_signature,
        };
      } else {
        content.push({ type: kind, text: delta, thought_signature });
      }
      break;
    }
    case 'thinking_signature':
      if (
        last?.type === 'thinking' &&
        !(stream.signature && last.signature) &&
        !(thought_signature && last.thought_signature)
      ) {
        content[content.length - 1] = {
          ...last,
          signature: stream.signature ?? last.signature,
          thought_signature: thought_signature ?? last.thought_signature,
        };
      } else {
        content.push({
          type: 'thinking',
          signature: stream.signature,
          thought_signature,
        });
      }
      break;
    case 'redacted_thinking':
      content.push({ type: 'redacted_thinking', redacted_data: stream.redacted_data });
      break;
    case 'tool_use_start':
    case 'tool_use_delta':
    case 'tool_use_end': {
      let index = stream.tool_use_id
        ? content.findIndex(
            (b) => b.type === 'tool_use' && b.tool_use_id === stream.tool_use_id
          )
        : type === 'tool_use_start'
          ? -1
          : (next.activeTool ?? -1);
      if (index < 0) index = content.length;
      const prev = content[index];
      const ended = type === 'tool_use_end';
      content[index] = {
        type: 'tool_use',
        ended,
        tool_use_id: stream.tool_use_id ?? prev?.tool_use_id,
        tool_name: stream.tool_name ?? prev?.tool_name,
        thought_signature: thought_signature ?? prev?.thought_signature,
        tool_input: stream.tool_input ?? prev?.tool_input,
        arguments_delta: (prev?.arguments_delta ?? '') + delta,
      };
      if (!ended) {
        next.activeTool = index;
      } else if (next.activeTool === index) {
        next.activeTool = undefined;
        for (let i = content.length - 1; i >= 0; i--) {
          if (content[i].type === 'tool_use' && !content[i].ended) {
            next.activeTool = i;
            break;
          }
        }
      }
      break;
    }
    case 'done':
    case 'error':
      next.stop_reason = type === 'error' ? 'error' : stream.stop_reason;
      next.error = stream.error;
      break;
    case 'usage':
      break;
  }
  return next;
}

/** Reports whether an `action.updated` event represents a succeeded mutating write tool. */
export function isCompletedWriteAction(data: ActionEventData): boolean {
  return data.side_effect && data.state === 'ACCEPTED' && !data.error_message;
}

export type SseConnectionStatus = 'connecting' | 'open' | 'reconnecting' | 'closed';

export interface EventStreamReconnectInfo {
  /** True when native EventSource auto-resumed with Last-Event-ID; false when a fresh instance was opened after CLOSED. */
  cursorPreserved: boolean;
}

export interface EventStreamOptions {
  url?: string;
  onEvent: (event: CangtingSseEvent) => void;
  onStatusChange?: (status: SseConnectionStatus) => void;
  onReconnect?: (info: EventStreamReconnectInfo) => void;
  initialRetryMs?: number;
  maxRetryMs?: number;
}

export interface EventStreamHandle {
  close(): void;
}

/**
 * Opens a resilient single-connection EventSource to `/api/events` with
 * exponential-backoff recovery when the browser closes the stream permanently.
 */
export function createEventStream(options: EventStreamOptions): EventStreamHandle {
  const {
    url = '/api/events',
    onEvent,
    onStatusChange,
    onReconnect,
    initialRetryMs = 1000,
    maxRetryMs = 15000,
  } = options;

  let disposed = false;
  let source: EventSource | null = null;
  let retryTimer: ReturnType<typeof setTimeout> | null = null;
  let retryDelay = initialRetryMs;
  let hadOpenOnce = false;
  let disconnectedSinceOpen = false;
  let cursorLost = false;

  const clearRetry = () => {
    if (retryTimer !== null) {
      clearTimeout(retryTimer);
      retryTimer = null;
    }
  };

  const detachSource = () => {
    if (!source) return;
    source.onopen = null;
    source.onmessage = null;
    source.onerror = null;
    source.close();
    source = null;
  };

  const scheduleReconnect = () => {
    if (disposed || retryTimer !== null) return;
    const delay = retryDelay;
    retryDelay = Math.min(Math.round(retryDelay * 1.8), maxRetryMs);
    retryTimer = setTimeout(() => {
      retryTimer = null;
      if (!disposed) {
        connect();
      }
    }, delay);
  };

  const connect = () => {
    if (disposed) return;
    if (typeof EventSource === 'undefined') {
      onStatusChange?.('closed');
      return;
    }

    detachSource();
    onStatusChange?.(hadOpenOnce ? 'reconnecting' : 'connecting');

    const es = new EventSource(url);
    source = es;

    es.onopen = () => {
      if (disposed || source !== es) return;
      retryDelay = initialRetryMs;
      const shouldNotifyReconnect = disconnectedSinceOpen;
      const cursorPreserved = !cursorLost;
      hadOpenOnce = true;
      disconnectedSinceOpen = false;
      cursorLost = false;
      onStatusChange?.('open');
      if (shouldNotifyReconnect) {
        onReconnect?.({ cursorPreserved });
      }
    };

    es.onmessage = (msg: MessageEvent<string>) => {
      if (disposed || source !== es || !msg.data) return;
      try {
        const parsed = JSON.parse(msg.data) as CangtingSseEvent;
        if (parsed && typeof parsed.type === 'string') {
          onEvent(parsed);
        }
      } catch {
        // Ignore malformed or partial frames without breaking the stream.
      }
    };

    es.onerror = () => {
      if (disposed || source !== es) return;
      disconnectedSinceOpen = true;
      onStatusChange?.('reconnecting');
      // Native EventSource retries automatically in CONNECTING state (preserving Last-Event-ID); only step in if CLOSED.
      if (es.readyState === EventSource.CLOSED) {
        cursorLost = true;
        detachSource();
        scheduleReconnect();
      }
    };
  };

  connect();

  return {
    close() {
      if (disposed) return;
      disposed = true;
      clearRetry();
      detachSource();
      onStatusChange?.('closed');
    },
  };
}
