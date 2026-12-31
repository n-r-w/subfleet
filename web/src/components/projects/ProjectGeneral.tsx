import { useQuery } from '@tanstack/react-query';
import { Button, Input } from 'antd';
import { useMemo, useState } from 'react';
import { getProject } from '../../api/client';
import type { UpdateProjectGeneralRequest } from '../../api/types';
import {
  normalizeProjectGroupTokens,
  useProjectGroups,
  useUpdateProjectGeneral,
} from '../../state/useProjectGroups';
import { abbreviateHomePath } from '../../utils/format';
import { ProjectGroupPicker } from '../projectgroups/ProjectGroupPicker';

/** Stable UI labels and help copy for Project settings > General. */
const PROJECT_FOLDER_LABEL = 'Project folder';
const PROJECT_NAME_LABEL = 'Project name';
const PROJECT_NAME_HELP = 'Leave blank to use the folder name. The folder won’t be renamed.';
const PROJECT_GROUPS_LABEL = 'Project groups';
const PROJECT_GROUPS_HELP = 'Optional. Include this project in one or more groups.';
const OBSERVED_GROUPS_NOTE = 'Register via Add project to assign it to project groups.';
const LOAD_GROUPS_ERROR_FALLBACK = 'Could not load project settings.';
const RETRY_LABEL = 'Retry';
const CANCEL_LABEL = 'Cancel';
const CLOSE_LABEL = 'Close';
const SAVE_LABEL = 'Save';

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
  onClose,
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
  /** Dismiss settings. */
  onClose: () => void;
}) {
  const [draft, setDraft] = useState(name);
  const [draftGroupIds, setDraftGroupIds] = useState<string[]>();
  const projectQuery = useQuery({
    queryKey: ['project', projectKey],
    queryFn: ({ signal }) => getProject(projectKey, signal),
    enabled: active,
  });
  // Warm the project groups catalog alongside the project detail read when General is active.
  useProjectGroups(active);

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

  function submit() {
    if (!dirty || save.isPending) return;
    // Send only modified fields in one atomic PATCH /general request.
    const patch: UpdateProjectGeneralRequest = {};
    if (nameDirty) patch.display_name = draft.trim();
    if (groupsDirty) patch.group_ids = currentGroupIds;
    save.mutate(
      { projectKey, patch },
      {
        onSuccess: () => {
          onSaved?.();
          onClose();
        },
      },
    );
  }

  if (!active) return null;
  return (
    <form
      role="tabpanel"
      id="sf-project-general-panel"
      aria-labelledby="sf-project-general-tab"
      onSubmit={(event) => {
        event.preventDefault();
        submit();
      }}
    >
      <div className="sf-project-slot sf-project-general">
        {path && (
          <div className="sf-project-field">
            <span>{PROJECT_FOLDER_LABEL}</span>
            <span className="sf-project-root" title={path}>
              {abbreviateHomePath(path, homePath)}
            </span>
          </div>
        )}
        <label className="sf-project-field sf-project-name-field" htmlFor="sf-project-name">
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
        <small className="sf-project-help" id="sf-project-name-help">
          {PROJECT_NAME_HELP}
        </small>
        {projectQuery.isSuccess && explicit && (
          <>
            <div className="sf-project-field">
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
            <small className="sf-project-help" id="sf-project-groups-help">
              {PROJECT_GROUPS_HELP}
            </small>
          </>
        )}
        {projectQuery.isSuccess && !explicit && (
          <div className="sf-project-field">
            <span>{PROJECT_GROUPS_LABEL}</span>
            <span className="sf-project-root">{OBSERVED_GROUPS_NOTE}</span>
          </div>
        )}
        {projectQuery.isError && (
          <div className="sf-project-message">
            <div role="alert">{projectQuery.error?.message || LOAD_GROUPS_ERROR_FALLBACK}</div>
            <Button size="small" type="text" onClick={() => void projectQuery.refetch()}>
              {RETRY_LABEL}
            </Button>
          </div>
        )}
        {save.error && (
          <div className="sf-project-message">
            <div role="alert">{save.error.message}</div>
          </div>
        )}
      </div>
      <div className="sf-project-footer">
        <Button size="small" onClick={onClose} disabled={save.isPending}>
          {dirty ? CANCEL_LABEL : CLOSE_LABEL}
        </Button>
        <Button
          size="small"
          type="primary"
          htmlType="submit"
          disabled={!dirty}
          loading={save.isPending}
        >
          {SAVE_LABEL}
        </Button>
      </div>
    </form>
  );
}
