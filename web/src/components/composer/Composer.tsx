import { PlusOutlined } from '@ant-design/icons';
import type { EditorView } from '@codemirror/view';
import { Dropdown } from 'antd';
import { useLayoutEffect, useMemo, useRef, useState } from 'react';
import type { Chat, Intent, SteeringItem } from '../../api/types';
import type { Draft, Workbench } from '../../state/useWorkbench';
import { useDraft } from '../../state/workbenchJournalStore';
import { duplicateWorkWarning } from '../transcript/OutgoingException';
import { IntentButton } from '../ui/IntentButton';
import { IconButton } from '../ui/ViewHeader';
import { imagePickerAccept, useImages } from './Attachments';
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
import { Settings } from './Settings';

// Default content before a task has a local draft.
const empty: Draft = { text: '', images: [] };

// Compaction action label and actionable validation messages.
const compactLabel = 'Compact';
const compactUnsupported = 'This chat does not support context compaction.';
const compactArguments = '/compact does not take arguments.';
const compactImages = 'Remove images to compact context.';

// The single effective submission route for the current draft.
interface Action {
  /** Visible submit caption. */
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
  focusRestored,
  focusRecovery,
  corrections,
  moreCorrections,
  loadingCorrections,
  correctionError,
  revealCorrection,
}: {
  work: Workbench;
  /** Local draft owner, independent of history loading. */
  id: string;
  /** Delivery capabilities are unavailable during the initial read. */
  chat?: Chat;
  current: boolean;
  /** Present only for the selected restored chat until focus is handled. */
  focusRestored?: () => void;
  /** Focuses the explicit recovery action when available. */
  focusRecovery?: () => void;
  /** Correction rows from the pinned cut and loaded continuations. */
  corrections?: readonly SteeringItem[];
  /** Requests the next continuation without touching history. */
  moreCorrections?: () => void;
  /** Whether the requested continuation is being read. */
  loadingCorrections?: boolean;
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
  if (choosing && choosing.key !== settingsKey) setChoosing(undefined);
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
    if (!chat) return { label: 'Send', intent: 'loading', disabled: true, run: () => {} };
    if (hasCompactPrefix(text)) {
      const issue = !compactSupported
        ? compactUnsupported
        : text.trim().length > compactCommandOption.name.length
          ? compactArguments
          : draft.images.length
            ? compactImages
            : undefined;
      return {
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
      (choosing
        ? 'Choose a thinking level or return to the previous model.'
        : images.problem(controls?.images));
    const kind = working ? 'queue' : 'send';
    return {
      label: working ? 'Queue' : 'Send',
      intent: `${kind}:${version}:${attempt_id}`,
      issue,
      disabled: disabled || blank || !!issue || (!working && !can_send),
      run: () => submit(kind, { text, binding }),
    };
  }
  const action = primary();
  return (
    <section className="sf-composer">
      <div className="sf-composer-status">
        {chat && <OperationStatus work={work} id={id} chat={chat} current={current} />}
      </div>
      {chat && controls && (
        <div className="sf-pending-groups">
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
            loadingMore={loadingCorrections}
            reveal={revealCorrection}
          />
          {correctionError && (
            <div className="sf-queue-warning" role="alert">
              {correctionError.message}
            </div>
          )}
        </div>
      )}
      <div className="sf-composer-box">
        {images.previews}
        {draft.uncertain && !blank && (
          <div className="sf-draft-issue" data-tone="warning" role="status">
            {duplicateWorkWarning}
          </div>
        )}
        {/* Draft validation belongs to the main input, not its neighboring queue. */}
        {!failed && action.issue && (
          <div role="alert" className="sf-draft-issue">
            {action.issue}
          </div>
        )}
        <div className="sf-composer-body">
          {work.ready && (
            <DraftEditor
              task={work.live ? id : undefined}
              editor={editor}
              disabled={editorDisabled}
              text={text}
              commands={commands}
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
        <div className="sf-toolbar">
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
              choosing={choosing?.model}
              setChoosing={(model) => setChoosing(model ? { key: settingsKey, model } : undefined)}
              id={id}
              work={work}
              epoch={chat.epoch}
              controls={controls}
              disabled={disabled || (!can_send && !working)}
            />
          )}
          <div className="sf-submit">
            {chat?.context_usage && (
              <ContextUsageRing
                usage={chat.context_usage}
                compactSupported={compactSupported}
                canCompact={canCompact}
                onCompact={() => compact(false)}
              />
            )}
            <IntentButton
              key={action.intent}
              intent={action.intent}
              source={draft}
              type="primary"
              disabled={action.disabled}
              onClick={action.run}
            >
              {action.label} ↵
            </IntentButton>
          </div>
        </div>
      </div>
    </section>
  );
}
