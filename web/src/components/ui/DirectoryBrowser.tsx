import { useQuery } from '@tanstack/react-query';
import { Button, Input } from 'antd';
import { useMemo, useState } from 'react';
import { listDirectories } from '../../api/client';
import { abbreviateHomePath } from '../../utils/format';

/** A bounded DOM window; the filter still searches every returned folder. */
const maxVisibleFolders = 200;

/** Shared controls and empty states for the host folder pickers. */
const directoryPath = 'Directory path';
const goLabel = 'Go';
const showHiddenLabel = 'Show hidden';
const filterFolders = 'Filter folders';
const noSubfolders = 'No subfolders';
const noMatches = 'No matching folders';
const windowCount = (shown: number, total: number) => `Showing ${shown} of ${total} folders`;

/** Tracks folder navigation and bounds rendering independently of directory size. */
export function useDirectoryBrowser(initialPath?: string, checkProjects = false) {
  const [folder, setFolder] = useState(initialPath);
  const [hidden, setHidden] = useState(false);
  const [typed, setTyped] = useState<string>();
  const [filter, setFilter] = useState('');
  const listing = useQuery({
    queryKey: checkProjects
      ? ['directories', folder, hidden, 'projects']
      : ['directories', folder, hidden],
    queryFn: ({ signal }) => listDirectories(folder, hidden, signal, checkProjects),
    retry: false,
    refetchOnWindowFocus: !checkProjects,
  });
  const entries = listing.data?.entries;
  const matches = useMemo(() => {
    const term = filter.trim().toLowerCase();
    const visible: NonNullable<typeof entries> = [];
    let total = 0;
    for (const entry of entries ?? []) {
      if (term && !entry.name.toLowerCase().includes(term)) continue;
      total++;
      if (visible.length < maxVisibleFolders) visible.push(entry);
    }
    return { visible, total };
  }, [entries, filter]);

  function browse(path?: string) {
    setFolder(path);
    setTyped(undefined);
    setFilter('');
  }

  return {
    listing,
    hidden,
    setHidden,
    filter,
    setFilter,
    typed,
    setTyped,
    browse,
    matches,
    path: listing.data?.path ?? folder ?? '',
  };
}

/** Shared browser state across the directory navigation and filter controls. */
type DirectoryBrowser = ReturnType<typeof useDirectoryBrowser>;

/** Navigates directly to a typed host path without selecting or registering it. */
export function DirectoryPathInput({
  browser,
  homePath,
  disabled,
  onBrowse,
}: {
  /** Active directory and its draft path. */
  browser: DirectoryBrowser;
  /** Home directory used for display and tilde expansion. */
  homePath?: string;
  /** Locks changes while a mutation owns the picker. */
  disabled?: boolean;
  /** Navigates and clears the picker's previous selection. */
  onBrowse: (path: string) => void;
}) {
  const home = browser.listing.data?.home_path || homePath;
  const value = browser.typed?.trim();

  function navigate() {
    if (!disabled && value)
      onBrowse(
        home && (value === '~' || value.startsWith('~/'))
          ? `${home.replace(/\/$/, '')}${value.slice(1)}` || '/'
          : value,
      );
  }

  return (
    <>
      <Input
        size="small"
        aria-label={directoryPath}
        title={browser.path}
        disabled={disabled}
        value={browser.typed ?? abbreviateHomePath(browser.path, home)}
        onChange={(event) => browser.setTyped(event.target.value)}
        onPressEnter={navigate}
      />
      <Button size="small" onClick={navigate} disabled={disabled || !value}>
        {goLabel}
      </Button>
    </>
  );
}

/** Shares the hidden-folder toggle across directory pickers. */
export function HiddenFoldersToggle({
  browser,
  disabled,
}: {
  /** Active directory browser. */
  browser: DirectoryBrowser;
  /** Locks the toggle during registration. */
  disabled?: boolean;
}) {
  return (
    <label>
      <input
        type="checkbox"
        checked={browser.hidden}
        disabled={disabled}
        onChange={(event) => browser.setHidden(event.target.checked)}
      />{' '}
      {showHiddenLabel}
    </label>
  );
}

/** Puts the distinguishing folder name before its optionally abbreviated parent. */
export function RecentFolderLabel({
  path,
  homePath,
}: {
  /** Full host directory path. */
  path: string;
  /** Home directory to abbreviate in the parent. */
  homePath?: string;
}) {
  const clean = path.replace(/\/+$/, '') || '/';
  const start = clean.lastIndexOf('/') + 1;
  const name = clean.slice(start) || clean;
  const parent = start > 0 && clean !== '/' ? clean.slice(0, Math.max(1, start - 1)) : '';
  return (
    <span className="sf-recent-folder">
      <strong className="sf-project-ellipsis">{name}</strong>{' '}
      {parent && (
        <small className="sf-project-ellipsis">{abbreviateHomePath(parent, homePath)}</small>
      )}
    </span>
  );
}

/** Filters child folders and explains when more matches exist than are displayed. */
export function FolderFilter({
  browser,
}: {
  /** Active folder filter and result window. */ browser: DirectoryBrowser;
}) {
  const { visible, total } = browser.matches;
  return (
    <div className="sf-project-toolbar sf-folder-filter">
      <Input
        size="small"
        aria-label={filterFolders}
        placeholder={filterFolders}
        value={browser.filter}
        allowClear
        onChange={(event) => browser.setFilter(event.target.value)}
      />
      {visible.length < total && <small>{windowCount(visible.length, total)}</small>}
    </div>
  );
}

/** Explains an empty folder or empty set of filtered child folders. */
export function EmptyFolders({
  browser,
}: {
  /** Current listing and result window. */ browser: DirectoryBrowser;
}) {
  if (!browser.listing.data || browser.matches.total > 0) return null;
  return <small>{browser.filter.trim() ? noMatches : noSubfolders}</small>;
}
