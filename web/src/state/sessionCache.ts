import type {
  SessionDetailCache as SessionDetailCacheFields,
  SessionDetailResponse,
  TranscriptEntry,
  WebSessionSummary,
} from '../api/types';
import { type HistoryWindow, mergeHistoryWindow, readHistoryWindow } from './historyPosition';
import { hasPendingNested } from './nestedTools';
import { nextReadSequence } from './readSequence';

// The session cache retains authoritative history coordinates alongside its loaded rows.
export type SessionDetailCache = SessionDetailCacheFields & {
  /** Absolute position of the loaded history, independent of transcript watermarks. */
  historyWindow: HistoryWindow;
};

// Keep the window in chronological wire order, with entries owned by their history rows.
export function createSessionDetailCache(
  response: SessionDetailResponse,
  seq = 0,
): SessionDetailCache {
  const { count_before, count_within, count_after, history_indices, ...fields } = response;
  const transcriptCursor = response.session.transcript_cursor ?? 0;
  return {
    ...fields,
    historyWindow: readHistoryWindow(
      { count_before, count_within, count_after, history_indices },
      fields.history,
      seq,
    ),
    cursor: response.cursor ?? 0,
    session: { ...response.session, transcript_cursor: transcriptCursor },
    subagent_roles: { ...response.subagent_roles },
    windowGen: 0,
    placementResetGen: 0,
    toolRevisions: {},
    reconciledCursor: transcriptCursor,
    metadataSeq: seq,
    validatedRanges: [],
  };
}

// Cursor and slot identify one entry independently of its placement in a response.
export function sessionEntryKey(row: { cursor: number; slot: number }) {
  return `${row.cursor}:${row.slot}`;
}

// Apply just the summary fields from an authoritative sample.
export function overlaySession(
  cache: SessionDetailCache,
  summary: WebSessionSummary,
  taskCursor: number,
  sequence: number,
): SessionDetailCache {
  const transcript = summary.transcript_cursor ?? 0;
  const currentTranscript = cache.session.transcript_cursor ?? 0;
  const currentCursor = cache.cursor ?? 0;
  if (
    transcript < currentTranscript ||
    (transcript === currentTranscript &&
      (taskCursor < currentCursor ||
        (taskCursor === currentCursor && sequence <= cache.metadataSeq)))
  )
    return cache;
  const subset: WebSessionSummary = {
    id: summary.id,
    memory_ref: summary.memory_ref,
    local_id: summary.local_id,
    agent: summary.agent,
    status: summary.status,
    orchestrator_id: summary.orchestrator_id,
    root_orchestrator_id: summary.root_orchestrator_id,
    parent_session_id: summary.parent_session_id,
    initiator: summary.initiator,
    description: summary.description,
    cwd: summary.cwd,
    physical_cwd: summary.physical_cwd,
    transcript_cursor: transcript,
    waiting: summary.waiting,
    outcome: summary.outcome,
    stopped_by: summary.stopped_by,
    created_at: summary.created_at,
    updated_at: summary.updated_at,
    last_turn_at: summary.last_turn_at,
    last_activity_at: summary.last_activity_at,
    latest_activity_at: summary.latest_activity_at,
    has_write_fault: summary.has_write_fault,
    write_fault: summary.write_fault,
    failure: summary.failure,
    context_usage: summary.context_usage,
    usage: summary.usage,
  };
  return {
    ...cache,
    session: { ...cache.session, ...subset },
    cursor: Math.max(currentCursor, taskCursor),
    metadataSeq: sequence,
  };
}

// A fresh page supplies detail-only fields without resurrecting an overtaken summary.
export function applySessionDetail(
  cache: SessionDetailCache,
  page: SessionDetailResponse,
  seq: number,
): SessionDetailCache {
  const metadata = overlaySession(cache, page.session, page.cursor, seq);
  if (metadata === cache) return cache;
  const {
    backend,
    driver,
    model,
    thinking,
    last_event_seq,
    has_runtime,
    response,
    turn_started_at,
  } = page.session;
  return {
    ...metadata,
    last_event_seq: page.last_event_seq,
    active_turn: page.active_turn,
    project_key: page.project_key,
    subagent_roles: page.subagent_roles,
    session: {
      ...metadata.session,
      backend,
      driver,
      model,
      thinking,
      last_event_seq,
      has_runtime,
      response,
      turn_started_at,
    },
  };
}

// Splice the measured prefix only where the bounded page is authoritative.
export function revalidateSessionRange(
  cache: SessionDetailCache,
  page: SessionDetailResponse,
  end: number,
  seq: number,
): SessionDetailCache {
  const first = cache.history[0]?.cursor ?? end;
  const start = Math.max(first, page.has_before ? (page.history[0]?.cursor ?? end) : first);
  const history = [
    ...cache.history.filter((row) => row.cursor < start),
    ...page.history.filter((row) => row.cursor >= start && row.cursor <= end),
    ...cache.history.filter((row) => row.cursor > end),
  ];
  return {
    ...applySessionDetail(cache, page, seq),
    history,
    historyWindow: mergeHistoryWindow(
      cache.historyWindow,
      readHistoryWindow(page, page.history, seq),
      history,
    ),
    validatedRanges: [...cache.validatedRanges, { first: start, last: end }],
  };
}

// Reconcile a bounded live tail without discarding the user's position in a disjoint burst.
export function reconcileSessionTail(
  cache: SessionDetailCache,
  page: SessionDetailResponse,
  seq: number,
  following: boolean,
): SessionDetailCache {
  if (page.session.transcript_cursor < cache.reconciledCursor) return cache;
  const metadata = applySessionDetail(cache, page, seq);
  const first = page.history[0]?.cursor;
  const loadedFirst = cache.history[0]?.cursor;
  const last = cache.history.at(-1)?.cursor;
  const observed = readHistoryWindow(page, page.history, seq);
  const disjoint = last !== undefined && (first === undefined || first > last);
  if ((disjoint || cache.has_after) && !following) {
    const toolRevisions = { ...cache.toolRevisions };
    const revision = nextReadSequence();
    for (const row of cache.history) {
      const entry = row.entry;
      if (
        entry?.kind !== 'tool' ||
        entry.hidden ||
        ((entry.completed_at || entry.tool_state !== 'pending') &&
          !hasPendingNested(entry.nested_tools))
      )
        continue;
      toolRevisions[sessionEntryKey(row)] = { revision, stale: true };
    }
    return {
      ...metadata,
      historyWindow: mergeHistoryWindow(cache.historyWindow, observed, cache.history),
      has_after: page.history.some((row) => row.cursor > (last ?? 0)),
      windowGen: cache.windowGen + 1,
      toolRevisions,
      dirtyBeforeCursor: last === undefined ? undefined : last + 1,
      validatedRanges: [],
    };
  }
  const prefix =
    page.has_before &&
    first !== undefined &&
    last !== undefined &&
    first <= last &&
    loadedFirst !== undefined &&
    first > loadedFirst
      ? cache.history.filter((row) => row.cursor < first)
      : [];
  const history = [...prefix, ...page.history];
  return {
    ...metadata,
    history,
    windowGen: cache.windowGen + Number(disjoint),
    placementResetGen: cache.placementResetGen + Number(disjoint && following),
    historyWindow: prefix.length
      ? mergeHistoryWindow(cache.historyWindow, observed, history, 'right')
      : observed,
    has_before: prefix.length ? cache.has_before : page.has_before,
    has_after: false,
    active_turn: page.active_turn,
    reconciledCursor: page.session.transcript_cursor,
    dirtyBeforeCursor: prefix.length ? first : undefined,
    validatedRanges: [],
  };
}

// Adapt the bounded REST window to the existing transcript renderer.
export function visibleTranscriptEntries(cache: SessionDetailCache | undefined): TranscriptEntry[] {
  return (
    cache?.history.flatMap(({ entry, cursor, slot }) =>
      entry && !entry.hidden ? [{ ...entry, index: cursor, slot }] : [],
    ) ?? []
  );
}
