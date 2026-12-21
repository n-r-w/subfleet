import { PlusOutlined } from '@ant-design/icons';
import type { EditorView } from '@codemirror/view';
import { Button, Dropdown } from 'antd';
import { useLayoutEffect, useMemo, useRef, useState } from 'react';
import type { Chat, Intent } from '../api/types';
import type { TaskState } from '../state/taskHistory';
import type { Draft, Workbench } from '../state/useWorkbench';
import { uploads, useImages } from './Attachments';
import { commandIntent, localCommand, palette, promptBinding, skillIssue } from './commands';
import { DraftEditor, insertTrigger } from './DraftEditor';
import { IntentButton } from './IntentButton';
import { OperationStatus } from './ManagedControls';
import { Queue } from './Queue';
import { Settings } from './Settings';
import type { useStop } from './Stop';
import { WorkflowPicker } from './WorkflowPicker';

const empty: Draft = { text: '', images: [] };
// The single effective submission route for the current draft.
interface Action {
  label: string;
  intent: string;
  disabled: boolean;
  issue?: string;
  run: () => void;
}

export function Composer({
  work,
  snapshot,
  chat,
  current,
  stop,
  focusRestored,
  focusRecovery,
}: {
  work: Workbench;
  snapshot: TaskState;
  chat: Chat;
  current: boolean;
  stop: ReturnType<typeof useStop>;
  /** Present only for the selected restored chat until focus is handled. */
  focusRestored?: () => void;
  /** Focuses the explicit recovery action when available. */
  focusRecovery?: () => void;
}) {
  const { id, physical_cwd, cwd } = snapshot.task;
  const dir = physical_cwd || cwd;
  const { controls, epoch, attempt_id, can_send } = chat;
  const draft = work.local.drafts[id] ?? empty;
  const { text, command } = draft;
  const local = localCommand(text);
  const editor = useRef<EditorView>(null);
  const input = useRef<HTMLInputElement>(null);
  const [workflow, setWorkflow] = useState(false);
  const commands = useMemo(() => palette(controls?.commands), [controls?.commands]);
  const images = useImages(id, draft.images, (next) => work.draft(id, { ...draft, images: next }));
  const working = !!controls?.can_queue;
  const disabled = !current || !work.enabled || !!work.pending(id);
  const failed = chat.status === 'failed' && !can_send && !working;
  useLayoutEffect(() => {
    if (!focusRestored || !current || !work.ready || !editor.current) return;
    if (failed) focusRecovery?.();
    else editor.current.focus();
    focusRestored();
  }, [current, failed, focusRecovery, focusRestored, work.ready]);
  const blank = !text.trim() && !draft.images.length;
  const limits =
    controls?.images ?? (working && controls?.steer ? controls.steer_images : undefined);
  const version = `${epoch}:${controls?.capability_revision}`;
  const settingsKey = `${id}:${version}:${controls?.settings_revision}`;
  const [choosing, setChoosing] = useState<{ key: string; model: string }>();
  if (choosing && choosing.key !== settingsKey) setChoosing(undefined);
  const submit = (
    kind: 'send' | 'queue' | 'steer' | 'command',
    body: Extract<Intent, { kind: 'send' | 'steer' | 'command' }>['body'],
  ) => void work.run({ kind, task: id, body, images: uploads(draft.images) });

  function primary(): Action {
    if (local === '/new')
      return {
        label: 'New chat',
        intent: local,
        disabled: !work.live || !dir,
        run: () => {
          work.setLaunchIn(dir);
          work.draft(id, { text: '', images: draft.images });
        },
      };
    if (local === '/workflow')
      return {
        label: 'Choose workflow',
        intent: local,
        disabled: disabled || !controls?.can_select_workflow,
        run: () => setWorkflow(true),
      };
    if (local === '/stop')
      return {
        label: stop.descendants ? 'Review stop…' : 'Stop',
        intent: stop.intent,
        disabled: stop.disabled,
        run: () => stop.request(true),
      };
    const binding = promptBinding(draft);
    const invalidSkill = skillIssue(draft, chat);
    if (command && !binding) {
      const stale =
        command.epoch !== epoch ||
        command.capability_revision !== controls?.capability_revision ||
        !controls?.commands.some((c) => c.name === command.command && c.kind === 'standalone');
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
        run: () => submit('command', { text, ...command }),
      };
    }
    if (working && controls?.steer && work.sending[0] === 'steer') {
      const immediate = !!(controls.can_steer && attempt_id);
      const issue =
        invalidSkill ?? images.problem(immediate ? controls.steer_images : controls.images);
      return {
        label: 'Steer',
        intent: `${immediate ? 'steer' : 'queue'}:${version}:${attempt_id}`,
        issue,
        disabled: disabled || blank || !!issue,
        run: () =>
          immediate
            ? submit('steer', {
                binding,
                text,
                epoch,
                capability_revision: controls.capability_revision,
                steer_attempt: attempt_id,
              })
            : submit('queue', { text, binding }),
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
        <OperationStatus work={work} id={id} chat={chat} current={current} />
        {/* Draft validation is not actionable until the failed chat is reopened. */}
        {!failed && action.issue && (
          <div role="alert">
            {action.label}: {action.issue}
          </div>
        )}
      </div>
      <div className="sf-composer-box">
        {controls && (
          <Queue chat={chat} work={work} id={id} controls={controls} disabled={disabled} />
        )}
        {images.previews}
        <div className="sf-composer-body">
          {work.ready && (
            <DraftEditor
              task={work.live ? id : undefined}
              editor={editor}
              disabled={failed}
              placeholderText={
                failed
                  ? chat.can_open
                    ? chat.attempt_id
                      ? 'Resume chat to write a message'
                      : 'Retry launch to write a message'
                    : 'Start a new chat to continue'
                  : undefined
              }
              text={text}
              commands={commands}
              change={(text, picked) =>
                work.draft(id, {
                  ...draft,
                  text,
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
              accept={limits.media_types.join(',')}
              onChange={(event) => {
                images.attach(Array.from(event.target.files ?? []));
                event.target.value = '';
              }}
            />
          )}
          <Dropdown
            disabled={failed || !work.ready}
            trigger={['click']}
            menu={{
              items: [
                ...(limits ? [{ key: 'image', label: 'Attach images' }] : []),
                { key: 'file', label: 'Mention file', disabled: !work.live },
                { key: 'commands', label: 'Commands' },
              ],
              onClick: ({ key }) => {
                if (key === 'image') input.current?.click();
                else insertTrigger(editor.current, key === 'file' ? '@' : '/');
              },
            }}
          >
            <Button
              size="small"
              type="text"
              disabled={!work.ready || failed}
              aria-label="Add"
              icon={<PlusOutlined />}
            />
          </Dropdown>
          {controls && (
            <Settings
              choosing={choosing?.model}
              setChoosing={(model) => setChoosing(model ? { key: settingsKey, model } : undefined)}
              id={id}
              work={work}
              epoch={epoch}
              controls={controls}
              disabled={disabled || (!can_send && !working)}
            />
          )}
          <div className="sf-submit">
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
      {workflow && (
        <WorkflowPicker
          id={id}
          work={work}
          disabled={disabled || !controls?.can_select_workflow}
          active={snapshot.workflows.find((run) => !run.session_id && run.status === 'active')}
          close={() => setWorkflow(false)}
        />
      )}
    </section>
  );
}
