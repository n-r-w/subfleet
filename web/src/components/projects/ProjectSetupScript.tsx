import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { Input } from 'antd';
import { useState } from 'react';
import { getProject, updateProjectSetupScript } from '../../api/client';
import { useDelayedValue } from '../../state/useDelayedValue';
import { ReadIssue } from '../ui/ReadIssue';
import projectStyles from './ProjectDialogs.module.css';
import { useProjectDraft } from './projectDrafts';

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

/** Retains the script and its original saved value across tab changes. */
export function ProjectSetupScript({
  projectKey,
  active,
  onSaved,
}: {
  /** Selected project identity. */
  projectKey: string;
  /** Only request project details while the editor is visible. */
  active: boolean;
  /** Refreshes other workspace consumers after saving. */
  onSaved?: () => void;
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
  useProjectDraft(
    'setup',
    isDirty,
    () => save.mutateAsync(draft?.text ?? saved),
    () => {
      setDraft(undefined);
      save.reset();
    },
  );
  const error = save.error;
  return (
    <div
      role="tabpanel"
      id="sf-project-setup-panel"
      aria-labelledby="sf-project-setup-tab"
      hidden={!active}
    >
      <div className={`${projectStyles.slot} ${projectStyles.setup}`}>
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
        <dl className={projectStyles.env}>
          {SETUP_ENV.map(([name, description]) => (
            <div key={name}>
              <dt>
                <code>{name}</code>
              </dt>
              <dd>{description}</dd>
            </div>
          ))}
        </dl>
        <div className={projectStyles.message}>
          {error ? (
            <div role="alert">{error.message}</div>
          ) : project.error ? (
            <ReadIssue query={project} />
          ) : draft && isDirty && draft.base !== saved ? (
            <small role="status">
              The saved script changed elsewhere. Your draft is unchanged.
            </small>
          ) : loading ? (
            <small role="status">{loading}</small>
          ) : null}
        </div>
      </div>
    </div>
  );
}
