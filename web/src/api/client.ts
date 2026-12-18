import type {
  ErrorDetail,
  ProjectSessionsParams,
  ProjectSessionsResponse,
  ProjectsResponse,
  ReloadResult,
  SessionDetailResponse,
  WebFileErrorCode,
  WebFileErrorDetail,
  WebFileResponse,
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

type ParsedError = ErrorDetail & Partial<WebFileErrorDetail>;

function parseErrorDetail(response: Response, body: string): ParsedError {
  const fallback = `HTTP ${response.status} ${response.statusText || 'Error'}`.trim();
  const contentType = response.headers.get('content-type') ?? '';
  if (!contentType.includes('application/json')) return { error: body.trim() || fallback };
  try {
    const payload = JSON.parse(body) as Partial<WebFileErrorDetail>;
    if (typeof payload.error === 'string' && payload.error.trim().length > 0) {
      return { ...payload, error: payload.error };
    }
  } catch {
    // A malformed error body still carries a usable HTTP status.
  }
  return { error: fallback };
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
    const detail = parseErrorDetail(response, await response.text().catch(() => ''));
    throw new ApiError(response.status, detail.error);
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

export class WebFileApiError extends ApiError {
  readonly code?: WebFileErrorCode;
  readonly path?: string;
  readonly sessionId?: string;

  // A zero status means the daemon could not be reached.
  constructor(status: number, detail: ParsedError) {
    super(status, detail.error);
    this.name = 'WebFileApiError';
    this.code = detail.code;
    this.path = detail.path;
    this.sessionId = detail.session_id;
  }
}

export function fetchAvailableFiles(tokens: string[], signal: AbortSignal) {
  const params = new URLSearchParams();
  for (const token of tokens) params.append('token', token);
  return requestJson<string[]>(`/api/v1/web/file-availability?${params}`, {
    signal,
    cache: 'no-store',
  });
}

function fileUrl(token: string) {
  return `/api/v1/web/files/${encodeURIComponent(token)}`;
}

export function buildFileContentUrl(token: string, download: boolean): string {
  return `${fileUrl(token)}/content${download ? '?download=true' : ''}`;
}

export function buildFileViewerRoute(token: string, lineStart?: number, lineEnd?: number): string {
  const hash = lineStart ? `#L${lineStart}${lineEnd ? `-L${lineEnd}` : ''}` : '';
  return `/files/${encodeURIComponent(token)}${hash}`;
}

export async function fetchWebFile(token: string, signal?: AbortSignal): Promise<WebFileResponse> {
  let response: Response;
  let body: string;
  try {
    response = await fetch(fileUrl(token), { signal, headers: { Accept: 'application/json' } });
    body = await response.text();
  } catch (error) {
    if (signal?.aborted) throw error;
    throw new WebFileApiError(0, { error: error instanceof Error ? error.message : String(error) });
  }
  if (!response.ok) throw new WebFileApiError(response.status, parseErrorDetail(response, body));
  return JSON.parse(body) as WebFileResponse;
}

export function postReload(): Promise<ReloadResult> {
  return requestJson<ReloadResult>('/api/v1/reload', {
    method: 'POST',
  });
}
