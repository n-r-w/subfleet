import { CloseOutlined, EditOutlined, PaperClipOutlined } from '@ant-design/icons';
import { Button } from 'antd';
import { useRef } from 'react';
import type { Chat, Controls } from '../api/types';
import { type Edit, queueEdit, type Workbench } from '../state/useWorkbench';
import { Attachments, uploads, useImages } from './Attachments';
import { commandIntent, localCommand, promptBinding, skillIssue } from './commands';
import { DraftEditor } from './DraftEditor';
import { IntentButton } from './IntentButton';

// The queue uses the same task and request gate as the main composer.
interface Props {
  // Session snapshot for typed skill edits.
  chat: Chat;
  // Selected task.
  id: string;
  work: Workbench;
  // Latest server snapshot, independent of the local edit.
  controls: Controls;
  // Mutations are unavailable while disconnected or awaiting a receipt.
  disabled: boolean;
}

// Keep the editor in its row and its controls outside the scrolling list.
export function Queue({ id, controls, work, disabled, chat }: Props) {
  const { queue, paused, can_resume, queue_revision, overflow } = controls;
  const edit = work.local.edits[id];
  const picker = useRef<HTMLInputElement>(null);
  const pending = work.pending(id)?.intent.kind;
  const finishing = pending === 'edit' || pending === 'cancel_edit';
  const change = (value: Partial<Edit>) => {
    if (edit && !finishing) work.edit(id, { ...edit, ...value });
  };
  const images = useImages(id, edit?.images ?? [], (next) => change({ images: next }));
  if (!queue.length && !edit) return null;

  const target = queue.find((item) => item.id === edit?.item);
  const files = uploads(edit?.images ?? []);
  // A pause receipt can reach us before the refreshed controls. Only newer snapshots can revoke it.
  const revoked = edit && controls.editing === false && queue_revision > edit.beforePause;
  const issue = !edit
    ? undefined
    : !target
      ? 'No longer queued. Copy your changes before cancelling.'
      : target.revision !== edit.revision
        ? 'Message changed in another tab. Cancel and reopen to edit the latest version.'
        : revoked
          ? 'Edit hold ended. Copy your changes, then cancel and reopen.'
          : localCommand(edit.text)
            ? 'Use the main composer for this command.'
            : (skillIssue(edit, chat) ??
              (files.length ? images.problem(controls.images) : undefined));
  const blocked = disabled || !!issue || !edit || (!edit.text.trim() && !edit.images.length);
  function submit() {
    if (blocked || !edit) return;
    void work.run({
      kind: 'edit',
      task: id,
      item: edit.item,
      images: files,
      body: {
        edit_owner: edit.owner,
        revision: edit.revision,
        text: edit.text,
        binding: promptBinding(edit),
        image_ids: edit.images.map((img) => ('file' in img ? '' : img.id)),
      },
    });
  }
  function cancel() {
    if (disabled || !edit) return;
    void work.run({
      kind: 'cancel_edit',
      task: id,
      body: { edit_owner: edit.owner, item_id: edit.item, revision: edit.revision },
    });
  }
  const editor = edit && (
    <div key={edit.item} className="sf-queue-edit">
      <DraftEditor
        text={edit.text}
        disabled={finishing}
        change={(text) => change({ text, command: commandIntent(edit, text, chat) })}
        submit={submit}
        cancel={cancel}
        attach={images.attach}
      />
      {images.previews}
    </div>
  );
  return (
    <section className="sf-queue" aria-label="Pending messages">
      <div className="sf-queue-head">
        <strong>
          Queue <span className="sf-count">{queue.length}</span>
        </strong>
        {edit ? (
          <div className="sf-queue-actions">
            {controls.images && (
              <>
                <input
                  hidden
                  ref={picker}
                  type="file"
                  multiple
                  accept={controls.images.media_types.join(',')}
                  onChange={(event) => {
                    images.attach(Array.from(event.target.files ?? []));
                    event.target.value = '';
                  }}
                />
                <Button
                  size="small"
                  type="text"
                  icon={<PaperClipOutlined />}
                  aria-label="Attach image"
                  title="Attach image"
                  disabled={finishing}
                  onClick={() => picker.current?.click()}
                />
              </>
            )}
            <IntentButton intent="cancel" source={edit} disabled={disabled} onClick={cancel}>
              Cancel
            </IntentButton>
            <IntentButton
              type="primary"
              intent="save"
              source={edit}
              disabled={blocked}
              onClick={submit}
            >
              Save ↵
            </IntentButton>
          </div>
        ) : (
          paused && (
            <>
              <span className="sf-queue-paused">Paused</span>
              <IntentButton
                type="primary"
                intent={`resume:${queue_revision}`}
                disabled={disabled || !can_resume || !!overflow}
                onClick={() =>
                  void work.run({ kind: 'resume', task: id, body: { revision: queue_revision } })
                }
              >
                Resume
              </IntentButton>
            </>
          )
        )}
      </div>
      {overflow && (
        <div className="sf-queue-warning" role="status">
          {overflow}
        </div>
      )}
      {issue && (
        <div role="alert" className="sf-queue-warning">
          {issue}
        </div>
      )}
      <div className="sf-queue-list">
        {queue.map((item) =>
          edit?.item === item.id ? (
            editor
          ) : (
            <div key={item.id} className="sf-queue-row">
              <div className="sf-queue-body">
                {item.text}
                <Attachments images={item.images} task={id} />
              </div>
              <span className="sf-queue-actions">
                <IntentButton
                  type="text"
                  aria-label="Edit"
                  title="Edit"
                  icon={<EditOutlined />}
                  intent={`edit:${item.revision}`}
                  disabled={disabled}
                  onClick={() => {
                    // Switching targets never releases the queue between rows.
                    if (edit && !revoked)
                      work.edit(id, queueEdit(item, edit.owner, edit.beforePause));
                    else
                      void work.run({ kind: 'pause', task: id, item, beforePause: queue_revision });
                  }}
                />
                <IntentButton
                  type="text"
                  aria-label="Remove"
                  title="Remove"
                  icon={<CloseOutlined />}
                  intent={`remove:${item.revision}`}
                  disabled={disabled}
                  onClick={() =>
                    void work.run({
                      kind: 'withdraw',
                      task: id,
                      item: item.id,
                      body: { revision: item.revision },
                    })
                  }
                />
              </span>
            </div>
          ),
        )}
        {!target && editor}
      </div>
    </section>
  );
}
