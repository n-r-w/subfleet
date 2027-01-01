import { useState } from 'react';
import {
  type MonitorRemoval,
  type WebFileResponse,
  type WorkspaceTarget,
  workspaceTargetKey,
} from '../api/types';
import { useStoredValue } from './usePreference';

/** The two independent lists in the Files inspector. */
export type FileBrowserMode = 'project' | 'filesystem';

/** One-shot reveal target waiting for its tree row to mount and scroll into view. */
export interface ProjectReveal {
  /** Project-root-relative POSIX file path. */
  path: string;
}

/** Project disclosure, search, and separate scroll memory for tree and matches. */
export interface ProjectFilesState {
  /** Root-relative directories currently open. */
  expanded: Set<string>;
  /** Whether the search field is visible. */
  searchOpen: boolean;
  /** Current filename/path search. */
  searchQuery: string;
  /** Last offset in the tree. */
  treeScrollTop: number;
  /** Last offset in ranked matches. */
  searchScrollTop: number;
  /** Project-root-relative file selected without opening a preview. */
  selectedPath?: string;
  /** Pending scroll target consumed once the revealed row mounts. */
  pendingReveal?: ProjectReveal;
}

/** One host folder and its navigation and filtering state. */
export interface HostFilesState {
  /** Last resolved absolute folder, absent until first browse. */
  path?: string;
  /** Previously visited folders, nearest last. */
  backStack: string[];
  /** Folders reachable by Forward, nearest last. */
  forwardStack: string[];
  /** Whether the filter field is visible. */
  searchOpen: boolean;
  /** Current immediate-child filter. */
  searchQuery: string;
  /** Include hidden files and directories. */
  showHidden: boolean;
  /** Offset within the current folder. */
  scrollTop: number;
}

/** Browser navigation remembered independently for each workspace. */
export interface WorkspaceFilesState {
  /** Active file browser mode. */
  mode: FileBrowserMode;
  /** Project view state. */
  project: ProjectFilesState;
  /** Host view state. */
  host: HostFilesState;
}

/** Empty state for workspaces that have not interacted with Files. */
const initialFiles: WorkspaceFilesState = {
  mode: 'project',
  project: {
    expanded: new Set(),
    searchOpen: false,
    searchQuery: '',
    treeScrollTop: 0,
    searchScrollTop: 0,
  },
  host: {
    backStack: [],
    forwardStack: [],
    searchOpen: false,
    searchQuery: '',
    showHidden: false,
    scrollTop: 0,
  },
};

/** Storage identity and size bound for host navigation shortcuts. */
const recentKey = 'subfleet:recent-fs-folders';
const maxRecent = 12;

/** Reads valid unique absolute host folders from a persisted shortcut list. */
function readRecent(raw: string): string[] {
  const value: unknown = JSON.parse(raw);
  return Array.isArray(value)
    ? [
        ...new Set(
          value.filter((path): path is string => typeof path === 'string' && path.startsWith('/')),
        ),
      ].slice(0, maxRecent)
    : [];
}

/** Returns root-relative parent directories for a project file from shallowest to deepest. */
export function ancestorDirectories(path: string): string[] {
  const parts = path.split('/').filter(Boolean);
  const dirs: string[] = [];
  for (let i = 1; i < parts.length; i++) dirs.push(parts.slice(0, i).join('/'));
  return dirs;
}

/** Scoped Git observation retired along with its workspace files. */
export const checkoutStatusFamily = 'checkoutStatus';

/** Query families keyed directly by a workspace selector. */
const workspaceFamilies = new Set([
  'projectFiles',
  'projectSearch',
  'fileDecorations',
  'browserFile',
  checkoutStatusFamily,
  'checkoutObservation',
  'changes',
  'gitReview',
  'webTerminals',
]);

/** Selects owner keys without assuming member events include a task ID. */
export function matchesRemovedWorkspace(key: string, removal: MonitorRemoval) {
  switch (removal.kind) {
    case 'project': {
      if (!removal.project_key) return false;
      const owner = workspaceTargetKey({ kind: 'project', projectKey: removal.project_key });
      return key === owner || key.startsWith(`${owner}:`);
    }
    case 'checkout':
      return (
        !!removal.project_key &&
        !!removal.worktree_id &&
        key ===
          workspaceTargetKey({
            kind: 'project',
            projectKey: removal.project_key,
            worktreeId: removal.worktree_id,
          })
      );
    case 'task': {
      if (!removal.task_id) return false;
      const owner = workspaceTargetKey({ kind: 'task', taskId: removal.task_id });
      return key === owner || key.startsWith(`${owner}:`);
    }
    case 'member': {
      const [kind, , selectorKind, selectorValue] = key.split(':');
      const id = removal.session_id && encodeURIComponent(removal.session_id);
      return (
        !!id &&
        ((kind === 'task' && selectorKind === 'session' && selectorValue === id) ||
          key === `member:${id}`)
      );
    }
  }
}

/** Selects query records whose file access or inspection belongs to affected workspaces. */
export function isWorkspaceFileQuery(
  queryKey: readonly unknown[],
  matches: (key: string) => boolean,
  fileOrigin?: WebFileResponse['origin'],
) {
  const [family, key] = queryKey;
  if (typeof key !== 'string') return false;
  if (family === 'webFile' && fileOrigin) {
    const { kind, id } = fileOrigin;
    return matches(
      kind === 'session'
        ? `member:${encodeURIComponent(id)}`
        : workspaceTargetKey(kind === 'task' ? { kind, taskId: id } : { kind, projectKey: id }),
    );
  }
  if (family === 'diff') {
    const [owner] = JSON.parse(key) as [string];
    return matches(owner);
  }
  return typeof family === 'string' && workspaceFamilies.has(family) && matches(key);
}

/** Owns workspace-local Files navigation. */
export function useFileBrowser(target?: WorkspaceTarget) {
  const scopeKey = target && workspaceTargetKey(target);
  const [scopes, setScopes] = useState(() => new Map<string, WorkspaceFilesState>());
  const [recent, setRecent] = useStoredValue(recentKey, [], readRecent, JSON.stringify);
  const state = (scopeKey && scopes.get(scopeKey)) || initialFiles;

  function update(change: (old: WorkspaceFilesState) => WorkspaceFilesState) {
    if (!scopeKey) return;
    setScopes((old) => {
      const current = old.get(scopeKey) ?? initialFiles;
      const next = change(current);
      return next === current ? old : new Map(old).set(scopeKey, next);
    });
  }
  function purgeScopes(matches: (key: string) => boolean) {
    setScopes((old) => {
      const next = new Map([...old].filter(([id]) => !matches(id)));
      return next.size === old.size ? old : next;
    });
  }
  function remember(path: string) {
    if (recent[0] !== path)
      setRecent([path, ...recent.filter((entry) => entry !== path)].slice(0, maxRecent));
  }
  function clearProjectSelection() {
    update((old) =>
      old.project.selectedPath || old.project.pendingReveal
        ? {
            ...old,
            project: { ...old.project, selectedPath: undefined, pendingReveal: undefined },
          }
        : old,
    );
  }
  function revealProjectFile(path: string) {
    if (!scopeKey) return;
    update((old) => {
      const expanded = new Set(old.project.expanded);
      for (const dir of ancestorDirectories(path)) expanded.add(dir);
      return {
        ...old,
        mode: 'project',
        project: {
          ...old.project,
          expanded,
          searchQuery: '',
          selectedPath: path,
          pendingReveal: { path },
        },
      };
    });
  }
  return {
    state,
    update,
    recent,
    remember,
    revealProjectFile,
    clearProjectSelection,
    purgeScopes,
    rekeyScope(oldKey: string, newKey: string) {
      setScopes((old) => {
        const scope = old.get(oldKey);
        if (!scope || oldKey === newKey) return old;
        const next = new Map(old);
        next.delete(oldKey);
        return next.set(newKey, scope);
      });
    },
  };
}
