import { useContext, useEffect, useRef, useState } from 'react';
import { fetchAvailableFiles } from '../api/client';
import type { TranscriptFileLink } from '../api/types';
import { FileGrantEpoch } from './fileGrantEpoch';
import { useWorkspaceVisible, workspaceVisible } from './workspaceVisibility';

// Keep repeated query parameters below common request-line limits.
const BATCH_SIZE = 128;

// Checks mounted grants in bounded batches and reports missing tokens once per pass.
export function useAvailableFiles(
  links: TranscriptFileLink[] | undefined,
  onMissing?: (signal: AbortSignal, missing: ReadonlySet<string>) => Promise<void>,
) {
  const [available, setAvailable] = useState(new Set<string>());
  const epoch = useContext(FileGrantEpoch);
  const visible = useWorkspaceVisible();
  const checks = useRef(
    new Map<string, { count: number; request: AbortController; epoch: number }>(),
  );

  useEffect(() => {
    const active = checks.current;
    return () => {
      for (const check of active.values()) check.request.abort();
      active.clear();
    };
  }, []);

  useEffect(() => {
    const active = checks.current;
    const counts = new Map<string, number>();
    for (const { token } of links ?? []) counts.set(token, (counts.get(token) ?? 0) + 1);
    const removed = [...active.keys()].filter((token) => !counts.has(token));
    if (removed.length) {
      for (const token of removed) active.delete(token);
      setAvailable((previous) => {
        const next = new Set(previous);
        for (const token of removed) next.delete(token);
        return next;
      });
    }
    // Keep removals immediate, but leave new counts and epochs unchecked until reveal.
    if (!visible || !workspaceVisible()) return;
    // A later reference can report a file created since the original prompt.
    const fresh = [...counts.keys()].filter(
      (token) =>
        active.get(token)?.count !== counts.get(token) || active.get(token)?.epoch !== epoch,
    );
    if (!fresh.length) return;
    const request = new AbortController();
    const batches = [];
    for (let i = 0; i < fresh.length; i += BATCH_SIZE) {
      const batch = fresh.slice(i, i + BATCH_SIZE);
      for (const token of batch)
        active.set(token, { count: counts.get(token) ?? 0, request, epoch });
      batches.push(
        fetchAvailableFiles(batch, request.signal)
          .then(({ available: found, expired }) => {
            const current = batch.filter((token) => active.get(token)?.request === request);
            if (!current.length) return [];
            const confirmed = new Set(found);
            setAvailable((previous) => {
              const next = new Set(previous);
              for (const token of current) {
                if (confirmed.has(token)) next.add(token);
                else next.delete(token);
              }
              return next;
            });
            const expiredSet = new Set(expired);
            return current.filter((token) => expiredSet.has(token));
          })
          .catch(() => {
            for (const token of batch) {
              if (active.get(token)?.request === request) active.delete(token);
            }
            return [];
          }),
      );
    }
    // A row renews at most once per epoch, so no individual batch can spend that retry.
    void Promise.all(batches)
      .then((missing) => {
        const current = new Set(
          missing.flat().filter((token) => active.get(token)?.request === request),
        );
        if (!workspaceVisible()) {
          // A check started in a visible tab can finish after it is hidden. Revisit missing grants on reveal.
          for (const token of current) active.delete(token);
          return;
        }
        if (current.size && !request.signal.aborted) return onMissing?.(request.signal, current);
      })
      .catch(() => {
        for (const token of fresh) {
          if (active.get(token)?.request === request) active.delete(token);
        }
      });
  }, [epoch, links, onMissing, visible]);
  return available;
}
