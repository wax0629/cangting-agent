import type {
  AbortRunResponse,
  ApiErrorCode,
  BoardFile,
  CardUpdateDecisionRequest,
  CompanyManualResponse,
  CreateProjectInput,
  DeleteProjectDocResponse,
  ErrorResponse,
  HealthResponse,
  ModelsResponse,
  PatchProjectRequest,
  PeopleFile,
  ProjectDetailResponse,
  ProjectDocResponse,
  ProjectListResponse,
  ProjectResponse,
  PromptSubmissionResponse,
  PutBoardRequest,
  PutCompanyManualRequest,
  PutPeopleRequest,
  PutProjectDocRequest,
  ResetWorkspaceResponse,
  ReviewDeliverableRequest,
  ReviewDeliverableResponse,
  SetSessionModelRequest,
  SetSessionModelResponse,
  SubmitPromptRequest,
  TransferBoardItemRequest,
  TransferBoardItemResponse,
} from './types';

/** Structured error thrown when a Cangting API endpoint responds with a non-2xx status. */
export class ApiError extends Error {
  readonly status: number;
  readonly code: ApiErrorCode | (string & {});

  constructor(status: number, code: ApiErrorCode | (string & {}), message: string) {
    super(message);
    this.name = 'ApiError';
    this.status = status;
    this.code = code;
  }
}

export function isApiError(error: unknown): error is ApiError {
  return error instanceof ApiError;
}

export interface RequestOptions {
  signal?: AbortSignal;
}

async function requestJSON<T>(
  url: string,
  init: RequestInit = {}
): Promise<T> {
  const headers = new Headers(init.headers);
  if (init.body !== undefined && !headers.has('Content-Type')) {
    headers.set('Content-Type', 'application/json');
  }
  headers.set('Accept', 'application/json');

  const response = await fetch(url, { ...init, headers });
  const text = await response.text();

  let parsed: unknown = null;
  let parseFailed = false;
  if (text.trim().length > 0) {
    try {
      parsed = JSON.parse(text);
    } catch {
      parsed = null;
      parseFailed = true;
    }
  }

  if (!response.ok) {
    const errBody = parsed as Partial<ErrorResponse> | null;
    const code = errBody?.error?.code ?? 'internal_error';
    const message =
      errBody?.error?.message ??
      (text.trim() || `请求失败（HTTP ${response.status}）`);
    throw new ApiError(response.status, code, message);
  }

  if (parseFailed) {
    throw new ApiError(
      response.status,
      'internal_error',
      '服务端返回了非法的 JSON 响应'
    );
  }

  return parsed as T;
}

function encodeSegment(segment: string): string {
  return encodeURIComponent(segment);
}

/** Typed client covering all Slice M4 HTTP REST endpoints. */
export const apiClient = {
  getHealth(options?: RequestOptions): Promise<HealthResponse> {
    return requestJSON<HealthResponse>('/healthz', {
      method: 'GET',
      signal: options?.signal,
    });
  },

  getCompanyManual(options?: RequestOptions): Promise<CompanyManualResponse> {
    return requestJSON<CompanyManualResponse>('/api/company/manual', {
      method: 'GET',
      signal: options?.signal,
    });
  },

  putCompanyManual(
    req: PutCompanyManualRequest,
    options?: RequestOptions
  ): Promise<CompanyManualResponse> {
    return requestJSON<CompanyManualResponse>('/api/company/manual', {
      method: 'PUT',
      body: JSON.stringify(req),
      signal: options?.signal,
    });
  },

  listProjects(options?: RequestOptions): Promise<ProjectListResponse> {
    return requestJSON<ProjectListResponse>('/api/projects', {
      method: 'GET',
      signal: options?.signal,
    });
  },

  createProject(
    input: CreateProjectInput,
    options?: RequestOptions
  ): Promise<ProjectResponse> {
    return requestJSON<ProjectResponse>('/api/projects', {
      method: 'POST',
      body: JSON.stringify(input),
      signal: options?.signal,
    });
  },

  getProject(
    projectId: string,
    options?: RequestOptions
  ): Promise<ProjectDetailResponse> {
    return requestJSON<ProjectDetailResponse>(
      `/api/projects/${encodeSegment(projectId)}`,
      {
        method: 'GET',
        signal: options?.signal,
      }
    );
  },

  patchProject(
    projectId: string,
    patch: PatchProjectRequest,
    options?: RequestOptions
  ): Promise<ProjectResponse> {
    return requestJSON<ProjectResponse>(
      `/api/projects/${encodeSegment(projectId)}`,
      {
        method: 'PATCH',
        body: JSON.stringify(patch),
        signal: options?.signal,
      }
    );
  },

  decideCardUpdate(
    projectId: string,
    updateId: string,
    req: CardUpdateDecisionRequest,
    options?: RequestOptions
  ): Promise<ProjectResponse> {
    return requestJSON<ProjectResponse>(
      `/api/projects/${encodeSegment(projectId)}/card-updates/${encodeSegment(updateId)}/decision`,
      {
        method: 'POST',
        body: JSON.stringify(req),
        signal: options?.signal,
      }
    );
  },

  putPeople(
    projectId: string,
    req: PutPeopleRequest,
    options?: RequestOptions
  ): Promise<PeopleFile> {
    return requestJSON<PeopleFile>(
      `/api/projects/${encodeSegment(projectId)}/people`,
      {
        method: 'PUT',
        body: JSON.stringify(req),
        signal: options?.signal,
      }
    );
  },

  putBoard(
    projectId: string,
    req: PutBoardRequest,
    options?: RequestOptions
  ): Promise<BoardFile> {
    return requestJSON<BoardFile>(
      `/api/projects/${encodeSegment(projectId)}/board`,
      {
        method: 'PUT',
        body: JSON.stringify(req),
        signal: options?.signal,
      }
    );
  },

  transferBoardItem(
    projectId: string,
    itemId: string,
    req: TransferBoardItemRequest = {},
    options?: RequestOptions
  ): Promise<TransferBoardItemResponse> {
    return requestJSON<TransferBoardItemResponse>(
      `/api/projects/${encodeSegment(projectId)}/board/${encodeSegment(itemId)}/transfer`,
      {
        method: 'POST',
        body: JSON.stringify(req),
        signal: options?.signal,
      }
    );
  },

  getProjectDoc(
    projectId: string,
    relPath: string,
    options?: RequestOptions
  ): Promise<ProjectDocResponse> {
    const query = new URLSearchParams({ path: relPath }).toString();
    return requestJSON<ProjectDocResponse>(
      `/api/projects/${encodeSegment(projectId)}/docs?${query}`,
      {
        method: 'GET',
        signal: options?.signal,
      }
    );
  },

  putProjectDoc(
    projectId: string,
    req: PutProjectDocRequest,
    options?: RequestOptions
  ): Promise<ProjectDocResponse> {
    return requestJSON<ProjectDocResponse>(
      `/api/projects/${encodeSegment(projectId)}/docs`,
      {
        method: 'PUT',
        body: JSON.stringify(req),
        signal: options?.signal,
      }
    );
  },

  deleteProjectDoc(
    projectId: string,
    relPath: string,
    options?: RequestOptions
  ): Promise<DeleteProjectDocResponse> {
    const query = new URLSearchParams({ path: relPath }).toString();
    return requestJSON<DeleteProjectDocResponse>(
      `/api/projects/${encodeSegment(projectId)}/docs?${query}`,
      {
        method: 'DELETE',
        signal: options?.signal,
      }
    );
  },

  reviewDeliverable(
    projectId: string,
    req: ReviewDeliverableRequest,
    options?: RequestOptions
  ): Promise<ReviewDeliverableResponse> {
    return requestJSON<ReviewDeliverableResponse>(
      `/api/projects/${encodeSegment(projectId)}/deliverables/review`,
      {
        method: 'POST',
        body: JSON.stringify(req),
        signal: options?.signal,
      }
    );
  },

  listModels(options?: RequestOptions): Promise<ModelsResponse> {
    return requestJSON<ModelsResponse>('/api/models', {
      method: 'GET',
      signal: options?.signal,
    });
  },

  setSessionModel(
    projectId: string,
    req: SetSessionModelRequest,
    options?: RequestOptions
  ): Promise<SetSessionModelResponse> {
    return requestJSON<SetSessionModelResponse>(
      `/api/projects/${encodeSegment(projectId)}/session/model`,
      {
        method: 'PUT',
        body: JSON.stringify(req),
        signal: options?.signal,
      }
    );
  },

  submitPrompt(
    projectId: string,
    req: SubmitPromptRequest,
    options?: RequestOptions
  ): Promise<PromptSubmissionResponse> {
    return requestJSON<PromptSubmissionResponse>(
      `/api/projects/${encodeSegment(projectId)}/runs`,
      {
        method: 'POST',
        body: JSON.stringify(req),
        signal: options?.signal,
      }
    );
  },

  abortRun(
    projectId: string,
    options?: RequestOptions
  ): Promise<AbortRunResponse> {
    return requestJSON<AbortRunResponse>(
      `/api/projects/${encodeSegment(projectId)}/runs/abort`,
      {
        method: 'POST',
        signal: options?.signal,
      }
    );
  },

  resetWorkspace(options?: RequestOptions): Promise<ResetWorkspaceResponse> {
    return requestJSON<ResetWorkspaceResponse>('/api/reset', {
      method: 'POST',
      signal: options?.signal,
    });
  },
};
