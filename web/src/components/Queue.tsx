import { CloseOutlined, EditOutlined } from '@ant-design/icons';
import { Button } from 'antd';
import type { Controls, PendingMessage } from '../api/types';
import type { Edit, Workbench } from '../state/useWorkbench';
import { Attachments, uploads, useImages } from './Attachments';
import { localCommand } from './commands';
import { DraftEditor } from './DraftEditor';
import { IntentButton } from './IntentButton';

interface Props {
  id: string;
  work: Workbench;
  controls: Controls;
  disabled: boolean;
}

function QueueEdit({
  work,
  id,
  controls,
  disabled,
  edit,
  item,
}: Props & { edit: Edit; item?: PendingMessage }) {
  const change = (value: Partial<Edit>) => work.edit(id, { ...edit, ...value });
  const cancel = () => work.edit(id);
  const images = useImages(id, edit.images, (next) => change({ images: next }));
  const files = uploads(edit.images);
  const issue = !item
    ? 'No longer queued. Copy your changes before cancelling.'
    : item.revision !== edit.revision
      ? 'Message changed in another tab. Cancel and reopen to edit the latest version.'
      : localCommand(edit.text)
        ? 'Use the main composer for this command.'
        : files.length
          ? images.problem(controls.images)
          : undefined;
  const blocked = disabled || !!issue || (!edit.text.trim() && !edit.images.length);
  function submit() {
    if (blocked) return;
    void work.run({
      kind: 'edit',
      task: id,
      item: edit.item,
      images: files,
      body: {
        revision: edit.revision,
        text: edit.text,
        image_ids: edit.images.map((img) => ('file' in img ? '' : img.id)),
      },
    });
  }
  return (
    <div className="sf-queue-edit">
      <DraftEditor
        text={edit.text}
        change={(text) => change({ text })}
        submit={submit}
        cancel={cancel}
        attach={images.attach}
      />
      {images.previews}
      {issue && <div role="alert">{issue}</div>}
      <div className="sf-row">
        {controls.images && (
          <label>
            Attach
            <input
              type="file"
              multiple
              accept={controls.images.media_types.join(',')}
              onChange={(event) => {
                images.attach(Array.from(event.target.files ?? []));
                event.target.value = '';
              }}
            />
          </label>
        )}
        <Button size="small" onClick={cancel}>
          Cancel
        </Button>
        <IntentButton intent="save" source={edit} disabled={blocked} onClick={submit}>
          Save ↵
        </IntentButton>
      </div>
    </div>
  );
}

export function Queue(props: Props) {
  const { id, controls, work, disabled } = props;
  const { queue, paused, can_resume, queue_revision } = controls;
  const edit = work.local.edits[id];
  if (!queue.length && !edit) return null;
  return (
    <section className="sf-queue" aria-label="Pending messages">
      {!!queue.length && (
        <div className="sf-row">
          <strong>
            {paused ? 'Paused' : 'Queue'} · {queue.length}
          </strong>
          {paused && (
            <IntentButton
              intent={`resume:${queue_revision}`}
              disabled={disabled || !can_resume}
              onClick={() =>
                void work.run({ kind: 'resume', task: id, body: { revision: queue_revision } })
              }
            >
              Resume queue
            </IntentButton>
          )}
        </div>
      )}
      {queue.map((item) =>
        edit?.item === item.id ? (
          <QueueEdit key={item.id} {...props} edit={edit} item={item} />
        ) : (
          <div key={item.id} className="sf-row">
            <div className="sf-queue-body">
              <Attachments images={item.images} task={id} />
              <span>{item.text}</span>
            </div>
            <span className="sf-queue-actions">
              <IntentButton
                type="text"
                aria-label="Edit"
                title="Edit"
                icon={<EditOutlined />}
                intent={`edit:${item.revision}`}
                disabled={!work.enabled || !!edit}
                onClick={() =>
                  work.edit(id, {
                    text: item.text,
                    images: item.images,
                    item: item.id,
                    revision: item.revision,
                  })
                }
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
      {edit && !queue.some((m) => m.id === edit.item) && <QueueEdit {...props} edit={edit} />}
    </section>
  );
}
