import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { Button, Input } from 'antd';
import { useState } from 'react';
import { getProject, updateProjectSetupScript } from '../../api/client';
import { useDelayedValue } from '../../state/useDelayedValue';

/** Values supplied by Subfleet when it runs project setup. */
const SETUP_ENV = [
  ['SUBFLEET_ROOT_PATH', 'Main checkout path'],
  ['SUBFLEET_WORKTREE_PATH', 'New worktree path'],
  ['SUBFLEET_BRANCH', 'Branch name'],
  ['SUBFLEET_PROJECT_NAME', 'Project name'],
] as const;

/** An unsaved script remembers the saved version it was edited against. */
interface ScriptDraft {
  /** Original text at the beginning of the edit. */
  base: string;
  /** Current unsaved text. */
  text: string;
}

/** Setup editor and its footer are mounted together to retain drafts on tab changes. */
export function ProjectSetupScript({
  projectKey,
  active,
  onSaved,
  onClose,
}: {
  /** Selected project identity. */
  projectKey: string;
  /** Only request project details while the editor is visible. */
  active: boolean;
  /** Refreshes other workspace consumers after saving. */
  onSaved?: () => void;
  /** Closes project settings. */
  onClose: () => void;
}) {
  const client = useQueryClient();
  const queryKey = ['project', projectKey];
  const project = useQuery({
    queryKey,
    queryFn: ({ signal }) => getProject(projectKey, signal),
    enabled: active,
  });
  const [draft, setDraft] = useState<ScriptDraft>();
  const saved = project.data?.setup_script ?? '';
  const isDirty = !!draft && draft.text !== saved;
  const save = useMutation({
    mutationFn: (script: string) => updateProjectSetupScript(projectKey, script),
    onSuccess: (value) => {
      client.setQueryData(queryKey, value);
      setDraft(undefined);
      onSaved?.();
    },
  });
  const loading = useDelayedValue(project.isPending ? 'Loading setup script…' : undefined);
  const error = save.error ?? project.error;
  return (
    <div
      role="tabpanel"
      id="sf-project-setup-panel"
      aria-labelledby="sf-project-setup-tab"
      hidden={!active}
    >
      <div className="sf-project-slot sf-project-setup">
        <label htmlFor="sf-project-setup">Default setup script</label>
        <small>Runs in newly created managed worktrees.</small>
        <Input.TextArea
          id="sf-project-setup"
          spellCheck={false}
          value={draft?.text ?? saved}
          disabled={!project.data}
          readOnly={save.isPending}
          onChange={(event) => {
            save.reset();
            const text = event.target.value;
            setDraft((current) =>
              text === saved ? undefined : { base: current?.base ?? saved, text },
            );
          }}
        />
        <dl className="sf-project-env">
          {SETUP_ENV.map(([name, description]) => (
            <div key={name}>
              <dt>
                <code>{name}</code>
              </dt>
              <dd>{description}</dd>
            </div>
          ))}
        </dl>
        <div className="sf-project-message">
          {error ? (
            <div role="alert">
              {error.message}
              {project.error && (
                <>
                  {' '}
                  <Button size="small" type="text" onClick={() => project.refetch()}>
                    Retry
                  </Button>
                </>
              )}
            </div>
          ) : draft && isDirty && draft.base !== saved ? (
            <small role="status">
              The saved script changed elsewhere. Your draft is unchanged.
            </small>
          ) : save.isSuccess ? (
            <small role="status">Setup script saved.</small>
          ) : loading ? (
            <small role="status">{loading}</small>
          ) : null}
        </div>
      </div>
      <div className="sf-project-footer">
        <Button size="small" onClick={onClose}>
          Close
        </Button>
        <Button
          size="small"
          type="primary"
          disabled={!isDirty || !project.data}
          className="sf-stable-loading"
          loading={save.isPending}
          onClick={() => {
            if (draft && isDirty) save.mutate(draft.text);
          }}
        >
          Save
        </Button>
      </div>
    </div>
  );
}
