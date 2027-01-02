import { useQuery } from '@tanstack/react-query';
import { Input } from 'antd';
import { useMemo, useState } from 'react';
import { getProject } from '../../api/client';
import type { UpdateProjectGeneralRequest } from '../../api/types';
import { normalizeProjectGroupTokens, useUpdateProjectGeneral } from '../../state/useProjectGroups';
import { abbreviateHomePath } from '../../utils/format';
import { ProjectGroupPicker } from '../projectgroups/ProjectGroupPicker';
import { CopyButton } from '../ui/CopyButton';
import { ReadIssue } from '../ui/ReadIssue';
import projectStyles from './ProjectDialogs.module.css';
import { useProjectDraft } from './projectDrafts';

/** Stable UI labels and help copy for Project settings > General. */
const PROJECT_FOLDER_LABEL = 'Project folder';
const PROJECT_NAME_LABEL = 'Project name';
const PROJECT_NAME_HELP = 'Leave blank to use the folder name. The folder won’t be renamed.';
const PROJECT_GROUPS_LABEL = 'Project groups';
const PROJECT_GROUPS_HELP = 'Optional. Include this project in one or more groups.';
const OBSERVED_GROUPS_NOTE = 'Register via Add project to assign it to project groups.';

/** Compares two normalized sorted ID lists by value. */
function sameGroupIds(a: readonly string[], b: readonly string[]) {
  return a.length === b.length && a.every((value, index) => value === b[index]);
}

/** Edit the project label and group memberships atomically without modifying the directory. */
export function ProjectGeneral({
  projectKey,
  name,
  path,
  homePath,
  active,
  onManageGroups,
  onSaved,
}: {
  /** Stable registry key. */
  projectKey: string;
  /** Effective label at dialog opening. */
  name: string;
  /** Canonical project directory, if known. */
  path?: string;
  /** Host home for shortening the displayed path. */
  homePath?: string;
  /** Preserve the draft across tab switches. */
  active: boolean;
  /** Opens global Settings on the Project groups tab. */
  onManageGroups?: () => void;
  /** Refresh workspace consumers after saving. */
  onSaved?: () => void;
}) {
  const [editedName, setDraft] = useState<string>();
  const draft = editedName ?? name;
  const [draftGroupIds, setDraftGroupIds] = useState<string[]>();
  const projectQuery = useQuery({
    queryKey: ['project', projectKey],
    queryFn: ({ signal }) => getProject(projectKey, signal),
    enabled: active,
  });

  const folder = path?.split('/').pop() || path;
  const savedGroupIds = useMemo(
    () => normalizeProjectGroupTokens(projectQuery.data?.group_ids ?? []),
    [projectQuery.data?.group_ids],
  );
  const currentGroupIds = draftGroupIds ?? savedGroupIds;
  const explicit = projectQuery.data?.explicit === true;
  const nameDirty = (draft.trim() || folder) !== name;
  const groupsDirty = explicit && !sameGroupIds(currentGroupIds, savedGroupIds);
  const dirty = nameDirty || groupsDirty;

  const save = useUpdateProjectGeneral();

  function discard() {
    setDraft(undefined);
    setDraftGroupIds(undefined);
    save.reset();
  }
  useProjectDraft('general', dirty, submit, discard);
  async function submit() {
    if (!dirty || save.isPending) return;
    // Send only modified fields in one atomic PATCH /general request.
    const patch: UpdateProjectGeneralRequest = {};
    if (nameDirty) patch.display_name = draft.trim();
    if (groupsDirty) patch.group_ids = currentGroupIds;
    await save.mutateAsync({ projectKey, patch });
    discard();
    onSaved?.();
  }

  if (!active) return null;
  return (
    <form
      role="tabpanel"
      id="sf-project-general-panel"
      aria-labelledby="sf-project-general-tab"
      onSubmit={(event) => {
        event.preventDefault();
      }}
    >
      <div className={`${projectStyles.slot} ${projectStyles.general}`}>
        {path && (
          <div className={projectStyles.field}>
            <span>{PROJECT_FOLDER_LABEL}</span>
            <span className={projectStyles.root} title={path}>
              {abbreviateHomePath(path, homePath)}
              <CopyButton text={path} payload actionLabel="Copy project path" />
            </span>
          </div>
        )}
        <label
          className={`${projectStyles.field} ${projectStyles.nameField}`}
          htmlFor="sf-project-name"
        >
          <span>{PROJECT_NAME_LABEL}</span>
          <Input
            id="sf-project-name"
            size="small"
            value={draft}
            placeholder={folder}
            disabled={save.isPending}
            onChange={(event) => setDraft(event.target.value)}
            aria-describedby="sf-project-name-help"
          />
        </label>
        <small className={projectStyles.help} id="sf-project-name-help">
          {PROJECT_NAME_HELP}
        </small>
        {projectQuery.isSuccess && explicit && (
          <>
            <div className={projectStyles.field}>
              <span>{PROJECT_GROUPS_LABEL}</span>
              <ProjectGroupPicker
                id="sf-project-groups"
                ariaLabel={PROJECT_GROUPS_LABEL}
                ariaDescribedBy="sf-project-groups-help"
                value={currentGroupIds}
                onChange={(next) => setDraftGroupIds(normalizeProjectGroupTokens(next))}
                disabled={save.isPending}
                onManageGroups={onManageGroups}
              />
            </div>
            <small className={projectStyles.help} id="sf-project-groups-help">
              {PROJECT_GROUPS_HELP}
            </small>
          </>
        )}
        {projectQuery.isSuccess && !explicit && (
          <div className={projectStyles.field}>
            <span>{PROJECT_GROUPS_LABEL}</span>
            <span className={projectStyles.root}>{OBSERVED_GROUPS_NOTE}</span>
          </div>
        )}
        <ReadIssue query={projectQuery} />
        {save.error && (
          <div className={projectStyles.message}>
            <div role="alert">{save.error.message}</div>
          </div>
        )}
      </div>
    </form>
  );
}
