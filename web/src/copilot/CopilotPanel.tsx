import * as React from 'react';
import { Bot, CheckSquare, Loader2 } from 'lucide-react';
import { isApiError } from '../api/client';
import type { SseConnectionStatus } from '../api/sse';
import { Badge, Banner } from '../components/ui';
import {
  BOARD_DRAG_MIME,
  buildBoardItemContext,
  composePromptWithContexts,
} from '../lib/copilotContext';
import { formatErrorMessage, useWorkbench } from '../store/WorkbenchContext';
import { Composer } from './Composer';
import { MessageList, describeCopilotError } from './MessageList';
import { buildExistingDocPaths, buildToolContextMap } from './actionUtils';

function updateProjectIdSet(
  set: ReadonlySet<string>,
  projectId: string,
  present: boolean
): Set<string> {
  const next = new Set(set);
  if (present) {
    next.add(projectId);
  } else {
    next.delete(projectId);
  }
  return next;
}

interface PanelErrorState {
  title: string;
  description: string;
}

function renderSseStatus(status: SseConnectionStatus): {
  label: string;
  connected: boolean;
} {
  switch (status) {
    case 'open':
      return { label: '实时同步', connected: true };
    case 'reconnecting':
      return { label: '重连中', connected: false };
    case 'closed':
      return { label: '已断开', connected: false };
    default:
      return { label: '连接中', connected: false };
  }
}

/**
 * Right-column persistent AI Sales Copilot panel:
 * streaming timeline, collapsible workspace tool trace with firewall interception highlights,
 * drag-and-drop board card context attachment, quick prompts, and run abort control.
 */
export function CopilotPanel() {
  const {
    selectedProjectId,
    projectDetail,
    explicitResetVersion,
    models,
    defaultModel,
    modelsLoading,
    modelsError,
    sseStatus,
    streamingDrafts,
    mergedSessionActions,
    submitPrompt,
    abortRun,
    openSidePeek,
    setActiveView,
    navigateToPerson,
    copilotDraftPrefill,
    consumeCopilotDraftPrefill,
    copilotContexts,
    copilotFocusSeq,
    attachCopilotContext,
    removeCopilotContext,
    clearCopilotContexts,
    activeDragBoardItemId,
    setActiveDragBoardItemId,
    pushToast,
  } = useWorkbench();

  const [input, setInputState] = React.useState('');
  const inputVersionRef = React.useRef(0);
  const setInput = React.useCallback((next: string) => {
    inputVersionRef.current += 1;
    setInputState(next);
  }, []);
  const textareaRef = React.useRef<HTMLTextAreaElement | null>(null);
  const lastPrefillSeqRef = React.useRef(0);
  const lastFocusSeqRef = React.useRef(0);
  const [boardDragOver, setBoardDragOver] = React.useState(false);
  const [sendingProjects, setSendingProjects] = React.useState<ReadonlySet<string>>(
    () => new Set()
  );
  const [abortingProjects, setAbortingProjects] = React.useState<ReadonlySet<string>>(
    () => new Set()
  );
  const [panelError, setPanelError] = React.useState<PanelErrorState | null>(null);
  const [scrollToBottomSignal, setScrollToBottomSignal] = React.useState(0);

  const sendingProjectsRef = React.useRef<Set<string>>(new Set());
  const abortingProjectsRef = React.useRef<Set<string>>(new Set());

  const activeProjectId = projectDetail?.project.id ?? selectedProjectId;
  const activeProjectIdRef = React.useRef(selectedProjectId);
  activeProjectIdRef.current = selectedProjectId;

  const activeContexts = React.useMemo(
    () =>
      activeProjectId
        ? copilotContexts.filter((ctx) => ctx.projectId === activeProjectId)
        : [],
    [activeProjectId, copilotContexts]
  );

  const session = projectDetail?.session ?? null;
  const sessionId = session?.session_id ?? null;
  const isRunning = session?.status === 'running';
  const sending = Boolean(activeProjectId && sendingProjects.has(activeProjectId));
  const aborting = Boolean(activeProjectId && abortingProjects.has(activeProjectId));
  const activeModelRef = session?.active_model || defaultModel || '';

  const isConfirmedModelUnavailable =
    !modelsLoading &&
    models.length === 0 &&
    ((isApiError(modelsError) && modelsError.code === 'model_unavailable') ||
      (modelsError === null && !activeModelRef && !isRunning));
  const showModelsLoadWarning =
    !modelsLoading &&
    models.length === 0 &&
    modelsError !== null &&
    !isConfirmedModelUnavailable;

  const sseIndicator = renderSseStatus(sseStatus);

  const existingDocPaths = React.useMemo(() => {
    const contextMap = buildToolContextMap(session?.messages ?? [], streamingDrafts);
    return buildExistingDocPaths(projectDetail, mergedSessionActions, contextMap);
  }, [mergedSessionActions, projectDetail, session?.messages, streamingDrafts]);

  const focusComposerTextarea = React.useCallback(() => {
    const doFocus = () => {
      const el = textareaRef.current;
      if (!el) return;
      el.focus();
      const len = el.value.length;
      el.setSelectionRange?.(len, len);
    };
    if (typeof window !== 'undefined' && typeof window.requestAnimationFrame === 'function') {
      window.requestAnimationFrame(doFocus);
    } else {
      doFocus();
    }
  }, []);

  // Clear unsent draft, attached contexts, and transient error only on project switch,
  // explicit workspace reset, or a replaced persistent session ID—never on routine SSE resync_required.
  const prevProjectIdRef = React.useRef<string | null>(selectedProjectId);
  const prevExplicitResetRef = React.useRef(explicitResetVersion);
  const prevSessionIdentityRef = React.useRef<{
    projectId: string | null;
    sessionId: string | null;
  }>({ projectId: selectedProjectId, sessionId });

  React.useEffect(() => {
    const projectChanged =
      prevProjectIdRef.current !== null && prevProjectIdRef.current !== selectedProjectId;
    const explicitReset = prevExplicitResetRef.current !== explicitResetVersion;
    const sameProjectSessionReplaced =
      !projectChanged &&
      selectedProjectId !== null &&
      prevSessionIdentityRef.current.projectId === selectedProjectId &&
      prevSessionIdentityRef.current.sessionId !== null &&
      sessionId !== null &&
      prevSessionIdentityRef.current.sessionId !== sessionId;

    if (projectChanged || explicitReset || sameProjectSessionReplaced) {
      setPanelError(null);
      setInput('');
      setBoardDragOver(false);
      if (explicitReset) {
        clearCopilotContexts();
      } else if (sameProjectSessionReplaced && selectedProjectId) {
        clearCopilotContexts(selectedProjectId);
      }
    }

    prevProjectIdRef.current = selectedProjectId;
    prevExplicitResetRef.current = explicitResetVersion;
    if (projectChanged || explicitReset) {
      prevSessionIdentityRef.current = { projectId: selectedProjectId, sessionId };
    } else if (sessionId !== null) {
      prevSessionIdentityRef.current = { projectId: selectedProjectId, sessionId };
    }
  }, [clearCopilotContexts, explicitResetVersion, selectedProjectId, sessionId]);

  React.useEffect(() => {
    if (!copilotDraftPrefill) return;
    if (copilotDraftPrefill.seq === lastPrefillSeqRef.current) return;
    if (activeProjectId && copilotDraftPrefill.projectId !== activeProjectId) return;
    lastPrefillSeqRef.current = copilotDraftPrefill.seq;
    setInput(copilotDraftPrefill.text);
    consumeCopilotDraftPrefill(copilotDraftPrefill.seq);
    focusComposerTextarea();
  }, [copilotDraftPrefill, activeProjectId, consumeCopilotDraftPrefill, focusComposerTextarea]);

  React.useEffect(() => {
    if (copilotFocusSeq === 0 || copilotFocusSeq === lastFocusSeqRef.current) return;
    lastFocusSeqRef.current = copilotFocusSeq;
    focusComposerTextarea();
  }, [copilotFocusSeq, focusComposerTextarea]);

  React.useEffect(() => {
    if (!boardDragOver) return;
    const clearOver = () => setBoardDragOver(false);
    window.addEventListener('dragend', clearOver);
    return () => window.removeEventListener('dragend', clearOver);
  }, [boardDragOver]);

  const hasBoardDragPayload = React.useCallback(
    (dataTransfer: DataTransfer | null | undefined): boolean => {
      if (activeDragBoardItemId) return true;
      const types = Array.from(dataTransfer?.types ?? []);
      return types.includes(BOARD_DRAG_MIME);
    },
    [activeDragBoardItemId]
  );

  const handlePanelDragOver = React.useCallback(
    (e: React.DragEvent<HTMLDivElement>) => {
      if (!projectDetail || !hasBoardDragPayload(e.dataTransfer)) return;
      e.preventDefault();
      if (e.dataTransfer) {
        e.dataTransfer.dropEffect = 'copy';
      }
      if (!boardDragOver) {
        setBoardDragOver(true);
      }
    },
    [boardDragOver, hasBoardDragPayload, projectDetail]
  );

  const handlePanelDragLeave = React.useCallback(
    (e: React.DragEvent<HTMLDivElement>) => {
      if (!e.currentTarget.contains(e.relatedTarget as Node | null)) {
        setBoardDragOver(false);
      }
    },
    []
  );

  const handlePanelDrop = React.useCallback(
    (e: React.DragEvent<HTMLDivElement>) => {
      if (!projectDetail || !hasBoardDragPayload(e.dataTransfer)) return;
      e.preventDefault();
      setBoardDragOver(false);
      const itemId =
        e.dataTransfer?.getData(BOARD_DRAG_MIME) ||
        activeDragBoardItemId ||
        '';
      setActiveDragBoardItemId(null);
      if (!itemId) return;
      const boardItem = projectDetail.board.items.find((entry) => entry.id === itemId);
      if (!boardItem) return;
      const personName = boardItem.target_person_id
        ? projectDetail.people.people.find((p) => p.id === boardItem.target_person_id)?.name
        : undefined;
      attachCopilotContext(
        buildBoardItemContext(projectDetail.project.id, boardItem, personName),
        { openPanel: true }
      );
    },
    [
      activeDragBoardItemId,
      attachCopilotContext,
      hasBoardDragPayload,
      projectDetail,
      setActiveDragBoardItemId,
    ]
  );

  const handleSend = React.useCallback(
    async (
      rawPrompt: string,
      options?: { clearInput?: boolean; attachContexts?: boolean }
    ) => {
      const trimmed = rawPrompt.trim();
      if (!trimmed || !projectDetail || projectDetail.session?.status === 'running') return;

      const originatingProjectId = projectDetail.project.id;
      if (sendingProjectsRef.current.has(originatingProjectId)) {
        return;
      }

      const contextsToAttach =
        options?.attachContexts !== false ? activeContexts : [];
      const finalPrompt = composePromptWithContexts(trimmed, contextsToAttach);
      const sentInputVersion = inputVersionRef.current;

      sendingProjectsRef.current.add(originatingProjectId);
      setSendingProjects((prev) => updateProjectIdSet(prev, originatingProjectId, true));
      setPanelError(null);
      setScrollToBottomSignal((n) => n + 1);

      try {
        await submitPrompt(finalPrompt, { projectId: originatingProjectId });
        if (
          options?.clearInput &&
          activeProjectIdRef.current === originatingProjectId &&
          inputVersionRef.current === sentInputVersion
        ) {
          setInput('');
        }
        if (contextsToAttach.length > 0) {
          clearCopilotContexts(originatingProjectId);
        }
      } catch (err) {
        const code = isApiError(err) ? err.code : undefined;
        const described = describeCopilotError(code, formatErrorMessage(err));
        if (activeProjectIdRef.current === originatingProjectId) {
          setPanelError({
            title: described.title,
            description: described.description,
          });
        }
        pushToast({
          tone: 'error',
          title: '发送指令失败',
          description: described.description,
        });
      } finally {
        sendingProjectsRef.current.delete(originatingProjectId);
        setSendingProjects((prev) => updateProjectIdSet(prev, originatingProjectId, false));
      }
    },
    [activeContexts, clearCopilotContexts, projectDetail, pushToast, submitPrompt]
  );

  const handleAbort = React.useCallback(async () => {
    if (!projectDetail) return;
    const originatingProjectId = projectDetail.project.id;
    if (abortingProjectsRef.current.has(originatingProjectId)) return;

    abortingProjectsRef.current.add(originatingProjectId);
    setAbortingProjects((prev) => updateProjectIdSet(prev, originatingProjectId, true));
    try {
      const res = await abortRun();
      if (res.aborted) {
        pushToast({
          tone: 'info',
          title: '已请求停止当前生成',
        });
      }
    } catch (err) {
      const desc = formatErrorMessage(err);
      if (activeProjectIdRef.current === originatingProjectId) {
        setPanelError({
          title: '停止任务失败',
          description: desc,
        });
      }
      pushToast({
        tone: 'error',
        title: '停止任务失败',
        description: desc,
      });
    } finally {
      abortingProjectsRef.current.delete(originatingProjectId);
      setAbortingProjects((prev) => updateProjectIdSet(prev, originatingProjectId, false));
    }
  }, [abortRun, projectDetail, pushToast]);

  return (
    <div
      data-testid="copilot-panel"
      data-drag-over={boardDragOver ? 'true' : undefined}
      onDragOver={handlePanelDragOver}
      onDragLeave={handlePanelDragLeave}
      onDrop={handlePanelDrop}
      className="relative flex h-full flex-col bg-white"
    >
      <header className="flex h-12 shrink-0 items-center justify-between gap-2 border-b border-border/80 px-4">
        <div className="flex min-w-0 items-center gap-2">
          <div className="flex size-6 shrink-0 items-center justify-center rounded-md bg-muted text-foreground/80">
            <Bot className="size-3.5" />
          </div>
          <span className="truncate text-[13px] font-semibold text-foreground">
            AI 销售助手
          </span>
          {isRunning && (
            <Badge variant="muted" className="gap-1">
              <Loader2 className="size-2.5 animate-spin text-foreground/70" />
              <span>运行中</span>
            </Badge>
          )}
        </div>

        <span
          title={`实时连接状态：${sseIndicator.label}`}
          className="inline-flex shrink-0 items-center gap-1.5 text-[11px] text-muted-foreground"
        >
          <span
            aria-hidden="true"
            className={
              sseIndicator.connected
                ? 'size-1.5 rounded-full bg-emerald-500'
                : 'size-1.5 rounded-full bg-amber-500 animate-pulse'
            }
          />
          <span>{sseIndicator.label}</span>
        </span>
      </header>

      {(isConfirmedModelUnavailable || showModelsLoadWarning || panelError) && (
        <div className="shrink-0 space-y-2 border-b border-border/70 bg-muted/20 px-3 py-2">
          {isConfirmedModelUnavailable && (
            <Banner
              tone="warning"
              data-testid="copilot-model-unavailable"
              title="模型服务暂不可用（503 model_unavailable）"
              description="服务端未检测到可用模型凭证，仍可查阅项目工作区与历史记录，配置 API Key 后即可发起对话。"
            />
          )}
          {showModelsLoadWarning && (
            <Banner
              tone="warning"
              data-testid="copilot-models-load-error"
              title="暂未能加载模型服务状态"
              description={
                isRunning
                  ? '模型状态请求暂未成功，不影响当前正在执行的对话任务。'
                  : '获取模型状态失败，仍可尝试直接发送或稍后刷新页面重试。'
              }
            />
          )}
          {panelError && (
            <Banner
              tone="error"
              data-testid="copilot-error-card"
              title={panelError.title}
              description={panelError.description}
              onDismiss={() => setPanelError(null)}
            />
          )}
        </div>
      )}

      <MessageList
        projectId={activeProjectId}
        projectName={projectDetail?.project.name}
        projectDetail={projectDetail}
        messages={session?.messages ?? []}
        actions={mergedSessionActions}
        runs={session?.runs ?? []}
        streamingDrafts={streamingDrafts}
        existingDocPaths={existingDocPaths}
        isRunning={isRunning}
        scrollToBottomSignal={scrollToBottomSignal}
        onOpenSidePeek={openSidePeek}
        onNavigateView={setActiveView}
        onNavigatePerson={navigateToPerson}
      />

      <Composer
        input={input}
        textareaRef={textareaRef}
        attachedContexts={activeContexts}
        onRemoveContext={removeCopilotContext}
        onInputChange={setInput}
        onSend={handleSend}
        onAbort={handleAbort}
        models={models}
        modelsLoading={modelsLoading}
        isModelUnavailable={isConfirmedModelUnavailable}
        hasModelLoadError={showModelsLoadWarning}
        isRunning={isRunning}
        sending={sending}
        aborting={aborting}
        disabled={!projectDetail}
      />

      {boardDragOver && (
        <div
          data-testid="copilot-drop-overlay"
          className="pointer-events-none absolute inset-2 z-30 flex items-center justify-center rounded-xl border-2 border-dashed border-foreground/30 bg-white/88 backdrop-blur-[2px]"
        >
          <div className="flex flex-col items-center gap-1.5 rounded-lg border border-border/80 bg-white px-4 py-3 text-center shadow-sm">
            <CheckSquare className="size-4 text-emerald-600" />
            <p className="text-xs font-medium text-foreground">
              松开即可引用该事项为对话上下文
            </p>
            <p className="text-[11px] text-muted-foreground">
              拖入后可自由输入你想让助手做的事情
            </p>
          </div>
        </div>
      )}
    </div>
  );
}
