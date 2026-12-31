import { CancelledError, type Query, useQuery, useQueryClient } from '@tanstack/react-query';
import { useCallback, useRef, useSyncExternalStore } from 'react';
import { fetchFileDecorations } from '../../api/client';
import {
  type FileBrowserEntry,
  type FileDecoration,
  type WorkspaceTarget,
  workspaceTargetKey,
} from '../../api/types';
import { useMonitorRead } from '../../state/useMonitorRead';
import { useRetainedQueryError } from '../../state/useRetainedQueryError';
import { useWorkspaceVisible, workspaceVisible } from '../../state/workspaceVisibility';

/** Server maximum admitted paths in a decoration request. */
const batchSize = 512;

/** Associates admitted membership with the trigger that produced it. */
export interface Membership<T> {
  /** Directory listing or ranked matches. */
  data: T;
  /** Whether this snapshot arrived in response to a monitoring hint. */
  automatic: boolean;
}

/** Refreshes the visible membership in place, preserving the trigger for newly admitted paths. */
export function useMembership<T>(
  key: readonly string[],
  enabled: boolean,
  tick: number,
  read: (signal: AbortSignal) => Promise<T>,
) {
  const visible = useWorkspaceVisible();
  const pending = useRef(false);
  const query = useQuery({
    queryKey: key,
    enabled: visible && enabled,
    staleTime: Infinity,
    queryFn: async ({ signal }): Promise<Membership<T>> => {
      const automatic = pending.current;
      return { data: await read(signal), automatic };
    },
  });
  const queryId = JSON.stringify(key);
  useMonitorRead(
    queryId,
    tick,
    query.fetchStatus,
    () => {
      pending.current = true;
      void query.refetch({ cancelRefetch: false }).finally(() => {
        pending.current = false;
      });
    },
    enabled,
  );
  const error = useRetainedQueryError(queryId, query);
  return { ...query, error, data: query.data?.data, snapshot: query.data };
}

/** Git facts returned together with any incomplete classification diagnostics. */
interface DecorationBatch {
  /** Successful facts, even if another part of the classification failed. */
  decorations: Map<string, FileDecoration>;
  /** Reasons classification was incomplete. */
  errors: string[];
}

/** Loads Git markers separately from the already admitted file names. */
export function useFileDecorations(
  target: WorkspaceTarget,
  git: boolean,
  entries: FileBrowserEntry[] | undefined,
  membership: Membership<unknown> | undefined,
  gitTick: number,
) {
  const visible = useWorkspaceVisible();
  const paths = entries?.map(({ path }) => path).sort() ?? [];
  const owner = workspaceTargetKey(target);
  const client = useQueryClient();
  const key = ['fileDecorations', owner, paths] as const;
  const automatic = useRef(false);
  const dirty = gitTick;
  const readDirty = useRef<{ owner: string; tick: number }>(undefined);
  const { data, fetchStatus, refetch } = useQuery({
    queryKey: key,
    enabled: visible && git && paths.length > 0,
    staleTime: Infinity,
    queryFn: async ({ signal }): Promise<DecorationBatch> => {
      // A new batch created by a monitor-driven membership read uses the same scheduling policy.
      const state = client.getQueryState(key);
      const cold = !state?.data && !state?.error;
      const background = automatic.current || (cold && !!membership?.automatic);

      if (background) readDirty.current = { owner, tick: dirty };
      const decorations = new Map<string, FileDecoration>();
      const errors = new Set<string>();
      for (let i = 0; i < paths.length; i += batchSize) {
        if (i > 0 && !workspaceVisible()) throw new CancelledError({ revert: true });
        const result = await fetchFileDecorations(
          target,
          paths.slice(i, i + batchSize),
          background,
          signal,
        );
        if (result.error) errors.add(result.error);
        for (const [path, status] of Object.entries(result.entries ?? {}))
          decorations.set(path, status);
      }
      return { decorations, errors: [...errors] };
    },
  });
  useMonitorRead(
    owner,
    paths.length ? dirty : 0,
    fetchStatus,
    () => {
      if (readDirty.current?.owner === owner && readDirty.current.tick === dirty) return;
      automatic.current = true;
      void refetch({ cancelRefetch: false }).finally(() => {
        automatic.current = false;
      });
    },
    git,
  );
  return data?.decorations;
}

/** Reads current diagnostics without replacing usable markers after a transport failure. */
function decorationErrors(query: Query) {
  const { error, data } = query.state;
  return error ? [error.message] : ((data as DecorationBatch | undefined)?.errors ?? []);
}

/** Aggregates only current tree or search batches, with one recovery action for the scope. */
export function useDecorationIssues(target: WorkspaceTarget) {
  const client = useQueryClient();
  const cache = client.getQueryCache();
  const owner = workspaceTargetKey(target);
  const subscribe = useCallback(
    (listener: () => void) =>
      cache.subscribe((event) => {
        // Skip observer lifecycle events fired synchronously during another component's render.
        if (event.query.queryKey[0] !== 'fileDecorations') return;
        if (event.type === 'updated' || event.type === 'removed') listener();
        else if (event.type === 'observerRemoved') queueMicrotask(listener);
      }),
    [cache],
  );
  const scope = { queryKey: ['fileDecorations', owner], type: 'active' as const };
  const messages = useSyncExternalStore(subscribe, () =>
    JSON.stringify([...new Set(cache.findAll(scope).flatMap(decorationErrors))]),
  );
  return {
    messages: JSON.parse(messages) as string[],
    refresh: () => {
      void client.refetchQueries(
        { ...scope, predicate: (query) => decorationErrors(query).length > 0 },
        { cancelRefetch: false },
      );
    },
  };
}
