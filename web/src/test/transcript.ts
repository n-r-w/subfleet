// transcriptHistory decorates test entries with the REST timeline coordinates and removes view-only fields.
export function transcriptHistory<
  T extends {
    index: number;
    slot?: number;
    kind: string;
    created_at: string;
    turn_number: number;
  },
>(entries: T[]) {
  return entries.map(({ index, slot, ...entry }) => ({
    cursor: index,
    slot: slot ?? 0,
    seq: index,
    prompt_number: entry.turn_number,
    kind: entry.kind,
    created_at: entry.created_at,
    entry,
  }));
}
