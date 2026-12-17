import type {
  ErrorDetail,
  ProjectSessionsParams,
  ProjectSessionsResponse,
  ProjectsResponse,
  ReloadResult,
  SessionDetailResponse,
} from './types';

export class ApiError extends Error {
  readonly status: number;
  readonly detail: string;

  constructor(status: number, detail: string) {
    super(detail);
    this.name = 'ApiError';
    this.status = status;
    this.detail = detail;
  }
}

async function parseErrorMessage(response: Response): Promise<string> {
  const fallback = `HTTP ${response.status} ${response.statusText || 'Error'}`.trim();
  const contentType = response.headers.get('content-type') ?? '';
  if (contentType.includes('application/json')) {
    try {
      const payload = (await response.json()) as Partial<ErrorDetail>;
      if (typeof payload.error === 'string' && payload.error.trim().length > 0) {
        return payload.error;
      }
    } catch {
      return fallback;
    }
  }
  try {
    const text = (await response.text()).trim();
    return text.length > 0 ? text : fallback;
  } catch {
    return fallback;
  }
}

async function requestJson<T>(url: string, init?: RequestInit): Promise<T> {
  const response = await fetch(url, {
    ...init,
    headers: {
      Accept: 'application/json',
      ...(init?.headers ?? {}),
    },
  });
  if (!response.ok) {
    const detail = await parseErrorMessage(response);
    throw new ApiError(response.status, detail);
  }
  return (await response.json()) as T;
}

export function buildProjectSessionsUrl(
  projectKey: string,
  params?: ProjectSessionsParams,
): string {
  const base = `/api/v1/projects/${encodeURIComponent(projectKey)}/sessions`;
  if (!params) {
    return base;
  }
  const search = new URLSearchParams();
  if (params.status) {
    search.set('status', params.status);
  }
  if (params.role && params.role.length > 0) {
    search.set('role', params.role);
  }
  if (params.q && params.q.length > 0) {
    search.set('q', params.q);
  }
  if (typeof params.limit === 'number') {
    search.set('limit', String(params.limit));
  }
  if (typeof params.offset === 'number') {
    search.set('offset', String(params.offset));
  }
  const query = search.toString();
  return query.length > 0 ? `${base}?${query}` : base;
}

export function buildWebStreamUrl(sessionId?: string | null, afterSeq?: number): string {
  const base = '/api/v1/web/stream';
  if (!sessionId) {
    return base;
  }
  const search = new URLSearchParams();
  search.set('session', sessionId);
  if (typeof afterSeq === 'number' && Number.isFinite(afterSeq) && afterSeq >= 0) {
    search.set('after_seq', String(Math.floor(afterSeq)));
  }
  return `${base}?${search.toString()}`;
}

export function fetchProjects(signal?: AbortSignal): Promise<ProjectsResponse> {
  return requestJson<ProjectsResponse>('/api/v1/projects', { signal });
}

export function fetchProjectSessions(
  projectKey: string,
  params?: ProjectSessionsParams,
  signal?: AbortSignal,
): Promise<ProjectSessionsResponse> {
  return requestJson<ProjectSessionsResponse>(buildProjectSessionsUrl(projectKey, params), {
    signal,
  });
}

export function fetchSessionDetail(
  sessionId: string,
  signal?: AbortSignal,
): Promise<SessionDetailResponse> {
  return requestJson<SessionDetailResponse>(`/api/v1/sessions/${encodeURIComponent(sessionId)}`, {
    signal,
  });
}

export function postReload(): Promise<ReloadResult> {
  return requestJson<ReloadResult>('/api/v1/reload', {
    method: 'POST',
  });
}
