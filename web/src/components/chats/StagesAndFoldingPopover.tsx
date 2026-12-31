import { Button, Popover } from 'antd';
import { lazy, Suspense, useCallback, useId, useRef, useState } from 'react';
import type { useWorkStages } from '../../state/useWorkStages';
import { ChunkErrorBoundary } from '../ui/ChunkErrorBoundary';
import { usePopconfirmEscape } from '../ui/usePopconfirmEscape';
import { IconButton } from '../ui/ViewHeader';
import './sidebar-controls.css';

/** Defer stage-filter list markup until the operator opens the sidebar filter popover. */
const LazyStageFilterBody = lazy(() =>
  import('../workstages/StageFilterControl').then((module) => ({
    default: module.StageFilterBody,
  })),
);

/** Stable accessibility, heading, and action copy for the Stages and folding popover. */
const FILTERS_LABEL = 'Filters';
const SHOW_FILTERS_TITLE = 'Show filters';
const HIDE_FILTERS_TITLE = 'Hide filters';
const POPOVER_DIALOG_LABEL = 'Stages and folding';
const FOLD_PARKED_LABEL = 'Fold waiting & on hold inside projects';
const FOLD_PAUSED_NOTE = 'Paused while searching or filtering by stage';
const CLEAR_STAGES_LABEL = 'Clear stages';
const LOADING_STAGES_LABEL = 'Loading stages…';
const STAGE_FILTER_LOAD_ERROR = 'Stage filters could not be loaded.';

/** Three-bar filter glyph that flips when the popover is open. */
function FilterBarsIcon() {
  return (
    <svg
      className="sf-filter-icon"
      aria-hidden="true"
      width="14"
      height="14"
      viewBox="0 0 16 16"
      fill="none"
      stroke="currentColor"
      strokeWidth="1.75"
      strokeLinecap="round"
    >
      <path d="M2 4.2h12" />
      <path d="M4.2 8h7.6" />
      <path d="M6.4 11.8h3.2" />
    </svg>
  );
}

/** Props for the floating Stages and folding popover anchored to the sidebar filter icon. */
export interface StagesAndFoldingPopoverProps {
  /** Controlled open state owned by the chat list hook so stage catalog loads lazily. */
  open: boolean;
  /** Updates the open state of the popover. */
  onOpenChange: (open: boolean) => void;
  /** Work-stage catalog query and status. */
  catalog: ReturnType<typeof useWorkStages>;
  /** Selected work-stage IDs (including UNSTAGED_STAGE_TOKEN when active). */
  selectedStages: readonly string[];
  /** Applies an updated stage filter selection. */
  onChangeStages: (stages: string[]) => void;
  /** Whether waiting and on-hold chats fold inside projects when idle. */
  foldParked: boolean;
  /** Updates the persisted folding preference. */
  onFoldParkedChange: (fold: boolean) => void;
  /** Current search box text used to indicate when folding is temporarily paused. */
  search: string;
}

/** Anchored popover combining searchable work-stage multi-select and parked folding controls. */
export function StagesAndFoldingPopover({
  open,
  onOpenChange,
  catalog,
  selectedStages,
  onChangeStages,
  foldParked,
  onFoldParkedChange,
  search,
}: StagesAndFoldingPopoverProps) {
  const [query, setQuery] = useState('');
  const triggerRef = useRef<HTMLButtonElement>(null);
  const popoverRef = useRef<HTMLDivElement>(null);
  const searchRef = useRef<HTMLInputElement>(null);
  const panelId = useId();
  const activeCount = selectedStages.length;
  const activeSuffix = activeCount > 0 ? ` (${activeCount} active)` : '';
  const foldingPaused = Boolean(search.trim()) || activeCount > 0;

  const focusSearchIfEligible = useCallback(() => {
    const input = searchRef.current;
    if (!input) return;
    // Focus stage search unless the user already moved focus to a control inside the popover.
    if (popoverRef.current?.contains(document.activeElement)) return;
    input.focus({ preventScroll: true });
  }, []);

  function changeOpen(next: boolean, restoreFocus = false) {
    onOpenChange(next);
    if (next) {
      setQuery('');
    } else if (restoreFocus) {
      triggerRef.current?.focus();
    }
  }

  usePopconfirmEscape(open, () => changeOpen(false, true));

  const popoverContent = open ? (
    <div
      ref={popoverRef}
      className="sf-stages-popover"
      role="dialog"
      aria-label={POPOVER_DIALOG_LABEL}
      id={panelId}
    >
      <ChunkErrorBoundary errorTitle={STAGE_FILTER_LOAD_ERROR}>
        <Suspense
          fallback={
            <div className="sf-stage-feedback" role="status">
              {LOADING_STAGES_LABEL}
            </div>
          }
        >
          <LazyStageFilterBody
            catalog={catalog}
            selected={selectedStages}
            onChange={onChangeStages}
            query={query}
            onQueryChange={setQuery}
            searchRef={searchRef}
            onMount={focusSearchIfEligible}
          />
        </Suspense>
      </ChunkErrorBoundary>
      <div className="sf-stage-divider" aria-hidden="true" />
      <div className="sf-stages-popover-fold">
        <label className="sf-stages-fold-option">
          <input
            type="checkbox"
            checked={foldParked}
            onChange={(event) => onFoldParkedChange(event.target.checked)}
          />
          <span>{FOLD_PARKED_LABEL}</span>
        </label>
        {foldingPaused && <p className="sf-stages-popover-note">{FOLD_PAUSED_NOTE}</p>}
      </div>
      {activeCount > 0 && (
        <div className="sf-stages-popover-footer">
          <span>{`${activeCount} selected`}</span>
          <Button size="small" type="text" onClick={() => onChangeStages([])}>
            {CLEAR_STAGES_LABEL}
          </Button>
        </div>
      )}
    </div>
  ) : null;

  return (
    <span className="sf-filter-btn-wrap">
      <Popover
        fresh
        trigger="click"
        placement="bottomRight"
        align={{ overflow: { adjustX: true, shiftX: true, adjustY: true } }}
        arrow={false}
        open={open}
        onOpenChange={(next) => changeOpen(next, false)}
        afterOpenChange={(next) => {
          if (next) focusSearchIfEligible();
        }}
        destroyOnHidden
        classNames={{
          root: 'sf-stages-popover-root',
          container: 'sf-stages-popover-container',
        }}
        content={popoverContent}
      >
        <IconButton
          ref={triggerRef}
          aria-haspopup="dialog"
          aria-expanded={open}
          aria-controls={open ? panelId : undefined}
          label={FILTERS_LABEL + activeSuffix}
          title={(open ? HIDE_FILTERS_TITLE : SHOW_FILTERS_TITLE) + activeSuffix}
          className="sf-filter-toggle"
          data-filtered={activeCount > 0 ? 'true' : undefined}
          icon={<FilterBarsIcon />}
          // AntD Popover skips click binding while content is omitted in the closed state.
          onClick={() => {
            if (!open) changeOpen(true);
          }}
        />
      </Popover>
      {activeCount > 0 && (
        <span className="sf-filter-badge" aria-hidden="true">
          {activeCount}
        </span>
      )}
    </span>
  );
}
