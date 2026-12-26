import { DownOutlined, MoreOutlined, ReloadOutlined, SearchOutlined } from '@ant-design/icons';
import { Button, Dropdown, type MenuProps } from 'antd';
import { useState } from 'react';
import type {
  ChatFilesState,
  FileBrowserMode,
  HostFilesState,
  ProjectFilesState,
} from '../../state/useFileBrowser';
import { IconButton } from '../ui/ViewHeader';
import { HostBrowser } from './HostBrowser';
import { ProjectTree } from './ProjectTree';

/** Two file browsing modes and their inspector toolbar actions. */
const labels = {
  project: 'Project',
  filesystem: 'File system',
  search: 'Search',
  refresh: 'Refresh',
  options: 'More options',
  ignored: 'Show Git-ignored files',
  collapse: 'Collapse all folders',
  hidden: 'Show hidden files',
  workingDirectory: 'Go to chat working directory',
};

/** Independent file lists, navigation state, and capabilities for the current chat. */
interface FilesPaneProps {
  /** Task whose Files tab is selected. */
  taskId: string;
  /** Physical registered checkout path, when present. */
  registeredBase?: string;
  /** Absolute path of the currently loaded preview. */
  activePath?: string;
  /** Persistent state for the two browser modes. */
  state: ChatFilesState;
  update: (change: (state: ChatFilesState) => ChatFilesState) => void;
  /** Recent host-folder shortcuts. */
  recent: string[];
  remember: (path: string) => void;
  onOpen: (scope: 'project' | 'host', path: string, name: string) => void;
  onInsertReference?: (reference: string) => void;
}

/** Right inspector showing the selected browser without changing the center preview. */
export function FilesPane({
  taskId,
  registeredBase,
  activePath,
  state,
  update,
  recent,
  remember,
  onOpen,
  onInsertReference,
}: FilesPaneProps) {
  const [workingDirectoryRequest, setWorkingDirectoryRequest] = useState(0);
  const project = state.mode === 'project';
  const visible = project ? state.project : state.host;
  const setMode = (mode: FileBrowserMode) => update((old) => ({ ...old, mode }));
  const updateProject = (change: (old: ProjectFilesState) => ProjectFilesState) =>
    update((old) => ({ ...old, project: change(old.project) }));
  const updateHost = (change: (old: HostFilesState) => HostFilesState) =>
    update((old) => ({ ...old, host: change(old.host) }));
  const changeVisible = (action: 'search' | 'refresh') => {
    const change = <T extends ProjectFilesState | HostFilesState>(old: T): T =>
      action === 'refresh'
        ? { ...old, refreshNonce: old.refreshNonce + 1 }
        : { ...old, searchOpen: !old.searchOpen, searchQuery: '' };
    if (project) updateProject(change);
    else updateHost(change);
  };
  const options: MenuProps = project
    ? {
        selectable: true,
        selectedKeys: state.project.includeIgnored ? ['ignored'] : [],
        items: [
          {
            key: 'ignored',
            label: labels.ignored,
            onClick: () =>
              updateProject((old) => ({ ...old, includeIgnored: !old.includeIgnored })),
          },
          {
            key: 'collapse',
            label: labels.collapse,
            disabled: !state.project.expanded.size,
            onClick: () => updateProject((old) => ({ ...old, expanded: new Set<string>() })),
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
                  label: labels.workingDirectory,
                  onClick: () => setWorkingDirectoryRequest((old) => old + 1),
                },
              ]
            : []),
        ],
      };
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
            disabled={project && !registeredBase}
            onClick={() => changeVisible('search')}
          />
          <IconButton
            label={labels.refresh}
            icon={<ReloadOutlined />}
            disabled={project && !registeredBase}
            onClick={() => changeVisible('refresh')}
          />
          <Dropdown trigger={['click']} placement="bottomRight" menu={options}>
            <IconButton label={labels.options} icon={<MoreOutlined />} />
          </Dropdown>
        </div>
      </div>
      {project ? (
        <ProjectTree
          taskId={taskId}
          registeredBase={registeredBase}
          state={state.project}
          update={updateProject}
          onSwitch={() => setMode('filesystem')}
          activePath={activePath}
          onOpen={(path, name) => onOpen('project', path, name)}
          onInsertReference={onInsertReference}
        />
      ) : (
        <HostBrowser
          registeredBase={registeredBase}
          state={state.host}
          activePath={activePath}
          update={updateHost}
          recent={recent}
          remember={remember}
          workingDirectoryRequest={workingDirectoryRequest}
          onOpen={(path, name) => onOpen('host', path, name)}
          onInsertReference={onInsertReference}
        />
      )}
    </div>
  );
}
