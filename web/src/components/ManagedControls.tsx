import { EditOutlined } from '@ant-design/icons';
import { Button, Input } from 'antd';
import { useState } from 'react';
import type { Chat } from '../api/types';
import type { Operation, Workbench } from '../state/useWorkbench';
import { attributed } from '../utils/format';
import { Attachments } from './Attachments';

function Recovery({
  work,
  id,
  operation,
  pending = false,
}: {
  work: Workbench;
  id: string;
  operation: Operation;
  pending?: boolean;
}) {
  const { intent, source, receipt: failed } = operation;
  const original = intent.kind === 'edit' ? work.local.edits[id] : work.local.drafts[id];
  return (
    <>
      {!pending && operation.error && <div role="alert">{operation.error}</div>}
      {failed && (
        <div role="alert">
          {failed.kind} ·{' '}
          {failed.disposition === 'uncertain' || failed.delivery === 'uncertain'
            ? 'Delivery uncertain. Check history before sending again.'
            : failed.delivery === 'acknowledged'
              ? 'Accepted, but the turn failed.'
              : 'Not delivered.'}{' '}
          {failed.error}
        </div>
      )}
      {source && source !== original && failed?.delivery !== 'acknowledged' && (
        <details>
          <summary>Original instruction</summary>
          <pre className="sf-plain-text">{source.text}</pre>
          <Attachments task={id} images={source.images} />
          {!pending && !original && intent.kind !== 'edit' && (
            <Button size="small" onClick={() => work.consume(id, operation, true)}>
              Restore draft
            </Button>
          )}
        </details>
      )}
      {!pending && (
        <Button size="small" onClick={() => work.consume(id, operation, false)}>
          Dismiss
        </Button>
      )}
    </>
  );
}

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
  const op = work.pending(id);
  const error = work.errors[id];
  const intent = op?.intent;
  const retryAllowed =
    current &&
    work.enabled &&
    (intent?.kind === 'send' ? chat?.can_send : intent?.kind === 'open' ? chat?.can_open : true);
  return (
    <>
      {work.storageError && <div role="alert">{work.storageError}</div>}
      {error && <div role="alert">{error.message}</div>}
      {work.local.failed?.[id]?.map((item) => (
        <Recovery key={item.id} work={work} id={id} operation={item} />
      ))}
      {op && <Recovery work={work} id={id} operation={op} pending />}
      {work.awaiting(id).map((delivery) => (
        <small key={delivery.id}>{delivery.intent.kind} submitted · awaiting outcome</small>
      ))}
      {op && (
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
      )}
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
  const disabled = !current || !work.enabled;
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
        <Button
          size="small"
          htmlType="submit"
          disabled={disabled || !!work.pending(id) || !rename.trim()}
        >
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
      {chat.outcome === 'stopped' && (
        <span data-state={chat.outcome}>{attributed(chat.outcome, chat.stopped_by)}</span>
      )}
      {chat.can_open && (
        <Button
          size="small"
          disabled={disabled || work.blocksOpen(id)}
          onClick={() => void work.run({ kind: 'open', task: id })}
        >
          {chat.status === 'released' || chat.attempt_id ? 'Resume chat' : 'Retry launch'}
        </Button>
      )}
    </>
  );
}
