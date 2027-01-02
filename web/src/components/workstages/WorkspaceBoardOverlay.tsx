import { SearchOutlined, SlidersOutlined } from '@ant-design/icons';
import { Alert, Button, Input, Modal, Spin } from 'antd';
import { type DragEvent, lazy, type ReactNode, Suspense, useEffect, useRef, useState } from 'react';
import type { BoardCell, BoardLane, ProjectSort, TaskCard, WorkStage } from '../../api/types';
import { useManualContinuation } from '../../state/readFeedback';
import {
  formatNoProjectsInScope,
  type ProjectGroupsScope,
  UNGROUPED_PROJECT_GROUP_TOKEN,
} from '../../state/useProjectGroups';
import { useSetTaskWorkStage, useWorkStages } from '../../state/useWorkStages';
import { BoardHeader } from '../shell/BoardHeader';
import { ChunkErrorBoundary, ChunkLoading } from '../ui/ChunkErrorBoundary';
import { Chevron } from '../ui/Disclosure';
import { EntityIcon } from '../ui/EntityIcon';
import { formatContinuationLabel, LoadMoreButton } from '../ui/LoadMoreButton';
import { ReadIssue } from '../ui/ReadIssue';
import { SearchSelect } from '../ui/SearchSelect';
import { IconButton } from '../ui/ViewHeader';
import { BoardCard } from './BoardCard';
import {
  type Column,
  ColumnHeading,
  type ColumnKey,
  FocusedCards,
  formatMoreCards,
  UNSTAGED,
  unstagedColumn,
} from './BoardCells';
import { type DropPoint, DropStagePicker } from './DropStagePicker';
import { ALL_PROJECTS, BOARD_DELAY, useBoardOverview } from './useBoardOverview';
import { UNSTAGED_STAGE_TOKEN, workStageCategories } from './workStageMeta';
import './board.css';

/** Catalog editing adds no code to the initial board load. */
const ManageStagesModal = lazy(() => import('./ManageStagesModal'));

/** Board control labels and empty projections. */
const MANAGE_STAGES = 'Manage stages';
const MANAGE_LOAD_ERROR = 'The stage manager could not be loaded.';
const SEARCH_BOARD = 'Search board';
const PROJECT_SCOPE = 'Project scope';
const SEARCH_PROJECTS = 'Search projects';
const LOAD_PROJECTS = 'Load more projects';
const OVERVIEW_CONTINUATION = 'projects';
const FOCUS_PROJECT = 'Focus project →';
const NO_MATCHES = 'No matching chats';
const HIDDEN_UNSTAGED = 'Only unstaged chats match. Show Unstaged to see them.';
const NO_ACTIVE = 'No active chats';

/** Formats the empty-board heading when assigned projects in scope currently have no active chats. */
function formatNoActiveChatsInScope(scopeLabel: string) {
  return `No active chats in ${scopeLabel}`;
}
const SHOW_ALL_GROUPS = 'Show all groups';
const DRAG_FORMAT = 'text/plain';
const EMPTY_CELL: BoardCell = { has_more: false, tasks: [], total: 0 };
const NO_STAGES: readonly WorkStage[] = [];

/** Props supplied by the workspace shell. */
interface BoardProps {
  /** History while the board covers the workspace. */
  historyButtons?: ReactNode;
  /** Restores the underlying workspace. */
  onClose: () => void;
  /** Dismisses the board and any temporary drawer on card navigation. */
  onSelect: () => void;
  /** Unseen outcomes indexed by task ID. */
  unseen: ReadonlyMap<string, string>;
  /** Project ordering shared with the Chats sidebar. */
  projectSort: ProjectSort;
  /** Active global project-group scope applied to lanes, totals, picker, and continuation reads. */
  projectGroups: ProjectGroupsScope;
}

/** Native drag identity, independent of any pointer hover or temporary picker. */
interface DraggedCard {
  /** Task whose assignment is changing. */
  taskId: string;
  /** Project that owns this drag's eligible targets. */
  project: string;
  /** Source category excluded from horizontal moves. */
  source: ColumnKey;
}

/** Drop awaiting a choice from a category's current catalog. */
interface PendingDrop {
  /** Task awaiting assignment. */
  taskId: string;
  /** Target category, not an already chosen stage. */
  column: Column;
  /** Picker position in viewport coordinates. */
  point: DropPoint;
}

/** Uses the target cell edge when the browser supplies no drop coordinates. */
function dropPoint(event: DragEvent<HTMLElement>): DropPoint {
  if (
    (event.clientX || event.clientY) &&
    Number.isFinite(event.clientX) &&
    Number.isFinite(event.clientY)
  )
    return { x: event.clientX, y: event.clientY };
  const rect = event.currentTarget.getBoundingClientRect();
  return { x: rect.left, y: rect.top };
}

/** Reports whether the loaded group catalog confirms zero assigned projects in the active scope. */
function scopeHasNoProjects(projectGroups: ProjectGroupsScope) {
  const { catalog } = projectGroups;
  if (!projectGroups.active || catalog.isPending || catalog.isError) return false;
  const countById = new Map(catalog.groups.map((group) => [group.id, group.project_count]));
  for (const token of projectGroups.selected) {
    if (token === UNGROUPED_PROJECT_GROUP_TOKEN) {
      if (catalog.ungroupedCount > 0) return false;
      continue;
    }
    const count = countById.get(token);
    if (count === undefined || count > 0) return false;
  }
  return true;
}

/** Mounts an immediately dismissible dialog before the editor chunk resolves. */
function StageManager({
  open,
  onClose,
  afterClose,
}: {
  /** Keeps the modal mounted during its closing animation. */
  open: boolean;
  /** Starts dismissal unless a nested control consumed Escape. */
  onClose: () => void;
  /** Releases the modal and returns focus after its focus trap ends. */
  afterClose: () => void;
}) {
  useEffect(() => {
    if (!open) return;
    function onEscape(event: KeyboardEvent) {
      if (event.key !== 'Escape' || event.defaultPrevented) return;
      event.preventDefault();
      onClose();
    }
    window.addEventListener('keydown', onEscape);
    return () => window.removeEventListener('keydown', onEscape);
  }, [onClose, open]);

  return (
    <Modal
      open={open}
      title={MANAGE_STAGES}
      onCancel={onClose}
      afterClose={afterClose}
      focusable={{ focusTriggerAfterClose: false }}
      footer={null}
      keyboard={false}
      width={620}
    >
      <ChunkErrorBoundary errorTitle={MANAGE_LOAD_ERROR}>
        <Suspense fallback={<ChunkLoading />}>
          <ManageStagesModal />
        </Suspense>
      </ChunkErrorBoundary>
    </Modal>
  );
}

/** Renders the project-by-category board over the mounted workspace. */
export default function WorkspaceBoardOverlay({
  historyButtons,
  onClose,
  onSelect,
  unseen,
  projectSort,
  projectGroups,
}: BoardProps) {
  const {
    overview,
    scopeKey,
    first,
    lanes,
    project,
    focusedProject,
    options,
    q,
    search,
    setSearch,
    setFocus,
    selectProject,
    showUnstaged,
    unstagedCount,
    toggleUnstaged,
  } = useBoardOverview(projectSort, projectGroups);
  const [collapsed, setCollapsed] = useState<ReadonlySet<string>>(() => new Set());
  const [manager, setManager] = useState<'open' | 'closing'>();
  const [dragged, setDragged] = useState<DraggedCard>();
  const [pendingDrop, setPendingDrop] = useState<PendingDrop>();
  const root = useRef<HTMLDivElement>(null);
  const manageButton = useRef<HTMLButtonElement>(null);
  const catalog = useWorkStages(true);
  const mutation = useSetTaskWorkStage();
  const continuation = useManualContinuation(scopeKey, Boolean(overview.hasNextPage));
  const remainingLanes = first
    ? Math.max(0, (overview.data?.pages.at(-1)?.total_lanes ?? first.total_lanes) - lanes.size)
    : 0;
  const columns = showUnstaged ? [unstagedColumn, ...workStageCategories] : workStageCategories;
  const byCategory = new Map(
    workStageCategories.map(({ id }) => [
      id,
      catalog.data?.stages.filter(({ category }) => category === id) ?? NO_STAGES,
    ]),
  );

  function stagesFor(column: Column) {
    return column.id === UNSTAGED ? NO_STAGES : (byCategory.get(column.id) ?? NO_STAGES);
  }

  function targetIsValid(column: Column, projectKey: string) {
    return (
      dragged?.project === projectKey &&
      dragged.source !== column.id &&
      (column.id === UNSTAGED || (catalog.isSuccess && stagesFor(column).length > 0))
    );
  }

  function drop(event: DragEvent<HTMLElement>, column: Column, projectKey: string) {
    if (!dragged || !targetIsValid(column, projectKey)) return;
    event.preventDefault();
    const { taskId } = dragged;
    setDragged(undefined);
    const stages = stagesFor(column);
    if (column.id === UNSTAGED || stages.length === 1) {
      mutation.mutate({ id: taskId, stageId: stages[0]?.id });
    } else {
      setPendingDrop({ taskId, column, point: dropPoint(event) });
    }
  }

  function closeDrop() {
    setPendingDrop(undefined);
    // Outside-click should leave focus with whichever control the operator clicked.
    root.current?.closest<HTMLElement>('.sf-board-frame')?.focus({ preventScroll: true });
  }

  function renderCard(task: TaskCard, column: Column, projectKey: string) {
    return (
      <BoardCard
        key={task.id}
        task={task}
        outcome={unseen.get(task.id)}
        dragging={dragged?.taskId === task.id}
        onSelect={onSelect}
        onDragStart={(event) => {
          if (mutation.isPending || pendingDrop) {
            event.preventDefault();
            return;
          }
          event.dataTransfer.setData(DRAG_FORMAT, task.id);
          event.dataTransfer.effectAllowed = 'move';
          setDragged({ taskId: task.id, project: projectKey, source: column.id });
        }}
        onDragEnd={() => setDragged(undefined)}
      />
    );
  }

  function renderCell(column: Column, lane?: BoardLane) {
    const data = lane?.[column.id] ?? EMPTY_CELL;
    const key = lane?.project.key ?? project ?? '';
    const valid = targetIsValid(column, key);
    const tokens =
      column.id === UNSTAGED
        ? [UNSTAGED_STAGE_TOKEN]
        : stagesFor(column)
            .map(({ id }) => id)
            .sort();
    const cards = (task: TaskCard) => renderCard(task, column, key);
    return (
      <section
        key={column.id}
        aria-label={column.label}
        className="sf-board-cell"
        data-drop-ready={valid || undefined}
        onDragOver={(event) => {
          if (!valid) return;
          event.preventDefault();
          event.dataTransfer.dropEffect = 'move';
        }}
        onDrop={(event) => drop(event, column, key)}
      >
        {project ? (
          <>
            <ColumnHeading column={column} count={lane?.counts[column.id] ?? 0} />
            <div className="sf-board-column-scroll">
              <FocusedCards
                key={JSON.stringify([key, q, tokens, data.tasks.length, projectGroups.scopeKey])}
                cell={data}
                project={key}
                column={column.id}
                q={q}
                tokens={tokens}
                groups={projectGroups.selected}
                groupsKey={projectGroups.scopeKey}
                ready={catalog.isSuccess}
                overviewUpdatedAt={overview.dataUpdatedAt}
                renderCard={cards}
              />
            </div>
          </>
        ) : (
          <>
            {data.tasks.map(cards)}
            {data.has_more && lane && (
              <Button
                type="text"
                size="small"
                className="sf-inline-action"
                onClick={() => setFocus(lane.project)}
              >
                {formatMoreCards(data.total - data.tasks.length)}
              </Button>
            )}
          </>
        )}
      </section>
    );
  }

  function renderLane(lane: BoardLane) {
    const { project: item, counts } = lane;
    const folded = collapsed.has(item.key);
    const visibleTotal = columns.reduce((total, { id }) => total + counts[id], 0);
    return (
      <fieldset key={item.key} className="sf-swimlane" aria-label={item.name}>
        <header className="sf-board-lane-header">
          <button
            type="button"
            className="sf-board-lane-toggle"
            aria-expanded={!folded}
            onClick={() => {
              setCollapsed((previous) => {
                const next = new Set(previous);
                if (next.has(item.key)) next.delete(item.key);
                else next.add(item.key);
                return next;
              });
            }}
          >
            <span className="sf-board-lane-chevron" data-open={!folded}>
              <Chevron />
            </span>
            <EntityIcon kind="project" />
            <span className="sf-board-lane-name" title={item.name}>
              {item.name}
            </span>
            <span className="sf-board-count">{visibleTotal}</span>
          </button>
          <Button
            type="text"
            size="small"
            className="sf-board-focus"
            onClick={() => setFocus(item)}
          >
            {FOCUS_PROJECT}
          </Button>
        </header>
        {!folded && (
          <div className="sf-board-grid">{columns.map((column) => renderCell(column, lane))}</div>
        )}
      </fieldset>
    );
  }

  const hiddenOnly =
    !showUnstaged && unstagedCount > 0 && !workStageCategories.some(({ id }) => first?.counts[id]);
  const scopedEmpty = !project && projectGroups.active && !q && !hiddenOnly && lanes.size === 0;
  const emptyLabel = hiddenOnly
    ? HIDDEN_UNSTAGED
    : q
      ? NO_MATCHES
      : scopedEmpty
        ? scopeHasNoProjects(projectGroups)
          ? formatNoProjectsInScope(projectGroups.scopeLabel)
          : formatNoActiveChatsInScope(projectGroups.scopeLabel)
        : NO_ACTIVE;
  const dropStages = pendingDrop ? stagesFor(pendingDrop.column) : NO_STAGES;

  return (
    <div ref={root} className="sf-board" data-unstaged={showUnstaged}>
      <BoardHeader historyButtons={historyButtons} title={focusedProject?.name} onClose={onClose}>
        <Input
          size="small"
          allowClear
          className="sf-board-search"
          prefix={<SearchOutlined />}
          value={search}
          onChange={(event) => setSearch(event.target.value)}
          aria-label={SEARCH_BOARD}
          placeholder={SEARCH_BOARD}
        />
        <Button
          type="text"
          size="small"
          className="sf-board-unstaged"
          aria-pressed={showUnstaged}
          onClick={toggleUnstaged}
        >
          {unstagedColumn.label}
          {unstagedCount > 0 ? ` ${unstagedCount}` : ''}
        </Button>
        <SearchSelect
          size="small"
          className="sf-board-scope"
          aria-label={PROJECT_SCOPE}
          searchPlaceholder={SEARCH_PROJECTS}
          options={options}
          renderOption={({ value, label }) => {
            const choice = options.find((option) => option.value === value);
            return choice && 'path' in choice ? (
              <div className="sf-project-option" title={choice.path}>
                <span className="sf-project-name">{choice.name}</span>
                <span className="sf-project-path sf-board-scope-path">
                  <bdi dir="ltr">{choice.context}</bdi>
                </span>
              </div>
            ) : (
              label
            );
          }}
          value={project ?? ALL_PROJECTS}
          onChange={selectProject}
        />
        <IconButton
          ref={manageButton}
          label={MANAGE_STAGES}
          icon={<SlidersOutlined />}
          onClick={() => setManager('open')}
        />
      </BoardHeader>
      <ReadIssue query={catalog} />
      {mutation.error && (
        <Alert type="error" title={mutation.error.message} closable onClose={mutation.reset} />
      )}
      {!overview.isFetchNextPageError && <ReadIssue query={overview} />}
      {overview.isPending && (
        <div className="sf-empty-pad">
          <Spin delay={BOARD_DELAY} />
        </div>
      )}
      {first && (
        <div className="sf-board-scroll" data-focused={!!project}>
          {lanes.size === 0 && (
            <div className="sf-board-empty" role="status">
              <span>{emptyLabel}</span>
              {scopedEmpty && (
                <div className="sf-board-empty-actions">
                  <Button size="small" onClick={projectGroups.reset}>
                    {SHOW_ALL_GROUPS}
                  </Button>
                </div>
              )}
            </div>
          )}
          {project ? (
            <div className="sf-board-grid sf-board-kanban">
              {columns.map((column) => renderCell(column, lanes.get(project)))}
            </div>
          ) : lanes.size > 0 ? (
            <>
              <div className="sf-board-grid sf-board-sticky">
                {columns.map((column) => (
                  <ColumnHeading key={column.id} column={column} count={first.counts[column.id]} />
                ))}
              </div>
              {Array.from(lanes.values(), renderLane)}
              {overview.hasNextPage && (
                <div className="sf-board-continuation">
                  <LoadMoreButton
                    type="text"
                    error={continuation.failed?.error}
                    remaining={remainingLanes}
                    loading={
                      overview.isFetchingNextPage && continuation.active === OVERVIEW_CONTINUATION
                    }
                    disabled={overview.isFetching}
                    onLoad={() => {
                      if (!overview.isFetching)
                        void continuation.run(OVERVIEW_CONTINUATION, () =>
                          overview.fetchNextPage({ cancelRefetch: false }),
                        );
                    }}
                  >
                    {formatContinuationLabel(LOAD_PROJECTS, remainingLanes)}
                  </LoadMoreButton>
                </div>
              )}
            </>
          ) : null}
        </div>
      )}
      {pendingDrop && (
        <DropStagePicker
          point={pendingDrop.point}
          stages={dropStages}
          label={pendingDrop.column.label}
          onDismiss={closeDrop}
          onSelect={(stageId) => {
            closeDrop();
            if (catalog.isSuccess && dropStages.some(({ id }) => id === stageId))
              mutation.mutate({ id: pendingDrop.taskId, stageId });
          }}
        />
      )}
      {manager && (
        <StageManager
          open={manager === 'open'}
          onClose={() => setManager('closing')}
          afterClose={() => {
            setManager(undefined);
            manageButton.current?.focus({ preventScroll: true });
          }}
        />
      )}
    </div>
  );
}
