import * as React from 'react';
import {
  ArrowDown,
  Bot,
  ChevronRight,
  Lock,
  Sparkles,
  StopCircle,
} from 'lucide-react';
import type { StreamContentBlock, StreamDraft } from '../api/sse';
import type {
  ContentBlock,
  SessionActionView,
  SessionMessageView,
  SessionRunView,
} from '../api/types';
import { Banner } from '../components/ui';
import { cn, formatTimestamp } from '../lib/utils';
import type { SidePeekTarget } from '../store/WorkbenchContext';
import { ActionTrace } from './ActionTrace';
import {
  buildToolContextMap,
  detectSelfHealedActions,
  formatDisplayPath,
  makeToolUseKey,
  normalizeWorkspacePath,
} from './actionUtils';

const LazyMarkdownRenderer = React.lazy(
  () => import('../components/ui/markdown-renderer')
);

/**
 * Streaming-safe GFM Markdown renderer: preserves exact plain-text fallback
 * while the lazy markdown chunk loads so live text deltas never flash a placeholder.
 */
function CopilotMarkdown({
  content,
  className,
}: {
  content: string;
  className?: string;
}) {
  return (
    <div className={cn('prose-workbench text-xs leading-relaxed', className)}>
      <React.Suspense
        fallback={<div className="whitespace-pre-wrap break-words">{content}</div>}
      >
        <LazyMarkdownRenderer content={content} />
      </React.Suspense>
    </div>
  );
}

interface ThinkingBlockProps {
  content: string;
  isStreaming?: boolean;
  redacted?: boolean;
}

const ThinkingBlock = React.memo(function ThinkingBlock({
  content,
  isStreaming = false,
  redacted = false,
}: ThinkingBlockProps) {
  const [expanded, setExpanded] = React.useState(isStreaming);
  const userToggledRef = React.useRef(false);
  const prevStreamingRef = React.useRef(isStreaming);

  React.useEffect(() => {
    if (prevStreamingRef.current && !isStreaming && !userToggledRef.current) {
      setExpanded(false);
    }
    prevStreamingRef.current = isStreaming;
  }, [isStreaming]);

  if (redacted) {
    return (
      <div
        data-testid="copilot-thinking-block"
        className="inline-flex items-center gap-1.5 rounded-md bg-muted/60 px-2 py-1 text-[11px] text-muted-foreground"
      >
        <Lock className="size-3 shrink-0" />
        <span>已折叠内部推理片段</span>
      </div>
    );
  }

  return (
    <div data-testid="copilot-thinking-block" className="min-w-0">
      <button
        type="button"
        onClick={() => {
          userToggledRef.current = true;
          setExpanded((v) => !v);
        }}
        aria-expanded={expanded}
        className="group inline-flex items-center gap-1.5 rounded px-1 py-0.5 text-[11.5px] text-muted-foreground hover:bg-muted/60 hover:text-foreground cursor-pointer"
      >
        <ChevronRight
          className={cn(
            'size-3 shrink-0 transition-transform duration-150',
            expanded && 'rotate-90'
          )}
        />
        {isStreaming && (
          <span
            aria-hidden="true"
            className="size-1.5 shrink-0 rounded-full bg-brand animate-pulse"
          />
        )}
        <span>{isStreaming ? '正在思考…' : '思考过程'}</span>
      </button>

      {expanded && (
        <div
          data-testid="copilot-thinking-content"
          className="mt-1 ml-2 border-l border-border pl-3 py-0.5 text-[11.5px] leading-relaxed text-muted-foreground whitespace-pre-wrap break-words"
        >
          {content}
        </div>
      )}
    </div>
  );
});

function extractText(blocks: ContentBlock[]): string {
  return blocks
    .filter((b) => b.type === 'text' && b.text)
    .map((b) => b.text as string)
    .join('');
}

function extractThinking(blocks: ContentBlock[]): { text: string; hasRedacted: boolean } {
  const parts: string[] = [];
  let hasRedacted = false;
  for (const b of blocks) {
    if (b.type === 'thinking' && b.text) {
      parts.push(b.text);
    } else if (b.type === 'redacted_thinking') {
      hasRedacted = true;
    }
  }
  return { text: parts.join('\n'), hasRedacted };
}

function PendingToolCallsIndicator({
  runId,
  stepNo,
  blocks,
  knownToolUseKeys,
  projectId,
}: {
  runId: string;
  stepNo: number;
  blocks: StreamContentBlock[];
  knownToolUseKeys: Set<string>;
  projectId?: string | null;
}) {
  const pendingTools = blocks.filter(
    (b) =>
      b.type === 'tool_use' &&
      b.tool_name &&
      (!b.tool_use_id || !knownToolUseKeys.has(makeToolUseKey(runId, stepNo, b.tool_use_id)))
  );
  if (pendingTools.length === 0) return null;

  return (
    <div className="my-1 space-y-0.5 rounded-lg border border-border/70 bg-muted/20 px-2 py-1.5">
      {pendingTools.map((block, idx) => {
        const inputObj =
          block.tool_input && typeof block.tool_input === 'object'
            ? (block.tool_input as Record<string, unknown>)
            : null;
        const rawPath = typeof inputObj?.path === 'string' ? inputObj.path : '';
        const displayPath = rawPath
          ? formatDisplayPath(normalizeWorkspacePath(rawPath), projectId)
          : '';
        return (
          <div
            key={block.tool_use_id ?? `stream-tool-${idx}`}
            className="flex items-center gap-1.5 text-xs text-muted-foreground"
          >
            <span
              aria-hidden="true"
              className="size-1.5 shrink-0 rounded-full bg-brand animate-pulse"
            />
            <span className="font-medium text-foreground">准备调用 {block.tool_name}</span>
            {displayPath && (
              <span className="truncate font-mono text-[11px]">· {displayPath}</span>
            )}
          </div>
        );
      })}
    </div>
  );
}

export interface MessageListProps {
  projectId?: string | null;
  projectName?: string;
  messages: SessionMessageView[];
  actions: SessionActionView[];
  runs: SessionRunView[];
  streamingDrafts: StreamDraft[];
  existingDocPaths?: ReadonlySet<string>;
  isRunning: boolean;
  scrollToBottomSignal: number;
  onOpenSidePeek: (target: SidePeekTarget) => void;
}

const BOTTOM_PIN_THRESHOLD_PX = 48;

export function MessageList({
  projectId,
  projectName,
  messages,
  actions,
  runs,
  streamingDrafts,
  existingDocPaths,
  isRunning,
  scrollToBottomSignal,
  onOpenSidePeek,
}: MessageListProps) {
  const scrollRef = React.useRef<HTMLDivElement | null>(null);
  const contentRef = React.useRef<HTMLDivElement | null>(null);
  const pinnedToBottomRef = React.useRef(true);
  const [showJumpToBottom, setShowJumpToBottom] = React.useState(false);

  const visibleMessages = React.useMemo(
    () => messages.filter((m) => m.role !== 'tool_result'),
    [messages]
  );

  const toolContextMap = React.useMemo(
    () => buildToolContextMap(messages, streamingDrafts),
    [messages, streamingDrafts]
  );

  const { healedByActionId, recoveredBlockedIds } = React.useMemo(
    () => detectSelfHealedActions(actions, projectId, toolContextMap),
    [actions, projectId, toolContextMap]
  );

  const knownToolUseKeys = React.useMemo(() => {
    const keys = new Set<string>();
    for (const act of actions) {
      if (act.tool_use_id) {
        keys.add(makeToolUseKey(act.run_id, act.step_no, act.tool_use_id));
      }
    }
    return keys;
  }, [actions]);

  // Attach every SessionActionView to at most one persisted message or active streaming draft,
  // scoping tool_use_id matches to (run_id, step_no) so reused IDs across steps never collide.
  const { actionsByMessageId, actionsByDraftKey, trailingActions, visibleDrafts } =
    React.useMemo(() => {
      const byMsg = new Map<string, SessionActionView[]>();
      const byDraft = new Map<string, SessionActionView[]>();
      const assignedIds = new Set<string>();

      const assistantMsgs = visibleMessages.filter((m) => m.role === 'assistant');
      const msgById = new Map<string, SessionMessageView>();
      const msgByScopedToolUseKey = new Map<string, string>();
      const msgByRunStep = new Map<string, string>();

      for (const msg of assistantMsgs) {
        msgById.set(msg.id, msg);
        if (msg.run_id) {
          msgByRunStep.set(`${msg.run_id}::${msg.step_no}`, msg.id);
        }
        for (const block of msg.content ?? []) {
          if (block.type === 'tool_use' && block.tool_use_id) {
            msgByScopedToolUseKey.set(
              makeToolUseKey(msg.run_id, msg.step_no, block.tool_use_id),
              msg.id
            );
          }
        }
      }

      const activeDrafts = streamingDrafts.filter(
        (d) => !msgByRunStep.has(`${d.run_id}::${d.step_no}`)
      );
      const draftKeySet = new Set(activeDrafts.map((d) => `${d.run_id}::${d.step_no}`));

      const pushMap = (map: Map<string, SessionActionView[]>, key: string, act: SessionActionView) => {
        const list = map.get(key) ?? [];
        list.push(act);
        map.set(key, list);
      };

      for (const act of actions) {
        let targetMsgId: string | undefined;
        if (act.message_id && msgById.has(act.message_id)) {
          targetMsgId = act.message_id;
        } else if (act.tool_use_id) {
          targetMsgId = msgByScopedToolUseKey.get(
            makeToolUseKey(act.run_id, act.step_no, act.tool_use_id)
          );
        }
        if (!targetMsgId && act.run_id && msgByRunStep.has(`${act.run_id}::${act.step_no}`)) {
          targetMsgId = msgByRunStep.get(`${act.run_id}::${act.step_no}`);
        }

        if (targetMsgId) {
          pushMap(byMsg, targetMsgId, act);
          assignedIds.add(act.id);
          continue;
        }

        const draftKey = `${act.run_id}::${act.step_no}`;
        if (draftKeySet.has(draftKey)) {
          pushMap(byDraft, draftKey, act);
          assignedIds.add(act.id);
        }
      }

      const trailing = actions.filter((a) => !assignedIds.has(a.id));

      return {
        actionsByMessageId: byMsg,
        actionsByDraftKey: byDraft,
        trailingActions: trailing,
        visibleDrafts: activeDrafts,
      };
    }, [actions, streamingDrafts, visibleMessages]);

  // Surface the latest failed or aborted run status when no message in that run already showed it.
  const latestRunError = React.useMemo(() => {
    const latest = runs.at(-1);
    if (!latest || latest.status !== 'failed' || !latest.error_message) {
      return null;
    }
    const alreadyShown = visibleMessages.some(
      (m) =>
        m.run_id === latest.id &&
        m.stop_reason !== 'aborted' &&
        m.error_message === latest.error_message
    );
    return alreadyShown ? null : latest;
  }, [runs, visibleMessages]);

  const latestRunAborted = React.useMemo(() => {
    const latest = runs.at(-1);
    if (!latest || latest.status !== 'aborted') {
      return null;
    }
    const alreadyShown = visibleMessages.some(
      (m) => m.run_id === latest.id && m.stop_reason === 'aborted'
    );
    return alreadyShown ? null : latest;
  }, [runs, visibleMessages]);

  const scrollToBottom = React.useCallback(() => {
    const el = scrollRef.current;
    if (!el) return;
    el.scrollTop = el.scrollHeight;
  }, []);

  const handleScroll = React.useCallback(() => {
    const el = scrollRef.current;
    if (!el) return;
    const distanceToBottom = el.scrollHeight - el.scrollTop - el.clientHeight;
    const nearBottom = distanceToBottom <= BOTTOM_PIN_THRESHOLD_PX;
    pinnedToBottomRef.current = nearBottom;
    setShowJumpToBottom(!nearBottom);
  }, []);

  React.useEffect(() => {
    pinnedToBottomRef.current = true;
    setShowJumpToBottom(false);
    scrollToBottom();
  }, [projectId, scrollToBottomSignal, scrollToBottom]);

  const streamSignature = React.useMemo(
    () =>
      visibleDrafts
        .map((d) => {
          const blocksSig = d.content
            .map((b) => `${b.type}:${b.text?.length ?? 0}:${b.arguments_delta?.length ?? 0}`)
            .join(',');
          return `${blocksSig}|err:${d.error ?? ''}|stop:${d.stop_reason ?? ''}`;
        })
        .join('||'),
    [visibleDrafts]
  );

  React.useEffect(() => {
    if (pinnedToBottomRef.current) {
      scrollToBottom();
    }
  }, [
    visibleMessages.length,
    actions.length,
    streamSignature,
    latestRunError?.id,
    latestRunAborted?.id,
    scrollToBottom,
  ]);

  React.useEffect(() => {
    const contentEl = contentRef.current;
    if (!contentEl || typeof ResizeObserver === 'undefined') return;
    const observer = new ResizeObserver(() => {
      if (pinnedToBottomRef.current) {
        scrollToBottom();
      }
    });
    observer.observe(contentEl);
    return () => observer.disconnect();
  }, [scrollToBottom]);

  const hasTimelineContent =
    visibleMessages.length > 0 ||
    visibleDrafts.length > 0 ||
    trailingActions.length > 0 ||
    Boolean(latestRunError) ||
    Boolean(latestRunAborted);

  return (
    <div className="relative flex min-h-0 flex-1 flex-col overflow-hidden">
      <div
        ref={scrollRef}
        onScroll={handleScroll}
        data-testid="copilot-message-list"
        className="min-h-0 flex-1 overflow-y-auto px-4 py-3 workbench-scroll"
      >
        <div
          ref={contentRef}
          className={cn(
            'space-y-3',
            !hasTimelineContent ? 'flex min-h-full flex-col justify-center pb-4' : 'pb-8'
          )}
        >
        {!hasTimelineContent ? (
          <div className="mx-auto max-w-[260px] py-8 text-center space-y-2.5">
            <div className="mx-auto flex size-9 items-center justify-center rounded-xl border border-border/80 bg-muted/40 text-foreground/75">
              <Sparkles className="size-4" />
            </div>
            <div className="space-y-1">
              <p className="text-[13px] font-semibold text-foreground">
                {projectName ? `「${projectName}」助手已就绪` : '项目常驻 AI 助手已就绪'}
              </p>
              <p className="text-xs leading-relaxed text-muted-foreground">
                可直接粘贴客户最新微信、追问项目卡与看板优先级，或起草并自动过审对外话术与交付文档。
              </p>
            </div>
          </div>
        ) : (
          <>
            {visibleMessages.map((msg) => {
              const text = extractText(msg.content ?? []);
              const thinking = extractThinking(msg.content ?? []);
              const attachedActions = actionsByMessageId.get(msg.id) ?? [];

              if (msg.role === 'user') {
                if (!text) return null;
                return (
                  <div key={msg.id} data-testid="copilot-user-message" className="flex flex-col items-end gap-1">
                    <div className="max-w-[88%] rounded-2xl bg-accent px-3 py-1.5 text-xs leading-relaxed text-foreground whitespace-pre-wrap break-words">
                      {text}
                    </div>
                    {msg.created_at && (
                      <span className="px-1 text-[10px] text-muted-foreground/80 tabular-nums">
                        {formatTimestamp(msg.created_at)}
                      </span>
                    )}
                  </div>
                );
              }

              const hasBody =
                Boolean(text) ||
                Boolean(thinking.text) ||
                thinking.hasRedacted ||
                attachedActions.length > 0 ||
                Boolean(msg.error_message) ||
                msg.stop_reason === 'aborted';

              if (!hasBody) return null;

              return (
                <div
                  key={msg.id}
                  data-testid="copilot-assistant-message"
                  className="space-y-1.5 min-w-0"
                >
                  {(thinking.text || thinking.hasRedacted) && (
                    <ThinkingBlock
                      content={thinking.text}
                      redacted={!thinking.text && thinking.hasRedacted}
                    />
                  )}

                  {text && (
                    <div className="rounded-xl border border-border bg-surface px-3 py-2.5 shadow-2xs">
                      <CopilotMarkdown content={text} />
                    </div>
                  )}

                  {attachedActions.length > 0 && (
                    <ActionTrace
                      actions={attachedActions}
                      projectId={projectId}
                      toolContextMap={toolContextMap}
                      existingDocPaths={existingDocPaths}
                      healedByActionId={healedByActionId}
                      recoveredBlockedIds={recoveredBlockedIds}
                      onOpenSidePeek={onOpenSidePeek}
                    />
                  )}

                  {msg.stop_reason === 'aborted' ? (
                    <div
                      data-testid="copilot-message-aborted"
                      className="inline-flex items-center gap-1 text-[11px] text-muted-foreground"
                    >
                      <StopCircle className="size-3" />
                      <span>已手动停止本轮生成</span>
                    </div>
                  ) : (
                    msg.error_message && (
                      <Banner
                        tone="error"
                        data-testid="copilot-message-error"
                        title="本轮生成出现异常"
                        description={msg.error_message}
                      />
                    )
                  )}
                </div>
              );
            })}

            {visibleDrafts.map((draft) => {
              const draftKey = `${draft.run_id}::${draft.step_no}`;
              const text = extractText(draft.content);
              const thinking = extractThinking(draft.content);
              const attachedActions = actionsByDraftKey.get(draftKey) ?? [];
              const thinkingStillStreaming =
                !draft.stop_reason && !text && !draft.error && attachedActions.length === 0;

              return (
                <div key={draftKey} className="space-y-1.5 min-w-0">
                  {(thinking.text || thinking.hasRedacted) && (
                    <ThinkingBlock
                      content={thinking.text}
                      isStreaming={thinkingStillStreaming}
                      redacted={!thinking.text && thinking.hasRedacted}
                    />
                  )}

                  {text && (
                    <div
                      data-testid="copilot-stream-draft"
                      className="rounded-xl border border-border bg-muted/35 px-3 py-2.5 text-xs text-foreground"
                    >
                      <CopilotMarkdown content={text} />
                    </div>
                  )}

                  <PendingToolCallsIndicator
                    runId={draft.run_id}
                    stepNo={draft.step_no}
                    blocks={draft.content}
                    knownToolUseKeys={knownToolUseKeys}
                    projectId={projectId}
                  />

                  {attachedActions.length > 0 && (
                    <ActionTrace
                      actions={attachedActions}
                      projectId={projectId}
                      toolContextMap={toolContextMap}
                      existingDocPaths={existingDocPaths}
                      healedByActionId={healedByActionId}
                      recoveredBlockedIds={recoveredBlockedIds}
                      onOpenSidePeek={onOpenSidePeek}
                    />
                  )}

                  {draft.stop_reason === 'aborted' ? (
                    <div
                      data-testid="copilot-stream-aborted"
                      className="inline-flex items-center gap-1 text-[11px] text-muted-foreground"
                    >
                      <StopCircle className="size-3" />
                      <span>已手动停止本轮生成</span>
                    </div>
                  ) : (
                    draft.error && (
                      <Banner
                        tone="error"
                        data-testid="copilot-stream-error"
                        title="流式响应中断"
                        description={draft.error}
                      />
                    )
                  )}
                </div>
              );
            })}

            {trailingActions.length > 0 && (
              <ActionTrace
                actions={trailingActions}
                projectId={projectId}
                toolContextMap={toolContextMap}
                existingDocPaths={existingDocPaths}
                healedByActionId={healedByActionId}
                recoveredBlockedIds={recoveredBlockedIds}
                onOpenSidePeek={onOpenSidePeek}
              />
            )}

            {isRunning &&
              visibleDrafts.length === 0 &&
              trailingActions.every((a) => a.state !== 'running' && a.state !== 'pending') && (
                <div className="inline-flex items-center gap-2 rounded-lg border border-border bg-muted/40 px-2.5 py-1.5 text-[11.5px] text-muted-foreground">
                  <Bot className="size-3.5 animate-pulse shrink-0" />
                  <span>助手正在分析项目资料与业务规则…</span>
                </div>
              )}

            {latestRunError && (
              <Banner
                tone="error"
                data-testid="copilot-run-error"
                title="助手执行失败"
                description={latestRunError.error_message}
              />
            )}

            {latestRunAborted && (
              <div
                data-testid="copilot-run-aborted"
                className="inline-flex items-center gap-1 text-[11px] text-muted-foreground"
              >
                <StopCircle className="size-3" />
                <span>已手动停止本轮生成</span>
              </div>
            )}
          </>
        )}
        </div>
      </div>

      {showJumpToBottom && (
        <button
          type="button"
          data-testid="copilot-jump-bottom"
          onClick={() => {
            pinnedToBottomRef.current = true;
            setShowJumpToBottom(false);
            scrollToBottom();
          }}
          className="absolute bottom-2.5 right-3.5 inline-flex items-center gap-1 rounded-full border border-border bg-surface/95 px-2.5 py-1 text-[11px] font-medium text-foreground shadow-md hover:bg-accent cursor-pointer"
        >
          <ArrowDown className="size-3" />
          <span>回到底部</span>
        </button>
      )}
    </div>
  );
}

/** Formats API or runtime errors into user-readable error card copy. */
export function describeCopilotError(code: string | undefined, message: string): {
  title: string;
  description: string;
} {
  if (code === 'model_unavailable') {
    return {
      title: '模型服务暂不可用（503 model_unavailable）',
      description:
        message || '服务端未配置可用模型凭证，请检查环境变量后重启服务。',
    };
  }
  if (code === 'agent_busy') {
    return {
      title: '当前项目助手仍在处理上一轮请求',
      description: message || '请等待本轮完成或先点击「停止」后再发送新指令。',
    };
  }
  return {
    title: '请求未能完成',
    description: message,
  };
}
