import { useQuery } from '@tanstack/react-query';
import { Button } from 'antd';
import {
  FileBrowserApiError,
  fetchWorkspaceFileTree,
  searchWorkspaceFiles,
} from '../../api/client';
import type { FileBrowserEntry } from '../../api/types';
import { type WorkspaceTarget, workspaceTargetKey } from '../../api/types';
import type { ProjectFilesState } from '../../state/useFileBrowser';
import { treeDepthStyle } from '../ui/ActionRow';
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

/** Project browser copy and checkout errors that require switching scope. */
const labels = {
  search: 'Search project files',
  region: 'Project files',
  switchMode: 'Switch to File system',
  unavailable: 'This chat has no registered working directory.',
  truncated: 'Showing part of this folder',
};
const unavailableCodes = new Set(['no_working_directory', 'missing_directory', 'stale_checkout']);

/** Identifies checkout-wide failures, distinct from a missing or unreadable child folder. */
function checkoutUnavailable(error: unknown): error is FileBrowserApiError {
  return error instanceof FileBrowserApiError && !!error.code && unavailableCodes.has(error.code);
}

/** Offers the same recovery at the root and on lazy expansion. */
function UnavailableCheckout({ error, onSwitch }: { error: Error; onSwitch: () => void }) {
  return (
    <ListingError error={error}>
      <Button size="small" type="primary" onClick={onSwitch}>
        {labels.switchMode}
      </Button>
    </ListingError>
  );
}

/** Verified workspace context supplied to all Project rows. */
interface ProjectProps {
  /** Owner and checkout whose files are browsed. */
  target: WorkspaceTarget;
  /** Physical registered checkout path. */
  registeredBase?: string;
  /** Absolute path of the currently loaded preview. */
  activePath?: string;
  /** Persistent Project view state. */
  state: ProjectFilesState;
  update: (change: (state: ProjectFilesState) => ProjectFilesState) => void;
  onOpen: (path: string, name: string) => void;
  onSwitch: () => void;
}

/** Registered project requests can resolve their own root; chat browsing needs a registered base. */
export function canBrowseProjectFiles(target: WorkspaceTarget, registeredBase?: string) {
  return target.kind === 'project' || !!registeredBase;
}

/** Caches each explicitly expanded directory until the operator refreshes. */
function useProjectFolder({ target, state, registeredBase }: ProjectProps, path: string) {
  return useQuery({
    queryKey: ['projectFiles', workspaceTargetKey(target), path, state.includeIgnored],
    queryFn: ({ signal }) =>
      fetchWorkspaceFileTree(
        target,
        { path: path || undefined, includeIgnored: state.includeIgnored },
        signal,
      ),
    enabled: canBrowseProjectFiles(target, registeredBase),
    staleTime: Infinity,
    retry: false,
  });
}

/** Loads children only while their folder is expanded. */
function ProjectFolder({
  project,
  path,
  depth,
}: {
  project: ProjectProps;
  path: string;
  depth: number;
}) {
  const { data, error, refetch } = useProjectFolder(project, path);
  if (checkoutUnavailable(error))
    return <UnavailableCheckout error={error} onSwitch={project.onSwitch} />;
  if (error) return <ListingError error={error} retry={() => void refetch()} />;
  if (!data) return <ListingLoading />;
  return (
    <ProjectRows
      project={project}
      entries={data.entries}
      depth={depth}
      truncated={data.truncated}
    />
  );
}

/** Renders server-ordered tree entries; opening a folder never opens a preview. */
function ProjectRows({
  project,
  entries,
  depth,
  truncated,
}: {
  project: ProjectProps;
  entries: FileBrowserEntry[];
  depth: number;
  truncated: boolean;
}) {
  if (!entries.length)
    return (
      <div
        className={depth ? 'sf-files-notice sf-files-branch-notice' : 'sf-files-notice'}
        style={depth ? treeDepthStyle(depth) : undefined}
      >
        {browserLabels.empty}
      </div>
    );
  return (
    <>
      {entries.map((entry) => {
        const expanded = entry.kind === 'dir' ? project.state.expanded.has(entry.path) : undefined;
        return (
          <div key={entry.path}>
            <FileRow
              entry={entry}
              depth={depth}
              expanded={expanded}
              active={project.activePath === entry.abs_path}
              registeredBase={project.registeredBase}
              onActivate={() => {
                if (entry.kind === 'file') {
                  project.onOpen(entry.path, entry.name);
                  return;
                }
                project.update((old) => {
                  const next = new Set(old.expanded);
                  if (next.has(entry.path)) next.delete(entry.path);
                  else next.add(entry.path);
                  return { ...old, expanded: next };
                });
              }}
            />
            {expanded && <ProjectFolder project={project} path={entry.path} depth={depth + 1} />}
          </div>
        );
      })}
      {truncated && <div className="sf-files-notice">{labels.truncated}</div>}
    </>
  );
}

/** Keeps tree and ranked search positions separate so clearing Search restores the tree. */
export function ProjectTree(project: ProjectProps) {
  const { target, registeredBase, state, update, onSwitch, onOpen, activePath } = project;
  const root = useProjectFolder(project, '');
  const input = state.searchOpen ? state.searchQuery.trim() : '';
  const query = useFileFilter(input);
  const search = useQuery({
    queryKey: ['projectSearch', workspaceTargetKey(target), query, state.includeIgnored],
    queryFn: ({ signal }) =>
      searchWorkspaceFiles(target, { q: query, includeIgnored: state.includeIgnored }, signal),
    enabled: !!query && !!root.data && !root.error,
    staleTime: Infinity,
    retry: false,
  });
  function activate(entry: FileBrowserEntry) {
    if (entry.kind === 'file') return onOpen(entry.path, entry.name);
    update((old) => {
      const next = new Set(old.expanded);
      const parts = entry.path.split('/');
      for (let i = 1; i <= parts.length; i++) next.add(parts.slice(0, i).join('/'));
      return { ...old, expanded: next, searchQuery: '' };
    });
  }
  const navigation = useFileNavigation(
    input && input === query && !root.error && !search.error ? search.data?.entries : undefined,
    activate,
  );
  const blocked = [root.error, input ? search.error : null].find(checkoutUnavailable);
  if (!canBrowseProjectFiles(target, registeredBase) || blocked)
    return (
      <UnavailableCheckout error={blocked ?? new Error(labels.unavailable)} onSwitch={onSwitch} />
    );
  const directory = root.data?.root_path ?? registeredBase;
  if (!directory)
    return root.error ? (
      <ListingError error={root.error} retry={() => void root.refetch()} />
    ) : (
      <ListingLoading />
    );
  const searchReady = !!query && !!search.data;
  const treeReady = !!root.data && !root.error;
  const error = root.error ?? (input ? search.error : null);
  const folderName = directory.split('/').filter(Boolean).at(-1) ?? directory;
  return (
    <>
      <div className="sf-files-root">
        <FileRow
          entry={{ kind: 'dir', name: folderName, path: '', abs_path: directory }}
          folderOpen
          registeredBase={registeredBase}
        />
      </div>
      {state.searchOpen && (
        <FileFilter
          navigation={navigation}
          label={labels.search}
          value={state.searchQuery}
          onChange={(searchQuery) => update((old) => ({ ...old, searchQuery, searchScrollTop: 0 }))}
          onClose={() =>
            update((old) => ({ ...old, searchOpen: false, searchQuery: '', searchScrollTop: 0 }))
          }
        />
      )}
      <FileScroll
        id={navigation.listId}
        label={labels.region}
        identity={input ? `search:${query}` : 'tree'}
        ready={!error && (input ? searchReady : treeReady)}
        position={input ? state.searchScrollTop : state.treeScrollTop}
        onScroll={(position) =>
          update((old) =>
            input ? { ...old, searchScrollTop: position } : { ...old, treeScrollTop: position },
          )
        }
      >
        {error ? (
          <ListingError
            error={error}
            retry={() => void (root.error ? root.refetch() : search.refetch())}
          />
        ) : input ? (
          !searchReady ? (
            <ListingLoading />
          ) : (
            <>
              {search.data?.entries.length ? (
                search.data.entries.map((entry) => (
                  <FileRow
                    key={entry.path}
                    entry={entry}
                    parent={entry.path.slice(0, entry.path.lastIndexOf('/') + 1)}
                    registeredBase={registeredBase}
                    active={activePath === entry.abs_path}
                    targetId={navigation.targetId(entry)}
                    onActivate={() => activate(entry)}
                  />
                ))
              ) : (
                <div className="sf-files-notice" role="status">
                  {browserLabels.noMatches}
                </div>
              )}
              {search.data?.truncated && (
                <div className="sf-files-notice" role="status">
                  {browserLabels.matchesTruncated}
                </div>
              )}
            </>
          )
        ) : root.data ? (
          <ProjectRows
            project={project}
            entries={root.data.entries}
            depth={0}
            truncated={root.data.truncated}
          />
        ) : (
          <ListingLoading />
        )}
      </FileScroll>
    </>
  );
}
