import type { Activity, Controls, PendingMessage, Receipt, SteeringItem } from '../api/types';
import { steerKey } from './outgoing';
import { replaceTimeline, type TaskState } from './taskHistory';
import type { Operation } from './workbenchJournal';

/** Recognizes an admission, not a provider acknowledgement or a pre-admission refusal. */
export function hasAdmission(op: Operation, receipt: Receipt) {
  switch (op.intent.kind) {
    case 'send':
      return !!receipt.placement_cursor;
    case 'queue':
      return !!receipt.item_id && !!receipt.accepted_at;
    case 'steer':
      return !!receipt.admission_cursor;
    default:
      return false;
  }
}

/** Checks whether a server projection already took possession of a submission. */
export function projectedAdmission(state: TaskState, op: Operation) {
  const controls = state.chat?.controls;
  return !!(
    state.timeline.some((row) => row.outgoing?.operation_id === op.id) ||
    state.outgoingTransfers?.some((row) => row.outgoing?.operation_id === op.id) ||
    controls?.queue.some((item) => item.operation_id === op.id) ||
    controls?.steering?.some((item) => item.operation_id === op.id)
  );
}

/** Pending Queue entries can be shown provisionally without granting an edit against a replay body. */
export type QueuedRow = PendingMessage & {
  /** Preview is inert until authoritative controls arrive. */
  awaitingControls?: boolean;
  /** Display-only count used when the replay omitted its manifest. */
  sourceImageCount?: number;
};

/** Projects posted rows and the two pending lists from one task cut and its unsettled admissions. */
export function projectOutgoing(state: TaskState, pending: readonly Operation[]): TaskState {
  const chat = state.chat;
  const controls = chat?.controls;
  if (!chat || !controls) return state;
  const posted = new Set<string>();
  const postedMessages = new Set<number>();
  const claimed = new Map<number, number>();
  for (const { outgoing } of state.timeline.concat(state.outgoingTransfers ?? [])) {
    if (!outgoing) continue;
    posted.add(outgoing.operation_id);
    if (outgoing.origin === 'ordinary' && outgoing.message_id !== undefined) {
      postedMessages.add(outgoing.message_id);
      if (outgoing.queue_revision !== undefined)
        claimed.set(
          outgoing.message_id,
          Math.max(claimed.get(outgoing.message_id) ?? 0, outgoing.queue_revision),
        );
    }
  }
  const queue: QueuedRow[] = controls.queue.filter(({ id }) => {
    const claim = claimed.get(id);
    return claim === undefined || claim <= controls.queue_revision;
  });
  if (state.claimingQueue?.length) {
    const present = new Set(queue.map((item) => item.id));
    for (const item of state.claimingQueue) {
      if (!present.has(item.id) && !postedMessages.has(item.id))
        queue.push({ ...item, awaitingControls: true });
    }
  }
  const steering = projectSteeringRows(state, controls.steering ?? []);
  const provisional: Activity[] = [];
  let reserved: Receipt | undefined;
  for (const op of pending) {
    const { receipt: r, source } = op;
    if (
      !r ||
      r.task_id !== state.task.id ||
      !hasAdmission(op, r) ||
      posted.has(op.id) ||
      (op.intent.kind === 'send' && queue.some((item) => item.operation_id === op.id))
    )
      continue;
    if (
      op.intent.kind === 'send' &&
      r.placement_cursor &&
      state.snapshotCursor < r.placement_cursor &&
      (r.delivery === 'preparing' || r.delivery === 'dispatching') &&
      (chat.attempt_id ?? 0) <= (r.attempt_id ?? 0)
    )
      reserved = r;
    if (
      op.intent.kind === 'send' &&
      r.placement_cursor &&
      r.attempt_id &&
      source &&
      !state.has_after &&
      state.snapshotCursor < r.placement_cursor
    ) {
      const status =
        r.delivery === 'refused'
          ? 'not_delivered'
          : r.delivery === 'canceled' || r.delivery === 'uncertain'
            ? r.delivery
            : undefined;
      provisional.push({
        kind: 'ordinary_posted',
        cursor: r.placement_cursor,
        created_at: r.accepted_at ?? '',
        outgoing: {
          origin: 'ordinary',
          attempt_id: r.attempt_id,
          item_id: String(r.item_id),
          operation_id: op.id,
          text: source.text,
          images: r.images ?? [],
          file_links: [],
          message_id: r.item_id,
          accepted_at: r.accepted_at,
          pending_delivery: !status && r.delivery !== 'acknowledged',
          exception: status ? { status, diagnostic: r.error ?? '' } : undefined,
        },
      });
    } else if (
      op.intent.kind === 'queue' &&
      source &&
      r.item_id &&
      (claimed.get(r.item_id) ?? 0) === 0 &&
      !queue.some((item) => item.id === r.item_id) &&
      (r.queue_revision === undefined || r.queue_revision > controls.queue_revision)
    ) {
      queue.push({
        id: r.item_id,
        revision: r.revision ?? 0,
        operation_id: op.id,
        text: source.text,
        images: r.images ?? [],
        binding: r.binding,
        accepted_at: r.accepted_at,
        awaitingControls: r.queue_revision === undefined,
        sourceImageCount: source.images.length,
      });
    } else if (
      op.intent.kind === 'steer' &&
      r.admission_cursor &&
      r.attempt_id &&
      r.edit_revision !== undefined &&
      !r.placement_cursor &&
      r.disposition === 'admitted' &&
      state.snapshotCursor < r.admission_cursor &&
      !steering.some((item) => item.operation_id === op.id) &&
      !state.outgoingChanges.has(steerKey(op.id))
    ) {
      steering.push({
        operation_id: op.id,
        attempt_id: r.attempt_id,
        admission_cursor: r.admission_cursor,
        accepted_at: r.accepted_at,
        edit_revision: r.edit_revision,
        binding: r.binding,
        // A first commit omits the body, even if it was the response to a retry.
        text: r.text === undefined && r.edit_revision === 0 ? (source?.text ?? '') : (r.text ?? ''),
        images: r.images ?? [],
        sending: false,
        can_edit: false,
        can_withdraw: false,
      });
    }
  }
  const nextControls: Controls = {
    ...controls,
    queue,
    steering,
    steering_total: Math.max(
      steering.length,
      (controls.steering_total ?? 0) + steering.length - (controls.steering?.length ?? 0),
    ),
  };
  // A reserved Send can be stopped even before its admission appears in task metadata.
  const liveChat = reserved
    ? {
        ...chat,
        can_send: false,
        attempt_id: reserved.attempt_id,
        epoch: reserved.epoch,
        delivery: reserved.delivery,
      }
    : chat;
  const next = { ...state, chat: { ...liveChat, controls: nextControls } };
  return provisional.length
    ? replaceTimeline(
        next,
        state.timeline.concat(provisional).sortBy((row) => row.cursor),
      )
    : next;
}

/** Removes transfers by operation identity and immediately annotates a waiting exception. */
export function projectSteeringRows(state: TaskState, items: readonly SteeringItem[]) {
  if (!items.length) return [];
  const operations = (rows: Iterable<Activity>) => {
    const ids = new Set<string>();
    for (const { outgoing } of rows)
      if (outgoing?.origin === 'steer') ids.add(outgoing.operation_id);
    return ids;
  };
  const posted = operations(state.timeline);
  const outsideWindow = operations(state.outgoingTransfers ?? []);
  return items
    .filter((item) => !posted.has(item.operation_id))
    .map((item) => {
      const change = state.outgoingChanges.get(steerKey(item.operation_id));
      if (change?.exception)
        return {
          ...item,
          exception: change.exception,
          sending: false,
          can_edit: false,
          can_withdraw: false,
        };
      // A detached read must not splice in a new history row. Keep the stale preview inert until the pinned cut moves.
      return outsideWindow.has(item.operation_id)
        ? { ...item, can_edit: false, can_withdraw: false }
        : item;
    });
}
