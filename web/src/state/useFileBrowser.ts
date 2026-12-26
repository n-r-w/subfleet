import { useEffect, useRef, useState } from 'react';
import type { FileTarget } from './sourceFiles';
import { useStoredValue } from './usePreference';

/** The two independent lists in the Files inspector. */
export type FileBrowserMode = 'project' | 'filesystem';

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

/** A drawer preview location opened from Files or nested from a Markdown link. */
export type BrowserPreviewEntry = {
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

/** Browser navigation remembered independently for each chat. */
export interface ChatFilesState {
  /** Active file browser mode. */
  mode: FileBrowserMode;
  /** Project view state. */
  project: ProjectFilesState;
  /** Host view state. */
  host: HostFilesState;
}

/** Active drawer stack bound to the chat from which it was opened. */
interface ActivePreview {
  /** Owning task ID; changing chats dismisses the transient browser drawer. */
  taskId: string;
  /** Root and successive nested preview locations. */
  stack: BrowserPreviewEntry[];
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

/** Owns task-local Files navigation and transient browser-opened drawer previews. */
export function useFileBrowser(taskId?: string) {
  const [tasks, setTasks] = useState(() => new Map<string, ChatFilesState>());
  const [preview, setPreview] = useState<ActivePreview>();
  const [recent, setRecent] = useStoredValue(recentKey, [], readRecent, JSON.stringify);
  const [previewPositions] = useState(() => new Map<string, number>());
  // Never reuse a query or position identity after an explicit open or close.
  const sequence = useRef(0);

  const previewStack = taskId && preview?.taskId === taskId ? preview.stack : [];

  useEffect(() => {
    if (!previewPositions.size) return;
    // The viewer's last scroll write happens on unmount, before this cleanup.
    const activeKeys = new Set(previewStack.map((entry) => entry.scrollKey));
    for (const key of previewPositions.keys())
      if (!activeKeys.has(key)) previewPositions.delete(key);
  }, [previewStack, previewPositions]);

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
    setPreview((old) => (old && deletedIds.has(old.taskId) ? undefined : old));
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
    if (!taskId) return;
    const location = newLocation(name);
    setPreview({ taskId, stack: [{ ...location, kind: 'browser', scope, path }] });
  }
  function openNested(target: FileTarget) {
    if (!taskId) return;
    const name =
      target.rawTarget
        ?.split('/')
        .at(-1)
        ?.replace(/#L\d+(?:-L?\d+)?$/, '') || fallbackPreviewName;
    const location = newLocation(name);
    setPreview((old) => {
      const current = old?.taskId === taskId ? old.stack : [];
      return {
        taskId,
        stack: [
          ...current,
          {
            ...location,
            kind: 'nested',
            token: target.token,
            lineStart: target.lineStart,
            lineEnd: target.lineEnd,
          },
        ],
      };
    });
  }

  return {
    state,
    previewStack,
    update,
    previewPositions,
    recent,
    remember,
    open,
    openNested,
    removeTasks,
    close: () => setPreview(undefined),
    back: () =>
      setPreview((old) => {
        if (!old || old.taskId !== taskId) return undefined;
        return old.stack.length > 1 ? { ...old, stack: old.stack.slice(0, -1) } : undefined;
      }),
  };
}
