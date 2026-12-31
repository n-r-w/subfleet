import { Button, Popover } from 'antd';
import { type RefObject, useEffect, useId, useRef, useState } from 'react';
import type { useWorkStages } from '../../state/useWorkStages';
import { usePopconfirmEscape } from '../ui/usePopconfirmEscape';
import { WorkStageIcon } from './WorkStageIcon';
import {
  matchesNoStage,
  matchingStageGroups,
  NO_STAGE_LABEL,
  SEARCH_STAGES_LABEL,
  UNSTAGED_STAGE_TOKEN,
} from './workStageMeta';

/** Filter summary and available actions. */
const STAGES = 'Stages';
const SEARCH_STAGES_PLACEHOLDER = 'Filter stages…';
const SELECT_ALL = 'Select all';
const CLEAR = 'Clear';
const CLEAR_STAGES = 'Clear stages';
const LOADING = 'Loading stages…';
const NO_MATCHES = 'No matching stages';
const RETRY = 'Retry';
const SELECTED = 'selected';

/** Shared searchable work-stage multi-select body props. */
export interface StageFilterBodyProps {
  /** Catalog and its current fetch status. */
  catalog: ReturnType<typeof useWorkStages>;
  /** Selected catalog IDs, optionally including the unstaged filter token. */
  selected: readonly string[];
  /** Applies a complete replacement selection. */
  onChange: (selected: string[]) => void;
  /** Controlled search query owned by the hosting popover. */
  query: string;
  /** Updates the search query as the operator types. */
  onQueryChange: (query: string) => void;
  /** Optional ref attached to the stage search input for initial focus management. */
  searchRef?: RefObject<HTMLInputElement | null>;
  /** Optional callback invoked once the body mounts with its search input attached. */
  onMount?: () => void;
}

/** Searchable canonical work-stage multi-select list reused across stage filter popovers. */
export function StageFilterBody({
  catalog,
  selected,
  onChange,
  query,
  onQueryChange,
  searchRef,
  onMount,
}: StageFilterBodyProps) {
  const onMountRef = useRef(onMount);
  onMountRef.current = onMount;
  useEffect(() => {
    onMountRef.current?.();
  }, []);
  const term = query.trim().toLowerCase();
  const stages = catalog.data?.stages ?? [];
  const groups = matchingStageGroups(stages, term);
  const noStage = matchesNoStage(term);
  const checked = new Set(selected);

  function toggle(ids: string[]) {
    const next = new Set(checked);
    const remove = ids.every((id) => checked.has(id));
    for (const id of ids) {
      if (remove) next.delete(id);
      else next.add(id);
    }
    onChange([...next]);
  }

  function option(id: string, label: string, category?: (typeof groups)[number]['id']) {
    return (
      <label key={id} className="sf-stage-filter-option">
        <input type="checkbox" checked={checked.has(id)} onChange={() => toggle([id])} />
        <WorkStageIcon category={category} size={12} />
        <span className="sf-stage-name" title={label}>
          {label}
        </span>
      </label>
    );
  }

  return (
    <>
      <input
        ref={searchRef}
        type="search"
        aria-label={SEARCH_STAGES_LABEL}
        placeholder={SEARCH_STAGES_PLACEHOLDER}
        className="sf-stage-search"
        value={query}
        onChange={(event) => onQueryChange(event.target.value)}
      />
      <div className="sf-stage-list">
        {groups.map(({ id, label, stages: matches }) => {
          if (!matches.length) return null;
          const ids = matches.map((stage) => stage.id);
          const action = ids.every((value) => checked.has(value)) ? CLEAR : SELECT_ALL;
          return (
            <fieldset key={id} className="sf-stage-group" aria-label={label}>
              <div className="sf-stage-group-title">
                {label}
                <button
                  type="button"
                  onClick={() => toggle(ids)}
                  aria-label={`${action}: ${label}`}
                >
                  {action}
                </button>
              </div>
              {matches.map((stage) => option(stage.id, stage.name, stage.category))}
            </fieldset>
          );
        })}
        {noStage && groups.some((group) => group.stages.length > 0) && (
          <div className="sf-stage-divider" aria-hidden="true" />
        )}
        {noStage && option(UNSTAGED_STAGE_TOKEN, NO_STAGE_LABEL)}
        {catalog.isPending && !catalog.error && (
          <div className="sf-stage-feedback" role="status">
            {LOADING}
          </div>
        )}
        {!catalog.error &&
          !catalog.isPending &&
          !noStage &&
          groups.every((group) => !group.stages.length) && (
            <div className="sf-stage-feedback" role="status">
              {NO_MATCHES}
            </div>
          )}
        {catalog.error && (
          <div className="sf-stage-feedback" role="alert">
            {catalog.error.message}{' '}
            <Button size="small" type="text" onClick={() => void catalog.refetch()}>
              {RETRY}
            </Button>
          </div>
        )}
      </div>
    </>
  );
}

/** Independent stage filter selection managed by a trigger button. */
interface StageFilterProps {
  /** Catalog and its current fetch status. */
  catalog: ReturnType<typeof useWorkStages>;
  /** Selected catalog IDs, optionally including the unstaged filter token. */
  selected: readonly string[];
  /** Applies a complete replacement selection. */
  onChange: (selected: string[]) => void;
}

/** Bounded stage multi-select with search-scoped category bulk actions. */
export function StageFilterControl({ catalog, selected, onChange }: StageFilterProps) {
  const [open, setOpen] = useState(false);
  const [query, setQuery] = useState('');
  const trigger = useRef<HTMLButtonElement>(null);
  const search = useRef<HTMLInputElement>(null);
  const panelId = useId();
  const stages = catalog.data?.stages ?? [];
  const stageNames = selected.flatMap((id) => {
    if (id === UNSTAGED_STAGE_TOKEN) return [NO_STAGE_LABEL];
    const name = stages.find((stage) => stage.id === id)?.name;
    return name ? [name] : [];
  });
  const summary =
    selected.length === 0
      ? STAGES
      : `${STAGES}: ${selected.length === 1 && stageNames.length === 1 ? stageNames[0] : `${selected.length} ${SELECTED}`}`;

  function changeOpen(next: boolean) {
    setOpen(next);
    if (next) setQuery('');
    else trigger.current?.focus();
  }

  usePopconfirmEscape(open, () => changeOpen(false));

  return (
    <div className="sf-stage-filter-control">
      <Popover
        trigger="click"
        placement="bottomLeft"
        open={open}
        onOpenChange={changeOpen}
        afterOpenChange={(next) => {
          if (next) search.current?.focus({ preventScroll: true });
        }}
        destroyOnHidden
        content={
          open && (
            <div className="sf-stage-filter-popup" role="dialog" aria-label={STAGES} id={panelId}>
              <StageFilterBody
                catalog={catalog}
                selected={selected}
                onChange={onChange}
                query={query}
                onQueryChange={setQuery}
                searchRef={search}
              />
            </div>
          )
        }
      >
        <Button
          size="small"
          onClick={() => {
            if (!open) changeOpen(true);
          }}
          ref={trigger}
          aria-haspopup="dialog"
          aria-expanded={open}
          aria-controls={open ? panelId : undefined}
          title={stageNames.length ? stageNames.join(', ') : summary}
        >
          <span className="sf-stage-name">{summary}</span>
          <span aria-hidden="true">▾</span>
        </Button>
      </Popover>
      {selected.length > 0 && (
        <Button
          size="small"
          type="text"
          aria-label={CLEAR_STAGES}
          title={CLEAR_STAGES}
          onClick={() => {
            onChange([]);
            trigger.current?.focus();
          }}
        >
          ×
        </Button>
      )}
    </div>
  );
}
