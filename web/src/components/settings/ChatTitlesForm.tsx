import { RightOutlined } from '@ant-design/icons';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { Button, Input, Select, Spin, Switch } from 'antd';
import { type ReactNode, useEffect, useRef, useState } from 'react';
import { type ChatTitleSchemas, fetchChatTitleStatus } from '../../api/chatTitles';
import {
  boolSettingValue,
  fetchSettings,
  patchSettings,
  type SettingsSchemas,
  SettingsValidationError,
  stringSettingValue,
} from '../../api/settings';
import { formatFullDateTime, formatRelativeAgo } from '../../utils/time';
import { ReadIssue } from '../ui/ReadIssue';
import './chat-title-settings.css';

/** Shared settings namespace for automatic chat title generation. */
const CHAT_TITLE_NAMESPACE = 'chat.title';
/** Common effort levels offered as one-click chips beneath the Thinking field. */
const THINKING_PRESETS = ['minimal', 'low', 'medium', 'high'] as const;
/** Ordered execution fields rendered across the global 3-column grid. */
const EXEC_FIELD_KEYS = ['backend', 'model', 'thinking'] as const;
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
/** Prefix for concise missing-executable backend availability diagnostics. */
const EXECUTABLE_NOT_FOUND_PREFIX = 'Executable not found: ';
/** Prefix for concise permission-denied backend availability diagnostics. */
const EXECUTABLE_PERMISSION_DENIED_PREFIX = 'Permission denied: ';
/** Pattern matching Subfleet's proc.LookPath error wrapper around a quoted executable path. */
const LOOK_PATH_ERROR_PATTERN =
  /^find executable "((?:\\.|[^"\\])*)"(?: on configured PATH)?:\s*(.+)$/;
/** Substrings indicating a missing executable inside a proc.LookPath error tail. */
const MISSING_EXECUTABLE_MARKERS = [
  'no such file or directory',
  'executable file not found',
  'file does not exist',
] as const;
/** Substring indicating an unexecutable or permission-denied binary inside a proc.LookPath error tail. */
const PERMISSION_DENIED_MARKER = 'permission denied';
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
  close: 'Close',
  save: 'Save',
  reset: 'Reset',
  clear: 'Clear',
} as const;
/** Labels for editable string chat-title preferences. */
const FIELD_LABELS: Record<string, string> = {
  backend: 'Backend',
  model: 'Model',
  thinking: 'Thinking',
  instructions: 'Instructions',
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

/** Editing UI shared by global and registered-project chat title preferences. */
export function ChatTitlesForm({
  project,
  projectName,
  active = true,
  onClose,
}: {
  /** Registered project key, or global preferences if omitted. */
  project?: string;
  /** Visible project display name substituted into the prompt preview. */
  projectName?: string;
  /** Refetches status diagnostics when a kept-mounted tab becomes active again. */
  active?: boolean;
  /** Dismisses the containing settings dialog. */
  onClose?: () => void;
}) {
  const settings = useQuery({
    queryKey: ['settings', project],
    queryFn: ({ signal }) => fetchSettings(project, signal),
  });
  const status = useQuery({
    queryKey: ['settings', 'chatTitleStatus'],
    queryFn: ({ signal }) => fetchChatTitleStatus(signal),
  });
  const { refetch: refetchStatus } = status;
  const wasActiveRef = useRef(active);

  // Refresh status diagnostics whenever a kept-mounted global tab is reactivated without clearing unsaved edits.
  useEffect(() => {
    if (active && !wasActiveRef.current) {
      void refetchStatus();
    }
    wasActiveRef.current = active;
  }, [active, refetchStatus]);

  const namespace = settings.data?.namespaces.find(
    (item) => item.namespace === CHAT_TITLE_NAMESPACE,
  );
  const issues = (
    <>
      <ReadIssue query={settings} />
      <ReadIssue query={status} />
    </>
  );

  return (
    <section className="sf-chat-title-settings" aria-label={FORM_ARIA_LABEL}>
      {namespace ? (
        <ChatTitlesNamespaceForm
          issues={issues}
          namespace={namespace}
          statusData={status.data}
          project={project}
          projectName={projectName}
          onClose={onClose}
        />
      ) : (
        <>
          <div
            className={
              onClose
                ? 'sf-settings-slot sf-chat-title-settings-slot'
                : 'sf-chat-title-settings-slot'
            }
          >
            {issues}
            {settings.isPending && <Spin />}
          </div>
          {onClose && (
            <div className="sf-project-footer">
              <Button size="small" onClick={onClose}>
                {COPY.close}
              </Button>
              <Button size="small" type="primary" disabled>
                {COPY.save}
              </Button>
            </div>
          )}
        </>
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
  if (field.key === 'instructions') return { text: BADGE_LABELS.default, override: false };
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

/** Translates Subfleet's proc.LookPath wrappers into concise status text while preserving other diagnostics verbatim. */
function formatBackendDiagnostic(diagnostic: string): string {
  const match = LOOK_PATH_ERROR_PATTERN.exec(diagnostic.trim());
  if (!match) return diagnostic;
  const [, rawBin, rawTail] = match;
  if (!rawBin || !rawTail) return diagnostic;
  let bin = rawBin;
  try {
    bin = JSON.parse(`"${rawBin}"`) as string;
  } catch {
    // Keep the raw captured token if unescaping fails.
  }
  const tail = rawTail.toLowerCase();
  if (MISSING_EXECUTABLE_MARKERS.some((marker) => tail.includes(marker))) {
    return `${EXECUTABLE_NOT_FOUND_PREFIX}${bin}`;
  }
  if (tail.includes(PERMISSION_DENIED_MARKER)) {
    return `${EXECUTABLE_PERMISSION_DENIED_PREFIX}${bin}`;
  }
  return diagnostic;
}

/** Formats a validation failure targeting a field not rendered in the current form scope. */
function formatUnrenderedFieldError(
  item: SettingsSchemas['WebSettingFieldError'],
  project?: string,
): string {
  if (project && item.field === 'backend') {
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

/** Renders the collapsible live full-prompt preview directly from the daemon prompt template. */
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
    <details
      className="sf-chat-title-prompt-preview"
      onToggle={(event) => {
        if (event.currentTarget.open && typeof event.currentTarget.scrollIntoView === 'function') {
          event.currentTarget.scrollIntoView({ block: 'nearest' });
        }
      }}
    >
      <summary>
        <RightOutlined className="sf-chat-title-prompt-chevron" aria-hidden />
        <span>{COPY.viewFullPrompt}</span>
      </summary>
      <pre className="sf-chat-title-prompt-pre">
        {trimmed ? (
          <>
            <span className="sf-chat-title-prompt-fixed">{before}</span>
            {trimmed}
            <span className="sf-chat-title-prompt-fixed">{template.after_instructions}</span>
          </>
        ) : (
          <span className="sf-chat-title-prompt-fixed">{emptyPrompt}</span>
        )}
      </pre>
    </details>
  );
}

/** Saves sparse boolean and string patches for chat.title and retains edits on validation failure. */
function ChatTitlesNamespaceForm({
  issues,
  namespace,
  statusData,
  project,
  projectName,
  onClose,
}: {
  /** Query failure diagnostics rendered inside the scrollable form slot. */
  issues: ReactNode;
  /** Resolved chat.title settings namespace. */
  namespace: Namespace;
  /** Latest status payload when loaded. */
  statusData?: ChatTitleSchemas['WebChatTitleStatusResponse'];
  /** Registered project key when editing project overrides. */
  project?: string;
  /** Visible project display name for prompt preview substitution. */
  projectName?: string;
  /** Dismisses the containing settings dialog. */
  onClose?: () => void;
}) {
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
        if (value === null) reset.push(field);
        else if (typeof value === 'boolean') values[field] = boolSettingValue(value);
        else values[field] = stringSettingValue(value);
      }
      const result = await patchSettings(CHAT_TITLE_NAMESPACE, { values, reset }, project);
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
      // Invalidating ['settings'] refreshes both resolved settings scopes and ['settings', 'chatTitleStatus'].
      void client.invalidateQueries({ queryKey: ['settings'] });
    } catch (reason) {
      setError(reason instanceof Error ? reason : Error(String(reason)));
    } finally {
      setBusy(false);
    }
  };

  const fieldByKey = new Map(namespace.fields.map((item) => [item.key, item]));
  const enabledField = fieldByKey.get('enabled');
  const instructionsField = fieldByKey.get('instructions');
  const execFields = EXEC_FIELD_KEYS.map((key) => fieldByKey.get(key)).filter(
    (item): item is Field => !!item,
  );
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

  const renderFieldErrors = (key: string) =>
    error instanceof SettingsValidationError
      ? error.field_errors
          .filter((item) => item.field === key)
          .map(({ message }) => (
            <div role="alert" key={message}>
              {message}
            </div>
          ))
      : null;

  const renderStringField = (field: Field) => {
    const { edited, value, explicit, disabled, label, badge } = stringFieldState(field);
    const change = (next: string) => setEdits((previous) => ({ ...previous, [field.key]: next }));
    const resetField = () => setEdits((previous) => ({ ...previous, [field.key]: null }));
    return (
      <div key={field.key} className="sf-chat-title-field">
        <div className="sf-chat-title-label">
          <span>{label}</span>
          {badge && <small data-override={badge.override ? 'true' : undefined}>{badge.text}</small>}
          {explicit ? (
            <Button
              className="sf-inline-action"
              size="small"
              type="text"
              disabled={disabled || edited === null}
              aria-label={`${project ? 'Reset to inherited' : COPY.reset}: ${label}`}
              onClick={resetField}
            >
              {COPY.reset}
            </Button>
          ) : (
            field.key === 'instructions' &&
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
        </div>
        {field.key === 'backend' ? (
          <Select<string, BackendSelectOption>
            size="small"
            aria-label={label}
            value={value}
            onChange={(next) => (!project && next === '' ? resetField() : change(next))}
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
              const rawDiagnostic = option.data.diagnostic;
              if (!rawDiagnostic) return option.data.label;
              return (
                <div className="sf-chat-title-backend-option">
                  <span className="sf-chat-title-backend-option-name">{option.data.label}</span>
                  <span className="sf-chat-title-backend-option-diag">
                    {formatBackendDiagnostic(rawDiagnostic)}
                  </span>
                </div>
              );
            }}
          />
        ) : field.key === 'instructions' ? (
          <Input.TextArea
            aria-label={label}
            placeholder={
              explicit && value === '' ? CLEARED_INSTRUCTIONS_PLACEHOLDER : INSTRUCTIONS_PLACEHOLDER
            }
            value={value}
            disabled={disabled}
            autoSize={{ minRows: 3, maxRows: 5 }}
            onChange={(event) => change(event.target.value)}
          />
        ) : (
          <>
            <Input
              size="small"
              aria-label={label}
              placeholder={CLI_DEFAULT_PLACEHOLDER}
              value={value}
              disabled={disabled}
              onChange={(event) => {
                const next = event.target.value;
                if (!project && next === '') resetField();
                else change(next);
              }}
            />
            {field.key === 'thinking' && (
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
        {renderFieldErrors(field.key)}
      </div>
    );
  };

  const instructionsValue = instructionsField ? stringFieldState(instructionsField).value : '';
  const globalDisabledInProject = Boolean(
    project && enabledField && !enabledField.value.bool_value,
  );

  return (
    <form
      className="sf-chat-title-settings-form"
      onSubmit={(event) => {
        event.preventDefault();
        void persist();
      }}
    >
      <div
        className={
          onClose ? 'sf-settings-slot sf-chat-title-settings-slot' : 'sf-chat-title-settings-slot'
        }
      >
        {issues}
        {!project && enabledField && (
          <div className="sf-chat-title-field">
            <div className="sf-chat-title-toggle-row">
              <div className="sf-chat-title-toggle-copy">
                <div className="sf-chat-title-toggle-heading">{COPY.toggleHeading}</div>
                <div className="sf-chat-title-toggle-desc">{COPY.toggleDescription}</div>
              </div>
              <Switch
                size="small"
                className="sf-chat-title-toggle-switch"
                aria-label={COPY.toggleHeading}
                checked={boolFieldValue(enabledField)}
                disabled={busy}
                onChange={(checked) =>
                  setEdits((previous) => ({ ...previous, [enabledField.key]: checked }))
                }
              />
            </div>
            {renderFieldErrors(enabledField.key)}
          </div>
        )}
        {!project && statusData?.last_failure && (
          <LastFailureBanner failure={statusData.last_failure} />
        )}
        {!project && statusData && statusData.backends.length === 0 && (
          <p className="sf-chat-title-empty">{COPY.noBackendsNotice}</p>
        )}
        {globalDisabledInProject && (
          <div className="sf-chat-title-note">{COPY.globalOffProjectNote}</div>
        )}
        {!project && execFields.length > 0 && (
          <div className="sf-chat-title-exec-grid">{execFields.map(renderStringField)}</div>
        )}
        {instructionsField && renderStringField(instructionsField)}
        {statusData?.prompt_template && (
          <PromptPreview
            template={statusData.prompt_template}
            instructions={instructionsValue}
            projectName={project ? projectName : undefined}
          />
        )}
        {unrenderedValidationErrors.map((item) => (
          <div role="alert" key={`${item.field}:${item.message}`}>
            {formatUnrenderedFieldError(item, project)}
          </div>
        ))}
        {showGenericError && error && <div role="alert">{error.message}</div>}
      </div>
      <div className={onClose ? 'sf-project-footer' : 'sf-chat-title-settings-actions'}>
        {onClose && (
          <Button size="small" onClick={onClose}>
            {COPY.close}
          </Button>
        )}
        <Button
          type="primary"
          htmlType="submit"
          size="small"
          className="sf-stable-loading"
          loading={busy}
          disabled={!Object.keys(edits).length}
        >
          {COPY.save}
        </Button>
      </div>
    </form>
  );
}
