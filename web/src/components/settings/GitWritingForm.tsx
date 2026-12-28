import { useQuery, useQueryClient } from '@tanstack/react-query';
import { Button, Input, Segmented, Select, Spin } from 'antd';
import { useState } from 'react';
import { fetchWritingBackends } from '../../api/git';
import {
  fetchSettings,
  patchSettings,
  resetSettings,
  type SettingsSchemas,
  SettingsValidationError,
} from '../../api/settings';

/** Git writing namespaces can be edited and reset independently. */
const sections = { 'git.commit': 'Commit', 'git.review': 'MR / PR' } as const;
/** Labels for editable writing preferences. */
const labels: Record<string, string> = {
  backend: 'Backend',
  model: 'Model',
  thinking: 'Thinking',
  instructions: 'Instructions',
};
/** One resolved namespace and the edits not yet saved to it. */
type Namespace = SettingsSchemas['WebResolvedSettingsNamespace'];
/** Setting fields expose the actual effective and inherited values. */
type Field = SettingsSchemas['WebResolvedSettingField'];
/** An explicit empty string and a reset are different operations. */
type Edits = Record<string, string | null>;

/** Editing UI shared by global and project Git preferences. */
export function GitWritingForm({
  project,
  onClose,
}: {
  /** Project key, or global preferences if omitted. */ project?: string;
  /** Dismisses the project settings dialog. */ onClose?: () => void;
}) {
  const [section, setSection] = useState<keyof typeof sections>('git.commit');
  const settings = useQuery({
    queryKey: ['settings', project],
    queryFn: ({ signal }) => fetchSettings(project, signal),
  });
  const backends = useQuery({
    queryKey: ['settings', 'writingBackends'],
    queryFn: ({ signal }) => fetchWritingBackends(signal),
  });
  const namespace = settings.data?.namespaces.find(({ namespace }) => namespace === section);
  return (
    <section className="sf-git-settings" aria-label="Git writing preferences">
      {!project && <h3>Git writing</h3>}
      <Segmented<keyof typeof sections>
        aria-label="Writing preferences"
        className="sf-viewer-mode sf-git-settings-toggle"
        size="small"
        options={Object.entries(sections).map(([value, label]) => ({
          value: value as keyof typeof sections,
          label,
        }))}
        value={section}
        onChange={setSection}
      />
      {settings.error && (
        <div role="alert">
          {settings.error.message}{' '}
          <Button size="small" onClick={() => settings.refetch()}>
            Retry
          </Button>
        </div>
      )}
      {backends.error && (
        <div role="alert">
          {backends.error.message}{' '}
          <Button size="small" onClick={() => backends.refetch()}>
            Retry
          </Button>
        </div>
      )}
      {backends.data && !backends.data.backends.length && (
        <p>No isolated writing backend is configured.</p>
      )}
      {settings.isPending && <Spin />}
      {settings.data?.namespaces
        .filter(({ namespace }) => namespace in sections)
        .map((current) => (
          <div key={current.namespace} hidden={current !== namespace}>
            <NamespaceForm
              namespace={current}
              project={project}
              onClose={onClose}
              backends={backends.data?.backends ?? []}
            />
          </div>
        ))}
      {!namespace && onClose && (
        <div className="sf-project-footer">
          <Button size="small" onClick={onClose}>
            Close
          </Button>
          <Button size="small" type="primary" disabled>
            Save
          </Button>
        </div>
      )}
    </section>
  );
}

/** Displays the API’s effective source without inferring explicitness from the string value. */
function sourceLabel(field: Field, project?: string) {
  if (!project) return field.source === 'global' ? 'Global' : 'Default';
  if (field.explicit) return 'Project override';
  return field.source === 'global' ? 'Inherited (Global)' : 'Inherited (Default)';
}

/** Saves a sparse patch and retains edits on validation failure. */
function NamespaceForm({
  namespace,
  project,
  onClose,
  backends,
}: {
  /** Namespace being edited. */ namespace: Namespace;
  /** Project identity when editing overrides. */ project?: string;
  /** Dismisses the project settings dialog. */ onClose?: () => void;
  /** Backends advertised by the daemon. */ backends: SettingsSchemas['WebWritingBackend'][];
}) {
  const [edits, setEdits] = useState<Edits>({});
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<Error>();
  const client = useQueryClient();
  const persist = async (all = false) => {
    setBusy(true);
    setError(undefined);
    try {
      const values: NonNullable<SettingsSchemas['WebSettingsPatchRequest']['values']> = {};
      const reset: string[] = [];
      for (const [field, value] of Object.entries(edits)) {
        if (value === null) reset.push(field);
        else values[field] = { kind: 'string', string_value: value };
      }
      const result = all
        ? await resetSettings(namespace.namespace, project)
        : await patchSettings(namespace.namespace, { values, reset }, project);
      client.setQueryData<SettingsSchemas['WebSettingsListResponse']>(
        ['settings', project],
        (current) =>
          current && {
            namespaces: current.namespaces.map((item) =>
              item.namespace === result.namespace ? result : item,
            ),
          },
      );
      setEdits({});
      void client.invalidateQueries({ queryKey: ['settings'] });
    } catch (reason) {
      setError(reason instanceof Error ? reason : Error(String(reason)));
    } finally {
      setBusy(false);
    }
  };
  return (
    <form
      className="sf-git-settings-form"
      onSubmit={(event) => {
        event.preventDefault();
        void persist();
      }}
    >
      {namespace.fields.map((field) => {
        const edited = edits[field.key];
        const inherited = field.inherited_value.string_value ?? '';
        const value = edited === null ? inherited : (edited ?? field.value.string_value ?? '');
        const disabled = busy || (!!project && !field.allow_project_override);
        const label = labels[field.key] ?? field.key;
        const change = (next: string) =>
          setEdits((previous) => ({ ...previous, [field.key]: next }));
        return (
          <div key={field.key} className="sf-git-settings-field">
            <div className="sf-git-settings-label">
              <span>{label}</span> <small>{sourceLabel(field, project)}</small>
              {!field.explicit && edited === undefined && (
                <Button
                  size="small"
                  type="text"
                  disabled={disabled}
                  aria-label={`Set explicitly: ${label}`}
                  onClick={() => change(value)}
                >
                  Set explicitly
                </Button>
              )}
              {(field.explicit || typeof edited === 'string') && (
                <Button
                  size="small"
                  type="text"
                  disabled={disabled || edited === null}
                  aria-label={`${project ? 'Reset to inherited' : 'Reset'}: ${label}`}
                  onClick={() => setEdits((previous) => ({ ...previous, [field.key]: null }))}
                >
                  {project ? 'Reset to inherited' : 'Reset'}
                </Button>
              )}
            </div>
            {field.key === 'backend' ? (
              <Select
                aria-label={label}
                value={value}
                onChange={change}
                disabled={disabled}
                options={[
                  { value: '', label: 'Auto' },
                  ...backends.map((backend) => ({
                    value: backend.name,
                    label: backend.diagnostic
                      ? `${backend.name} · ${backend.diagnostic}`
                      : backend.name,
                    disabled: !backend.available,
                  })),
                ]}
              />
            ) : field.key === 'instructions' ? (
              <Input.TextArea
                aria-label={label}
                value={value}
                disabled={disabled}
                autoSize={{ minRows: 2, maxRows: 5 }}
                onChange={(event) => change(event.target.value)}
              />
            ) : (
              <Input
                aria-label={label}
                value={value}
                disabled={disabled}
                onChange={(event) => change(event.target.value)}
              />
            )}
            {error instanceof SettingsValidationError &&
              error.field_errors
                .filter((item) => item.field === field.key)
                .map(({ message }) => (
                  <div role="alert" key={message}>
                    {message}
                  </div>
                ))}
          </div>
        );
      })}
      {error && !(error instanceof SettingsValidationError) && (
        <div role="alert">{error.message}</div>
      )}
      <div className={onClose ? 'sf-project-footer' : undefined}>
        {project && namespace.fields.some((field) => field.explicit) && (
          <Button
            className="sf-git-settings-reset"
            size="small"
            disabled={busy}
            onClick={() => persist(true)}
          >
            Reset all overrides
          </Button>
        )}
        {onClose && (
          <Button size="small" onClick={onClose}>
            Close
          </Button>
        )}
        <Button
          type="primary"
          htmlType="submit"
          size="small"
          loading={busy}
          disabled={!Object.keys(edits).length}
        >
          Save
        </Button>
      </div>
    </form>
  );
}
