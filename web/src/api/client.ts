import type {
  ActiveWorkConflict,
  ArchiveRequest,
  Changes,
  CreateWorktreeRequest,
  Diff,
  DirectoryListing,
  ErrorDetail,
  ExternalWorktrees,
  GitFetchError,
  Intent,
  LaunchOptions,
  Mentions,
  PauseQueueBody,
  Project,
  ProjectDeleteScope,
  ProjectDetail,
  ProjectGitRefs,
  ProjectInspection,
  ProjectRestoreRequest,
  ProjectSummary,
  ProjectWorktrees,
  Receipt,
  ReloadResult,
  Resolution,
  ReviewError,
  SessionDetailResponse,
  StopScope,
  TaskDeleteResult,
  TaskFilters,
  TaskLifecycleResult,
  TaskOutcomes,
  TaskPage,
  TaskSnapshot,
  WebFileErrorCode,
  WebFileErrorDetail,
  WebFileResponse,
  Workspace,
  WorkspaceError,
  Worktree,
  WorktreeChoice,
  WorktreeForgetResult,
  WorktreeOperation,
  WorktreeRemoveOptions,
  WorktreeRemoveResult,
} from './types';

export class ApiError extends Error {
  readonly status: number;
  readonly detail: string;

  constructor(
    status: number,
    detail: string,
    readonly field?: string,
    readonly scope?: StopScope,
    readonly review?: ReviewError,
    /** Live counts present only on a structured lifecycle conflict. */
    readonly activeWork?: ActiveWorkConflict,
  ) {
    super(detail);
    this.name = 'ApiError';
    this.status = status;
    this.detail = detail;
  }
}

// Error envelopes returned by the Operator API.
type ParsedError = ErrorDetail &
  Partial<ActiveWorkConflict> &
  Partial<WorkspaceError> &
  Partial<Omit<WebFileErrorDetail, 'code'>> & {
    code?: string;
    cached_refs?: ProjectGitRefs;
    field?: string;
    recovery?: string;
    scope?: StopScope;
  };

function parseErrorDetail(response: Response, body: string): ParsedError {
  const fallback = `HTTP ${response.status} ${response.statusText || 'Error'}`.trim();
  const contentType = response.headers.get('content-type') ?? '';
  if (!contentType.includes('application/json')) return { error: body.trim() || fallback };
  try {
    const payload = JSON.parse(body) as Partial<ParsedError>;
    if (typeof payload.error === 'string' && payload.error.trim().length > 0) {
      return { ...payload, error: payload.error };
    }
  } catch {
    // A malformed error body still carries a usable HTTP status.
  }
  return { error: fallback };
}

// Formats the API diagnostic and any actionable recovery as separate sentences.
function formatApiErrorMessage(error: string, recovery?: string): string {
  const diagnostic = error.trim();
  const guidance = recovery?.trim() ?? '';
  if (!diagnostic || !guidance) return diagnostic || guidance;
  const separator = /[.!?]$/.test(diagnostic) ? ' ' : '. ';
  return `${diagnostic}${separator}${guidance}`;
}

/** Selects error envelopes by the contract of the requested route. */
type ErrorContract = 'workspace' | 'workspaceConflict' | 'review';

/** Reads the response and preserves failures before decoding a success body. */
async function requestResponse(url: string, init?: RequestInit, contract?: ErrorContract) {
  const response = await fetch(url, {
    ...init,
    headers: {
      Accept: 'application/json',
      ...(init?.headers ?? {}),
    },
  });
  if (!response.ok) {
    const detail = parseErrorDetail(response, await response.text().catch(() => ''));
    if (typeof detail.code === 'string') {
      if (
        contract === 'workspace' &&
        response.status === 502 &&
        detail.code === 'git_fetch_failed' &&
        detail.cached_refs
      ) {
        throw new GitFetchApiError(response.status, {
          ...detail,
          code: detail.code,
          cached_refs: detail.cached_refs,
        });
      }
      if (
        contract === 'workspace' ||
        (contract === 'workspaceConflict' && response.status === 409)
      ) {
        throw new WorkspaceApiError(response.status, { ...detail, code: detail.code });
      }
    }
    throw new ApiError(
      response.status,
      formatApiErrorMessage(detail.error, detail.recovery),
      detail.field,
      detail.scope,
      contract === 'review' && detail.code ? (detail as ReviewError) : undefined,
      response.status === 409 &&
        typeof detail.running_chats === 'number' &&
        typeof detail.active_subagents === 'number' &&
        typeof detail.external_active_sessions === 'number'
        ? {
            error: detail.error,
            running_chats: detail.running_chats,
            active_subagents: detail.active_subagents,
            external_active_sessions: detail.external_active_sessions,
          }
        : undefined,
    );
  }
  return response;
}

/** Requests a typed JSON success response. */
async function requestJson<T>(
  url: string,
  init?: RequestInit,
  contract?: ErrorContract,
): Promise<T> {
  const response = await requestResponse(url, init, contract);
  return (await response.json()) as T;
}

/** Requests JSON from routes with a workspace failure contract. */
function requestWorkspace<T>(url: string, init?: RequestInit) {
  return requestJson<T>(url, { cache: 'no-store', ...init }, 'workspace');
}

/** Operator Workbench API base. */
const webUrl = '/api/v1/web';
const tasksUrl = `${webUrl}/tasks`;

export function listDirectories(
  path: string | undefined,
  showHidden: boolean,
  signal: AbortSignal,
  checkProjects?: boolean,
) {
  const query = new URLSearchParams();
  if (path) query.set('path', path);
  if (showHidden) query.set('show_hidden', 'true');
  if (checkProjects !== undefined) query.set('check_projects', String(checkProjects));
  return requestJson<DirectoryListing>(`/api/v1/web/directories${query.size ? `?${query}` : ''}`, {
    signal,
    cache: 'no-store',
  });
}

export function launchOptions(signal: AbortSignal) {
  return requestJson<LaunchOptions>('/api/v1/web/launch-options', { signal });
}

function jsonBody(value: unknown, method = 'POST') {
  return { method, headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(value) };
}

export function resolveWorkspace(workspace: Workspace, signal: AbortSignal) {
  return requestJson<Resolution>(
    '/api/v1/web/workspace-resolution',
    {
      ...jsonBody(workspace),
      signal,
    },
    'workspaceConflict',
  );
}

export function messageBody(metadata: unknown, images: readonly Blob[] = []) {
  const body = new FormData();
  body.append('metadata', JSON.stringify(metadata));
  for (const image of images) body.append('images', image);
  return body;
}

export function imageUrl(task: string, part: string) {
  return `${tasksUrl}/${encodeURIComponent(task)}/images/${encodeURIComponent(part)}`;
}

function reviewRead<T>(
  task: string,
  resource: string,
  params: Record<string, string>,
  signal: AbortSignal,
) {
  const search = new URLSearchParams(params).toString();
  return requestJson<T>(
    `${tasksUrl}/${encodeURIComponent(task)}/${resource}${search ? `?${search}` : ''}`,
    { signal, cache: 'no-store' },
    'review',
  );
}

export function fetchMentions(task: string, q: string, signal: AbortSignal) {
  return reviewRead<Mentions>(task, 'mentions', { q }, signal);
}

export function fetchChanges(task: string, session: string | undefined, signal: AbortSignal) {
  return reviewRead<Changes>(task, 'changes', session ? { session_id: session } : {}, signal);
}

export function fetchDiff(
  task: string,
  session: string | undefined,
  root: string,
  path: string,
  signal: AbortSignal,
) {
  return reviewRead<Diff>(
    task,
    'diff',
    { root, path, ...(session ? { session_id: session } : {}) },
    signal,
  );
}

export function fetchStopScope(id: string, session: string | undefined, signal: AbortSignal) {
  const query = session ? `?${new URLSearchParams({ session_id: session })}` : '';
  return requestJson<StopScope>(`${tasksUrl}/${encodeURIComponent(id)}/stop-scope${query}`, {
    signal,
    cache: 'no-store',
  });
}

export function pauseQueue(taskId: string, body: PauseQueueBody) {
  return requestJson<Receipt>(`${tasksUrl}/${encodeURIComponent(taskId)}/queue/pause`, {
    ...jsonBody(body),
    signal: AbortSignal.timeout(15000),
  });
}

// Dispatch a journaled request without changing its idempotency key.
export function submit(intent: Intent, operation_id: string) {
  if (intent.kind === 'pause')
    return pauseQueue(intent.task, {
      edit_owner: operation_id,
      item_id: intent.item.id,
      revision: intent.item.revision,
      operation_id,
    });
  const task = intent.kind === 'create' ? '' : `/${encodeURIComponent(intent.task)}`;
  const url = tasksUrl + task;
  const metadata = { ...intent.body, operation_id };
  if ('images' in intent) {
    const action =
      intent.kind === 'edit'
        ? `/queue/${intent.item}`
        : intent.kind === 'queue'
          ? '/queue'
          : '/messages';
    return requestJson<Receipt>(url + action, {
      method: intent.kind === 'edit' ? 'PATCH' : 'POST',
      body: messageBody(metadata, intent.images),
      signal: AbortSignal.timeout(65000),
    });
  }
  const signal = AbortSignal.timeout(15000);
  if (intent.kind === 'stop')
    return requestJson<Receipt>('/api/v1/web/stops', {
      ...jsonBody({ ...metadata, task_id: intent.task }),
      signal,
    });
  if (intent.kind === 'withdraw') {
    const query = new URLSearchParams({ operation_id, revision: String(intent.body.revision) });
    return requestJson<Receipt>(`${url}/queue/${intent.item}?${query}`, {
      method: 'DELETE',
      signal,
    });
  }
  const action = {
    create: '',
    rename: '',
    open: '/open',
    cancel_edit: '/queue/cancel-edit',
    resume: '/queue/resume',
    settings: '/settings',
    workflow: '/workflow',
  }[intent.kind];
  return requestJson<Receipt>(
    url + action,
    {
      ...jsonBody(
        metadata,
        intent.kind === 'rename' || intent.kind === 'settings' ? 'PATCH' : 'POST',
      ),
      signal,
    },
    'workspaceConflict',
  );
}

export function fetchReceipt(operationId: string, signal: AbortSignal) {
  return requestJson<Receipt>(`/api/v1/web/operations/${encodeURIComponent(operationId)}`, {
    signal,
  });
}

export function fetchTasks(filters: TaskFilters, signal: AbortSignal) {
  const search = new URLSearchParams();
  for (const [key, value] of Object.entries(filters)) {
    if (value || (key === 'archived' && value === false)) search.set(key, String(value));
  }
  return requestJson<TaskPage>(`${tasksUrl}?${search}`, { signal });
}

// Project lifecycle routes use canonical project keys, including pathless groups.
const projectsUrl = `${webUrl}/projects`;
/** Checkout registry and provisioning collection. */
const worktreesUrl = `${webUrl}/worktrees`;

/** Encodes a canonical project key as a single segment. */
function projectUrl(key: string) {
  return `${projectsUrl}/${encodeURIComponent(key)}`;
}

/** Addresses one registered checkout under its owning project. */
function worktreeUrl(key: string, id: string) {
  return `${projectUrl(key)}/worktrees/${encodeURIComponent(id)}`;
}

/** Addresses an asynchronous provisioning operation. */
function operationUrl(id: string) {
  return `${webUrl}/worktree-operations/${encodeURIComponent(id)}`;
}

/** Structured workspace rejection, separate from lifecycle and review conflicts. */
export class WorkspaceApiError extends ApiError {
  constructor(
    status: number,
    readonly workspace: WorkspaceError,
  ) {
    super(status, workspace.error);
    this.name = 'WorkspaceApiError';
  }

  /** Machine-readable workspace rejection code. */
  get code() {
    return this.workspace.code;
  }
}

/** Remote refresh rejection with refs that remain usable. */
export class GitFetchApiError extends ApiError {
  constructor(
    status: number,
    readonly failure: GitFetchError,
  ) {
    super(status, failure.error);
    this.name = 'GitFetchApiError';
  }

  /** Machine-readable remote fetch rejection code. */
  get code() {
    return this.failure.code;
  }

  /** Cached refs retained after the failure. */
  get cached_refs() {
    return this.failure.cached_refs;
  }
}

/** List registered projects. */
export function getProjects(signal?: AbortSignal) {
  return requestWorkspace<Project[]>(projectsUrl, { signal });
}

/** Inspect a host folder without registering it. */
export function inspectProjectPath(path: string, signal?: AbortSignal) {
  return requestWorkspace<ProjectInspection>(`${projectsUrl}/inspect`, {
    ...jsonBody({ path }),
    signal,
  });
}

/** Register a host folder as a project. */
export function addProject(path: string) {
  return requestWorkspace<Project>(projectsUrl, jsonBody({ path }));
}

/** Read project settings including the setup script. */
export function getProject(key: string, signal?: AbortSignal) {
  return requestWorkspace<ProjectDetail>(projectUrl(key), { signal });
}

/** Save or clear the default setup script. */
export function updateProjectSetupScript(key: string, setup_script: string) {
  return requestWorkspace<ProjectDetail>(
    `${projectUrl(key)}/setup-script`,
    jsonBody({ setup_script }, 'PUT'),
  );
}

/** Read cached Git refs for a project. */
export function getProjectGitRefs(key: string, signal?: AbortSignal) {
  return requestWorkspace<ProjectGitRefs>(`${projectUrl(key)}/git-refs`, { signal });
}

/** Refresh a project’s remote refs. */
export function fetchProjectGitRefs(key: string, remote?: string, signal?: AbortSignal) {
  return requestWorkspace<ProjectGitRefs>(`${projectUrl(key)}/git-fetch`, {
    ...jsonBody({ remote }),
    signal,
  });
}

/** Inspect cached refs for an unregistered folder. */
export function inspectGitRefsByPath(path: string, signal?: AbortSignal) {
  return requestWorkspace<ProjectGitRefs>(`${webUrl}/git/refs`, { ...jsonBody({ path }), signal });
}

/** Refresh remote refs for an unregistered folder. */
export function fetchGitRefsByPath(path: string, remote?: string, signal?: AbortSignal) {
  return requestWorkspace<ProjectGitRefs>(`${webUrl}/git/fetch`, {
    ...jsonBody({ path, remote }),
    signal,
  });
}

/** List live registered checkout choices. */
export function listAllWorktrees(signal?: AbortSignal) {
  return requestWorkspace<WorktreeChoice[]>(worktreesUrl, { signal });
}

/** Read checkout counts with optional Git status. */
export function getProjectWorktrees(key: string, includeStatus: boolean, signal?: AbortSignal) {
  return requestWorkspace<ProjectWorktrees>(
    `${projectUrl(key)}/worktrees?include_status=${includeStatus}`,
    { signal },
  );
}

/** Start asynchronous checkout provisioning. */
export function createWorktree(body: CreateWorktreeRequest, signal?: AbortSignal) {
  return requestWorkspace<WorktreeOperation>(worktreesUrl, { ...jsonBody(body), signal });
}

/** Read checkout provisioning progress. */
export function getWorktreeOperation(id: string, signal?: AbortSignal) {
  return requestWorkspace<WorktreeOperation>(operationUrl(id), { signal });
}

/** Read complete provisioning diagnostics. */
export async function getWorktreeOperationOutput(id: string, signal?: AbortSignal) {
  const response = await requestResponse(
    `${operationUrl(id)}/output`,
    { signal, headers: { Accept: 'text/plain' } },
    'workspace',
  );
  return response.text();
}

/** Cancel checkout provisioning. */
export function cancelWorktreeOperation(id: string) {
  return requestWorkspace<WorktreeOperation>(operationUrl(id), { method: 'DELETE' });
}

/** Find importable external checkouts. */
export function discoverExternalWorktrees(key: string, signal?: AbortSignal) {
  return requestWorkspace<ExternalWorktrees>(`${projectUrl(key)}/worktrees/discover`, { signal });
}

/** Register an existing external checkout. */
export function importExternalWorktree(key: string, path: string) {
  return requestWorkspace<Worktree>(`${projectUrl(key)}/worktrees/import`, jsonBody({ path }));
}

/** Forget an external checkout without touching disk. */
export function forgetExternalWorktree(key: string, id: string) {
  return requestWorkspace<WorktreeForgetResult>(`${worktreeUrl(key, id)}/forget`, {
    method: 'POST',
  });
}

/** Remove a managed checkout with explicit consent. */
export function removeManagedWorktree(
  key: string,
  id: string,
  options: WorktreeRemoveOptions = {},
) {
  const query = new URLSearchParams();
  for (const [name, value] of Object.entries(options)) {
    if (value !== undefined) query.set(name, String(value));
  }
  return requestWorkspace<WorktreeRemoveResult>(
    `${worktreeUrl(key, id)}${query.size ? `?${query}` : ''}`,
    { method: 'DELETE' },
  );
}

// Archive a task, interrupting active work only after explicit confirmation.
export function archiveTask(id: string, stop_active = false) {
  const body: ArchiveRequest = { stop_active };
  return requestJson<TaskLifecycleResult>(
    `${tasksUrl}/${encodeURIComponent(id)}/archive`,
    jsonBody(body),
  );
}

// Restore one archived task.
export function restoreTask(id: string) {
  return requestJson<TaskLifecycleResult>(`${tasksUrl}/${encodeURIComponent(id)}/restore`, {
    method: 'POST',
  });
}

// Permanently delete one task and its Subfleet history.
export function deleteTask(id: string, stopActive = false) {
  return requestJson<TaskDeleteResult>(
    `${tasksUrl}/${encodeURIComponent(id)}?stop_active=${stopActive}`,
    { method: 'DELETE' },
  );
}

// Read authoritative counts without the sidebar's filters or pagination.
export function fetchProjectSummary(key: string) {
  return requestJson<ProjectSummary>(`${projectsUrl}/${encodeURIComponent(key)}/summary`, {
    cache: 'no-store',
  });
}

// Archive all active items in a project.
export function archiveProject(key: string, stop_active = false) {
  const body: ArchiveRequest = { stop_active };
  return requestJson<TaskLifecycleResult>(
    `${projectsUrl}/${encodeURIComponent(key)}/archive`,
    jsonBody(body),
  );
}

// Restore the whole project Archive, or only the specified Undo batch.
export function restoreProject(key: string, task_ids?: string[]) {
  const body: ProjectRestoreRequest = { task_ids };
  return requestJson<TaskLifecycleResult>(
    `${projectsUrl}/${encodeURIComponent(key)}/restore`,
    jsonBody(body),
  );
}

// Permanently delete the requested project scope.
export function deleteProject(
  key: string,
  scope: ProjectDeleteScope,
  stopActive = false,
  requireEmpty = false,
) {
  const query = new URLSearchParams({ scope, stop_active: String(stopActive) });
  if (requireEmpty) query.set('require_empty', 'true');
  return requestJson<TaskDeleteResult>(
    `${projectUrl(key)}?${query}`,
    { method: 'DELETE' },
    'workspaceConflict',
  );
}

// Permanently delete all archived items without changing active items.
export function emptyArchive() {
  return requestJson<TaskDeleteResult>('/api/v1/web/archive', { method: 'DELETE' });
}

// TimelinePage carries the exclusive page boundary and visible-item target.
interface TimelinePage {
  before?: number;
  after?: number;
  limit?: number;
}

// timelineQuery preserves zero as an explicit forward boundary.
function timelineQuery(page: TimelinePage) {
  const query = new URLSearchParams();
  for (const [key, value] of Object.entries(page)) {
    if (value !== undefined) query.set(key, String(value));
  }
  return query.size ? `?${query}` : '';
}

export function fetchTask(id: string, page: TimelinePage, signal: AbortSignal) {
  return requestJson<TaskSnapshot>(`${tasksUrl}/${encodeURIComponent(id)}${timelineQuery(page)}`, {
    signal,
  });
}

export function fetchOutcomes(signal: AbortSignal) {
  return requestJson<TaskOutcomes>(`${tasksUrl}/outcomes`, { signal });
}

export function buildWebStreamUrl(
  sessionId?: string | null,
  afterSeq?: number,
  taskId?: string,
): string {
  const base = '/api/v1/web/stream';
  const search = new URLSearchParams();
  if (sessionId) search.set('session', sessionId);
  else if (taskId) search.set('task', taskId);
  else return base;
  if (typeof afterSeq === 'number' && Number.isFinite(afterSeq) && afterSeq >= 0) {
    search.set('after_seq', String(Math.floor(afterSeq)));
  }
  return `${base}?${search.toString()}`;
}

export function fetchSessionDetail(
  sessionId: string,
  page: TimelinePage,
  signal?: AbortSignal,
): Promise<SessionDetailResponse> {
  return requestJson<SessionDetailResponse>(
    `/api/v1/sessions/${encodeURIComponent(sessionId)}${timelineQuery(page)}`,
    { signal },
  );
}

export class WebFileApiError extends ApiError {
  readonly code?: WebFileErrorCode;
  readonly path?: string;
  readonly origin?: WebFileResponse['origin'];

  // A zero status means the daemon could not be reached.
  constructor(status: number, detail: ParsedError) {
    super(status, detail.error);
    this.name = 'WebFileApiError';
    this.code = detail.code as WebFileErrorCode | undefined;
    this.path = detail.path;
    this.origin = detail.origin;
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

// Builds the shared file endpoint base with the grant encoded as one path segment.
export function fileUrl(token: string) {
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
