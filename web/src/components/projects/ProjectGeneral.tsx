import { useMutation, useQueryClient } from '@tanstack/react-query';
import { Button, Input } from 'antd';
import { useState } from 'react';
import { updateProjectName } from '../../api/client';
import { abbreviateHomePath } from '../../utils/format';

/** Edit the label independently of the project's canonical directory. */
export function ProjectGeneral({
  projectKey,
  name,
  path,
  homePath,
  active,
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
  /** Refresh workspace consumers after saving. */
  onSaved?: () => void;
  /** Dismiss settings. */
  onClose: () => void;
}) {
  const client = useQueryClient();
  const [draft, setDraft] = useState(name);
  const folder = path?.split('/').pop() || path;
  const dirty = (draft.trim() || folder) !== name;
  const save = useMutation({
    mutationFn: () => updateProjectName(projectKey, draft.trim()),
    onSuccess: (project) => {
      client.setQueryData(['project', projectKey], project);
      onSaved?.();
      onClose();
    },
  });
  if (!active) return null;
  return (
    <form
      role="tabpanel"
      id="sf-project-general-panel"
      aria-labelledby="sf-project-general-tab"
      onSubmit={(event) => {
        event.preventDefault();
        if (dirty && !save.isPending) save.mutate();
      }}
    >
      <div className="sf-project-slot sf-project-general">
        {path && (
          <div className="sf-project-field">
            <span>Project folder</span>
            <span className="sf-project-root" title={path}>
              {abbreviateHomePath(path, homePath)}
            </span>
          </div>
        )}
        <label className="sf-project-field sf-project-name-field" htmlFor="sf-project-name">
          <span>Project name</span>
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
          Leave blank to use the folder name. The folder won’t be renamed.
        </small>
        {save.error && (
          <div className="sf-project-message">
            <div role="alert">{save.error.message}</div>
          </div>
        )}
      </div>
      <div className="sf-project-footer">
        <Button size="small" onClick={onClose} disabled={save.isPending}>
          {dirty ? 'Cancel' : 'Close'}
        </Button>
        <Button
          size="small"
          type="primary"
          htmlType="submit"
          disabled={!dirty}
          loading={save.isPending}
        >
          Save
        </Button>
      </div>
    </form>
  );
}
