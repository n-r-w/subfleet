import type { SessionDetailCache, SessionDetailResponse, TranscriptEntry } from '../api/types';

// Keep the window in chronological wire order, with entries owned by their history rows.
export function createSessionDetailCache(response: SessionDetailResponse): SessionDetailCache {
  return { ...response, subagent_roles: { ...response.subagent_roles } };
}

// Cursor and slot identify one entry independently of its placement in a response.
export function sessionEntryKey(row: { cursor: number; slot: number }) {
  return `${row.cursor}:${row.slot}`;
}

// Refresh grants from a stale response without replacing newer projected content.
export function mergeSessionDetailSnapshot(
  existing: SessionDetailCache | undefined,
  incoming: SessionDetailResponse,
): SessionDetailCache {
  if (
    existing &&
    existing.session.id === incoming.session.id &&
    (incoming.last_event_seq < existing.last_event_seq || incoming.cursor < existing.cursor)
  ) {
    const incomingByKey = new Map(incoming.history.map((row) => [sessionEntryKey(row), row.entry]));
    let changed = false;
    const history = existing.history.map((row) => {
      const current = row.entry;
      const entry = incomingByKey.get(sessionEntryKey(row));
      if (!current || !entry || current.kind !== entry.kind || current.text !== entry.text)
        return row;
      const args = current.tool_args;
      if (
        args?.length !== entry.tool_args?.length ||
        args?.some((arg, i) => {
          const candidate = entry.tool_args?.[i];
          return arg.key !== candidate?.key || arg.value !== candidate.value;
        })
      )
        return row;
      if (
        !current.file_links &&
        !entry.file_links &&
        !args?.some((arg, i) => arg.file_links || entry.tool_args?.[i]?.file_links)
      )
        return row;
      changed = true;
      return {
        ...row,
        entry: {
          ...current,
          file_links: entry.file_links,
          tool_args: args?.map((arg, i) => ({
            ...arg,
            file_links: entry.tool_args?.[i]?.file_links,
          })),
        },
      };
    });
    return changed ? { ...existing, history } : existing;
  }
  return createSessionDetailCache(incoming);
}

// Adapt the bounded REST window to the existing transcript renderer.
export function visibleTranscriptEntries(cache: SessionDetailCache | undefined): TranscriptEntry[] {
  return (
    cache?.history.flatMap(({ entry, cursor, slot }) =>
      entry && !entry.hidden ? [{ ...entry, index: cursor, slot }] : [],
    ) ?? []
  );
}
