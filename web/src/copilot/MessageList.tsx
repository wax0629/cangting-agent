import * as React from 'react';
import {
  AlertTriangle,
  ArrowDown,
  BookOpen,
  Bot,
  Brain,
  ChevronRight,
  ClipboardList,
  FileCheck2,
  FileText,
  FolderKanban,
  Loader2,
  Lock,
  ShieldAlert,
  ShieldCheck,
  Sparkles,
  StopCircle,
  Users,
} from 'lucide-react';
import type { StreamContentBlock, StreamDraft } from '../api/sse';
import type {
  ContentBlock,
  ProjectDetailResponse,
  SessionActionView,
  SessionMessageView,
  SessionRunView,
} from '../api/types';
import { Badge, Banner } from '../components/ui';
import { parsePromptWithContexts } from '../lib/copilotContext';
import { cn, formatTimestamp } from '../lib/utils';
import type { SidePeekTarget, WorkbenchView } from '../store/WorkbenchContext';
import { ActionTrace } from './ActionTrace';
import {
  buildToolContextMap,
  detectSelfHealedActions,
  formatDisplayPath,
  getToolContext,
  makeToolUseKey,
  normalizeWorkspacePath,
  summarizeSessionAction,
  type ActionDisplaySummary,
  type ToolContextEntry,
} from './actionUtils';
import {
  buildEntityMatcher,
  buildTurnProcessSummary,
  extractTurnRelatedLinks,
  matchExactCodeEntity,
  splitTextWithEntities,
  type CopilotNavAction,
  type EntityMatcher,
  type TurnRelatedLink,
} from './copilotLinks';

const LazyMarkdownRenderer = React.lazy(
  () => import('../components/ui/markdown-renderer')
);

/**
 * Streaming-safe GFM Markdown renderer with optional real-entity inline navigation
 * (never alters links, fenced code blocks, or injects raw HTML).
 */
const CopilotMarkdown = React.memo(function CopilotMarkdown({
  content,
  className,
  entityMatcher,
  onNavigate,
}: {
  content: string;
  className?: string;
  entityMatcher?: EntityMatcher;
  onNavigate?: (action: CopilotNavAction) => void;
}) {
  const renderText = React.useMemo(() => {
    if (!entityMatcher || !entityMatcher.regex || !onNavigate) return undefined;
    return (text: string): React.ReactNode => {
      const segments = splitTextWithEntities(text, entityMatcher);
      if (segments.length === 1 && segments[0].type === 'text') {
        return text;
      }
      return segments.map((seg, idx) => {
        if (seg.type === 'text') {
          return <React.Fragment key={idx}>{seg.value}</React.Fragment>;
        }
        return (
          <button
            key={`${idx}-${seg.entry.term}`}
            type="button"
            data-testid="copilot-entity-link"
            data-entity-kind={seg.entry.action.kind}
            title={seg.entry.tooltip}
            onClick={() => onNavigate(seg.entry.action)}
            className="inline cursor-pointer rounded-xs border-b border-dashed border-foreground/35 px-0.5 font-medium text-foreground transition-colors hover:border-foreground hover:bg-accent/75"
          >
            {seg.value}
          </button>
        );
      });
    };
  }, [entityMatcher, onNavigate]);

  const renderInlineCode = React.useMemo(() => {
    if (!entityMatcher || !onNavigate) return undefined;
    return (rawCode: string): React.ReactNode | null => {
      const matched = matchExactCodeEntity(rawCode, entityMatcher);
      if (!matched) return null;
      return (
        <button
          type="button"
          data-testid="copilot-entity-link"
          data-entity-kind={matched.action.kind}
          title={matched.tooltip}
          onClick={() => onNavigate(matched.action)}
          className="inline cursor-pointer rounded border border-border/70 bg-muted/60 px-1 py-0 font-mono text-[11px] font-medium text-foreground transition-colors hover:border-foreground/30 hover:bg-accent"
        >
          {matched.label}
        </button>
      );
    };
  }, [entityMatcher, onNavigate]);

  return (
    <div className={cn('prose-workbench text-[12.5px] leading-[1.65]', className)}>
      <React.Suspense
        fallback={<div className="whitespace-pre-wrap break-words">{content}</div>}
      >
        <LazyMarkdownRenderer
          content={content}
          renderText={renderText}
          renderInlineCode={renderInlineCode}
        />
      </React.Suspense>
    </div>
  );
});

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

interface PendingToolItem {
  key: string;
  toolName: string;
  displayPath: string;
}

function collectPendingTools(
  steps: AssistantTurnStep[],
  knownToolUseKeys: Set<string>,
  projectId?: string | null
): PendingToolItem[] {
  const pending: PendingToolItem[] = [];
  for (const step of steps) {
    if (!step.pendingStreamBlocks || !step.runId) continue;
    for (let idx = 0; idx < step.pendingStreamBlocks.length; idx += 1) {
      const block = step.pendingStreamBlocks[idx];
      if (block.type !== 'tool_use' || !block.tool_name) continue;
      if (
        block.tool_use_id &&
        knownToolUseKeys.has(makeToolUseKey(step.runId, step.stepNo, block.tool_use_id))
      ) {
        continue;
      }
      const inputObj =
        block.tool_input && typeof block.tool_input === 'object'
          ? (block.tool_input as Record<string, unknown>)
          : null;
      const rawPath = typeof inputObj?.path === 'string' ? inputObj.path : '';
      const displayPath = rawPath
        ? formatDisplayPath(normalizeWorkspacePath(rawPath), projectId)
        : '';
      pending.push({
        key: `${step.key}::${block.tool_use_id ?? idx}`,
        toolName: block.tool_name,
        displayPath,
      });
    }
  }
  return pending;
}

interface AssistantTurnStep {
  key: string;
  runId?: string;
  stepNo: number;
  isStreaming: boolean;
  thinkingText: string;
  hasRedactedThinking: boolean;
  text: string;
  actions: SessionActionView[];
  pendingStreamBlocks?: StreamContentBlock[];
  stopReason?: string;
  errorMessage?: string;
}

interface AssistantTurn {
  id: string;
  runId?: string;
  steps: AssistantTurnStep[];
  isStreaming: boolean;
}

type TimelineItem =
  | { kind: 'user'; id: string; text: string; createdAt?: string }
  | { kind: 'assistant_turn'; turn: AssistantTurn };

function renderRelatedLinkIcon(link: TurnRelatedLink) {
  switch (link.category) {
    case 'deliverable':
      if (link.auditState === 'pass') {
        return <ShieldCheck className="size-3 shrink-0 text-emerald-600" />;
      }
      if (link.auditState === 'block') {
        return <ShieldAlert className="size-3 shrink-0 text-red-600" />;
      }
      return <FileCheck2 className="size-3 shrink-0 text-muted-foreground" />;
    case 'board':
    case 'board_item':
      return <FolderKanban className="size-3 shrink-0 text-muted-foreground" />;
    case 'card':
      return <ClipboardList className="size-3 shrink-0 text-muted-foreground" />;
    case 'people':
      return <Users className="size-3 shrink-0 text-muted-foreground" />;
    case 'company_manual':
      return <BookOpen className="size-3 shrink-0 text-muted-foreground" />;
    case 'agent_md':
      return <Brain className="size-3 shrink-0 text-muted-foreground" />;
    case 'source':
      return <FileText className="size-3 shrink-0 text-muted-foreground" />;
  }
}

interface TurnWorkProcessProps {
  turn: AssistantTurn;
  hasFinalAnswer: boolean;
  isSessionRunning: boolean;
  turnActions: SessionActionView[];
  actionSummaries: ActionDisplaySummary[];
  pendingTools: PendingToolItem[];
  thinkingSteps: { key: string; text: string; redacted: boolean }[];
  intermediateNotes: { key: string; text: string }[];
  projectId?: string | null;
  toolContextMap: Map<string, ToolContextEntry>;
  existingDocPaths?: ReadonlySet<string>;
  healedByActionId: Set<string>;
  recoveredBlockedIds: Set<string>;
  onOpenSidePeek: (target: SidePeekTarget) => void;
}

function TurnWorkProcess({
  turn,
  hasFinalAnswer,
  isSessionRunning,
  turnActions,
  actionSummaries,
  pendingTools,
  thinkingSteps,
  intermediateNotes,
  projectId,
  toolContextMap,
  existingDocPaths,
  healedByActionId,
  recoveredBlockedIds,
  onOpenSidePeek,
}: TurnWorkProcessProps) {
  const processSummary = React.useMemo(
    () =>
      buildTurnProcessSummary(
        turnActions,
        actionSummaries,
        healedByActionId,
        turn.isStreaming,
        pendingTools.map((p) => p.toolName)
      ),
    [turnActions, actionSummaries, healedByActionId, turn.isStreaming, pendingTools]
  );

  const isActiveProcess =
    turn.isStreaming ||
    processSummary.hasRunningAction ||
    (isSessionRunning && !hasFinalAnswer);
  // Keep expanded while running, between steps (no final answer yet), or when interception/error needs attention.
  const shouldAutoExpand =
    isActiveProcess || processSummary.hasAttentionIssue || !hasFinalAnswer;

  const [expanded, setExpanded] = React.useState(shouldAutoExpand);
  const userToggledRef = React.useRef(false);
  const prevShouldAutoExpandRef = React.useRef(shouldAutoExpand);

  React.useEffect(() => {
    if (shouldAutoExpand && !userToggledRef.current) {
      setExpanded(true);
    } else if (
      prevShouldAutoExpandRef.current &&
      !shouldAutoExpand &&
      !userToggledRef.current
    ) {
      setExpanded(false);
    }
    prevShouldAutoExpandRef.current = shouldAutoExpand;
  }, [shouldAutoExpand]);

  const allInterceptedHealed =
    processSummary.interceptedCount > 0 &&
    processSummary.selfHealedCount >= processSummary.interceptedCount;

  return (
    <div
      data-testid="copilot-work-process"
      className={cn(
        'min-w-0 rounded-lg border transition-colors',
        processSummary.interceptedCount > 0 && !allInterceptedHealed
          ? 'border-red-500/25 bg-red-500/[0.03]'
          : 'border-border/75 bg-muted/25'
      )}
    >
      <button
        type="button"
        data-testid="copilot-work-process-toggle"
        aria-expanded={expanded}
        onClick={() => {
          userToggledRef.current = true;
          setExpanded((v) => !v);
        }}
        className="flex w-full min-w-0 items-center justify-between gap-2 px-2.5 py-1.5 text-left text-[11.5px] transition-colors hover:bg-muted/50 rounded-lg cursor-pointer"
      >
        <span className="flex min-w-0 flex-1 items-center gap-1.5">
          <ChevronRight
            className={cn(
              'size-3 shrink-0 text-muted-foreground transition-transform duration-150',
              expanded && 'rotate-90 text-foreground'
            )}
          />
          {isActiveProcess ? (
            <Loader2 className="size-3 shrink-0 animate-spin text-foreground/70" />
          ) : (
            <span
              aria-hidden="true"
              className={cn(
                'size-1.5 shrink-0 rounded-full',
                processSummary.interceptedCount > 0 && !allInterceptedHealed
                  ? 'bg-red-500'
                  : processSummary.errorCount > 0
                    ? 'bg-red-500'
                    : 'bg-emerald-500/80'
              )}
            />
          )}
          <span className="truncate font-medium text-foreground/85">
            {processSummary.headline}
          </span>
        </span>

        <span className="flex shrink-0 items-center gap-1">
          {processSummary.interceptedCount > 0 && (
            <Badge
              variant={allInterceptedHealed ? 'warning' : 'destructive'}
              className="px-1.5 py-0 text-[10px] gap-0.5"
            >
              <ShieldAlert className="size-2.5" />
              {allInterceptedHealed ? '拦截后已修正' : '触发拦截'}
            </Badge>
          )}
          {processSummary.interceptedCount === 0 && processSummary.errorCount > 0 && (
            <Badge variant="destructive" className="px-1.5 py-0 text-[10px] gap-0.5">
              <AlertTriangle className="size-2.5" />
              执行异常
            </Badge>
          )}
          {processSummary.interceptedCount === 0 &&
            processSummary.errorCount === 0 &&
            processSummary.firewallPassCount > 0 && (
              <Badge variant="success" className="px-1.5 py-0 text-[10px] gap-0.5">
                <ShieldCheck className="size-2.5" />
                已过审
              </Badge>
            )}
        </span>
      </button>

      {expanded && (
        <div
          data-testid="copilot-work-process-body"
          className="space-y-1.5 border-t border-border/60 px-2.5 py-2"
        >
          {thinkingSteps.map((th) => (
            <ThinkingBlock
              key={th.key}
              content={th.text}
              redacted={th.redacted}
              isStreaming={
                turn.isStreaming &&
                turn.steps[turn.steps.length - 1]?.key === th.key &&
                !turn.steps[turn.steps.length - 1]?.text &&
                turnActions.length === 0
              }
            />
          ))}

          {intermediateNotes.map((note) => (
            <div
              key={note.key}
              data-testid="copilot-intermediate-note"
              className="border-l-2 border-border/80 pl-2.5 py-0.5 text-[11.5px] leading-relaxed text-muted-foreground whitespace-pre-wrap break-words"
            >
              {note.text}
            </div>
          ))}

          {pendingTools.length > 0 && (
            <div className="space-y-0.5 rounded-md border border-border/60 bg-white/70 px-2 py-1.5">
              {pendingTools.map((pt) => (
                <div
                  key={pt.key}
                  className="flex items-center gap-1.5 text-xs text-muted-foreground"
                >
                  <span
                    aria-hidden="true"
                    className="size-1.5 shrink-0 rounded-full bg-brand animate-pulse"
                  />
                  <span className="font-medium text-foreground">准备调用 {pt.toolName}</span>
                  {pt.displayPath && (
                    <span className="truncate font-mono text-[11px]">· {pt.displayPath}</span>
                  )}
                </div>
              ))}
            </div>
          )}

          {turnActions.length > 0 && (
            <ActionTrace
              actions={turnActions}
              projectId={projectId}
              toolContextMap={toolContextMap}
              existingDocPaths={existingDocPaths}
              healedByActionId={healedByActionId}
              recoveredBlockedIds={recoveredBlockedIds}
              onOpenSidePeek={onOpenSidePeek}
            />
          )}
        </div>
      )}
    </div>
  );
}

interface AssistantTurnBlockProps {
  turn: AssistantTurn;
  isLatestTurn: boolean;
  isSessionRunning: boolean;
  projectId?: string | null;
  projectDetail: ProjectDetailResponse | null;
  allMessages: SessionMessageView[];
  isLatestBoardMutationTurn: boolean;
  knownToolUseKeys: Set<string>;
  toolContextMap: Map<string, ToolContextEntry>;
  existingDocPaths?: ReadonlySet<string>;
  healedByActionId: Set<string>;
  recoveredBlockedIds: Set<string>;
  entityMatcher: EntityMatcher;
  onOpenSidePeek: (target: SidePeekTarget) => void;
  onNavigate: (action: CopilotNavAction) => void;
}

const AssistantTurnBlock = React.memo(function AssistantTurnBlock({
  turn,
  isLatestTurn,
  isSessionRunning,
  projectId,
  projectDetail,
  allMessages,
  isLatestBoardMutationTurn,
  knownToolUseKeys,
  toolContextMap,
  existingDocPaths,
  healedByActionId,
  recoveredBlockedIds,
  entityMatcher,
  onOpenSidePeek,
  onNavigate,
}: AssistantTurnBlockProps) {
  const turnActions = React.useMemo(
    () => turn.steps.flatMap((step) => step.actions),
    [turn.steps]
  );

  const actionSummaries = React.useMemo(
    () =>
      turnActions.map((act) =>
        summarizeSessionAction(
          act,
          projectId,
          getToolContext(toolContextMap, act),
          existingDocPaths
        )
      ),
    [turnActions, projectId, toolContextMap, existingDocPaths]
  );

  const pendingTools = React.useMemo(
    () => collectPendingTools(turn.steps, knownToolUseKeys, projectId),
    [turn.steps, knownToolUseKeys, projectId]
  );

  // Determine the single final conclusion step; any earlier step prose goes into the collapsible work process.
  let lastTextIdx = -1;
  for (let i = turn.steps.length - 1; i >= 0; i -= 1) {
    if (turn.steps[i].text.trim()) {
      lastTextIdx = i;
      break;
    }
  }

  const finalTextStep = lastTextIdx >= 0 ? turn.steps[lastTextIdx] : null;
  const intermediateNotes: { key: string; text: string }[] = [];
  for (let i = 0; i < lastTextIdx; i += 1) {
    const t = turn.steps[i].text.trim();
    if (t) {
      intermediateNotes.push({ key: turn.steps[i].key, text: t });
    }
  }

  const thinkingSteps = turn.steps
    .filter((s) => Boolean(s.thinkingText) || s.hasRedactedThinking)
    .map((s) => ({
      key: s.key,
      text: s.thinkingText,
      redacted: !s.thinkingText && s.hasRedactedThinking,
    }));

  const hasProcessContainer =
    turnActions.length > 0 || pendingTools.length > 0 || intermediateNotes.length > 0;
  const isThinkingOnlyTurn = !hasProcessContainer && thinkingSteps.length > 0;

  const relatedLinks = React.useMemo(
    () =>
      extractTurnRelatedLinks({
        actions: turnActions,
        summaries: actionSummaries,
        allMessages,
        toolContextMap,
        projectDetail,
        isLatestBoardMutationTurn,
      }),
    [
      turnActions,
      actionSummaries,
      allMessages,
      toolContextMap,
      projectDetail,
      isLatestBoardMutationTurn,
    ]
  );

  const abortedStep = turn.steps.find((s) => s.stopReason === 'aborted') ?? null;
  const errorStep =
    turn.steps.find((s) => s.stopReason !== 'aborted' && Boolean(s.errorMessage)) ?? null;

  const hasAnything =
    hasProcessContainer ||
    isThinkingOnlyTurn ||
    Boolean(finalTextStep) ||
    Boolean(abortedStep) ||
    Boolean(errorStep);

  if (!hasAnything) return null;

  return (
    <div
      data-testid="copilot-assistant-message"
      data-turn-id={turn.id}
      className="space-y-2 min-w-0"
    >
      {hasProcessContainer ? (
        <TurnWorkProcess
          turn={turn}
          hasFinalAnswer={Boolean(finalTextStep)}
          isSessionRunning={isLatestTurn && isSessionRunning}
          turnActions={turnActions}
          actionSummaries={actionSummaries}
          pendingTools={pendingTools}
          thinkingSteps={thinkingSteps}
          intermediateNotes={intermediateNotes}
          projectId={projectId}
          toolContextMap={toolContextMap}
          existingDocPaths={existingDocPaths}
          healedByActionId={healedByActionId}
          recoveredBlockedIds={recoveredBlockedIds}
          onOpenSidePeek={onOpenSidePeek}
        />
      ) : (
        isThinkingOnlyTurn &&
        thinkingSteps.map((th) => {
          const step = turn.steps.find((s) => s.key === th.key);
          const thinkingStillStreaming = Boolean(
            step?.isStreaming &&
              !step.stopReason &&
              !step.text &&
              !step.errorMessage &&
              step.actions.length === 0
          );
          return (
            <ThinkingBlock
              key={th.key}
              content={th.text}
              isStreaming={thinkingStillStreaming}
              redacted={th.redacted}
            />
          );
        })
      )}

      {finalTextStep && (
        <div
          data-testid={finalTextStep.isStreaming ? 'copilot-stream-draft' : 'copilot-turn-answer'}
          className={cn(
            'min-w-0 px-0.5 text-foreground',
            finalTextStep.isStreaming && 'rounded-lg bg-muted/25 px-2.5 py-2'
          )}
        >
          <CopilotMarkdown
            content={finalTextStep.text}
            entityMatcher={entityMatcher}
            onNavigate={onNavigate}
          />
        </div>
      )}

      {relatedLinks.length > 0 && !turn.isStreaming && (
        <div
          data-testid="copilot-turn-links"
          className="flex flex-wrap items-center gap-1.5 pt-0.5"
        >
          {relatedLinks.map((link) => (
            <button
              key={link.key}
              type="button"
              data-testid={`copilot-turn-link-${link.category}`}
              title={link.title}
              onClick={() => onNavigate(link.action)}
              className={cn(
                'inline-flex max-w-full items-center gap-1 rounded-md border px-2 py-0.5 text-[11px] font-medium transition-colors cursor-pointer',
                link.auditState === 'block'
                  ? 'border-red-500/30 bg-red-500/[0.05] text-red-700 hover:bg-red-500/10'
                  : link.mutated
                    ? 'border-border bg-muted/45 text-foreground hover:border-foreground/25 hover:bg-accent'
                    : 'border-border/75 bg-white text-muted-foreground hover:border-foreground/25 hover:bg-muted/40 hover:text-foreground'
              )}
            >
              {renderRelatedLinkIcon(link)}
              <span className="max-w-[200px] truncate">{link.label}</span>
              {link.diffStats &&
                ((link.diffStats.changeCounts &&
                  (link.diffStats.changeCounts.added > 0 ||
                    link.diffStats.changeCounts.modified > 0 ||
                    link.diffStats.changeCounts.removed > 0)) ||
                  link.diffStats.added > 0 ||
                  link.diffStats.removed > 0) && (
                  <span
                    data-testid="copilot-turn-link-diff-stats"
                    className="inline-flex shrink-0 items-center gap-1 pl-0.5 text-[10px] font-medium tabular-nums"
                  >
                    {link.diffStats.changeCounts ? (
                      <>
                        {link.diffStats.changeCounts.added > 0 && (
                          <span className="text-emerald-700" title={`新增 ${link.diffStats.changeCounts.added} 项`}>
                            +{link.diffStats.changeCounts.added}
                          </span>
                        )}
                        {link.diffStats.changeCounts.modified > 0 && (
                          <span className="text-amber-600" title={`修改 ${link.diffStats.changeCounts.modified} 项`}>
                            ~{link.diffStats.changeCounts.modified}
                          </span>
                        )}
                        {link.diffStats.changeCounts.removed > 0 && (
                          <span className="text-rose-600" title={`删除 ${link.diffStats.changeCounts.removed} 项`}>
                            -{link.diffStats.changeCounts.removed}
                          </span>
                        )}
                      </>
                    ) : (
                      <>
                        {link.diffStats.added > 0 && (
                          <span className="text-emerald-700">+{link.diffStats.added}</span>
                        )}
                        {link.diffStats.removed > 0 && (
                          <span className="text-rose-600">-{link.diffStats.removed}</span>
                        )}
                      </>
                    )}
                  </span>
                )}
            </button>
          ))}
        </div>
      )}

      {abortedStep ? (
        <div
          data-testid={abortedStep.isStreaming ? 'copilot-stream-aborted' : 'copilot-message-aborted'}
          className="inline-flex items-center gap-1 text-[11px] text-muted-foreground"
        >
          <StopCircle className="size-3" />
          <span>已手动停止本轮生成</span>
        </div>
      ) : (
        errorStep?.errorMessage && (
          <Banner
            tone="error"
            data-testid={errorStep.isStreaming ? 'copilot-stream-error' : 'copilot-message-error'}
            title={errorStep.isStreaming ? '流式响应中断' : '本轮生成出现异常'}
            description={errorStep.errorMessage}
          />
        )
      )}
    </div>
  );
});

export interface MessageListProps {
  projectId?: string | null;
  projectName?: string;
  projectDetail: ProjectDetailResponse | null;
  messages: SessionMessageView[];
  actions: SessionActionView[];
  runs: SessionRunView[];
  streamingDrafts: StreamDraft[];
  existingDocPaths?: ReadonlySet<string>;
  isRunning: boolean;
  scrollToBottomSignal: number;
  onOpenSidePeek: (target: SidePeekTarget) => void;
  onNavigateView: (view: WorkbenchView) => void;
  onNavigatePerson: (personId: string) => void;
}

const BOTTOM_PIN_THRESHOLD_PX = 48;

export function MessageList({
  projectId,
  projectName,
  projectDetail,
  messages,
  actions,
  runs,
  streamingDrafts,
  existingDocPaths,
  isRunning,
  scrollToBottomSignal,
  onOpenSidePeek,
  onNavigateView,
  onNavigatePerson,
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

  const entitySignature = React.useMemo(() => {
    if (!projectDetail) return '';
    const delivs = projectDetail.deliverables.map((d) => d.rel_path).join('|');
    const sources = projectDetail.sources.map((s) => s.rel_path).join('|');
    const people = projectDetail.people.people
      .map((p) => `${p.id}:${p.name}`)
      .join('|');
    return `${projectDetail.project.id}::${delivs}::${sources}::${people}`;
  }, [projectDetail]);

  const latestDetailForMatcherRef = React.useRef(projectDetail);
  latestDetailForMatcherRef.current = projectDetail;

  const entityMatcher = React.useMemo(
    () => buildEntityMatcher(entitySignature ? latestDetailForMatcherRef.current : null),
    [entitySignature]
  );

  const handleNavAction = React.useCallback(
    (action: CopilotNavAction) => {
      switch (action.kind) {
        case 'side_peek':
          onOpenSidePeek(action.target);
          break;
        case 'view':
          onNavigateView(action.view);
          break;
        case 'view_with_diff':
          onNavigateView(action.view);
          onOpenSidePeek({ kind: 'ai_diff', diff: action.diff });
          break;
        case 'person':
          onNavigatePerson(action.personId);
          break;
        case 'board_item':
          onNavigateView('board');
          onOpenSidePeek({ kind: 'board_item', itemId: action.itemId });
          break;
      }
    },
    [onNavigatePerson, onNavigateView, onOpenSidePeek]
  );

  // Attach every SessionActionView to at most one persisted message or active streaming draft,
  // then consolidate consecutive multi-step assistant entries of a turn into one cohesive turn.
  const { timelineItems, visibleDrafts, trailingActions, latestBoardMutationTurnId } =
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

      const pushMap = (
        map: Map<string, SessionActionView[]>,
        key: string,
        act: SessionActionView
      ) => {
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

      const items: TimelineItem[] = [];
      let openTurn: AssistantTurn | null = null;

      const flushTurn = () => {
        if (openTurn && openTurn.steps.length > 0) {
          items.push({ kind: 'assistant_turn', turn: openTurn });
        }
        openTurn = null;
      };

      for (const msg of visibleMessages) {
        if (msg.role === 'user') {
          const userText = extractText(msg.content ?? []);
          if (!userText) continue;
          flushTurn();
          items.push({
            kind: 'user',
            id: msg.id,
            text: userText,
            createdAt: msg.created_at,
          });
          continue;
        }

        const text = extractText(msg.content ?? []);
        const thinking = extractThinking(msg.content ?? []);
        const attachedActions = byMsg.get(msg.id) ?? [];
        const hasBody =
          Boolean(text) ||
          Boolean(thinking.text) ||
          thinking.hasRedacted ||
          attachedActions.length > 0 ||
          Boolean(msg.error_message) ||
          msg.stop_reason === 'aborted';
        if (!hasBody) continue;

        const canMergeIntoOpen =
          openTurn !== null &&
          (!openTurn.runId || !msg.run_id || openTurn.runId === msg.run_id);

        if (!canMergeIntoOpen) {
          flushTurn();
          openTurn = {
            id: msg.id,
            runId: msg.run_id || undefined,
            steps: [],
            isStreaming: false,
          };
        }

        openTurn!.steps.push({
          key: msg.id,
          runId: msg.run_id || undefined,
          stepNo: msg.step_no,
          isStreaming: false,
          thinkingText: thinking.text,
          hasRedactedThinking: thinking.hasRedacted,
          text,
          actions: attachedActions,
          stopReason: msg.stop_reason,
          errorMessage: msg.error_message,
        });
      }

      // Merge active streaming drafts into matching run turn or append as a new active turn.
      for (const draft of activeDrafts) {
        const draftKey = `${draft.run_id}::${draft.step_no}`;
        const text = extractText(draft.content);
        const thinking = extractThinking(draft.content);
        const attachedActions = byDraft.get(draftKey) ?? [];
        const step: AssistantTurnStep = {
          key: draftKey,
          runId: draft.run_id,
          stepNo: draft.step_no,
          isStreaming: true,
          thinkingText: thinking.text,
          hasRedactedThinking: thinking.hasRedacted,
          text,
          actions: attachedActions,
          pendingStreamBlocks: draft.content,
          stopReason: draft.stop_reason,
          errorMessage: draft.error,
        };

        if (openTurn && openTurn.runId && openTurn.runId === draft.run_id) {
          openTurn.steps.push(step);
          openTurn.isStreaming = true;
        } else {
          flushTurn();
          openTurn = {
            id: `draft-${draft.run_id}`,
            runId: draft.run_id,
            steps: [step],
            isStreaming: true,
          };
        }
      }

      // Attach trailing actions (SSE action.updated before assistant message/draft arrives).
      for (const act of trailing) {
        const stepKey = `trailing-${act.run_id}::${act.step_no}`;
        const isLive = act.state === 'running' || act.state === 'pending';

        if (openTurn && openTurn.runId && openTurn.runId === act.run_id) {
          const existingStep = openTurn.steps.find((s) => s.key === stepKey);
          if (existingStep) {
            existingStep.actions.push(act);
          } else {
            openTurn.steps.push({
              key: stepKey,
              runId: act.run_id,
              stepNo: act.step_no,
              isStreaming: isLive,
              thinkingText: '',
              hasRedactedThinking: false,
              text: '',
              actions: [act],
            });
          }
          if (isLive) openTurn.isStreaming = true;
        } else {
          flushTurn();
          openTurn = {
            id: `trailing-${act.run_id}`,
            runId: act.run_id,
            steps: [
              {
                key: stepKey,
                runId: act.run_id,
                stepNo: act.step_no,
                isStreaming: isLive,
                thinkingText: '',
                hasRedactedThinking: false,
                text: '',
                actions: [act],
              },
            ],
            isStreaming: isLive,
          };
        }
      }

      flushTurn();

      let latestBoardTurn: string | null = null;
      for (const item of items) {
        if (item.kind !== 'assistant_turn') continue;
        const touchedBoard = item.turn.steps.some((step) =>
          step.actions.some((act) => {
            if (act.tool_name !== 'write' && act.tool_name !== 'edit') return false;
            if (act.state !== 'ACCEPTED' || act.result_is_error || act.error_message) {
              return false;
            }
            const raw = act.resolved_target || act.result_metadata?.path || '';
            return normalizeWorkspacePath(raw).toLowerCase().endsWith('/board.json');
          })
        );
        if (touchedBoard) {
          latestBoardTurn = item.turn.id;
        }
      }

      return {
        timelineItems: items,
        visibleDrafts: activeDrafts,
        trailingActions: trailing,
        latestBoardMutationTurnId: latestBoardTurn,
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
    timelineItems.length > 0 ||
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
            'space-y-4',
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
              {timelineItems.map((item, idx) => {
                if (item.kind === 'user') {
                  const parsed = parsePromptWithContexts(item.text);
                  return (
                    <div
                      key={item.id}
                      data-testid="copilot-user-message"
                      className="flex flex-col items-end gap-1"
                    >
                      {parsed && (
                        <div className="flex max-w-[88%] flex-wrap justify-end gap-1">
                          {parsed.contexts.map((ctx, cIdx) => (
                            <span
                              key={`${item.id}-ctx-${cIdx}`}
                              data-testid="copilot-user-context-tag"
                              title={ctx.fullLine}
                              className="inline-flex max-w-full items-center gap-1 rounded-md border border-border/80 bg-muted/50 px-2 py-0.5 text-[10.5px] text-muted-foreground"
                            >
                              <span className="shrink-0 font-medium text-foreground/70">
                                {ctx.kindLabel}
                              </span>
                              <span className="truncate">{ctx.label}</span>
                            </span>
                          ))}
                        </div>
                      )}
                      <div className="max-w-[88%] rounded-2xl bg-accent px-3 py-1.5 text-xs leading-relaxed text-foreground whitespace-pre-wrap break-words">
                        {parsed ? parsed.userText : item.text}
                      </div>
                      {item.createdAt && (
                        <span className="px-1 text-[10px] text-muted-foreground/80 tabular-nums">
                          {formatTimestamp(item.createdAt)}
                        </span>
                      )}
                    </div>
                  );
                }

                return (
                  <AssistantTurnBlock
                    key={item.turn.id}
                    turn={item.turn}
                    isLatestTurn={idx === timelineItems.length - 1}
                    isSessionRunning={isRunning}
                    projectId={projectId}
                    projectDetail={projectDetail}
                    allMessages={messages}
                    isLatestBoardMutationTurn={item.turn.id === latestBoardMutationTurnId}
                    knownToolUseKeys={knownToolUseKeys}
                    toolContextMap={toolContextMap}
                    existingDocPaths={existingDocPaths}
                    healedByActionId={healedByActionId}
                    recoveredBlockedIds={recoveredBlockedIds}
                    entityMatcher={entityMatcher}
                    onOpenSidePeek={onOpenSidePeek}
                    onNavigate={handleNavAction}
                  />
                );
              })}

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
