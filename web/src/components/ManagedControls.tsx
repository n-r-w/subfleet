import { EditOutlined } from '@ant-design/icons';
import { Button, Input } from 'antd';
import { useState } from 'react';
import type { Chat } from '../api/types';
import type { Workbench } from '../state/useWorkbench';

export function OperationStatus({
  work,
  id,
  chat,
  current = true,
}: {
  work: Workbench;
  id: string;
  chat?: Chat;
  current?: boolean;
}) {
  const op = work.local.pending[id];
  const error = work.errors[id];
  const intent = op?.intent ?? work.local.failed?.[id];
  const retryAllowed =
    current &&
    work.enabled &&
    (intent?.kind === 'send' ? chat?.can_send : intent?.kind === 'open' ? chat?.can_open : true);
  return (
    <>
      {work.storageError && <div role="alert">{work.storageError}</div>}
      {error && <div role="alert">{error.message}</div>}
      {intent?.kind === 'send' && work.local.drafts[id] !== intent.body.text && !op?.receipt && (
        <details>
          <summary>Original instruction</summary>
          <pre className="sf-plain-text">{intent.body.text}</pre>
        </details>
      )}
      {op &&
        (op.receipt ? (
          <small>Submitted · awaiting outcome</small>
        ) : (
          <div role="status">
            Unconfirmed {op.intent.kind} · checking receipt. {op.error}
            {(op.error || !work.live) && <span> Do not submit a second request.</span>}
            {op.intent.kind === 'create' && (
              <p>
                {op.intent.body.configuration} · {op.intent.body.physical_cwd} ·{' '}
                {op.intent.body.workflow}
              </p>
            )}
            {op.intent.kind === 'rename' && <p>{op.intent.body.title}</p>}
            {op.error && (
              <Button
                size="small"
                disabled={!retryAllowed}
                onClick={() => void work.run(op.intent, op)}
              >
                Retry original request
              </Button>
            )}
          </div>
        ))}
    </>
  );
}

interface Props {
  work: Workbench;
  id: string;
  chat: Chat;
  current: boolean;
}

export function ManageChat({ work, id, chat, current, title }: Props & { title: string }) {
  const [rename, setRename] = useState<string>();
  const disabled = !current || !work.enabled || !!work.local.pending[id];
  if (rename !== undefined)
    return (
      <form
        className="sf-row"
        onSubmit={async (e) => {
          e.preventDefault();
          if (await work.run({ kind: 'rename', task: id, body: { title: rename } }))
            setRename(undefined);
        }}
      >
        <Input
          size="small"
          aria-label="Chat title"
          value={rename}
          onChange={(event) => setRename(event.target.value)}
        />
        <Button size="small" htmlType="submit" disabled={disabled || !rename.trim()}>
          Save title
        </Button>
        <Button size="small" onClick={() => setRename(undefined)}>
          Cancel
        </Button>
      </form>
    );
  return (
    <>
      <Button
        type="text"
        size="small"
        aria-label="Rename chat"
        icon={<EditOutlined />}
        onClick={() => setRename(title)}
      />
      <span data-state={chat.status}>{chat.status}</span>
      {chat.can_open && (
        <Button
          size="small"
          disabled={disabled}
          onClick={() => void work.run({ kind: 'open', task: id })}
        >
          {chat.status === 'released' || chat.attempt_id ? 'Resume chat' : 'Retry launch'}
        </Button>
      )}
    </>
  );
}

export function Instruction({ work, id, chat, current }: Props) {
  const text = work.local.drafts[id] ?? '';
  const disabled =
    !current || !work.enabled || !chat.can_send || !text.trim() || !!work.local.pending[id];
  function send() {
    if (!disabled) void work.run({ kind: 'send', task: id, body: { text } });
  }
  return (
    <section className="sf-composer">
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
      <Input.TextArea
        aria-label="Instruction"
        placeholder="Write an instruction…"
        autoSize={{ minRows: 2, maxRows: 8 }}
        value={text}
        readOnly={!work.ready}
        onChange={(event) => work.draft(id, event.target.value)}
        onKeyDown={(event) => {
          if (
            event.key === 'Enter' &&
            !event.shiftKey &&
            !event.nativeEvent.isComposing &&
            event.keyCode !== 229
          ) {
            event.preventDefault();
            send();
          }
        }}
      />
      <div className="sf-row">
        <small>Shift+Enter for a new line</small>
        <Button size="small" type="primary" disabled={disabled} onClick={send}>
          Send ↵
        </Button>
      </div>
    </section>
  );
}
