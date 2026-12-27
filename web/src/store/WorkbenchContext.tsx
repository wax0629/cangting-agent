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
  FirewallAuditRecord,
  ModelInfo,
  PatchProjectRequest,
  PeopleFile,
  Person,
  Project,
  ProjectDetailResponse,
  ProjectDocResponse,
  ProjectResponse,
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
import {
  AI_AGENT_MD_KEY,
  aiBoardKey,
  aiDeliverableKey,
  aiSourceKey,
  buildAiChangeSummary,
  computeLiveExtraChanges,
  getAiChangeGenerationKey,
  type AiChangeBadge,
  type AiChangeSummary,
} from '../lib/aiChangeTracker';
import type { AiFileDiff } from '../lib/aiDiff';
import type { CopilotContextItem } from '../lib/copilotContext';

export type WorkbenchView = 'board' | 'card' | 'people' | 'docs';

export type SidePeekTarget =
  | { kind: 'evidence'; sourcePath: string; quote?: string; title?: string }
  | { kind: 'deliverable'; path: string; aiDiff?: AiFileDiff }
  | { kind: 'company_manual' }
  | { kind: 'agent_md'; aiDiff?: AiFileDiff }
  | { kind: 'board_item'; itemId: string; returnDiff?: AiFileDiff }
  | { kind: 'ai_diff'; diff: AiFileDiff };

export interface LiveActionOverlay {
  project_id?: string;
  session_id: string;
  run_id: string;
  step_no: number;
  received_seq: number;
  timestamp: string;
  data: ActionEventData;
}

export interface CopilotDraftPrefill {
  projectId: string;
  text: string;
  seq: number;
}

export interface CopilotLiveContextValue {
  sseStatus: SseConnectionStatus;
  streamingDrafts: StreamDraft[];
  mergedSessionActions: SessionActionView[];
}

export interface WorkbenchCoreContextValue {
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
  workspaceHardResetVersion: number;
  explicitResetVersion: number;
  refreshProjects: (options?: { reconcileSelection?: boolean }) => Promise<ProjectSummary[]>;
  refreshCurrentProject: (options?: { silent?: boolean }) => Promise<ProjectDetailResponse | null>;
  createProject: (input: CreateProjectInput) => Promise<Project>;
  resetWorkspace: () => Promise<ProjectSummary[]>;

  activeView: WorkbenchView;
  setActiveView: (view: WorkbenchView) => void;
  focusedPersonId: string | null;
  focusedPersonSeq: number;
  navigateToPerson: (personId: string) => void;
  copilotDraftPrefill: CopilotDraftPrefill | null;
  prefillCopilotPrompt: (prompt: string, options?: { projectId?: string }) => void;
  consumeCopilotDraftPrefill: (seq: number) => void;
  copilotContexts: CopilotContextItem[];
  copilotFocusSeq: number;
  attachCopilotContext: (
    item: CopilotContextItem,
    options?: { openPanel?: boolean }
  ) => void;
  removeCopilotContext: (key: string) => void;
  clearCopilotContexts: (projectId?: string) => void;
  activeDragBoardItemId: string | null;
  setActiveDragBoardItemId: (itemId: string | null) => void;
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
  forceCloseSidePeek: () => void;
  setSidePeekDirty: (dirty: boolean) => void;
  closeSidePeekIf: (
    projectId: string,
    matcher: (current: SidePeekTarget) => boolean
  ) => void;
  notifyCompanyManualUpdated: () => void;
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

  patchProject: (
    patch: PatchProjectRequest,
    options?: { projectId?: string }
  ) => Promise<Project>;
  mutateProject: (
    builder: (latestProject: Project) => PatchProjectRequest,
    options?: { projectId?: string }
  ) => Promise<Project>;
  decideCardUpdate: (
    updateId: string,
    status: 'confirmed' | 'dismissed',
    options?: { projectId?: string; expectedItemVersion?: string }
  ) => Promise<Project>;
  savePeople: (
    people: Person[],
    options?: { projectId?: string }
  ) => Promise<PeopleFile>;
  mutatePeople: (
    updater: (latestPeople: Person[]) => Person[],
    options?: { projectId?: string }
  ) => Promise<PeopleFile>;
  saveBoard: (
    items: BoardItem[],
    options?: { projectId?: string }
  ) => Promise<BoardFile>;
  mutateBoard: (
    updater: (latestItems: BoardItem[]) => BoardItem[],
    options?: { projectId?: string }
  ) => Promise<BoardFile>;
  transferBoardItem: (
    itemId: string,
    targetProjectId?: string,
    options?: { projectId?: string }
  ) => Promise<TransferBoardItemResponse>;
  saveProjectDoc: (
    path: string,
    content: string,
    options?: { projectId?: string; expectedVersion?: string }
  ) => Promise<ProjectDocResponse>;
  deleteProjectDoc: (
    path: string,
    options?: { projectId?: string }
  ) => Promise<DeleteProjectDocResponse>;
  reviewDeliverable: (
    path: string,
    options?: { projectId?: string }
  ) => Promise<ReviewDeliverableResponse & { stale?: boolean }>;

  toasts: ToastMessage[];
  pushToast: (toast: Omit<ToastMessage, 'id'>) => string;
  dismissToast: (id: string) => void;

  aiChanges: AiChangeSummary;
  markAiChangeSeen: (key: string) => void;
  markAllAiChangesSeen: () => void;
}

export type WorkbenchContextValue = WorkbenchCoreContextValue & CopilotLiveContextValue;

const DEFAULT_RIGHT_PANEL_WIDTH = 380;
export const MIN_RIGHT_PANEL_WIDTH = 310;
export const MAX_RIGHT_PANEL_WIDTH = 560;
const SILENT_REFRESH_DEBOUNCE_MS = 160;
const TOAST_AUTO_DISMISS_MS = 4500;

const WorkbenchCoreContext = React.createContext<WorkbenchCoreContextValue | null>(null);
const CopilotLiveContext = React.createContext<CopilotLiveContextValue | null>(null);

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
  const existing = list[idx];
  if (
    existing.name === summary.name &&
    existing.client_org === summary.client_org &&
    existing.partner_org === summary.partner_org &&
    existing.status === summary.status &&
    existing.stage === summary.stage &&
    existing.summary === summary.summary
  ) {
    return list;
  }
  const next = list.slice();
  next[idx] = summary;
  return next;
}

function reuseEqualSlice<T>(prev: T, next: T): T {
  if (prev === next) return prev;
  try {
    return JSON.stringify(prev) === JSON.stringify(next) ? prev : next;
  } catch {
    return next;
  }
}

function preserveUnchangedDetailSlices(
  prev: ProjectDetailResponse | null,
  next: ProjectDetailResponse
): ProjectDetailResponse {
  if (!prev || prev.project.id !== next.project.id) return next;
  return {
    ...next,
    project: reuseEqualSlice(prev.project, next.project),
    people: reuseEqualSlice(prev.people, next.people),
    board: reuseEqualSlice(prev.board, next.board),
    audits: reuseEqualSlice(prev.audits, next.audits),
    sources: reuseEqualSlice(prev.sources, next.sources),
    deliverables: reuseEqualSlice(prev.deliverables, next.deliverables),
    last_diff: reuseEqualSlice(prev.last_diff, next.last_diff),
  };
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

function enqueueKeyed<T>(
  tails: Map<string, Promise<unknown>>,
  key: string,
  task: () => Promise<T>
): Promise<T> {
  const prev = tails.get(key) ?? Promise.resolve();
  const run = prev.catch(() => undefined).then(() => task());
  const cleanup = run.then(
    () => {
      if (tails.get(key) === cleanup) {
        tails.delete(key);
      }
    },
    () => {
      if (tails.get(key) === cleanup) {
        tails.delete(key);
      }
    }
  );
  tails.set(key, cleanup);
  return run;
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
  const [workspaceHardResetVersion, setWorkspaceHardResetVersion] = React.useState(0);
  const [explicitResetVersion, setExplicitResetVersion] = React.useState(0);

  const [activeView, setActiveView] = React.useState<WorkbenchView>('board');
  const [focusedPersonId, setFocusedPersonId] = React.useState<string | null>(null);
  const [focusedPersonSeq, setFocusedPersonSeq] = React.useState(0);
  const [copilotDraftPrefill, setCopilotDraftPrefill] =
    React.useState<CopilotDraftPrefill | null>(null);
  const copilotPrefillSeqRef = React.useRef(0);
  const [copilotContexts, setCopilotContexts] = React.useState<CopilotContextItem[]>([]);
  const [copilotFocusSeq, setCopilotFocusSeq] = React.useState(0);
  const [activeDragBoardItemId, setActiveDragBoardItemId] = React.useState<string | null>(null);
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
  const [seenAiChangesByGen, setSeenAiChangesByGen] = React.useState<
    Record<string, string[]>
  >({});
  const [liveExtraChangesByGen, setLiveExtraChangesByGen] = React.useState<
    Record<string, AiChangeBadge[]>
  >({});

  const selectedProjectIdRef = React.useRef<string | null>(null);
  selectedProjectIdRef.current = selectedProjectId;

  const projectDetailRef = React.useRef<ProjectDetailResponse | null>(null);
  projectDetailRef.current = projectDetail;

  const workspaceHardResetVersionRef = React.useRef(0);
  workspaceHardResetVersionRef.current = workspaceHardResetVersion;

  const boardQueueRef = React.useRef<Map<string, Promise<unknown>>>(new Map());
  const peopleQueueRef = React.useRef<Map<string, Promise<unknown>>>(new Map());
  const projectQueueRef = React.useRef<Map<string, Promise<unknown>>>(new Map());
  const latestBoardByProjectRef = React.useRef<Map<string, BoardItem[]>>(new Map());
  const latestPeopleByProjectRef = React.useRef<Map<string, Person[]>>(new Map());
  const latestProjectByProjectRef = React.useRef<Map<string, Project>>(new Map());
  const latestProjectVersionRef = React.useRef<Map<string, string>>(new Map());
  const latestCardUpdateVersionsRef = React.useRef<Map<string, Record<string, string>>>(
    new Map()
  );
  const latestPeopleVersionRef = React.useRef<Map<string, string>>(new Map());
  const latestBoardVersionRef = React.useRef<Map<string, string>>(new Map());
  const deliverableVersionRef = React.useRef<Map<string, number>>(new Map());
  const reconnectRetryTimerRef = React.useRef<ReturnType<typeof setTimeout> | null>(null);
  const reconnectRetryAttemptRef = React.useRef(0);

  const bumpDeliverableVersion = React.useCallback((projectId: string, path: string): number => {
    const key = `${projectId}::${path}`;
    const next = (deliverableVersionRef.current.get(key) ?? 0) + 1;
    deliverableVersionRef.current.set(key, next);
    return next;
  }, []);

  const clearCachedMutationSnapshots = React.useCallback(() => {
    latestBoardByProjectRef.current.clear();
    latestPeopleByProjectRef.current.clear();
    latestProjectByProjectRef.current.clear();
    latestProjectVersionRef.current.clear();
    latestCardUpdateVersionsRef.current.clear();
    latestPeopleVersionRef.current.clear();
    latestBoardVersionRef.current.clear();
    deliverableVersionRef.current.clear();
  }, []);

  const mountedRef = React.useRef(true);
  const selectionGenRef = React.useRef(0);
  const detailFetchSeqRef = React.useRef(0);
  const detailAbortRef = React.useRef<AbortController | null>(null);
  const inFlightDetailProjectIdRef = React.useRef<string | null>(null);
  const inFlightSilentRefreshRef = React.useRef(false);
  const pendingSilentRetryOnErrorRef = React.useRef(false);
  const sidePeekDirtyRef = React.useRef(false);
  const sidePeekRef = React.useRef<SidePeekTarget | null>(null);
  sidePeekRef.current = sidePeek;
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
    if (reconnectRetryTimerRef.current !== null) {
      clearTimeout(reconnectRetryTimerRef.current);
      reconnectRetryTimerRef.current = null;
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
      options: { silent?: boolean; retryOnError?: boolean } = {}
    ): Promise<ProjectDetailResponse | null> => {
      // Never cancel or overwrite the currently selected project when a stale async task calls back for an old project.
      if (selectedProjectIdRef.current !== projectId) {
        return null;
      }
      const { silent = false, retryOnError = false } = options;
      // A background silent refresh must never abort an in-flight foreground load for the same project.
      if (
        silent &&
        inFlightDetailProjectIdRef.current === projectId &&
        !inFlightSilentRefreshRef.current
      ) {
        if (retryOnError) {
          pendingSilentRetryOnErrorRef.current = true;
        }
        return null;
      }
      const effectiveRetry = retryOnError || pendingSilentRetryOnErrorRef.current;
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
        reconnectRetryAttemptRef.current = 0;
        pendingSilentRetryOnErrorRef.current = false;
        const normalized = normalizeProjectDetail(raw);
        let committed = normalized;

        // If a deliverable changed or disappeared on server (e.g. background AI edit), invalidate in-flight reviews for it.
        const prevSnapshot = projectDetailRef.current;
        if (prevSnapshot && prevSnapshot.project.id === projectId) {
          const prevDelivByPath = new Map(
            prevSnapshot.deliverables.map((entry) => [entry.rel_path, entry])
          );
          for (const entry of normalized.deliverables) {
            const old = prevDelivByPath.get(entry.rel_path);
            if (
              !old ||
              old.updated_at !== entry.updated_at ||
              old.size_bytes !== entry.size_bytes
            ) {
              bumpDeliverableVersion(projectId, entry.rel_path);
            }
          }
          for (const oldPath of prevDelivByPath.keys()) {
            if (!normalized.deliverables.some((d) => d.rel_path === oldPath)) {
              bumpDeliverableVersion(projectId, oldPath);
            }
          }
        }

        // Preserve any newer SSE session events or model switches that landed while this HTTP request was in flight.
        setProjectDetail((prev) => {
          const modelSeq = lastSessionModelSeqRef.current.get(projectId) ?? 0;
          const newerModel =
            modelSeq > fetchStartSseSeq
              ? lastSessionModelValueRef.current.get(projectId)
              : undefined;

          let candidate = normalized;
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
            candidate = { ...normalized, session: mergedSession };
          } else if (normalized.session && newerModel) {
            candidate = {
              ...normalized,
              session: {
                ...normalized.session,
                active_model: newerModel,
              },
            };
          }
          committed = preserveUnchangedDetailSlices(prev, candidate);
          projectDetailRef.current = committed;
          return committed;
        });

        const nextDiffGenKey = getAiChangeGenerationKey(committed);
        const prevDiffGenKey = getAiChangeGenerationKey(prevSnapshot);
        if (
          prevSnapshot &&
          prevSnapshot.project.id === committed.project.id &&
          nextDiffGenKey &&
          nextDiffGenKey !== prevDiffGenKey
        ) {
          const extras = computeLiveExtraChanges(prevSnapshot, committed);
          if (extras.length > 0) {
            setLiveExtraChangesByGen((prev) => ({
              ...prev,
              [nextDiffGenKey]: extras,
            }));
          }
        }

        if (!boardQueueRef.current.has(projectId)) {
          latestBoardByProjectRef.current.set(projectId, committed.board.items);
          if (committed.board_version) {
            latestBoardVersionRef.current.set(projectId, committed.board_version);
          }
        }
        if (!peopleQueueRef.current.has(projectId)) {
          latestPeopleByProjectRef.current.set(projectId, committed.people.people);
          if (committed.people_version) {
            latestPeopleVersionRef.current.set(projectId, committed.people_version);
          }
        }
        if (!projectQueueRef.current.has(projectId)) {
          latestProjectByProjectRef.current.set(projectId, committed.project);
          if (committed.project_version) {
            latestProjectVersionRef.current.set(projectId, committed.project_version);
          }
          if (committed.card_update_versions) {
            latestCardUpdateVersionsRef.current.set(projectId, committed.card_update_versions);
          }
        }

        for (const [id, msgSeq] of sseMsgSeqByIdRef.current) {
          if (msgSeq <= fetchStartSseSeq) sseMsgSeqByIdRef.current.delete(id);
        }
        for (const [id, runSeq] of sseRunSeqByIdRef.current) {
          if (runSeq <= fetchStartSseSeq) sseRunSeqByIdRef.current.delete(id);
        }

        const docsChanged =
          !silent ||
          !prevSnapshot ||
          prevSnapshot.project.id !== projectId ||
          committed.sources !== prevSnapshot.sources ||
          committed.deliverables !== prevSnapshot.deliverables ||
          committed.audits !== prevSnapshot.audits ||
          Boolean(committed.last_diff?.agent_md_changed && committed.last_diff !== prevSnapshot.last_diff);

        setProjectError(null);
        if (docsChanged) {
          setRefreshVersion((v) => v + 1);
        }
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
          } else if (silent && effectiveRetry) {
            const attempt = reconnectRetryAttemptRef.current;
            if (attempt < 5) {
              reconnectRetryAttemptRef.current = attempt + 1;
              pendingSilentRetryOnErrorRef.current = true;
              const delayMs = Math.min(1000 * 2 ** attempt, 15000);
              const retryGen = selectionGenRef.current;
              reconnectRetryTimerRef.current = setTimeout(() => {
                reconnectRetryTimerRef.current = null;
                if (
                  !mountedRef.current ||
                  selectedProjectIdRef.current !== projectId ||
                  selectionGenRef.current !== retryGen
                ) {
                  return;
                }
                void loadProjectDetail(projectId, { silent: true, retryOnError: true });
              }, delayMs);
            } else {
              pendingSilentRetryOnErrorRef.current = false;
              pushToast({
                tone: 'warning',
                title: '项目状态同步暂时失败',
                description: '断线后多次自动同步未成功，请点击页面刷新重试。',
              });
            }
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
    [bumpDeliverableVersion, cancelPendingDetailRefresh]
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
    (includeProjectList = false, reconcileSelection = false, retryOnError = false) => {
      if (includeProjectList) {
        scheduleProjectListRefresh(reconcileSelection);
      }
      if (retryOnError) {
        pendingSilentRetryOnErrorRef.current = true;
      }
      if (silentRefreshTimerRef.current !== null) {
        return;
      }
      silentRefreshTimerRef.current = setTimeout(() => {
        silentRefreshTimerRef.current = null;
        if (!mountedRef.current) return;
        const currentId = selectedProjectIdRef.current;
        if (currentId) {
          const shouldRetry = retryOnError || pendingSilentRetryOnErrorRef.current;
          void loadProjectDetail(currentId, { silent: true, retryOnError: shouldRetry });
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
      if (sidePeekDirtyRef.current && sidePeekRef.current?.kind !== 'company_manual') {
        pushToast({
          tone: 'warning',
          title: '当前抽屉有未保存的修改',
          description: '请先保存或取消当前编辑后再切换项目。',
        });
        return;
      }
      selectionGenRef.current += 1;
      pendingSilentRetryOnErrorRef.current = false;
      reconnectRetryAttemptRef.current = 0;
      selectedProjectIdRef.current = projectId;
      // Clear stale project detail immediately so the UI cannot display or mutate project A while project B is loading/failing.
      projectDetailRef.current = null;
      setSelectedProjectId(projectId);
      setProjectDetail(null);
      setProjectError(null);
      setSidePeek((prev) => (prev?.kind === 'company_manual' ? prev : null));
      void loadProjectDetail(projectId, { silent: false });
    },
    [loadProjectDetail, pushToast]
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
      if (reconnectRetryTimerRef.current !== null) {
        clearTimeout(reconnectRetryTimerRef.current);
        reconnectRetryTimerRef.current = null;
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
        if (ev.resync.reason === 'server_restarted') {
          clearCachedMutationSnapshots();
          setSeenAiChangesByGen({});
          setLiveExtraChangesByGen({});
          workspaceHardResetVersionRef.current += 1;
          setWorkspaceHardResetVersion((v) => v + 1);
        }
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
        reconnectRetryAttemptRef.current = 0;
        if (!cursorPreserved) {
          clearSessionWatermarks();
          setDraftsByStep({});
          setLiveActionsById({});
        }
        // Always reconcile project list and current detail after reconnect with backoff retry on transient errors.
        scheduleSilentRefresh(true, true, true);
      },
    });

    return () => {
      handle.close();
    };
  }, [
    clearCachedMutationSnapshots,
    clearSessionWatermarks,
    invalidateInFlightDetailFetch,
    scheduleSilentRefresh,
  ]);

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
    clearCachedMutationSnapshots();
    setProjectsError(null);
    setProjects(list);
    setDraftsByStep({});
    setLiveActionsById({});
    setSeenAiChangesByGen({});
    setLiveExtraChangesByGen({});
    setSidePeek(null);
    setActiveView('board');
    setWorkspaceResetVersion((v) => v + 1);
    workspaceHardResetVersionRef.current += 1;
    setWorkspaceHardResetVersion((v) => v + 1);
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
    clearCachedMutationSnapshots,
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
      // If the user switched away and returned while POST /runs was in flight, a fresh snapshot already loaded
      // (or is loading); reconcile silently instead of blindly flipping an already-finished session back to running.
      if (originatingGen !== selectionGenRef.current) {
        scheduleSilentRefresh(false);
        return res;
      }
      // Do not regress a completed/updated session back to running if SSE already delivered newer run events or request was deduplicated.
      const latestStatusSeq = lastSessionStatusSeqRef.current.get(projectId) ?? 0;
      const hasNewerRunEvent = latestStatusSeq > Math.max(submitStartSeq, prevStatusSeq);
      if (res.deduplicated || hasNewerRunEvent) {
        return res;
      }
      const abortedSilent = invalidateInFlightDetailFetch(projectId, { silentOnly: true });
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

  const markAuditsStaleLocally = React.useCallback(
    (projectId: string, predicate: (relPath: string) => boolean, reason: string) => {
      setProjectDetail((prev) => {
        if (!prev || prev.project.id !== projectId) return prev;
        let changed = false;
        const nextRecords: Record<string, FirewallAuditRecord> = {};
        for (const [relPath, rec] of Object.entries(prev.audits.records)) {
          if (predicate(relPath) && !rec.stale) {
            nextRecords[relPath] = { ...rec, stale: true, stale_reason: reason };
            changed = true;
          } else {
            nextRecords[relPath] = rec;
          }
        }
        if (!changed) return prev;
        const next: ProjectDetailResponse = {
          ...prev,
          audits: { records: nextRecords },
        };
        projectDetailRef.current = next;
        return next;
      });
    },
    []
  );

  const notifyCompanyManualUpdated = React.useCallback(() => {
    const currentId = selectedProjectIdRef.current;
    if (!currentId) return;
    markAuditsStaleLocally(
      currentId,
      () => true,
      '公司产品手册已更新，旧签章已失效，正在同步最新审校状态'
    );
    scheduleSilentRefresh(false);
  }, [markAuditsStaleLocally, scheduleSilentRefresh]);

  const applyProjectResult = React.useCallback(
    (
      projectId: string,
      res: ProjectResponse,
      originatingGen: number,
      options?: { mayAffectAudits?: boolean }
    ) => {
      const updated = res.project;
      setProjects((prev) => upsertProjectSummary(prev, summarizeProject(updated)));
      if (selectedProjectIdRef.current === projectId && originatingGen !== selectionGenRef.current) {
        scheduleSilentRefresh(false);
        return;
      }
      latestProjectByProjectRef.current.set(projectId, updated);
      if (res.version) {
        latestProjectVersionRef.current.set(projectId, res.version);
      }
      if (res.card_update_versions) {
        latestCardUpdateVersionsRef.current.set(projectId, res.card_update_versions);
      }
      if (selectedProjectIdRef.current !== projectId) {
        return;
      }
      const abortedSilent = invalidateInFlightDetailFetch(projectId, { silentOnly: true });
      setProjectDetail((prev) => {
        if (!prev || prev.project.id !== projectId) return prev;
        const next: ProjectDetailResponse = {
          ...prev,
          project: updated,
          project_version: res.version ?? prev.project_version,
          card_update_versions: res.card_update_versions ?? prev.card_update_versions,
        };
        projectDetailRef.current = next;
        return next;
      });
      if (options?.mayAffectAudits) {
        markAuditsStaleLocally(
          projectId,
          () => true,
          '项目守则或基础信息已变更，旧签章已失效，正在同步最新审校状态'
        );
        scheduleSilentRefresh(false);
      } else if (abortedSilent) {
        scheduleSilentRefresh(false);
      }
    },
    [invalidateInFlightDetailFetch, markAuditsStaleLocally, scheduleSilentRefresh]
  );

  const handleVersionConflict = React.useCallback(
    (projectId: string, err: unknown) => {
      if (
        isApiError(err) &&
        err.code === 'version_conflict' &&
        selectedProjectIdRef.current === projectId
      ) {
        scheduleSilentRefresh(false);
      }
    },
    [scheduleSilentRefresh]
  );

  const patchProject = React.useCallback(
    async (
      patch: PatchProjectRequest,
      options?: { projectId?: string }
    ): Promise<Project> => {
      const projectId = options?.projectId ?? selectedProjectIdRef.current;
      if (!projectId) throw new Error('未选择当前项目');
      const originatingGen = selectionGenRef.current;
      return enqueueKeyed(projectQueueRef.current, projectId, async () => {
        const expectedVersion =
          patch.expected_version ?? latestProjectVersionRef.current.get(projectId);
        try {
          const res = await apiClient.patchProject(projectId, {
            ...patch,
            ...(expectedVersion ? { expected_version: expectedVersion } : {}),
          });
          const mayAffectAudits = Boolean(
            patch.guardrails !== undefined ||
              patch.name !== undefined ||
              patch.client_org !== undefined ||
              patch.partner_org !== undefined ||
              patch.summary !== undefined
          );
          applyProjectResult(projectId, res, originatingGen, { mayAffectAudits });
          return res.project;
        } catch (err) {
          handleVersionConflict(projectId, err);
          throw err;
        }
      });
    },
    [applyProjectResult, handleVersionConflict]
  );

  const mutateProject = React.useCallback(
    async (
      builder: (latestProject: Project) => PatchProjectRequest,
      options?: { projectId?: string }
    ): Promise<Project> => {
      const projectId = options?.projectId ?? selectedProjectIdRef.current;
      if (!projectId) throw new Error('未选择当前项目');
      const originatingGen = selectionGenRef.current;
      return enqueueKeyed(projectQueueRef.current, projectId, async () => {
        const latest =
          latestProjectByProjectRef.current.get(projectId) ??
          (projectDetailRef.current?.project.id === projectId
            ? projectDetailRef.current.project
            : null);
        if (!latest) throw new Error('当前项目详情尚未就绪');
        const patch = builder(latest);
        const expectedVersion =
          patch.expected_version ?? latestProjectVersionRef.current.get(projectId);
        try {
          const res = await apiClient.patchProject(projectId, {
            ...patch,
            ...(expectedVersion ? { expected_version: expectedVersion } : {}),
          });
          const mayAffectAudits = Boolean(
            patch.guardrails !== undefined ||
              patch.name !== undefined ||
              patch.client_org !== undefined ||
              patch.partner_org !== undefined ||
              patch.summary !== undefined
          );
          applyProjectResult(projectId, res, originatingGen, { mayAffectAudits });
          return res.project;
        } catch (err) {
          handleVersionConflict(projectId, err);
          throw err;
        }
      });
    },
    [applyProjectResult, handleVersionConflict]
  );

  const decideCardUpdate = React.useCallback(
    async (
      updateId: string,
      status: 'confirmed' | 'dismissed',
      options?: { projectId?: string; expectedItemVersion?: string }
    ): Promise<Project> => {
      const projectId = options?.projectId ?? selectedProjectIdRef.current;
      if (!projectId) throw new Error('未选择当前项目');
      const originatingGen = selectionGenRef.current;
      const capturedItemVersion =
        options?.expectedItemVersion ??
        latestCardUpdateVersionsRef.current.get(projectId)?.[updateId] ??
        (projectDetailRef.current?.project.id === projectId
          ? projectDetailRef.current.card_update_versions?.[updateId]
          : undefined);
      return enqueueKeyed(projectQueueRef.current, projectId, async () => {
        try {
          const res = await apiClient.decideCardUpdate(projectId, updateId, {
            status,
            ...(capturedItemVersion ? { expected_item_version: capturedItemVersion } : {}),
          });
          applyProjectResult(projectId, res, originatingGen);
          return res.project;
        } catch (err) {
          handleVersionConflict(projectId, err);
          throw err;
        }
      });
    },
    [applyProjectResult, handleVersionConflict]
  );

  const applyPeopleResult = React.useCallback(
    (projectId: string, saved: PeopleFile, originatingGen: number) => {
      if (selectedProjectIdRef.current === projectId && originatingGen !== selectionGenRef.current) {
        scheduleSilentRefresh(false);
        return;
      }
      const prevPeople = latestPeopleByProjectRef.current.get(projectId) ?? [];
      latestPeopleByProjectRef.current.set(projectId, saved.people);
      if (saved.version) {
        latestPeopleVersionRef.current.set(projectId, saved.version);
      }
      if (selectedProjectIdRef.current !== projectId) {
        return;
      }
      const prevById = new Map(prevPeople.map((p) => [p.id, JSON.stringify(p)]));
      const nextById = new Map(saved.people.map((p) => [p.id, JSON.stringify(p)]));
      const changedPersonIds = new Set<string>();
      for (const [id, serialized] of nextById) {
        if (prevById.get(id) !== serialized) changedPersonIds.add(id);
      }
      for (const id of prevById.keys()) {
        if (!nextById.has(id)) changedPersonIds.add(id);
      }

      const abortedSilent = invalidateInFlightDetailFetch(projectId, { silentOnly: true });
      setProjectDetail((prev) => {
        if (!prev || prev.project.id !== projectId) return prev;
        const next: ProjectDetailResponse = {
          ...prev,
          people: { people: saved.people },
          people_version: saved.version ?? prev.people_version,
        };
        projectDetailRef.current = next;
        return next;
      });
      if (changedPersonIds.size > 0) {
        markAuditsStaleLocally(
          projectId,
          (relPath) => {
            const parts = relPath.split('/');
            return parts.length >= 3 && changedPersonIds.has(parts[1]);
          },
          '对应接收人档案或沟通边界已变更，旧签章已失效，正在同步最新审校状态'
        );
      }
      if (abortedSilent) {
        scheduleSilentRefresh(false);
      }
    },
    [invalidateInFlightDetailFetch, markAuditsStaleLocally, scheduleSilentRefresh]
  );

  const mutatePeople = React.useCallback(
    async (
      updater: (latestPeople: Person[]) => Person[],
      options?: { projectId?: string }
    ): Promise<PeopleFile> => {
      const projectId = options?.projectId ?? selectedProjectIdRef.current;
      if (!projectId) throw new Error('未选择当前项目');
      const originatingGen = selectionGenRef.current;
      return enqueueKeyed(peopleQueueRef.current, projectId, async () => {
        const latest =
          latestPeopleByProjectRef.current.get(projectId) ??
          (projectDetailRef.current?.project.id === projectId
            ? projectDetailRef.current.people.people
            : []);
        const nextPeople = updater(latest);
        const expectedVersion = latestPeopleVersionRef.current.get(projectId);
        try {
          const saved = await apiClient.putPeople(projectId, {
            people: nextPeople,
            ...(expectedVersion ? { expected_version: expectedVersion } : {}),
          });
          applyPeopleResult(projectId, saved, originatingGen);
          // Refresh project detail silently so recipient-scoped audit staleness updates immediately.
          if (selectedProjectIdRef.current === projectId) {
            scheduleSilentRefresh(false);
          }
          return saved;
        } catch (err) {
          handleVersionConflict(projectId, err);
          throw err;
        }
      });
    },
    [applyPeopleResult, handleVersionConflict, scheduleSilentRefresh]
  );

  const savePeople = React.useCallback(
    async (people: Person[], options?: { projectId?: string }): Promise<PeopleFile> => {
      return mutatePeople(() => people, options);
    },
    [mutatePeople]
  );

  const applyBoardResult = React.useCallback(
    (projectId: string, saved: BoardFile, originatingGen: number) => {
      if (selectedProjectIdRef.current === projectId && originatingGen !== selectionGenRef.current) {
        scheduleSilentRefresh(false);
        return;
      }
      latestBoardByProjectRef.current.set(projectId, saved.items);
      if (saved.version) {
        latestBoardVersionRef.current.set(projectId, saved.version);
      }
      if (selectedProjectIdRef.current !== projectId) {
        return;
      }
      const abortedSilent = invalidateInFlightDetailFetch(projectId, { silentOnly: true });
      setProjectDetail((prev) => {
        if (!prev || prev.project.id !== projectId) return prev;
        const next: ProjectDetailResponse = {
          ...prev,
          board: { items: saved.items },
          board_version: saved.version ?? prev.board_version,
        };
        projectDetailRef.current = next;
        return next;
      });
      if (abortedSilent) {
        scheduleSilentRefresh(false);
      }
    },
    [invalidateInFlightDetailFetch, scheduleSilentRefresh]
  );

  const mutateBoard = React.useCallback(
    async (
      updater: (latestItems: BoardItem[]) => BoardItem[],
      options?: { projectId?: string }
    ): Promise<BoardFile> => {
      const projectId = options?.projectId ?? selectedProjectIdRef.current;
      if (!projectId) throw new Error('未选择当前项目');
      const originatingGen = selectionGenRef.current;
      return enqueueKeyed(boardQueueRef.current, projectId, async () => {
        let latest =
          latestBoardByProjectRef.current.get(projectId) ??
          (projectDetailRef.current?.project.id === projectId
            ? projectDetailRef.current.board.items
            : []);
        let expectedVersion = latestBoardVersionRef.current.get(projectId);
        // Never send an unversioned board overwrite when our local version cache was cleared (e.g. after transfer).
        if (!expectedVersion && projectDetailRef.current?.board_version) {
          const fresh = normalizeProjectDetail(await apiClient.getProject(projectId));
          latest = fresh.board.items;
          expectedVersion = fresh.board_version;
          latestBoardByProjectRef.current.set(projectId, latest);
          if (expectedVersion) {
            latestBoardVersionRef.current.set(projectId, expectedVersion);
          }
        }
        const nextItems = updater(latest);
        try {
          const saved = await apiClient.putBoard(projectId, {
            items: nextItems,
            ...(expectedVersion ? { expected_version: expectedVersion } : {}),
          });
          applyBoardResult(projectId, saved, originatingGen);
          return saved;
        } catch (err) {
          handleVersionConflict(projectId, err);
          throw err;
        }
      });
    },
    [applyBoardResult, handleVersionConflict]
  );

  const saveBoard = React.useCallback(
    async (items: BoardItem[], options?: { projectId?: string }): Promise<BoardFile> => {
      return mutateBoard(() => items, options);
    },
    [mutateBoard]
  );

  const transferBoardItem = React.useCallback(
    async (
      itemId: string,
      targetProjectId?: string,
      options?: { projectId?: string }
    ): Promise<TransferBoardItemResponse> => {
      const projectId = options?.projectId ?? selectedProjectIdRef.current;
      if (!projectId) throw new Error('未选择当前项目');
      const originatingGen = selectionGenRef.current;
      return enqueueKeyed(boardQueueRef.current, projectId, async () => {
        const res = await apiClient.transferBoardItem(
          projectId,
          itemId,
          targetProjectId ? { target_project_id: targetProjectId } : {}
        );
        const targetId = targetProjectId ?? res.source_item.cross_project?.target_project_id;
        if (targetId) {
          latestBoardByProjectRef.current.delete(targetId);
          latestBoardVersionRef.current.delete(targetId);
        }
        // Re-fetch authoritative board + board_version inside the serialized board queue so the very next
        // board mutation always runs against the latest items and version instead of dropping concurrent adds.
        try {
          const fresh = normalizeProjectDetail(await apiClient.getProject(projectId));
          latestBoardByProjectRef.current.set(projectId, fresh.board.items);
          if (fresh.board_version) {
            latestBoardVersionRef.current.set(projectId, fresh.board_version);
          } else {
            latestBoardVersionRef.current.delete(projectId);
          }
          if (selectedProjectIdRef.current === projectId && originatingGen === selectionGenRef.current) {
            setProjectDetail((prev) => {
              if (!prev || prev.project.id !== projectId) return prev;
              const next: ProjectDetailResponse = {
                ...prev,
                board: fresh.board,
                board_version: fresh.board_version ?? prev.board_version,
              };
              projectDetailRef.current = next;
              return next;
            });
          }
        } catch {
          latestBoardVersionRef.current.delete(projectId);
          const prevItems =
            latestBoardByProjectRef.current.get(projectId) ??
            (projectDetailRef.current?.project.id === projectId
              ? projectDetailRef.current.board.items
              : []);
          const patchedItems = prevItems.map((entry) =>
            entry.id === res.source_item.id ? res.source_item : entry
          );
          applyBoardResult(projectId, { items: patchedItems }, originatingGen);
        }
        return res;
      });
    },
    [applyBoardResult]
  );

  const saveProjectDoc = React.useCallback(
    async (
      path: string,
      content: string,
      options?: { projectId?: string; expectedVersion?: string }
    ): Promise<ProjectDocResponse> => {
      const projectId = options?.projectId ?? selectedProjectIdRef.current;
      if (!projectId) throw new Error('未选择当前项目');
      const isDeliverable = path.startsWith('deliverables/');
      if (isDeliverable) {
        bumpDeliverableVersion(projectId, path);
      }
      try {
        const saved = await apiClient.putProjectDoc(projectId, {
          path,
          content,
          ...(options?.expectedVersion ? { expected_version: options.expectedVersion } : {}),
        });
        if (isDeliverable) {
          bumpDeliverableVersion(projectId, path);
        }
        if (selectedProjectIdRef.current === projectId) {
          if (path === 'AGENT.md') {
            setProjectDetail((prev) => {
              if (!prev || prev.project.id !== projectId) return prev;
              const next: ProjectDetailResponse = {
                ...prev,
                agent_md: saved.content,
                agent_md_version: saved.version,
              };
              projectDetailRef.current = next;
              return next;
            });
            markAuditsStaleLocally(
              projectId,
              () => true,
              '项目记忆 AGENT.md 已更新，旧签章已失效，正在同步最新审校状态'
            );
          } else if (isDeliverable) {
            setProjectDetail((prev) => {
              if (!prev || prev.project.id !== projectId) return prev;
              const nextRecords = { ...prev.audits.records };
              if (saved.latest_audit) {
                nextRecords[path] = saved.latest_audit;
              } else {
                delete nextRecords[path];
              }
              const next = { ...prev, audits: { records: nextRecords } };
              projectDetailRef.current = next;
              return next;
            });
          }
          await loadProjectDetail(projectId, { silent: true });
        }
        return saved;
      } catch (err) {
        handleVersionConflict(projectId, err);
        throw err;
      }
    },
    [bumpDeliverableVersion, handleVersionConflict, loadProjectDetail]
  );

  const deleteProjectDoc = React.useCallback(
    async (
      path: string,
      options?: { projectId?: string }
    ): Promise<DeleteProjectDocResponse> => {
      const projectId = options?.projectId ?? selectedProjectIdRef.current;
      if (!projectId) throw new Error('未选择当前项目');
      const isDeliverable = path.startsWith('deliverables/');
      if (isDeliverable) {
        bumpDeliverableVersion(projectId, path);
      }
      const res = await apiClient.deleteProjectDoc(projectId, path);
      if (isDeliverable) {
        bumpDeliverableVersion(projectId, path);
      }
      if (selectedProjectIdRef.current === projectId) {
        await loadProjectDetail(projectId, { silent: true });
      }
      return res;
    },
    [bumpDeliverableVersion, loadProjectDetail]
  );

  const reviewDeliverable = React.useCallback(
    async (
      path: string,
      options?: { projectId?: string }
    ): Promise<ReviewDeliverableResponse & { stale?: boolean }> => {
      const projectId = options?.projectId ?? selectedProjectIdRef.current;
      if (!projectId) throw new Error('未选择当前项目');
      const key = `${projectId}::${path}`;
      const originatingGen = selectionGenRef.current;
      const startHardReset = workspaceHardResetVersionRef.current;
      const reviewSeq = bumpDeliverableVersion(projectId, path);
      const res = await apiClient.reviewDeliverable(projectId, { path });
      if (
        workspaceHardResetVersionRef.current !== startHardReset ||
        deliverableVersionRef.current.get(key) !== reviewSeq
      ) {
        return { ...res, stale: true };
      }
      if (selectedProjectIdRef.current !== projectId) {
        return res;
      }
      const abortedSilent =
        originatingGen === selectionGenRef.current
          ? invalidateInFlightDetailFetch(projectId, { silentOnly: true })
          : false;
      setProjectDetail((prev) => {
        if (!prev || prev.project.id !== projectId) return prev;
        const next = {
          ...prev,
          audits: {
            records: {
              ...prev.audits.records,
              [path]: res.audit,
            },
          },
        };
        projectDetailRef.current = next;
        return next;
      });
      if (abortedSilent) {
        scheduleSilentRefresh(false);
      }
      return res;
    },
    [bumpDeliverableVersion, invalidateInFlightDetailFetch, scheduleSilentRefresh]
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

  const activeProjectDetail =
    projectDetail && projectDetail.project.id === selectedProjectId ? projectDetail : null;
  const activeDiffGenKey = getAiChangeGenerationKey(activeProjectDetail);
  const aiChanges = React.useMemo(
    () =>
      buildAiChangeSummary(
        activeProjectDetail,
        activeDiffGenKey ? liveExtraChangesByGen[activeDiffGenKey] ?? [] : [],
        activeDiffGenKey ? seenAiChangesByGen[activeDiffGenKey] ?? [] : []
      ),
    [activeProjectDetail, activeDiffGenKey, liveExtraChangesByGen, seenAiChangesByGen]
  );

  const aiChangesRef = React.useRef<AiChangeSummary>(aiChanges);
  aiChangesRef.current = aiChanges;

  const markAiChangeSeen = React.useCallback((key: string) => {
    const genKey = aiChangesRef.current.generationKey;
    if (!genKey || !aiChangesRef.current.unseenByKey.has(key)) return;
    setSeenAiChangesByGen((prev) => {
      const existing = prev[genKey] ?? [];
      if (existing.includes(key)) return prev;
      return {
        ...prev,
        [genKey]: [...existing, key],
      };
    });
  }, []);

  const markAllAiChangesSeen = React.useCallback(() => {
    const current = aiChangesRef.current;
    if (!current.generationKey || current.unseenCount === 0) return;
    const allKeys = Array.from(current.allByKey.keys());
    setSeenAiChangesByGen((prev) => ({
      ...prev,
      [current.generationKey!]: allKeys,
    }));
  }, []);

  const setSidePeekDirty = React.useCallback((dirty: boolean) => {
    sidePeekDirtyRef.current = dirty;
  }, []);

  const openSidePeek = React.useCallback(
    (target: SidePeekTarget) => {
      const current = sidePeekRef.current;
      const sameTarget =
        current !== null &&
        current.kind === target.kind &&
        ((current.kind === 'deliverable' &&
          target.kind === 'deliverable' &&
          current.path === target.path) ||
          (current.kind === 'board_item' &&
            target.kind === 'board_item' &&
            current.itemId === target.itemId) ||
          (current.kind === 'evidence' &&
            target.kind === 'evidence' &&
            current.sourcePath === target.sourcePath) ||
          current.kind === 'company_manual' ||
          current.kind === 'agent_md');
      if (sidePeekDirtyRef.current && !sameTarget) {
        pushToast({
          tone: 'warning',
          title: '当前抽屉有未保存的修改',
          description: '请先保存或取消当前编辑后再打开其他内容。',
        });
        return;
      }
      setSidePeek(target);
      setSidePeekSeq((s) => s + 1);
      if (target.kind === 'board_item') {
        markAiChangeSeen(aiBoardKey(target.itemId));
      } else if (target.kind === 'deliverable') {
        markAiChangeSeen(aiDeliverableKey(target.path));
      } else if (target.kind === 'evidence') {
        markAiChangeSeen(aiSourceKey(target.sourcePath));
      } else if (target.kind === 'agent_md') {
        markAiChangeSeen(AI_AGENT_MD_KEY);
      }
    },
    [markAiChangeSeen, pushToast]
  );

  const navigateToPerson = React.useCallback((personId: string) => {
    setSidePeek(null);
    setActiveView('people');
    setFocusedPersonId(personId);
    setFocusedPersonSeq((s) => s + 1);
  }, []);

  const prefillCopilotPrompt = React.useCallback(
    (prompt: string, options?: { projectId?: string }) => {
      const targetProjectId = options?.projectId ?? selectedProjectIdRef.current ?? '';
      if (!targetProjectId) return;
      copilotPrefillSeqRef.current += 1;
      const nextSeq = copilotPrefillSeqRef.current;
      setRightPanelOpen(true);
      setCopilotDraftPrefill({
        projectId: targetProjectId,
        text: prompt,
        seq: nextSeq,
      });
    },
    []
  );

  const consumeCopilotDraftPrefill = React.useCallback((seq: number) => {
    setCopilotDraftPrefill((prev) => (prev && prev.seq === seq ? null : prev));
  }, []);

  const attachCopilotContext = React.useCallback(
    (item: CopilotContextItem, options?: { openPanel?: boolean }) => {
      if (options?.openPanel !== false) {
        setRightPanelOpen(true);
      }
      setCopilotContexts((prev) => {
        const filtered = prev.filter(
          (entry) => !(entry.projectId === item.projectId && entry.key === item.key)
        );
        return [...filtered, item];
      });
      setCopilotFocusSeq((s) => s + 1);
    },
    []
  );

  const removeCopilotContext = React.useCallback((key: string) => {
    setCopilotContexts((prev) => prev.filter((entry) => entry.key !== key));
  }, []);

  const clearCopilotContexts = React.useCallback((projectId?: string) => {
    setCopilotContexts((prev) => {
      if (!projectId) return prev.length === 0 ? prev : [];
      const next = prev.filter((entry) => entry.projectId !== projectId);
      return next.length === prev.length ? prev : next;
    });
  }, []);

  const closeSidePeek = React.useCallback(() => {
    setSidePeek(null);
  }, []);

  const forceCloseSidePeek = React.useCallback(() => {
    sidePeekDirtyRef.current = false;
    setSidePeek(null);
  }, []);

  const closeSidePeekIf = React.useCallback(
    (projectId: string, matcher: (current: SidePeekTarget) => boolean) => {
      if (selectedProjectIdRef.current !== projectId) return;
      setSidePeek((prev) => (prev && matcher(prev) ? null : prev));
    },
    []
  );

  const coreValue = React.useMemo<WorkbenchCoreContextValue>(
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
      workspaceHardResetVersion,
      explicitResetVersion,
      refreshProjects,
      refreshCurrentProject,
      createProject,
      resetWorkspace,

      activeView,
      setActiveView,
      focusedPersonId,
      focusedPersonSeq,
      navigateToPerson,
      copilotDraftPrefill,
      prefillCopilotPrompt,
      consumeCopilotDraftPrefill,
      copilotContexts,
      copilotFocusSeq,
      attachCopilotContext,
      removeCopilotContext,
      clearCopilotContexts,
      activeDragBoardItemId,
      setActiveDragBoardItemId,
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
      forceCloseSidePeek,
      setSidePeekDirty,
      closeSidePeekIf,
      notifyCompanyManualUpdated,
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
      setSessionModel,
      submitPrompt,
      abortRun,

      patchProject,
      mutateProject,
      decideCardUpdate,
      savePeople,
      mutatePeople,
      saveBoard,
      mutateBoard,
      transferBoardItem,
      saveProjectDoc,
      deleteProjectDoc,
      reviewDeliverable,

      toasts,
      pushToast,
      dismissToast,

      aiChanges,
      markAiChangeSeen,
      markAllAiChangesSeen,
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
      workspaceHardResetVersion,
      explicitResetVersion,
      refreshProjects,
      refreshCurrentProject,
      createProject,
      resetWorkspace,
      activeView,
      focusedPersonId,
      focusedPersonSeq,
      navigateToPerson,
      copilotDraftPrefill,
      prefillCopilotPrompt,
      consumeCopilotDraftPrefill,
      copilotContexts,
      copilotFocusSeq,
      attachCopilotContext,
      removeCopilotContext,
      clearCopilotContexts,
      activeDragBoardItemId,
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
      forceCloseSidePeek,
      setSidePeekDirty,
      closeSidePeekIf,
      notifyCompanyManualUpdated,
      createProjectModalOpen,
      addSourceModalOpen,
      resetDialogOpen,
      models,
      defaultModel,
      firewallModel,
      modelsLoading,
      modelsError,
      setSessionModel,
      submitPrompt,
      abortRun,
      patchProject,
      mutateProject,
      decideCardUpdate,
      savePeople,
      mutatePeople,
      saveBoard,
      mutateBoard,
      transferBoardItem,
      saveProjectDoc,
      deleteProjectDoc,
      reviewDeliverable,
      toasts,
      pushToast,
      dismissToast,
      aiChanges,
      markAiChangeSeen,
      markAllAiChangesSeen,
    ]
  );

  const liveValue = React.useMemo<CopilotLiveContextValue>(
    () => ({
      sseStatus,
      streamingDrafts,
      mergedSessionActions,
    }),
    [sseStatus, streamingDrafts, mergedSessionActions]
  );

  return (
    <WorkbenchCoreContext.Provider value={coreValue}>
      <CopilotLiveContext.Provider value={liveValue}>
        {children}
      </CopilotLiveContext.Provider>
    </WorkbenchCoreContext.Provider>
  );
}

/** Core workbench state excluding high-frequency SSE token streams so views do not re-render while Copilot streams. */
export function useWorkbenchCore(): WorkbenchCoreContextValue {
  const ctx = React.useContext(WorkbenchCoreContext);
  if (!ctx) {
    throw new Error('useWorkbenchCore must be used inside <WorkbenchProvider>');
  }
  return ctx;
}

/** High-frequency Copilot live SSE stream state. */
export function useCopilotLive(): CopilotLiveContextValue {
  const ctx = React.useContext(CopilotLiveContext);
  if (!ctx) {
    throw new Error('useCopilotLive must be used inside <WorkbenchProvider>');
  }
  return ctx;
}

export function useWorkbench(): WorkbenchContextValue {
  const core = useWorkbenchCore();
  const live = useCopilotLive();
  return React.useMemo(() => ({ ...core, ...live }), [core, live]);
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
