import { formatLineHash } from './lineHash';
import type { components, operations } from './schema.gen';
import {
  ApiError,
  jsonBody,
  type ParsedError,
  parseErrorDetail,
  requestJson,
  requestResponse,
  webUrl,
} from './transport';
import type {
  ArchiveRequest,
  BoardFilters,
  BoardResponse,
  Changes,
  Chat,
  CodeNavigationRequest,
  CodeNavigationResponse,
  ConversationFindQuery,
  CreateWorkStageRequest,
  Diff,
  EmptyArchiveFilters,
  FileBrowserErrorCode,
  HostEntriesResponse,
  Intent,
  LaunchOptions,
  LaunchOrchestrator,
  MemorySearchQuery,
  MemoryStatusQuery,
  Mentions,
  OpenFileRequest,
  PauseQueueBody,
  ProjectSearchResponse,
  ProjectTreeResponse,
  Receipt,
  RefreshOrchestratorRequest,
  ReloadResult,
  ReorderWorkStagesRequest,
  SessionDetailResponse,
  SessionEntryDetail,
  StopScope,
  TaskActivityDetail,
  TaskDeleteResult,
  TaskFilters,
  TaskLifecycleResult,
  TaskOutcomes,
  TaskPage,
  TaskSnapshot,
  TaskWorkStageResult,
  UpdateWorkStageRequest,
  WebConversationFindResponse,
  WebDiffFileSaveRequest,
  WebDiffFileSaveResponse,
  WebFileAvailability,
  WebFileBlameErrorCode,
  WebFileBlameErrorDetail,
  WebFileBlameResponse,
  WebFileBlameStatusResponse,
  WebFileErrorCode,
  WebFileResponse,
  WebFileSaveRequest,
  WebMemoryRebuildResponse,
  WebMemorySearchResponse,
  WebMemoryStatusResponse,
  WebProjectMemoryReceipt,
  WebProjectMemoryUpdate,
  WebTerminalCreateRequest,
  WebTerminalListResponse,
  WebTerminalSession,
  WorkflowOptions,
  WorkStage,
  WorkStageDeleteResult,
  WorkStagesResponse,
  WorkspaceTarget,
} from './types';
import { isMessageIntent } from './types';
import { workspaceCheckoutParams, workspaceConflict, workspaceUrl } from './workspace';

export {
  createProjectGroup,
  deleteProjectGroup,
  getProjectGroups,
  updateProjectGroup,
} from './projectGroups';
export { ApiError } from './transport';
export {
  addProject,
  archiveProject,
  cancelWorktreeOperation,
  createProject,
  createWorktree,
  deleteProject,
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
  listDirectories,
  removeManagedWorktree,
  resolveWorkspace,
  restoreProject,
  updateProjectGeneral,
  updateProjectSetupScript,
  WorkspaceApiError,
} from './workspace';

/** Collection URL for chat operations. */
const tasksUrl = `${webUrl}/tasks`;
/** Collection URL for the operator's work-stage catalog. */
const workStagesUrl = `${webUrl}/work-stages`;

/** Terminal list and creation failures include a checkout-specific reason. */
export class TerminalApiError extends ApiError {
  /** Preserve the structured checkout code alongside the terminal diagnostic. */
  constructor(status: number, detail: ParsedError) {
    super(status, detail.error);
    this.code = detail.code;
  }
  /** Machine-readable terminal diagnostic. */
  readonly code?: string;
}

/** Preserve structured errors for checkout recovery. */
function terminalError(status: number, detail: ParsedError) {
  return new TerminalApiError(status, detail);
}

/** Lists terminals at the checkout resolved by the daemon. */
export function listWebTerminals(target: WorkspaceTarget, signal?: AbortSignal) {
  return requestJson<WebTerminalListResponse>(
    `${workspaceUrl(target)}/terminals${queryString(workspaceCheckoutParams(target))}`,
    { signal },
    terminalError,
  );
}

/** Starts a daemon-owned shell in the requested checkout. */
export function createWebTerminal(
  target: WorkspaceTarget,
  grid: Pick<WebTerminalCreateRequest, 'cols' | 'rows'>,
  signal?: AbortSignal,
) {
  const body: WebTerminalCreateRequest | components['schemas']['WebProjectTerminalCreateRequest'] =
    { ...grid, ...workspaceCheckoutParams(target) };
  return requestJson<WebTerminalSession>(
    `${workspaceUrl(target)}/terminals`,
    {
      ...jsonBody(body),
      signal,
    },
    terminalError,
  );
}

/** Removes a terminal and stops its shell, if still running. */
export async function closeWebTerminal(terminalId: string, signal?: AbortSignal) {
  await requestResponse(`${webUrl}/terminals/${encodeURIComponent(terminalId)}`, {
    method: 'DELETE',
    signal,
  });
}

/** Builds a same-authority attachment URL with optional initial dimensions. */
export function webTerminalSocketUrl(terminalId: string, cols?: number, rows?: number) {
  const { protocol, host } = window.location;
  const scheme = protocol === 'https:' ? 'wss:' : 'ws:';
  return `${scheme}//${host}${webUrl}/terminals/${encodeURIComponent(terminalId)}/ws${queryString({ cols, rows })}`;
}

export function launchOptions(signal: AbortSignal) {
  return requestJson<LaunchOptions>('/api/v1/web/launch-options', { signal });
}

/** Lists permitted workflows and their descriptions without probing orchestrators. */
export function workflowOptions(signal?: AbortSignal): Promise<WorkflowOptions> {
  return requestJson<WorkflowOptions>(`${webUrl}/workflow-options`, { signal });
}

/** Refreshes the cached model catalog for one orchestrator configuration. */
export function refreshOrchestratorModels(
  configuration: string,
  revision: string,
  signal?: AbortSignal,
): Promise<LaunchOrchestrator> {
  const body: RefreshOrchestratorRequest = { revision };
  return requestJson<LaunchOrchestrator>(
    `${webUrl}/orchestrators/${encodeURIComponent(configuration)}/models/refresh`,
    { ...jsonBody(body), signal },
  );
}

/** Refreshes available models for one managed chat via live or stateless discovery. */
export function refreshTaskModels(taskId: string, signal?: AbortSignal): Promise<Chat> {
  return requestJson<Chat>(`${tasksUrl}/${encodeURIComponent(taskId)}/models/refresh`, {
    method: 'POST',
    signal,
  });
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

/** Reads the requested review resource, retaining its structured failures. */
function reviewRead<T>(
  target: WorkspaceTarget,
  resource: string,
  params: Record<string, string | boolean | undefined>,
  signal?: AbortSignal,
) {
  return requestJson<T>(
    `${workspaceUrl(target)}/${resource}${queryString(params)}`,
    { signal, cache: 'no-store' },
    'review',
  );
}

/** Reads ranked workspace suggestions or the children of an explicitly typed directory. */
export function fetchMentions(task: string, q: string, signal: AbortSignal) {
  return reviewRead<Mentions>({ kind: 'task', taskId: task }, 'mentions', { q }, signal);
}

/** HTTP failure from a file browser listing or search. */
export class FileBrowserApiError extends ApiError {
  /** Stable browser error category, if supplied by the daemon. */
  readonly code: FileBrowserErrorCode | undefined;

  /** Preserves the daemon's status and original diagnostic. */
  constructor(status: number, detail: ParsedError) {
    super(status, detail.error);
    this.name = 'FileBrowserApiError';
    this.code = detail.code as FileBrowserErrorCode | undefined;
  }
}

// Browser reads preserve defined filters, notably the empty prefix that requests completion.
function readFileBrowser<T>(
  url: string,
  filters: Record<string, string | boolean | undefined>,
  signal?: AbortSignal,
): Promise<T> {
  const params = new URLSearchParams();
  for (const [key, value] of Object.entries(filters)) {
    if (value !== undefined) params.set(key, String(value));
  }
  return requestJson<T>(
    url + (params.size ? `?${params}` : ''),
    { signal, cache: 'no-store' },
    (status, detail) => new FileBrowserApiError(status, detail),
  );
}

/** Reads one directory inside the verified workspace root. */
export function fetchWorkspaceFileTree(
  target: WorkspaceTarget,
  {
    path,
    includeIgnored,
    membershipOnly,
  }: { path?: string; includeIgnored?: boolean; membershipOnly?: boolean },
  signal?: AbortSignal,
): Promise<ProjectTreeResponse> {
  const query: operations['GetProjectFileTree']['parameters']['query'] = {
    ...workspaceCheckoutParams(target),
    path,
    include_ignored: includeIgnored,
    membership_only: membershipOnly,
  };
  return readFileBrowser(`${workspaceUrl(target)}/files/tree`, query, signal);
}

/** Searches file names and paths inside the verified workspace root. */
export function searchWorkspaceFiles(
  target: WorkspaceTarget,
  {
    q,
    includeIgnored,
    membershipOnly,
  }: { q?: string; includeIgnored?: boolean; membershipOnly?: boolean },
  signal?: AbortSignal,
): Promise<ProjectSearchResponse> {
  const query: operations['SearchProjectFiles']['parameters']['query'] = {
    ...workspaceCheckoutParams(target),
    q,
    include_ignored: includeIgnored,
    membership_only: membershipOnly,
  };
  return readFileBrowser(`${workspaceUrl(target)}/files/search`, query, signal);
}

/** Reads one host directory for browsing or path completion. */
export function fetchHostEntries(
  {
    path,
    showHidden,
    dirsOnly,
    prefix,
  }: { path?: string; showHidden?: boolean; dirsOnly?: boolean; prefix?: string },
  signal?: AbortSignal,
): Promise<HostEntriesResponse> {
  return readFileBrowser(
    `${webUrl}/fs/entries`,
    { path, show_hidden: showHidden, dirs_only: dirsOnly, prefix },
    signal,
  );
}

/** Opens a file and returns its inspected content and grant. */
export function openWebFile(
  request: OpenFileRequest,
  signal?: AbortSignal,
): Promise<WebFileResponse> {
  return readWebFile(`${webUrl}/files/open`, { ...jsonBody(request), signal, cache: 'no-store' });
}

/** Looks up a symbol in one verified revision without caching draft text. */
export function navigateCode(
  operation: 'definition' | 'references',
  body: CodeNavigationRequest,
  signal: AbortSignal,
) {
  return requestJson<CodeNavigationResponse>(
    `${webUrl}/code/${operation}`,
    {
      ...jsonBody(body),
      signal,
      cache: 'no-store',
    },
    'review',
  );
}

/** Grants a browser file to exactly one owner; host browsing is checkout-independent. */
export function openBrowserFile(
  target: WorkspaceTarget,
  request: Pick<OpenFileRequest, 'scope' | 'path'>,
  signal?: AbortSignal,
) {
  const owner =
    target.kind === 'task'
      ? { task_id: target.taskId }
      : {
          project_key: target.projectKey,
        };
  return openWebFile(
    {
      ...request,
      ...owner,
      ...(request.scope === 'project' ? workspaceCheckoutParams(target) : {}),
    },
    signal,
  );
}

/** Replaces the complete interest set for one open SSE connection. */
export function replaceMonitorDemand(
  payload: import('./types').MonitorDemand,
  signal?: AbortSignal,
) {
  return requestJson<components['schemas']['WebMonitorAccepted']>(`${webUrl}/monitor/demand`, {
    ...jsonBody(payload, 'PUT'),
    signal,
  });
}

/** Classifies a bounded batch independently from Files membership. */
export function fetchFileDecorations(
  target: WorkspaceTarget,
  paths: string[],
  automatic?: boolean,
  signal?: AbortSignal,
) {
  const params = queryString({
    ...workspaceCheckoutParams(target),
    automatic: automatic || undefined,
  });
  return requestJson<import('./types').FileDecorations>(
    `${workspaceUrl(target)}/file-decorations${params}`,
    { ...jsonBody({ paths }), signal },
  );
}

/** Reads the roster independently from Changes. */
export function fetchTaskCheckouts(taskId: string, signal: AbortSignal) {
  return reviewRead<components['schemas']['WebTaskCheckouts']>(
    { kind: 'task', taskId },
    'checkouts',
    {},
    signal,
  );
}
/** Reads one checkout by registration or physical path without refreshing the roster. */
export function fetchCheckoutStatus(
  projectKey: string,
  worktreeId?: string,
  automatic?: boolean,
  signal?: AbortSignal,
  worktreePath?: string,
) {
  return reviewRead<components['schemas']['WebWorktree']>(
    { kind: 'project', projectKey },
    'checkout-status',
    {
      ...workspaceCheckoutParams({ kind: 'project', projectKey, worktreeId, worktreePath }),
      automatic: automatic || undefined,
    },
    signal,
  );
}

/** Reads only the selected task or member checkout observation. */
export function fetchCheckoutObservation(
  taskId: string,
  sessionId?: string,
  automatic?: boolean,
  signal?: AbortSignal,
) {
  return reviewRead<components['schemas']['WebTaskWorktree']>(
    { kind: 'task', taskId },
    'checkout-observation',
    { session_id: sessionId, automatic: automatic || undefined },
    signal,
  );
}

/** Optional historical comparison for checkout inspection. */
export interface ChangesOptions {
  /** Branch comparison base. */
  base?: string;
  /** Exact historical commit. */
  commit?: string;
  /** Use daemon scheduling for a background monitor read. */
  automatic?: boolean;
}

/** Selects a single patch layer within the requested comparison. */
export interface DiffOptions extends ChangesOptions {
  /** Defaults to the legacy combined local view. */
  layer?: components['schemas']['WebGitDiffLayer'];
}

/** Reads the checkout and its requested historical scope. */
export function fetchChanges(
  target: WorkspaceTarget,
  scope?: ChangesOptions,
  signal?: AbortSignal,
) {
  return reviewRead<Changes>(
    target,
    'changes',
    {
      base: scope?.base,
      commit: scope?.commit,
      ...workspaceCheckoutParams(target),
      automatic: scope?.automatic || undefined,
    },
    signal,
  );
}

/** Reads bounded layer-exact comparison sections for one file without changing the selected checkout. */
export function fetchDiff(
  target: WorkspaceTarget,
  root: string,
  path: string,
  scope?: DiffOptions,
  signal?: AbortSignal,
): Promise<Diff> {
  return reviewRead<Diff>(
    target,
    'diff',
    {
      root,
      path,
      base: scope?.base,
      commit: scope?.commit,
      layer: scope?.layer,
      ...workspaceCheckoutParams(target),
      automatic: scope?.automatic || undefined,
    },
    signal,
  );
}

/** Conditionally and atomically writes UTF-8 text to an existing working-tree file in a verified checkout. */
export function saveDiffFile(
  target: WorkspaceTarget,
  request: Omit<WebDiffFileSaveRequest, 'session_id' | 'worktree_id' | 'worktree_path'>,
  signal?: AbortSignal,
): Promise<WebDiffFileSaveResponse> {
  const body: WebDiffFileSaveRequest = {
    ...request,
    ...workspaceCheckoutParams(target),
  };
  return requestJson<WebDiffFileSaveResponse>(
    `${workspaceUrl(target)}/diff/file`,
    { ...jsonBody(body, 'PUT'), signal, cache: 'no-store' },
    (status, detail) => {
      if (
        (status === 409 && detail.code === 'conflict') ||
        status === 413 ||
        detail.code === 'file_not_found' ||
        detail.code === 'permission_denied' ||
        detail.code === 'protected_path' ||
        detail.code === 'non_regular_file' ||
        detail.code === 'payload_too_large'
      ) {
        return new WebFileApiError(status, detail);
      }
      return undefined;
    },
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

/** Reads a bounded continuation of the pending correction group. */
export function fetchSteering(task: string, after_cursor: number, signal: AbortSignal) {
  return requestJson<import('./types').SteeringPage>(
    `${tasksUrl}/${encodeURIComponent(task)}/steering${queryString({ after_cursor, limit: 50 })}`,
    { signal, cache: 'no-store' },
  );
}

/** Reads the original unscaled bytes of an attachment from its owning task. */
export async function fetchOriginalImage(task: string, part: string, signal?: AbortSignal) {
  const response = await requestResponse(imageUrl(task, part), { signal });
  return response.arrayBuffer();
}

// Dispatch a journaled request without changing its idempotency key.
export function submit(intent: Intent, operation_id: string, files: readonly File[]) {
  if (intent.kind === 'pause')
    return pauseQueue(intent.task, {
      edit_owner: intent.owner ?? operation_id,
      item_id: intent.item.id,
      revision: intent.item.revision,
      operation_id,
    });
  const task = intent.kind === 'create' ? '' : `/${encodeURIComponent(intent.task)}`;
  const url = tasksUrl + task;
  if (
    intent.kind === 'hold_steer' ||
    intent.kind === 'cancel_steer' ||
    intent.kind === 'save_steer' ||
    intent.kind === 'withdraw_steer'
  ) {
    const target = intent.kind === 'hold_steer' ? intent.item.operation_id : intent.target;
    const endpoint = `${url}/steering/${encodeURIComponent(target)}`;
    const signal = AbortSignal.timeout(intent.kind === 'save_steer' ? 65000 : 15000);
    if (intent.kind === 'withdraw_steer') {
      const query = queryString({ operation_id, expected_revision: intent.revision });
      return requestJson<Receipt>(endpoint + query, { method: 'DELETE', signal });
    }
    if (intent.kind === 'hold_steer')
      return requestJson<Receipt>(`${endpoint}/edit`, {
        ...jsonBody({
          operation_id,
          expected_revision: intent.item.edit_revision,
          edit_owner: intent.owner ?? operation_id,
        }),
        signal,
      });
    const metadata = { ...intent.body, operation_id };
    return intent.kind === 'save_steer'
      ? requestJson<Receipt>(endpoint, {
          method: 'PATCH',
          body: messageBody(metadata, files),
          signal,
        })
      : requestJson<Receipt>(`${endpoint}/cancel-edit`, { ...jsonBody(metadata), signal });
  }
  const metadata = { ...intent.body, operation_id };
  if (isMessageIntent(intent)) {
    const action =
      intent.kind === 'edit'
        ? `/queue/${intent.item}`
        : intent.kind === 'queue'
          ? '/queue'
          : '/messages';
    return requestJson<Receipt>(url + action, {
      method: intent.kind === 'edit' ? 'PATCH' : 'POST',
      body: messageBody(metadata, files),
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
  const params: Record<string, unknown> = {};
  for (const [key, value] of Object.entries(filters)) {
    if (Array.isArray(value)) {
      if (value.length > 0) params[key] = value;
    } else if (value || (key === 'archived' && value === false)) {
      params[key] = value;
    }
  }
  return requestJson<TaskPage>(`${tasksUrl}${queryString(params)}`, { signal });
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

/** Reads one bounded board slice without losing an explicit unstaged toggle or repeated group filters. */
export function fetchBoard(filters: BoardFilters, signal: AbortSignal) {
  return requestJson<BoardResponse>(`${webUrl}/board${queryString(filters)}`, { signal });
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

// Permanently delete archived items without changing active items, optionally scoped to project groups.
export function emptyArchive(params?: EmptyArchiveFilters) {
  const query = params ? queryString(params) : '';
  return requestJson<TaskDeleteResult>(`${webUrl}/archive${query}`, { method: 'DELETE' });
}

// TimelinePage selects a cursor boundary or absolute history rank and a visible-item target.
type TimelinePage = (
  | {
      /** Exclusive upper cursor boundary. */
      before?: number;
      /** Exclusive lower cursor boundary. */
      after?: number;
      /** Ordinal addressing is separate from cursor paging. */
      seek?: never;
      /** Exact durable anchors are separate from cursor paging. */
      around_cursor?: never;
    }
  | {
      /** Zero-based source rank for a disjoint window. */
      seek: number;
      /** Exact durable anchors are separate from ordinal addressing. */
      around_cursor?: never;
      /** A seek cannot have an upper cursor boundary. */
      before?: never;
      /** A seek cannot have a lower cursor boundary. */
      after?: never;
    }
  | {
      /** Durable activity cursor at which to center the window. */
      around_cursor: number;
      /** Centering cannot be combined with backward pagination. */
      before?: never;
      /** Centering cannot be combined with forward pagination. */
      after?: never;
      /** Centering cannot be combined with ordinal addressing. */
      seek?: never;
    }
) & {
  /** Target number of visible items. */
  limit?: number;
};

// queryString retains explicit false toggles, zero paging boundaries, and repeated array parameters.
function queryString(params: object) {
  const query = new URLSearchParams();
  for (const [key, value] of Object.entries(params)) {
    if (Array.isArray(value)) {
      for (const item of value) query.append(key, String(item));
    } else if (value !== undefined) {
      query.set(key, String(value));
    }
  }
  return query.size ? `?${query}` : '';
}

/** The global memory routes share one URL prefix. */
const memoryUrl = `${webUrl}/memory`;

/** Availability and full diagnostics share the status route. */
const memoryStatusUrl = `${memoryUrl}/status`;

/** Queries ranked or literal history across the requested scope. */
export function searchMemoryHistory(query: MemorySearchQuery, signal?: AbortSignal) {
  return requestJson<WebMemorySearchResponse>(`${memoryUrl}/search${queryString(query)}`, {
    signal,
  });
}

/** Resolves the selected row on demand without transferring transcript text. */
export function fetchBlockReferences(
  query: operations['GetBlockReferences']['parameters']['query'],
  signal: AbortSignal,
) {
  return requestJson<components['schemas']['WebBlockReference'][]>(
    `${memoryUrl}/references${queryString(query)}`,
    { signal },
  );
}

/** Searches matching entries in the selected durable conversation. */
export function findInConversation(query: ConversationFindQuery, signal?: AbortSignal) {
  return requestJson<WebConversationFindResponse>(`${memoryUrl}/find${queryString(query)}`, {
    signal,
  });
}

/** Reads only the availability flag at startup. */
export function fetchMemoryAvailability(signal: AbortSignal) {
  return requestJson<Pick<WebMemoryStatusResponse, 'enabled'>>(`${memoryStatusUrl}?summary=1`, {
    signal,
  });
}

/** Reads global or project-scoped operator diagnostics. */
export function fetchMemoryStatus(
  query: Omit<NonNullable<MemoryStatusQuery>, 'summary'>,
  signal?: AbortSignal,
) {
  return requestJson<WebMemoryStatusResponse>(`${memoryStatusUrl}${queryString(query)}`, {
    signal,
  });
}

/** Requests a rebuild without decoding the empty acceptance response. */
export async function rebuildMemoryIndex(signal?: AbortSignal): Promise<WebMemoryRebuildResponse> {
  await requestResponse(`${memoryUrl}/rebuild`, { method: 'POST', signal });
  return undefined;
}

/** Commits the project's memory inclusion policy. */
export function updateProjectMemory(
  key: string,
  value: WebProjectMemoryUpdate,
  signal?: AbortSignal,
) {
  return requestJson<WebProjectMemoryReceipt>(
    `${webUrl}/projects/${encodeURIComponent(key)}/memory`,
    {
      ...jsonBody(value, 'PUT'),
      signal,
    },
  );
}

/** Serializes cursor windows and ordinal windows for both transcript endpoints. */
function timelineQuery(page: TimelinePage) {
  return queryString(page);
}

export function fetchTask(id: string, page: TimelinePage, signal: AbortSignal) {
  return requestJson<TaskSnapshot>(`${tasksUrl}/${encodeURIComponent(id)}${timelineQuery(page)}`, {
    signal,
  });
}

/** Reads the logical managed tool at the supplied activity cursor. */
export function fetchTaskActivityDetail(
  taskId: string,
  cursor: number,
  signal?: AbortSignal,
): Promise<TaskActivityDetail> {
  return requestJson<TaskActivityDetail>(
    `${tasksUrl}/${encodeURIComponent(taskId)}/activity/${cursor}`,
    { signal },
  );
}

/** Reads one exact tool slot in the session transcript. */
export function fetchSessionEntryDetail(
  sessionId: string,
  cursor: number,
  slot: number,
  signal?: AbortSignal,
): Promise<SessionEntryDetail> {
  const params = queryString({ slot: Number.isFinite(slot) ? Math.max(0, Math.trunc(slot)) : 0 });
  return requestJson<SessionEntryDetail>(
    `/api/v1/sessions/${encodeURIComponent(sessionId)}/entries/${cursor}${params}`,
    { signal },
  );
}

export function fetchOutcomes(signal: AbortSignal) {
  return requestJson<TaskOutcomes>(`${tasksUrl}/outcomes`, { signal });
}

/** Query flags for combined and standalone monitoring on the SSE transport. */
const monitorParam = 'monitor';
const monitorOnlyParam = 'monitor_only';

/** Builds a combined or monitor-only SSE URL without leaking replay selectors into monitor-only mode. */
export function buildWebStreamUrl(
  sessionId?: string | null,
  afterSeq?: number,
  taskId?: string,
  {
    monitor,
    monitorOnly,
    taskDigest,
    fleetCut,
    outcomesCut,
  }: {
    /** Adds monitor frames to the normal Workbench stream. */
    monitor?: boolean;
    /** Opens the monitor stream without fleet events or replay. */
    monitorOnly?: boolean;
    /** Metadata cut from the selected task. */
    taskDigest?: string;
    /** Accepted first page of the active fleet list. */
    fleetCut?: string;
    /** Accepted outcome listing. */
    outcomesCut?: string;
  } = {},
): string {
  const base = '/api/v1/web/stream';
  if (monitorOnly) return `${base}?${monitorOnlyParam}=true`;
  const search = new URLSearchParams();
  if (sessionId) search.set('session', sessionId);
  else if (taskId) search.set('task', taskId);
  if (
    (sessionId || taskId) &&
    typeof afterSeq === 'number' &&
    Number.isFinite(afterSeq) &&
    afterSeq >= 0
  ) {
    search.set('after_seq', String(Math.floor(afterSeq)));
  }
  if (!sessionId && taskId && taskDigest) search.set('task_digest', taskDigest);
  if (fleetCut) search.set('fleet_cut', fleetCut);
  if (outcomesCut) search.set('outcomes_cut', outcomesCut);
  if (monitor) search.set(monitorParam, 'true');
  return search.size ? `${base}?${search}` : base;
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

/** HTTP or network failure when opening, inspecting, or saving a file. */
export class WebFileApiError extends ApiError {
  /** Stable file error category when supplied by the daemon. */
  readonly code?: WebFileErrorCode | 'conflict';
  /** Requested host path when available. */
  readonly path?: string;
  /** Conversation to return to when available. */
  readonly origin?: WebFileResponse['origin'];
  /** Lowercase hex SHA-256 currently observed on disk on a 409 save conflict. */
  readonly currentHash?: string;

  // A zero status means the daemon could not be reached.
  constructor(status: number, detail: ParsedError) {
    super(status, detail.error);
    this.name = 'WebFileApiError';
    this.code = detail.code as WebFileErrorCode | 'conflict' | undefined;
    this.path = detail.path;
    this.origin = detail.origin;
    this.currentHash = typeof detail.current_hash === 'string' ? detail.current_hash : undefined;
  }
}

/** Checks which existing file grants are still available for inline transcript links. */
export function fetchAvailableFiles(tokens: string[], signal: AbortSignal) {
  const params = new URLSearchParams();
  for (const token of tokens) params.append('token', token);
  return requestJson<WebFileAvailability>(`/api/v1/web/file-availability?${params}`, {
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

/** Builds a standalone file viewer locator with an optional display base. */
export function buildFileViewerRoute(
  token: string,
  lineStart?: number,
  lineEnd?: number,
  baseDir?: string,
): string {
  const query = baseDir ? `?base=${encodeURIComponent(baseDir)}` : '';
  const hash = formatLineHash({ lineStart, lineEnd });
  return `/files/${encodeURIComponent(token)}${query}${hash}`;
}

/** Inspects a file from an existing grant. */
export function fetchWebFile(token: string, signal?: AbortSignal): Promise<WebFileResponse> {
  return readWebFile(fileUrl(token), { signal });
}

/** Conditionally and atomically writes UTF-8 text to an existing authorized file grant. */
export function saveWebFile(
  token: string,
  request: WebFileSaveRequest,
  signal?: AbortSignal,
): Promise<WebFileResponse> {
  return readWebFile(fileUrl(token), {
    ...jsonBody(request, 'PUT'),
    signal,
    cache: 'no-store',
  });
}

// Both file endpoints use the viewer error envelope and preserve aborted reads as cancellation.
async function readWebFile(url: string, init: RequestInit): Promise<WebFileResponse> {
  let response: Response;
  let body: string;
  try {
    response = await fetch(url, {
      ...init,
      headers: { Accept: 'application/json', ...init.headers },
    });
    body = await response.text();
  } catch (error) {
    if (init.signal?.aborted) throw error;
    throw new WebFileApiError(0, { error: error instanceof Error ? error.message : String(error) });
  }
  if (!response.ok) throw new WebFileApiError(response.status, parseErrorDetail(response, body));
  return JSON.parse(body) as WebFileResponse;
}

/** HTTP failure reported by the grant-based Git blame routes. */
export class WebFileBlameApiError extends ApiError {
  /** Stable blame category when supplied by the daemon. */
  readonly code?: WebFileBlameErrorCode;
  /** Authorized path associated with the failure. */
  readonly path?: WebFileBlameErrorDetail['path'];
  /** Authorized origin associated with the failure. */
  readonly origin?: WebFileBlameErrorDetail['origin'];

  /** Preserves the original diagnostic and optional grant context. */
  constructor(status: number, detail: ParsedError) {
    super(status, detail.error);
    this.name = 'WebFileBlameApiError';
    this.code = detail.code as WebFileBlameErrorCode | undefined;
    this.path = detail.path;
    this.origin = detail.origin;
  }
}

/** Decodes errors on both Git blame routes without normalizing diagnostic text. */
function blameError(status: number, detail: ParsedError) {
  return new WebFileBlameApiError(status, detail);
}

/** Checks a granted file's availability without computing attribution. */
export function fetchWebFileBlameStatus(token: string, signal?: AbortSignal) {
  return requestJson<WebFileBlameStatusResponse>(
    `${fileUrl(token)}/blame/status`,
    { signal, cache: 'no-store' },
    blameError,
  );
}

/** Reads attribution for the current bytes of a granted file. */
export function fetchWebFileBlame(token: string, signal?: AbortSignal) {
  return requestJson<WebFileBlameResponse>(
    `${fileUrl(token)}/blame`,
    { signal, cache: 'no-store' },
    blameError,
  );
}

export function postReload(): Promise<ReloadResult> {
  return requestJson<ReloadResult>('/api/v1/reload', {
    method: 'POST',
  });
}
