import { ArrowDownOutlined, ArrowUpOutlined, DeleteOutlined } from '@ant-design/icons';
import { Alert, Button, Input, Popconfirm, Spin } from 'antd';
import { type FormEvent, type KeyboardEvent, useRef, useState } from 'react';
import type { WorkStage, WorkStageCategory } from '../../api/types';
import {
  useCreateWorkStage,
  useDeleteWorkStage,
  useReorderWorkStages,
  useUpdateWorkStage,
  useWorkStages,
} from '../../state/useWorkStages';
import { usePopconfirmEscape } from '../ui/usePopconfirmEscape';
import { IconButton } from '../ui/ViewHeader';
import { WorkStageIcon } from './WorkStageIcon';
import { workStageCategories } from './workStageMeta';
import './board.css';

/** Form limits mirror the catalog's public validation contract. */
const MAX_NAME_RUNES = 64;
const NAME_REQUIRED = 'Enter a stage name.';
const NAME_TOO_LONG = 'Use 64 characters or fewer.';
const NEW_NAME = 'New stage name';
const NEW_CATEGORY = 'New stage category';
const ADD = 'Add stage';
const DELETE = 'Delete';
const DELETE_STAGE = 'Delete stage';
const MOVE_UP = 'Move up';
const MOVE_DOWN = 'Move down';
const CANCEL = 'Cancel';
const NO_STAGES = 'No stages';
const RETRY = 'Retry';
const DEFAULT_CATEGORY: WorkStageCategory = 'research';
/** Units distinguish usage from the enclosing category's stage count. */
const CHAT_UNIT = 'chat';
const CHATS_UNIT = 'chats';

/** Checks basic form validity without duplicating server-side uniqueness rules. */
function validateName(name: string) {
  if (!name) return NAME_REQUIRED;
  if (Array.from(name).length > MAX_NAME_RUNES) return NAME_TOO_LONG;
  return undefined;
}

/** Read-only usage breakdown and the exact effect of deleting an entry. */
function stageUsage({ active_task_count: active, archived_task_count: archived }: WorkStage) {
  const total = active + archived;
  const count = `${total} ${total === 1 ? CHAT_UNIT : CHATS_UNIT}`;
  return {
    count,
    label: `${active} active · ${archived} archived`,
    impact:
      total === 0
        ? 'No chats use this stage.'
        : `${count} (${archived} archived) ${total === 1 ? 'uses' : 'use'} this stage and will become unstaged.`,
  };
}

/** Fixed categories do not require a separate searchable picker. */
function CategorySelect({
  label,
  category,
  disabled,
  onChange,
}: {
  /** Accessible name of the form field. */
  label: string;
  /** Selected catalog category. */
  category: WorkStageCategory;
  /** Disables edits while a stage update is submitted. */
  disabled?: boolean;
  /** Receives one of the fixed category choices. */
  onChange: (value: WorkStageCategory) => void;
}) {
  return (
    <select
      aria-label={label}
      value={category}
      disabled={disabled}
      onChange={(event) => {
        const choice = workStageCategories.find(({ id }) => id === event.target.value);
        if (choice) onChange(choice.id);
      }}
    >
      {workStageCategories.map(({ id, label }) => (
        <option key={id} value={id}>
          {label}
        </option>
      ))}
    </select>
  );
}

/** Catalog creation stays independent of existing rows and their errors. */
function AddStageForm() {
  const [name, setName] = useState('');
  const [category, setCategory] = useState(DEFAULT_CATEGORY);
  const [invalid, setInvalid] = useState<string>();
  const create = useCreateWorkStage();
  const error = invalid ?? create.error?.message;

  function submit(event: FormEvent) {
    event.preventDefault();
    const normalized = name.trim();
    const message = validateName(normalized);
    setInvalid(message);
    if (message || create.isPending) return;
    create.mutate({ name: normalized, category }, { onSuccess: () => setName('') });
  }

  return (
    <form className="sf-stage-add" onSubmit={submit}>
      <Input
        size="small"
        aria-label={NEW_NAME}
        aria-invalid={!!error}
        placeholder={NEW_NAME}
        value={name}
        disabled={create.isPending}
        onChange={(event) => {
          setName(event.target.value);
          setInvalid(undefined);
          create.reset();
        }}
      />
      <CategorySelect
        label={NEW_CATEGORY}
        category={category}
        disabled={create.isPending}
        onChange={setCategory}
      />
      <Button
        size="small"
        type="primary"
        htmlType="submit"
        className="sf-stable-loading"
        loading={create.isPending}
      >
        {ADD}
      </Button>
      {error && (
        <div role="alert" className="sf-stage-edit-error">
          {error}
        </div>
      )}
    </form>
  );
}

/** Updates one existing entry and confirms irreversible removal at its action button. */
function StageRow({
  stage,
  first,
  last,
  reorderPending,
  move,
}: {
  /** The latest server-projected stage including usage. */
  stage: WorkStage;
  /** At the top of its category. */
  first: boolean;
  /** At the end of its category. */
  last: boolean;
  /** A category order write is in flight. */
  reorderPending: boolean;
  /** Moves this row one position within its existing category. */
  move: (direction: -1 | 1) => void;
}) {
  const [draft, setDraft] = useState<string>();
  const [invalid, setInvalid] = useState<string>();
  const [confirm, setConfirm] = useState(false);
  const update = useUpdateWorkStage();
  const remove = useDeleteWorkStage();
  const usage = stageUsage(stage);
  const error = invalid ?? update.error?.message ?? remove.error?.message;
  const deleteButton = useRef<HTMLButtonElement>(null);

  function closeConfirm() {
    setConfirm(false);
    deleteButton.current?.focus({ preventScroll: true });
  }

  usePopconfirmEscape(confirm, closeConfirm);

  function commit() {
    if (draft === undefined || update.isPending) return;
    const name = draft.trim();
    const message = validateName(name);
    setInvalid(message);
    if (message) return;
    if (name === stage.name) setDraft(undefined);
    else update.mutate({ id: stage.id, body: { name } }, { onSuccess: () => setDraft(undefined) });
  }

  function editKey(event: KeyboardEvent<HTMLInputElement>) {
    if (event.nativeEvent.isComposing) return;
    if (event.key === 'Enter') {
      event.preventDefault();
      commit();
    } else if (event.key === 'Escape' && draft !== undefined) {
      event.preventDefault();
      setDraft(undefined);
      setInvalid(undefined);
      update.reset();
    }
  }

  return (
    <div className="sf-stage-edit-row">
      <Input
        size="small"
        aria-label={`Stage name: ${stage.name}`}
        aria-invalid={!!error}
        value={draft ?? stage.name}
        readOnly={update.isPending || remove.isPending}
        onChange={(event) => {
          setDraft(event.target.value);
          setInvalid(undefined);
          update.reset();
        }}
        onBlur={commit}
        onKeyDown={editKey}
      />
      <span className="sf-board-count sf-stage-usage" title={usage.label}>
        {usage.count}
      </span>
      <CategorySelect
        label={`Category for ${stage.name}`}
        category={stage.category}
        disabled={update.isPending || remove.isPending}
        onChange={(category) => {
          if (category !== stage.category) update.mutate({ id: stage.id, body: { category } });
        }}
      />
      <div className="sf-stage-row-actions">
        <IconButton
          label={`Move ${stage.name} up`}
          title={MOVE_UP}
          icon={<ArrowUpOutlined />}
          disabled={first || reorderPending || update.isPending || remove.isPending}
          onClick={() => move(-1)}
        />
        <IconButton
          label={`Move ${stage.name} down`}
          title={MOVE_DOWN}
          icon={<ArrowDownOutlined />}
          disabled={last || reorderPending || update.isPending || remove.isPending}
          onClick={() => move(1)}
        />
        <span className="sf-confirm-anchor" data-open={confirm}>
          <Popconfirm
            open={confirm}
            onOpenChange={setConfirm}
            placement="topRight"
            title={`Delete ${stage.name}?`}
            description={usage.impact}
            okText={DELETE}
            okButtonProps={{ danger: true, loading: remove.isPending }}
            cancelText={CANCEL}
            onCancel={closeConfirm}
            onConfirm={() => {
              remove.mutate(stage.id, {
                onError: closeConfirm,
                onSuccess: () => setConfirm(false),
              });
            }}
            // The modal panel itself is pointer-transparent; its content is interactive.
            getPopupContainer={(node) =>
              node.closest<HTMLElement>('.ant-modal-container') ?? document.body
            }
          >
            <IconButton
              ref={deleteButton}
              label={`Delete ${stage.name}`}
              title={DELETE_STAGE}
              tone="quiet-danger"
              icon={<DeleteOutlined />}
              disabled={update.isPending || remove.isPending}
            />
          </Popconfirm>
        </span>
      </div>
      {error && (
        <div role="alert" className="sf-stage-edit-error">
          {error}
        </div>
      )}
    </div>
  );
}

/** Allows editing the live stage catalog from inside the board's dialog. */
export default function ManageStagesModal() {
  const catalog = useWorkStages(true);
  const reorder = useReorderWorkStages();
  return (
    <div className="sf-stage-manager-content">
      <AddStageForm />
      {catalog.error && (
        <Alert
          type="error"
          title={catalog.error.message}
          action={
            <Button size="small" onClick={() => void catalog.refetch()}>
              {RETRY}
            </Button>
          }
        />
      )}
      {catalog.isPending && <Spin delay={150} />}
      {reorder.error && (
        <div role="alert" className="sf-stage-edit-error">
          {reorder.error.message}
        </div>
      )}
      {catalog.data &&
        workStageCategories.map(({ id, label }) => {
          const stages = catalog.data.stages
            .filter(({ category }) => category === id)
            .sort((a, b) => a.sort_order - b.sort_order);
          return (
            <section aria-label={label} className="sf-stage-manager-group" key={id}>
              <h3>
                <WorkStageIcon category={id} />
                <span>{label}</span>
                <span className="sf-board-count">{stages.length}</span>
              </h3>
              {stages.length === 0 && <div className="sf-stage-manager-empty">{NO_STAGES}</div>}
              {stages.map((stage, index) => (
                <StageRow
                  key={stage.id}
                  stage={stage}
                  first={index === 0}
                  last={index === stages.length - 1}
                  reorderPending={reorder.isPending}
                  move={(direction) => {
                    const target = stages[index + direction];
                    if (!target || reorder.isPending) return;
                    const ids = stages.map(({ id }) => id);
                    ids[index] = target.id;
                    ids[index + direction] = stage.id;
                    reorder.mutate({ category: id, stage_ids: ids });
                  }}
                />
              ))}
            </section>
          );
        })}
    </div>
  );
}
