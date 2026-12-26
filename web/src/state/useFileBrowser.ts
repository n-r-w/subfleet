import { useEffect, useRef, useState } from 'react';
import type { FileTarget } from './sourceFiles';
import { useStoredValue } from './usePreference';

/** The two independent lists in the Files inspector. */
export type FileBrowserMode = 'project' | 'filesystem';

/** Center work surface while a preview exists. */
export type CenterTab = 'chat' | 'preview';

/** Project disclosure, search, and separate scroll memory for tree and matches. */
export interface ProjectFilesState {
  /** Root-relative directories currently open. */
  expanded: Set<string>;
  /** Whether the search field is visible. */
  searchOpen: boolean;
  /** Current filename/path search. */
  searchQuery: string;
  /** Include Git-ignored entries. */
  includeIgnored: boolean;
  /** Last offset in the tree. */
  treeScrollTop: number;
  /** Last offset in ranked matches. */
  searchScrollTop: number;
  /** Invalidates cached listings and search results on refresh. */
  refreshNonce: number;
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
  /** Invalidates folder listings on refresh. */
  refreshNonce: number;
}

/** A preview location, never the fetched document or file contents. */
export type CenterPreviewEntry = {
  /** Label while inspection is pending. */
  name: string;
  /** Identifies this navigation, including repeated opens of the same path. */
  requestId: number;
  /** Identifies scroll memory for a location within the stack. */
  scrollKey: string;
} & (
  | {
      /** A root preview opened from a browser listing. */
      kind: 'browser';
      /** Server-side path resolution scope. */
      scope: 'project' | 'host';
      /** Navigation path in that scope. */
      path: string;
    }
  | {
      /** A Markdown file link opened from the current preview. */
      kind: 'nested';
      /** Grant supplied by the rendered Markdown link. */
      token: string;
      /** Incoming jump locator, not a selected line. */
      lineStart?: number;
      /** End of the incoming jump locator. */
      lineEnd?: number;
    }
);

/** Browser and preview navigation remembered independently for each chat. */
export interface ChatFilesState {
  /** Active file browser mode. */
  mode: FileBrowserMode;
  /** Project view state. */
  project: ProjectFilesState;
  /** Host view state. */
  host: HostFilesState;
  /** Root and successive nested preview locations. */
  previewStack: CenterPreviewEntry[];
  /** Active center tab. */
  centerTab: CenterTab;
}

/** Empty state for chats that have not interacted with Files. */
const initialFiles: ChatFilesState = {
  mode: 'project',
  project: {
    expanded: new Set(),
    searchOpen: false,
    searchQuery: '',
    includeIgnored: false,
    treeScrollTop: 0,
    searchScrollTop: 0,
    refreshNonce: 0,
  },
  host: {
    backStack: [],
    forwardStack: [],
    searchOpen: false,
    searchQuery: '',
    showHidden: false,
    scrollTop: 0,
    refreshNonce: 0,
  },
  previewStack: [],
  centerTab: 'chat',
};

/** Storage identity and size bound for host navigation shortcuts. */
const recentKey = 'subfleet:recent-fs-folders';
const maxRecent = 12;
// Title shown when a nested link has no usable filename.
const fallbackPreviewName = 'File preview';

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

/** Owns task-local Files state for the lifetime of the Workbench. */
export function useFileBrowser(taskId?: string) {
  const [tasks, setTasks] = useState(() => new Map<string, ChatFilesState>());
  const [recent, setRecent] = useStoredValue(recentKey, [], readRecent, JSON.stringify);
  const [previewPositions] = useState(() => new Map<string, number>());
  // Never reuse a query or position identity after an explicit open or close.
  const sequence = useRef(0);

  useEffect(() => {
    if (!previewPositions.size) return;
    // The viewer's last scroll write happens on unmount, before this cleanup.
    const activeKeys = new Set(
      [...tasks.values()].flatMap((task) => task.previewStack.map((entry) => entry.scrollKey)),
    );
    for (const key of previewPositions.keys())
      if (!activeKeys.has(key)) previewPositions.delete(key);
  }, [tasks, previewPositions]);

  const state = (taskId && tasks.get(taskId)) || initialFiles;

  function update(change: (old: ChatFilesState) => ChatFilesState) {
    if (!taskId) return;
    setTasks((old) => {
      const current = old.get(taskId) ?? initialFiles;
      const next = change(current);
      return next === current ? old : new Map(old).set(taskId, next);
    });
  }
  // Removes deleted chats from the current navigation state.
  function removeTasks(deletedIds: Set<string>) {
    setTasks((old) => {
      const next = new Map([...old].filter(([id]) => !deletedIds.has(id)));
      return next.size === old.size ? old : next;
    });
  }
  function remember(path: string) {
    if (recent[0] !== path)
      setRecent([path, ...recent.filter((entry) => entry !== path)].slice(0, maxRecent));
  }
  function newLocation(name: string) {
    const requestId = ++sequence.current;
    return { name, requestId, scrollKey: String(requestId) };
  }
  function open(scope: 'project' | 'host', path: string, name: string) {
    const location = newLocation(name);
    update((old) => ({
      ...old,
      previewStack: [{ ...location, kind: 'browser', scope, path }],
      centerTab: 'preview',
    }));
  }
  function openNested(target: FileTarget) {
    const name =
      target.rawTarget
        ?.split('/')
        .at(-1)
        ?.replace(/#L\d+(?:-L?\d+)?$/, '') || fallbackPreviewName;
    const location = newLocation(name);
    update((old) => ({
      ...old,
      centerTab: 'preview',
      previewStack: [
        ...old.previewStack,
        {
          ...location,
          kind: 'nested',
          token: target.token,
          lineStart: target.lineStart,
          lineEnd: target.lineEnd,
        },
      ],
    }));
  }

  return {
    state,
    update,
    previewPositions,
    recent,
    remember,
    open,
    openNested,
    removeTasks,
    selectTab: (centerTab: CenterTab) => update((old) => ({ ...old, centerTab })),
    close: () => update((old) => ({ ...old, previewStack: [], centerTab: 'chat' })),
    back: () =>
      update((old) =>
        old.previewStack.length > 1 ? { ...old, previewStack: old.previewStack.slice(0, -1) } : old,
      ),
  };
}
