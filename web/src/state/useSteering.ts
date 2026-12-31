import { useInfiniteQuery } from '@tanstack/react-query';
import { useEffect, useState } from 'react';
import { fetchSteering } from '../api/client';
import { projectSteeringRows } from './outgoingProjection';
import { useManualContinuation } from './readFeedback';
import type { TaskState } from './taskHistory';

/** Manual continuation source identifier for Steering paging. */
const STEERING_SOURCE = 'steering';

/** Projects continuation pages, keeping requested depth without displaying pages from another cut. */
export function useSteering(state: TaskState | undefined, live: boolean) {
  const controls = state?.chat?.controls;
  const id = state?.task.id;
  const revision = controls?.steering_revision;
  // A posted row can disappear from the projected list but still delimit the pinned page.
  const boundary = controls?.steering?.at(-1)?.admission_cursor;
  const [request, setRequest] = useState<{ task?: string; depth: number }>({ depth: 0 });
  const depth = request.task === id ? request.depth : 0;
  const pages = useInfiniteQuery({
    queryKey: ['steering', id, revision],
    enabled: !!id && boundary !== undefined && depth > 0 && live && !!controls?.has_more_steering,
    initialPageParam: boundary ?? 0,
    queryFn: async ({ pageParam, signal }) => {
      if (!id) throw new Error('No chat selected.');
      const page = await fetchSteering(id, pageParam, signal);
      if (page.steering_revision !== revision)
        throw new Error('Steering changed. Refresh the chat and try again.');
      return page;
    },
    getNextPageParam: (last) => (last.has_more ? last.items.at(-1)?.admission_cursor : undefined),
    staleTime: Infinity,
    retry: false,
  });
  const loaded = pages.data?.pages.length ?? 0;
  const { fetchNextPage, hasNextPage, isFetching, isError } = pages;
  const hasMore = Boolean(loaded ? hasNextPage : controls?.has_more_steering);
  const scopeKey = `${id ?? ''}:${revision ?? ''}:${live ? 1 : 0}`;
  const manual = useManualContinuation<typeof STEERING_SOURCE>(scopeKey, hasMore);

  useEffect(() => {
    if (loaded && loaded < depth && hasNextPage && !isFetching && !isError && live)
      void fetchNextPage({ cancelRefetch: false });
  }, [depth, fetchNextPage, hasNextPage, isError, isFetching, live, loaded]);

  const items = state
    ? projectSteeringRows(state, pages.data?.pages.flatMap((page) => page.items) ?? [])
    : [];
  // Count raw server rows against the server total so posted items do not undercount loaded pages.
  const loadedCount =
    (controls?.steering?.length ?? 0) +
    (pages.data?.pages.reduce((sum, page) => sum + page.items.length, 0) ?? 0);
  const total = pages.data?.pages.at(-1)?.steering_total ?? controls?.steering_total ?? 0;
  const remaining = Math.max(0, total - loadedCount);

  return {
    items,
    error: manual.failed?.error ?? null,
    loading: isFetching && manual.active === STEERING_SOURCE,
    busy: isFetching,
    remaining,
    more:
      live && hasMore && boundary !== undefined
        ? () => {
            if (isFetching) return;
            if (!isError) setRequest({ task: id, depth: loaded + 1 });
            void manual.run(STEERING_SOURCE, () =>
              loaded
                ? pages.fetchNextPage({ cancelRefetch: false })
                : pages.refetch({ cancelRefetch: false }),
            );
          }
        : undefined,
  };
}
