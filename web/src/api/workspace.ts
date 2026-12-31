import {
  ApiError,
  jsonBody,
  type ParsedError,
  requestJson,
  requestResponse,
  webUrl,
} from './transport';
import type {
  ArchiveRequest,
  CreateProjectRequest,
  CreateWorktreeRequest,
  DirectoryListing,
  ExternalWorktrees,
  GitFetchError,
  Project,
  ProjectDeleteScope,
  ProjectDetail,
  ProjectGitRefs,
  ProjectInspection,
  ProjectRestoreRequest,
  ProjectSummary,
  ProjectWorktrees,
  Resolution,
  TaskDeleteResult,
  TaskLifecycleResult,
  UpdateProjectGeneralRequest,
  Workspace,
  WorkspaceError,
  WorkspaceTarget,
  Worktree,
  WorktreeChoice,
  WorktreeForgetResult,
  WorktreeOperation,
  WorktreeRemoveOptions,
  WorktreeRemoveResult,
} from './types';

// Project lifecycle routes use canonical project keys, including pathless groups.
const projectsUrl = `${webUrl}/projects`;
/** Checkout registry and provisioning collection. */
const worktreesUrl = `${webUrl}/worktrees`;

/** Encodes a canonical project key as a single segment. */
function projectUrl(key: string) {
  return `${projectsUrl}/${encodeURIComponent(key)}`;
}

/** Base URL for the owner selected by an Inspector request. */
export function workspaceUrl(target: WorkspaceTarget) {
  return target.kind === 'project'
    ? projectUrl(target.projectKey)
    : `${webUrl}/tasks/${encodeURIComponent(target.taskId)}`;
}

/** Only the owner's optional checkout selector is sent to the daemon. */
export function workspaceCheckoutParams(target: WorkspaceTarget) {
  return target.kind === 'project'
    ? { worktree_id: target.worktreeId }
    : { session_id: target.sessionId };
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
    /** Domain rejection and context returned by the daemon. */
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
    /** Original diagnostic and cached picker response. */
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

/** Applies the workspace error envelope on routes that return it. */
function workspaceError(status: number, detail: ParsedError) {
  if (typeof detail.code !== 'string') return undefined;
  if (status === 502 && detail.code === 'git_fetch_failed' && detail.cached_refs) {
    return new GitFetchApiError(status, detail as GitFetchError);
  }
  return new WorkspaceApiError(status, { ...detail, code: detail.code });
}

/** Only HTTP conflicts use the workspace error envelope on mixed-contract routes. */
export function workspaceConflict(status: number, detail: ParsedError) {
  return status === 409 ? workspaceError(status, detail) : undefined;
}

/** Requests JSON from routes with a workspace failure contract. */
function requestWorkspace<T>(url: string, init?: RequestInit) {
  return requestJson<T>(url, { cache: 'no-store', ...init }, workspaceError);
}

/** Lists host directories with optional project metadata. */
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
  return requestJson<DirectoryListing>(`${webUrl}/directories${query.size ? `?${query}` : ''}`, {
    signal,
    cache: 'no-store',
  });
}

/** Resolves a requested chat workspace before opening it. */
export function resolveWorkspace(workspace: Workspace, signal: AbortSignal) {
  return requestJson<Resolution>(
    `${webUrl}/workspace-resolution`,
    {
      ...jsonBody(workspace),
      signal,
    },
    workspaceConflict,
  );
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

/** Register a host folder as a project with optional group assignments. */
export function addProject(path: string, display_name?: string, group_ids?: string[]) {
  return requestWorkspace<Project>(
    projectsUrl,
    jsonBody({ path, display_name, ...(group_ids?.length ? { group_ids } : {}) }),
  );
}

/** Read project settings including the setup script and group memberships. */
export function getProject(key: string, signal?: AbortSignal) {
  return requestWorkspace<ProjectDetail>(projectUrl(key), { signal });
}

/** Atomically update a project's display name, group memberships, or both. */
export function updateProjectGeneral(key: string, patch: UpdateProjectGeneralRequest) {
  return requestWorkspace<ProjectDetail>(`${projectUrl(key)}/general`, jsonBody(patch, 'PATCH'));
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

/** Prepare and register a new project directory. */
export function createProject(body: CreateProjectRequest) {
  return requestWorkspace<WorktreeOperation>(`${projectsUrl}/create`, jsonBody(body));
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
    workspaceError,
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

// Read authoritative counts without the sidebar's filters or pagination.
export function fetchProjectSummary(key: string) {
  return requestJson<ProjectSummary>(`${projectUrl(key)}/summary`, {
    cache: 'no-store',
  });
}

// Archive all active items in a project.
export function archiveProject(key: string, stop_active = false) {
  const body: ArchiveRequest = { stop_active };
  return requestJson<TaskLifecycleResult>(`${projectUrl(key)}/archive`, jsonBody(body));
}

// Restore the whole project Archive, or only the specified Undo batch.
export function restoreProject(key: string, task_ids?: string[]) {
  const body: ProjectRestoreRequest = { task_ids };
  return requestJson<TaskLifecycleResult>(`${projectUrl(key)}/restore`, jsonBody(body));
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
    workspaceConflict,
  );
}
