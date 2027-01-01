import { DownOutlined, MoreOutlined, ReloadOutlined, SearchOutlined } from '@ant-design/icons';
import { useIsFetching, useQueryClient } from '@tanstack/react-query';
import { Button, Dropdown, type MenuProps } from 'antd';
import { useEffect, useEffectEvent, useLayoutEffect, useRef, useState } from 'react';
import { type WorkspaceTarget, workspaceTargetKey } from '../../api/types';
import type {
  FileBrowserMode,
  HostFilesState,
  ProjectFilesState,
  WorkspaceFilesState,
} from '../../state/useFileBrowser';
import { monitorOwner, useMonitorConnected } from '../../state/useLiveWorkspace';
import { useWorkspaceVisible } from '../../state/workspaceVisibility';
import { IconButton } from '../ui/ViewHeader';
import { CoverageNotice } from './CoverageNotice';
import { HostBrowser } from './HostBrowser';
import { canBrowseProjectFiles, ProjectTree } from './ProjectTree';

/** Two file browsing modes and their inspector toolbar actions. */
const labels = {
  project: 'Project',
  filesystem: 'File system',
  search: 'Search',
  refresh: 'Refresh',
  options: 'More options',
  collapse: 'Collapse all folders',
  hidden: 'Show hidden files',
  chatDirectory: 'Go to chat working directory',
  workingDirectory: 'Go to working directory',
};

/** Independent file lists, navigation state, and capabilities for the selected checkout. */
interface FilesPaneProps {
  /** Checkout whose Files tab is selected. */
  target: WorkspaceTarget;
  /** Whether the Inspector exposes the browser and its automatic reads. */
  exposed: boolean;
  /** Whether file decoration applies to this workspace. */
  git: boolean;
  /** Physical registered checkout path, when present. */
  registeredBase?: string;
  /** Absolute path of the currently loaded preview. */
  activePath?: string;
  /** Persistent state for the two browser modes. */
  state: WorkspaceFilesState;
  /** Updates the active workspace's file browser preferences. */
  update: (change: (state: WorkspaceFilesState) => WorkspaceFilesState) => void;
  /** Recent host-folder shortcuts. */
  recent: string[];
  remember: (path: string) => void;
  onOpen: (scope: 'project' | 'host', path: string, name: string) => void;
}

/** Right inspector showing the selected browser and refreshing active listings in place. */
export function FilesPane({
  target,
  exposed,
  git,
  registeredBase,
  activePath,
  state,
  update,
  recent,
  remember,
  onOpen,
}: FilesPaneProps) {
  const queryClient = useQueryClient();
  const [workingDirectoryRequest, setWorkingDirectoryRequest] = useState(0);
  const project = state.mode === 'project';
  const visible = project ? state.project : state.host;
  const projectUnavailable = project && !canBrowseProjectFiles(target, registeredBase);
  const targetKey = workspaceTargetKey(target);
  const fetchingProjectTree = useIsFetching({ queryKey: ['projectFiles', targetKey] });
  const fetchingProjectSearch = useIsFetching({ queryKey: ['projectSearch', targetKey] });
  const fetchingHost = useIsFetching({ queryKey: ['hostFiles'] });
  const refreshing = project ? fetchingProjectTree + fetchingProjectSearch > 0 : fetchingHost > 0;
  const setMode = (mode: FileBrowserMode) => update((old) => ({ ...old, mode }));
  const updateProject = (change: (old: ProjectFilesState) => ProjectFilesState) =>
    update((old) => ({ ...old, project: change(old.project) }));
  const updateHost = (change: (old: HostFilesState) => HostFilesState) =>
    update((old) => ({ ...old, host: change(old.host) }));
  const toggleSearch = () => {
    const toggle = <T extends ProjectFilesState | HostFilesState>(old: T): T => ({
      ...old,
      searchOpen: !old.searchOpen,
      searchQuery: '',
    });
    if (project) updateProject(toggle);
    else updateHost(toggle);
  };
  const refreshVisible = () => {
    // Refetch active queries in place so expanded branches and scroll position remain mounted.
    if (project) {
      void queryClient.invalidateQueries({
        queryKey: ['projectFiles', targetKey],
        refetchType: 'active',
      });
      void queryClient.invalidateQueries({
        queryKey: ['projectSearch', targetKey],
        refetchType: 'active',
      });
      void queryClient.invalidateQueries({ queryKey: ['fileDecorations', targetKey] });
    } else {
      void queryClient.invalidateQueries({
        queryKey: ['hostFiles'],
        refetchType: 'active',
      });
    }
  };
  const connected = useMonitorConnected();
  const workspaceShown = useWorkspaceVisible();
  const active = exposed && workspaceShown;
  const covered = useRef(false);
  const readOnReveal = useEffectEvent(refreshVisible);
  useEffect(() => {
    if (!exposed) covered.current = true;
    if (!active || !covered.current) return;
    covered.current = false;
    // Connected views receive a fresh admission hint; legacy streams need a local refresh.
    if (!connected) readOnReveal();
  }, [active, connected, exposed]);
  useLayoutEffect(() => {
    if (exposed) return;
    // These are the Inspector's queries, never the independent center viewer.
    for (const key of [
      ['projectFiles', targetKey],
      ['projectSearch', targetKey],
      ['fileDecorations', targetKey],
      ['hostFiles'],
    ])
      void queryClient.cancelQueries({ queryKey: key });
  }, [exposed, queryClient, targetKey]);
  const options: MenuProps = project
    ? {
        items: [
          {
            key: 'collapse',
            label: labels.collapse,
            disabled: !state.project.expanded.size,
            onClick: () =>
              updateProject((old) => ({
                ...old,
                expanded: new Set<string>(),
                pendingReveal: undefined,
              })),
          },
        ],
      }
    : {
        selectable: true,
        selectedKeys: state.host.showHidden ? ['hidden'] : [],
        items: [
          {
            key: 'hidden',
            label: labels.hidden,
            onClick: () => updateHost((old) => ({ ...old, showHidden: !old.showHidden })),
          },
          ...(registeredBase
            ? [
                {
                  key: 'working',
                  label: target.kind === 'task' ? labels.chatDirectory : labels.workingDirectory,
                  onClick: () => setWorkingDirectoryRequest((old) => old + 1),
                },
              ]
            : []),
        ],
      };
  const owner = monitorOwner(target);
  const coverage = (
    <CoverageNotice
      refresh={refreshVisible}
      matches={(interest) =>
        interest.task_id === owner.task_id &&
        interest.project_key === owner.project_key &&
        (project
          ? interest.scope !== 'host' &&
            interest.worktree_id === owner.worktree_id &&
            interest.worktree_path === owner.worktree_path &&
            interest.session_id === owner.session_id
          : interest.scope === 'host') &&
        (interest.kind === 'listing' || interest.kind === 'search' || interest.kind === 'git')
      }
    />
  );
  return (
    <div className="sf-files">
      <div className="sf-files-toolbar">
        <Dropdown
          trigger={['click']}
          menu={{
            selectable: true,
            selectedKeys: [state.mode],
            items: [
              { key: 'project', label: labels.project, onClick: () => setMode('project') },
              { key: 'filesystem', label: labels.filesystem, onClick: () => setMode('filesystem') },
            ],
          }}
        >
          <Button size="small" type="text" aria-label={labels[state.mode]}>
            {labels[state.mode]} <DownOutlined />
          </Button>
        </Dropdown>
        <div className="sf-files-tools">
          <IconButton
            label={labels.search}
            icon={<SearchOutlined />}
            aria-pressed={visible.searchOpen}
            disabled={projectUnavailable}
            onClick={toggleSearch}
          />
          <IconButton
            label={labels.refresh}
            icon={<ReloadOutlined />}
            loading={refreshing}
            disabled={projectUnavailable}
            onClick={refreshVisible}
          />
          <Dropdown trigger={['click']} placement="bottomRight" menu={options}>
            <IconButton label={labels.options} icon={<MoreOutlined />} />
          </Dropdown>
        </div>
      </div>
      {!project && coverage}
      {project ? (
        <ProjectTree
          coverage={coverage}
          target={target}
          exposed={exposed}
          git={git}
          registeredBase={registeredBase}
          state={state.project}
          update={updateProject}
          onSwitch={() => setMode('filesystem')}
          activePath={activePath}
          onOpen={(path, name) => onOpen('project', path, name)}
        />
      ) : (
        <HostBrowser
          target={target}
          exposed={exposed}
          registeredBase={registeredBase}
          state={state.host}
          activePath={activePath}
          update={updateHost}
          recent={recent}
          remember={remember}
          workingDirectoryRequest={workingDirectoryRequest}
          onOpen={(path, name) => onOpen('host', path, name)}
        />
      )}
    </div>
  );
}
