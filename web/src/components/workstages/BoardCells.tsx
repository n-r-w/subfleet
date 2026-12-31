import { useInfiniteQuery } from '@tanstack/react-query';
import { type ReactNode, useState } from 'react';
import { fetchTasks } from '../../api/client';
import type { BoardCell, TaskCard, WorkStageCategory } from '../../api/types';
import { useManualContinuation } from '../../state/readFeedback';
import { LoadMoreButton } from '../ui/LoadMoreButton';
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
const LOAD_MORE = 'Load more';
const COLUMN_CONTINUATION = 'column';

/** Labels a continuation with the number of cards still available. */
export function formatMoreCards(count: number) {
  return count > 0 ? `+${count} more` : LOAD_MORE;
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
  overviewUpdatedAt,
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
  /** Timestamp of the latest board overview response for recency comparison. */
  overviewUpdatedAt: number;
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
  const hasMoreTail = cell.has_more && (!started || !pages.data || pages.hasNextPage);
  // FocusedCards is keyed by its parent on scope changes, so a constant local scope suffices.
  const continuation = useManualContinuation(COLUMN_CONTINUATION, Boolean(hasMoreTail));
  // Prefer the fresher total between the overview cell and settled column continuation pages.
  const latestMatching = pages.data?.pages.at(-1)?.matching;
  const total =
    started && available && latestMatching !== undefined && pages.dataUpdatedAt > overviewUpdatedAt
      ? latestMatching
      : cell.total;
  const remaining = Math.max(0, total - cards.size);
  // Gate cached tail errors by `started` so a remounted column never offers Retry for hidden pages.
  const tailRefetchError = started && pages.isRefetchError;
  const continuationError = started
    ? (continuation.failed?.error ?? (!pages.data && !pages.isRefetchError ? pages.error : null))
    : null;
  // Show a spinner only for user-initiated column paging, not unrelated background refreshes.
  const loadingMore =
    started &&
    ((pages.isFetchingNextPage && continuation.active === COLUMN_CONTINUATION) ||
      (!pages.data && pages.isFetching));

  return (
    <>
      {Array.from(cards.values(), renderCard)}
      {tailRefetchError && <ReadIssue query={pages} />}
      {hasMoreTail && !tailRefetchError && (
        <div className="sf-board-column-continuation">
          <LoadMoreButton
            type="text"
            block
            error={continuationError}
            remaining={remaining}
            loading={loadingMore}
            disabled={!available || pages.isFetching}
            onLoad={() => {
              if (!available || pages.isFetching) return;
              if (!started) setStarted(true);
              else if (pages.data && pages.hasNextPage)
                void continuation.run(COLUMN_CONTINUATION, () =>
                  pages.fetchNextPage({ cancelRefetch: false }),
                );
              else
                void continuation.run(COLUMN_CONTINUATION, () =>
                  pages.refetch({ cancelRefetch: false }),
                );
            }}
          >
            {formatMoreCards(remaining)}
          </LoadMoreButton>
        </div>
      )}
    </>
  );
}
