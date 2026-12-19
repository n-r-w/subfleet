import type { SessionDetailCache, SessionDetailResponse, TranscriptEntry } from '../api/types';

export function createSessionDetailCache(response: SessionDetailResponse): SessionDetailCache {
  const entriesByIndex: Record<number, TranscriptEntry> = {};
  const entryIndices: number[] = [];
  for (const entry of response.entries) {
    if (!(entry.index in entriesByIndex)) {
      entryIndices.push(entry.index);
    }
    entriesByIndex[entry.index] = entry;
  }
  entryIndices.sort((a, b) => a - b);

  return {
    home_path: response.home_path,
    cursor: response.cursor,
    // Resolve response-local positions before sorting or hiding transcript entries.
    history: (response.history ?? []).map(({ entry_index, ...row }) => ({
      ...row,
      entryKey: entry_index === undefined ? undefined : response.entries[entry_index]?.index,
    })),
    project_key: response.project_key,
    session: response.session,
    last_event_seq: response.last_event_seq,
    entriesByIndex,
    entryIndices,
    subagent_roles: { ...response.subagent_roles },
  };
}

export function mergeSessionDetailSnapshot(
  existing: SessionDetailCache | undefined,
  incoming: SessionDetailResponse,
): SessionDetailCache {
  if (
    existing &&
    existing.session.id === incoming.session.id &&
    (incoming.last_event_seq < existing.last_event_seq || incoming.cursor < existing.cursor)
  ) {
    // Refresh grants without replacing newer entry contents.
    let entries: SessionDetailCache['entriesByIndex'] | undefined;
    for (const entry of incoming.entries) {
      const current = existing.entriesByIndex[entry.index];
      if (!current || current.kind !== entry.kind || current.text !== entry.text) continue;
      const args = current.tool_args;
      if (
        args?.length !== entry.tool_args?.length ||
        args?.some((arg, i) => {
          const candidate = entry.tool_args?.[i];
          return arg.key !== candidate?.key || arg.value !== candidate.value;
        })
      )
        continue;
      if (
        !current.file_links &&
        !entry.file_links &&
        !args?.some((arg, i) => arg.file_links || entry.tool_args?.[i]?.file_links)
      )
        continue;
      entries ??= { ...existing.entriesByIndex };
      entries[entry.index] = {
        ...current,
        file_links: entry.file_links,
        tool_args: args?.map((arg, i) => ({
          ...arg,
          file_links: entry.tool_args?.[i]?.file_links,
        })),
      };
    }
    return entries ? { ...existing, entriesByIndex: entries } : existing;
  }
  return createSessionDetailCache(incoming);
}

export function visibleTranscriptEntries(cache: SessionDetailCache | undefined): TranscriptEntry[] {
  if (!cache) {
    return [];
  }
  const visible: TranscriptEntry[] = [];
  for (const idx of cache.entryIndices) {
    const entry = cache.entriesByIndex[idx];
    if (entry && !entry.hidden) {
      visible.push(entry);
    }
  }
  return visible;
}
