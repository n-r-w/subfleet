import { PlusOutlined } from '@ant-design/icons';
import type { EditorView } from '@codemirror/view';
import { Button, Dropdown } from 'antd';
import { useMemo, useRef, useState } from 'react';
import type { Chat, Intent } from '../api/types';
import type { TaskState } from '../state/taskHistory';
import type { Draft, Workbench } from '../state/useWorkbench';
import { uploads, useImages } from './Attachments';
import { commandIntent, localCommand, palette } from './commands';
import { DraftEditor, insertTrigger } from './DraftEditor';
import { IntentButton } from './IntentButton';
import { OperationStatus } from './ManagedControls';
import { Queue } from './Queue';
import { Settings } from './Settings';
import type { useStop } from './Stop';
import { WorkflowPicker } from './WorkflowPicker';

const empty: Draft = { text: '', images: [] };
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
}: {
  work: Workbench;
  snapshot: TaskState;
  chat: Chat;
  current: boolean;
  stop: ReturnType<typeof useStop>;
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
  const submitted = work.awaiting(id).some((op) => op.source === draft);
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
        label: 'Review stop',
        intent: stop.intent,
        disabled: stop.disabled,
        run: () => stop.request(true),
      };
    if (command) {
      const stale =
        command.epoch !== epoch ||
        command.capability_revision !== controls?.capability_revision ||
        !controls?.commands.some((c) => c.name === command.command);
      const issue = stale
        ? 'Command changed. Select the command again.'
        : draft.images.length
          ? 'Remove images to run a command.'
          : undefined;
      return {
        label: 'Run command',
        intent: `command:${version}`,
        issue,
        disabled: disabled || submitted || !can_send || !!issue,
        run: () => submit('command', { text, ...command }),
      };
    }
    const issue = choosing
      ? 'Choose a thinking level or return to the previous model.'
      : images.problem(controls?.images);
    const kind = working ? 'queue' : 'send';
    return {
      label: working ? 'Queue' : 'Send',
      intent: `${kind}:${version}:${attempt_id}`,
      issue,
      disabled: disabled || submitted || blank || !!issue || (!working && !can_send),
      run: () => submit(kind, { text }),
    };
  }
  const action = primary();
  const steerIssue = images.problem(controls?.steer_images);
  const steer: Action | undefined =
    working && controls?.steer && !command && !local
      ? {
          label: 'Steer',
          intent: `steer:${version}:${attempt_id}`,
          issue: steerIssue,
          disabled:
            disabled || submitted || blank || !!steerIssue || !controls.can_steer || !attempt_id,
          run: () =>
            submit('steer', {
              text,
              epoch,
              capability_revision: controls.capability_revision,
              steer_attempt: attempt_id,
            }),
        }
      : undefined;
  function button(choice: Action, main: boolean) {
    return (
      <IntentButton
        key={choice.intent}
        intent={choice.intent}
        source={draft}
        type={main ? 'primary' : 'default'}
        disabled={choice.disabled}
        onClick={choice.run}
      >
        {choice.label}
        {main ? ' ↵' : ''}
      </IntentButton>
    );
  }
  return (
    <section className="sf-composer">
      <div className="sf-composer-body">
        {chat.error && (
          <div role="alert">
            {chat.delivery && `${chat.delivery} · `}
            {chat.error}{' '}
            {chat.can_open
              ? 'Reopen this chat to continue.'
              : 'Review the history or start a new chat.'}
          </div>
        )}
        <OperationStatus work={work} id={id} chat={chat} current={current} />
        {controls && <Queue work={work} id={id} controls={controls} disabled={disabled} />}
        {images.previews}
        {action.issue && (
          <div role="alert">
            {action.label}: {action.issue}
          </div>
        )}
        {steer?.issue && <div role="alert">Steer: {steer.issue}</div>}
        {work.ready && (
          <DraftEditor
            task={work.live ? id : undefined}
            editor={editor}
            text={text}
            commands={commands}
            change={(text, picked) =>
              work.draft(id, { ...draft, text, command: commandIntent(draft, text, chat, picked) })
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
          <Button size="small" disabled={!work.ready} aria-label="Add" icon={<PlusOutlined />} />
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
          {steer && button(steer, false)}
          {button(action, true)}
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
