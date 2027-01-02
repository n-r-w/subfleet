import { PlusOutlined } from '@ant-design/icons';
import type { EditorView } from '@codemirror/view';
import { Dropdown } from 'antd';
import { useLayoutEffect, useMemo, useRef, useState } from 'react';
import type { Chat, Intent, SteeringItem } from '../../api/types';
import type { Draft, Workbench } from '../../state/useWorkbench';
import { useDraft } from '../../state/workbenchJournalStore';
import { SessionUsageSummary } from '../metrics/SessionUsageSummary';
import { duplicateWorkWarning } from '../transcript/OutgoingException';
import { IntentButton } from '../ui/IntentButton';
import { isBelowWidth, useElementWidth } from '../ui/useElementWidth';
import { IconButton } from '../ui/ViewHeader';
import { imagePickerAccept, useImages } from './Attachments';
import composerStyles from './Composer.module.css';
import { ContextUsageRing } from './ContextUsageRing';
import {
  commandIntent,
  compactCommandOption,
  hasCompactPrefix,
  leadingToken,
  promptBinding,
  skillIssue,
} from './commands';
import { DraftEditor, insertTrigger } from './DraftEditor';
import { OperationStatus } from './ManagedControls';
import { PendingGroup } from './PendingGroup';
import pendingGroupStyles from './PendingGroup.module.css';
import { buildSettingsAlerts, Settings, SettingsAlerts, useSettingsRefresh } from './Settings';
import { usePromptSuggestion } from './usePromptSuggestion';

// Default content before a task has a local draft.
const empty: Draft = { text: '', images: [] };

// Compaction action label and actionable validation messages.
const compactLabel = 'Compact';
const compactUnsupported = 'This chat does not support context compaction.';
const compactArguments = '/compact does not take arguments.';
const compactImages = 'Remove images to compact context.';
/** Width threshold below which the Composer primary submit button compacts to an icon-only control. */
const COMPOSER_COMPACT_SUBMIT_WIDTH = 420;
/** Trailing Enter-key cue appended to primary composer submit captions. */
const submitEnterSuffix = ' ↵';

/** Delivery or command route represented by the primary composer submit control. */
type SubmitKind = 'send' | 'steer' | 'queue' | 'compact' | 'command';

/** Distinct SVG path definitions for compact icon-only submit controls. */
const submitIconPaths: Record<SubmitKind, string> = {
  send: 'M8 13V3.2M4 7l4-4 4 4',
  steer: 'M3 13V7.5a3 3 0 0 1 3-3h7M10 1.8 13.2 4.5 10 7.2',
  queue: 'M2.5 4h11M2.5 8h7M2.5 12h5.5M12.5 9.2v4.6M10.2 11.5h4.6',
  compact: 'M6 2.5V6H2.5M10 2.5V6h3.5M6 13.5V10H2.5M10 13.5V10h3.5',
  command: 'M4.5 3.2 13 8l-8.5 4.8Z',
};

/** Renders the 15x15 glyph for a compact primary composer submit button. */
function SubmitIcon({ kind }: { /** Active submission mode. */ kind: SubmitKind }) {
  const filled = kind === 'command';
  return (
    <svg
      aria-hidden="true"
      width="15"
      height="15"
      viewBox="0 0 16 16"
      fill={filled ? 'currentColor' : 'none'}
      stroke={filled ? undefined : 'currentColor'}
      strokeWidth={filled ? undefined : '1.7'}
      strokeLinecap="round"
      strokeLinejoin="round"
    >
      <path d={submitIconPaths[kind]} />
    </svg>
  );
}

// The single effective submission route for the current draft.
interface Action {
  /** Submission mode distinguishing Send, Steer, Queue, Compact, and standalone commands. */
  kind: SubmitKind;
  /** Visible submit caption and accessible name. */
  label: string;
  /** Versioned identity used to guard the submit control. */
  intent: string;
  /** Whether the route currently refuses input. */
  disabled: boolean;
  /** Inline guidance for correcting the draft. */
  issue?: string;
  /** Submits the guarded action. */
  run: () => void;
}

/** Hosts the managed chat's main draft, delivery controls, and independent queue editor. */
export function Composer({
  work,
  id,
  chat,
  current,
  visible,
  focusRestored,
  focusRecovery,
  corrections,
  moreCorrections,
  moreCorrectionsCount,
  loadingCorrections,
  busyCorrections,
  correctionError,
  revealCorrection,
}: {
  work: Workbench;
  /** Local draft owner, independent of history loading. */
  id: string;
  /** Delivery capabilities are unavailable during the initial read. */
  chat?: Chat;
  current: boolean;
  /** The root timeline is not covered by another workbench surface. */
  visible: boolean;
  /** Present only for the selected restored chat until focus is handled. */
  focusRestored?: () => void;
  /** Focuses the explicit recovery action when available. */
  focusRecovery?: () => void;
  /** Correction rows from the pinned cut and loaded continuations. */
  corrections?: readonly SteeringItem[];
  /** Requests the next continuation without touching history. */
  moreCorrections?: () => void;
  /** Remaining unloaded corrections reported by the server, when known. */
  moreCorrectionsCount?: number;
  /** Whether a user-triggered continuation read is in flight. */
  loadingCorrections?: boolean;
  /** Whether any continuation read (manual or automatic renewal) is in flight. */
  busyCorrections?: boolean;
  /** An independently retryable continuation failure. */
  correctionError?: Error | null;
  /** Explicit request to reveal a correction. */
  revealCorrection?: { operation: string };
}) {
  const { controls, epoch, attempt_id, can_send } = chat ?? {};
  const draft = useDraft(id, work.store) ?? empty;
  const { text, command, uncertain, ...editable } = draft;
  const editor = useRef<EditorView>(null);
  const input = useRef<HTMLInputElement>(null);
  const [toolbarRef, toolbarWidth] = useElementWidth<HTMLDivElement>();
  const compactSubmit = isBelowWidth(toolbarWidth, COMPOSER_COMPACT_SUBMIT_WIDTH);
  const nativeCommands = controls?.commands;
  const compactSupported = !!controls?.compact;
  // DraftEditor treats a new catalog reference as a reason to close autocomplete.
  const commands = useMemo(
    () => (compactSupported ? [...(nativeCommands ?? []), compactCommandOption] : nativeCommands),
    [compactSupported, nativeCommands],
  );
  const images = useImages(id, draft.images, (next) => work.draft(id, { ...draft, images: next }));
  const working = !!controls?.can_queue;
  const disabled = !chat || !current || !work.enabled || !!work.pending(id);
  const suggestion = usePromptSuggestion(
    id,
    disabled || !visible || text || draft.images.length ? undefined : chat,
  );
  // Restore is a one-time selection, not permission to follow future catalog changes.
  useLayoutEffect(() => {
    if (disabled || (!can_send && !working) || !command?.restoring || !promptBinding(draft)) return;
    const selected = commandIntent(draft, text, chat, true);
    if (selected?.kind === 'prompt_bound') work.draft(id, { ...draft, command: selected });
  }, [disabled, can_send, working, command, draft, text, chat, work, id]);
  const canCompact = !disabled && !!controls?.can_compact;
  const failed = chat?.status === 'failed' && !can_send && !working;
  useLayoutEffect(() => {
    if (!focusRestored || !current || !work.ready || !editor.current) return;
    if (failed) focusRecovery?.();
    else editor.current.focus();
    focusRestored();
  }, [current, failed, focusRecovery, focusRestored, work.ready]);
  const blank = !text.trim() && !draft.images.length;
  const steer =
    working &&
    chat?.status === 'working' &&
    controls?.steer &&
    work.sending[0] === 'steer' &&
    !!attempt_id;
  const limits = steer ? controls?.steer_images : controls?.images;
  const editorDisabled = !work.ready;
  const version = `${epoch}:${controls?.capability_revision}`;
  const settingsKey = `${id}:${version}:${controls?.settings_revision}`;
  const [choosing, setChoosing] = useState<{ key: string; model: string }>();
  const choosingValid =
    !!choosing &&
    choosing.key === settingsKey &&
    !!controls?.models.some((m) => m.model === choosing.model && m.thinking.length > 0);
  if (choosing && !choosingValid) setChoosing(undefined);
  const canEditSettings = !!controls?.can_edit_settings;
  const settingsRefresh = useSettingsRefresh({
    id,
    live: work.live,
    status: chat?.status,
    disabled: disabled || !canEditSettings,
  });
  const settingsAlerts =
    chat && controls ? buildSettingsAlerts(controls, settingsRefresh.error) : [];
  const submit = (
    kind: 'send' | 'queue' | 'steer' | 'command',
    body: Extract<Intent, { kind: 'send' | 'steer' | 'command' }>['body'],
  ) => void work.run({ kind, task: id, body });

  // Both entry points submit the same guards; only slash submission owns the draft.
  function compact(fromDraft: boolean) {
    if (!chat || !controls || !canCompact) return;
    void work.run({
      kind: 'compact',
      task: id,
      body: { epoch: chat.epoch, capability_revision: controls.capability_revision },
      fromDraft,
    });
  }

  // Compaction is a local action, never a backend prompt or native catalog command.
  function primary(): Action {
    if (!chat)
      return { kind: 'send', label: 'Send', intent: 'loading', disabled: true, run: () => {} };
    if (hasCompactPrefix(text)) {
      const issue = !compactSupported
        ? compactUnsupported
        : text.trim().length > compactCommandOption.name.length
          ? compactArguments
          : draft.images.length
            ? compactImages
            : undefined;
      return {
        kind: 'compact',
        label: compactLabel,
        intent: `compact:${version}`,
        issue,
        disabled: !canCompact || !!issue,
        run: () => {
          if (!issue) compact(true);
        },
      };
    }
    const binding = promptBinding(draft);
    const invalidSkill = skillIssue(draft, chat);
    const standalone =
      command && !binding && leadingToken(text) === command.command ? command : undefined;
    if (standalone) {
      const stale =
        standalone.epoch !== epoch ||
        standalone.capability_revision !== controls?.capability_revision ||
        !controls?.commands.some((c) => c.name === standalone.command && c.kind === 'standalone');
      const issue = stale
        ? 'Command changed. Select the command again.'
        : draft.images.length
          ? 'Remove images to run a command.'
          : undefined;
      return {
        kind: 'command',
        label: 'Run command',
        intent: `command:${version}`,
        issue,
        disabled: disabled || !can_send || chat.status !== 'ready' || !!issue,
        run: () => submit('command', { text: text.trimEnd(), ...standalone }),
      };
    }
    if (steer && controls) {
      const issue = invalidSkill ?? images.problem(limits);
      return {
        kind: 'steer',
        label: 'Steer',
        intent: `steer:${version}:${attempt_id}`,
        issue,
        disabled: disabled || !controls.can_steer || blank || !!issue,
        run: () =>
          submit('steer', {
            binding,
            text,
            epoch: chat.epoch,
            capability_revision: controls.capability_revision,
            steer_attempt: attempt_id,
          }),
      };
    }
    const issue =
      invalidSkill ??
      (choosingValid
        ? 'Choose a thinking level or return to the previous model.'
        : images.problem(controls?.images));
    const kind = working ? 'queue' : 'send';
    return {
      kind,
      label: working ? 'Queue' : 'Send',
      intent: `${kind}:${version}:${attempt_id}`,
      issue,
      disabled: disabled || blank || !!issue || (!working && !can_send),
      run: () => submit(kind, { text, binding }),
    };
  }
  const action = primary();
  return (
    <section className={composerStyles.composer}>
      <div className={composerStyles.composerStatus}>
        {chat && <OperationStatus work={work} id={id} chat={chat} current={current} />}
      </div>
      {chat && controls && (
        <div className={pendingGroupStyles.pendingGroups}>
          <PendingGroup
            key={`${id}:queue`}
            chat={chat}
            work={work}
            id={id}
            controls={controls}
            disabled={disabled}
          />
          <PendingGroup
            key={`${id}:steering`}
            chat={chat}
            work={work}
            id={id}
            controls={controls}
            disabled={disabled}
            steering={corrections ?? controls.steering ?? []}
            more={moreCorrections}
            moreCount={moreCorrectionsCount}
            loadingMore={loadingCorrections}
            busyMore={busyCorrections}
            moreError={correctionError}
            reveal={revealCorrection}
          />
        </div>
      )}
      <div className={composerStyles.composerBox}>
        {images.previews}
        {draft.uncertain && !blank && (
          <div className={composerStyles.draftIssue} data-tone="warning" role="status">
            {duplicateWorkWarning}
          </div>
        )}
        {/* Draft validation belongs to the main input, not its neighboring queue. */}
        {!failed && action.issue && (
          <div role="alert" className={composerStyles.draftIssue}>
            {action.issue}
          </div>
        )}
        <div className={composerStyles.composerBody}>
          {work.ready && (
            <DraftEditor
              task={work.live ? id : undefined}
              editor={editor}
              disabled={editorDisabled}
              text={text}
              commands={commands}
              suggestion={suggestion}
              change={(text, picked) =>
                work.draft(id, {
                  ...editable,
                  text,
                  ...(uncertain && (text.trim() || draft.images.length) ? { uncertain } : {}),
                  command: commandIntent(draft, text, chat, picked),
                })
              }
              attach={images.attach}
              submit={() => {
                if (!action.disabled) action.run();
              }}
            />
          )}
        </div>
        <SettingsAlerts alerts={settingsAlerts} />
        <div ref={toolbarRef} className={composerStyles.toolbar}>
          {limits && (
            <input
              hidden
              type="file"
              ref={input}
              multiple
              aria-label="Attach images"
              accept={imagePickerAccept}
              onChange={(event) => {
                images.attach(Array.from(event.target.files ?? []));
                event.target.value = '';
              }}
            />
          )}
          <Dropdown
            disabled={editorDisabled}
            trigger={['click']}
            menu={{
              items: [
                ...(limits ? [{ key: 'image', label: 'Attach images' }] : []),
                { key: 'file', label: 'Mention file', disabled: !work.live },
                ...(commands?.length ? [{ key: 'commands', label: 'Commands' }] : []),
              ],
              onClick: ({ key }) => {
                if (key === 'image') input.current?.click();
                else insertTrigger(editor.current, key === 'file' ? '@' : '/');
              },
            }}
          >
            <IconButton disabled={editorDisabled} label="Add" icon={<PlusOutlined />} />
          </Dropdown>
          {chat && controls && (
            <Settings
              choosing={choosingValid ? choosing.model : undefined}
              setChoosing={(model) => setChoosing(model ? { key: settingsKey, model } : undefined)}
              id={id}
              work={work}
              epoch={chat.epoch}
              status={chat.status}
              controls={controls}
              disabled={disabled || !canEditSettings}
              refresh={settingsRefresh}
            />
          )}
          <div className={composerStyles.submit}>
            {chat?.context_usage ? (
              <ContextUsageRing
                usage={chat.context_usage}
                sessionUsage={chat.usage}
                compactSupported={compactSupported}
                canCompact={canCompact}
                onCompact={() => compact(false)}
              />
            ) : (
              <SessionUsageSummary usage={chat?.usage} surface="composer" />
            )}
            <IntentButton
              key={action.intent}
              intent={action.intent}
              source={draft}
              type="primary"
              className={compactSubmit ? composerStyles.submitCompact : undefined}
              icon={compactSubmit ? <SubmitIcon kind={action.kind} /> : undefined}
              aria-label={compactSubmit ? action.label : undefined}
              title={compactSubmit ? `${action.label}${submitEnterSuffix}` : undefined}
              disabled={action.disabled}
              onClick={action.run}
            >
              {compactSubmit ? null : `${action.label}${submitEnterSuffix}`}
            </IntentButton>
          </div>
        </div>
      </div>
    </section>
  );
}
