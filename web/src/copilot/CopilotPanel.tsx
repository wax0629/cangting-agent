import * as React from 'react';
import { Bot, Loader2 } from 'lucide-react';
import { isApiError } from '../api/client';
import type { SseConnectionStatus } from '../api/sse';
import { Badge, Banner } from '../components/ui';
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
 * quick business prompt capsules, and run abort control.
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
    pushToast,
  } = useWorkbench();

  const [input, setInput] = React.useState('');
  const textareaRef = React.useRef<HTMLTextAreaElement | null>(null);
  const lastPrefillSeqRef = React.useRef(0);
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

  // Clear unsent draft and transient error only on project switch, explicit workspace reset,
  // or a replaced persistent session ID (e.g. remote reset)—never on routine SSE resync_required.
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
    }

    prevProjectIdRef.current = selectedProjectId;
    prevExplicitResetRef.current = explicitResetVersion;
    if (projectChanged || explicitReset) {
      prevSessionIdentityRef.current = { projectId: selectedProjectId, sessionId };
    } else if (sessionId !== null) {
      prevSessionIdentityRef.current = { projectId: selectedProjectId, sessionId };
    }
  }, [explicitResetVersion, selectedProjectId, sessionId]);

  React.useEffect(() => {
    if (!copilotDraftPrefill) return;
    if (copilotDraftPrefill.seq === lastPrefillSeqRef.current) return;
    if (activeProjectId && copilotDraftPrefill.projectId !== activeProjectId) return;
    lastPrefillSeqRef.current = copilotDraftPrefill.seq;
    setInput(copilotDraftPrefill.text);
    consumeCopilotDraftPrefill(copilotDraftPrefill.seq);
    const focusTextarea = () => {
      const el = textareaRef.current;
      if (!el) return;
      el.focus();
      const len = el.value.length;
      el.setSelectionRange?.(len, len);
    };
    if (typeof window !== 'undefined' && typeof window.requestAnimationFrame === 'function') {
      window.requestAnimationFrame(focusTextarea);
    } else {
      focusTextarea();
    }
  }, [copilotDraftPrefill, activeProjectId, consumeCopilotDraftPrefill]);

  const handleSend = React.useCallback(
    async (rawPrompt: string, options?: { clearInput?: boolean }) => {
      const trimmed = rawPrompt.trim();
      if (!trimmed || !projectDetail || projectDetail.session?.status === 'running') return;

      const originatingProjectId = projectDetail.project.id;
      if (sendingProjectsRef.current.has(originatingProjectId)) {
        return;
      }

      sendingProjectsRef.current.add(originatingProjectId);
      setSendingProjects((prev) => updateProjectIdSet(prev, originatingProjectId, true));
      setPanelError(null);
      setScrollToBottomSignal((n) => n + 1);

      try {
        await submitPrompt(trimmed, { projectId: originatingProjectId });
        if (options?.clearInput && activeProjectIdRef.current === originatingProjectId) {
          setInput('');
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
    [projectDetail, pushToast, submitPrompt]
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
    <div data-testid="copilot-panel" className="flex h-full flex-col bg-white">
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
    </div>
  );
}
