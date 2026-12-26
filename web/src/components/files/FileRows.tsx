import { Button, Input, Spin } from 'antd';
import { type ReactNode, useEffect, useLayoutEffect, useRef, useState } from 'react';
import type { FileBrowserEntry } from '../../api/types';
import { fileNameParts } from '../../utils/fileName';
import { ActionRow } from '../ui/ActionRow';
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
  identity,
  label,
  ready,
  position,
  onScroll,
  children,
}: {
  /** Identity of the displayed view, updated when its list is replaced. */
  identity: string;
  /** Accessible name of the scrollable browser list. */
  label: string;
  /** Whether enough content is mounted to restore the position. */
  ready: boolean;
  /** Task-local scroll offset of this view. */
  position: number;
  onScroll: (position: number) => void;
  /** Current list content and notices. */
  children: ReactNode;
}) {
  const scroller = useRef<HTMLElement>(null);
  const positionRef = useRef(position);
  positionRef.current = position;
  useLayoutEffect(() => {
    if (ready && scroller.current?.dataset.view === identity)
      scroller.current.scrollTop = positionRef.current;
  }, [identity, ready]);
  return (
    <section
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

/** An inline search/filter that exits without changing the saved tree state. */
export function FileFilter({
  label,
  value,
  onChange,
  onClose,
}: {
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
      onChange={(event) => onChange(event.target.value)}
      onKeyDown={(event) => {
        if (event.key === 'Escape') {
          event.stopPropagation();
          onClose();
        }
      }}
    />
  );
}

/** File row inputs shared across tree, ranked matches and host listings. */
interface FileRowProps {
  /** File or folder as returned by the daemon. */
  entry: FileBrowserEntry;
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
  /** Registered chat directory for optional relative actions. */
  registeredBase?: string;
  onActivate?: () => void;
}

/** Inline inset shared by a tree row and its nested feedback. */
export function treeRowInset(depth: number) {
  return 4 + depth * 16;
}

/** An aligned file row with separate activation and action-menu targets. */
export function FileRow({
  entry,
  parent,
  depth = 0,
  expanded,
  folderOpen,
  active,
  registeredBase,
  onActivate,
}: FileRowProps) {
  const directory = entry.kind === 'dir';
  const [head, tail] = fileNameParts(entry.name);
  const content = (
    <>
      <span className="sf-files-chevron" aria-hidden="true">
        {expanded === undefined ? '' : expanded ? '⌄' : '›'}
      </span>
      <FileTypeIcon
        kind={directory ? 'dir' : 'file'}
        name={entry.name}
        open={directory ? (folderOpen ?? expanded ?? false) : undefined}
        size={16}
      />
      <span title={entry.name} className="sf-files-name sf-file-name-parts">
        <span className="sf-file-name-head">{head}</span>
        <span className="sf-file-name-tail">
          <bdi>{tail}</bdi>
        </span>
      </span>
      {parent && (
        <span className="sf-files-parent" title={parent}>
          {parent}
        </span>
      )}
    </>
  );
  return (
    <ActionRow
      className="sf-files-row"
      data-ignored={entry.ignored || undefined}
      data-active={active || undefined}
      style={{ paddingInlineStart: treeRowInset(depth) }}
    >
      {onActivate ? (
        <button
          type="button"
          className="sf-files-row-content"
          title={entry.abs_path}
          aria-expanded={expanded}
          aria-current={active || undefined}
          aria-label={entry.name}
          onClick={onActivate}
        >
          {content}
        </button>
      ) : (
        <div className="sf-files-row-content" title={entry.abs_path}>
          {content}
        </div>
      )}
      <FileRowMenu absPath={entry.abs_path} isDir={directory} registeredBase={registeredBase} />
    </ActionRow>
  );
}
