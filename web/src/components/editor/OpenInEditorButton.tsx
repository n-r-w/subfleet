import { DownOutlined } from '@ant-design/icons';
import { Dropdown, Input, Tooltip } from 'antd';
import { useRef, useState } from 'react';
import { useExternalEditor } from '../../state/useExternalEditor';
import {
  autoConnection,
  type EditorLocation,
  editorLabels,
  isEditorPath,
  validateCustomSshHost,
} from '../../utils/externalEditor';
import { CurrentEditorMark, EditorIcon } from './EditorIcons';
import './OpenInEditorButton.css';

/** Accessible names and commands for the launcher and its connection footer. */
const labels = {
  choose: 'Choose external editor',
  options: 'External editor and connection options',
  localMachine: 'Local machine',
  auto: 'Auto',
  local: 'Local',
  ssh: 'Custom SSH',
  host: 'SSH host',
  example: 'devbox or user@host:2222',
  invalid: 'Enter an SSH alias or host, optionally with a user and port.',
  apply: 'Apply',
  reset: 'Reset to auto',
};

/** Expands the connection summary into an editor-independent preference form. */
function ConnectionFooter({
  prefs,
}: {
  /** Shared browser preferences. */ prefs: NonNullable<ReturnType<typeof useExternalEditor>>;
}) {
  const { connection, effectiveTarget, setConnection } = prefs;
  const [expanded, setExpanded] = useState(false);
  const [editing, setEditing] = useState(connection.mode === 'ssh');
  const [host, setHost] = useState(connection.sshHost ?? '');
  const valid = validateCustomSshHost(host);
  const sshInvalid = Boolean(host) && !valid;
  return (
    <div className="sf-editor-connection">
      <button
        type="button"
        className="sf-editor-connection-summary"
        aria-expanded={expanded}
        onClick={() => {
          if (!expanded) {
            setEditing(connection.mode === 'ssh');
            setHost(connection.sshHost ?? '');
          }
          setExpanded(!expanded);
        }}
      >
        <span>
          {effectiveTarget.kind === 'ssh' ? effectiveTarget.host : labels.localMachine} ·{' '}
          {effectiveTarget.source}
        </span>
        <DownOutlined aria-hidden />
      </button>
      {expanded && (
        <div className="sf-editor-connection-form">
          <div className="sf-editor-connection-modes">
            <button
              type="button"
              aria-pressed={!editing && connection.mode === 'auto'}
              onClick={() => {
                setEditing(false);
                setConnection(autoConnection);
              }}
            >
              {labels.auto}
            </button>
            <button
              type="button"
              aria-pressed={!editing && connection.mode === 'local'}
              onClick={() => {
                setEditing(false);
                setConnection({ mode: 'local' });
              }}
            >
              {labels.local}
            </button>
            <button type="button" aria-pressed={editing} onClick={() => setEditing(true)}>
              {labels.ssh}
            </button>
          </div>
          {editing && (
            <form
              onSubmit={(event) => {
                event.preventDefault();
                if (valid) setConnection({ mode: 'ssh', sshHost: host.trim() });
              }}
            >
              <div className="sf-editor-connection-modes">
                <Input
                  size="small"
                  status={sshInvalid ? 'error' : undefined}
                  aria-label={labels.host}
                  placeholder={labels.example}
                  value={host}
                  aria-invalid={sshInvalid}
                  onChange={(event) => setHost(event.target.value)}
                />
                <button type="submit" disabled={!valid}>
                  {labels.apply}
                </button>
              </div>
              {sshInvalid && (
                <div role="status" className="sf-editor-connection-error">
                  {labels.invalid}
                </div>
              )}
            </form>
          )}
          {connection.mode !== 'auto' && (
            <button
              type="button"
              onClick={() => {
                setConnection(autoConnection);
                setEditing(false);
                setHost('');
              }}
            >
              {labels.reset}
            </button>
          )}
        </div>
      )}
    </div>
  );
}

/** Launches the current target or opens the preset and connection choices. */
export function OpenInEditorButton({
  compact,
  disabled,
  disabledTitle,
  ...location
}: EditorLocation & {
  /** Always hide the visible editor name in dense viewer headers. */
  compact?: boolean;
  /** The known checkout path is currently unavailable. */
  disabled?: boolean;
  /** Human-readable reason the target cannot be opened. */
  disabledTitle?: string;
}) {
  const prefs = useExternalEditor();
  const [open, setOpen] = useState(false);
  const picker = useRef<HTMLButtonElement>(null);
  if (!prefs || !isEditorPath(location.absPath)) return null;
  const { editor, openTarget, selectEditor, editors } = prefs;
  const label = `Open in ${editorLabels[editor]}`;
  return (
    <Tooltip title={disabled ? disabledTitle : undefined} trigger={['hover', 'focus']}>
      <span
        className="sf-editor-split"
        data-compact={compact || undefined}
        aria-disabled={disabled || undefined}
      >
        <button
          type="button"
          aria-label={label}
          className="sf-editor-launch"
          title={disabled ? disabledTitle : label}
          aria-disabled={disabled || undefined}
          onClick={() => {
            if (disabled) return;
            openTarget(location);
            setOpen(false);
          }}
        >
          <EditorIcon editor={editor} />
          <span className="sf-editor-name">{editorLabels[editor]}</span>
        </button>
        {/* Shift along the viewport edge instead of reversing the preferred right alignment. */}
        <Dropdown
          placement="bottomRight"
          autoAdjustOverflow
          align={{ overflow: { shiftX: true, adjustY: true } }}
          classNames={{ root: 'sf-editor-popup' }}
          trigger={['click']}
          disabled={disabled}
          autoFocus
          open={open && !disabled}
          onOpenChange={setOpen}
          menu={{
            items: editors.map((id) => ({
              key: id,
              icon: <EditorIcon editor={id} />,
              label: editorLabels[id],
              extra: id === editor ? <CurrentEditorMark /> : undefined,
              onClick: () => {
                openTarget(location, id);
                selectEditor(id);
                setOpen(false);
                picker.current?.focus({ preventScroll: true });
              },
            })),
          }}
          popupRender={(menu) => (
            <fieldset
              className="sf-editor-dropdown"
              aria-label={labels.options}
              onKeyDownCapture={(event) => {
                // The dropdown's default Tab dismissal must not skip the interactive footer.
                if (event.key === 'Tab') event.stopPropagation();
              }}
              onBlur={(event) => {
                if (event.relatedTarget && !event.currentTarget.contains(event.relatedTarget))
                  setOpen(false);
              }}
            >
              {menu}
              <ConnectionFooter prefs={prefs} />
            </fieldset>
          )}
        >
          <button
            type="button"
            aria-label={labels.choose}
            ref={picker}
            className="sf-editor-picker"
            title={disabled ? disabledTitle : labels.choose}
            aria-haspopup="menu"
            aria-expanded={open && !disabled}
            disabled={disabled}
          >
            <DownOutlined aria-hidden />
          </button>
        </Dropdown>
      </span>
    </Tooltip>
  );
}
