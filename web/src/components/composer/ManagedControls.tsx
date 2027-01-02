import { EditOutlined } from '@ant-design/icons';
import { Button, Input } from 'antd';
import { useLayoutEffect, useState } from 'react';
import type { Chat } from '../../api/types';
import { hasAdmission } from '../../state/outgoingProjection';
import { useDelayedValue } from '../../state/useDelayedValue';
import type { Operation, Workbench } from '../../state/useWorkbench';
import { useRecoverySource } from '../../state/workbenchJournalStore';
import { DisclosureSummary } from '../ui/Disclosure';
import { IconButton } from '../ui/ViewHeader';
import { Attachments } from './Attachments';
import composerStyles from './Composer.module.css';

// Accessible label and hover tooltip for the inline chat-title rename trigger.
export const renameChatLabel = 'Rename chat';

// Delayed status captions for outstanding workbench operations.
const progress: Record<Operation['intent']['kind'], string> = {
  create: 'Starting chat',
  open: 'Opening chat',
  rename: 'Saving title',
  send: 'Sending message',
  queue: 'Queuing message',
  pause: 'Pausing queue',
  cancel_edit: 'Cancelling edit',
  edit: 'Saving message',
  withdraw: 'Removing message',
  resume: 'Resuming queue',
  settings: 'Saving settings',
  workflow: 'Selecting workflow',
  steer: 'Submitting correction',
  hold_steer: 'Holding correction',
  save_steer: 'Saving correction',
  cancel_steer: 'Cancelling correction edit',
  withdraw_steer: 'Withdrawing correction',
  command: 'Running command',
  stop: 'Stopping chat',
  compact: 'Compacting context',
};

// Shows recoverable operation content without subscribing to editor text itself.
function Recovery({
  work,
  id,
  operation,
  pending = false,
  reported = false,
}: {
  work: Workbench;
  id: string;
  operation: Operation;
  pending?: boolean;
  reported?: boolean;
}) {
  const { intent, source, receipt: failed } = operation;
  const queueEdit = intent.kind === 'edit' || intent.kind === 'cancel_edit';
  const editor = useRecoverySource(id, queueEdit, source, work.store);
  const recoverable = source && editor !== 'same' && failed?.delivery !== 'acknowledged';
  if (reported && !recoverable) return null;
  return (
    <>
      {!pending && operation.error && <div role="alert">{operation.error}</div>}
      {failed && !reported && (
        <div role="alert">
          {failed.delivery === 'uncertain' || failed.disposition === 'uncertain'
            ? failed.delivery || intent.kind === 'send' || intent.kind === 'steer'
              ? 'Delivery uncertain. Check history before sending again.'
              : 'Could not confirm the change. Check the chat before trying again.'
            : failed.delivery === 'acknowledged'
              ? 'Accepted, but the reply failed.'
              : failed.delivery === 'refused'
                ? 'Message not delivered.'
                : `${progress[intent.kind]} failed.`}
          {failed.error && (
            <details>
              <DisclosureSummary>Technical details</DisclosureSummary>
              <pre className="sf-plain-text">{failed.error}</pre>
            </details>
          )}
        </div>
      )}
      {recoverable && (
        <details>
          <DisclosureSummary>Original message</DisclosureSummary>
          <pre className="sf-plain-text">{source.text}</pre>
          <Attachments task={id} images={source.images} />
        </details>
      )}
      {!pending && (
        <div className={composerStyles.recoveryActions}>
          {recoverable && editor === 'empty' && !queueEdit && (
            <Button size="small" onClick={() => work.consume(id, operation, true)}>
              Restore draft
            </Button>
          )}
          <Button size="small" onClick={() => work.consume(id, operation, false)}>
            Dismiss
          </Button>
        </div>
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
  const shownOp = useDelayedValue(op, {
    resetKey: id,
    immediateShow: Boolean(op?.error || !work.live),
    immediateHide: Boolean(error),
  });
  const intent = shownOp?.intent;
  const retryAllowed =
    current &&
    work.enabled &&
    (intent?.kind === 'send' ? chat?.can_send : intent?.kind === 'open' ? chat?.can_open : true);
  return (
    <>
      {work.storageError && <div role="alert">{work.storageError}</div>}
      {error && (
        <div role="alert">
          {error.message}
          {error.cause instanceof Error && (
            <details>
              <DisclosureSummary>Technical details</DisclosureSummary>
              {error.cause.message}
            </details>
          )}
        </div>
      )}
      {work.local.failed?.[id]
        ?.filter((item) => !item.receipt || !hasAdmission(item, item.receipt))
        .map((item) => (
          <Recovery
            key={item.id}
            work={work}
            id={id}
            operation={item}
            reported={
              chat?.outcome === 'failed' &&
              !!item.receipt?.delivery &&
              chat.delivery === item.receipt.delivery &&
              chat.attempt_id === item.receipt.attempt_id
            }
          />
        ))}
      {op && <Recovery work={work} id={id} operation={op} pending />}
      {shownOp && (
        <div role="status">
          {progress[shownOp.intent.kind]}…{' '}
          {shownOp.error && (
            <details>
              <DisclosureSummary>Technical details</DisclosureSummary>
              {shownOp.error}
            </details>
          )}
          {(shownOp.error || !work.live) && <span> Do not submit a second request.</span>}
          {shownOp.intent.kind === 'create' && (
            <p>
              {[
                shownOp.intent.body.configuration,
                shownOp.intent.body.physical_cwd,
                shownOp.intent.body.workflow,
              ]
                .filter(Boolean)
                .join(' · ')}
            </p>
          )}
          {shownOp.intent.kind === 'rename' && <p>{shownOp.intent.body.title}</p>}
          {shownOp.error && (
            <Button
              size="small"
              disabled={!retryAllowed}
              onClick={() => void work.run(shownOp.intent, shownOp)}
            >
              Retry original request
            </Button>
          )}
        </div>
      )}
    </>
  );
}

// Inline editor opened either from the title or the selected sidebar row.
export function RenameChat({
  requestRename,
  work,
  id,
  current,
  title,
  untitled = false,
  hideTrigger = false,
}: {
  work: Workbench;
  id: string;
  current: boolean;
  title: string;
  untitled?: boolean;
  /** One-shot request from the row or overflow menu for this task. */
  requestRename?: () => void;
  /** Hides the inline rename button when Rename lives in the compact overflow menu. */
  hideTrigger?: boolean;
}) {
  const [rename, setRename] = useState<string>();
  useLayoutEffect(() => {
    if (!requestRename) return;
    setRename(untitled ? '' : title);
    requestRename();
  }, [requestRename, title, untitled]);
  const disabled = !current || !work.enabled;
  if (rename !== undefined)
    return (
      <form
        className="sf-rename-form"
        onSubmit={async (e) => {
          e.preventDefault();
          if (await work.run({ kind: 'rename', task: id, body: { title: rename } }))
            setRename(undefined);
        }}
      >
        <Input
          autoFocus
          size="small"
          aria-label="Chat title"
          value={rename}
          onChange={(event) => setRename(event.target.value)}
          onKeyDown={(event) => {
            if (event.key === 'Escape') {
              event.stopPropagation();
              setRename(undefined);
            }
          }}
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
    <span className="sf-task-title">
      <strong
        className={untitled ? 'sf-task-title-text sf-untitled' : 'sf-task-title-text'}
        title={untitled ? 'New chat' : title}
      >
        {untitled ? 'New chat' : title}
      </strong>
      {!hideTrigger && (
        <IconButton
          className="sf-title-rename"
          label={renameChatLabel}
          icon={<EditOutlined />}
          onClick={() => setRename(untitled ? '' : title)}
        />
      )}
    </span>
  );
}
