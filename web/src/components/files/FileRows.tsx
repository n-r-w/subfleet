import { Button, Input, Spin } from 'antd';
import {
  type KeyboardEvent,
  type ReactNode,
  useEffect,
  useId,
  useLayoutEffect,
  useRef,
  useState,
} from 'react';
import type { FileBrowserEntry, FileDecoration } from '../../api/types';
import { fileNameParts } from '../../utils/fileName';
import { ActionRow, treeDepthStyle } from '../ui/ActionRow';
import { FileRowMenu } from './FileRowMenu';
import { FileTypeIcon } from './FileTypeIcon';

/** Read state copy shared by the two browser views. */
export const browserLabels = {
  empty: 'Folder is empty',
  noMatches: 'No matching files',
  retry: 'Retry',
  matchesTruncated: 'Showing top matches · keep typing to narrow',
  listingTruncated: 'Showing part of this folder · search to narrow',
  loading: 'Loading files',
} as const;

/** Shared request and filter delay in milliseconds. */
const browserDelay = 150;

/** Delays a remote search until typing pauses; empty input clears immediately. */
export function useFileFilter(value: string) {
  const [query, setQuery] = useState(value);
  useEffect(() => {
    const timer = setTimeout(() => setQuery(value), browserDelay);
    return () => clearTimeout(timer);
  }, [value]);
  return value ? query : '';
}

/** Delays busy chrome without delaying successful list content. */
export function ListingLoading() {
  return (
    <div className="sf-files-notice">
      <Spin delay={browserDelay} aria-label={browserLabels.loading} />
    </div>
  );
}

/** Keeps the daemon's diagnostic visible and offers recovery in place. */
export function ListingError({
  error,
  retry,
  children,
}: {
  error: Error;
  retry?: () => void;
  children?: ReactNode;
}) {
  return (
    <div className="sf-files-notice" role="alert">
      <div>{error.message}</div>
      {retry && (
        <Button size="small" onClick={retry}>
          {browserLabels.retry}
        </Button>
      )}
      {children}
    </div>
  );
}

/** Keeps the saved offset until the current listing is ready to lay out. */
export function FileScroll({
  id,
  identity,
  label,
  ready,
  position,
  suspendRestore,
  onScroll,
  children,
}: {
  /** Target of the filter’s accessible controls relationship. */
  id: string;
  /** Identity of the displayed view, updated when its list is replaced. */
  identity: string;
  /** Accessible name of the scrollable browser list. */
  label: string;
  /** Whether enough content is mounted to restore the position. */
  ready: boolean;
  /** Task-local scroll offset of this view. */
  position: number;
  /** Leaves scrolling to a pending reveal target instead of restoring a prior offset. */
  suspendRestore?: boolean;
  onScroll: (position: number) => void;
  /** Current list content and notices. */
  children: ReactNode;
}) {
  const scroller = useRef<HTMLElement>(null);
  const positionRef = useRef(position);
  positionRef.current = position;
  // Track reveal suspension via ref so ending suspension never triggers a stale scroll restoration.
  const suspendRestoreRef = useRef(suspendRestore);
  suspendRestoreRef.current = suspendRestore;
  useLayoutEffect(() => {
    if (ready && !suspendRestoreRef.current && scroller.current?.dataset.view === identity)
      scroller.current.scrollTop = positionRef.current;
  }, [identity, ready]);
  return (
    <section
      id={id}
      className="sf-files-scroll"
      aria-label={label}
      data-view={identity}
      ref={scroller}
      onScroll={(event) => {
        if (ready) onScroll(event.currentTarget.scrollTop);
      }}
    >
      {children}
    </section>
  );
}

/** Tracks a keyboard target independently of the file open in the preview. */
export function useFileNavigation(
  entries: FileBrowserEntry[] | undefined,
  activate: (entry: FileBrowserEntry) => void,
) {
  const listId = useId();
  const [path, setPath] = useState<string>();
  const index = entries?.findIndex((entry) => entry.abs_path === path) ?? -1;
  const selected = entries?.[index];
  const activeId = selected ? `${listId}-${index}` : undefined;
  useLayoutEffect(() => {
    if (activeId) document.getElementById(activeId)?.scrollIntoView({ block: 'nearest' });
  }, [activeId]);

  function navigate(event: KeyboardEvent<HTMLInputElement>) {
    if (!entries?.length || event.altKey || event.ctrlKey || event.metaKey || event.shiftKey)
      return;
    if (event.key === 'Enter' && selected) {
      activate(selected);
    } else if (event.key === 'ArrowDown' || event.key === 'ArrowUp') {
      const down = event.key === 'ArrowDown';
      const next = down ? index + 1 : Math.max(index, 0) - 1;
      setPath(entries.at(next % entries.length)?.abs_path);
    } else return;
    event.preventDefault();
    event.stopPropagation();
  }

  return {
    listId,
    activeId,
    navigate,
    reset: () => setPath(undefined),
    targetId: (entry: FileBrowserEntry) => (entry === selected ? activeId : undefined),
  };
}

/** An inline search/filter that exits without changing the saved tree state. */
export function FileFilter({
  navigation,
  label,
  value,
  onChange,
  onClose,
}: {
  /** Keyboard selection in the associated result list. */
  navigation: ReturnType<typeof useFileNavigation>;
  label: string;
  value: string;
  onChange: (value: string) => void;
  onClose: () => void;
}) {
  return (
    <Input
      className="sf-files-filter"
      size="small"
      autoFocus
      allowClear
      aria-label={label}
      placeholder={label}
      value={value}
      aria-controls={navigation.listId}
      aria-activedescendant={navigation.activeId}
      onBlur={navigation.reset}
      onChange={(event) => {
        navigation.reset();
        onChange(event.target.value);
      }}
      onKeyDown={(event) => {
        if (event.nativeEvent.isComposing) return;
        if (event.key === 'Escape') {
          navigation.reset();
          event.stopPropagation();
          onClose();
        } else navigation.navigate(event);
      }}
    />
  );
}

/** Accessible labels for the fixed Git marker slot. */
const gitLabels = {
  U: 'Untracked',
  A: 'Added',
  M: 'Modified',
  R: 'Renamed',
  '!': 'Conflict',
  conflict: 'Contains conflicts',
  modified: 'Contains modifications',
  added: 'Contains additions',
} as const;

/** File row inputs shared across tree, ranked matches and host listings. */
interface FileRowProps {
  /** File or folder as returned by the daemon. */
  entry: FileBrowserEntry;
  /** Current Git classification, if available. */
  decoration?: FileDecoration;
  /** Aligns Git status even when a row is clean or awaiting classification. */
  decorationSlot?: boolean;
  /** Relative parent context for search matches. */
  parent?: string;
  /** Nesting depth within Project. */
  depth?: number;
  /** Disclosure state, only for expandable folders. */
  expanded?: boolean;
  /** Overrides folder icon open state for non-expandable rows such as the project root. */
  folderOpen?: boolean;
  /** Whether this row matches the current inspected file. */
  active?: boolean;
  /** Identifies the current keyboard target while focus stays in the filter. */
  targetId?: string;
  /** Registered chat directory for optional relative actions. */
  registeredBase?: string;
  onActivate?: () => void;
}

/** An aligned file row with separate activation and action-menu targets. */
export function FileRow({
  entry,
  decoration,
  decorationSlot,
  parent,
  depth = 0,
  expanded,
  folderOpen,
  active,
  targetId,
  registeredBase,
  onActivate,
}: FileRowProps) {
  const directory = entry.kind === 'dir';
  const status = directory ? decoration?.folder_status : decoration?.status;
  const statusLabel = status && gitLabels[status];
  const statusId = useId();
  const [head, tail] = fileNameParts(entry.name);
  const name = (
    <span title={entry.name} className="sf-files-name sf-file-name-parts">
      <span className="sf-file-name-head">{head}</span>
      <span className="sf-file-name-tail">
        <bdi>{tail}</bdi>
      </span>
    </span>
  );
  const content = (
    <>
      <span className="sf-tree-chevron" aria-hidden="true">
        {expanded === undefined ? '' : expanded ? '⌄' : '›'}
      </span>
      <FileTypeIcon
        kind={directory ? 'dir' : 'file'}
        name={entry.name}
        open={directory ? (folderOpen ?? expanded ?? false) : undefined}
        size={16}
      />
      {parent ? (
        <span className="sf-files-search-label">
          {name}
          <span className="sf-files-parent" title={parent}>
            {parent}
          </span>
        </span>
      ) : (
        name
      )}
    </>
  );
  return (
    <ActionRow
      className="sf-tree-row sf-files-row"
      data-ignored={(!status && (decoration?.ignored ?? entry.ignored)) || undefined}
      data-git={status}
      data-active={active || undefined}
      data-highlighted={!!targetId || undefined}
      style={treeDepthStyle(depth)}
    >
      {onActivate ? (
        <button
          type="button"
          id={targetId}
          className="sf-files-row-content"
          title={entry.abs_path}
          aria-expanded={expanded}
          aria-current={active || undefined}
          aria-label={entry.name}
          aria-describedby={statusLabel ? statusId : undefined}
          onClick={onActivate}
        >
          {content}
        </button>
      ) : (
        <div className="sf-files-row-content" title={entry.abs_path}>
          {content}
        </div>
      )}
      {decorationSlot && (
        <span className="sf-files-git-marker">
          {statusLabel && (
            <span
              id={statusId}
              role="img"
              aria-label={statusLabel}
              title={statusLabel}
              data-folder={directory || undefined}
            >
              {directory ? '' : status}
            </span>
          )}
        </span>
      )}
      <FileRowMenu absPath={entry.abs_path} isDir={directory} baseDir={registeredBase} />
    </ActionRow>
  );
}
