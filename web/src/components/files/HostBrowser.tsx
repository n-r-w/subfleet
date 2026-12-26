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
import type { HostEntriesResponse } from '../../api/types';
import type { HostFilesState } from '../../state/useFileBrowser';
import { IconButton } from '../ui/ViewHeader';
import {
  browserLabels,
  FileFilter,
  FileRow,
  FileScroll,
  ListingError,
  ListingLoading,
  useFileFilter,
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
};

/** Host navigation state and browser callbacks for one chat. */
interface HostProps {
  /** Initial folder and relative reference base, if the chat is registered. */
  registeredBase?: string;
  /** Absolute path of the currently loaded preview. */
  activePath?: string;
  /** Persistent File system mode state. */
  state: HostFilesState;
  update: (change: (state: HostFilesState) => HostFilesState) => void;
  /** Recently visited host folders in newest-first order. */
  recent: string[];
  remember: (path: string) => void;
  onOpen: (path: string, name: string) => void;
  onInsertReference?: (reference: string) => void;
  /** Explicit request to visit the registered directory from the toolbar. */
  workingDirectoryRequest: number;
}

/** Host directory key includes all filters and manual refresh identity. */
const folderKey = (state: HostFilesState, path?: string, prefix?: string) =>
  ['hostFiles', path, state.showHidden, state.refreshNonce, prefix] as const;

/** History handling for ordinary navigation and traversal of existing entries. */
type VisitKind = 'new' | 'back' | 'forward' | 'initial';

/** Browses one host directory, committing only successfully resolved paths to history. */
export function HostBrowser({
  registeredBase,
  activePath,
  state,
  update,
  recent,
  remember,
  onOpen,
  onInsertReference,
  workingDirectoryRequest,
}: HostProps) {
  const client = useQueryClient();
  const request = useRef<AbortController>(undefined);
  const [pending, setPending] = useState(false);
  const [failure, setFailure] = useState<{ error: Error; retry: () => void }>();
  const initialPath = state.path ?? registeredBase;
  const listing = useQuery({
    queryKey: folderKey(state, initialPath),
    queryFn: async ({ signal }) => {
      const read = (path?: string) =>
        fetchHostEntries({ path, showHidden: state.showHidden }, signal);
      try {
        return await read(initialPath);
      } catch (error) {
        if (signal.aborted || state.path || !registeredBase) throw error;
        return read();
      }
    },
    staleTime: Infinity,
    retry: false,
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
      if (controller.signal.aborted) return false;
      commit(data, kind);
      if (file) onOpen(file.path, file.name);
      return true;
    } catch (error) {
      if (!controller.signal.aborted)
        setFailure({
          error: error instanceof Error ? error : new Error(String(error)),
          retry: () => void visit(path, kind, allowFile),
        });
      return false;
    } finally {
      if (!controller.signal.aborted) setPending(false);
    }
  }

  const goToWorkingDirectory = useEffectEvent(() => {
    if (registeredBase) void visit(registeredBase);
  });
  const previousRequest = useRef(workingDirectoryRequest);
  useLayoutEffect(() => {
    if (previousRequest.current !== workingDirectoryRequest) goToWorkingDirectory();
    previousRequest.current = workingDirectoryRequest;
  }, [workingDirectoryRequest]);

  const directory = listing.data;
  const filter = state.searchOpen ? state.searchQuery.trim() : '';
  const prefix = useFileFilter(directory?.truncated ? filter : '');
  const filtered = useQuery({
    queryKey: folderKey(state, directory?.path, prefix),
    queryFn: ({ signal }) =>
      fetchHostEntries({ path: directory?.path, showHidden: state.showHidden, prefix }, signal),
    enabled: !!directory?.truncated && !!prefix,
    staleTime: Infinity,
    retry: false,
  });
  const waitingForFilter = !!directory?.truncated && !!filter && !filtered.data;
  const result = directory?.truncated && filter ? filtered.data : directory;
  const needle = filter.toLowerCase();
  const entries = result?.entries.filter(
    (entry) => result !== directory || !needle || entry.name.toLowerCase().includes(needle),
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
          onNavigate={(path) => {
            if (path !== folder) void visit(path);
          }}
          onSubmit={(path) => visit(path, 'new', true)}
        />
      )}
      {state.searchOpen && (
        <FileFilter
          label={labels.filter}
          value={state.searchQuery}
          onChange={(searchQuery) => update((old) => ({ ...old, searchQuery, scrollTop: 0 }))}
          onClose={() =>
            update((old) => ({ ...old, searchOpen: false, searchQuery: '', scrollTop: 0 }))
          }
        />
      )}
      {failure && <ListingError error={failure.error} retry={failure.retry} />}
      {pending && <ListingLoading />}
      <FileScroll
        label="Host files"
        identity={`${folder ?? ''}:${filter}`}
        ready={!!result && !waitingForFilter}
        position={state.scrollTop}
        onScroll={(scrollTop) => update((old) => ({ ...old, scrollTop }))}
      >
        {listing.error ? (
          <ListingError error={listing.error} retry={() => void listing.refetch()} />
        ) : filter && filtered.error && directory?.truncated ? (
          <ListingError error={filtered.error} retry={() => void filtered.refetch()} />
        ) : !result ? (
          <ListingLoading />
        ) : !entries?.length ? (
          <div className="sf-files-notice">
            {filter ? browserLabels.noMatches : browserLabels.empty}
          </div>
        ) : (
          (['dir', 'file'] as const).flatMap((kind) =>
            entries
              .filter((entry) => entry.kind === kind)
              .map((entry) => (
                <FileRow
                  key={entry.path}
                  entry={entry}
                  active={activePath === entry.abs_path}
                  registeredBase={registeredBase}
                  onInsertReference={onInsertReference}
                  onActivate={() =>
                    entry.kind === 'dir'
                      ? void visit(entry.abs_path)
                      : onOpen(entry.abs_path, entry.name)
                  }
                />
              )),
          )
        )}
        {result?.truncated && (
          <div className="sf-files-notice">
            {filter ? browserLabels.matchesTruncated : browserLabels.listingTruncated}
          </div>
        )}
      </FileScroll>
    </>
  );
}
