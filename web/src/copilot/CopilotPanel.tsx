import * as React from 'react';
import { Bot, Loader2, Wifi, WifiOff } from 'lucide-react';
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
 * quick business prompt capsules, model switcher, and run abort control.
 */
export function CopilotPanel() {
  const {
    selectedProjectId,
    projectDetail,
    workspaceResetVersion,
    models,
    defaultModel,
    modelsLoading,
    sseStatus,
    streamingDrafts,
    mergedSessionActions,
    setSessionModel,
    submitPrompt,
    abortRun,
    openSidePeek,
    pushToast,
  } = useWorkbench();

  const [input, setInput] = React.useState('');
  const [sendingProjects, setSendingProjects] = React.useState<ReadonlySet<string>>(
    () => new Set()
  );
  const [abortingProjects, setAbortingProjects] = React.useState<ReadonlySet<string>>(
    () => new Set()
  );
  const [switchingProjects, setSwitchingProjects] = React.useState<ReadonlySet<string>>(
    () => new Set()
  );
  const [panelError, setPanelError] = React.useState<PanelErrorState | null>(null);
  const [scrollToBottomSignal, setScrollToBottomSignal] = React.useState(0);

  const activeProjectId = projectDetail?.project.id ?? selectedProjectId;
  const activeProjectIdRef = React.useRef(selectedProjectId);
  activeProjectIdRef.current = selectedProjectId;

  const session = projectDetail?.session ?? null;
  const isRunning = session?.status === 'running';
  const sending = Boolean(activeProjectId && sendingProjects.has(activeProjectId));
  const aborting = Boolean(activeProjectId && abortingProjects.has(activeProjectId));
  const switchingModel = Boolean(activeProjectId && switchingProjects.has(activeProjectId));
  const activeModelRef = session?.active_model || defaultModel || '';
  const showModelUnavailableNotice = !modelsLoading && models.length === 0;
  const sseIndicator = renderSseStatus(sseStatus);

  const existingDocPaths = React.useMemo(() => {
    const contextMap = buildToolContextMap(session?.messages ?? [], streamingDrafts);
    return buildExistingDocPaths(projectDetail, mergedSessionActions, contextMap);
  }, [mergedSessionActions, projectDetail, session?.messages, streamingDrafts]);

  // Clear transient composer error and unsent draft on project switch or global demo reset.
  const prevProjectIdRef = React.useRef<string | null>(selectedProjectId);
  const prevResetVersionRef = React.useRef(workspaceResetVersion);
  React.useEffect(() => {
    const projectChanged =
      prevProjectIdRef.current !== null && prevProjectIdRef.current !== selectedProjectId;
    const workspaceReset = prevResetVersionRef.current !== workspaceResetVersion;
    setPanelError(null);
    if (projectChanged || workspaceReset) {
      setInput('');
    }
    prevProjectIdRef.current = selectedProjectId;
    prevResetVersionRef.current = workspaceResetVersion;
  }, [selectedProjectId, workspaceResetVersion]);

  const handleSend = React.useCallback(
    async (rawPrompt: string, options?: { clearInput?: boolean }) => {
      const trimmed = rawPrompt.trim();
      if (!trimmed || !projectDetail) return;

      const originatingProjectId = projectDetail.project.id;
      if (sendingProjects.has(originatingProjectId)) return;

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
        setSendingProjects((prev) => updateProjectIdSet(prev, originatingProjectId, false));
      }
    },
    [projectDetail, pushToast, sendingProjects, submitPrompt]
  );

  const handleAbort = React.useCallback(async () => {
    if (!projectDetail) return;
    const originatingProjectId = projectDetail.project.id;
    if (abortingProjects.has(originatingProjectId)) return;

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
      setAbortingProjects((prev) => updateProjectIdSet(prev, originatingProjectId, false));
    }
  }, [abortRun, abortingProjects, projectDetail, pushToast]);

  const handleSelectModel = React.useCallback(
    async (nextRef: string) => {
      if (!projectDetail) return;
      const originatingProjectId = projectDetail.project.id;
      if (switchingProjects.has(originatingProjectId)) return;

      setSwitchingProjects((prev) => updateProjectIdSet(prev, originatingProjectId, true));
      setPanelError(null);
      try {
        const res = await setSessionModel(nextRef);
        const info = models.find((m) => m.ref === res.active_model);
        pushToast({
          tone: 'success',
          title: '已切换对话模型',
          description: info?.display_name ?? res.active_model,
        });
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
          title: '切换模型失败',
          description: described.description,
        });
      } finally {
        setSwitchingProjects((prev) => updateProjectIdSet(prev, originatingProjectId, false));
      }
    },
    [models, projectDetail, pushToast, setSessionModel, switchingProjects]
  );

  return (
    <div data-testid="copilot-panel" className="flex h-full flex-col bg-surface">
      <header className="flex h-12 shrink-0 items-center justify-between gap-2 border-b border-border px-3.5">
        <div className="flex min-w-0 items-center gap-2">
          <div className="flex size-6 shrink-0 items-center justify-center rounded-md bg-brand-soft text-brand">
            <Bot className="size-3.5" />
          </div>
          <span className="truncate text-xs font-semibold text-foreground">
            AI 销售助手
          </span>
          {isRunning && (
            <Badge variant="info" className="gap-1">
              <Loader2 className="size-2.5 animate-spin" />
              运行中
            </Badge>
          )}
        </div>

        <span
          title={`实时事件流状态：${sseStatus}`}
          className="inline-flex shrink-0 items-center gap-1 text-[11px] text-muted-foreground"
        >
          {sseIndicator.connected ? (
            <Wifi className="size-3 text-emerald-600" />
          ) : (
            <WifiOff className="size-3 text-amber-500" />
          )}
          <span>{sseIndicator.label}</span>
        </span>
      </header>

      {(showModelUnavailableNotice || panelError) && (
        <div className="shrink-0 space-y-2 border-b border-border/70 bg-muted/20 px-3 py-2">
          {showModelUnavailableNotice && (
            <Banner
              tone="warning"
              data-testid="copilot-model-unavailable"
              title="模型服务暂不可用（503 model_unavailable）"
              description="服务端未检测到可用模型凭证，仍可查阅项目工作区与历史记录，配置 API Key 后即可发起对话。"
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
        messages={session?.messages ?? []}
        actions={mergedSessionActions}
        runs={session?.runs ?? []}
        streamingDrafts={streamingDrafts}
        existingDocPaths={existingDocPaths}
        isRunning={isRunning}
        scrollToBottomSignal={scrollToBottomSignal}
        onOpenSidePeek={openSidePeek}
      />

      <Composer
        input={input}
        onInputChange={setInput}
        onSend={handleSend}
        onAbort={handleAbort}
        onSelectModel={handleSelectModel}
        models={models}
        modelsLoading={modelsLoading}
        activeModelRef={activeModelRef}
        isRunning={isRunning}
        sending={sending}
        aborting={aborting}
        switchingModel={switchingModel}
        disabled={!projectDetail}
      />
    </div>
  );
}
