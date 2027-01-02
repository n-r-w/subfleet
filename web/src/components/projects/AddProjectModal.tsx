import {
  ArrowRightOutlined,
  ArrowUpOutlined,
  CloseOutlined,
  PlusOutlined,
} from '@ant-design/icons';
import { useMutation, useQuery } from '@tanstack/react-query';
import { Button, Input, type InputRef } from 'antd';
import { useEffect, useEffectEvent, useRef, useState } from 'react';
import { addProject, createProject, inspectProjectPath, WorkspaceApiError } from '../../api/client';
import type { CreateProjectRequest, Project } from '../../api/types';
import { useDelayedValue } from '../../state/useDelayedValue';
import { normalizeProjectGroupTokens } from '../../state/useProjectGroups';
import { useProvision } from '../../state/useProvision';
import { abbreviateHomePath } from '../../utils/format';
import { ProjectGroupPicker } from '../projectgroups/ProjectGroupPicker';
import {
  DirectoryPathInput,
  EmptyFolders,
  FolderFilter,
  HiddenFoldersToggle,
  useDirectoryBrowser,
} from '../ui/DirectoryBrowser';
import { EntityIcon } from '../ui/EntityIcon';
import { ReadIssue } from '../ui/ReadIssue';
import { IconButton } from '../ui/ViewHeader';
import { ProjectDialog } from './ProjectDialog';
import projectStyles from './ProjectDialogs.module.css';
import { ProjectTabs } from './ProjectTabs';

/** Actions and field labels shared by the picker and its creation modes. */
const ADD_PROJECT = 'Add project';
const DEFAULT_NAME = 'Defaults to folder name';
const NEW_FOLDER = 'New folder';
const CANCEL_NEW = 'Cancel new folder';
const CREATE = 'Create and add';
const CLONE = 'Clone and add';
const RETRY_CLONE = 'Retry clone';
const NAME = 'Folder name';
const INIT_GIT = 'Initialize Git repository';
const REMOTE = 'Repository URL';
const REMOTE_HINT = 'HTTPS or SSH URL';
const PARENT = 'Parent folder';
const UP_ONE_FOLDER = 'Up one folder';
const TARGET = 'Project folder:';
const OPEN_PATH = 'Press Enter to open this folder.';
const INVALID_NAME = 'Enter a single folder name.';
const EXISTS = 'This folder already exists. Choose another name.';
const LOST = 'Creation status is unavailable. Check the project list before trying again.';
const CLONING = 'Cloning repository…';
const CREATING = 'Creating project…';
const CANCEL_CLONE = 'Cancel clone';
const CANCELING = 'Canceling…';
const PROJECT_GROUPS_LABEL = 'Project groups';
const TABS = [
  { key: 'local', label: 'Local folder' },
  { key: 'clone', label: 'Clone repository' },
] as const;

/** A selected folder may be known from its parent listing or require inspection. */
interface FolderSelection {
  /** Absolute path to register. */
  path: string;
  /** True when current-folder selection lacks a parent entry. */
  inspect?: boolean;
}

/** Derive an editable directory suggestion from HTTPS, SSH or scp syntax. */
function repositoryFolder(url: string) {
  return (
    url
      .replace(/[?#].*$/, '')
      .replace(/\/+$/, '')
      .split(/[/:]/)
      .pop()
      ?.replace(/\.git$/i, '') ?? ''
  );
}

/** Register a host folder, preparing a fresh directory first when requested. */
export default function AddProjectModal({
  initialGroupIds,
  onManageGroups,
  onAdded,
  onClose,
}: {
  /** Pre-selected non-virtual group IDs from the active global TopBar scope. */
  initialGroupIds?: readonly string[];
  /** Opens global Settings directly on the Project groups tab. */
  onManageGroups?: () => void;
  /** Reveals a successful registration. */
  onAdded: (project: Project) => void;
  /** Dismisses the dialog. */
  onClose: () => void;
}) {
  const browser = useDirectoryBrowser(undefined, true);
  const { listing } = browser;
  const directory = listing.data;
  const [selected, setSelected] = useState<FolderSelection>();
  const [tab, setTab] = useState<'local' | 'clone'>('local');
  const [creating, setCreating] = useState(false);
  const [folder, setFolder] = useState('');
  const newFolderInput = useRef<InputRef>(null);
  useEffect(() => {
    if (creating) newFolderInput.current?.focus();
  }, [creating]);
  const [initGit, setInitGit] = useState(false);
  const [remote, setRemote] = useState('');
  const [customName, setCustomName] = useState<string>();
  const [displayName, setDisplayName] = useState('');
  const [selectedGroupIds, setSelectedGroupIds] = useState<string[]>(() =>
    normalizeProjectGroupTokens(initialGroupIds ?? []),
  );
  const label = displayName.trim() || undefined;
  const groupIds = selectedGroupIds.length > 0 ? selectedGroupIds : undefined;
  const clone = tab === 'clone';
  const addingExisting = !clone && !creating;
  const url = remote.trim();
  const name = (clone ? (customName ?? repositoryFolder(url)) : folder).trim();
  const target = addingExisting
    ? selected?.path
    : directory && name
      ? `${directory.path.replace(/\/$/, '')}/${name}`
      : undefined;
  const inspected = useQuery({
    queryKey: ['directories', 'project-inspection', selected?.path],
    queryFn: ({ signal }) => inspectProjectPath(selected?.path ?? '', signal),
    enabled: addingExisting && !!selected?.inspect,
  });
  const register = useMutation({
    mutationFn: (path: string) => addProject(path, label, groupIds),
    onSuccess: (project) => onAdded(project),
  });
  const provision = useProvision<Omit<CreateProjectRequest, 'operation_id'>>(createProject);
  const { operation } = provision;
  const added = operation?.project;
  const reveal = useEffectEvent(onAdded);
  useEffect(() => {
    if (added) reveal(added);
  }, [added]);
  const pending = register.isPending || provision.running;
  const progress = useDelayedValue(provision.running ? (clone ? CLONING : CREATING) : undefined, {
    immediateHide: true,
  });
  const duplicate =
    inspected.data?.explicit ||
    directory?.entries.some((entry) => entry.path === selected?.path && entry.already_added) ||
    (register.error instanceof WorkspaceApiError &&
      register.error.code === 'project_already_exists');
  const loading = useDelayedValue(listing.isPending ? 'Loading folders…' : undefined);
  const invalid =
    !addingExisting &&
    name &&
    (name === '.' || name === '..' || name.includes('/')
      ? INVALID_NAME
      : directory?.entries.some((entry) => entry.name === name)
        ? EXISTS
        : undefined);
  const failed = operation?.status === 'failed';
  const failure = provision.lost
    ? LOST
    : (provision.rejection?.message ?? (failed ? operation.error : undefined));
  const message = (addingExisting ? register.error?.message : failure) ?? invalid;
  const disabled =
    pending ||
    browser.typed !== undefined ||
    !directory ||
    !target ||
    (addingExisting
      ? !!duplicate || (!!selected?.inspect && !inspected.isSuccess)
      : !!invalid || (clone && !url));
  const submitLabel = addingExisting
    ? ADD_PROJECT
    : clone
      ? failed
        ? RETRY_CLONE
        : CLONE
      : CREATE;

  function select(selection?: FolderSelection) {
    setSelected(selection);
    register.reset();
    provision.reset();
  }
  function browse(path?: string) {
    browser.browse(path);
    select();
  }
  function submit() {
    if (!directory || !target || disabled) return;
    if (addingExisting) {
      register.mutate(target);
      return;
    }
    provision.begin({
      parent_path: directory.path,
      folder_name: name,
      display_name: label,
      ...(groupIds ? { group_ids: groupIds } : {}),
      ...(clone ? { repository_url: url } : { initialize_git: initGit }),
    });
  }
  if (progress && provision.running) {
    return (
      <ProjectDialog
        title={ADD_PROJECT}
        fixed
        busy
        onClose={onClose}
        footer={
          clone ? (
            <div className="sf-project-footer">
              <Button
                size="small"
                danger
                disabled={!operation || provision.cancelRequested}
                onClick={provision.cancel}
              >
                {provision.cancelRequested ? CANCELING : CANCEL_CLONE}
              </Button>
            </div>
          ) : undefined
        }
      >
        <div className={projectStyles.progress}>
          <strong role="status">{progress}</strong>
          {clone && <code>{url}</code>}
          <code>{abbreviateHomePath(target ?? '', directory?.home_path)}</code>
          <progress aria-label={progress} />
          <ReadIssue query={provision.status} />
          {provision.cancelError && <small role="alert">{provision.cancelError.message}</small>}
        </div>
      </ProjectDialog>
    );
  }
  const pathToolbar = (
    <div className="sf-project-toolbar">
      <IconButton
        label={UP_ONE_FOLDER}
        icon={<ArrowUpOutlined />}
        disabled={!directory?.parent_path}
        onClick={() => browse(directory?.parent_path)}
      />
      <DirectoryPathInput browser={browser} onBrowse={browse} />
      <HiddenFoldersToggle browser={browser} />
    </div>
  );
  return (
    <ProjectDialog
      title={ADD_PROJECT}
      fixed
      busy={pending}
      onClose={onClose}
      footer={
        <div className="sf-project-footer">
          <Button size="small" onClick={onClose} disabled={pending}>
            Cancel
          </Button>
          <Button
            type="primary"
            size="small"
            className="sf-stable-loading"
            loading={pending}
            disabled={disabled}
            onClick={submit}
          >
            {submitLabel}
          </Button>
        </div>
      }
    >
      <ProjectTabs
        label={ADD_PROJECT}
        tabs={TABS}
        active={tab}
        disabled={pending}
        onSelect={(next) => {
          if (next !== tab) {
            select();
            setTab(next);
          }
        }}
      />
      <div
        className={`${projectStyles.slot} ${projectStyles.browser}`}
        id={`sf-project-${tab}-panel`}
        role="tabpanel"
        aria-labelledby={`sf-project-${tab}-tab`}
        inert={pending}
      >
        {clone && (
          <>
            <label htmlFor="sf-project-url" className={projectStyles.field}>
              <span>{REMOTE}</span>
              <Input
                id="sf-project-url"
                size="small"
                value={remote}
                spellCheck={false}
                placeholder={REMOTE_HINT}
                onChange={(event) => {
                  setRemote(event.target.value);
                  provision.reset();
                }}
              />
            </label>
            <label htmlFor="sf-project-folder" className={projectStyles.field}>
              <span>{NAME}</span>
              <Input
                id="sf-project-folder"
                size="small"
                value={customName ?? repositoryFolder(url)}
                onChange={(event) => {
                  setCustomName(event.target.value);
                  provision.reset();
                }}
              />
            </label>
          </>
        )}
        {clone ? (
          <div className={`${projectStyles.field} ${projectStyles.parentField}`}>
            <span>{PARENT}</span>
            {pathToolbar}
          </div>
        ) : (
          pathToolbar
        )}
        <div className="sf-project-toolbar">
          <FolderFilter browser={browser} />
          {!clone && (
            <Button
              size="small"
              type="text"
              className="sf-inline-action"
              icon={creating ? <CloseOutlined aria-hidden /> : <PlusOutlined aria-hidden />}
              onClick={() => {
                select();
                setCreating(!creating);
              }}
            >
              {creating ? CANCEL_NEW : NEW_FOLDER}
            </Button>
          )}
        </div>
        <section className={projectStyles.list} aria-label="Host folders">
          {loading && <small role="status">{loading}</small>}
          {browser.matches.visible.map((entry) => (
            <div className={projectStyles.browserRow} key={entry.path}>
              <button
                type="button"
                className={projectStyles.pick}
                aria-pressed={addingExisting ? selected?.path === entry.path : undefined}
                disabled={addingExisting && entry.already_added}
                title={entry.path}
                onClick={() => (addingExisting ? select({ path: entry.path }) : browse(entry.path))}
              >
                <EntityIcon kind="project" />
                <span className="sf-project-ellipsis">{entry.name}</span>
                {entry.is_git && <span className="sf-pill">git</span>}
                {addingExisting && entry.already_added && <span className="sf-pill">added</span>}
                {!addingExisting && <ArrowRightOutlined />}
              </button>
              {addingExisting && (
                <IconButton
                  label={`Browse ${entry.name}`}
                  icon={<ArrowRightOutlined />}
                  onClick={() => browse(entry.path)}
                />
              )}
            </div>
          ))}
          <EmptyFolders browser={browser} />
        </section>
        {!clone && creating && (
          <>
            <label htmlFor="sf-project-folder" className={projectStyles.field}>
              <span>{NAME}</span>
              <Input
                ref={newFolderInput}
                id="sf-project-folder"
                size="small"
                value={folder}
                onChange={(event) => {
                  setFolder(event.target.value);
                  provision.reset();
                }}
              />
            </label>
            <label className={projectStyles.init}>
              <input
                type="checkbox"
                checked={initGit}
                onChange={(event) => {
                  setInitGit(event.target.checked);
                  provision.reset();
                }}
              />{' '}
              {INIT_GIT}
            </label>
          </>
        )}
        <div className={projectStyles.browserHint}>
          <small
            className="sf-project-ellipsis"
            title={browser.typed === undefined ? target : undefined}
          >
            {browser.typed !== undefined
              ? OPEN_PATH
              : target
                ? `${addingExisting ? 'Selected:' : TARGET} ${abbreviateHomePath(target, directory?.home_path)}`
                : addingExisting
                  ? 'Choose a repository or directory to register.'
                  : ''}
          </small>
          {addingExisting && directory && (
            <Button
              size="small"
              type="text"
              className="sf-inline-action"
              disabled={browser.typed !== undefined}
              onClick={() => select({ path: directory.path, inspect: true })}
            >
              Select current folder
            </Button>
          )}
        </div>
        <label
          className={`${projectStyles.field} ${projectStyles.nameField}`}
          htmlFor="sf-add-project-name"
        >
          <span>Project name</span>
          <Input
            size="small"
            id="sf-add-project-name"
            value={displayName}
            placeholder={target?.split('/').pop() || DEFAULT_NAME}
            onChange={(event) => setDisplayName(event.target.value)}
            onPressEnter={submit}
          />
        </label>
        <div className={projectStyles.field}>
          <span>{PROJECT_GROUPS_LABEL}</span>
          <ProjectGroupPicker
            id="sf-add-project-groups"
            ariaLabel={PROJECT_GROUPS_LABEL}
            value={selectedGroupIds}
            onChange={(next) => setSelectedGroupIds(normalizeProjectGroupTokens(next))}
            disabled={pending}
            onManageGroups={
              onManageGroups
                ? () => {
                    onClose();
                    onManageGroups();
                  }
                : undefined
            }
          />
        </div>
        <div className={projectStyles.message}>
          {message ? (
            <div role="alert">{message}</div>
          ) : addingExisting && duplicate ? (
            <small>This folder is already added.</small>
          ) : null}
          <ReadIssue query={listing} />
          {addingExisting && <ReadIssue query={inspected} />}
        </div>
      </div>
    </ProjectDialog>
  );
}
