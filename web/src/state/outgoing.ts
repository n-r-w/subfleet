import type { List } from 'immutable';
import type { Activity, Chat, Controls, TaskSnapshot } from '../api/types';
import type { TaskState } from './taskHistory';

/** An outcome fact for one ordinary attempt or one correction. */
export type OutgoingChange = NonNullable<Activity['outgoing_change']> & {
  /** Cut at which this fact was observed. */
  cursor: number;
  /** Positive proof from a pinned page that all members are no longer pending. */
  confirmed?: boolean;
  /** Placement coordinate supplied by a pinned posted row, not a pending admission. */
  placement?: number;
  /** Original acceptance time when the observation includes the message. */
  acceptedAt?: string;
};

/** Collects positive snapshot facts, including settled rows outside a retained detached window. */
export function outgoingEvidence(page: TaskSnapshot): OutgoingChange[] {
  const evidence: OutgoingChange[] = [];
  const { cursor, chat } = page;
  if (page.returned_attempt_id !== undefined)
    evidence.push({
      origin: 'ordinary',
      attempt_id: page.returned_attempt_id,
      returned: true,
      cursor,
    });
  if (chat?.attempt_id && chat.delivery === 'acknowledged')
    evidence.push({ origin: 'ordinary', attempt_id: chat.attempt_id, confirmed: true, cursor });
  for (const item of chat?.controls?.steering ?? []) {
    if (item.exception)
      evidence.push({
        origin: 'steer',
        attempt_id: item.attempt_id,
        operation_id: item.operation_id,
        exception: item.exception,
        target_cursor: item.admission_cursor,
        acceptedAt: item.accepted_at,
        cursor,
      });
  }
  for (const row of page.timeline) {
    const item = row.outgoing;
    if (!item || item.pending_delivery || (item.origin === 'steer' && !item.exception)) continue;
    evidence.push({
      origin: item.origin,
      attempt_id: item.attempt_id,
      operation_id: item.operation_id,
      exception: item.exception,
      confirmed: !item.exception,
      placement: row.cursor,
      acceptedAt: item.accepted_at,
      cursor,
    });
  }
  return evidence;
}

/** Corrections have a unique operation identity independent of attempts. */
export function steerKey(operation: string | undefined) {
  return `steer:${operation}`;
}

/** The outgoing journal uses disjoint correction and ordinary-attempt identities. */
export function outgoingKey(
  change: Pick<OutgoingChange, 'origin' | 'attempt_id' | 'operation_id'>,
) {
  return change.origin === 'ordinary'
    ? `ordinary:${change.attempt_id}`
    : steerKey(change.operation_id);
}

/** Individual rows in one ordinary claim share an outcome, but not a viewport position. */
export function outgoingExceptionKey(item: NonNullable<Activity['outgoing']>) {
  const parent = outgoingKey(item);
  return item.origin === 'ordinary' ? `${parent}:${item.operation_id || item.item_id}` : parent;
}

/** Adds positive evidence without letting an overtaken read replace a later observation. */
export function mergeOutgoingChanges(
  previous: ReadonlyMap<string, OutgoingChange>,
  incoming: Iterable<OutgoingChange>,
) {
  const next = new Map(previous);
  for (const change of incoming) {
    const key = outgoingKey(change);
    const prior = next.get(key);
    if (!prior || (prior.cursor <= change.cursor && !prior.returned)) {
      next.set(key, {
        ...change,
        // Confirmation never undoes a known exception; later projections can supply its location.
        exception: change.returned ? undefined : (change.exception ?? prior?.exception),
        placement: prior?.placement ?? change.placement,
        target_cursor: change.target_cursor ?? prior?.target_cursor,
        acceptedAt: change.acceptedAt ?? prior?.acceptedAt,
      });
    }
  }
  return next;
}

/** Applies the same attempt-wide rule to stream updates and bounded read evidence. */
export function reconcileOutgoingRows(
  rows: List<Activity>,
  changes: ReadonlyMap<string, OutgoingChange>,
  controls?: Controls,
) {
  let queued: Set<number> | undefined;
  const returned = new Set<number>();
  for (const { outgoing } of rows) {
    if (
      outgoing?.origin === 'ordinary' &&
      outgoing.message_id !== undefined &&
      outgoing.queue_revision !== undefined &&
      (controls?.queue_revision ?? 0) > outgoing.queue_revision
    ) {
      queued ??= new Set(controls?.queue.map((item) => item.id));
      if (queued.has(outgoing.message_id)) returned.add(outgoing.attempt_id);
    }
  }
  return rows.flatMap((row) => {
    const item = row.outgoing;
    if (!item) return [row];
    const change = changes.get(outgoingKey(item));
    if (
      (item.origin === 'ordinary' && returned.has(item.attempt_id)) ||
      (change?.returned &&
        (change.queue_revision === undefined ||
          (controls?.queue_revision ?? 0) >= change.queue_revision))
    )
      return [];
    if (!change || (!change.exception && !change.confirmed)) return [row];
    if (
      item.pending_delivery !== true &&
      (!change.exception || item.exception === change.exception)
    )
      return [row];
    return [
      {
        ...row,
        outgoing: {
          ...item,
          pending_delivery: false,
          exception: change.exception ?? item.exception,
        },
      },
    ];
  });
}

/** A pending ordinary placement needs positive repair when transport continuity is lost. */
export function unsettledOutgoing(row: Activity) {
  return row.outgoing?.origin === 'ordinary' && row.outgoing.pending_delivery === true;
}

/** Retains delivery diagnostics separately from launch and reply diagnostics. */
export function ordinaryExceptions(state: TaskState) {
  const result = new Map<number, NonNullable<OutgoingChange['exception']>>();
  for (const change of state.outgoingChanges.values()) {
    if (change.origin === 'ordinary' && change.exception)
      result.set(change.attempt_id, change.exception);
  }
  for (const { outgoing } of state.timeline) {
    if (outgoing?.origin === 'ordinary' && outgoing.exception)
      result.set(outgoing.attempt_id, outgoing.exception);
  }
  return result;
}

/** A message owns only the delivery error of its own ordinary attempt, not a reply failure. */
export function outgoingOwnsFailure(state: TaskState, chat?: Chat) {
  const attempt = chat?.attempt_id;
  const status = chat?.delivery === 'refused' ? 'not_delivered' : chat?.delivery;
  if (!attempt || !status || chat.controls?.compacting) return false;
  const exception = ordinaryExceptions(state).get(attempt);
  return exception?.status === status && (!chat.error || exception.diagnostic === chat.error);
}
