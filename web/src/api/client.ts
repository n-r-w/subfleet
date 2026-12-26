import {
  ApiError,
  jsonBody,
  type ParsedError,
  parseErrorDetail,
  requestJson,
  webUrl,
} from './transport';
import type {
  ArchiveRequest,
  BoardFilters,
  BoardResponse,
  Changes,
  CreateWorkStageRequest,
  Diff,
  Intent,
  LaunchOptions,
  Mentions,
  PauseQueueBody,
  Receipt,
  ReloadResult,
  ReorderWorkStagesRequest,
  SessionDetailResponse,
  StopScope,
  TaskDeleteResult,
  TaskFilters,
  TaskLifecycleResult,
  TaskOutcomes,
  TaskPage,
  TaskSnapshot,
  TaskWorkStageResult,
  UpdateWorkStageRequest,
  WebFileErrorCode,
  WebFileResponse,
  WorkStage,
  WorkStageDeleteResult,
  WorkStagesResponse,
} from './types';
import { workspaceConflict } from './workspace';

export { ApiError } from './transport';
export {
  addProject,
  archiveProject,
  cancelWorktreeOperation,
  createProject,
  createWorktree,
  deleteProject,
  discoverExternalWorktrees,
  fetchGitRefsByPath,
  fetchProjectGitRefs,
  fetchProjectSummary,
  forgetExternalWorktree,
  GitFetchApiError,
  getProject,
  getProjectGitRefs,
  getProjects,
  getProjectWorktrees,
  getWorktreeOperation,
  getWorktreeOperationOutput,
  importExternalWorktree,
  inspectGitRefsByPath,
  inspectProjectPath,
  listAllWorktrees,
  listDirectories,
  removeManagedWorktree,
  resolveWorkspace,
  restoreProject,
  updateProjectSetupScript,
  WorkspaceApiError,
} from './workspace';

/** Collection URL for chat operations. */
const tasksUrl = `${webUrl}/tasks`;
/** Collection URL for the operator's work-stage catalog. */
const workStagesUrl = `${webUrl}/work-stages`;

export function launchOptions(signal: AbortSignal) {
  return requestJson<LaunchOptions>('/api/v1/web/launch-options', { signal });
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
    compact: '/compact',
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
    workspaceConflict,
  );
}

export function fetchReceipt(operationId: string, signal: AbortSignal) {
  return requestJson<Receipt>(`/api/v1/web/operations/${encodeURIComponent(operationId)}`, {
    signal,
  });
}

/** Reads a page of project-grouped chats using the requested project sort and filters. */
export function fetchTasks(filters: TaskFilters, signal: AbortSignal) {
  const search = new URLSearchParams();
  for (const [key, value] of Object.entries(filters)) {
    if (key === 'stage') {
      for (const stage of filters.stage ?? []) search.append('stage', stage);
    } else if (value || (key === 'archived' && value === false)) search.set(key, String(value));
  }
  return requestJson<TaskPage>(`${tasksUrl}?${search}`, { signal });
}

/** Reads the ordered work-stage catalog and its usage counts. */
export function fetchWorkStages(signal: AbortSignal) {
  return requestJson<WorkStagesResponse>(workStagesUrl, { signal });
}

/** Appends a stage to the requested category. */
export function createWorkStage(body: CreateWorkStageRequest) {
  return requestJson<WorkStage>(workStagesUrl, jsonBody(body));
}

/** Renames or recategorizes a stage. */
export function updateWorkStage(id: string, body: UpdateWorkStageRequest) {
  return requestJson<WorkStage>(
    `${workStagesUrl}/${encodeURIComponent(id)}`,
    jsonBody(body, 'PATCH'),
  );
}

/** Replaces the order within a single category. */
export function reorderWorkStages(body: ReorderWorkStagesRequest) {
  return requestJson<WorkStagesResponse>(`${workStagesUrl}/order`, jsonBody(body, 'PUT'));
}

/** Deletes a stage and clears its assignments. */
export function deleteWorkStage(id: string) {
  return requestJson<WorkStageDeleteResult>(`${workStagesUrl}/${encodeURIComponent(id)}`, {
    method: 'DELETE',
  });
}

/** Assigns a stage to an active task, or clears it when no ID is supplied. */
export function setTaskWorkStage(id: string, stageId?: string) {
  return requestJson<TaskWorkStageResult>(
    `${tasksUrl}/${encodeURIComponent(id)}/work-stage`,
    jsonBody({ stage_id: stageId }, 'PUT'),
  );
}

/** Reads one bounded board slice without losing an explicit unstaged toggle. */
export function fetchBoard(filters: BoardFilters, signal: AbortSignal) {
  const query = new URLSearchParams();
  for (const [key, value] of Object.entries(filters)) {
    if (value !== undefined) query.set(key, String(value));
  }
  return requestJson<BoardResponse>(`${webUrl}/board${query.size ? `?${query}` : ''}`, { signal });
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
