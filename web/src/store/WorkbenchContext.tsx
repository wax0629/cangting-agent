import * as React from 'react';
import { ApiError, apiClient, isApiError } from '../api/client';
import {
  appendStream,
  createEventStream,
  isCompletedWriteAction,
  stepKey,
  type ActionEventData,
  type CangtingSseEvent,
  type SseConnectionStatus,
  type StreamDraft,
} from '../api/sse';
import type {
  AbortRunResponse,
  BoardFile,
  BoardItem,
  CreateProjectInput,
  DeleteProjectDocResponse,
  ModelInfo,
  PatchProjectRequest,
  PeopleFile,
  Person,
  Project,
  ProjectDetailResponse,
  ProjectDocResponse,
  ProjectSummary,
  PromptSubmissionResponse,
  ReviewDeliverableResponse,
  SessionActionView,
  SessionMessageView,
  SetSessionModelResponse,
  ThinkingLevel,
  TransferBoardItemResponse,
} from '../api/types';
import type { FeedbackTone, ToastMessage } from '../components/ui/toast';

export type WorkbenchView = 'board' | 'card' | 'people' | 'docs';

export type SidePeekTarget =
  | { kind: 'evidence'; sourcePath: string; quote?: string; title?: string }
  | { kind: 'deliverable'; path: string }
  | { kind: 'company_manual' }
  | { kind: 'agent_md' }
  | { kind: 'board_item'; itemId: string };

export interface LiveActionOverlay {
  project_id?: string;
  session_id: string;
  run_id: string;
  step_no: number;
  received_seq: number;
  data: ActionEventData;
}

export interface WorkbenchContextValue {
  projects: ProjectSummary[];
  projectsLoading: boolean;
  selectedProjectId: string | null;
  selectProject: (projectId: string) => void;
  projectDetail: ProjectDetailResponse | null;
  projectLoading: boolean;
  projectError: ApiError | Error | null;
  refreshVersion: number;
  refreshProjects: () => Promise<ProjectSummary[]>;
  refreshCurrentProject: (options?: { silent?: boolean }) => Promise<ProjectDetailResponse | null>;
  createProject: (input: CreateProjectInput) => Promise<Project>;
  resetWorkspace: () => Promise<ProjectSummary[]>;

  activeView: WorkbenchView;
  setActiveView: (view: WorkbenchView) => void;
  leftSidebarCollapsed: boolean;
  setLeftSidebarCollapsed: (collapsed: boolean) => void;
  toggleLeftSidebar: () => void;
  rightPanelOpen: boolean;
  setRightPanelOpen: (open: boolean) => void;
  toggleRightPanel: () => void;
  rightPanelWidth: number;
  setRightPanelWidth: (width: number) => void;

  sidePeek: SidePeekTarget | null;
  openSidePeek: (target: SidePeekTarget) => void;
  closeSidePeek: () => void;
  createProjectModalOpen: boolean;
  setCreateProjectModalOpen: (open: boolean) => void;
  addSourceModalOpen: boolean;
  setAddSourceModalOpen: (open: boolean) => void;

  models: ModelInfo[];
  defaultModel: string;
  firewallModel: string;
  modelsLoading: boolean;
  sseStatus: SseConnectionStatus;
  streamingDrafts: StreamDraft[];
  mergedSessionActions: SessionActionView[];
  setSessionModel: (modelRef: string) => Promise<SetSessionModelResponse>;
  submitPrompt: (
    prompt: string,
    options?: {
      idempotencyKey?: string;
      thinkingLevel?: ThinkingLevel | '';
      openCopilot?: boolean;
    }
  ) => Promise<PromptSubmissionResponse>;
  abortRun: () => Promise<AbortRunResponse>;

  patchProject: (patch: PatchProjectRequest) => Promise<Project>;
  decideCardUpdate: (
    updateId: string,
    status: 'confirmed' | 'dismissed'
  ) => Promise<Project>;
  savePeople: (people: Person[]) => Promise<PeopleFile>;
  saveBoard: (items: BoardItem[]) => Promise<BoardFile>;
  transferBoardItem: (
    itemId: string,
    targetProjectId?: string
  ) => Promise<TransferBoardItemResponse>;
  saveProjectDoc: (path: string, content: string) => Promise<ProjectDocResponse>;
  deleteProjectDoc: (path: string) => Promise<DeleteProjectDocResponse>;
  reviewDeliverable: (path: string) => Promise<ReviewDeliverableResponse>;

  toasts: ToastMessage[];
  pushToast: (toast: Omit<ToastMessage, 'id'>) => string;
  dismissToast: (id: string) => void;
}

const DEFAULT_RIGHT_PANEL_WIDTH = 380;
export const MIN_RIGHT_PANEL_WIDTH = 310;
export const MAX_RIGHT_PANEL_WIDTH = 560;
const SILENT_REFRESH_DEBOUNCE_MS = 160;
const TOAST_AUTO_DISMISS_MS = 4500;

const WorkbenchContext = React.createContext<WorkbenchContextValue | null>(null);

function normalizeProjectDetail(raw: ProjectDetailResponse): ProjectDetailResponse {
  return {
    ...raw,
    project: {
      ...raw.project,
      workstreams: raw.project.workstreams ?? [],
      card_updates: raw.project.card_updates ?? [],
      conflicts: raw.project.conflicts ?? [],
      guardrails: raw.project.guardrails ?? [],
    },
    people: {
      people: raw.people?.people ?? [],
    },
    board: {
      items: raw.board?.items ?? [],
    },
    audits: {
      records: raw.audits?.records ?? {},
    },
    sources: raw.sources ?? [],
    deliverables: raw.deliverables ?? [],
    session: raw.session
      ? {
          ...raw.session,
          messages: raw.session.messages ?? [],
          actions: raw.session.actions ?? [],
          runs: raw.session.runs ?? [],
        }
      : null,
  };
}

function summarizeProject(project: Project): ProjectSummary {
  return {
    id: project.id,
    name: project.name,
    client_org: project.client_org,
    partner_org: project.partner_org,
    status: project.status,
    stage: project.stage,
    summary: project.summary,
  };
}

function upsertProjectSummary(
  list: ProjectSummary[],
  summary: ProjectSummary
): ProjectSummary[] {
  const idx = list.findIndex((item) => item.id === summary.id);
  if (idx < 0) {
    return [...list, summary];
  }
  const next = list.slice();
  next[idx] = summary;
  return next;
}

function eventMatchesActiveProject(
  ev: CangtingSseEvent,
  activeProjectId: string | null,
  activeSessionId: string | null
): boolean {
  if (!activeProjectId) return false;
  if (ev.type === 'resync_required') {
    return !ev.project_id || ev.project_id === activeProjectId;
  }
  if (ev.project_id) {
    return ev.project_id === activeProjectId;
  }
  return Boolean(activeSessionId && ev.session_id === activeSessionId);
}

export function WorkbenchProvider({ children }: { children: React.ReactNode }) {
  const [projects, setProjects] = React.useState<ProjectSummary[]>([]);
  const [projectsLoading, setProjectsLoading] = React.useState(true);
  const [selectedProjectId, setSelectedProjectId] = React.useState<string | null>(null);
  const [projectDetail, setProjectDetail] = React.useState<ProjectDetailResponse | null>(
    null
  );
  const [projectLoading, setProjectLoading] = React.useState(false);
  const [projectError, setProjectError] = React.useState<ApiError | Error | null>(null);
  const [refreshVersion, setRefreshVersion] = React.useState(0);

  const [activeView, setActiveView] = React.useState<WorkbenchView>('board');
  const [leftSidebarCollapsed, setLeftSidebarCollapsed] = React.useState(false);
  const [rightPanelOpen, setRightPanelOpen] = React.useState(true);
  const [rightPanelWidth, setRightPanelWidthState] = React.useState(
    DEFAULT_RIGHT_PANEL_WIDTH
  );

  const [sidePeek, setSidePeek] = React.useState<SidePeekTarget | null>(null);
  const [createProjectModalOpen, setCreateProjectModalOpen] = React.useState(false);
  const [addSourceModalOpen, setAddSourceModalOpen] = React.useState(false);

  const [models, setModels] = React.useState<ModelInfo[]>([]);
  const [defaultModel, setDefaultModel] = React.useState('');
  const [firewallModel, setFirewallModel] = React.useState('');
  const [modelsLoading, setModelsLoading] = React.useState(true);

  const [sseStatus, setSseStatus] = React.useState<SseConnectionStatus>('connecting');
  const [draftsByStep, setDraftsByStep] = React.useState<Record<string, StreamDraft>>({});
  const [liveActionsById, setLiveActionsById] = React.useState<
    Record<string, LiveActionOverlay>
  >({});
  const [toasts, setToasts] = React.useState<ToastMessage[]>([]);

  const selectedProjectIdRef = React.useRef<string | null>(null);
  selectedProjectIdRef.current = selectedProjectId;

  const projectDetailRef = React.useRef<ProjectDetailResponse | null>(null);
  projectDetailRef.current = projectDetail;

  const mountedRef = React.useRef(true);
  const detailFetchSeqRef = React.useRef(0);
  const detailAbortRef = React.useRef<AbortController | null>(null);
  const sseSeqCounterRef = React.useRef(0);
  const silentRefreshTimerRef = React.useRef<ReturnType<typeof setTimeout> | null>(null);
  const pendingProjectListRefreshRef = React.useRef(false);
  const toastTimersRef = React.useRef<Map<string, ReturnType<typeof setTimeout>>>(
    new Map()
  );
  const toastSeqRef = React.useRef(0);

  const dismissToast = React.useCallback((id: string) => {
    const timer = toastTimersRef.current.get(id);
    if (timer !== undefined) {
      clearTimeout(timer);
      toastTimersRef.current.delete(id);
    }
    setToasts((prev) => prev.filter((item) => item.id !== id));
  }, []);

  const pushToast = React.useCallback(
    (toast: Omit<ToastMessage, 'id'>): string => {
      toastSeqRef.current += 1;
      const id = `toast-${toastSeqRef.current}`;
      const next: ToastMessage = {
        id,
        tone: toast.tone ?? ('info' satisfies FeedbackTone),
        title: toast.title,
        description: toast.description,
      };
      setToasts((prev) => [...prev.slice(-3), next]);
      const timer = setTimeout(() => {
        toastTimersRef.current.delete(id);
        if (mountedRef.current) {
          setToasts((prev) => prev.filter((item) => item.id !== id));
        }
      }, TOAST_AUTO_DISMISS_MS);
      toastTimersRef.current.set(id, timer);
      return id;
    },
    []
  );

  const setRightPanelWidth = React.useCallback((width: number) => {
    const clamped = Math.max(
      MIN_RIGHT_PANEL_WIDTH,
      Math.min(MAX_RIGHT_PANEL_WIDTH, Math.round(width))
    );
    setRightPanelWidthState(clamped);
  }, []);

  const cancelPendingSilentRefresh = React.useCallback(() => {
    if (silentRefreshTimerRef.current !== null) {
      clearTimeout(silentRefreshTimerRef.current);
      silentRefreshTimerRef.current = null;
    }
    pendingProjectListRefreshRef.current = false;
  }, []);

  // Cancels any in-flight GET /api/projects/{id} so older snapshots cannot overwrite newer mutations.
  const invalidateInFlightDetailFetch = React.useCallback(() => {
    detailAbortRef.current?.abort();
    detailAbortRef.current = null;
    detailFetchSeqRef.current += 1;
  }, []);

  const loadProjectDetail = React.useCallback(
    async (
      projectId: string,
      options: { silent?: boolean } = {}
    ): Promise<ProjectDetailResponse | null> => {
      const { silent = false } = options;
      cancelPendingSilentRefresh();
      detailAbortRef.current?.abort();
      const controller = new AbortController();
      detailAbortRef.current = controller;

      detailFetchSeqRef.current += 1;
      const seq = detailFetchSeqRef.current;
      const fetchStartSseSeq = sseSeqCounterRef.current;

      if (!silent) {
        setProjectLoading(true);
        setProjectError(null);
      }

      try {
        const raw = await apiClient.getProject(projectId, {
          signal: controller.signal,
        });
        if (
          !mountedRef.current ||
          seq !== detailFetchSeqRef.current ||
          selectedProjectIdRef.current !== projectId
        ) {
          return null;
        }
        const normalized = normalizeProjectDetail(raw);
        setProjectDetail(normalized);
        setProjectError(null);
        setRefreshVersion((v) => v + 1);
        setProjects((prev) =>
          upsertProjectSummary(prev, summarizeProject(normalized.project))
        );
        // Prune live SSE action overlays already subsumed by this fresh snapshot.
        setLiveActionsById((prev) => {
          let changed = false;
          const next: Record<string, LiveActionOverlay> = {};
          for (const [key, overlay] of Object.entries(prev)) {
            const sameProj =
              overlay.project_id === projectId ||
              (normalized.session && overlay.session_id === normalized.session.session_id);
            if (sameProj && overlay.received_seq <= fetchStartSseSeq) {
              changed = true;
              continue;
            }
            next[key] = overlay;
          }
          return changed ? next : prev;
        });
        return normalized;
      } catch (err) {
        if (controller.signal.aborted || !mountedRef.current) {
          return null;
        }
        if (
          seq === detailFetchSeqRef.current &&
          selectedProjectIdRef.current === projectId &&
          !silent
        ) {
          const errorObj = err instanceof Error ? err : new Error(String(err));
          setProjectError(errorObj);
        }
        return null;
      } finally {
        if (mountedRef.current && seq === detailFetchSeqRef.current && !silent) {
          setProjectLoading(false);
        }
      }
    },
    [cancelPendingSilentRefresh]
  );

  const refreshProjects = React.useCallback(async (): Promise<ProjectSummary[]> => {
    try {
      const res = await apiClient.listProjects();
      const list = res.projects ?? [];
      if (!mountedRef.current) return list;
      setProjects(list);
      return list;
    } finally {
      if (mountedRef.current) {
        setProjectsLoading(false);
      }
    }
  }, []);

  const refreshCurrentProject = React.useCallback(
    async (options?: { silent?: boolean }): Promise<ProjectDetailResponse | null> => {
      const currentId = selectedProjectIdRef.current;
      if (!currentId) return null;
      return loadProjectDetail(currentId, options);
    },
    [loadProjectDetail]
  );

  const scheduleSilentRefresh = React.useCallback(
    (includeProjectList = false) => {
      if (includeProjectList) {
        pendingProjectListRefreshRef.current = true;
      }
      if (silentRefreshTimerRef.current !== null) {
        return;
      }
      silentRefreshTimerRef.current = setTimeout(() => {
        silentRefreshTimerRef.current = null;
        if (!mountedRef.current) return;
        const shouldRefreshList = pendingProjectListRefreshRef.current;
        pendingProjectListRefreshRef.current = false;
        const currentId = selectedProjectIdRef.current;
        if (currentId) {
          void loadProjectDetail(currentId, { silent: true });
        }
        if (shouldRefreshList) {
          void refreshProjects().catch(() => {});
        }
      }, SILENT_REFRESH_DEBOUNCE_MS);
    },
    [loadProjectDetail, refreshProjects]
  );

  const selectProject = React.useCallback(
    (projectId: string) => {
      if (!projectId) return;
      if (selectedProjectIdRef.current === projectId && projectDetailRef.current?.project.id === projectId) {
        return;
      }
      selectedProjectIdRef.current = projectId;
      setSelectedProjectId(projectId);
      setSidePeek((prev) => (prev?.kind === 'company_manual' ? prev : null));
      void loadProjectDetail(projectId, { silent: false });
    },
    [loadProjectDetail]
  );

  // Initial bootstrap: load projects + selectable models.
  React.useEffect(() => {
    mountedRef.current = true;
    const bootstrapAbort = new AbortController();

    void (async () => {
      try {
        const res = await apiClient.listProjects({ signal: bootstrapAbort.signal });
        if (!mountedRef.current) return;
        const list = res.projects ?? [];
        setProjects(list);
        setProjectsLoading(false);
        if (list.length > 0 && !selectedProjectIdRef.current) {
          selectedProjectIdRef.current = list[0].id;
          setSelectedProjectId(list[0].id);
          void loadProjectDetail(list[0].id, { silent: false });
        }
      } catch (err) {
        if (!bootstrapAbort.signal.aborted && mountedRef.current) {
          setProjectsLoading(false);
          setProjectError(err instanceof Error ? err : new Error(String(err)));
        }
      }
    })();

    void (async () => {
      try {
        const res = await apiClient.listModels({ signal: bootstrapAbort.signal });
        if (!mountedRef.current) return;
        setModels(res.models ?? []);
        setDefaultModel(res.default_model ?? '');
        setFirewallModel(res.firewall_model ?? '');
      } catch {
        // /api/models may return 503 model_unavailable when started without API keys.
        if (mountedRef.current) {
          setModels([]);
        }
      } finally {
        if (mountedRef.current) {
          setModelsLoading(false);
        }
      }
    })();

    const timersMap = toastTimersRef.current;

    return () => {
      mountedRef.current = false;
      bootstrapAbort.abort();
      detailAbortRef.current?.abort();
      if (silentRefreshTimerRef.current !== null) {
        clearTimeout(silentRefreshTimerRef.current);
        silentRefreshTimerRef.current = null;
      }
      for (const timer of timersMap.values()) {
        clearTimeout(timer);
      }
      timersMap.clear();
    };
  }, [loadProjectDetail]);

  // Single global EventSource subscription with streaming accumulator and debounced refresh.
  React.useEffect(() => {
    const handleEvent = (ev: CangtingSseEvent) => {
      if (!mountedRef.current) return;
      sseSeqCounterRef.current += 1;
      const receivedSeq = sseSeqCounterRef.current;
      const activeProjectId = selectedProjectIdRef.current;
      const activeSessionId = projectDetailRef.current?.session?.session_id ?? null;

      if (ev.type === 'resync_required') {
        setDraftsByStep({});
        setLiveActionsById({});
        scheduleSilentRefresh(true);
        return;
      }

      const isCurrentProject = eventMatchesActiveProject(
        ev,
        activeProjectId,
        activeSessionId
      );

      switch (ev.type) {
        case 'run.started': {
          if (isCurrentProject) {
            setProjectDetail((prev) => {
              if (!prev?.session) return prev;
              return {
                ...prev,
                session: {
                  ...prev.session,
                  status: 'running',
                  active_run_id: ev.run_id,
                },
              };
            });
          }
          break;
        }
        case 'run.stream': {
          const coords = {
            project_id: ev.project_id,
            session_id: ev.session_id,
            run_id: ev.run_id,
            step_no: ev.step_no,
          };
          const key = stepKey(coords);
          setDraftsByStep((prev) => {
            const existing: StreamDraft = prev[key] ?? { ...coords, content: [] };
            return {
              ...prev,
              [key]: appendStream(existing, ev.stream),
            };
          });
          break;
        }
        case 'message.appended': {
          if (ev.run_id && ev.step_no !== undefined) {
            const key = stepKey({
              session_id: ev.session_id,
              run_id: ev.run_id,
              step_no: ev.step_no,
            });
            setDraftsByStep((prev) => {
              if (!(key in prev)) return prev;
              const next = { ...prev };
              delete next[key];
              return next;
            });
          }
          if (isCurrentProject) {
            const incoming: SessionMessageView = {
              id: ev.data.message_id,
              seq: ev.data.seq,
              run_id: ev.data.run_id ?? ev.run_id,
              step_no: ev.data.step_no,
              role: ev.data.role,
              content: ev.data.content ?? [],
              model: ev.data.model,
              stop_reason: ev.data.stop_reason,
              error_message: ev.data.error_message,
              created_at: ev.timestamp,
            };
            setProjectDetail((prev) => {
              if (!prev?.session) return prev;
              const msgs = prev.session.messages;
              const existingIdx = msgs.findIndex((m) => m.id === incoming.id);
              const nextMsgs =
                existingIdx >= 0
                  ? msgs.map((m, idx) => (idx === existingIdx ? incoming : m))
                  : [...msgs, incoming];
              return {
                ...prev,
                session: {
                  ...prev.session,
                  messages: nextMsgs,
                },
              };
            });
          }
          break;
        }
        case 'action.updated': {
          setLiveActionsById((prev) => ({
            ...prev,
            [ev.data.action_id]: {
              project_id: ev.project_id,
              session_id: ev.session_id,
              run_id: ev.run_id,
              step_no: ev.step_no,
              received_seq: receivedSeq,
              data: ev.data,
            },
          }));
          if (isCurrentProject && isCompletedWriteAction(ev.data)) {
            scheduleSilentRefresh(false);
          }
          break;
        }
        case 'run.finished': {
          setDraftsByStep((prev) => {
            let changed = false;
            const next: Record<string, StreamDraft> = {};
            for (const [key, draft] of Object.entries(prev)) {
              if (draft.run_id === ev.run_id) {
                changed = true;
                continue;
              }
              next[key] = draft;
            }
            return changed ? next : prev;
          });
          if (isCurrentProject) {
            setProjectDetail((prev) => {
              if (!prev?.session) return prev;
              const stillActive =
                prev.session.active_run_id && prev.session.active_run_id !== ev.run_id;
              return {
                ...prev,
                session: {
                  ...prev.session,
                  status: stillActive ? 'running' : 'idle',
                  active_run_id: stillActive ? prev.session.active_run_id : undefined,
                },
              };
            });
            scheduleSilentRefresh(true);
          } else {
            // Prune completed background-project action overlays to prevent unbounded growth.
            setLiveActionsById((prev) => {
              let changed = false;
              const next: Record<string, LiveActionOverlay> = {};
              for (const [key, overlay] of Object.entries(prev)) {
                if (overlay.run_id === ev.run_id) {
                  changed = true;
                  continue;
                }
                next[key] = overlay;
              }
              return changed ? next : prev;
            });
          }
          break;
        }
        case 'session.updated': {
          if (isCurrentProject && ev.data.active_model) {
            setProjectDetail((prev) => {
              if (!prev?.session) return prev;
              return {
                ...prev,
                session: {
                  ...prev.session,
                  active_model: ev.data.active_model ?? prev.session.active_model,
                },
              };
            });
          }
          break;
        }
        default:
          break;
      }
    };

    const handle = createEventStream({
      url: '/api/events',
      onEvent: handleEvent,
      onStatusChange: (status) => {
        if (mountedRef.current) {
          setSseStatus(status);
        }
      },
      onReconnect: () => {
        if (mountedRef.current) {
          setDraftsByStep({});
          scheduleSilentRefresh(true);
        }
      },
    });

    return () => {
      handle.close();
    };
  }, [scheduleSilentRefresh]);

  // --- Workspace & Session Mutations ---

  const createProject = React.useCallback(
    async (input: CreateProjectInput): Promise<Project> => {
      const res = await apiClient.createProject(input);
      const created = res.project;
      setProjects((prev) => upsertProjectSummary(prev, summarizeProject(created)));
      selectedProjectIdRef.current = created.id;
      setSelectedProjectId(created.id);
      setActiveView('board');
      setSidePeek(null);
      await loadProjectDetail(created.id, { silent: false });
      pushToast({
        tone: 'success',
        title: `已新建项目 ${created.id}`,
        description: created.name,
      });
      return created;
    },
    [loadProjectDetail, pushToast]
  );

  const resetWorkspace = React.useCallback(async (): Promise<ProjectSummary[]> => {
    const res = await apiClient.resetWorkspace();
    const list = res.projects ?? [];
    setProjects(list);
    setDraftsByStep({});
    setLiveActionsById({});
    setSidePeek(null);
    setActiveView('board');
    const nextId =
      list.find((p) => p.id === selectedProjectIdRef.current)?.id ?? list[0]?.id ?? null;
    selectedProjectIdRef.current = nextId;
    setSelectedProjectId(nextId);
    if (nextId) {
      await loadProjectDetail(nextId, { silent: false });
    } else {
      setProjectDetail(null);
    }
    pushToast({
      tone: 'success',
      title: '已恢复初始演示状态',
      description: `已重置 ${list.length} 个预置跟进项目与会话记录`,
    });
    return list;
  }, [loadProjectDetail, pushToast]);

  const setSessionModel = React.useCallback(
    async (modelRef: string): Promise<SetSessionModelResponse> => {
      const projectId = selectedProjectIdRef.current;
      if (!projectId) {
        throw new Error('未选择当前项目');
      }
      const res = await apiClient.setSessionModel(projectId, { model: modelRef });
      invalidateInFlightDetailFetch();
      setProjectDetail((prev) => {
        if (!prev?.session || prev.project.id !== projectId) return prev;
        return {
          ...prev,
          session: {
            ...prev.session,
            active_model: res.active_model,
          },
        };
      });
      return res;
    },
    [invalidateInFlightDetailFetch]
  );

  const submitPrompt = React.useCallback(
    async (
      prompt: string,
      options?: {
        idempotencyKey?: string;
        thinkingLevel?: ThinkingLevel | '';
        openCopilot?: boolean;
      }
    ): Promise<PromptSubmissionResponse> => {
      const projectId = selectedProjectIdRef.current;
      if (!projectId) {
        throw new Error('未选择当前项目');
      }
      if (options?.openCopilot) {
        setRightPanelOpen(true);
      }
      const res = await apiClient.submitPrompt(projectId, {
        prompt,
        idempotency_key: options?.idempotencyKey,
        thinking_level: options?.thinkingLevel,
      });
      setProjectDetail((prev) => {
        if (!prev?.session || prev.project.id !== projectId) return prev;
        return {
          ...prev,
          session: {
            ...prev.session,
            status: 'running',
          },
        };
      });
      return res;
    },
    []
  );

  const abortRun = React.useCallback(async (): Promise<AbortRunResponse> => {
    const projectId = selectedProjectIdRef.current;
    if (!projectId) {
      throw new Error('未选择当前项目');
    }
    const res = await apiClient.abortRun(projectId);
    if (res.aborted) {
      scheduleSilentRefresh(false);
    }
    return res;
  }, [scheduleSilentRefresh]);

  const patchProject = React.useCallback(
    async (patch: PatchProjectRequest): Promise<Project> => {
      const projectId = selectedProjectIdRef.current;
      if (!projectId) throw new Error('未选择当前项目');
      const res = await apiClient.patchProject(projectId, patch);
      invalidateInFlightDetailFetch();
      setProjectDetail((prev) =>
        prev && prev.project.id === projectId ? { ...prev, project: res.project } : prev
      );
      setProjects((prev) => upsertProjectSummary(prev, summarizeProject(res.project)));
      return res.project;
    },
    [invalidateInFlightDetailFetch]
  );

  const decideCardUpdate = React.useCallback(
    async (
      updateId: string,
      status: 'confirmed' | 'dismissed'
    ): Promise<Project> => {
      const projectId = selectedProjectIdRef.current;
      if (!projectId) throw new Error('未选择当前项目');
      const res = await apiClient.decideCardUpdate(projectId, updateId, { status });
      invalidateInFlightDetailFetch();
      setProjectDetail((prev) =>
        prev && prev.project.id === projectId ? { ...prev, project: res.project } : prev
      );
      return res.project;
    },
    [invalidateInFlightDetailFetch]
  );

  const savePeople = React.useCallback(
    async (people: Person[]): Promise<PeopleFile> => {
      const projectId = selectedProjectIdRef.current;
      if (!projectId) throw new Error('未选择当前项目');
      const saved = await apiClient.putPeople(projectId, { people });
      invalidateInFlightDetailFetch();
      setProjectDetail((prev) =>
        prev && prev.project.id === projectId ? { ...prev, people: saved } : prev
      );
      return saved;
    },
    [invalidateInFlightDetailFetch]
  );

  const saveBoard = React.useCallback(
    async (items: BoardItem[]): Promise<BoardFile> => {
      const projectId = selectedProjectIdRef.current;
      if (!projectId) throw new Error('未选择当前项目');
      const saved = await apiClient.putBoard(projectId, { items });
      invalidateInFlightDetailFetch();
      setProjectDetail((prev) =>
        prev && prev.project.id === projectId ? { ...prev, board: saved } : prev
      );
      return saved;
    },
    [invalidateInFlightDetailFetch]
  );

  const transferBoardItem = React.useCallback(
    async (
      itemId: string,
      targetProjectId?: string
    ): Promise<TransferBoardItemResponse> => {
      const projectId = selectedProjectIdRef.current;
      if (!projectId) throw new Error('未选择当前项目');
      const res = await apiClient.transferBoardItem(
        projectId,
        itemId,
        targetProjectId ? { target_project_id: targetProjectId } : {}
      );
      await loadProjectDetail(projectId, { silent: true });
      return res;
    },
    [loadProjectDetail]
  );

  const saveProjectDoc = React.useCallback(
    async (path: string, content: string): Promise<ProjectDocResponse> => {
      const projectId = selectedProjectIdRef.current;
      if (!projectId) throw new Error('未选择当前项目');
      const saved = await apiClient.putProjectDoc(projectId, { path, content });
      await loadProjectDetail(projectId, { silent: true });
      return saved;
    },
    [loadProjectDetail]
  );

  const deleteProjectDoc = React.useCallback(
    async (path: string): Promise<DeleteProjectDocResponse> => {
      const projectId = selectedProjectIdRef.current;
      if (!projectId) throw new Error('未选择当前项目');
      const res = await apiClient.deleteProjectDoc(projectId, path);
      await loadProjectDetail(projectId, { silent: true });
      return res;
    },
    [loadProjectDetail]
  );

  const reviewDeliverable = React.useCallback(
    async (path: string): Promise<ReviewDeliverableResponse> => {
      const projectId = selectedProjectIdRef.current;
      if (!projectId) throw new Error('未选择当前项目');
      const res = await apiClient.reviewDeliverable(projectId, { path });
      invalidateInFlightDetailFetch();
      setProjectDetail((prev) => {
        if (!prev || prev.project.id !== projectId) return prev;
        return {
          ...prev,
          audits: {
            records: {
              ...prev.audits.records,
              [path]: res.audit,
            },
          },
        };
      });
      setRefreshVersion((v) => v + 1);
      return res;
    },
    [invalidateInFlightDetailFetch]
  );

  const streamingDrafts = React.useMemo(() => {
    const activeSessionId = projectDetail?.session?.session_id;
    return Object.values(draftsByStep)
      .filter((draft) => {
        if (activeSessionId) return draft.session_id === activeSessionId;
        return Boolean(selectedProjectId && draft.project_id === selectedProjectId);
      })
      .sort((a, b) => a.step_no - b.step_no);
  }, [draftsByStep, projectDetail?.session?.session_id, selectedProjectId]);

  const mergedSessionActions = React.useMemo<SessionActionView[]>(() => {
    const baseActions = projectDetail?.session?.actions ?? [];
    const activeSessionId = projectDetail?.session?.session_id;
    const byId = new Map<string, SessionActionView>();
    for (const act of baseActions) {
      byId.set(act.id, act);
    }
    for (const overlay of Object.values(liveActionsById)) {
      const matches = activeSessionId
        ? overlay.session_id === activeSessionId
        : Boolean(selectedProjectId && overlay.project_id === selectedProjectId);
      if (!matches) continue;
      const prev = byId.get(overlay.data.action_id);
      byId.set(overlay.data.action_id, {
        id: overlay.data.action_id,
        run_id: overlay.run_id,
        message_id: prev?.message_id ?? '',
        step_no: overlay.step_no,
        action_index: overlay.data.action_index,
        tool_use_id: overlay.data.tool_use_id,
        tool_name: overlay.data.tool_name,
        resolved_target: overlay.data.resolved_target ?? prev?.resolved_target,
        args: prev?.args,
        side_effect: overlay.data.side_effect,
        state: overlay.data.state,
        result_summary: overlay.data.result_summary ?? prev?.result_summary,
        error_message: overlay.data.error_message ?? prev?.error_message,
        result_is_error:
          overlay.data.state === 'BLOCKED'
            ? true
            : (prev?.result_is_error ?? Boolean(overlay.data.error_message)),
        result_metadata: prev?.result_metadata,
        started_at: prev?.started_at,
        finished_at: prev?.finished_at,
        created_at: prev?.created_at ?? new Date().toISOString(),
      });
    }
    return Array.from(byId.values()).sort((a, b) => {
      if (a.run_id !== b.run_id) return a.created_at.localeCompare(b.created_at);
      if (a.step_no !== b.step_no) return a.step_no - b.step_no;
      return a.action_index - b.action_index;
    });
  }, [
    liveActionsById,
    projectDetail?.session?.actions,
    projectDetail?.session?.session_id,
    selectedProjectId,
  ]);

  const toggleLeftSidebar = React.useCallback(() => {
    setLeftSidebarCollapsed((prev) => !prev);
  }, []);

  const toggleRightPanel = React.useCallback(() => {
    setRightPanelOpen((prev) => !prev);
  }, []);

  const openSidePeek = React.useCallback((target: SidePeekTarget) => {
    setSidePeek(target);
  }, []);

  const closeSidePeek = React.useCallback(() => {
    setSidePeek(null);
  }, []);

  const value = React.useMemo<WorkbenchContextValue>(
    () => ({
      projects,
      projectsLoading,
      selectedProjectId,
      selectProject,
      projectDetail,
      projectLoading,
      projectError,
      refreshVersion,
      refreshProjects,
      refreshCurrentProject,
      createProject,
      resetWorkspace,

      activeView,
      setActiveView,
      leftSidebarCollapsed,
      setLeftSidebarCollapsed,
      toggleLeftSidebar,
      rightPanelOpen,
      setRightPanelOpen,
      toggleRightPanel,
      rightPanelWidth,
      setRightPanelWidth,

      sidePeek,
      openSidePeek,
      closeSidePeek,
      createProjectModalOpen,
      setCreateProjectModalOpen,
      addSourceModalOpen,
      setAddSourceModalOpen,

      models,
      defaultModel,
      firewallModel,
      modelsLoading,
      sseStatus,
      streamingDrafts,
      mergedSessionActions,
      setSessionModel,
      submitPrompt,
      abortRun,

      patchProject,
      decideCardUpdate,
      savePeople,
      saveBoard,
      transferBoardItem,
      saveProjectDoc,
      deleteProjectDoc,
      reviewDeliverable,

      toasts,
      pushToast,
      dismissToast,
    }),
    [
      projects,
      projectsLoading,
      selectedProjectId,
      selectProject,
      projectDetail,
      projectLoading,
      projectError,
      refreshVersion,
      refreshProjects,
      refreshCurrentProject,
      createProject,
      resetWorkspace,
      activeView,
      leftSidebarCollapsed,
      toggleLeftSidebar,
      rightPanelOpen,
      toggleRightPanel,
      rightPanelWidth,
      setRightPanelWidth,
      sidePeek,
      openSidePeek,
      closeSidePeek,
      createProjectModalOpen,
      addSourceModalOpen,
      models,
      defaultModel,
      firewallModel,
      modelsLoading,
      sseStatus,
      streamingDrafts,
      mergedSessionActions,
      setSessionModel,
      submitPrompt,
      abortRun,
      patchProject,
      decideCardUpdate,
      savePeople,
      saveBoard,
      transferBoardItem,
      saveProjectDoc,
      deleteProjectDoc,
      reviewDeliverable,
      toasts,
      pushToast,
      dismissToast,
    ]
  );

  return (
    <WorkbenchContext.Provider value={value}>{children}</WorkbenchContext.Provider>
  );
}

export function useWorkbench(): WorkbenchContextValue {
  const ctx = React.useContext(WorkbenchContext);
  if (!ctx) {
    throw new Error('useWorkbench must be used inside <WorkbenchProvider>');
  }
  return ctx;
}

export function formatErrorMessage(err: unknown): string {
  if (isApiError(err)) {
    return err.message;
  }
  if (err instanceof Error) {
    return err.message;
  }
  return String(err);
}
