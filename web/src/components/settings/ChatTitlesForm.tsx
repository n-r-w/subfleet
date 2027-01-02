import { RightOutlined } from '@ant-design/icons';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { AutoComplete, Button, Input, Select, Spin, Switch } from 'antd';
import { type ReactNode, useEffect, useRef, useState } from 'react';
import { type ChatTitleSchemas, fetchChatTitleStatus } from '../../api/chatTitles';
import { suggestionNamespace } from '../../api/promptSuggestions';
import {
  boolSettingValue,
  fetchSettings,
  patchSettings,
  type SettingsSchemas,
  SettingsValidationError,
  stringSettingValue,
} from '../../api/settings';
import { formatFullDateTime, formatRelativeAgo } from '../../utils/time';
import { editOverride, editStringOverride, useProjectDraft } from '../projects/projectDrafts';
import { pickerAlign } from '../ui/popupAlign';
import { ReadIssue } from '../ui/ReadIssue';
import './chat-title-settings.css';

/** Shared settings namespace for automatic chat title generation. */
const CHAT_TITLE_NAMESPACE = 'chat.title';
/** Field keys for title generation and prompt suggestions. */
const FIELD_KEYS = {
  enabled: 'enabled',
  backend: 'backend',
  model: 'model',
  thinking: 'thinking',
  instructions: 'instructions',
  prompt: 'prompt',
  interval: 'interval_seconds',
} as const;
/** Common effort levels suggested alongside free-form input. */
const THINKING_PRESETS = ['minimal', 'low', 'medium', 'high'] as const;
/** Ordered execution fields rendered across the global 3-column grid. */
const EXEC_FIELD_KEYS = [FIELD_KEYS.backend, FIELD_KEYS.model, FIELD_KEYS.thinking] as const;
/** Placeholder shown when a field delegates to the CLI's own default. */
const CLI_DEFAULT_PLACEHOLDER = 'CLI default';
/** Placeholder shown when title instructions are empty without an explicit clear override. */
const INSTRUCTIONS_PLACEHOLDER = 'Optional title instructions';
/** Placeholder shown when title instructions are explicitly cleared to use built-in framing only. */
const CLEARED_INSTRUCTIONS_PLACEHOLDER = 'No extra instructions (built-in framing only)';
/** Label for automatic backend selection in the Backend select. */
const AUTO_BACKEND_LABEL = 'Auto';
/** Bounded popup class allowing unavailable backend diagnostics to wrap clearly beyond the narrow trigger column. */
const BACKEND_POPUP_CLASS = 'sf-chat-title-backend-popup';
/** Separator used between backend name and status/time metadata. */
const META_SEPARATOR = ' · ';
/** Accessible section label for the chat title preferences form. */
const FORM_ARIA_LABEL = 'Chat title preferences';
/** Accessible fieldset label for thinking effort quick-select chips. */
const THINKING_PRESETS_ARIA_LABEL = 'Thinking presets';
/** Visible labels and copy shared across global and project chat title views. */
const COPY = {
  toggleHeading: 'Automatic chat titles',
  toggleDescription:
    'Generate a concise single-line title in the background from the first prompt. Spends tokens on the selected backend.',
  lastFailureHeading: 'Last generation failed',
  noBackendsNotice: 'No eligible text-generation backend is configured.',
  globalOffProjectNote:
    'Automatic chat titles are currently off in global Settings. Backend, model, and toggle are inherited globally.',
  globalBackendErrorPrefix: 'Inherited backend in global Settings: ',
  viewFullPrompt: 'View full prompt',
  fullPrompt: 'Full prompt',
  hidePreview: 'Hide preview',
  reset: 'Reset',
  resetToInherited: 'Reset to inherited',
  clear: 'Clear',
} as const;
/** Prompt suggestions use a complete system prompt rather than optional title instructions. */
const suggestionCopy = {
  label: 'Prompt suggestion preferences',
  promptPlaceholder: 'System prompt required. Use Reset to restore it.',
  toggleHeading: 'Automatic prompt suggestions',
  toggleDescription:
    'Suggest the next message after 3 seconds with an empty editor in a visible tab. Press Tab to accept or Esc to dismiss. The interval applies across all chats. Uses tokens on the selected backend.',
  globalOffProjectNote:
    'Prompt suggestions are off in global Settings. Backend, model, thinking level and interval are inherited.',
} as const;

/** Labels for editable text-generation preferences. */
const FIELD_LABELS: Record<string, string> = {
  [FIELD_KEYS.backend]: 'Backend',
  [FIELD_KEYS.model]: 'Model',
  [FIELD_KEYS.thinking]: 'Thinking',
  [FIELD_KEYS.instructions]: 'Instructions',
  [FIELD_KEYS.prompt]: 'System prompt',
  [FIELD_KEYS.interval]: 'Min. interval (seconds)',
};
/** Provenance badge labels derived from resolved shared-settings metadata. */
const BADGE_LABELS = {
  project: 'Project',
  inherited: 'Inherited',
  global: 'Global',
  default: 'Default',
  custom: 'Custom',
} as const;

/** One resolved settings namespace returned by the Operator API. */
type Namespace = SettingsSchemas['WebResolvedSettingsNamespace'];
/** One resolved setting field exposing effective, inherited, and default values. */
type Field = SettingsSchemas['WebResolvedSettingField'];
/** Sparse pending edits: boolean or string sets an explicit value, null resets to inherited/default. */
type EditValue = string | boolean | null;
/** Map of unsaved sparse edits keyed by setting field key. */
type Edits = Record<string, EditValue>;
/** Option entry rendered inside the global Backend selector. */
type BackendSelectOption = {
  /** Backend name or empty string for automatic selection. */
  value: string;
  /** Concise label displayed in the closed trigger and option heading. */
  label: string;
  /** Raw tooltip text preserving full backend availability diagnostics. */
  title?: string;
  /** Disables unavailable backends while keeping diagnostics inspectable. */
  disabled?: boolean;
  /** Raw availability diagnostic for two-line option formatting. */
  diagnostic?: string;
};

/** Global and registered-project preferences for titles and next prompts. */
export function ChatTitlesForm({
  project,
  projectName,
  active = true,
  suggestions = false,
}: {
  /** Edit prompt suggestions instead of chat titles. */
  suggestions?: boolean;
  /** Registered project key, or global preferences if omitted. */
  project?: string;
  /** Visible project display name substituted into the prompt preview. */
  projectName?: string;
  /** Refetches global status diagnostics when a kept-mounted global tab becomes active again. */
  active?: boolean;
}) {
  const settings = useQuery({
    queryKey: ['settings', project],
    queryFn: ({ signal }) => fetchSettings(project, signal),
  });
  // Only global backend pickers and title previews consume title status.
  const needsStatus = !project || !suggestions;
  const status = useQuery({
    enabled: needsStatus,
    queryKey: ['settings', 'chatTitleStatus'],
    queryFn: ({ signal }) => fetchChatTitleStatus(signal),
  });
  const { refetch: refetchStatus } = status;
  const wasActiveRef = useRef(active);

  // Refresh status diagnostics whenever a kept-mounted global tab is reactivated without clearing unsaved edits.
  useEffect(() => {
    if (!project && active && !wasActiveRef.current) {
      void refetchStatus();
    }
    wasActiveRef.current = active;
  }, [project, active, refetchStatus]);

  const namespace = settings.data?.namespaces.find(
    (item) => item.namespace === (suggestions ? suggestionNamespace : CHAT_TITLE_NAMESPACE),
  );
  const issues = (
    <>
      <ReadIssue query={settings} />
      {needsStatus && <ReadIssue query={status} />}
    </>
  );

  return (
    <section
      className="sf-chat-title-settings"
      aria-label={suggestions ? suggestionCopy.label : FORM_ARIA_LABEL}
    >
      {namespace ? (
        <ChatTitlesNamespaceForm
          issues={issues}
          namespace={namespace}
          statusData={status.data}
          project={project}
          projectName={projectName}
        />
      ) : (
        <div className="sf-chat-title-settings-slot">
          {issues}
          {settings.isPending && <Spin />}
        </div>
      )}
    </section>
  );
}

/** Concise source badge derived solely from resolved shared-settings provenance metadata. */
function fieldBadge(
  field: Field,
  explicit: boolean,
  pendingReset: boolean,
  project?: string,
): { text: string; override: boolean } | undefined {
  if (project) {
    if (explicit) return { text: BADGE_LABELS.project, override: true };
    if (pendingReset) return { text: BADGE_LABELS.inherited, override: false };
    return {
      text: field.source === 'global' ? BADGE_LABELS.global : BADGE_LABELS.default,
      override: false,
    };
  }
  if (explicit) return { text: BADGE_LABELS.custom, override: true };
  if (field.key === FIELD_KEYS.instructions || field.key === FIELD_KEYS.prompt)
    return { text: BADGE_LABELS.default, override: false };
  return undefined;
}

/** Substitutes the visible project display name into the server prompt placeholder when in project scope. */
function substituteProjectPlaceholder(
  text: string,
  placeholder: string,
  projectName?: string,
): string {
  const clean = projectName?.trim().replace(/\s+/g, ' ');
  if (!clean || !placeholder) return text;
  // Match Go's %q inner escaping for quotes and backslashes inside the template's outer quotes.
  const escaped = JSON.stringify(clean).slice(1, -1);
  return text.replaceAll(placeholder, () => escaped);
}

/** Formats a validation failure targeting a field not rendered in the current form scope. */
function formatUnrenderedFieldError(
  item: SettingsSchemas['WebSettingFieldError'],
  project?: string,
): string {
  if (project && item.field === FIELD_KEYS.backend) {
    return `${COPY.globalBackendErrorPrefix}${item.message}`;
  }
  return item.message;
}

/** Renders the contextual last-failure warning banner in global Settings. */
function LastFailureBanner({
  failure,
}: {
  /** Most recent background chat-title generation failure from status. */
  failure: ChatTitleSchemas['WebChatTitleFailure'];
}) {
  const validTimestamp = Number.isFinite(failure.occurred_at_ms) && failure.occurred_at_ms > 0;
  const occurredIso = validTimestamp ? new Date(failure.occurred_at_ms).toISOString() : '';
  const relativeAge = validTimestamp ? formatRelativeAgo(failure.occurred_at_ms) : '';
  const fullTimestamp = occurredIso ? formatFullDateTime(occurredIso) : '';
  return (
    <div className="sf-chat-title-failure" role="status">
      <div className="sf-chat-title-failure-head">
        <span>{COPY.lastFailureHeading}</span>
        {(failure.backend || relativeAge) && (
          <span className="sf-chat-title-failure-meta">
            {failure.backend}
            {failure.backend && relativeAge ? META_SEPARATOR : null}
            {relativeAge && (
              <time dateTime={occurredIso} title={fullTimestamp}>
                {relativeAge}
              </time>
            )}
          </span>
        )}
      </div>
      <pre className="sf-chat-title-failure-detail">{failure.error}</pre>
    </div>
  );
}

/** Frames live instructions with the daemon template in either settings scope. */
function PromptPreview({
  template,
  instructions,
  projectName,
}: {
  /** Single-source prompt template framing returned by GET /api/v1/web/chat-titles/status. */
  template: ChatTitleSchemas['WebChatTitlePromptTemplate'];
  /** Current instructions value including unsaved edits. */
  instructions: string;
  /** Visible project name in project mode, or undefined in global mode to preserve the placeholder. */
  projectName?: string;
}) {
  const trimmed = instructions.trim();
  const before = substituteProjectPlaceholder(
    template.before_instructions,
    template.project_placeholder,
    projectName,
  );
  const emptyPrompt = substituteProjectPlaceholder(
    template.empty_instructions_prompt,
    template.project_placeholder,
    projectName,
  );
  return (
    <pre className="sf-chat-title-prompt-pre">
      {trimmed ? (
        <>
          <span className="sf-chat-title-prompt-fixed">{before}</span>
          <span className="sf-title-instructions">{trimmed}</span>
          <span className="sf-chat-title-prompt-fixed">{template.after_instructions}</span>
        </>
      ) : (
        <span className="sf-chat-title-prompt-fixed">{emptyPrompt}</span>
      )}
    </pre>
  );
}

/** Saves sparse generation preferences and retains edits on validation failure. */
function ChatTitlesNamespaceForm({
  issues,
  namespace,
  statusData,
  project,
  projectName,
}: {
  /** Query failure diagnostics rendered inside the scrollable form slot. */
  issues: ReactNode;
  /** Resolved title or suggestion settings namespace. */
  namespace: Namespace;
  /** Latest status payload when loaded. */
  statusData?: ChatTitleSchemas['WebChatTitleStatusResponse'];
  /** Registered project key when editing project overrides. */
  project?: string;
  /** Visible project display name for prompt preview substitution. */
  projectName?: string;
}) {
  const suggestions = namespace.namespace === suggestionNamespace;
  const copy = suggestions ? suggestionCopy : COPY;
  const globalTitles = !project && !suggestions;
  const [previewOpen, setPreviewOpen] = useState(false);
  const promptKey = suggestions ? FIELD_KEYS.prompt : FIELD_KEYS.instructions;
  const [edits, setEdits] = useState<Edits>({});
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<Error>();
  const client = useQueryClient();

  const persist = async () => {
    setBusy(true);
    setError(undefined);
    try {
      const values: NonNullable<SettingsSchemas['WebSettingsPatchRequest']['values']> = {};
      const reset: string[] = [];
      for (const [field, value] of Object.entries(edits)) {
        if (value === null || (field === FIELD_KEYS.interval && value === '')) reset.push(field);
        else if (typeof value === 'boolean') values[field] = boolSettingValue(value);
        else values[field] = stringSettingValue(value);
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
      // Abort pending polls and remove even a completed proposal from the previous settings.
      if (suggestions) void client.resetQueries({ queryKey: [suggestionNamespace] });
      // Invalidating ['settings'] refreshes both resolved settings scopes and ['settings', 'chatTitleStatus'].
      void client.invalidateQueries({ queryKey: ['settings'] });
    } catch (reason) {
      // On narrow screens the preview replaces the editor and its inline errors.
      if (
        reason instanceof SettingsValidationError &&
        reason.field_errors.some((item) => item.field === promptKey)
      ) {
        setPreviewOpen(false);
      }
      setError(reason instanceof Error ? reason : Error(String(reason)));
      throw reason;
    } finally {
      setBusy(false);
    }
  };
  useProjectDraft(
    suggestions ? 'suggestions' : 'titles',
    Object.keys(edits).length > 0,
    () => persist(),
    () => {
      setEdits({});
      setError(undefined);
    },
  );

  const fieldByKey = new Map(namespace.fields.map((item) => [item.key, item]));
  const enabledField = fieldByKey.get(FIELD_KEYS.enabled);
  const instructionsField = fieldByKey.get(promptKey);
  const execFields = (suggestions ? [...EXEC_FIELD_KEYS, FIELD_KEYS.interval] : EXEC_FIELD_KEYS)
    .map((key) => fieldByKey.get(key))
    .filter((item): item is Field => !!item);
  const backends = statusData?.backends ?? [];
  const renderedFieldKeys = new Set<string>([
    ...(!project && enabledField ? [enabledField.key] : []),
    ...(!project ? execFields.map((item) => item.key) : []),
    ...(instructionsField ? [instructionsField.key] : []),
  ]);
  const unrenderedValidationErrors =
    error instanceof SettingsValidationError
      ? Array.from(
          new Map(
            error.field_errors
              .filter((item) => !renderedFieldKeys.has(item.field))
              .map((item) => [`${item.field}:${item.message}`, item]),
          ).values(),
        )
      : [];
  const showGenericError =
    Boolean(error) &&
    (!(error instanceof SettingsValidationError) || error.field_errors.length === 0);

  const boolFieldValue = (field: Field): boolean => {
    const edited = edits[field.key];
    if (edited === null) return Boolean(field.inherited_value.bool_value);
    if (typeof edited === 'boolean') return edited;
    return Boolean(field.value.bool_value);
  };

  const stringFieldState = (field: Field) => {
    const edited = edits[field.key];
    const inherited = field.inherited_value.string_value ?? '';
    const value =
      edited === null
        ? inherited
        : typeof edited === 'string'
          ? edited
          : (field.value.string_value ?? '');
    const explicit = edited === null ? false : typeof edited === 'string' ? true : field.explicit;
    const disabled = busy || (!!project && !field.allow_project_override);
    return {
      edited,
      value,
      explicit,
      disabled,
      label: FIELD_LABELS[field.key] ?? field.key,
      badge: fieldBadge(field, explicit, edited === null, project),
    };
  };

  const fieldErrorsFor = (key: string) =>
    error instanceof SettingsValidationError
      ? error.field_errors.filter((item) => item.field === key)
      : [];

  const renderFieldErrors = (key: string) => {
    const items = fieldErrorsFor(key);
    return items.length > 0
      ? items.map(({ message }) => (
          <div role="alert" key={message}>
            {message}
          </div>
        ))
      : null;
  };

  const renderStringField = (field: Field) => {
    const { value, explicit, disabled, label, badge } = stringFieldState(field);
    const hasError = fieldErrorsFor(field.key).length > 0;
    const change = (next: string | null) => {
      setError(undefined);
      setEdits((previous) => editStringOverride<EditValue>(previous, field, next, project));
    };
    const resetField = () => change(null);
    return (
      <div key={field.key} data-field={field.key} className="sf-chat-title-field">
        <div className="sf-chat-title-label">
          <span>{label}</span>
          {!globalTitles && badge && (
            <small data-override={badge.override ? 'true' : undefined}>{badge.text}</small>
          )}
          {explicit ? (
            <Button
              className="sf-inline-action"
              size="small"
              type="text"
              disabled={disabled}
              aria-label={`${project ? COPY.resetToInherited : COPY.reset}: ${label}`}
              onClick={resetField}
            >
              {project ? COPY.resetToInherited : COPY.reset}
            </Button>
          ) : (
            field.key === FIELD_KEYS.instructions &&
            value.trim() && (
              <Button
                className="sf-inline-action"
                size="small"
                type="text"
                disabled={disabled}
                aria-label={`${COPY.clear}: ${label}`}
                onClick={() => change('')}
              >
                {COPY.clear}
              </Button>
            )
          )}
          {globalTitles &&
            field.key === promptKey &&
            statusData?.prompt_template &&
            !previewOpen && (
              <Button
                className="sf-inline-action"
                size="small"
                type="text"
                onClick={() => setPreviewOpen(true)}
              >
                {COPY.viewFullPrompt}
              </Button>
            )}
        </div>
        {field.key === FIELD_KEYS.backend ? (
          <Select<string, BackendSelectOption>
            popupAlign={pickerAlign}
            size="small"
            aria-label={label}
            aria-invalid={hasError || undefined}
            status={hasError ? 'error' : undefined}
            value={value}
            onChange={(next) => (next === '' ? resetField() : change(next))}
            disabled={disabled}
            popupMatchSelectWidth={false}
            classNames={{ popup: { root: BACKEND_POPUP_CLASS } }}
            options={[
              { value: '', label: AUTO_BACKEND_LABEL, title: AUTO_BACKEND_LABEL },
              ...backends.map((backend) => ({
                value: backend.name,
                label: backend.name,
                title: backend.diagnostic ?? backend.name,
                disabled: !backend.available,
                diagnostic: backend.diagnostic,
              })),
            ]}
            optionRender={(option) => {
              const diagnostic = option.data.diagnostic;
              if (!diagnostic) return option.data.label;
              return (
                <div className="sf-chat-title-backend-option">
                  <span className="sf-chat-title-backend-option-name">{option.data.label}</span>
                  <span className="sf-chat-title-backend-option-diag">{diagnostic}</span>
                </div>
              );
            }}
          />
        ) : field.key === promptKey ? (
          <Input.TextArea
            aria-label={label}
            aria-invalid={hasError || undefined}
            status={hasError ? 'error' : undefined}
            placeholder={
              suggestions
                ? suggestionCopy.promptPlaceholder
                : explicit && value === ''
                  ? CLEARED_INSTRUCTIONS_PLACEHOLDER
                  : INSTRUCTIONS_PLACEHOLDER
            }
            value={value}
            disabled={disabled}
            autoSize={suggestions && !project ? { minRows: 3, maxRows: 5 } : false}
            onChange={(event) => change(event.target.value)}
          />
        ) : globalTitles && field.key === FIELD_KEYS.thinking ? (
          <AutoComplete
            size="small"
            aria-label={label}
            aria-invalid={hasError || undefined}
            status={hasError ? 'error' : undefined}
            placeholder={CLI_DEFAULT_PLACEHOLDER}
            options={THINKING_PRESETS.map((value) => ({ value, title: value }))}
            value={value}
            disabled={disabled}
            onChange={(next: string) => change(next || null)}
          />
        ) : (
          <>
            <Input
              size="small"
              aria-label={label}
              aria-invalid={hasError || undefined}
              status={hasError ? 'error' : undefined}
              type={field.key === FIELD_KEYS.interval ? 'number' : 'text'}
              min={field.key === FIELD_KEYS.interval ? 1 : undefined}
              onBlur={() => {
                if (field.key === FIELD_KEYS.interval && !value) resetField();
              }}
              placeholder={
                field.key === FIELD_KEYS.interval
                  ? field.default_value.string_value
                  : CLI_DEFAULT_PLACEHOLDER
              }
              value={value}
              disabled={disabled}
              onChange={(event) => {
                const next = event.target.value;
                if (next === '' && field.key !== FIELD_KEYS.interval) resetField();
                else change(next);
              }}
            />
            {field.key === FIELD_KEYS.thinking && (
              <fieldset
                className="sf-chat-title-thinking-chips"
                aria-label={THINKING_PRESETS_ARIA_LABEL}
              >
                {THINKING_PRESETS.map((preset) => {
                  const active = value === preset;
                  return (
                    <button
                      key={preset}
                      type="button"
                      className="sf-chat-title-chip"
                      aria-pressed={active}
                      disabled={disabled}
                      onClick={() => {
                        if (active) resetField();
                        else change(preset);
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
        {renderFieldErrors(field.key)}
      </div>
    );
  };

  const instructionsValue = instructionsField ? stringFieldState(instructionsField).value : '';
  const preview = !suggestions && statusData?.prompt_template && (
    <PromptPreview
      template={statusData.prompt_template}
      instructions={instructionsValue}
      projectName={project ? projectName : undefined}
    />
  );
  const globalDisabledInProject = Boolean(
    project && enabledField && !enabledField.value.bool_value,
  );

  return (
    <form className="sf-chat-title-settings-form">
      {/* Enables native Enter submission across multi-input forms when Save lives in the shared host footer. */}
      <button type="submit" tabIndex={-1} aria-hidden="true" className="sf-hidden-submit" />
      <div className="sf-chat-title-settings-slot">
        {issues}
        {!project && enabledField && (
          <div className="sf-chat-title-field">
            <div className="sf-chat-title-toggle-row">
              <div className="sf-chat-title-toggle-copy">
                <div className="sf-chat-title-toggle-heading">{copy.toggleHeading}</div>
                <div className="sf-chat-title-toggle-desc">{copy.toggleDescription}</div>
              </div>
              <Switch
                size="small"
                className="sf-chat-title-toggle-switch"
                aria-label={copy.toggleHeading}
                checked={boolFieldValue(enabledField)}
                disabled={busy}
                onChange={(checked) => {
                  setError(undefined);
                  setEdits((previous) =>
                    editOverride<EditValue>(
                      previous,
                      enabledField.key,
                      checked,
                      Boolean(enabledField.value.bool_value),
                    ),
                  );
                }}
              />
            </div>
            {renderFieldErrors(enabledField.key)}
          </div>
        )}
        {!suggestions && !project && statusData?.last_failure && (
          <LastFailureBanner failure={statusData.last_failure} />
        )}
        {!project && statusData && statusData.backends.length === 0 && (
          <p className="sf-chat-title-empty">{COPY.noBackendsNotice}</p>
        )}
        {globalDisabledInProject && (
          <div className="sf-chat-title-note">{copy.globalOffProjectNote}</div>
        )}
        {!project && execFields.length > 0 && (
          <div className="sf-chat-title-exec-grid">{execFields.map(renderStringField)}</div>
        )}
        <div className="sf-prompt-workspace">
          {instructionsField && renderStringField(instructionsField)}
          {preview &&
            (project ? (
              <details open className="sf-chat-title-prompt-preview">
                <summary>
                  <RightOutlined className="sf-chat-title-prompt-chevron" aria-hidden />
                  <span>{COPY.viewFullPrompt}</span>
                </summary>
                {preview}
              </details>
            ) : (
              previewOpen && (
                <section className="sf-title-preview" aria-label={COPY.fullPrompt}>
                  <div className="sf-chat-title-label">
                    <span>{COPY.fullPrompt}</span>
                    <Button
                      className="sf-inline-action"
                      size="small"
                      type="text"
                      onClick={() => setPreviewOpen(false)}
                    >
                      <span className="sf-title-hide">{COPY.hidePreview}</span>
                      <span className="sf-title-return">
                        {FIELD_LABELS[FIELD_KEYS.instructions]}
                      </span>
                    </Button>
                  </div>
                  {preview}
                </section>
              )
            ))}
        </div>
        {unrenderedValidationErrors.map((item) => (
          <div role="alert" key={`${item.field}:${item.message}`}>
            {formatUnrenderedFieldError(item, project)}
          </div>
        ))}
        {showGenericError && error && <div role="alert">{error.message}</div>}
      </div>
    </form>
  );
}
