import { Map as ImmutableMap, List } from 'immutable';
import type { Action, Activity, TaskSnapshot } from '../api/types';

export function itemKey(row: Activity) {
  if (row.chat?.tool_id && (row.kind === 'tool_call' || row.kind === 'tool_result'))
    return `tool:${row.chat.attempt_id}:${row.chat.tool_id}`;
  if (row.action) return `action:${row.action.id}`;
  return row.chat?.item_id ? `${row.chat.attempt_id}:${row.chat.item_id}` : String(row.cursor);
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

// Admission updates carry no message body; a complete item replaces deltas.
function combine(previous: Activity | undefined, row: Activity) {
  if (row.action) return previous && previous.cursor > row.cursor ? previous : row;
  const chat = row.chat;
  if (!previous?.chat || !chat) return row;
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
    cursor: row.kind === 'turn_accepted' ? previous.cursor : row.cursor,
    created_at: previous.created_at,
    chat: { ...previous.chat, ...chat, text },
  };
}

function emptyHistory(sessionCursors = ImmutableMap<string, number>()) {
  return {
    rows: List<Activity>(),
    indices: ImmutableMap<string, number>(),
    sessionCursors,
    settlement: undefined as number | undefined,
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
  if (row.action?.caller_session_id || INTERNAL_LIFECYCLE_KINDS.has(row.kind))
    return { ...history, sessionCursors };
  const { rows, indices } = history;
  const key = itemKey(row);
  const index = indices.get(key, rows.size);
  const item = combine(rows.get(index), row);
  if (emptyThought(item)) {
    if (index === rows.size) return { ...history, sessionCursors };
    // A blank authoritative snapshot can replace a previously visible stream.
    return {
      ...history,
      rows: rows.delete(index),
      indices: indices.delete(key).map((position) => (position > index ? position - 1 : position)),
      sessionCursors,
    };
  }
  return {
    rows: rows.set(index, item),
    indices: indices.set(key, index),
    sessionCursors,
    settlement: row.outcome ? row.cursor : history.settlement,
  };
}

// Persistent collections share unchanged rows and indices between query
// versions. Keep raw facts for page boundaries, file grants and reconciliation.
export function taskState(snapshot: TaskSnapshot, previous?: TaskState): TaskState {
  return {
    ...snapshot,
    cursor: Math.max(snapshot.cursor, previous?.cursor ?? 0),
    snapshotCursor: snapshot.cursor,
    timeline: List(snapshot.timeline),
    history: projectHistory(snapshot.timeline, previous?.history.sessionCursors),
  };
}

export type TaskState = Omit<TaskSnapshot, 'timeline'> & {
  snapshotCursor: number;
  timeline: List<Activity>;
  history: ReturnType<typeof emptyHistory>;
};

function projectHistory(rows: Activity[], cursors?: ImmutableMap<string, number>) {
  return rows
    .toSorted((a, b) => (a.action?.invoked ?? a.cursor) - (b.action?.invoked ?? b.cursor))
    .reduce(project, emptyHistory(cursors));
}

export function replaceTimeline(state: TaskState, timeline: List<Activity>): TaskState {
  return {
    ...state,
    timeline,
    history: projectHistory(timeline.toArray(), state.history.sessionCursors),
  };
}

export function appendActivity(snapshot: TaskState | undefined, row: Activity) {
  if (!snapshot) return snapshot;
  const { action } = row;
  if (row.cursor > snapshot.cursor) {
    const timeline = snapshot.timeline.push(row);
    // An effect may introduce a call whose invocation predates the loaded page.
    if (
      action &&
      !action.caller_session_id &&
      action.invoked < row.cursor &&
      !snapshot.history.indices.has(itemKey(row))
    ) {
      return replaceTimeline({ ...snapshot, cursor: row.cursor }, timeline);
    }
    return { ...snapshot, cursor: row.cursor, timeline, history: project(snapshot.history, row) };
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
  );
}
