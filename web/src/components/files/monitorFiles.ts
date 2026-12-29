import { CancelledError, type FetchStatus, useQuery, useQueryClient } from '@tanstack/react-query';
import { useEffect, useRef } from 'react';
import { fetchFileDecorations } from '../../api/client';
import {
  type FileBrowserEntry,
  type FileDecoration,
  type WorkspaceTarget,
  workspaceTargetKey,
} from '../../api/types';
import { useWorkspaceVisible, workspaceVisible } from '../../state/workspaceVisibility';

/** Server maximum admitted paths in a decoration request. */
const batchSize = 512;

/** Coalesces hints to one trailing read when the current request settles. */
export function useMonitorRead(key: string, tick: number, status: FetchStatus, read: () => void) {
  const visible = useWorkspaceVisible();
  const seen = useRef({ key, tick: 0 });
  useEffect(() => {
    if (seen.current.key !== key) seen.current = { key, tick: 0 };
    if (!visible || !workspaceVisible() || status !== 'idle' || !tick || tick === seen.current.tick)
      return;
    seen.current.tick = tick;
    read();
  }, [key, tick, visible, status, read]);
}

/** Associates admitted membership with the trigger that produced it. */
export interface Membership<T> {
  /** Directory listing or ranked matches. */
  data: T;
  /** Whether this snapshot arrived in response to a monitoring hint. */
  automatic: boolean;
  /** Last reconciled membership hint for this query. */
  tick: number;
}

/** Refreshes the visible membership in place, preserving the trigger for newly admitted paths. */
export function useMembership<T>(
  key: readonly string[],
  enabled: boolean,
  tick: number,
  read: (signal: AbortSignal) => Promise<T>,
) {
  const visible = useWorkspaceVisible();
  const client = useQueryClient();
  const pending = useRef<number>(undefined);
  const query = useQuery({
    queryKey: key,
    enabled: visible && enabled,
    staleTime: Infinity,
    retry: false,
    queryFn: async ({ signal }): Promise<Membership<T>> => {
      const current = pending.current;
      pending.current = undefined;
      const previous = client.getQueryData<Membership<T>>(key);
      return {
        data: await read(signal),
        automatic: current !== undefined,
        tick: current ?? previous?.tick ?? 0,
      };
    },
  });
  useMonitorRead(JSON.stringify(key), tick, query.fetchStatus, () => {
    pending.current = tick;
    void query.refetch({ cancelRefetch: false });
  });
  return { ...query, data: query.data?.data, snapshot: query.data };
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
  const dirty = (membership?.tick ?? 0) + gitTick;
  const readDirty = useRef<{ owner: string; tick: number }>(undefined);
  const { data, fetchStatus, refetch } = useQuery({
    queryKey: key,
    enabled: visible && git && paths.length > 0,
    staleTime: Infinity,
    retry: false,
    queryFn: async ({ signal }) => {
      // A new batch created by a monitor-driven membership read uses the same scheduling policy.
      const state = client.getQueryState(key);
      const cold = !state?.data && !state?.error;
      const background = automatic.current || (cold && !!membership?.automatic);
      automatic.current = false;
      if (background) readDirty.current = { owner, tick: dirty };
      const decorations = new Map<string, FileDecoration>();
      for (let i = 0; i < paths.length; i += batchSize) {
        if (i > 0 && !workspaceVisible()) throw new CancelledError({ revert: true });
        const result = await fetchFileDecorations(
          target,
          paths.slice(i, i + batchSize),
          background,
          signal,
        );
        if (result.error) throw new Error(result.error);
        for (const [path, status] of Object.entries(result.entries ?? {}))
          decorations.set(path, status);
      }
      return decorations;
    },
  });
  useMonitorRead(owner, git && paths.length ? dirty : 0, fetchStatus, () => {
    if (readDirty.current?.owner === owner && readDirty.current.tick === dirty) return;
    automatic.current = true;
    void refetch({ cancelRefetch: false });
  });
  return git ? data : undefined;
}
