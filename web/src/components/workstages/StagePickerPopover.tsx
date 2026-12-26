import { Button, Popover } from 'antd';
import { type KeyboardEvent, type ReactElement, useEffect, useId, useRef, useState } from 'react';
import type { WorkStage } from '../../api/types';
import { useSetTaskWorkStage, useWorkStages } from '../../state/useWorkStages';
import { usePopconfirmEscape } from '../ui/usePopconfirmEscape';
import { WorkStageIcon } from './WorkStageIcon';
import {
  matchesNoStage,
  matchingStageGroups,
  NO_STAGE_LABEL,
  SEARCH_STAGES_LABEL,
  SET_STAGE_LABEL,
  UNSTAGED_STAGE_TOKEN,
} from './workStageMeta';

/** Picker feedback and accessibility labels. */
const NO_MATCHES = 'No matching stages';
const LOADING = 'Loading stages…';
const RETRY = 'Retry';
const OPTIONS_LABEL = 'Work stages';

/** Shared keyboard and search surface for assignment and category-scoped drop. */
interface StagePickerListProps {
  /** Catalog entries available to this picker. */
  stages: readonly WorkStage[];
  /** Current assignment, if any. */
  currentId?: string;
  /** Offers clearing an assignment in addition to selecting a stage. */
  includeUnstaged?: boolean;
  /** Allows a small, category-scoped picker to omit search. */
  searchable?: boolean;
  /** Allows the caller to supply its own category heading. */
  groupByCategory?: boolean;
  /** Keeps one write in flight at a time. */
  disabled?: boolean;
  /** Receives undefined when the assignment should be cleared. */
  onSelect: (id?: string) => void;
  /** Closes the parent surface, returning focus as appropriate. */
  onDismiss: () => void;
}

/** Searchable options with shared focus, highlight, and activation behavior. */
export function StagePickerList({
  stages,
  currentId,
  includeUnstaged = false,
  searchable = true,
  groupByCategory = true,
  disabled,
  onSelect,
  onDismiss,
}: StagePickerListProps) {
  const [query, setQuery] = useState('');
  const [highlighted, setHighlighted] = useState<string>();
  const surface = useRef<HTMLFieldSetElement>(null);
  const input = useRef<HTMLInputElement>(null);
  const list = useRef<HTMLDivElement>(null);
  const listId = useId();
  const term = query.trim().toLowerCase();
  const groups = matchingStageGroups(stages, term);
  const grouped =
    groupByCategory && matchingStageGroups(stages, '').some((group) => group.stages.length > 1);
  const noStage = includeUnstaged && matchesNoStage(term);
  const ids = groups.flatMap((group) => group.stages.map((stage) => stage.id));
  if (noStage) ids.push(UNSTAGED_STAGE_TOKEN);
  const active = highlighted && ids.includes(highlighted) ? highlighted : ids[0];
  const searchFirst = searchable && stages.length > 5;
  useEffect(() => {
    const target = searchFirst ? input.current : surface.current;
    target?.focus({ preventScroll: true });
  }, [searchFirst]);
  useEffect(() => {
    if (active)
      list.current?.querySelector('[data-highlighted]')?.scrollIntoView?.({ block: 'nearest' });
  }, [active]);

  function select(id: string) {
    if (!disabled) onSelect(id === UNSTAGED_STAGE_TOKEN ? undefined : id);
  }

  function handleKey(event: KeyboardEvent) {
    if (event.key === 'Escape') {
      event.preventDefault();
      onDismiss();
    } else if (active && (event.key === 'ArrowDown' || event.key === 'ArrowUp')) {
      event.preventDefault();
      const index =
        highlighted === undefined ? (event.key === 'ArrowDown' ? -1 : 0) : ids.indexOf(active);
      setHighlighted(ids[(index + (event.key === 'ArrowDown' ? 1 : -1) + ids.length) % ids.length]);
    } else if (active && event.key === 'Enter' && !event.nativeEvent.isComposing) {
      event.preventDefault();
      select(active);
    }
  }

  function option(id: string, label: string, category?: WorkStage['category']) {
    const selected = id === (currentId ?? UNSTAGED_STAGE_TOKEN);
    return (
      <button
        type="button"
        role="option"
        id={`${listId}-${id}`}
        key={id}
        aria-selected={selected}
        tabIndex={-1}
        data-highlighted={active === id || undefined}
        disabled={disabled}
        className="sf-stage-option"
        onClick={() => select(id)}
      >
        <WorkStageIcon category={category} size={12} />
        <span className="sf-stage-name" title={label}>
          {label}
        </span>
        {selected && <span aria-hidden="true">✓</span>}
      </button>
    );
  }

  return (
    <fieldset
      className="sf-stage-group"
      ref={surface}
      tabIndex={-1}
      aria-label={OPTIONS_LABEL}
      onKeyDown={handleKey}
    >
      {searchable && (
        <input
          ref={input}
          type="text"
          role="combobox"
          aria-label={SEARCH_STAGES_LABEL}
          aria-expanded="true"
          aria-controls={listId}
          aria-activedescendant={active ? `${listId}-${active}` : undefined}
          placeholder={SEARCH_STAGES_LABEL}
          value={query}
          className="sf-stage-search"
          onChange={(event) => {
            setQuery(event.target.value);
            setHighlighted(undefined);
          }}
        />
      )}
      <div
        className="sf-stage-list"
        id={listId}
        ref={list}
        role="listbox"
        aria-label={OPTIONS_LABEL}
      >
        {groups.map((group) => {
          if (!group.stages.length) return null;
          const options = group.stages.map((stage) => option(stage.id, stage.name, stage.category));
          return grouped ? (
            <fieldset key={group.id} className="sf-stage-group" aria-label={group.label}>
              <div className="sf-stage-group-title" aria-hidden="true">
                {group.label}
              </div>
              {options}
            </fieldset>
          ) : (
            options
          );
        })}
        {noStage && option(UNSTAGED_STAGE_TOKEN, NO_STAGE_LABEL)}
      </div>
      {!active && (
        <div className="sf-stage-feedback" role="status">
          {NO_MATCHES}
        </div>
      )}
    </fieldset>
  );
}

/** Controlled task assignment popover anchored to its originating button. */
interface StagePickerPopoverProps {
  /** Active task to update. */
  taskId: string;
  /** Current assignment, if any. */
  currentId?: string;
  /** Whether the popup is visible and should load the catalog. */
  open: boolean;
  /** Closes the picker without changing its anchor. */
  onDismiss: () => void;
  /** Trigger or trigger composition, such as a sidebar dropdown. */
  children: ReactElement;
}

/** Loads catalog data and edits the task only while its picker is mounted. */
function TaskStageOptions({
  taskId,
  currentId,
  onDismiss,
}: Pick<StagePickerPopoverProps, 'taskId' | 'currentId' | 'onDismiss'>) {
  const catalog = useWorkStages(true);
  const mutation = useSetTaskWorkStage();
  return (
    <>
      {catalog.data ? (
        <StagePickerList
          stages={catalog.data.stages}
          currentId={currentId}
          includeUnstaged
          disabled={mutation.isPending}
          onDismiss={onDismiss}
          onSelect={(stageId) => {
            if (stageId === currentId) onDismiss();
            else mutation.mutate({ id: taskId, stageId }, { onSuccess: onDismiss });
          }}
        />
      ) : (
        !catalog.error && (
          <div className="sf-stage-feedback" role="status">
            {LOADING}
          </div>
        )
      )}
      {catalog.error && (
        <div className="sf-stage-feedback" role="alert">
          {catalog.error.message}{' '}
          <Button size="small" type="text" onClick={() => void catalog.refetch()}>
            {RETRY}
          </Button>
        </div>
      )}
      {mutation.error && (
        <div className="sf-stage-feedback" role="alert">
          {mutation.error.message}
        </div>
      )}
    </>
  );
}

/** Anchors stage assignment to the originating control and returns focus on dismiss. */
export function StagePickerPopover({
  taskId,
  currentId,
  open,
  onDismiss,
  children,
}: StagePickerPopoverProps) {
  const anchor = useRef<HTMLSpanElement>(null);
  const panel = useRef<HTMLDivElement>(null);

  function dismiss() {
    onDismiss();
    anchor.current?.querySelector('button')?.focus();
  }

  usePopconfirmEscape(open, dismiss);
  return (
    <Popover
      open={open}
      trigger="click"
      placement="bottomLeft"
      destroyOnHidden
      onOpenChange={(next) => {
        if (!next && open) dismiss();
      }}
      afterOpenChange={(next) => {
        if (next && panel.current && !panel.current.contains(document.activeElement)) {
          panel.current.focus({ preventScroll: true });
        }
      }}
      content={
        open && (
          <div
            ref={panel}
            className="sf-stage-picker"
            role="dialog"
            aria-label={SET_STAGE_LABEL}
            tabIndex={-1}
          >
            <TaskStageOptions taskId={taskId} currentId={currentId} onDismiss={dismiss} />
          </div>
        )
      }
    >
      <span className="sf-stage-anchor" ref={anchor}>
        {children}
      </span>
    </Popover>
  );
}
