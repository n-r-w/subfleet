import { useInfiniteQuery } from '@tanstack/react-query';
import { Button } from 'antd';
import { type ReactNode, useState } from 'react';
import { fetchTasks } from '../../api/client';
import type { BoardCell, TaskCard, WorkStageCategory } from '../../api/types';
import { ReadIssue } from '../ui/ReadIssue';
import { WorkStageIcon } from './WorkStageIcon';
import type { workStageCategories } from './workStageMeta';

/** Fixed board columns, independent of how many stages the catalog contains. */
export const UNSTAGED = 'unstaged';
export const unstagedColumn = { id: UNSTAGED, label: 'Unstaged' } as const;
export type ColumnKey = WorkStageCategory | typeof UNSTAGED;
export type Column = (typeof workStageCategories)[number] | typeof unstagedColumn;

/** Paging uses raw server rows rather than the number of unique rendered cards. */
const COLUMN_PAGE_SIZE = 50;
const STAGE_SORT = 'stage';
const RETRY = 'Retry';
const LOADING = 'Loading…';

/** Labels a continuation with the number of cards still available. */
export function formatMoreCards(count: number) {
  return `+${count} more`;
}

/** Category markers align with card columns in either board mode. */
export function ColumnHeading({
  column,
  count,
}: {
  /** Board column represented by this heading. */
  column: Column;
  /** Number of cards in this column within the current scope. */
  count: number;
}) {
  return (
    <div className="sf-board-column-heading">
      <WorkStageIcon category={column.id === UNSTAGED ? undefined : column.id} />
      <span>{column.label}</span>
      <span className="sf-board-count">{count}</span>
    </div>
  );
}

/** Adds subsequent pages to the server's initial focused cell, preserving its sort order. */
export function FocusedCards({
  cell,
  project,
  column,
  q,
  tokens,
  groups,
  groupsKey,
  ready,
  renderCard,
}: {
  /** Initial bounded cell, including the authoritative total. */
  cell: BoardCell;
  /** Project scope. */
  project: string;
  /** Category column identity. */
  column: ColumnKey;
  /** Debounced board search. */
  q: string;
  /** Canonical stage filter, sorted by ID; never sent empty. */
  tokens: string[];
  /** Active global project-group tokens propagated to continuation reads. */
  groups: readonly string[];
  /** Canonical serialized group scope key for query partitioning. */
  groupsKey: string;
  /** Catalog membership has been successfully loaded. */
  ready: boolean;
  /** Renders each unique task using the board's common card actions. */
  renderCard: (task: TaskCard) => ReactNode;
}) {
  const [started, setStarted] = useState(false);
  const initialOffset = cell.tasks.length;
  const available = ready && tokens.length > 0 && cell.has_more;
  const pages = useInfiniteQuery({
    queryKey: ['board', 'column', project, column, q, tokens, initialOffset, groupsKey],
    enabled: available && started,
    initialPageParam: initialOffset,
    queryFn: ({ pageParam, signal }) =>
      fetchTasks(
        {
          project,
          group: groups.length > 0 ? [...groups] : undefined,
          q,
          task_sort: STAGE_SORT,
          offset: pageParam,
          limit: COLUMN_PAGE_SIZE,
          stage: tokens,
        },
        signal,
      ),
    getNextPageParam: (last, _all, offset) =>
      last.has_more && last.tasks.length > 0 ? offset + last.tasks.length : undefined,
  });
  const cards = new Map(cell.tasks.map((task) => [task.id, task]));
  if (started && available) {
    for (const page of pages.data?.pages ?? []) {
      for (const { task } of page.tasks) {
        if (!cards.has(task.id)) cards.set(task.id, task);
      }
    }
  }
  const remaining = Math.max(0, cell.total - cards.size);

  return (
    <>
      {Array.from(cards.values(), renderCard)}
      {pages.isRefetchError && <ReadIssue query={pages} />}
      {pages.error && !pages.isRefetchError && (
        <div role="alert" className="sf-board-page-error">
          {pages.error.message}
        </div>
      )}
      {cell.has_more && !pages.isRefetchError && (!started || !pages.data || pages.hasNextPage) && (
        <Button
          type="text"
          size="small"
          disabled={!available || pages.isFetching}
          onClick={() => {
            if (!started) setStarted(true);
            else if (pages.data && pages.hasNextPage) void pages.fetchNextPage();
            else void pages.refetch();
          }}
        >
          {started && pages.isFetching ? LOADING : pages.error ? RETRY : formatMoreCards(remaining)}
        </Button>
      )}
    </>
  );
}
