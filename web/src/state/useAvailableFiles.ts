import { useCallback, useEffect, useId, useMemo, useRef, useSyncExternalStore } from 'react';
import type { TranscriptFileLink } from '../api/types';
import { useFileAvailabilityStore } from './fileAvailabilityStore';
import { useWorkspaceVisible, workspaceVisible } from './workspaceVisibility';

// Observe the visible source's grants and pass only expired grants to automatic renewal.
export function useAvailableFiles(
  links: TranscriptFileLink[] | undefined,
  onExpired?: (signal: AbortSignal, expired: ReadonlySet<string>) => Promise<void>,
  sourceKey?: string,
) {
  const store = useFileAvailabilityStore();
  const instance = useId();
  const source = sourceKey ?? instance;
  const visible = useWorkspaceVisible();
  const counts = useMemo(() => {
    const result = new Map<string, number>();
    for (const { token } of links ?? []) result.set(token, (result.get(token) ?? 0) + 1);
    return result;
  }, [links]);
  const subscribe = useCallback(
    (listener: () => void) => (counts.size ? store.subscribe(source, counts, listener) : () => {}),
    [store, source, counts],
  );
  const read = useCallback(
    () =>
      [
        store.epoch,
        ...Array.from(counts.keys(), (token) =>
          store.isRetrying(token) ? 'retrying' : store.state(token),
        ),
      ].join(':'),
    [store, counts],
  );
  const snapshot = useSyncExternalStore(subscribe, read);
  const { epoch, available, expired, pending } = useMemo(() => {
    const [epoch, ...states] = snapshot.split(':');
    const available = new Set<string>();
    const expired = new Set<string>();
    let index = 0;
    for (const token of counts.keys()) {
      const state = states[index++];
      if (state === 'available') available.add(token);
      if (state === 'expired') expired.add(token);
    }
    return { epoch, available, expired, pending: states.includes('pending') };
  }, [snapshot, counts]);
  const renewal = useRef<AbortController | null>(null);

  // One renewal lifetime spans grant updates; a changed source or epoch must not patch old data.
  // biome-ignore lint/correctness/useExhaustiveDependencies: These dependencies delimit the lifetime, not the setup logic.
  useEffect(() => {
    const controller = new AbortController();
    renewal.current = controller;
    return () => controller.abort();
  }, [store, source, epoch]);
  useEffect(() => {
    const signal = renewal.current?.signal;
    if (!pending && expired.size && visible && workspaceVisible() && signal && !signal.aborted)
      void onExpired?.(signal, expired).catch(() => {
        // A failed automatic renewal does not block explicit renewal on click.
      });
  }, [expired, onExpired, pending, visible]);
  return available;
}
