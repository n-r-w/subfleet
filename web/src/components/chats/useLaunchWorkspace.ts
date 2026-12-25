import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useState } from 'react';
import {
  fetchGitRefsByPath,
  fetchProjectGitRefs,
  GitFetchApiError,
  getProjectGitRefs,
  getProjectWorktrees,
  inspectGitRefsByPath,
  WorkspaceApiError,
} from '../../api/client';
import type { Project, ProjectGitRefs } from '../../api/types';
import type { LaunchPreset } from '../../state/useWorkbench';

/** A branch returned by the daemon's Git picker. */
type LaunchRef = ProjectGitRefs['local_branches'][number];

/** A workspace mode available for Git projects. */
export type LaunchMode = NonNullable<LaunchPreset['mode']>;

/** Git namespaces used to classify refs and resolve Git's abbreviated upstream names. */
const localRefPrefix = 'refs/heads/';
const remoteRefPrefix = 'refs/remotes/';

/** Previews a local branch name only when the remote destination uses conventional spelling. */
function shortBranch(ref: LaunchRef) {
  if (ref.ref.startsWith(localRefPrefix)) return ref.name;
  const prefix = ref.remote && `${ref.remote}/`;
  return prefix && ref.name.startsWith(prefix) ? ref.name.slice(prefix.length) : undefined;
}

/** Resolves the upstream the daemon reports, including Git's disambiguated remotes/... spelling. */
function findUpstream(remote: LaunchRef[], upstream: string) {
  return (
    remote.find((candidate) => candidate.ref === upstream) ??
    remote.find((candidate) => candidate.name === upstream || candidate.ref === `refs/${upstream}`)
  );
}

/** Matches the branch or full path shown in Existing. */
function matchesWorktree(tree: { branch?: string; path: string }, search: string) {
  return `${tree.branch ?? ''}\n${tree.path}`.toLowerCase().includes(search.trim().toLowerCase());
}

/** Keeps launcher inputs and live checkout choices together for the preset's project. */
export function useLaunchWorkspace(
  project: Project | undefined,
  registered: boolean,
  preset: LaunchPreset,
  provisionRejection: Error | null,
) {
  const client = useQueryClient();
  const [pickedMode, setMode] = useState<LaunchMode>();
  const [pickedRef, setRef] = useState<string>();
  const [worktreeId, setWorktreeId] = useState(preset.worktreeId);
  const [worktreeSearch, setWorktreeSearch] = useState('');
  const [branchName, setBranchName] = useState('');
  const [wantsDirect, setDirect] = useState(preset.checkoutDirectly ?? false);
  const [runSetup, setRunSetup] = useState(true);
  const mode = project?.is_git ? (pickedMode ?? preset.mode ?? 'main') : 'main';
  const key = registered ? project?.key : undefined;
  const path = project?.root_path;
  const refsKey = key ? ['gitRefs', key] : ['gitRefs', 'path', path];
  const refs = useQuery({
    queryKey: refsKey,
    queryFn: ({ signal }) =>
      key ? getProjectGitRefs(key, signal) : inspectGitRefsByPath(path ?? '', signal),
    enabled: !!project?.is_git && (mode === 'new_worktree' || (mode === 'main' && !key)),
    retry: false,
  });
  const counts = useQuery({
    queryKey: ['worktreeCounts', key],
    queryFn: ({ signal }) => getProjectWorktrees(key ?? '', false, signal),
    enabled: !!project?.is_git && !!key,
    retry: false,
  });
  const refresh = useMutation({
    mutationFn: ({ remote }: { remote?: string; ref?: string }) =>
      key ? fetchProjectGitRefs(key, remote) : fetchGitRefsByPath(path ?? '', remote),
    onSuccess: (next) => client.setQueryData(refsKey, next),
    onError: (error) => {
      if (error instanceof GitFetchApiError) client.setQueryData(refsKey, error.cached_refs);
    },
  });
  const data = refs.data;
  const local = data?.local_branches ?? [];
  const remote = data?.has_remote ? data.remote_branches : [];
  const all = [...remote, ...local];
  const requested = pickedRef ?? preset.baseRef;
  const ref = requested
    ? all.find((candidate) => candidate.ref === requested)
    : (all.find((candidate) => candidate.ref === data?.default_ref) ?? all[0]);
  const localRef = ref?.ref.startsWith(localRefPrefix);
  const remoteRef = ref?.ref.startsWith(remoteRefPrefix);
  const short = ref ? shortBranch(ref) : undefined;
  // A typed local branch and a selected ref share the same default-branch protection.
  function permitsDirect(candidate: LaunchRef) {
    return (
      !data?.default_branch ||
      (candidate.ref !== data.default_ref && shortBranch(candidate) !== data.default_branch)
    );
  }
  const allowDirect = !!ref && (localRef || (remoteRef && !!ref.remote)) && permitsDirect(ref);
  const directly = allowDirect && wantsDirect;
  const rejection =
    provisionRejection instanceof WorkspaceApiError ? provisionRejection : undefined;
  // Synchronous admission can report a conflict that appeared after the picker loaded.
  const occupied = directly
    ? (rejection?.workspace.occupancy ?? (short ? data?.occupancy[short] : undefined))
    : undefined;
  const localExists =
    directly &&
    !occupied &&
    (rejection?.code === 'local_branch_exists' || (remoteRef && !!ref?.has_local));
  const useCachedRefs =
    refresh.error instanceof GitFetchApiError &&
    (refresh.variables?.remote
      ? refresh.variables.remote === ref?.remote
      : refresh.variables?.ref === ref?.ref);
  const upstream =
    localRef && ref?.upstream && (ref.behind_count ?? 0) > 0
      ? findUpstream(remote, ref.upstream)
      : undefined;
  const worktrees = (counts.data?.worktrees ?? []).filter(
    (entry) => !!entry.id && !entry.missing_on_disk && !entry.cleanup_diagnostic,
  );

  // Match exactly what creation submits. A checked-out branch takes precedence over a local ref.
  const typed = directly ? '' : branchName.trim();
  const holder =
    typed && data && Object.hasOwn(data.occupancy, typed) ? data.occupancy[typed] : undefined;
  const namedTree =
    typed && !holder?.prunable
      ? worktrees.find((tree) => (holder ? tree.id === holder.worktree_id : tree.branch === typed))
      : undefined;
  const namedLocal = typed ? local.find((candidate) => candidate.name === typed) : undefined;
  function resolveNameConflict() {
    if (namedTree?.id) return { kind: 'existing' as const, id: namedTree.id };
    if (holder?.kind === 'main_checkout' && !holder.prunable) return { kind: 'main' as const };
    if (holder) return { kind: 'occupied' as const, holder };
    if (namedLocal)
      return {
        kind: 'local' as const,
        ref: permitsDirect(namedLocal) ? namedLocal.ref : undefined,
      };
    return undefined;
  }

  const matches = worktrees.filter((tree) => matchesWorktree(tree, worktreeSearch));
  const existing = matches.find(({ id }) => id === worktreeId);

  function selectRef(value: string) {
    if (!refresh.variables?.remote && refresh.variables?.ref !== value) refresh.reset();
    setRef(value);
    setDirect(false);
  }

  function selectWorktree(id: string) {
    if (mode !== 'existing') setWorktreeSearch('');
    setWorktreeId(id);
    setMode('existing');
  }

  function searchWorktrees(value: string) {
    setWorktreeSearch(value);
    if (existing && !matchesWorktree(existing, value)) setWorktreeId(undefined);
  }

  function fetchRefs() {
    refresh.mutate({ remote: ref?.remote, ref: ref?.ref });
  }

  return {
    mode,
    setMode,
    local,
    remote,
    ref,
    selectRef,
    refs,
    counts,
    worktrees,
    selectWorktree,
    worktreeSearch,
    searchWorktrees,
    matches,
    existing,
    mainBranch: counts.data?.main_checkout?.branch ?? data?.main_checkout_branch,
    short,
    allowDirect,
    directly,
    setDirect,
    occupied,
    localExists,
    upstream,
    runSetup,
    setRunSetup,
    nameConflict: resolveNameConflict(),
    branchName,
    setBranchName,
    refresh,
    fetchRefs,
    useCachedRefs,
  };
}

/** Workspace controls and the latest server-projected choices. */
export type LaunchWorkspaceState = ReturnType<typeof useLaunchWorkspace>;
