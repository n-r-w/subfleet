import { RightOutlined } from '@ant-design/icons';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { Button, Input, Segmented, Select, Spin } from 'antd';
import { useCallback, useEffect, useState } from 'react';
import { fetchWritingBackends } from '../../api/git';
import {
  fetchSettings,
  patchSettings,
  type SettingsSchemas,
  SettingsValidationError,
} from '../../api/settings';
import { editStringOverride, useProjectDraft } from '../projects/projectDrafts';
import { pickerAlign } from '../ui/popupAlign';
import { ReadIssue } from '../ui/ReadIssue';

/** Git writing namespaces can be edited and reset independently. */
const sections = { 'git.commit': 'Commit', 'git.review': 'MR / PR' } as const;
/** Accessible and tooltip text naming unsaved edits in Git writing sub-sections. */
const UNSAVED_CHANGES_LABEL = 'Unsaved changes';
const UNSAVED_CHANGES_IN_PREFIX = 'Unsaved changes in ';
/** Fixed prompt parts framing optional style instructions in the daemon format. */
const basePrompts: Record<keyof typeof sections, { task: string; outputFormat: string }> = {
  'git.commit': {
    task: 'Write a Git commit message for the staged changes.',
    outputFormat:
      'Output format:\nReturn only the commit message, without commentary or outer code fences.',
  },
  'git.review': {
    task: 'Write a pull or merge request title and description for the committed changes.',
    outputFormat:
      'Output format:\nStart the first line with the literal prefix TITLE: followed by the single-line title. Leave one blank line, then write the Markdown description. Return only this output, without commentary or outer code fences.',
  },
};
/** Common effort levels offered as one-click chips beneath the Thinking field. */
const thinkingPresets = ['minimal', 'low', 'medium', 'high'] as const;
/** Placeholder shown when a field delegates to the CLI's own default. */
const cliDefaultPlaceholder = 'CLI default';
/** Placeholder shown when style instructions are cleared. */
const instructionsPlaceholder = 'Optional style instructions';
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
}: {
  /** Project key, or global preferences if omitted. */ project?: string;
}) {
  const [section, setSection] = useState<keyof typeof sections>('git.commit');
  const [dirtySections, setDirtySections] = useState<ReadonlySet<string>>(() => new Set());
  const onDirtyChange = useCallback((namespaceName: string, dirty: boolean) => {
    setDirtySections((previous) => {
      if (previous.has(namespaceName) === dirty) return previous;
      const next = new Set(previous);
      if (dirty) next.add(namespaceName);
      else next.delete(namespaceName);
      return next;
    });
  }, []);
  const settings = useQuery({
    queryKey: ['settings', project],
    queryFn: ({ signal }) => fetchSettings(project, signal),
  });
  const backends = useQuery({
    queryKey: ['settings', 'writingBackends'],
    queryFn: ({ signal }) => fetchWritingBackends(signal),
  });
  const namespace = settings.data?.namespaces.find(({ namespace }) => namespace === section);
  const dirtySectionNames = Object.entries(sections)
    .filter(([key]) => dirtySections.has(key))
    .map(([, label]) => label)
    .join(', ');
  const dirtySectionSummary = dirtySectionNames
    ? `${UNSAVED_CHANGES_IN_PREFIX}${dirtySectionNames}`
    : undefined;
  return (
    <section className="sf-git-settings" aria-label="Git writing preferences">
      <Segmented<keyof typeof sections>
        aria-label="Writing preferences"
        aria-description={dirtySectionSummary}
        className="sf-viewer-mode sf-git-settings-toggle"
        size="small"
        options={Object.entries(sections).map(([value, label]) => ({
          value: value as keyof typeof sections,
          title: dirtySections.has(value) ? `${label} (${UNSAVED_CHANGES_LABEL})` : label,
          label: (
            <span className="sf-git-section-label">
              {label}
              {dirtySections.has(value) && <span className="sf-project-dot" aria-hidden="true" />}
            </span>
          ),
        }))}
        value={section}
        onChange={setSection}
      />
      <ReadIssue query={settings} />
      <ReadIssue query={backends} />
      {backends.data && !backends.data.backends.length && (
        <p className="sf-git-settings-empty">No isolated writing backend is configured.</p>
      )}
      {settings.data?.namespaces
        .filter(({ namespace }) => namespace in sections)
        .map((current) => (
          <div key={current.namespace} hidden={current !== namespace}>
            <NamespaceForm
              reveal={() => setSection(current.namespace as keyof typeof sections)}
              onDirtyChange={onDirtyChange}
              namespace={current}
              project={project}
              backends={backends.data?.backends ?? []}
            />
          </div>
        ))}
      {!namespace && settings.isPending && <Spin />}
    </section>
  );
}

/** Concise source badge shown only when it adds distinction without crowding narrow columns. */
function fieldBadge(
  field: Field,
  explicit: boolean,
  pendingReset: boolean,
  project?: string,
): { text: string; override: boolean } | undefined {
  if (project) {
    if (explicit) return { text: 'Project', override: true };
    if (pendingReset) return { text: 'Inherited', override: false };
    return { text: field.source === 'global' ? 'Global' : 'Default', override: false };
  }
  if (explicit) return { text: 'Custom', override: true };
  if (field.key === 'instructions') return { text: 'Default', override: false };
  return undefined;
}

/** Saves a sparse patch and retains edits on validation failure. */
function NamespaceForm({
  reveal,
  onDirtyChange,
  namespace,
  project,
  backends,
}: {
  /** Makes this namespace's validation errors visible. */ reveal: () => void;
  /** Reports dirty transitions for the segmented section indicator. */
  onDirtyChange: (namespaceName: string, dirty: boolean) => void;
  /** Namespace being edited. */ namespace: Namespace;
  /** Project identity when editing overrides. */ project?: string;
  /** Backends advertised by the daemon. */ backends: SettingsSchemas['WebWritingBackend'][];
}) {
  const [edits, setEdits] = useState<Edits>({});
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<Error>();
  const client = useQueryClient();
  const dirty = Object.keys(edits).length > 0;
  useEffect(() => {
    onDirtyChange(namespace.namespace, dirty);
    return () => onDirtyChange(namespace.namespace, false);
  }, [namespace.namespace, dirty, onDirtyChange]);
  const persist = async () => {
    setBusy(true);
    setError(undefined);
    try {
      const values: NonNullable<SettingsSchemas['WebSettingsPatchRequest']['values']> = {};
      const reset: string[] = [];
      for (const [field, value] of Object.entries(edits)) {
        if (value === null) reset.push(field);
        else values[field] = { kind: 'string', string_value: value };
      }
      const result = await patchSettings(namespace.namespace, { values, reset }, project);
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
      reveal();
      throw reason;
    } finally {
      setBusy(false);
    }
  };
  useProjectDraft(
    'git',
    dirty,
    () => persist(),
    () => {
      setEdits({});
      setError(undefined);
    },
  );
  const fieldState = (field: Field) => {
    const edited = edits[field.key];
    const inherited = field.inherited_value.string_value ?? '';
    const value = edited === null ? inherited : (edited ?? field.value.string_value ?? '');
    const explicit = edited === null ? false : typeof edited === 'string' ? true : field.explicit;
    const disabled = busy || (!!project && !field.allow_project_override);
    return {
      edited,
      value,
      explicit,
      disabled,
      label: labels[field.key] ?? field.key,
      badge: fieldBadge(field, explicit, edited === null, project),
    };
  };
  const fieldByKey = new Map(namespace.fields.map((item) => [item.key, item]));
  const execFields = ['backend', 'model', 'thinking']
    .map((key) => fieldByKey.get(key))
    .filter((item): item is Field => !!item);
  const instructionsField = fieldByKey.get('instructions');
  const remainingFields = namespace.fields.filter(
    ({ key }) => !['backend', 'model', 'thinking', 'instructions'].includes(key),
  );
  const renderField = (field: Field) => {
    const { edited, value, explicit, disabled, label, badge } = fieldState(field);
    const fieldErrors =
      error instanceof SettingsValidationError
        ? error.field_errors.filter((item) => item.field === field.key)
        : [];
    const hasError = fieldErrors.length > 0;
    const change = (next: string | null) => {
      setError(undefined);
      setEdits((previous) => editStringOverride(previous, field, next, project));
    };
    const resetField = () => change(null);
    return (
      <div key={field.key} className="sf-git-settings-field">
        <div className="sf-git-settings-label">
          <span>{label}</span>
          {badge && <small data-override={badge.override ? 'true' : undefined}>{badge.text}</small>}
          {explicit ? (
            <Button
              className="sf-inline-action"
              size="small"
              type="text"
              disabled={disabled || edited === null}
              aria-label={`${project ? 'Reset to inherited' : 'Reset'}: ${label}`}
              onClick={resetField}
            >
              {project ? 'Reset to inherited' : 'Reset'}
            </Button>
          ) : (
            field.key === 'instructions' &&
            value.trim() && (
              <Button
                className="sf-inline-action"
                size="small"
                type="text"
                disabled={disabled}
                aria-label={`Clear: ${label}`}
                onClick={() => change('')}
              >
                Clear
              </Button>
            )
          )}
        </div>
        {field.key === 'backend' ? (
          <Select
            popupAlign={pickerAlign}
            size="small"
            aria-label={label}
            aria-invalid={hasError || undefined}
            status={hasError ? 'error' : undefined}
            value={value}
            onChange={(next) => (!project && next === '' ? resetField() : change(next))}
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
            aria-invalid={hasError || undefined}
            status={hasError ? 'error' : undefined}
            placeholder={instructionsPlaceholder}
            value={value}
            disabled={disabled}
            autoSize={project ? false : { minRows: 3, maxRows: 5 }}
            onChange={(event) => change(event.target.value)}
          />
        ) : (
          <>
            <Input
              size="small"
              aria-label={label}
              aria-invalid={hasError || undefined}
              status={hasError ? 'error' : undefined}
              placeholder={cliDefaultPlaceholder}
              value={value}
              disabled={disabled}
              onChange={(event) => {
                const next = event.target.value;
                if (!project && next === '') resetField();
                else change(next);
              }}
            />
            {field.key === 'thinking' && (
              <fieldset className="sf-git-thinking-chips" aria-label="Thinking presets">
                {thinkingPresets.map((preset) => {
                  const active = value === preset;
                  return (
                    <button
                      key={preset}
                      type="button"
                      className="sf-git-chip"
                      aria-pressed={active}
                      disabled={disabled}
                      onClick={() => {
                        if (active) {
                          if (!project) resetField();
                          else change('');
                        } else {
                          change(preset);
                        }
                      }}
                    >
                      {preset}
                    </button>
                  );
                })}
              </fieldset>
            )}
          </>
        )}
        {fieldErrors.map(({ message }) => (
          <div role="alert" key={message}>
            {message}
          </div>
        ))}
      </div>
    );
  };
  const instructionsValue = instructionsField ? fieldState(instructionsField).value : '';
  const trimmedInstructions = instructionsValue.trim();
  const basePrompt =
    namespace.namespace in basePrompts
      ? basePrompts[namespace.namespace as keyof typeof sections]
      : undefined;
  return (
    <form className="sf-git-settings-form">
      {/* Enables native Enter submission across multi-input forms when Save lives in the shared host footer. */}
      <button type="submit" tabIndex={-1} aria-hidden="true" className="sf-hidden-submit" />
      <div className="sf-git-settings-slot">
        {execFields.length > 0 && (
          <div className="sf-git-exec-grid">{execFields.map(renderField)}</div>
        )}
        <div className="sf-prompt-workspace">
          {instructionsField && renderField(instructionsField)}
          {remainingFields.map(renderField)}
          {basePrompt && (
            <details open={Boolean(project)} className="sf-git-prompt-preview">
              <summary>
                <RightOutlined className="sf-git-prompt-chevron" aria-hidden />
                <span>View full prompt</span>
              </summary>
              <pre className="sf-git-prompt-pre">
                <span className="sf-git-prompt-fixed">{basePrompt.task}</span>
                {trimmedInstructions ? (
                  <>
                    {`\n\n${trimmedInstructions}`}
                    <span className="sf-git-prompt-fixed">{`\n\n---\n${basePrompt.outputFormat}`}</span>
                  </>
                ) : (
                  <span className="sf-git-prompt-fixed">{`\n\n${basePrompt.outputFormat}`}</span>
                )}
              </pre>
            </details>
          )}
        </div>
        {error && !(error instanceof SettingsValidationError) && (
          <div role="alert">{error.message}</div>
        )}
      </div>
      {project && namespace.fields.some((field) => field.explicit) && (
        <div className="sf-git-settings-actions">
          <Button
            className="sf-git-settings-reset"
            size="small"
            disabled={busy}
            onClick={() =>
              setEdits(
                Object.fromEntries(
                  namespace.fields
                    .filter((field) => field.explicit && field.allow_project_override)
                    .map((field) => [field.key, null]),
                ),
              )
            }
          >
            Reset all overrides
          </Button>
        </div>
      )}
    </form>
  );
}
