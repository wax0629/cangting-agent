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
  SessionRunView,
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
  timestamp: string;
  data: ActionEventData;
}

export interface WorkbenchContextValue {
  projects: ProjectSummary[];
  projectsLoading: boolean;
  projectsError: ApiError | Error | null;
  selectedProjectId: string | null;
  selectProject: (projectId: string) => void;
  projectDetail: ProjectDetailResponse | null;
  projectLoading: boolean;
  projectError: ApiError | Error | null;
  refreshVersion: number;
  workspaceResetVersion: number;
  explicitResetVersion: number;
  refreshProjects: (options?: { reconcileSelection?: boolean }) => Promise<ProjectSummary[]>;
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
  sidePeekSeq: number;
  openSidePeek: (target: SidePeekTarget) => void;
  closeSidePeek: () => void;
  createProjectModalOpen: boolean;
  setCreateProjectModalOpen: (open: boolean) => void;
  addSourceModalOpen: boolean;
  setAddSourceModalOpen: (open: boolean) => void;
  resetDialogOpen: boolean;
  setResetDialogOpen: (open: boolean) => void;

  models: ModelInfo[];
  defaultModel: string;
  firewallModel: string;
  modelsLoading: boolean;
  modelsError: ApiError | Error | null;
  sseStatus: SseConnectionStatus;
  streamingDrafts: StreamDraft[];
  mergedSessionActions: SessionActionView[];
  setSessionModel: (modelRef: string) => Promise<SetSessionModelResponse>;
  submitPrompt: (
    prompt: string,
    options?: {
      projectId?: string;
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
  saveProjectDoc: (
    path: string,
    content: string,
    options?: { projectId?: string }
  ) => Promise<ProjectDocResponse>;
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

function compareProjectIDDesc(a: ProjectSummary, b: ProjectSummary): number {
  if (a.id === b.id) return 0;
  return b.id > a.id ? 1 : -1;
}

function upsertProjectSummary(
  list: ProjectSummary[],
  summary: ProjectSummary
): ProjectSummary[] {
  const idx = list.findIndex((item) => item.id === summary.id);
  if (idx < 0) {
    return [...list, summary].sort(compareProjectIDDesc);
  }
  const next = list.slice();
  next[idx] = summary;
  return next;
}

function upsertSessionRun(
  runs: SessionRunView[],
  incoming: SessionRunView
): SessionRunView[] {
  const idx = runs.findIndex((r) => r.id === incoming.id);
  if (idx < 0) {
    return [...runs, incoming];
  }
  const next = runs.slice();
  next[idx] = {
    ...next[idx],
    ...incoming,
    created_at: next[idx].created_at || incoming.created_at,
  };
  return next;
}

function mergeSessionMessages(
  fresh: SessionMessageView[],
  previous: SessionMessageView[],
  sseMsgSeqById: Map<string, number>,
  fetchStartSseSeq: number
): SessionMessageView[] {
  const byId = new Map<string, SessionMessageView>();
  for (const m of fresh) {
    byId.set(m.id, m);
  }
  for (const prevMsg of previous) {
    const seq = sseMsgSeqById.get(prevMsg.id);
    if (seq !== undefined && seq > fetchStartSseSeq && !byId.has(prevMsg.id)) {
      byId.set(prevMsg.id, prevMsg);
    }
  }
  return Array.from(byId.values()).sort((a, b) => {
    if (a.seq !== b.seq) return a.seq - b.seq;
    return a.created_at.localeCompare(b.created_at);
  });
}

function mergeSessionRuns(
  fresh: SessionRunView[],
  previous: SessionRunView[],
  sseRunSeqById: Map<string, number>,
  fetchStartSseSeq: number
): SessionRunView[] {
  const byId = new Map<string, SessionRunView>();
  for (const r of fresh) {
    byId.set(r.id, r);
  }
  for (const prevRun of previous) {
    const seq = sseRunSeqById.get(prevRun.id);
    if (seq !== undefined && seq > fetchStartSseSeq) {
      const existing = byId.get(prevRun.id);
      byId.set(
        prevRun.id,
        existing ? { ...existing, ...prevRun, created_at: existing.created_at } : prevRun
      );
    }
  }
  return Array.from(byId.values()).sort((a, b) => {
    const cmp = a.created_at.localeCompare(b.created_at);
    return cmp !== 0 ? cmp : a.id.localeCompare(b.id);
  });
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
  const [projectsError, setProjectsError] = React.useState<ApiError | Error | null>(null);
  const [selectedProjectId, setSelectedProjectId] = React.useState<string | null>(null);
  const [projectDetail, setProjectDetail] = React.useState<ProjectDetailResponse | null>(
    null
  );
  const [projectLoading, setProjectLoading] = React.useState(false);
  const [projectError, setProjectError] = React.useState<ApiError | Error | null>(null);
  const [refreshVersion, setRefreshVersion] = React.useState(0);
  const [workspaceResetVersion, setWorkspaceResetVersion] = React.useState(0);
  const [explicitResetVersion, setExplicitResetVersion] = React.useState(0);

  const [activeView, setActiveView] = React.useState<WorkbenchView>('board');
  const [leftSidebarCollapsed, setLeftSidebarCollapsed] = React.useState(false);
  const [rightPanelOpen, setRightPanelOpen] = React.useState(true);
  const [rightPanelWidth, setRightPanelWidthState] = React.useState(
    DEFAULT_RIGHT_PANEL_WIDTH
  );

  const [sidePeek, setSidePeek] = React.useState<SidePeekTarget | null>(null);
  const [sidePeekSeq, setSidePeekSeq] = React.useState(0);
  const [createProjectModalOpen, setCreateProjectModalOpen] = React.useState(false);
  const [addSourceModalOpen, setAddSourceModalOpen] = React.useState(false);
  const [resetDialogOpen, setResetDialogOpen] = React.useState(false);

  const [models, setModels] = React.useState<ModelInfo[]>([]);
  const [defaultModel, setDefaultModel] = React.useState('');
  const [firewallModel, setFirewallModel] = React.useState('');
  const [modelsLoading, setModelsLoading] = React.useState(true);
  const [modelsError, setModelsError] = React.useState<ApiError | Error | null>(null);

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
  const selectionGenRef = React.useRef(0);
  const detailFetchSeqRef = React.useRef(0);
  const detailAbortRef = React.useRef<AbortController | null>(null);
  const inFlightDetailProjectIdRef = React.useRef<string | null>(null);
  const inFlightSilentRefreshRef = React.useRef(false);
  const projectListFetchSeqRef = React.useRef(0);
  const projectListAbortRef = React.useRef<AbortController | null>(null);
  const sseSeqCounterRef = React.useRef(0);
  const sseMsgSeqByIdRef = React.useRef<Map<string, number>>(new Map());
  const sseRunSeqByIdRef = React.useRef<Map<string, number>>(new Map());
  const lastSessionStatusSeqRef = React.useRef<Map<string, number>>(new Map());
  const lastSessionModelSeqRef = React.useRef<Map<string, number>>(new Map());
  const lastSessionModelValueRef = React.useRef<Map<string, string>>(new Map());
  const silentRefreshTimerRef = React.useRef<ReturnType<typeof setTimeout> | null>(null);
  const projectListRefreshTimerRef = React.useRef<ReturnType<typeof setTimeout> | null>(
    null
  );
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

  const cancelPendingDetailRefresh = React.useCallback(() => {
    if (silentRefreshTimerRef.current !== null) {
      clearTimeout(silentRefreshTimerRef.current);
      silentRefreshTimerRef.current = null;
    }
  }, []);

  const clearSessionWatermarks = React.useCallback(() => {
    sseMsgSeqByIdRef.current.clear();
    sseRunSeqByIdRef.current.clear();
    lastSessionStatusSeqRef.current.clear();
    lastSessionModelSeqRef.current.clear();
    lastSessionModelValueRef.current.clear();
  }, []);

  // Cancels an in-flight GET /api/projects/{id} only when it belongs to targetProjectId (if provided),
  // preventing mutations from an earlier project from aborting the newly selected project's fetch.
  // When silentOnly is true, an active foreground initial load (silent: false) is never aborted.
  const invalidateInFlightDetailFetch = React.useCallback(
    (targetProjectId?: string, options?: { silentOnly?: boolean }): boolean => {
      if (
        targetProjectId &&
        selectedProjectIdRef.current !== targetProjectId &&
        inFlightDetailProjectIdRef.current !== targetProjectId
      ) {
        return false;
      }
      if (
        targetProjectId &&
        inFlightDetailProjectIdRef.current !== null &&
        inFlightDetailProjectIdRef.current !== targetProjectId
      ) {
        return false;
      }
      if (options?.silentOnly && !inFlightSilentRefreshRef.current) {
        return false;
      }
      const abortedSilent = inFlightSilentRefreshRef.current;
      inFlightSilentRefreshRef.current = false;
      inFlightDetailProjectIdRef.current = null;
      detailAbortRef.current?.abort();
      detailAbortRef.current = null;
      detailFetchSeqRef.current += 1;
      return abortedSilent;
    },
    []
  );

  const invalidateInFlightProjectListFetch = React.useCallback(() => {
    projectListAbortRef.current?.abort();
    projectListAbortRef.current = null;
    projectListFetchSeqRef.current += 1;
  }, []);

  const refreshProjectsRef = React.useRef<
    (options?: { reconcileSelection?: boolean }) => Promise<ProjectSummary[]>
  >(async () => []);

  const loadProjectDetail = React.useCallback(
    async (
      projectId: string,
      options: { silent?: boolean } = {}
    ): Promise<ProjectDetailResponse | null> => {
      // Never cancel or overwrite the currently selected project when a stale async task calls back for an old project.
      if (selectedProjectIdRef.current !== projectId) {
        return null;
      }
      const { silent = false } = options;
      cancelPendingDetailRefresh();
      detailAbortRef.current?.abort();
      const controller = new AbortController();
      detailAbortRef.current = controller;
      inFlightDetailProjectIdRef.current = projectId;
      inFlightSilentRefreshRef.current = silent;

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
        let committed = normalized;

        // Preserve any newer SSE session events or model switches that landed while this HTTP request was in flight.
        setProjectDetail((prev) => {
          const modelSeq = lastSessionModelSeqRef.current.get(projectId) ?? 0;
          const newerModel =
            modelSeq > fetchStartSseSeq
              ? lastSessionModelValueRef.current.get(projectId)
              : undefined;

          if (
            prev &&
            prev.project.id === projectId &&
            prev.session &&
            normalized.session &&
            sseSeqCounterRef.current > fetchStartSseSeq
          ) {
            const statusSeq = lastSessionStatusSeqRef.current.get(projectId) ?? 0;
            const mergedSession = {
              ...normalized.session,
              status:
                statusSeq > fetchStartSseSeq
                  ? prev.session.status
                  : normalized.session.status,
              active_run_id:
                statusSeq > fetchStartSseSeq
                  ? prev.session.active_run_id
                  : normalized.session.active_run_id,
              active_model:
                newerModel ??
                (modelSeq > fetchStartSseSeq
                  ? prev.session.active_model
                  : normalized.session.active_model),
              messages: mergeSessionMessages(
                normalized.session.messages,
                prev.session.messages,
                sseMsgSeqByIdRef.current,
                fetchStartSseSeq
              ),
              runs: mergeSessionRuns(
                normalized.session.runs,
                prev.session.runs,
                sseRunSeqByIdRef.current,
                fetchStartSseSeq
              ),
            };
            committed = { ...normalized, session: mergedSession };
            return committed;
          }
          if (normalized.session && newerModel) {
            committed = {
              ...normalized,
              session: {
                ...normalized.session,
                active_model: newerModel,
              },
            };
            return committed;
          }
          return normalized;
        });

        for (const [id, msgSeq] of sseMsgSeqByIdRef.current) {
          if (msgSeq <= fetchStartSseSeq) sseMsgSeqByIdRef.current.delete(id);
        }
        for (const [id, runSeq] of sseRunSeqByIdRef.current) {
          if (runSeq <= fetchStartSseSeq) sseRunSeqByIdRef.current.delete(id);
        }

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
        return committed;
      } catch (err) {
        if (controller.signal.aborted || !mountedRef.current) {
          return null;
        }
        if (seq === detailFetchSeqRef.current && selectedProjectIdRef.current === projectId) {
          if (silent && isApiError(err) && err.code === 'not_found') {
            // Selected project was removed externally (e.g. remote /api/reset); reconcile list & selection.
            void refreshProjectsRef.current({ reconcileSelection: true }).catch(() => {});
          } else if (!silent) {
            const errorObj = err instanceof Error ? err : new Error(String(err));
            setProjectError(errorObj);
          }
        }
        return null;
      } finally {
        if (detailAbortRef.current === controller) {
          detailAbortRef.current = null;
          inFlightDetailProjectIdRef.current = null;
          inFlightSilentRefreshRef.current = false;
        }
        if (mountedRef.current && seq === detailFetchSeqRef.current && !silent) {
          setProjectLoading(false);
        }
      }
    },
    [cancelPendingDetailRefresh]
  );

  const refreshProjects = React.useCallback(
    async (options: { reconcileSelection?: boolean } = {}): Promise<ProjectSummary[]> => {
      const { reconcileSelection = false } = options;
      projectListAbortRef.current?.abort();
      const controller = new AbortController();
      projectListAbortRef.current = controller;
      projectListFetchSeqRef.current += 1;
      const seq = projectListFetchSeqRef.current;

      try {
        const res = await apiClient.listProjects({ signal: controller.signal });
        const list = res.projects ?? [];
        if (!mountedRef.current || seq !== projectListFetchSeqRef.current) {
          return list;
        }
        setProjects(list);
        setProjectsError(null);

        if (reconcileSelection) {
          const currentId = selectedProjectIdRef.current;
          const stillExists = Boolean(currentId && list.some((p) => p.id === currentId));
          if (!stillExists) {
            const nextId = list[0]?.id ?? null;
            selectionGenRef.current += 1;
            selectedProjectIdRef.current = nextId;
            projectDetailRef.current = null;
            setSelectedProjectId(nextId);
            setProjectDetail(null);
            setProjectError(null);
            setSidePeek((prev) => (prev?.kind === 'company_manual' ? prev : null));
            if (nextId) {
              void loadProjectDetail(nextId, { silent: false });
            } else {
              invalidateInFlightDetailFetch();
              setProjectLoading(false);
            }
          }
        }
        return list;
      } catch (err) {
        if (controller.signal.aborted || !mountedRef.current) {
          return [];
        }
        if (seq === projectListFetchSeqRef.current) {
          const errorObj = err instanceof Error ? err : new Error(String(err));
          setProjectsError(errorObj);
        }
        throw err;
      } finally {
        if (projectListAbortRef.current === controller) {
          projectListAbortRef.current = null;
        }
        if (mountedRef.current && seq === projectListFetchSeqRef.current) {
          setProjectsLoading(false);
        }
      }
    },
    [invalidateInFlightDetailFetch, loadProjectDetail]
  );
  refreshProjectsRef.current = refreshProjects;

  const refreshCurrentProject = React.useCallback(
    async (options?: { silent?: boolean }): Promise<ProjectDetailResponse | null> => {
      const currentId = selectedProjectIdRef.current;
      if (!currentId) {
        setProjectsLoading(true);
        setProjectsError(null);
        try {
          const list = await refreshProjects({ reconcileSelection: true });
          const nextId = selectedProjectIdRef.current ?? list[0]?.id ?? null;
          if (!nextId) return null;
          return projectDetailRef.current?.project.id === nextId
            ? projectDetailRef.current
            : null;
        } catch {
          return null;
        }
      }
      return loadProjectDetail(currentId, options);
    },
    [loadProjectDetail, refreshProjects]
  );

  const scheduleProjectListRefresh = React.useCallback(
    (reconcileSelection = false) => {
      if (projectListRefreshTimerRef.current !== null) {
        return;
      }
      projectListRefreshTimerRef.current = setTimeout(() => {
        projectListRefreshTimerRef.current = null;
        if (!mountedRef.current) return;
        void refreshProjects({ reconcileSelection }).catch(() => {});
      }, SILENT_REFRESH_DEBOUNCE_MS);
    },
    [refreshProjects]
  );

  const scheduleSilentRefresh = React.useCallback(
    (includeProjectList = false, reconcileSelection = false) => {
      if (includeProjectList) {
        scheduleProjectListRefresh(reconcileSelection);
      }
      if (silentRefreshTimerRef.current !== null) {
        return;
      }
      silentRefreshTimerRef.current = setTimeout(() => {
        silentRefreshTimerRef.current = null;
        if (!mountedRef.current) return;
        const currentId = selectedProjectIdRef.current;
        if (currentId) {
          void loadProjectDetail(currentId, { silent: true });
        }
      }, SILENT_REFRESH_DEBOUNCE_MS);
    },
    [loadProjectDetail, scheduleProjectListRefresh]
  );

  const selectProject = React.useCallback(
    (projectId: string) => {
      if (!projectId) return;
      if (
        selectedProjectIdRef.current === projectId &&
        projectDetailRef.current?.project.id === projectId
      ) {
        return;
      }
      selectionGenRef.current += 1;
      selectedProjectIdRef.current = projectId;
      // Clear stale project detail immediately so the UI cannot display or mutate project A while project B is loading/failing.
      projectDetailRef.current = null;
      setSelectedProjectId(projectId);
      setProjectDetail(null);
      setProjectError(null);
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
        await refreshProjects({ reconcileSelection: true });
      } catch {
        // Error state already stored in projectsError by refreshProjects.
      }
    })();

    void (async () => {
      try {
        const res = await apiClient.listModels({ signal: bootstrapAbort.signal });
        if (!mountedRef.current) return;
        setModels(res.models ?? []);
        setDefaultModel(res.default_model ?? '');
        setFirewallModel(res.firewall_model ?? '');
        setModelsError(null);
      } catch (err) {
        if (bootstrapAbort.signal.aborted || !mountedRef.current) return;
        // Preserve actual error so UI can distinguish 503 model_unavailable from transient transport failures.
        setModels([]);
        setModelsError(err instanceof Error ? err : new Error(String(err)));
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
      projectListAbortRef.current?.abort();
      if (silentRefreshTimerRef.current !== null) {
        clearTimeout(silentRefreshTimerRef.current);
        silentRefreshTimerRef.current = null;
      }
      if (projectListRefreshTimerRef.current !== null) {
        clearTimeout(projectListRefreshTimerRef.current);
        projectListRefreshTimerRef.current = null;
      }
      for (const timer of timersMap.values()) {
        clearTimeout(timer);
      }
      timersMap.clear();
    };
  }, [refreshProjects]);

  // Single global EventSource subscription with streaming accumulator and debounced refresh.
  React.useEffect(() => {
    const handleEvent = (ev: CangtingSseEvent) => {
      if (!mountedRef.current) return;
      sseSeqCounterRef.current += 1;
      const receivedSeq = sseSeqCounterRef.current;
      const activeProjectId = selectedProjectIdRef.current;
      const activeSessionId = projectDetailRef.current?.session?.session_id ?? null;

      if (ev.type === 'resync_required') {
        clearSessionWatermarks();
        setDraftsByStep({});
        setLiveActionsById({});
        setWorkspaceResetVersion((v) => v + 1);
        scheduleSilentRefresh(true, true);
        return;
      }

      const isCurrentProject = eventMatchesActiveProject(
        ev,
        activeProjectId,
        activeSessionId
      );

      switch (ev.type) {
        case 'run.started': {
          if (isCurrentProject && activeProjectId) {
            lastSessionStatusSeqRef.current.set(activeProjectId, receivedSeq);
            sseRunSeqByIdRef.current.set(ev.run_id, receivedSeq);
            setProjectDetail((prev) => {
              if (!prev?.session) return prev;
              const nextRun: SessionRunView = {
                id: ev.run_id,
                status: ev.data.status,
                current_step: ev.data.current_step,
                stop_reason: ev.data.stop_reason,
                error_message: ev.data.error_message,
                created_at: ev.timestamp,
              };
              return {
                ...prev,
                session: {
                  ...prev.session,
                  status: 'running',
                  active_run_id: ev.run_id,
                  runs: upsertSessionRun(prev.session.runs, nextRun),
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
            sseMsgSeqByIdRef.current.set(ev.data.message_id, receivedSeq);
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
              timestamp: ev.timestamp,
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
          if (isCurrentProject && activeProjectId) {
            lastSessionStatusSeqRef.current.set(activeProjectId, receivedSeq);
            sseRunSeqByIdRef.current.set(ev.run_id, receivedSeq);
            // Abort any mid-run silent snapshot so it cannot overwrite terminal state before the final refresh lands.
            if (inFlightSilentRefreshRef.current) {
              invalidateInFlightDetailFetch(activeProjectId);
            }
            setProjectDetail((prev) => {
              if (!prev?.session) return prev;
              const stillActive =
                prev.session.active_run_id && prev.session.active_run_id !== ev.run_id;
              const finishedRun: SessionRunView = {
                id: ev.run_id,
                status: ev.data.status,
                current_step: ev.data.current_step,
                stop_reason: ev.data.stop_reason,
                error_message: ev.data.error_message,
                created_at: ev.timestamp,
                finished_at: ev.timestamp,
              };
              return {
                ...prev,
                session: {
                  ...prev.session,
                  status: stillActive ? 'running' : 'idle',
                  active_run_id: stillActive ? prev.session.active_run_id : undefined,
                  runs: upsertSessionRun(prev.session.runs, finishedRun),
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
          if (isCurrentProject && activeProjectId && ev.data.active_model) {
            lastSessionModelSeqRef.current.set(activeProjectId, receivedSeq);
            lastSessionModelValueRef.current.set(activeProjectId, ev.data.active_model);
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
      onReconnect: ({ cursorPreserved }) => {
        if (!mountedRef.current) return;
        if (!cursorPreserved) {
          clearSessionWatermarks();
          setDraftsByStep({});
          setLiveActionsById({});
        }
        // Always reconcile project list and current detail after reconnect; keep active drafts when Last-Event-ID resumed cleanly.
        scheduleSilentRefresh(true, true);
      },
    });

    return () => {
      handle.close();
    };
  }, [clearSessionWatermarks, invalidateInFlightDetailFetch, scheduleSilentRefresh]);

  // --- Workspace & Session Mutations ---

  const createProject = React.useCallback(
    async (input: CreateProjectInput): Promise<Project> => {
      const res = await apiClient.createProject(input);
      const created = res.project;
      invalidateInFlightProjectListFetch();
      setProjectsError(null);
      setProjects((prev) => upsertProjectSummary(prev, summarizeProject(created)));
      selectionGenRef.current += 1;
      selectedProjectIdRef.current = created.id;
      projectDetailRef.current = null;
      setSelectedProjectId(created.id);
      setProjectDetail(null);
      setProjectError(null);
      setActiveView('board');
      setSidePeek((prev) => (prev?.kind === 'company_manual' ? prev : null));
      await loadProjectDetail(created.id, { silent: false });
      pushToast({
        tone: 'success',
        title: `已新建项目 ${created.id}`,
        description: created.name,
      });
      return created;
    },
    [invalidateInFlightProjectListFetch, loadProjectDetail, pushToast]
  );

  const resetWorkspace = React.useCallback(async (): Promise<ProjectSummary[]> => {
    const res = await apiClient.resetWorkspace();
    const list = res.projects ?? [];
    invalidateInFlightProjectListFetch();
    clearSessionWatermarks();
    setProjectsError(null);
    setProjects(list);
    setDraftsByStep({});
    setLiveActionsById({});
    setSidePeek(null);
    setActiveView('board');
    setWorkspaceResetVersion((v) => v + 1);
    setExplicitResetVersion((v) => v + 1);
    const nextId =
      list.find((p) => p.id === selectedProjectIdRef.current)?.id ?? list[0]?.id ?? null;
    selectionGenRef.current += 1;
    selectedProjectIdRef.current = nextId;
    projectDetailRef.current = null;
    setSelectedProjectId(nextId);
    setProjectDetail(null);
    setProjectError(null);
    if (nextId) {
      await loadProjectDetail(nextId, { silent: false });
    } else {
      invalidateInFlightDetailFetch();
    }
    pushToast({
      tone: 'success',
      title: '已恢复初始演示状态',
      description: `已重置 ${list.length} 个预置跟进项目与会话记录`,
    });
    return list;
  }, [
    clearSessionWatermarks,
    invalidateInFlightDetailFetch,
    invalidateInFlightProjectListFetch,
    loadProjectDetail,
    pushToast,
  ]);

  const setSessionModel = React.useCallback(
    async (modelRef: string): Promise<SetSessionModelResponse> => {
      const projectId = selectedProjectIdRef.current;
      if (!projectId) {
        throw new Error('未选择当前项目');
      }
      const originatingGen = selectionGenRef.current;
      const res = await apiClient.setSessionModel(projectId, { model: modelRef });
      if (!mountedRef.current || selectedProjectIdRef.current !== projectId) {
        return res;
      }
      const currentSessionId = projectDetailRef.current?.session?.session_id;
      if (currentSessionId && res.session_id && currentSessionId !== res.session_id) {
        return res;
      }
      sseSeqCounterRef.current += 1;
      lastSessionModelSeqRef.current.set(projectId, sseSeqCounterRef.current);
      lastSessionModelValueRef.current.set(projectId, res.active_model);
      // Never abort an active foreground initial load (e.g. after switching A -> B -> A while PUT was in flight).
      const abortedSilent =
        originatingGen === selectionGenRef.current
          ? invalidateInFlightDetailFetch(projectId, { silentOnly: true })
          : false;
      setProjectDetail((prev) => {
        if (!prev?.session || prev.project.id !== projectId) return prev;
        if (res.session_id && prev.session.session_id !== res.session_id) return prev;
        return {
          ...prev,
          session: {
            ...prev.session,
            active_model: res.active_model,
          },
        };
      });
      if (abortedSilent) {
        scheduleSilentRefresh(false);
      }
      return res;
    },
    [invalidateInFlightDetailFetch, scheduleSilentRefresh]
  );

  const submitPrompt = React.useCallback(
    async (
      prompt: string,
      options?: {
        projectId?: string;
        idempotencyKey?: string;
        thinkingLevel?: ThinkingLevel | '';
        openCopilot?: boolean;
      }
    ): Promise<PromptSubmissionResponse> => {
      const projectId = options?.projectId ?? selectedProjectIdRef.current;
      if (!projectId) {
        throw new Error('未选择当前项目');
      }
      if (options?.openCopilot && selectedProjectIdRef.current === projectId) {
        setRightPanelOpen(true);
      }
      const originatingGen = selectionGenRef.current;
      const submitStartSeq = sseSeqCounterRef.current;
      const prevStatusSeq = lastSessionStatusSeqRef.current.get(projectId) ?? 0;
      const res = await apiClient.submitPrompt(projectId, {
        prompt,
        idempotency_key: options?.idempotencyKey,
        thinking_level: options?.thinkingLevel,
      });
      if (!mountedRef.current || selectedProjectIdRef.current !== projectId) {
        return res;
      }
      // Do not regress a completed/updated session back to running if SSE already delivered newer run events or request was deduplicated.
      const latestStatusSeq = lastSessionStatusSeqRef.current.get(projectId) ?? 0;
      const hasNewerRunEvent = latestStatusSeq > Math.max(submitStartSeq, prevStatusSeq);
      if (res.deduplicated || hasNewerRunEvent) {
        return res;
      }
      const abortedSilent =
        originatingGen === selectionGenRef.current
          ? invalidateInFlightDetailFetch(projectId, { silentOnly: true })
          : false;
      sseSeqCounterRef.current += 1;
      lastSessionStatusSeqRef.current.set(projectId, sseSeqCounterRef.current);
      setProjectDetail((prev) => {
        if (!prev?.session || prev.project.id !== projectId) return prev;
        if (res.session_id && prev.session.session_id !== res.session_id) return prev;
        return {
          ...prev,
          session: {
            ...prev.session,
            status: 'running',
          },
        };
      });
      if (abortedSilent) {
        scheduleSilentRefresh(false);
      }
      return res;
    },
    [invalidateInFlightDetailFetch, scheduleSilentRefresh]
  );

  const abortRun = React.useCallback(async (): Promise<AbortRunResponse> => {
    const projectId = selectedProjectIdRef.current;
    if (!projectId) {
      throw new Error('未选择当前项目');
    }
    const res = await apiClient.abortRun(projectId);
    if (res.aborted && selectedProjectIdRef.current === projectId) {
      scheduleSilentRefresh(false);
    }
    return res;
  }, [scheduleSilentRefresh]);

  const patchProject = React.useCallback(
    async (patch: PatchProjectRequest): Promise<Project> => {
      const projectId = selectedProjectIdRef.current;
      if (!projectId) throw new Error('未选择当前项目');
      const res = await apiClient.patchProject(projectId, patch);
      setProjects((prev) => upsertProjectSummary(prev, summarizeProject(res.project)));
      if (selectedProjectIdRef.current !== projectId) {
        return res.project;
      }
      const abortedSilent = invalidateInFlightDetailFetch(projectId);
      setProjectDetail((prev) =>
        prev && prev.project.id === projectId ? { ...prev, project: res.project } : prev
      );
      if (abortedSilent) {
        scheduleSilentRefresh(false);
      }
      return res.project;
    },
    [invalidateInFlightDetailFetch, scheduleSilentRefresh]
  );

  const decideCardUpdate = React.useCallback(
    async (
      updateId: string,
      status: 'confirmed' | 'dismissed'
    ): Promise<Project> => {
      const projectId = selectedProjectIdRef.current;
      if (!projectId) throw new Error('未选择当前项目');
      const res = await apiClient.decideCardUpdate(projectId, updateId, { status });
      if (selectedProjectIdRef.current !== projectId) {
        return res.project;
      }
      const abortedSilent = invalidateInFlightDetailFetch(projectId);
      setProjectDetail((prev) =>
        prev && prev.project.id === projectId ? { ...prev, project: res.project } : prev
      );
      if (abortedSilent) {
        scheduleSilentRefresh(false);
      }
      return res.project;
    },
    [invalidateInFlightDetailFetch, scheduleSilentRefresh]
  );

  const savePeople = React.useCallback(
    async (people: Person[]): Promise<PeopleFile> => {
      const projectId = selectedProjectIdRef.current;
      if (!projectId) throw new Error('未选择当前项目');
      const saved = await apiClient.putPeople(projectId, { people });
      if (selectedProjectIdRef.current !== projectId) {
        return saved;
      }
      const abortedSilent = invalidateInFlightDetailFetch(projectId);
      setProjectDetail((prev) =>
        prev && prev.project.id === projectId ? { ...prev, people: saved } : prev
      );
      if (abortedSilent) {
        scheduleSilentRefresh(false);
      }
      return saved;
    },
    [invalidateInFlightDetailFetch, scheduleSilentRefresh]
  );

  const saveBoard = React.useCallback(
    async (items: BoardItem[]): Promise<BoardFile> => {
      const projectId = selectedProjectIdRef.current;
      if (!projectId) throw new Error('未选择当前项目');
      const saved = await apiClient.putBoard(projectId, { items });
      if (selectedProjectIdRef.current !== projectId) {
        return saved;
      }
      const abortedSilent = invalidateInFlightDetailFetch(projectId);
      setProjectDetail((prev) =>
        prev && prev.project.id === projectId ? { ...prev, board: saved } : prev
      );
      if (abortedSilent) {
        scheduleSilentRefresh(false);
      }
      return saved;
    },
    [invalidateInFlightDetailFetch, scheduleSilentRefresh]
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
      if (selectedProjectIdRef.current === projectId) {
        await loadProjectDetail(projectId, { silent: true });
      }
      return res;
    },
    [loadProjectDetail]
  );

  const saveProjectDoc = React.useCallback(
    async (
      path: string,
      content: string,
      options?: { projectId?: string }
    ): Promise<ProjectDocResponse> => {
      const projectId = options?.projectId ?? selectedProjectIdRef.current;
      if (!projectId) throw new Error('未选择当前项目');
      const saved = await apiClient.putProjectDoc(projectId, { path, content });
      if (selectedProjectIdRef.current === projectId) {
        if (path === 'AGENT.md') {
          setProjectDetail((prev) =>
            prev && prev.project.id === projectId
              ? { ...prev, agent_md: saved.content }
              : prev
          );
        }
        await loadProjectDetail(projectId, { silent: true });
      }
      return saved;
    },
    [loadProjectDetail]
  );

  const deleteProjectDoc = React.useCallback(
    async (path: string): Promise<DeleteProjectDocResponse> => {
      const projectId = selectedProjectIdRef.current;
      if (!projectId) throw new Error('未选择当前项目');
      const res = await apiClient.deleteProjectDoc(projectId, path);
      if (selectedProjectIdRef.current === projectId) {
        await loadProjectDetail(projectId, { silent: true });
      }
      return res;
    },
    [loadProjectDetail]
  );

  const reviewDeliverable = React.useCallback(
    async (path: string): Promise<ReviewDeliverableResponse> => {
      const projectId = selectedProjectIdRef.current;
      if (!projectId) throw new Error('未选择当前项目');
      const res = await apiClient.reviewDeliverable(projectId, { path });
      if (selectedProjectIdRef.current !== projectId) {
        return res;
      }
      const abortedSilent = invalidateInFlightDetailFetch(projectId);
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
      if (abortedSilent) {
        scheduleSilentRefresh(false);
      }
      return res;
    },
    [invalidateInFlightDetailFetch, scheduleSilentRefresh]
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
          overlay.data.state === 'BLOCKED' ||
          Boolean(overlay.data.error_message) ||
          Boolean(prev?.result_is_error),
        result_metadata: prev?.result_metadata,
        started_at: prev?.started_at,
        finished_at: prev?.finished_at,
        created_at: prev?.created_at ?? overlay.timestamp,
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
    setSidePeekSeq((s) => s + 1);
  }, []);

  const closeSidePeek = React.useCallback(() => {
    setSidePeek(null);
  }, []);

  const value = React.useMemo<WorkbenchContextValue>(
    () => ({
      projects,
      projectsLoading,
      projectsError,
      selectedProjectId,
      selectProject,
      projectDetail,
      projectLoading,
      projectError,
      refreshVersion,
      workspaceResetVersion,
      explicitResetVersion,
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
      sidePeekSeq,
      openSidePeek,
      closeSidePeek,
      createProjectModalOpen,
      setCreateProjectModalOpen,
      addSourceModalOpen,
      setAddSourceModalOpen,
      resetDialogOpen,
      setResetDialogOpen,

      models,
      defaultModel,
      firewallModel,
      modelsLoading,
      modelsError,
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
      projectsError,
      selectedProjectId,
      selectProject,
      projectDetail,
      projectLoading,
      projectError,
      refreshVersion,
      workspaceResetVersion,
      explicitResetVersion,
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
      sidePeekSeq,
      openSidePeek,
      closeSidePeek,
      createProjectModalOpen,
      addSourceModalOpen,
      resetDialogOpen,
      models,
      defaultModel,
      firewallModel,
      modelsLoading,
      modelsError,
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
