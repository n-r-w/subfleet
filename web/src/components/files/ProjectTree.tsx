import { Button } from 'antd';
import type { ReactNode } from 'react';
import {
  FileBrowserApiError,
  fetchWorkspaceFileTree,
  searchWorkspaceFiles,
} from '../../api/client';
import type { FileBrowserEntry } from '../../api/types';
import { type WorkspaceTarget, workspaceTargetKey } from '../../api/types';
import type { ProjectFilesState } from '../../state/useFileBrowser';
import { monitorOwner, useMonitorInterest } from '../../state/useLiveWorkspace';
import { treeDepthStyle } from '../ui/ActionRow';
import { CheckoutDiagnostic, checkoutMessage, noWorkingDirectory } from '../ui/CheckoutDiagnostic';
import { ReadIssue } from '../ui/ReadIssue';
import { DecorationNotice } from './CoverageNotice';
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
import {
  type Membership,
  useDecorationIssues,
  useFileDecorations,
  useMembership,
} from './monitorFiles';

/** Project browser copy and checkout errors that require switching scope. */
const labels = {
  search: 'Search project files',
  region: 'Project files',
  switchMode: 'Switch to File system',
  truncated: 'Showing part of this folder',
};

/** Identifies checkout-wide failures, distinct from a missing or unreadable child folder. */
function checkoutUnavailable(error: unknown): error is FileBrowserApiError {
  return error instanceof FileBrowserApiError && !!checkoutMessage(error.code);
}

/** Offers the same recovery at the root and on lazy expansion. */
function UnavailableCheckout({ error, onSwitch }: { error: Error; onSwitch: () => void }) {
  return (
    <div className="sf-files-notice sf-files-checkout-error" role="alert">
      <CheckoutDiagnostic
        code={error instanceof FileBrowserApiError ? error.code : undefined}
        message={error.message}
      />
      <Button size="small" type="default" onClick={onSwitch}>
        {labels.switchMode}
      </Button>
    </div>
  );
}

/** Verified workspace context supplied to all Project rows. */
interface ProjectProps {
  /** Live recovery is redundant while the checkout itself is unavailable. */
  coverage: ReactNode;
  /** Owner and checkout whose files are browsed. */
  target: WorkspaceTarget;
  /** Whether the verified Files owner has Git checkout controls. */
  git: boolean;
  /** Whether the Inspector exposes the Project browser. */
  exposed: boolean;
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
  return target.kind === 'project' || target.worktreePath !== undefined || !!registeredBase;
}

/** Caches each explicitly expanded directory until the operator refreshes. */
function useProjectFolder(
  { target, registeredBase, exposed }: ProjectProps,
  path: string,
  watch = true,
) {
  const available = canBrowseProjectFiles(target, registeredBase);
  const coverage = useMonitorInterest(
    exposed && watch && available
      ? { ...monitorOwner(target), kind: 'listing', scope: 'project', path }
      : undefined,
  );
  return useMembership(
    ['projectFiles', workspaceTargetKey(target), path],
    exposed && available,
    coverage.tick,
    (signal) =>
      fetchWorkspaceFileTree(
        target,
        { path: path || undefined, includeIgnored: true, membershipOnly: true },
        signal,
      ),
  );
}

/** Loads children only while their folder is expanded. */
function ProjectFolder({
  project,
  path,
  depth,
  gitTick,
}: {
  project: ProjectProps;
  path: string;
  depth: number;
  /** Git refresh generation inherited from the project tree. */
  gitTick: number;
}) {
  const folder = useProjectFolder(project, path);
  const { data, error, refetch, snapshot } = folder;
  if (checkoutUnavailable(error))
    return <UnavailableCheckout error={error} onSwitch={project.onSwitch} />;
  if (error && !data) return <ListingError error={error} retry={() => void refetch()} />;
  if (!data) return <ListingLoading />;
  return (
    <>
      <ReadIssue query={folder} />
      <ProjectRows
        project={project}
        entries={data.entries}
        depth={depth}
        truncated={data.truncated}
        membership={snapshot}
        gitTick={gitTick}
      />
    </>
  );
}

/** Renders server-ordered tree entries; opening a folder never opens a preview. */
function ProjectRows({
  project,
  entries,
  depth,
  truncated,
  membership,
  gitTick,
}: {
  project: ProjectProps;
  entries: FileBrowserEntry[];
  depth: number;
  truncated: boolean;
  /** Listing snapshot that admitted these paths and its refresh source. */
  membership: Membership<unknown> | undefined;
  /** Git refresh generation, independent of listing refreshes. */
  gitTick: number;
}) {
  const decorations = useFileDecorations(
    project.target,
    project.git && project.exposed,
    entries,
    membership,
    gitTick,
  );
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
        const active = project.state.selectedPath
          ? project.state.selectedPath === entry.path
          : project.activePath === entry.abs_path;
        const pending =
          project.state.pendingReveal?.path === entry.path
            ? project.state.pendingReveal
            : undefined;
        return (
          <div
            key={entry.path}
            ref={
              pending
                ? (node) => {
                    if (!node) return;
                    node.scrollIntoView?.({ block: 'center' });
                    const scroller = node.closest('.sf-files-scroll');
                    const scrollTop =
                      scroller instanceof HTMLElement ? scroller.scrollTop : undefined;
                    project.update((old) =>
                      old.pendingReveal === pending
                        ? {
                            ...old,
                            pendingReveal: undefined,
                            treeScrollTop: scrollTop ?? old.treeScrollTop,
                          }
                        : old,
                    );
                  }
                : undefined
            }
          >
            <FileRow
              entry={entry}
              decoration={decorations?.get(entry.path)}
              decorationSlot={project.git}
              depth={depth}
              expanded={expanded}
              active={active}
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
                  return { ...old, expanded: next, pendingReveal: undefined };
                });
              }}
            />
            {expanded && (
              <ProjectFolder
                project={project}
                path={entry.path}
                depth={depth + 1}
                gitTick={gitTick}
              />
            )}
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
  const input = state.searchOpen ? state.searchQuery.trim() : '';
  const query = useFileFilter(input);
  const root = useProjectFolder(project, '', !input);
  const available = canBrowseProjectFiles(target, registeredBase);
  const git = useMonitorInterest(
    project.exposed && project.git && available
      ? { ...monitorOwner(target), kind: 'git' }
      : undefined,
  );
  const watchingSearch = project.exposed && !!input && !!query && !!root.data && !root.error;
  const searchCoverage = useMonitorInterest(
    watchingSearch ? { ...monitorOwner(target), kind: 'search' } : undefined,
  );
  const search = useMembership(
    ['projectSearch', workspaceTargetKey(target), query],
    watchingSearch,
    watchingSearch ? searchCoverage.tick : 0,
    (signal) =>
      searchWorkspaceFiles(
        target,
        { q: query, includeIgnored: true, membershipOnly: true },
        signal,
      ),
  );
  const searchDecorations = useFileDecorations(
    target,
    project.git && watchingSearch,
    search.data?.entries,
    search.snapshot,
    git.tick,
  );
  const decorationIssues = useDecorationIssues(target);
  function activate(entry: FileBrowserEntry) {
    if (entry.kind === 'file') return onOpen(entry.path, entry.name);
    update((old) => {
      const next = new Set(old.expanded);
      const parts = entry.path.split('/');
      for (let i = 1; i <= parts.length; i++) next.add(parts.slice(0, i).join('/'));
      return { ...old, expanded: next, searchQuery: '', pendingReveal: undefined };
    });
  }
  const navigation = useFileNavigation(
    input && input === query && !root.error && !search.error ? search.data?.entries : undefined,
    activate,
  );
  const blocked = [root.error, input ? search.error : null].find(checkoutUnavailable);
  if (!canBrowseProjectFiles(target, registeredBase) || blocked)
    return (
      <UnavailableCheckout error={blocked ?? new Error(noWorkingDirectory)} onSwitch={onSwitch} />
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
  const error = (!root.data && root.error) || (input && !search.data ? search.error : null);
  const folderName = directory.split('/').filter(Boolean).at(-1) ?? directory;
  return (
    <>
      {project.coverage}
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
          onChange={(searchQuery) =>
            update((old) => ({
              ...old,
              searchQuery,
              searchScrollTop: 0,
              pendingReveal: undefined,
            }))
          }
          onClose={() =>
            update((old) => ({
              ...old,
              searchOpen: false,
              searchQuery: '',
              searchScrollTop: 0,
              pendingReveal: undefined,
            }))
          }
        />
      )}
      {root.data && <ReadIssue query={root} />}
      {input && search.data && <ReadIssue query={search} />}
      <DecorationNotice {...decorationIssues} />
      <FileScroll
        id={navigation.listId}
        label={labels.region}
        identity={input ? `search:${query}` : 'tree'}
        ready={!error && (input ? searchReady : treeReady)}
        position={input ? state.searchScrollTop : state.treeScrollTop}
        suspendRestore={!input && !!state.pendingReveal}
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
                    decoration={searchDecorations?.get(entry.path)}
                    decorationSlot={project.git}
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
            membership={root.snapshot}
            gitTick={git.tick}
          />
        ) : (
          <ListingLoading />
        )}
      </FileScroll>
    </>
  );
}
