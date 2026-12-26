import { useQuery } from '@tanstack/react-query';
import { Button } from 'antd';
import { FileBrowserApiError, fetchTaskFileTree, searchTaskFiles } from '../../api/client';
import type { FileBrowserEntry } from '../../api/types';
import type { ProjectFilesState } from '../../state/useFileBrowser';
import {
  browserLabels,
  FileFilter,
  FileRow,
  FileScroll,
  ListingError,
  ListingLoading,
  treeRowInset,
  useFileFilter,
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

/** Identifies task-wide failures, distinct from a missing or unreadable child folder. */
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

/** Registered task context supplied to all Project rows. */
interface ProjectProps {
  /** Task whose registered checkout is browsed. */
  taskId: string;
  /** Physical registered checkout path. */
  registeredBase?: string;
  /** Absolute path of the currently loaded preview. */
  activePath?: string;
  /** Persistent Project view state. */
  state: ProjectFilesState;
  update: (change: (state: ProjectFilesState) => ProjectFilesState) => void;
  onInsertReference?: (reference: string) => void;
  onOpen: (path: string, name: string) => void;
  onSwitch: () => void;
}

/** Caches each explicitly expanded directory until the operator refreshes. */
function useProjectFolder({ taskId, state, registeredBase }: ProjectProps, path: string) {
  return useQuery({
    queryKey: ['projectFiles', taskId, path, state.includeIgnored, state.refreshNonce],
    queryFn: ({ signal }) =>
      fetchTaskFileTree(
        taskId,
        { path: path || undefined, includeIgnored: state.includeIgnored },
        signal,
      ),
    enabled: !!registeredBase,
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
        style={{ marginInlineStart: depth ? treeRowInset(depth) : undefined }}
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
              onInsertReference={project.onInsertReference}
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
  const { taskId, registeredBase, state, update, onSwitch, onOpen, onInsertReference, activePath } =
    project;
  const root = useProjectFolder(project, '');
  const input = state.searchOpen ? state.searchQuery.trim() : '';
  const query = useFileFilter(input);
  const search = useQuery({
    queryKey: ['projectSearch', taskId, query, state.includeIgnored, state.refreshNonce],
    queryFn: ({ signal }) =>
      searchTaskFiles(taskId, { q: query, includeIgnored: state.includeIgnored }, signal),
    enabled: !!registeredBase && !!query && !!root.data && !root.error,
    staleTime: Infinity,
    retry: false,
  });
  const blocked = [root.error, input ? search.error : null].find(checkoutUnavailable);
  if (!registeredBase || blocked)
    return (
      <UnavailableCheckout error={blocked ?? new Error(labels.unavailable)} onSwitch={onSwitch} />
    );
  const directory = root.data?.root_path ?? registeredBase;
  const searchReady = !!query && !!search.data;
  const treeReady = !!root.data && !root.error;
  const error = root.error ?? (input ? search.error : null);
  const folderName = directory.split('/').filter(Boolean).at(-1) ?? directory;
  return (
    <>
      <div className="sf-files-root">
        <FileRow
          entry={{ kind: 'dir', name: folderName, path: '', abs_path: directory }}
          registeredBase={registeredBase}
          onInsertReference={onInsertReference}
        />
      </div>
      {state.searchOpen && (
        <FileFilter
          label={labels.search}
          value={state.searchQuery}
          onChange={(searchQuery) => update((old) => ({ ...old, searchQuery, searchScrollTop: 0 }))}
          onClose={() =>
            update((old) => ({ ...old, searchOpen: false, searchQuery: '', searchScrollTop: 0 }))
          }
        />
      )}
      <FileScroll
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
                    onInsertReference={onInsertReference}
                    active={activePath === entry.abs_path}
                    onActivate={
                      entry.kind === 'file'
                        ? () => onOpen(entry.path, entry.name)
                        : () => {
                            update((old) => {
                              const next = new Set(old.expanded);
                              const parts = entry.path.split('/');
                              for (let i = 1; i <= parts.length; i++)
                                next.add(parts.slice(0, i).join('/'));
                              return { ...old, expanded: next, searchQuery: '' };
                            });
                          }
                    }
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
