import { ArrowRightOutlined, ArrowUpOutlined } from '@ant-design/icons';
import { useMutation, useQuery } from '@tanstack/react-query';
import { Button, Input } from 'antd';
import { useState } from 'react';
import {
  addProject,
  inspectProjectPath,
  listDirectories,
  WorkspaceApiError,
} from '../../api/client';
import type { Project } from '../../api/types';
import { useDelayedValue } from '../../state/useDelayedValue';
import { abbreviateHomePath } from '../../utils/format';
import { EntityIcon } from '../ui/EntityIcon';
import { IconButton } from '../ui/ViewHeader';
import { ProjectDialog } from './ProjectDialog';

/** Dialog title and explicit submit label. */
const ADD_PROJECT = 'Add project';

/** A selected folder may be known from its parent listing or require inspection. */
interface FolderSelection {
  /** Absolute path to register. */
  path: string;
  /** True when current-folder selection lacks a parent entry. */
  inspect?: boolean;
}

/** Registers a host folder without starting a chat. */
export default function AddProjectModal({
  onAdded,
  onClose,
}: {
  /** Reveals a successful registration. */
  onAdded: (project: Project) => void;
  /** Dismisses the dialog. */
  onClose: () => void;
}) {
  const [folder, setFolder] = useState<string>();
  const [hidden, setHidden] = useState(false);
  const [selected, setSelected] = useState<FolderSelection>();
  const listing = useQuery({
    queryKey: ['directories', folder, hidden, 'projects'],
    queryFn: ({ signal }) => listDirectories(folder, hidden, signal, true),
    retry: false,
    refetchOnWindowFocus: false,
  });
  const inspected = useQuery({
    queryKey: ['directories', 'project-inspection', selected?.path],
    queryFn: ({ signal }) => inspectProjectPath(selected?.path ?? '', signal),
    enabled: !!selected?.inspect,
    retry: false,
  });
  const create = useMutation({ mutationFn: addProject, onSuccess: (project) => onAdded(project) });
  const directory = listing.data;
  const duplicate =
    inspected.data?.explicit ||
    directory?.entries.some((entry) => entry.path === selected?.path && entry.already_added) ||
    (create.error instanceof WorkspaceApiError && create.error.code === 'project_already_exists');
  const busy = useDelayedValue(listing.isPending ? 'Loading folders…' : undefined);
  const currentPath = directory?.path ?? folder ?? '';
  const error = create.error ?? inspected.error ?? listing.error;

  function select(selection?: FolderSelection) {
    setSelected(selection);
    create.reset();
  }
  function browse(path?: string) {
    setFolder(path);
    select();
  }

  return (
    <ProjectDialog
      title={ADD_PROJECT}
      fixed
      busy={create.isPending}
      onClose={onClose}
      footer={
        <div className="sf-project-footer">
          <Button size="small" onClick={onClose} disabled={create.isPending}>
            Cancel
          </Button>
          <Button
            type="primary"
            size="small"
            loading={create.isPending}
            disabled={!selected || !!duplicate || (selected.inspect && !inspected.isSuccess)}
            onClick={() => {
              if (selected) create.mutate(selected.path);
            }}
          >
            {ADD_PROJECT}
          </Button>
        </div>
      }
    >
      <div className="sf-project-slot sf-project-browser">
        <div className="sf-project-toolbar">
          <IconButton
            label="Up one folder"
            icon={<ArrowUpOutlined />}
            disabled={!directory?.parent_path || create.isPending}
            onClick={() => browse(directory?.parent_path)}
          />
          <Input
            size="small"
            aria-label="Directory path"
            readOnly
            value={abbreviateHomePath(currentPath, directory?.home_path)}
            title={currentPath}
          />
          <label>
            <input
              type="checkbox"
              checked={hidden}
              disabled={create.isPending}
              onChange={(event) => setHidden(event.target.checked)}
            />{' '}
            Hidden
          </label>
        </div>
        <section className="sf-project-list" aria-label="Host folders">
          {busy && <small role="status">{busy}</small>}
          {directory?.entries.map((entry) => (
            <div className="sf-project-browser-row" key={entry.path}>
              <button
                type="button"
                className="sf-project-pick"
                aria-pressed={selected?.path === entry.path}
                disabled={entry.already_added || create.isPending}
                title={entry.path}
                onClick={() => select({ path: entry.path })}
              >
                <EntityIcon kind="project" />
                <span className="sf-project-ellipsis">{entry.name}</span>
                {entry.is_git && <span className="sf-pill">git</span>}
                {entry.already_added && <span className="sf-pill">added</span>}
              </button>
              <IconButton
                label={`Browse ${entry.name}`}
                icon={<ArrowRightOutlined />}
                disabled={create.isPending}
                onClick={() => browse(entry.path)}
              />
            </div>
          ))}
          {directory && !directory.entries.length && <small>No subfolders</small>}
        </section>
        <div className="sf-project-browser-hint">
          <small className="sf-project-ellipsis" title={selected?.path}>
            {selected
              ? `Selected: ${abbreviateHomePath(selected.path, directory?.home_path)}`
              : 'Choose a repository or directory to register.'}
          </small>
          {directory && (
            <Button
              size="small"
              type="text"
              disabled={create.isPending}
              onClick={() => select({ path: directory.path, inspect: true })}
            >
              Select current folder
            </Button>
          )}
        </div>
        <div className="sf-project-message">
          {error ? (
            <div role="alert">{error.message}</div>
          ) : duplicate ? (
            <small>This folder is already added.</small>
          ) : null}
          {listing.error && (
            <Button type="text" size="small" onClick={() => listing.refetch()}>
              Retry
            </Button>
          )}
        </div>
      </div>
    </ProjectDialog>
  );
}
