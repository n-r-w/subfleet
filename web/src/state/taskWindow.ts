import { List } from 'immutable';
import type { Activity, TaskSnapshot } from '../api/types';
import { appendActivity, itemKey, replaceTimeline, type TaskState, taskState } from './taskHistory';

// Native operations whose already-loaded rows can change after their initial observation.
const MUTABLE_OPERATIONS = new Set([
  'workflow_activate',
  'workflow_transition',
  'workflow_exit',
  'subagent_start',
  'subagent_send',
  'subagent_stop',
  'subagent_wait',
]);

// Managed chat statuses that cannot still mutate native tools from the summarized attempt.
const SETTLED_CHAT_STATUSES = new Set(['ready', 'released', 'failed']);

// Find a mutable row which has no settlement in the cut, stream, or authoritative summary.
export function unsettledTaskEdge(state: TaskState) {
  const settled = new Set(state.settledAttempts);
  for (const row of state.timeline)
    if (row.kind === 'turn_finished' && row.chat) settled.add(row.chat.attempt_id);
  const summary = state.chat;
  const attempt = summary?.attempt_id;
  const terminal =
    !!summary && (summary.outcome !== undefined || SETTLED_CHAT_STATUSES.has(summary.status));
  return state.timeline.findLast((row) => {
    if (row.hidden) return false;
    if (row.action) return row.action.returned === undefined;
    const chat = row.chat;
    return (
      !!chat &&
      !settled.has(chat.attempt_id) &&
      // A newer SSE attempt may not yet be represented by the REST summary.
      (attempt === undefined ||
        chat.attempt_id > attempt ||
        (chat.attempt_id === attempt && !terminal)) &&
      (row.kind === 'tool_call' || row.kind === 'tool_result') &&
      (chat.tool_failed ||
        (chat.tool_server === 'subfleet' && MUTABLE_OPERATIONS.has(chat.tool ?? '')))
    );
  })?.cursor;
}

// Merge snapshot metadata without changing the historical cut or transport watermark.
export function overlayTask(state: TaskState, page: TaskSnapshot, seq: number): TaskState {
  if (
    page.cursor < state.snapshotCursor ||
    (page.cursor === state.snapshotCursor && seq < state.metadataSeq)
  )
    return state;
  const { chat, task, sessions, workflows, cursor } = page;
  return { ...state, chat, task, sessions, workflows, snapshotCursor: cursor, metadataSeq: seq };
}

// Browser read coverage extends to the requested upper edge even when a row was retracted there.
export function revalidateTaskWindow(state: TaskState, page: TaskSnapshot, end: number) {
  const { firstCursor, lastCursor } = state.loadedBounds;
  const start = Math.max(
    firstCursor,
    page.has_before ? (page.timeline[0]?.cursor ?? end) : firstCursor,
  );
  const fresh = page.timeline.filter((row) => row.cursor >= start && row.cursor <= end);
  const prefix = state.timeline.filter((row) => row.cursor < start);
  const suffix = state.timeline.filter((row) => row.cursor > end);
  return {
    ...replaceTimeline(state, prefix.concat(fresh, suffix)),
    // The logical window still covers its original cut even if either edge was retracted.
    loadedBounds: { firstCursor, lastCursor },
    dirty: false,
    revalidateEnd: undefined,
  };
}

// Combine separate historical pages without duplicating raw facts.
export function joinTaskPage(state: TaskState, page: TaskSnapshot, older: boolean) {
  const byKey = new Map<string, Activity>();
  for (const row of [...state.timeline, ...page.timeline])
    byKey.set(`${row.cursor}:${itemKey(row)}`, row);
  return replaceTimeline(
    {
      ...state,
      has_before: older ? page.has_before : state.has_before,
      has_after: older ? state.has_after : page.has_after,
    },
    List([...byKey.values()].toSorted((a, b) => a.cursor - b.cursor)),
  );
}

// Install a live snapshot cut and replay only facts overtaking that cut during the read.
export function attachTask(state: TaskState | undefined, page: TaskSnapshot, seq: number) {
  const pending = state?.handoff ?? [];
  const installed = taskState(page, state);
  const cursor = Math.max(page.cursor, state?.transportCursor ?? 0);
  const atCut = {
    ...installed,
    ...(state ? overlayTask(state, page, seq) : { metadataSeq: seq }),
    timeline: installed.timeline,
    history: installed.history,
    has_before: page.has_before,
    has_after: false,
    loadedBounds: installed.loadedBounds,
    windowGen: (state?.windowGen ?? 0) + 1,
    handoff: undefined,
    dirty: false,
    revalidateEnd: undefined,
    transportCursor: page.cursor,
  };
  const replayed = pending.reduce(
    (acc, row) => appendActivity(acc, row) ?? acc,
    atCut as TaskState,
  );
  return { ...replayed, transportCursor: cursor };
}
