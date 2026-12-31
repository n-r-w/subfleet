import {
  ArrowLeftOutlined,
  ArrowRightOutlined,
  ArrowUpOutlined,
  DownOutlined,
  HomeOutlined,
} from '@ant-design/icons';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { Button, Dropdown } from 'antd';
import { useEffectEvent, useLayoutEffect, useRef, useState } from 'react';
import { FileBrowserApiError, fetchHostEntries } from '../../api/client';
import type { FileBrowserEntry, HostEntriesResponse, WorkspaceTarget } from '../../api/types';
import type { HostFilesState } from '../../state/useFileBrowser';
import { monitorOwner, useMonitorInterest } from '../../state/useLiveWorkspace';
import { useMonitorRead } from '../../state/useMonitorRead';
import { useWorkspaceVisible, workspaceVisible } from '../../state/workspaceVisibility';
import { ReadIssue } from '../ui/ReadIssue';
import { IconButton } from '../ui/ViewHeader';
import {
  browserLabels,
  FileFilter,
  FileRow,
  FileScroll,
  ListingError,
  ListingLoading,
  useFileFilter,
  useFileNavigation,
} from './FileRows';
import { PathBar, splitHostPath } from './PathBar';

/** Host navigation and filter labels. */
const labels = {
  back: 'Back',
  forward: 'Forward',
  up: 'Up',
  home: 'Home',
  recent: 'Recent',
  workingDirectory: 'Chat working directory',
  filter: 'Filter this folder',
  region: 'Host files',
  returnToFolder: 'Return to previous folder',
};

/** Host navigation state and browser callbacks for one chat. */
interface HostProps {
  /** Owner attributed to the open Host directory watch. */
  target: WorkspaceTarget;
  /** Initial folder and relative reference base, if the chat is registered. */
  registeredBase?: string;
  /** Absolute path of the currently loaded preview. */
  activePath?: string;
  /** Whether the Inspector exposes the Host browser. */
  exposed: boolean;
  /** Persistent File system mode state. */
  state: HostFilesState;
  update: (change: (state: HostFilesState) => HostFilesState) => void;
  /** Recently visited host folders in newest-first order. */
  recent: string[];
  remember: (path: string) => void;
  onOpen: (path: string, name: string) => void;
  /** Explicit request to visit the registered directory from the toolbar. */
  workingDirectoryRequest: number;
}

/** Host directory key includes folder location, hidden toggle, and prefix filter. */
const folderKey = (state: HostFilesState, path?: string, prefix?: string) =>
  ['hostFiles', path, state.showHidden, prefix] as const;

/** History handling for ordinary navigation and traversal of existing entries. */
type VisitKind = 'new' | 'back' | 'forward' | 'initial';

/** Destination and intent to replay with the latest browser settings. */
interface FailedVisit {
  /** Original diagnostic for the failed request. */
  error: Error;
  /** Requested destination (undefined means the daemon default). */
  path: string | undefined;
  /** History behavior to apply on success. */
  kind: VisitKind;
  /** Whether an explicitly typed path may open a file. */
  allowFile: boolean;
}

/** Browses one host directory, committing only successfully resolved paths to history. */
export function HostBrowser({
  target,
  registeredBase,
  activePath,
  exposed,
  state,
  update,
  recent,
  remember,
  onOpen,
  workingDirectoryRequest,
}: HostProps) {
  const client = useQueryClient();
  const request = useRef<AbortController>(undefined);
  const [pending, setPending] = useState(false);
  const [failure, setFailure] = useState<FailedVisit>();
  const [editingPath, setEditingPath] = useState(false);
  const initialPath = state.path ?? registeredBase;
  const visible = useWorkspaceVisible();
  const listing = useQuery({
    queryKey: folderKey(state, initialPath),
    enabled: exposed && visible,
    queryFn: async ({ signal }) => {
      const read = (path?: string) =>
        fetchHostEntries({ path, showHidden: state.showHidden }, signal);
      try {
        return await read(initialPath);
      } catch (error) {
        // Only first use may fall back to the daemon default if the registered folder is gone.
        if (signal.aborted || !workspaceVisible() || state.path || !registeredBase) throw error;
        return read();
      }
    },
    staleTime: Infinity,
  });

  function commit(data: HostEntriesResponse, kind: VisitKind) {
    const current = state.path ?? (kind === 'initial' ? undefined : listing.data?.path);
    client.setQueryData(folderKey(state, data.path), data);
    if (data.path !== current) {
      update((old) => ({
        ...old,
        path: data.path,
        searchQuery: '',
        scrollTop: 0,
        backStack:
          kind === 'back'
            ? old.backStack.slice(0, -1)
            : current
              ? [...old.backStack, current]
              : old.backStack,
        forwardStack:
          kind === 'forward'
            ? old.forwardStack.slice(0, -1)
            : kind === 'back' && current
              ? [...old.forwardStack, current]
              : [],
      }));
    }
    remember(data.path);
  }

  const initialize = useEffectEvent((data: HostEntriesResponse) => commit(data, 'initial'));
  useLayoutEffect(() => {
    if (!state.path && listing.data) initialize(listing.data);
  }, [state.path, listing.data]);
  useLayoutEffect(() => () => request.current?.abort(), []);

  async function visit(path: string | undefined, kind: VisitKind = 'new', allowFile = false) {
    request.current?.abort();
    const controller = new AbortController();
    request.current = controller;
    setFailure(undefined);
    setPending(true);
    const read = (target?: string) =>
      fetchHostEntries({ path: target, showHidden: state.showHidden }, controller.signal);
    try {
      let data: HostEntriesResponse;
      let file: { path: string; name: string } | undefined;
      try {
        data = await read(path);
      } catch (error) {
        if (
          !allowFile ||
          !path ||
          !(error instanceof FileBrowserApiError) ||
          error.code !== 'not_directory'
        )
          throw error;
        const { parent, name } = splitHostPath(path);
        if (!parent || !name) throw error;
        data = await read(parent);
        file = { path: `${data.path === '/' ? '' : data.path}/${name}`, name };
      }
      if (controller.signal.aborted) return;
      commit(data, kind);
      setEditingPath(false);
      if (file) onOpen(file.path, file.name);
    } catch (error) {
      if (!controller.signal.aborted)
        setFailure({
          error: error instanceof Error ? error : new Error(String(error)),
          path,
          kind,
          allowFile,
        });
    } finally {
      if (!controller.signal.aborted) setPending(false);
    }
  }

  // Discard the failed address and keep the last successfully committed folder.
  function cancelPath() {
    if (editingPath) {
      request.current?.abort();
      setPending(false);
    }
    setEditingPath(false);
    setFailure(undefined);
  }

  const goToWorkingDirectory = useEffectEvent(() => {
    if (registeredBase) void visit(registeredBase);
  });
  const previousRequest = useRef(workingDirectoryRequest);
  useLayoutEffect(() => {
    if (!exposed) return;
    if (previousRequest.current !== workingDirectoryRequest) goToWorkingDirectory();
    previousRequest.current = workingDirectoryRequest;
  }, [exposed, workingDirectoryRequest]);

  const directory = listing.data;
  const coverage = useMonitorInterest(
    exposed && directory?.path
      ? {
          ...monitorOwner(target),
          worktree_id: undefined,
          kind: 'listing',
          scope: 'host',
          path: directory.path,
        }
      : undefined,
  );
  const identity = directory?.path ?? '';
  useMonitorRead(
    identity,
    coverage.tick,
    listing.fetchStatus,
    () => void listing.refetch(),
    exposed,
  );
  const filter = state.searchOpen ? state.searchQuery.trim() : '';
  const prefix = useFileFilter(directory?.truncated ? filter : '');
  const filtered = useQuery({
    queryKey: folderKey(state, directory?.path, prefix),
    queryFn: ({ signal }) =>
      fetchHostEntries({ path: directory?.path, showHidden: state.showHidden, prefix }, signal),
    enabled: exposed && visible && !!directory?.truncated && !!prefix,
    staleTime: Infinity,
  });
  useMonitorRead(
    `${identity}:${prefix}`,
    prefix ? coverage.tick : 0,
    filtered.fetchStatus,
    () => void filtered.refetch(),
    exposed,
  );
  const waitingForFilter = !!directory?.truncated && !!filter && !filtered.data;
  const result = directory?.truncated && filter ? filtered.data : directory;
  const needle = filter.toLowerCase();
  const matches = result?.entries.filter(
    (entry) => result !== directory || !needle || entry.name.toLowerCase().includes(needle),
  );
  const entries =
    matches &&
    (['dir', 'file'] as const).flatMap((kind) => matches.filter((entry) => entry.kind === kind));
  function activate(entry: FileBrowserEntry) {
    if (entry.kind === 'dir') void visit(entry.abs_path);
    else onOpen(entry.abs_path, entry.name);
  }
  const navigation = useFileNavigation(
    filter &&
      !pending &&
      !failure &&
      !listing.error &&
      (!directory?.truncated || (prefix === filter && !filtered.error))
      ? entries
      : undefined,
    activate,
  );
  const folder = directory?.path ?? state.path;
  const shortcuts = [
    ...(registeredBase && registeredBase !== folder
      ? [
          {
            key: 'working',
            label: labels.workingDirectory,
            onClick: () => void visit(registeredBase),
          },
        ]
      : []),
    ...recent
      .filter((path) => path !== registeredBase)
      .map((path) => ({ key: path, label: path, onClick: () => void visit(path) })),
  ];
  const back = state.backStack.at(-1);
  const forward = state.forwardStack.at(-1);
  return (
    <>
      <div className="sf-files-nav">
        <IconButton
          label={labels.back}
          icon={<ArrowLeftOutlined />}
          disabled={!back || pending}
          onClick={() => void visit(back, 'back')}
        />
        <IconButton
          label={labels.forward}
          icon={<ArrowRightOutlined />}
          disabled={!forward || pending}
          onClick={() => void visit(forward, 'forward')}
        />
        <IconButton
          label={labels.up}
          icon={<ArrowUpOutlined />}
          disabled={!directory?.parent_path || pending}
          onClick={() => void visit(directory?.parent_path)}
        />
        <IconButton
          label={labels.home}
          icon={<HomeOutlined />}
          disabled={pending || (!!directory && folder === directory.home_path)}
          onClick={() => void visit(directory?.home_path)}
        />
        <Dropdown menu={{ items: shortcuts }} trigger={['click']} disabled={!shortcuts.length}>
          <Button size="small" type="text" aria-label={labels.recent} disabled={!shortcuts.length}>
            {labels.recent} <DownOutlined />
          </Button>
        </Dropdown>
      </div>
      {folder && (
        <PathBar
          key={folder}
          path={folder}
          showHidden={state.showHidden}
          editing={editingPath}
          onEdit={() => setEditingPath(true)}
          onCancel={cancelPath}
          onNavigate={(path) => {
            if (path !== folder) void visit(path);
          }}
          onSubmit={(path) => void visit(path, 'new', true)}
        />
      )}
      {!failure && state.searchOpen && (
        <FileFilter
          navigation={navigation}
          label={labels.filter}
          value={state.searchQuery}
          onChange={(searchQuery) => update((old) => ({ ...old, searchQuery, scrollTop: 0 }))}
          onClose={() =>
            update((old) => ({ ...old, searchOpen: false, searchQuery: '', scrollTop: 0 }))
          }
        />
      )}
      {listing.data && <ReadIssue query={listing} />}
      {filter && filtered.data && directory?.truncated && <ReadIssue query={filtered} />}
      {pending && !editingPath && <ListingLoading />}
      <FileScroll
        id={navigation.listId}
        label={labels.region}
        identity={`${folder ?? ''}:${filter}`}
        ready={!!result && !waitingForFilter && !failure && !(pending && editingPath)}
        position={state.scrollTop}
        onScroll={(scrollTop) => update((old) => ({ ...old, scrollTop }))}
      >
        {failure ? (
          <ListingError
            error={failure.error}
            retry={() => void visit(failure.path, failure.kind, failure.allowFile)}
          >
            {folder && (
              <Button size="small" onClick={cancelPath}>
                {labels.returnToFolder}
              </Button>
            )}
          </ListingError>
        ) : pending && editingPath ? (
          <ListingLoading />
        ) : listing.error && !listing.data ? (
          <ListingError error={listing.error} retry={() => void listing.refetch()} />
        ) : filter && filtered.error && !filtered.data && directory?.truncated ? (
          <ListingError error={filtered.error} retry={() => void filtered.refetch()} />
        ) : !result ? (
          <ListingLoading />
        ) : !entries?.length ? (
          <div className="sf-files-notice">
            {filter ? browserLabels.noMatches : browserLabels.empty}
          </div>
        ) : (
          entries.map((entry) => (
            <FileRow
              key={entry.path}
              entry={entry}
              active={activePath === entry.abs_path}
              registeredBase={registeredBase}
              targetId={navigation.targetId(entry)}
              onActivate={() => activate(entry)}
            />
          ))
        )}
        {!failure && !(pending && editingPath) && result?.truncated && (
          <div className="sf-files-notice">
            {filter ? browserLabels.matchesTruncated : browserLabels.listingTruncated}
          </div>
        )}
      </FileScroll>
    </>
  );
}
