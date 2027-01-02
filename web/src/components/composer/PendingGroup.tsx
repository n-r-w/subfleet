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
import type { Chat, Controls, SteeringItem } from '../../api/types';
import { steerKey } from '../../state/outgoing';
import type { QueuedRow } from '../../state/outgoingProjection';
import type { Edit, Workbench } from '../../state/useWorkbench';
import { steeringEditKey } from '../../state/workbenchJournal';
import { usePendingEdit } from '../../state/workbenchJournalStore';
import { AcceptanceTime, OutgoingException } from '../transcript/OutgoingException';
import { IntentButton } from '../ui/IntentButton';
import { formatContinuationLabel, LoadMoreButton } from '../ui/LoadMoreButton';
import { IconButton } from '../ui/ViewHeader';
import { imagePickerAccept, useImages } from './Attachments';
import composerStyles from './Composer.module.css';
import { commandIntent, hasCompactPrefix, promptBinding, skillIssue } from './commands';
import { DraftEditor, insertTrigger } from './DraftEditor';
import pendingGroupStyles from './PendingGroup.module.css';

// Pending group disclosure, editing, and local toolbar labels.
const queueLabel = 'Queue';
const editingLabel = 'Editing';
const pausedLabel = 'Queue paused';
const resumeLabel = 'Resume queue';
const addLabel = 'Add to queued message';
const attachLabel = 'Attach images';
const mentionLabel = 'Mention file';
const skillsLabel = 'Skills';
const editLabel = 'Edit';
const steeringLabel = 'Steering';
const withdrawLabel = 'Withdraw';
const takeoverLabel = 'Take over edit';
const sendingLabel = 'Sending';
const cancelLabel = 'Cancel';
const saveLabel = 'Save ↵';
const imageCountLabel = (count: number) => `Images: ${count}`;
const steeringEditorLabel = 'Steering message';
const addToCorrectionLabel = 'Add to correction';
const moreCorrectionsLabel = 'More corrections';
const finishCurrentCorrectionLabel = 'Save or cancel the current Steering edit first';
const missingCorrection = 'No longer in Steering. Copy your changes before cancelling.';
const missingQueued = 'No longer queued. Copy your changes before cancelling.';
const staleEdit = 'Message changed in another tab. Cancel and reopen to edit the latest version.';
const revokedEdit = 'Edit hold ended. Copy your changes, then cancel and reopen.';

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
  /** Optional correction list, projected at the pinned revision. */
  steering?: readonly SteeringItem[];
  /** Loads another bounded page of corrections. */
  more?: () => void;
  /** Remaining unloaded corrections reported by the server, when known. */
  moreCount?: number;
  /** User-triggered continuation read is in flight. */
  loadingMore?: boolean;
  /** Any continuation read (including automatic revision renewal) is in flight. */
  busyMore?: boolean;
  /** Last continuation error shown inline above the retry control. */
  moreError?: Error | null;
  /** Correction to reveal at the operator's request. */
  reveal?: { operation: string };
}

/** A correction uses its admission coordinate as the locally stable row identity. */
function correctionRow(item: SteeringItem): QueuedRow & { correction: SteeringItem } {
  return { ...item, id: item.admission_cursor, revision: item.edit_revision, correction: item };
}

// Keeps the active edit and its controls together without replacing the main draft.
export function PendingGroup({
  id,
  controls,
  work,
  disabled,
  chat,
  steering,
  more,
  moreCount,
  loadingMore,
  busyMore,
  moreError,
  reveal,
}: Props) {
  const { paused, can_resume, queue_revision, overflow } = controls;
  const corrections = steering !== undefined;
  const title = corrections ? steeringLabel : queueLabel;
  const queue: (QueuedRow & { correction?: SteeringItem })[] = steering
    ? steering.map(correctionRow)
    : controls.queue;
  const editKey = corrections ? steeringEditKey(id) : id;
  const imageLimits = corrections ? controls.steer_images : controls.images;
  const skills = useMemo(
    () => controls.commands.filter((c) => c.kind === 'prompt_bound'),
    [controls.commands],
  );
  const edit = usePendingEdit(editKey, work.store);
  const picker = useRef<HTMLInputElement>(null);
  const editor = useRef<EditorView>(null);
  const listId = useId();
  const [collapsed, setCollapsed] = useState(false);
  const revealRow = useRef<HTMLDivElement>(null);
  useLayoutEffect(() => {
    if (reveal) setCollapsed(false);
  }, [reveal]);
  useLayoutEffect(() => {
    if (reveal && !collapsed) revealRow.current?.scrollIntoView?.({ block: 'nearest' });
  }, [reveal, collapsed]);
  const itemId = edit?.item;
  const target = queue.find((item) => item.id === itemId);
  // A restored hold or a newly selected target brings its card back into view.
  useLayoutEffect(() => {
    if (itemId !== undefined) setCollapsed(false);
  }, [itemId]);
  const editCardRef = useRef<HTMLDivElement>(null);
  const pending = work.pending(id)?.intent.kind;
  const finishing = corrections
    ? pending === 'save_steer' || pending === 'cancel_steer'
    : pending === 'edit' || pending === 'cancel_edit';
  const change = (value: Partial<Edit>) => {
    if (edit && !finishing) work.edit(editKey, { ...edit, ...value });
  };
  const images = useImages(id, edit?.images ?? [], (next) => change({ images: next }));
  const hasUploads = edit?.images.some((part) => 'file' in part);
  // A pause receipt can reach us before the refreshed controls. Only newer snapshots can revoke it.
  const revision = corrections ? controls.steering_revision : queue_revision;
  const newerCut = !!edit && revision > edit.beforePause;
  // A stale local copy belongs beside the current row, not in place of it.
  const stale = newerCut && !!target && target.revision !== edit?.revision;
  const revoked = corrections
    ? !!(target?.correction?.exception || target?.correction?.sending) ||
      (newerCut && target?.correction?.edit_owner !== edit?.owner)
    : newerCut && (!controls.editing || controls.edit_item_id !== edit?.item);
  const inRecovery = !target || stale || revoked;
  const remoteHold = controls.editing && (!edit || inRecovery);
  const issue = !edit
    ? undefined
    : !target
      ? corrections
        ? missingCorrection
        : missingQueued
      : stale
        ? staleEdit
        : revoked
          ? revokedEdit
          : hasCompactPrefix(edit.text)
            ? compactInQueue
            : (skillIssue(edit, chat) ?? (hasUploads ? images.problem(imageLimits) : undefined));
  const attachments = edit?.images;
  useLayoutEffect(() => {
    // Reveal the card on open, relocation or content changes that can hide its toolbar.
    if (!collapsed && itemId !== undefined) {
      void attachments;
      void inRecovery;
      void issue;
      const options: ScrollIntoViewOptions & { container: 'nearest' } = {
        block: 'nearest',
        container: 'nearest',
      };
      editCardRef.current?.scrollIntoView?.(options);
    }
  }, [attachments, collapsed, inRecovery, issue, itemId]);
  if (!queue.length && !edit && !more && !moreError) return null;

  const blocked = disabled || !!issue || !edit || (!edit.text.trim() && !edit.images.length);
  function submit() {
    if (blocked || !edit) return;
    const body = {
      edit_owner: edit.owner,
      text: edit.text,
      binding: promptBinding(edit),
      image_ids: edit.images.map((img) => ('file' in img ? '' : img.id)),
    };
    void work.run(
      edit.target
        ? {
            kind: 'save_steer',
            task: id,
            target: edit.target,
            body: { ...body, expected_revision: edit.revision },
          }
        : { kind: 'edit', task: id, item: edit.item, body: { ...body, revision: edit.revision } },
    );
  }
  function cancel() {
    if (disabled || !edit) return;
    void work.run(
      edit.target
        ? {
            kind: 'cancel_steer',
            task: id,
            target: edit.target,
            body: { edit_owner: edit.owner, expected_revision: edit.revision },
          }
        : {
            kind: 'cancel_edit',
            task: id,
            body: { edit_owner: edit.owner, item_id: edit.item, revision: edit.revision },
          },
    );
  }
  const editCard = edit && (
    <div key={`edit:${edit.item}`} ref={editCardRef} className={composerStyles.queueEdit}>
      {images.previews}
      {issue && (
        <div role="alert" className={pendingGroupStyles.queueWarning}>
          {issue}
        </div>
      )}
      <DraftEditor
        task={work.live ? id : undefined}
        editor={editor}
        completionMode="all"
        label={corrections ? steeringEditorLabel : undefined}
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
      <div className={pendingGroupStyles.queueToolbar}>
        {imageLimits && (
          <input
            hidden
            ref={picker}
            type="file"
            multiple
            aria-label={attachLabel}
            accept={imagePickerAccept}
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
              ...(imageLimits ? [{ key: 'image', label: attachLabel }] : []),
              { key: 'file', label: mentionLabel, disabled: !work.live },
              ...(skills.length ? [{ key: 'skills', label: skillsLabel }] : []),
            ],
            onClick: ({ key }) => {
              if (key === 'image') picker.current?.click();
              else insertTrigger(editor.current, key === 'file' ? '@' : '/');
            },
          }}
        >
          <IconButton
            label={corrections ? addToCorrectionLabel : addLabel}
            icon={<PlusOutlined />}
            disabled={finishing}
          />
        </Dropdown>
        <div className={`sf-nested-actions ${pendingGroupStyles.queueActions}`}>
          <IntentButton intent="cancel" source={edit} disabled={disabled} onClick={cancel}>
            {cancelLabel}
          </IntentButton>
          <IntentButton
            type="primary"
            intent="save"
            source={edit}
            disabled={blocked}
            onClick={submit}
          >
            {saveLabel}
          </IntentButton>
        </div>
      </div>
    </div>
  );
  return (
    <section className={pendingGroupStyles.queue} aria-label={title}>
      <div className={pendingGroupStyles.queueHead}>
        <button
          type="button"
          className={pendingGroupStyles.queueToggle}
          aria-expanded={!collapsed}
          aria-controls={listId}
          onClick={() => setCollapsed(!collapsed)}
        >
          {collapsed ? (
            <CaretRightOutlined aria-hidden="true" />
          ) : (
            <CaretDownOutlined aria-hidden="true" />
          )}
          {title}{' '}
          <span className="sf-count">{corrections ? controls.steering_total : queue.length}</span>
          {collapsed && edit && (
            <span className={pendingGroupStyles.queueEditing}>{editingLabel}</span>
          )}
        </button>
        {!corrections && !edit && paused && (
          <div className={`sf-nested-actions ${pendingGroupStyles.queueActions}`}>
            <span className={pendingGroupStyles.queuePaused}>{pausedLabel}</span>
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
      <div
        id={listId}
        className={pendingGroupStyles.queueList}
        data-editing={!!edit}
        hidden={collapsed}
      >
        {!corrections && overflow && (
          <div className={pendingGroupStyles.queueWarning} role="status">
            {overflow}
          </div>
        )}
        {!collapsed &&
          queue.map((item) => {
            if (edit?.item === item.id && !inRecovery) return editCard;
            const canEdit = !item.correction || item.correction.can_edit;
            const canWithdraw = !item.correction || item.correction.can_withdraw;
            return (
              <div
                key={item.id}
                className={pendingGroupStyles.queueRow}
                ref={reveal?.operation === item.operation_id ? revealRow : undefined}
              >
                <div className={pendingGroupStyles.queueSummary}>
                  <div className={pendingGroupStyles.queueBody} title={item.text}>
                    {item.text}
                  </div>
                  {!!(item.sourceImageCount ?? item.images.length) && (
                    <span
                      className={pendingGroupStyles.queueImageCount}
                      role="img"
                      aria-label={imageCountLabel(item.sourceImageCount ?? item.images.length)}
                    >
                      <PictureOutlined aria-hidden="true" />{' '}
                      {item.sourceImageCount ?? item.images.length}
                    </span>
                  )}
                  {item.correction?.sending && <span className="sf-pill">{sendingLabel}</span>}
                  {(canEdit || canWithdraw) && (
                    <span className={`sf-nested-actions ${pendingGroupStyles.queueActions}`}>
                      {canEdit && (
                        <IntentButton
                          type="text"
                          className="sf-icon-btn"
                          aria-label={!corrections && remoteHold ? takeoverLabel : editLabel}
                          title={
                            corrections && edit
                              ? finishCurrentCorrectionLabel
                              : !corrections && remoteHold
                                ? takeoverLabel
                                : editLabel
                          }
                          icon={<EditOutlined />}
                          intent={`edit:${item.revision}`}
                          disabled={
                            disabled ||
                            item.awaitingControls ||
                            (corrections && !!edit) ||
                            (!corrections &&
                              !!remoteHold &&
                              item.id !== (controls.edit_item_id ?? queue[0]?.id))
                          }
                          onClick={() =>
                            void work.run(
                              item.correction
                                ? {
                                    kind: 'hold_steer',
                                    task: id,
                                    item: item.correction,
                                    beforeHold: revision,
                                  }
                                : {
                                    kind: 'pause',
                                    task: id,
                                    item,
                                    owner: edit && !revoked ? edit.owner : undefined,
                                    beforePause: queue_revision,
                                  },
                            )
                          }
                        />
                      )}
                      {canWithdraw && (
                        <IntentButton
                          type="text"
                          className="sf-icon-btn"
                          aria-label={withdrawLabel}
                          title={withdrawLabel}
                          icon={<CloseOutlined />}
                          intent={`remove:${item.revision}`}
                          disabled={
                            disabled || item.awaitingControls || (!corrections && !!remoteHold)
                          }
                          onClick={() =>
                            void work.run(
                              item.correction
                                ? {
                                    kind: 'withdraw_steer',
                                    task: id,
                                    target: item.operation_id,
                                    revision: item.revision,
                                  }
                                : {
                                    kind: 'withdraw',
                                    task: id,
                                    item: item.id,
                                    body: { revision: item.revision },
                                  },
                            )
                          }
                        />
                      )}
                    </span>
                  )}
                  {!item.correction?.exception && <AcceptanceTime at={item.accepted_at} />}
                </div>
                {item.correction?.exception && (
                  <OutgoingException
                    id={steerKey(item.operation_id)}
                    text={item.text}
                    parts={item.images}
                    at={item.accepted_at}
                    exception={item.correction.exception}
                  />
                )}
              </div>
            );
          })}
        {!collapsed && inRecovery && editCard}
        {!collapsed && (more || moreError) && (
          <div className={pendingGroupStyles.outgoingContinuation}>
            {more ? (
              <LoadMoreButton
                type="text"
                error={moreError}
                remaining={moreCount}
                loading={Boolean(loadingMore)}
                disabled={Boolean(busyMore)}
                onLoad={more}
              >
                {formatContinuationLabel(moreCorrectionsLabel, moreCount)}
              </LoadMoreButton>
            ) : (
              moreError && (
                <div className="sf-continuation-error" role="alert">
                  {moreError.message}
                </div>
              )
            )}
          </div>
        )}
      </div>
    </section>
  );
}
