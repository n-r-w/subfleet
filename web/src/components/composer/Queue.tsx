import {
  CaretDownOutlined,
  CaretRightOutlined,
  CloseOutlined,
  EditOutlined,
  PictureOutlined,
  PlusOutlined,
} from '@ant-design/icons';
import type { EditorView } from '@codemirror/view';
import { Dropdown } from 'antd';
import { useId, useLayoutEffect, useMemo, useRef, useState } from 'react';
import type { Chat, Controls } from '../../api/types';
import { type Edit, queueEdit, type Workbench } from '../../state/useWorkbench';
import { useQueueEdit } from '../../state/workbenchJournalStore';
import { IntentButton } from '../ui/IntentButton';
import { IconButton } from '../ui/ViewHeader';
import { useImages } from './Attachments';
import { commandIntent, hasCompactPrefix, promptBinding, skillIssue } from './commands';
import { DraftEditor, insertTrigger } from './DraftEditor';

// Queue disclosure, editing, and local toolbar labels.
const queueLabel = 'Queue';
const editingLabel = 'Editing';
const pausedLabel = 'Queue paused';
const resumeLabel = 'Resume queue';
const addLabel = 'Add to queued message';
const attachLabel = 'Attach images';
const mentionLabel = 'Mention file';
const skillsLabel = 'Skills';
const editLabel = 'Edit';
const removeLabel = 'Remove';

// Directs reserved compaction input away from a queued message.
const compactInQueue = 'Use /compact in the main composer instead of a queued message.';

// The queue uses the same task and request gate as the main composer.
interface Props {
  // Session snapshot for typed skill edits.
  chat: Chat;
  // Selected task.
  id: string;
  // Queue and draft operation owner.
  work: Workbench;
  // Latest server snapshot, independent of the local edit.
  controls: Controls;
  // Mutations are unavailable while disconnected or awaiting a receipt.
  disabled: boolean;
}

// Keeps the active edit and its controls together without replacing the main draft.
export function Queue({ id, controls, work, disabled, chat }: Props) {
  const { queue, paused, can_resume, queue_revision, overflow } = controls;
  const skills = useMemo(
    () => controls.commands.filter((c) => c.kind === 'prompt_bound'),
    [controls.commands],
  );
  const edit = useQueueEdit(id, work.store);
  const picker = useRef<HTMLInputElement>(null);
  const editor = useRef<EditorView>(null);
  const listId = useId();
  const [collapsed, setCollapsed] = useState(false);
  const itemId = edit?.item;
  const target = queue.find((item) => item.id === itemId);
  // A restored hold or a newly selected target brings its card back into view.
  useLayoutEffect(() => {
    if (itemId !== undefined) setCollapsed(false);
  }, [itemId]);
  const editCardRef = useRef<HTMLDivElement>(null);
  const pending = work.pending(id)?.intent.kind;
  const finishing = pending === 'edit' || pending === 'cancel_edit';
  const change = (value: Partial<Edit>) => {
    if (edit && !finishing) work.edit(id, { ...edit, ...value });
  };
  const images = useImages(id, edit?.images ?? [], (next) => change({ images: next }));
  const hasUploads = edit?.images.some((part) => 'file' in part);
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
          : hasCompactPrefix(edit.text)
            ? compactInQueue
            : (skillIssue(edit, chat) ??
              (hasUploads ? images.problem(controls.images) : undefined));
  const attachments = edit?.images;
  const inRecovery = !target;
  useLayoutEffect(() => {
    // Reveal the card on open, relocation or content changes that can hide its toolbar.
    if (!collapsed && itemId !== undefined) {
      void attachments;
      void inRecovery;
      void issue;
      editCardRef.current?.scrollIntoView?.({ block: 'nearest' });
    }
  }, [attachments, collapsed, inRecovery, issue, itemId]);
  if (!queue.length && !edit) return null;

  const blocked = disabled || !!issue || !edit || (!edit.text.trim() && !edit.images.length);
  function submit() {
    if (blocked || !edit) return;
    void work.run({
      kind: 'edit',
      task: id,
      item: edit.item,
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
  const editCard = edit && (
    <div key={edit.item} ref={editCardRef} className="sf-queue-edit">
      {images.previews}
      {issue && (
        <div role="alert" className="sf-queue-warning">
          {issue}
        </div>
      )}
      <DraftEditor
        task={work.live ? id : undefined}
        editor={editor}
        completionMode="all"
        commands={skills}
        text={edit.text}
        disabled={finishing}
        change={(text, picked) =>
          change({ text, command: commandIntent(edit, text, chat, picked) })
        }
        submit={submit}
        cancel={cancel}
        attach={images.attach}
      />
      <div className="sf-queue-toolbar">
        {controls.images && (
          <input
            hidden
            ref={picker}
            type="file"
            multiple
            aria-label={attachLabel}
            accept={controls.images.media_types.join(',')}
            onChange={(event) => {
              images.attach(Array.from(event.target.files ?? []));
              event.target.value = '';
            }}
          />
        )}
        <Dropdown
          disabled={finishing}
          trigger={['click']}
          menu={{
            items: [
              ...(controls.images ? [{ key: 'image', label: attachLabel }] : []),
              { key: 'file', label: mentionLabel, disabled: !work.live },
              ...(skills.length ? [{ key: 'skills', label: skillsLabel }] : []),
            ],
            onClick: ({ key }) => {
              if (key === 'image') picker.current?.click();
              else insertTrigger(editor.current, key === 'file' ? '@' : '/');
            },
          }}
        >
          <IconButton label={addLabel} icon={<PlusOutlined />} disabled={finishing} />
        </Dropdown>
        <div className="sf-queue-actions">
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
      </div>
    </div>
  );
  return (
    <section className="sf-queue" aria-label="Pending messages">
      <div className="sf-queue-head">
        <button
          type="button"
          className="sf-queue-toggle"
          aria-expanded={!collapsed}
          aria-controls={listId}
          onClick={() => setCollapsed(!collapsed)}
        >
          {collapsed ? (
            <CaretRightOutlined aria-hidden="true" />
          ) : (
            <CaretDownOutlined aria-hidden="true" />
          )}
          {queueLabel} <span className="sf-count">{queue.length}</span>
          {collapsed && edit && <span className="sf-queue-editing">{editingLabel}</span>}
        </button>
        {!edit && paused && (
          <div className="sf-queue-actions">
            <svg
              className="sf-queue-pause-icon"
              width="14"
              height="14"
              viewBox="0 0 14 14"
              fill="currentColor"
              role="img"
              aria-label={pausedLabel}
            >
              <title>{pausedLabel}</title>
              <path d="M3 2h3v10H3z M8 2h3v10H8z" />
            </svg>
            <IntentButton
              type="text"
              className="sf-icon-btn"
              aria-label={resumeLabel}
              title={resumeLabel}
              intent={`resume:${queue_revision}`}
              disabled={disabled || !can_resume || !!overflow}
              onClick={() =>
                void work.run({ kind: 'resume', task: id, body: { revision: queue_revision } })
              }
            >
              <svg
                width="14"
                height="14"
                viewBox="0 0 14 14"
                fill="currentColor"
                aria-hidden="true"
              >
                <path d="M4 2v10l8-5z" />
              </svg>
            </IntentButton>
          </div>
        )}
      </div>
      <div id={listId} className="sf-queue-list" data-editing={!!edit} hidden={collapsed}>
        {overflow && (
          <div className="sf-queue-warning" role="status">
            {overflow}
          </div>
        )}
        {!collapsed &&
          queue.map((item) =>
            edit?.item === item.id ? (
              editCard
            ) : (
              <div key={item.id} className="sf-queue-row">
                <div className="sf-queue-body" title={item.text}>
                  {item.text}
                </div>
                {!!item.images.length && (
                  <span
                    className="sf-queue-image-count"
                    role="img"
                    aria-label={`Images: ${item.images.length}`}
                  >
                    <PictureOutlined aria-hidden="true" /> {item.images.length}
                  </span>
                )}
                <span className="sf-queue-actions">
                  <IntentButton
                    type="text"
                    className="sf-icon-btn"
                    aria-label={editLabel}
                    title={editLabel}
                    icon={<EditOutlined />}
                    intent={`edit:${item.revision}`}
                    disabled={disabled}
                    onClick={() => {
                      // Switching targets never releases the queue between rows.
                      if (edit && !revoked)
                        work.edit(id, queueEdit(item, edit.owner, edit.beforePause));
                      else
                        void work.run({
                          kind: 'pause',
                          task: id,
                          item,
                          beforePause: queue_revision,
                        });
                    }}
                  />
                  <IntentButton
                    type="text"
                    className="sf-icon-btn"
                    aria-label={removeLabel}
                    title={removeLabel}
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
        {!collapsed && !target && editCard}
      </div>
    </section>
  );
}
