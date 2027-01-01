import { DeleteOutlined, EditOutlined } from '@ant-design/icons';
import { Button, Input, type InputRef, Popconfirm } from 'antd';
import { type FormEvent, type KeyboardEvent, useEffect, useRef, useState } from 'react';
import { ApiError } from '../../api/client';
import type { ProjectGroup } from '../../api/types';
import {
  useCreateProjectGroup,
  useDeleteProjectGroup,
  useProjectGroups,
  useUpdateProjectGroup,
} from '../../state/useProjectGroups';
import { ProjectGroupsIcon } from '../projectgroups/ProjectGroupSwitcher';
import { ReadIssue } from '../ui/ReadIssue';
import { usePopconfirmEscape } from '../ui/usePopconfirmEscape';
import { IconButton } from '../ui/ViewHeader';
import './project-groups-settings.css';

/** Maximum normalized Unicode code points enforced by the backend project group name contract. */
const MAX_GROUP_NAME_RUNES = 64;
const GROUP_NAME_TOO_LONG_ERROR = `Group name must be at most ${MAX_GROUP_NAME_RUNES} characters.`;
const INVALID_GROUP_NAME_ERROR = `Group name must be 1 to ${MAX_GROUP_NAME_RUNES} characters.`;
const DUPLICATE_GROUP_NAME_ERROR = 'A project group with this name already exists.';
const GROUP_NOT_FOUND_ERROR = 'This project group no longer exists.';
const CREATE_GROUP_ERROR = 'Could not create project group.';
const RENAME_GROUP_ERROR = 'Could not rename project group.';
const DELETE_GROUP_ERROR = 'Could not delete project group.';

/** Stable UI copy for the Settings > Project groups catalog tab. */
const INTRO_TEXT =
  'Create and manage project groups here. Assign groups to projects in Project settings.';
const NEW_GROUP_PLACEHOLDER = 'New group name';
const ADD_GROUP_LABEL = 'Add group';
const LOADING_LABEL = 'Loading project groups…';
const EMPTY_CATALOG_LABEL = 'No project groups yet. Create one above to organize your projects.';
const LOAD_ERROR_FALLBACK = 'Could not load project groups.';
const RETRY_LABEL = 'Retry';
const NO_PROJECTS_ASSIGNED = 'No projects assigned';
const RENAME_TITLE = 'Rename';
const DELETE_TITLE = 'Delete';
const CANCEL_LABEL = 'Cancel';
const DELETE_GROUP_LABEL = 'Delete group';
const DELETE_EMPTY_DESCRIPTION = 'No projects use this group.';
const PROJECT_GROUPS_LIST_LABEL = 'Project groups';

/** Formats a singular or plural project count label for a catalog row. */
function formatProjectCount(count: number) {
  return count === 1 ? '1 project' : `${count} projects`;
}

/** Formats the Popconfirm description when deleting a group assigned to projects. */
function formatDeleteAssignedDescription(countLabel: string) {
  return `Removes this group from ${countLabel}. Projects and chats are not deleted.`;
}

/** Formats the accessible label for renaming a project group. */
function formatRenameGroupLabel(name: string) {
  return `Rename ${name}`;
}

/** Formats the accessible label for deleting a project group. */
function formatDeleteGroupLabel(name: string) {
  return `Delete ${name}`;
}

/** Formats the Popconfirm heading for deleting a project group. */
function formatDeleteGroupTitle(name: string) {
  return `Delete ${name}?`;
}

/** Translates catalog mutation failures by HTTP status without leaking raw internal group IDs. */
function formatCatalogMutationError(
  error: Error | null,
  action: 'create' | 'rename' | 'delete',
): string | null {
  if (!error) return null;
  if (error instanceof ApiError) {
    if (error.status === 409) return DUPLICATE_GROUP_NAME_ERROR;
    if (error.status === 400) return INVALID_GROUP_NAME_ERROR;
    if (error.status === 404) return GROUP_NOT_FOUND_ERROR;
  }
  switch (action) {
    case 'create':
      return CREATE_GROUP_ERROR;
    case 'rename':
      return RENAME_GROUP_ERROR;
    case 'delete':
      return DELETE_GROUP_ERROR;
  }
}

/** Single editable project group catalog row with inline rename and Popconfirm delete. */
function ProjectGroupRow({
  group,
  renaming,
  deferPrimary,
  onStartRename,
  onStopRename,
}: {
  /** Catalog entry represented by this row. */
  group: ProjectGroup;
  /** True while this row is currently in inline rename mode. */
  renaming: boolean;
  /** Keeps inline actions neutral while the surrounding modal footer owns primary emphasis. */
  deferPrimary: boolean;
  /** Switches this row into inline rename mode. */
  onStartRename: (id: string) => void;
  /** Exits inline rename mode. */
  onStopRename: () => void;
}) {
  const [draft, setDraft] = useState(group.name);
  const [validationError, setValidationError] = useState<string | null>(null);
  const [confirmDelete, setConfirmDelete] = useState(false);
  const renameInputRef = useRef<InputRef>(null);
  const deleteButtonRef = useRef<HTMLButtonElement>(null);
  const renameButtonRef = useRef<HTMLButtonElement>(null);

  const update = useUpdateProjectGroup();
  const remove = useDeleteProjectGroup();

  useEffect(() => {
    if (renaming) {
      setDraft(group.name);
      setValidationError(null);
      update.reset();
      renameInputRef.current?.focus({ cursor: 'all' });
    }
  }, [group.name, renaming, update.reset]);

  function closeDeleteConfirm() {
    setConfirmDelete(false);
    deleteButtonRef.current?.focus({ preventScroll: true });
  }

  usePopconfirmEscape(confirmDelete, closeDeleteConfirm);

  function cancelRename() {
    setValidationError(null);
    update.reset();
    onStopRename();
    renameButtonRef.current?.focus({ preventScroll: true });
  }

  function submitRename(event?: FormEvent) {
    event?.preventDefault();
    if (update.isPending) return;
    const trimmed = draft.trim();
    if (!trimmed) return;
    if (Array.from(trimmed).length > MAX_GROUP_NAME_RUNES) {
      setValidationError(GROUP_NAME_TOO_LONG_ERROR);
      return;
    }
    setValidationError(null);
    if (trimmed === group.name) {
      onStopRename();
      return;
    }
    update.mutate(
      { id: group.id, name: trimmed },
      {
        onSuccess: () => {
          onStopRename();
        },
      },
    );
  }

  function handleRenameKeyDown(event: KeyboardEvent<HTMLInputElement>) {
    if (event.nativeEvent.isComposing) return;
    if (event.key === 'Enter') {
      event.preventDefault();
      submitRename();
    } else if (event.key === 'Escape') {
      event.preventDefault();
      event.stopPropagation();
      cancelRename();
    }
  }

  const countLabel = formatProjectCount(group.project_count);
  const projectNames = group.project_names ?? [];
  const countTooltip = projectNames.length > 0 ? projectNames.join(', ') : NO_PROJECTS_ASSIGNED;
  const deleteDescription =
    group.project_count > 0
      ? formatDeleteAssignedDescription(countLabel)
      : DELETE_EMPTY_DESCRIPTION;
  const rowError =
    validationError ??
    formatCatalogMutationError(update.error, 'rename') ??
    formatCatalogMutationError(remove.error, 'delete');

  return (
    <li className="sf-pg-settings-item">
      <div className="sf-pg-settings-row">
        <span className="sf-pg-settings-icon" aria-hidden="true">
          <ProjectGroupsIcon size={14} />
        </span>
        {renaming ? (
          <form className="sf-pg-settings-rename" onSubmit={submitRename}>
            <Input
              ref={renameInputRef}
              size="small"
              aria-label={formatRenameGroupLabel(group.name)}
              value={draft}
              disabled={update.isPending}
              onChange={(event) => {
                setDraft(event.target.value);
                if (validationError) setValidationError(null);
                if (update.error) update.reset();
              }}
              onKeyDown={handleRenameKeyDown}
            />
            <Button
              size="small"
              type={deferPrimary ? 'default' : 'primary'}
              htmlType="submit"
              disabled={!draft.trim() || update.isPending}
              loading={update.isPending}
            >
              {RENAME_TITLE}
            </Button>
            <Button size="small" onClick={cancelRename} disabled={update.isPending}>
              {CANCEL_LABEL}
            </Button>
          </form>
        ) : (
          <>
            <span className="sf-pg-settings-name" title={group.name}>
              {group.name}
            </span>
            <span className="sf-pg-settings-count" title={countTooltip}>
              {countLabel}
            </span>
            <div className="sf-pg-settings-actions">
              <IconButton
                ref={renameButtonRef}
                icon={<EditOutlined />}
                label={formatRenameGroupLabel(group.name)}
                title={RENAME_TITLE}
                disabled={remove.isPending}
                onClick={() => onStartRename(group.id)}
              />
              <Popconfirm
                open={confirmDelete}
                onOpenChange={(next) => {
                  if (!remove.isPending) setConfirmDelete(next);
                }}
                title={formatDeleteGroupTitle(group.name)}
                description={deleteDescription}
                okText={DELETE_GROUP_LABEL}
                cancelText={CANCEL_LABEL}
                okButtonProps={{ danger: true, size: 'small', loading: remove.isPending }}
                cancelButtonProps={{ size: 'small', disabled: remove.isPending }}
                placement="topRight"
                onConfirm={() =>
                  remove.mutate(group.id, {
                    onSuccess: () => setConfirmDelete(false),
                  })
                }
                onCancel={closeDeleteConfirm}
              >
                <IconButton
                  ref={deleteButtonRef}
                  tone="quiet-danger"
                  icon={<DeleteOutlined />}
                  label={formatDeleteGroupLabel(group.name)}
                  title={DELETE_TITLE}
                  disabled={remove.isPending}
                  onClick={() => setConfirmDelete(true)}
                />
              </Popconfirm>
            </div>
          </>
        )}
      </div>
      {rowError && (
        <div role="alert" className="sf-pg-settings-row-error">
          {rowError}
        </div>
      )}
    </li>
  );
}

/** Global Settings tab for creating, renaming, and deleting durable project groups. */
export default function ProjectGroupsSettings({
  deferPrimary = false,
}: {
  /** Yields primary button emphasis when the hosting modal footer already displays a primary Save action. */
  deferPrimary?: boolean;
}) {
  const [newName, setNewName] = useState('');
  const [createValidationError, setCreateValidationError] = useState<string | null>(null);
  const [renamingId, setRenamingId] = useState<string | null>(null);
  const catalog = useProjectGroups(true);
  const create = useCreateProjectGroup();

  function handleCreate(event: FormEvent) {
    event.preventDefault();
    const trimmed = newName.trim();
    if (!trimmed || create.isPending) return;
    if (Array.from(trimmed).length > MAX_GROUP_NAME_RUNES) {
      setCreateValidationError(GROUP_NAME_TOO_LONG_ERROR);
      return;
    }
    setCreateValidationError(null);
    create.mutate(trimmed, {
      onSuccess: () => {
        setNewName('');
      },
    });
  }

  const groups = catalog.data?.groups ?? [];
  const createError = createValidationError ?? formatCatalogMutationError(create.error, 'create');

  return (
    <div className="sf-pg-settings">
      <p className="sf-pg-settings-intro">{INTRO_TEXT}</p>
      <form className="sf-pg-settings-create" onSubmit={handleCreate}>
        <Input
          size="small"
          placeholder={NEW_GROUP_PLACEHOLDER}
          aria-label={NEW_GROUP_PLACEHOLDER}
          value={newName}
          disabled={create.isPending}
          onChange={(event) => {
            setNewName(event.target.value);
            if (createValidationError) setCreateValidationError(null);
            if (create.error) create.reset();
          }}
        />
        <Button
          size="small"
          type={deferPrimary ? 'default' : 'primary'}
          htmlType="submit"
          disabled={!newName.trim() || create.isPending}
          loading={create.isPending}
        >
          {ADD_GROUP_LABEL}
        </Button>
      </form>
      {createError && (
        <div role="alert" className="sf-pg-settings-error">
          {createError}
        </div>
      )}
      {catalog.isRefetchError && <ReadIssue query={catalog} />}
      {catalog.isPending ? (
        <div className="sf-pg-settings-status" role="status">
          {LOADING_LABEL}
        </div>
      ) : catalog.isError && !catalog.data ? (
        <div className="sf-pg-settings-status" role="alert">
          <span>{LOAD_ERROR_FALLBACK}</span>
          <Button size="small" onClick={() => void catalog.refetch()}>
            {RETRY_LABEL}
          </Button>
        </div>
      ) : groups.length === 0 ? (
        <div className="sf-pg-settings-status">{EMPTY_CATALOG_LABEL}</div>
      ) : (
        <ul className="sf-pg-settings-list" aria-label={PROJECT_GROUPS_LIST_LABEL}>
          {groups.map((group) => (
            <ProjectGroupRow
              key={group.id}
              group={group}
              renaming={renamingId === group.id}
              deferPrimary={deferPrimary}
              onStartRename={setRenamingId}
              onStopRename={() => setRenamingId(null)}
            />
          ))}
        </ul>
      )}
    </div>
  );
}
