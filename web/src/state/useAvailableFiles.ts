import { useEffect, useMemo, useRef, useState } from 'react';
import { fetchAvailableFiles } from '../api/client';
import type { TranscriptEntry, TranscriptFileLink } from '../api/types';

// Keep repeated query parameters below common request-line limits.
const BATCH_SIZE = 128;

export function useAvailableFiles(
  links: TranscriptFileLink[] | undefined,
  onMissing?: (signal: AbortSignal) => Promise<void>,
) {
  const [available, setAvailable] = useState(new Set<string>());
  const checks = useRef(new Map<string, { count: number; request: AbortController }>());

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
    // A later reference can report a file created since the original prompt.
    const fresh = [...counts.keys()].filter(
      (token) => active.get(token)?.count !== counts.get(token),
    );
    for (let i = 0; i < fresh.length; i += BATCH_SIZE) {
      const batch = fresh.slice(i, i + BATCH_SIZE);
      const request = new AbortController();
      for (const token of batch) active.set(token, { count: counts.get(token) ?? 0, request });
      fetchAvailableFiles(batch, request.signal)
        .then((found) => {
          const current = batch.filter((token) => active.get(token)?.request === request);
          if (!current.length) return;
          const confirmed = new Set(found);
          setAvailable((previous) => {
            const next = new Set(previous);
            for (const token of current) {
              if (confirmed.has(token)) next.add(token);
              else next.delete(token);
            }
            return next;
          });
          if (current.some((token) => !confirmed.has(token))) return onMissing?.(request.signal);
        })
        .catch(() => {
          for (const token of batch) {
            if (active.get(token)?.request === request) active.delete(token);
          }
        });
    }
  }, [links, onMissing]);
  return available;
}

export function useLinkedEntries(entries: TranscriptEntry[]) {
  const links = useMemo(
    () =>
      entries.flatMap((entry) => [
        ...(entry.file_links ?? []),
        ...(entry.tool_args?.flatMap((arg) => arg.file_links ?? []) ?? []),
      ]),
    [entries],
  );
  const available = useAvailableFiles(links);
  return useMemo(() => {
    const confirmed = (link: TranscriptFileLink) => available.has(link.token);
    return entries.map((entry) => {
      if (!entry.file_links && !entry.tool_args) return entry;
      return {
        ...entry,
        file_links: entry.file_links?.filter(confirmed),
        tool_args: entry.tool_args?.map((arg) => ({
          ...arg,
          file_links: arg.file_links?.filter(confirmed),
        })),
      };
    });
  }, [entries, available]);
}
