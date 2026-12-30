import { useInfiniteQuery } from '@tanstack/react-query';
import { useEffect, useState } from 'react';
import { fetchSteering } from '../api/client';
import { projectSteeringRows } from './outgoingProjection';
import type { TaskState } from './taskHistory';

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
  useEffect(() => {
    if (loaded && loaded < depth && hasNextPage && !isFetching && !isError && live)
      void fetchNextPage();
  }, [depth, fetchNextPage, hasNextPage, isError, isFetching, live, loaded]);
  const items = state
    ? projectSteeringRows(state, pages.data?.pages.flatMap((page) => page.items) ?? [])
    : [];
  const hasMore = loaded ? hasNextPage : controls?.has_more_steering;
  return {
    items,
    error: pages.error,
    loading: isFetching,
    more:
      live && hasMore
        ? () => {
            if (isFetching) return;
            if (pages.isError) {
              if (loaded) void pages.fetchNextPage();
              else void pages.refetch();
            } else setRequest({ task: id, depth: loaded + 1 });
          }
        : undefined,
  };
}
