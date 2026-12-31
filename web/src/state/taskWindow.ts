import { List } from 'immutable';
import type { Activity, TaskSnapshot } from '../api/types';
import { mergeHistoryWindow, readHistoryWindow } from './historyPosition';
import { hasPendingNested } from './nestedTools';
import { mergeOutgoingChanges, outgoingEvidence, unsettledOutgoing } from './outgoing';
import { nextReadSequence } from './readSequence';
import {
  appendActivity,
  detachedToolInvocation,
  isActivityCorrection,
  itemKey,
  replaceTimeline,
  type TaskState,
  taskState,
} from './taskHistory';

/** Records which corrections the replacement already accounts for, even when detached. */
export function skippedCutCorrections(page: TaskSnapshot) {
  const present = new Set((page.chat?.controls?.steering ?? []).map((item) => item.operation_id));
  for (const { outgoing } of page.timeline) {
    if (outgoing?.origin === 'steer') present.add(outgoing.operation_id);
  }
  return present;
}

/** Keeps the loaded passage while moving the subscription to a new authoritative cut. */
export function retainTaskCut(
  state: TaskState,
  page: TaskSnapshot,
  seq: number,
  grantEpoch: number,
  rejected: boolean,
) {
  const { lastCursor } = state.loadedBounds;
  const { toolRevisions } = state;
  const revision = nextReadSequence();
  // Inspect the old display, not metadata which can already describe a terminal attempt.
  const stale = toolRevisions.withMutations((versions) => {
    for (const row of state.history.rows) {
      if (
        ((row.kind !== 'tool_call' || row.completed_at) &&
          !hasPendingNested(row.chat?.nested_tools)) ||
        row.workflow_call ||
        row.subagent ||
        row.action
      )
        continue;
      versions.set(itemKey(row), { revision, stale: true });
    }
  });
  const retained = reconcileRetainedActions(state, page);
  const revalidateEnd = retained.timeline.findLast(
    (row) => unsettledOutgoing(row) || unresolvedVerifiedAction(row),
  )?.cursor;
  const metadata = overlayTask(
    rejected ? { ...retained, snapshotCursor: 0 } : retained,
    page,
    seq,
    grantEpoch,
  );
  return {
    ...overlayTaskPosition(metadata, page, seq),
    skippedCut:
      rejected || page.cursor > state.transportCursor
        ? skippedCutCorrections(page)
        : state.skippedCut,
    toolRevisions: stale,
    has_after: page.timeline.some(
      (row) => !row.hidden && (row.end_cursor ?? row.cursor) > lastCursor,
    ),
    transportCursor: rejected ? page.cursor : Math.max(page.cursor, state.transportCursor),
    windowGen: state.windowGen + 1,
    handoff: undefined,
    dirty: false,
    revalidateEnd,
    revalidatePending: revalidateEnd !== undefined,
  };
}

/** Applies authoritative action projections without replacing the retained passage. */
export function reconcileRetainedActions(
  state: TaskState,
  page: TaskSnapshot,
  returnsOnly = false,
): TaskState {
  // REST projects a verified return onto its invocation, not onto a later result row.
  const actions = new Map(
    page.timeline.flatMap(({ action }) => (action ? [[action.id, action]] : [])),
  );
  const timeline = state.timeline.map((row) => {
    const previous = row.action;
    if (!previous || (previous.returned ?? 0) > page.cursor) return row;
    const action = actions.get(previous.id);
    // An overtaken page can settle pending actions, but cannot overwrite newer action state.
    if (
      !action ||
      (returnsOnly && (previous.returned !== undefined || action.returned === undefined))
    )
      return row;
    return { ...row, action };
  });
  const retained = timeline.equals(state.timeline)
    ? state
    : replaceTimeline(state, timeline, state.loadedBounds);
  const end = state.revalidateEnd;
  if (
    end !== undefined &&
    timeline.some((row) => row.cursor === end && row.action?.returned !== undefined) &&
    !timeline.some((row) => unsettledOutgoing(row) || unresolvedVerifiedAction(row))
  )
    return { ...retained, revalidateEnd: undefined, revalidatePending: undefined };
  return retained;
}

/** A visible verified invocation has no authoritative return yet. */
function unresolvedVerifiedAction(row: Activity) {
  return !row.hidden && !!row.action && row.action.returned === undefined;
}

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
    if (unsettledOutgoing(row)) return true;
    if (row.action) return unresolvedVerifiedAction(row);
    const chat = row.chat;
    return (
      !!chat &&
      !settled.has(chat.attempt_id) &&
      // A newer SSE attempt may not yet be represented by the REST summary.
      (attempt === undefined ||
        chat.attempt_id > attempt ||
        (chat.attempt_id === attempt && !terminal)) &&
      (row.kind === 'tool_call' || row.kind === 'tool_result') &&
      (chat.tool_failed === true ||
        (chat.tool_server === 'subfleet' && MUTABLE_OPERATIONS.has(chat.tool ?? '')))
    );
  })?.cursor;
}

/** Revalidates detached history only when live evidence can affect the loaded slice. */
export function detachedActivityRefresh(state: TaskState, row: Activity) {
  // Replayed facts can still correct loaded rows locally, but do not invalidate the slice.
  if (!state.has_after || row.cursor <= state.transportCursor) return;
  if (row.action && state.timeline.some((fact) => fact.action?.id === row.action?.id)) return;
  if (detachedToolInvocation(state, row) >= 0) return;
  if (row.kind !== 'turn_finished' && !row.action && !isActivityCorrection(row)) return;
  const end = unsettledTaskEdge(state);
  if (end !== undefined || state.dirty) return { end };
}

// Merge snapshot metadata without changing the historical cut or transport watermark.
export function overlayTask(
  state: TaskState,
  page: TaskSnapshot,
  seq: number,
  grantEpoch = state.grantEpoch,
  preserveClaimed = false,
): TaskState {
  const previous = state.chat?.controls;
  const incoming = page.chat?.controls;
  // Pending-list edits may advance their own revision without creating visible activity.
  const revisions = [
    [previous?.queue_revision, incoming?.queue_revision],
    [previous?.steering_revision, incoming?.steering_revision],
  ];
  const regressed = revisions.some(
    ([before, after]) => before !== undefined && after !== undefined && after < before,
  );
  const advanced = revisions.some(
    ([before, after]) => before !== undefined && after !== undefined && after > before,
  );
  if (
    grantEpoch < state.grantEpoch ||
    (grantEpoch === state.grantEpoch &&
      (page.cursor < state.snapshotCursor ||
        regressed ||
        (page.cursor === state.snapshotCursor && seq < state.metadataSeq && !advanced)))
  )
    return state;
  const { chat, task, sessions, workflows, cursor, metadata_digest } = page;
  let claimingQueue: TaskState['claimingQueue'];
  if (
    preserveClaimed &&
    previous &&
    incoming &&
    incoming.queue_revision > previous.queue_revision
  ) {
    const stillQueued = new Set(incoming.queue.map((item) => item.id));
    const postedIDs = new Set<number>();
    for (const row of state.timeline.concat(state.outgoingTransfers ?? [])) {
      if (row.outgoing?.origin === 'ordinary' && row.outgoing.message_id !== undefined)
        postedIDs.add(row.outgoing.message_id);
    }
    const retained = new Map<number, (typeof incoming.queue)[number]>();
    for (const item of [...(state.claimingQueue ?? []), ...previous.queue]) {
      if (!stillQueued.has(item.id) && !postedIDs.has(item.id)) retained.set(item.id, item);
    }
    if (retained.size) claimingQueue = [...retained.values()];
  }
  const next = {
    ...state,
    chat,
    task,
    sessions,
    workflows,
    snapshotCursor: cursor,
    metadataSeq: seq,
    metadataDigest: metadata_digest,
    grantEpoch,
    outgoingChanges: mergeOutgoingChanges(state.outgoingChanges, outgoingEvidence(page)),
    outgoingTransfers: state.outgoingTransfers?.filter((row) => row.cursor > cursor),
    claimingQueue,
  };
  return chat?.controls !== state.chat?.controls &&
    (state.outgoingChanges.size ||
      state.timeline.some((row) => row.outgoing?.queue_revision !== undefined))
    ? replaceTimeline(next, state.timeline, state.loadedBounds)
    : next;
}

// Refresh the total from an authoritative sample without moving either loaded boundary.
export function overlayTaskPosition(state: TaskState, page: TaskSnapshot, seq: number): TaskState {
  return {
    ...state,
    historyWindow: mergeHistoryWindow(
      state.historyWindow,
      readHistoryWindow(page, page.timeline, seq),
      state.timeline,
    ),
  };
}

// Browser read coverage extends to the requested upper edge even when a row was retracted there.
export function revalidateTaskWindow(
  state: TaskState,
  page: TaskSnapshot,
  end: number,
  seq: number,
) {
  const { firstCursor, lastCursor } = state.loadedBounds;
  const start = Math.max(
    firstCursor,
    page.has_before ? (page.timeline[0]?.cursor ?? end) : firstCursor,
  );
  const fresh = page.timeline.filter(
    (row) => (row.end_cursor ?? row.cursor) >= start && row.cursor <= end,
  );
  const outgoingChanges = mergeOutgoingChanges(state.outgoingChanges, outgoingEvidence(page));
  // Missing ordinary positions in a bounded read are not proof of return.
  const shown = new Set(fresh.map((row) => row.cursor));
  const retained = state.timeline.filter(
    (row) =>
      row.cursor < start ||
      row.cursor > end ||
      (row.outgoing?.origin === 'ordinary' && !shown.has(row.cursor)),
  );
  return {
    ...overlayTaskPosition(
      replaceTimeline({ ...state, outgoingChanges }, mergeTaskFacts(retained, fresh)),
      page,
      seq,
    ),
    // The logical window still covers its original cut even if either edge was retracted.
    loadedBounds: { firstCursor, lastCursor },
    dirty: false,
    revalidateEnd: undefined,
    revalidatePending: undefined,
  };
}

// Only managed prose spans replace multiple raw facts; intervening items are independent.
function proseKey(row: Activity) {
  return row.chat?.attempt_id &&
    row.chat.item_id &&
    (row.kind === 'text' ||
      row.kind === 'thinking' ||
      (row.kind === 'turn_finished' && row.chat.text))
    ? itemKey(row)
    : undefined;
}

/** Joins an authoritative page with retained history and live facts outside its folds. */
export function mergeTaskFacts(retained: Iterable<Activity>, incoming: readonly Activity[]) {
  const previous = [...retained];
  const folds = new Map<string, { row: Activity; end: number; restarted: boolean }>();
  for (const row of previous) {
    const key = proseKey(row);
    if (key && row.end_cursor && row.end_cursor > row.cursor)
      folds.set(key, { row, end: row.end_cursor, restarted: false });
  }
  const superseded = new Set<Activity>();
  for (const row of incoming) {
    const key = proseKey(row);
    const end = row.end_cursor ?? row.cursor;
    if (!key || (end === row.cursor && row.kind !== 'thinking')) continue;
    const prior = folds.get(key);
    if (prior && prior.end > end) superseded.add(row);
    // REST closes the managed span; a later thinking anchor means its blank prefix was dropped.
    else folds.set(key, { row, end, restarted: row.kind === 'thinking' });
  }
  const byCursor = new Map<string, Activity>();
  for (const row of [...previous, ...incoming]) {
    if (superseded.has(row)) continue;
    const key = proseKey(row);
    const fold = key ? folds.get(key) : undefined;
    if (
      fold &&
      row !== fold.row &&
      (fold.restarted || row.cursor >= fold.row.cursor) &&
      row.cursor <= fold.end
    )
      continue;
    byCursor.set(`${row.cursor}:${itemKey(row)}`, row);
  }
  return List([...byCursor.values()].toSorted((a, b) => a.cursor - b.cursor));
}

// Combine separate historical pages without duplicating raw facts.
export function joinTaskPage(state: TaskState, page: TaskSnapshot, older: boolean, seq: number) {
  const timeline = mergeTaskFacts(state.timeline, page.timeline);
  // Mandatory folds can widen across the requested edge; don't regress the opposite rank.
  const observed = readHistoryWindow(page, page.timeline, seq);
  const old = state.historyWindow.position;
  const next = observed.position;
  const left = older || next.before < old.before;
  const right = next.before + next.within >= old.before + old.within;
  const edge = left ? (right ? 'both' : 'left') : right ? 'right' : undefined;
  return replaceTimeline(
    {
      ...state,
      historyWindow: mergeHistoryWindow(state.historyWindow, observed, timeline, edge),
      has_before: left ? page.has_before : state.has_before,
      has_after:
        !older || (right && next.before + next.within > old.before + old.within)
          ? page.has_after
          : state.has_after,
    },
    timeline,
  );
}

// Install a live snapshot cut and replay only facts overtaking that cut during the read.
export function attachTask(
  state: TaskState,
  page: TaskSnapshot,
  seq: number,
  joined?: TaskState,
  grantEpoch = state.grantEpoch,
  disjoint = false,
  rejected = false,
) {
  const installed = joined ?? taskState(page, state, seq, grantEpoch, rejected);
  const pending = state.handoff ?? [];
  const atCut: TaskState = {
    ...overlayTask(rejected ? { ...state, snapshotCursor: 0 } : state, page, seq, grantEpoch),
    timeline: installed.timeline,
    history: installed.history,
    historyWindow: installed.historyWindow,
    settledAttempts: disjoint ? installed.settledAttempts : state.settledAttempts,
    has_before: installed.has_before,
    has_after: false,
    loadedBounds: installed.loadedBounds,
    windowGen: state.windowGen + 1,
    placementResetGen: state.placementResetGen + Number(disjoint),
    skippedCut:
      rejected || (disjoint && page.cursor > state.transportCursor)
        ? skippedCutCorrections(page)
        : state.skippedCut,
    handoff: undefined,
    dirty: false,
    revalidateEnd: undefined,
    revalidatePending: undefined,
    transportCursor: page.cursor,
  };
  const replayed = pending.reduce(
    (acc, row) => (disjoint && row.cursor <= page.cursor ? acc : (appendActivity(acc, row) ?? acc)),
    atCut.chat?.controls !== installed.chat?.controls
      ? replaceTimeline(atCut, atCut.timeline, atCut.loadedBounds)
      : atCut,
  );
  return rejected
    ? replayed
    : { ...replayed, transportCursor: Math.max(replayed.transportCursor, state.transportCursor) };
}
