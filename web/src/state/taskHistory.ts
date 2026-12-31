import { Map as ImmutableMap, List } from 'immutable';
import type {
  Action,
  Activity,
  HistoryPageRanks,
  PendingMessage,
  TaskSnapshot,
  TranscriptSubagentCall,
  WorkflowCall,
} from '../api/types';
import {
  estimateHistoryAppend,
  type HistoryWindow,
  readHistoryWindow,
  retractHistoryRanks,
} from './historyPosition';
import {
  mergeOutgoingChanges,
  type OutgoingChange,
  outgoingEvidence,
  reconcileOutgoingRows,
} from './outgoing';
import { nextReadSequence } from './readSequence';

// Display-only attribution leaves the raw timeline and file grants untouched.
export type HistoryRow = Activity & {
  /** Source cursor that first placed this item in the display, independent of later body updates. */
  firstDisplayCursor: number;
  /** The answer was interrupted before it could finish. */
  partial?: boolean;
};

// Item identities are local to the attempt, including across retries.
function chatKey(attempt: number, id: string) {
  return `${attempt}:${id}`;
}

export function itemKey(row: Activity) {
  if (row.outgoing)
    return `prompt:${row.outgoing.origin}:${row.outgoing.attempt_id}:${row.outgoing.operation_id || row.outgoing.item_id}`;
  if (row.child_settlement) return `child:${row.cursor}`;
  // A bodyless outcome is an independent fact, never a replacement snapshot.
  if (row.kind === 'turn_finished' && !row.chat?.text) return String(row.cursor);
  if (row.action) return `action:${row.action.id}`;
  if (row.kind === 'tool_call' || row.kind === 'tool_result')
    return row.chat?.tool_id
      ? `tool:${row.chat.attempt_id}:${row.chat.tool_id}`
      : String(row.cursor);
  return row.chat?.item_id ? chatKey(row.chat.attempt_id, row.chat.item_id) : String(row.cursor);
}

function actionCursor(action: Action) {
  return Math.max(
    action.invoked,
    action.effect ?? 0,
    action.returned ?? 0,
    action.target_cursor ?? 0,
  );
}

// A task snapshot can fold several action updates at the invocation. The
// acting session owns that history; a wait is not activity in its targets.
function trackSessions(cursors: ImmutableMap<string, number>, row: Activity) {
  const { action } = row;
  const advance = (id: string | undefined, cursor: number) => {
    if (id && cursor > cursors.get(id, 0)) cursors = cursors.set(id, cursor);
  };
  if (action) {
    advance(action.caller_session_id, actionCursor(action));
    advance(action.target_id, Math.max(action.target_cursor ?? 0, action.effect ?? 0));
  } else {
    advance(row.session_id, row.cursor);
  }
  return cursors;
}

// A settled read owns its outcome; its directory only falls back when input was omitted.
function combineWorkflowCall(replacedInput: boolean, previous?: WorkflowCall, next?: WorkflowCall) {
  if (!next || next.op !== previous?.op) return next ?? (replacedInput ? undefined : previous);
  return {
    ...next,
    cwd: replacedInput ? next.cwd : (next.cwd ?? previous.cwd),
    run_id: next.run_id ?? previous.run_id,
  };
}

// A result owns its state and output, including inactive wait targets. Only omitted invocation fields can fall back.
function combineSubagentCall(
  replacedInput: boolean,
  previous?: TranscriptSubagentCall,
  next?: TranscriptSubagentCall,
) {
  if (!next || next.op !== previous?.op || replacedInput)
    return next ?? (replacedInput ? undefined : previous);
  return {
    ...next,
    cwd: next.cwd ?? previous.cwd,
    target_role: next.target_role ?? previous.target_role,
    target_session_id: next.target_session_id ?? previous.target_session_id,
    description: next.description ?? previous.description,
    prompt: next.prompt ?? previous.prompt,
    message: next.message ?? previous.message,
    session_ids: next.session_ids ?? previous.session_ids,
    timeout_seconds: next.timeout_seconds ?? previous.timeout_seconds,
  };
}

// Background updates preserve the start input; other results can supply a replacement snapshot.
function combineChat(
  previous: NonNullable<Activity['chat']>,
  row: Activity,
  replacedInput: boolean,
) {
  const background = previous.tool_background || row.chat?.tool_background;
  return {
    ...previous,
    ...row.chat,
    ...(background && row.kind === 'tool_call'
      ? {
          tool_args: previous.tool_args ?? row.chat?.tool_args,
          tool_subject: previous.tool_subject || row.chat?.tool_subject,
          tool_arg_links: previous.tool_arg_links ?? row.chat?.tool_arg_links,
        }
      : replacedInput && {
          tool_subject: row.chat?.tool_subject,
          tool_arg_links: row.chat?.tool_arg_links,
        }),
    tool_background: background,
    ...(row.kind !== 'turn_accepted' && !row.chat?.delta && { file_links: row.chat?.file_links }),
  };
}

// A result carrying an argument object supplies the complete invocation context.
function hasReplacementInput(row: Activity) {
  return row.kind === 'tool_result' && row.chat?.tool_args !== undefined;
}

// Admission updates carry no message body; a complete item replaces deltas.
function combine(previous: HistoryRow | undefined, row: Activity): HistoryRow {
  const firstDisplayCursor = previous?.firstDisplayCursor ?? row.cursor;
  if (row.action && previous && previous.cursor > row.cursor) return previous;
  const chat = row.chat;
  if (row.action || !previous?.chat || !chat) return { ...row, firstDisplayCursor };
  const replacedInput = hasReplacementInput(row);
  const tool = row.kind === 'tool_call' || row.kind === 'tool_result';
  const anchor = Math.min(
    firstDisplayCursor,
    previous.chat.tool_anchor_cursor ?? firstDisplayCursor,
    chat.tool_anchor_cursor ?? firstDisplayCursor,
  );
  // Only a full, non-background replacement result proves no older payload is needed.
  const completeReplacement =
    replacedInput && !chat.delta && !chat.tool_background && !previous.chat.tool_background;
  // A result owns its own deltas, not the invocation's text.
  const text =
    row.kind === 'turn_accepted'
      ? previous.chat.text
      : chat.delta
        ? (row.kind === 'tool_result' && previous.kind === 'tool_call'
            ? ''
            : (previous.chat.text ?? '')) + (chat.text ?? '')
        : chat.text;
  return {
    ...row,
    firstDisplayCursor,
    cursor: row.kind === 'turn_accepted' ? previous.cursor : row.cursor,
    created_at: previous.created_at,
    // Live results without separate completion evidence still have their result stamp.
    completed_at:
      row.completed_at ?? (row.kind === 'tool_result' ? row.created_at : previous.completed_at),
    chat: {
      ...combineChat(previous.chat, row, replacedInput),
      text,
      ...(tool && {
        tool_anchor_cursor: anchor < firstDisplayCursor ? anchor : undefined,
        tool_payload_deferred:
          chat.tool_payload_deferred ||
          (!completeReplacement && previous.chat.tool_payload_deferred) ||
          undefined,
        tool_preview: chat.tool_preview || (replacedInput ? undefined : previous.chat.tool_preview),
      }),
      tool_failed:
        chat.tool_failed ?? (row.kind === 'tool_result' ? undefined : previous.chat.tool_failed),
    },
    workflow_call: combineWorkflowCall(replacedInput, previous.workflow_call, row.workflow_call),
    subagent: combineSubagentCall(replacedInput, previous.subagent, row.subagent),
  };
}

function emptyHistory(sessionCursors = ImmutableMap<string, number>()) {
  return {
    rows: List<HistoryRow>(),
    indices: ImmutableMap<string, number>(),
    sessionCursors,
  };
}

const INTERNAL_LIFECYCLE_KINDS = new Set([
  'backend_session_bound',
  'checkpoint_saved',
  'interrupt_intent',
  'launch_bound',
  'observation_lost',
  'runtime_bound',
  'runtime_released',
  'session_suspended',
]);

// Keep empty thinking blocks in the raw timeline, not in the virtual list or its scroll anchors.
function emptyThought(row: Activity) {
  const { chat } = row;
  return (
    row.kind === 'thinking' &&
    !chat?.text?.trim() &&
    !chat?.error &&
    !chat?.tool &&
    !chat?.tool_subject &&
    !chat?.tool_args &&
    !chat?.tool_failed
  );
}

// Fold updates before deciding visibility so whitespace deltas can extend a visible thought.
function project(history: ReturnType<typeof emptyHistory>, row: Activity) {
  const sessionCursors = trackSessions(history.sessionCursors, row);
  // Keep internal lifecycle facts in the raw timeline for cursor and page reconciliation.
  if (
    !row.child_settlement &&
    (row.action?.caller_session_id || INTERNAL_LIFECYCLE_KINDS.has(row.kind))
  )
    return { ...history, sessionCursors };
  const { rows, indices } = history;
  const key = itemKey(row);
  const index = indices.get(key, rows.size);
  const item = combine(rows.get(index), row);
  if (item.hidden === true || emptyThought(item)) {
    if (index === rows.size) return { ...history, sessionCursors };
    // A blank authoritative snapshot can replace a previously visible stream.
    return {
      ...history,
      rows: rows.delete(index),
      indices: indices.delete(key).map((position) => (position > index ? position - 1 : position)),
      sessionCursors,
    };
  }
  let projected = rows.set(index, item);
  const target = row.chat?.interrupted_answer_id;
  // Page merges replay in cursor order, so an off-page target will resolve on prepend.
  if (
    target &&
    row.chat &&
    row.kind === 'turn_finished' &&
    (row.outcome === 'failed' || row.outcome === 'stopped')
  ) {
    const position = indices.get(chatKey(row.chat.attempt_id, target));
    if (position !== undefined) {
      const answer = rows.get(position);
      if (answer?.kind === 'text' && answer.chat?.text)
        projected = projected.set(position, { ...answer, partial: true });
    }
  }
  return {
    rows: projected,
    indices: indices.set(key, index),
    sessionCursors,
  };
}

// Persistent collections share unchanged rows and indices between query
// versions. Keep raw facts for page boundaries, file grants and reconciliation.
export function taskState(
  snapshot: TaskSnapshot,
  previous?: TaskState,
  seq = 0,
  grantEpoch = previous?.grantEpoch ?? 0,
  replaceTransport = false,
): TaskState {
  const { cursor, timeline, task, chat, sessions, workflows, has_before, has_after } = snapshot;
  const outgoingChanges = mergeOutgoingChanges(
    previous?.outgoingChanges ?? new Map<string, OutgoingChange>(),
    outgoingEvidence(snapshot),
  );
  const facts = reconcileOutgoingRows(List(timeline), outgoingChanges, chat?.controls);
  return {
    task,
    chat,
    sessions,
    workflows,
    has_before,
    has_after,
    historyWindow: readHistoryWindow(snapshot, timeline, seq),
    transportCursor: replaceTransport ? cursor : Math.max(cursor, previous?.transportCursor ?? 0),
    snapshotCursor: cursor,
    metadataSeq: seq,
    metadataDigest: snapshot.metadata_digest,
    grantEpoch,
    windowGen: previous?.windowGen ?? 0,
    placementResetGen: previous?.placementResetGen ?? 0,
    skippedCut: previous?.skippedCut,
    toolRevisions: previous?.toolRevisions ?? ImmutableMap(),
    loadedBounds: timelineBounds(facts),
    dirty: false,
    settledAttempts: (replaceTransport ? undefined : previous?.settledAttempts) ?? new Set(),
    outgoingChanges,
    timeline: facts,
    history: projectHistory(
      facts.toArray(),
      replaceTransport ? undefined : previous?.history.sessionCursors,
    ),
  };
}

// TaskState keeps the loaded historical cut independent of live transport.
export type TaskState = Omit<
  TaskSnapshot,
  'timeline' | 'cursor' | 'metadata_digest' | keyof HistoryPageRanks
> & {
  /** Server digest of the winning metadata snapshot. */
  metadataDigest?: string;
  /** Grant epoch of the winning metadata snapshot. */
  grantEpoch: number;
  /** Absolute position of the loaded history, independent of transport. */
  historyWindow: HistoryWindow;
  /** Applied server metadata cut. */
  snapshotCursor: number;
  /** Watermark for reconnecting the task subscription. */
  transportCursor: number;
  /** Client read order for equal server cuts. */
  metadataSeq: number;
  /** Identity of the loaded window, incremented on disjoint navigation. */
  windowGen: number;
  /** Changes only when a disjoint accepted tail needs a new viewport. */
  placementResetGen: number;
  /** Correction identities accounted for in the latest cut that skipped transport facts. */
  skippedCut?: ReadonlySet<string>;
  /** Detail versions and the logical tools awaiting post-discontinuity validation. */
  toolRevisions: ImmutableMap<string, { revision: number; stale?: boolean }>;
  /** First and last raw facts, independent of display filtering. */
  loadedBounds: ReturnType<typeof timelineBounds>;
  /** This detached cut needs revalidation after a reconnect. */
  dirty: boolean;
  /** Final settlement can require one more read at the formerly mutable row. */
  revalidateEnd?: number;
  /** A retained cut has one outstanding bounded refresh for verified actions. */
  revalidatePending?: boolean;
  /** Settlements observed live, including beyond a detached window. */
  settledAttempts: ReadonlySet<number>;
  /** Positive delivery or return observations for retained messages and exception navigation. */
  outgoingChanges: ReadonlyMap<string, OutgoingChange>;
  /** Live placements beyond a detached window, only until pinned controls catch up. */
  outgoingTransfers?: readonly Activity[];
  /** Non-actionable Queue members retained across a disjoint-tail overlay until SSE placements arrive. */
  claimingQueue?: readonly PendingMessage[];
  /** Ordered live facts arriving during a tail handoff read. */
  handoff?: readonly Activity[];
  /** Loaded raw facts in chronological order. */
  timeline: List<Activity>;
  /** Rendered history and its stable key lookup. */
  history: ReturnType<typeof emptyHistory>;
};

function projectHistory(rows: Activity[], cursors?: ImmutableMap<string, number>) {
  return rows
    .toSorted((a, b) => (a.action?.invoked ?? a.cursor) - (b.action?.invoked ?? b.cursor))
    .reduce(project, emptyHistory(cursors));
}

// Bounds are derived from raw facts, not their collapsed display rows.
function timelineBounds(timeline: List<Activity>) {
  return {
    firstCursor: timeline.first()?.cursor ?? 0,
    lastCursor: timeline.reduce((end, row) => Math.max(end, row.end_cursor ?? row.cursor), 0),
  };
}

/** Tests ownership by a display anchor or an exact tool endpoint, not by interval. */
export function hasTaskAnchor(row: HistoryRow, cursor: number) {
  return (
    row.firstDisplayCursor === cursor ||
    row.cursor === cursor ||
    row.chat?.tool_anchor_cursor === cursor
  );
}

// Rebuild display rows after a window change or correction.
export function replaceTimeline(
  state: TaskState,
  timeline: List<Activity>,
  bounds = timelineBounds(timeline),
): TaskState {
  const reconciled = reconcileOutgoingRows(timeline, state.outgoingChanges, state.chat?.controls);
  const kept =
    timeline.size !== reconciled.size ? new Set(reconciled.map((row) => row.cursor)) : undefined;
  const historyWindow = kept
    ? retractHistoryRanks(
        state.historyWindow,
        new Set(timeline.filter((row) => !kept.has(row.cursor)).map((row) => row.cursor)),
      )
    : state.historyWindow;
  timeline = reconciled;
  if (state.has_after) {
    // A historical page can predate a positive marker already seen for this invocation.
    timeline = timeline.map((row) => {
      if (row.kind !== 'tool_call' || !row.chat?.tool_id || row.chat.tool_background) return row;
      const index = state.history.indices.get(itemKey(row));
      return index !== undefined && state.history.rows.get(index)?.chat?.tool_background
        ? { ...row, chat: { ...row.chat, tool_background: true } }
        : row;
    });
  }
  let history = projectHistory(timeline.toArray(), state.history.sessionCursors);
  if (state.has_after) {
    // Keep later script results and child snapshots until the window includes their facts.
    for (const result of state.history.rows) {
      if (!isToolSnapshot(result) || result.cursor <= bounds.lastCursor || !result.chat?.tool_id)
        continue;
      const index = history.indices.get(itemKey(result));
      const earlier = index === undefined ? undefined : history.rows.get(index);
      if (!earlier || earlier.cursor >= result.cursor) continue;
      history = project(history, { ...result, chat: { ...result.chat, delta: false } });
    }
  }
  return { ...state, loadedBounds: bounds, timeline, history, historyWindow };
}

/** Identifies an activity that may revise an already-loaded fact. */
export function isActivityCorrection(row: Activity) {
  return (
    row.hidden !== undefined ||
    row.workflow_call !== undefined ||
    row.subagent !== undefined ||
    row.chat?.tool_failed === true ||
    !!row.chat?.tool_server
  );
}

// Nested updates carry a full child snapshot even when sent as call markers.
function isNestedMarker(row: Activity) {
  return row.kind === 'tool_call' && !!row.chat?.nested_tools?.length;
}

// Both results and nested markers supersede older display state for the invocation.
function isToolSnapshot(row: Activity) {
  return row.kind === 'tool_result' || isNestedMarker(row);
}

/** Locates the retained invocation updated by a detached snapshot or background marker. */
export function detachedToolInvocation(state: TaskState, row: Activity) {
  if (
    !state.has_after ||
    !row.chat?.tool_id ||
    !(isToolSnapshot(row) || (row.kind === 'tool_call' && row.chat.tool_background))
  )
    return -1;
  const key = itemKey(row);
  return state.timeline.findIndex(
    (fact) =>
      (fact.kind === 'tool_call' || (fact.kind === 'tool_result' && isNestedMarker(row))) &&
      itemKey(fact) === key,
  );
}

// A changed fact must not reuse a pending logical detail even at the same endpoint.
function reviseTool(state: TaskState, row: Activity) {
  if (
    (row.kind !== 'tool_call' && row.kind !== 'tool_result') ||
    row.action ||
    row.subagent ||
    row.workflow_call
  )
    return state;
  return {
    ...state,
    toolRevisions: state.toolRevisions.set(itemKey(row), { revision: nextReadSequence() }),
  };
}

// Apply a raw wire fact without attaching a live tail to a historical window.
export function appendActivity(snapshot: TaskState | undefined, row: Activity) {
  if (!snapshot) return snapshot;
  const { action } = row;
  const isNew = row.cursor > snapshot.transportCursor;
  const attempt = row.kind === 'turn_finished' ? row.chat?.attempt_id : undefined;
  const stateAtCursor =
    isNew || attempt !== undefined || snapshot.handoff
      ? {
          ...snapshot,
          transportCursor: Math.max(snapshot.transportCursor, row.cursor),
          settledAttempts:
            attempt === undefined
              ? snapshot.settledAttempts
              : new Set(snapshot.settledAttempts).add(attempt),
          handoff: snapshot.handoff ? [...snapshot.handoff, row] : undefined,
        }
      : snapshot;
  snapshot = stateAtCursor;
  if (row.outgoing_change) {
    const outgoingChanges = mergeOutgoingChanges(snapshot.outgoingChanges, [
      { ...row.outgoing_change, cursor: row.cursor },
    ]);
    return replaceTimeline(
      {
        ...snapshot,
        outgoingChanges,
        claimingQueue: row.outgoing_change.returned ? undefined : snapshot.claimingQueue,
      },
      snapshot.timeline,
      snapshot.loadedBounds,
    );
  }
  if (row.outgoing && isNew) {
    const latest = reconcileOutgoingRows(
      List([row]),
      snapshot.outgoingChanges,
      snapshot.chat?.controls,
    ).first();
    if (!latest) return snapshot;
    row = latest;
    const claimedMessage =
      row.outgoing?.origin === 'ordinary' ? row.outgoing.message_id : undefined;
    if (claimedMessage !== undefined && snapshot.claimingQueue?.length) {
      const remaining = snapshot.claimingQueue.filter((item) => item.id !== claimedMessage);
      snapshot = { ...snapshot, claimingQueue: remaining.length ? remaining : undefined };
    }
    if (snapshot.has_after) {
      return { ...snapshot, outgoingTransfers: [...(snapshot.outgoingTransfers ?? []), row] };
    }
  }
  const knownAction = action && snapshot.timeline.some((item) => item.action?.id === action.id);
  if (
    isNew &&
    !snapshot.has_after &&
    !knownAction &&
    row.cursor > snapshot.loadedBounds.lastCursor
  ) {
    const timeline = snapshot.timeline.push(row);
    snapshot = {
      ...(snapshot.history.indices.has(itemKey(row)) ? reviseTool(snapshot, row) : snapshot),
      historyWindow: estimateHistoryAppend(snapshot.historyWindow, row.cursor),
    };
    // An effect may introduce a call whose invocation predates the loaded page.
    if (
      action &&
      !action.caller_session_id &&
      action.invoked < row.cursor &&
      !snapshot.history.indices.has(itemKey(row))
    ) {
      return replaceTimeline(snapshot, timeline);
    }
    return {
      ...snapshot,
      loadedBounds: {
        firstCursor: snapshot.loadedBounds.firstCursor || row.cursor,
        lastCursor: row.end_cursor ?? row.cursor,
      },
      timeline,
      history: project(snapshot.history, row),
    };
  }

  // Later observations change the loaded invocation without expanding the historical slice.
  const invocationIndex = isNew ? detachedToolInvocation(snapshot, row) : -1;
  if (invocationIndex >= 0) {
    if (!isToolSnapshot(row)) {
      const call = snapshot.timeline.get(invocationIndex);
      if (call?.chat && !call.chat.tool_background)
        return replaceTimeline(
          reviseTool(snapshot, row),
          snapshot.timeline.set(invocationIndex, {
            ...call,
            chat: { ...call.chat, tool_background: true },
          }),
          snapshot.loadedBounds,
        );
    } else if (snapshot.history.indices.has(itemKey(row))) {
      return { ...reviseTool(snapshot, row), history: project(snapshot.history, row) };
    }
  }

  // Apply a correction to its original fact, not a newer result with the same tool key.
  // Replay so a retracted item can reappear in its original position.
  if (!action && isActivityCorrection(row)) {
    const key = itemKey(row);
    const index = snapshot.timeline.findLastIndex(
      (item) => item.cursor === row.cursor && itemKey(item) === key,
    );
    const known = index >= 0 ? snapshot.timeline.get(index) : undefined;
    if (known) {
      const replacedInput = hasReplacementInput(row);
      return replaceTimeline(
        reviseTool(snapshot, row),
        snapshot.timeline.set(index, {
          ...known,
          ...row,
          completed_at: row.completed_at ?? known.completed_at,
          chat:
            known.chat && row.chat
              ? combineChat(known.chat, row, replacedInput)
              : (row.chat ?? known.chat),
          workflow_call: combineWorkflowCall(replacedInput, known.workflow_call, row.workflow_call),
          subagent: combineSubagentCall(replacedInput, known.subagent, row.subagent),
        }),
        snapshot.loadedBounds,
      );
    }
  }

  // A snapshot may overtake an effect or result. Track its session even
  // when the invocation fell outside the page, without advancing the task.
  const sessionCursors = trackSessions(snapshot.history.sessionCursors, row);
  const state =
    sessionCursors === snapshot.history.sessionCursors
      ? snapshot
      : { ...snapshot, history: { ...snapshot.history, sessionCursors } };
  if (!action || action.caller_session_id) return state;
  const index = state.history.indices.get(itemKey(row));
  const known = index === undefined ? undefined : state.history.rows.get(index)?.action;
  if (!known || row.cursor <= actionCursor(known)) return state;
  return replaceTimeline(
    state,
    state.timeline.map((item) => (item.action?.id === action.id ? { ...item, action } : item)),
    state.loadedBounds,
  );
}
