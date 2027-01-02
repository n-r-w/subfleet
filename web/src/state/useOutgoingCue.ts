import { useCallback, useEffect, useEffectEvent, useRef, useState } from 'react';
import { ApiError, fetchReceipt, fetchSteering } from '../api/client';
import type { SteeringItem } from '../api/types';
import { type OutgoingChange, outgoingExceptionKey, outgoingKey } from './outgoing';
import type { TaskState } from './taskHistory';
import { useStoredValue } from './usePreference';

/** Explicit dismissals belong to one chat in this browser, independent of unread markers. */
const dismissalPrefix = 'subfleet:dismissed-delivery:';
/** A chat starts with no dismissed failures. */
const noDismissals: ReadonlySet<string> = new Set();

/** Restores only failure identities, never message bodies or diagnostics. */
function readDismissals(raw: string): ReadonlySet<string> {
  const keys = JSON.parse(raw);
  return Array.isArray(keys) ? new Set(keys) : noDismissals;
}

/** A known delivery problem, with a durable identity and whichever location is currently known. */
interface Target {
  /** Identity for local visibility acknowledgement. */
  key: string;
  /** An ordinary placement or posted correction coordinate. */
  placement?: number;
  /** The correction identity used to recheck its place after a stream gap. */
  operation?: string;
  /** Original admission coordinate when the correction may still be in Steering. */
  admission?: number;
  /** Operator-facing delivery outcome. */
  status: NonNullable<OutgoingChange['exception']>['status'];
  /** Original acceptance time, if known. */
  at?: string;
  /** Shared attempt evidence for a posted ordinary row. */
  group?: string;
}

/** Pending controls and outstanding lookup work scoped to the currently open task. */
interface CutRecovery {
  /** Open task owning this recovery. */
  task: string;
  /** Retires reads and queued batches when leaving the task. */
  controller: AbortController;
  /** Pending corrections visible before the next accepted cut. */
  pending: readonly SteeringItem[];
  /** Previously missing corrections whose receipt read failed transiently and should retry on later cuts. */
  retrying: Map<string, SteeringItem>;
  /** Last skipped cut considered for lookup. */
  cut?: TaskState['skippedCut'];
  /** Serializes batches across successive resets. */
  reads: Promise<void>;
}

/** Keeps skipped-cut receipt reads bounded even for a long Steering list. */
const receiptBatchSize = 4;

/** Result of checking one missing correction after a skipped cut. */
type ExceptionRead =
  { kind: 'found'; target: Target } | { kind: 'resolved' } | { kind: 'retry'; item: SteeringItem };

/** Looks up only previously observed corrections; absence or read error is never delivery evidence. */
async function readException(item: SteeringItem, signal: AbortSignal): Promise<ExceptionRead> {
  try {
    const receipt = await fetchReceipt(item.operation_id, signal);
    if (receipt.disposition !== 'failed' && receipt.disposition !== 'uncertain')
      return { kind: 'resolved' };
    return {
      kind: 'found',
      target: {
        key: outgoingKey({ ...item, origin: 'steer' }),
        operation: item.operation_id,
        placement: receipt.placement_cursor,
        admission: receipt.admission_cursor ?? item.admission_cursor,
        status: receipt.disposition === 'failed' ? 'not_delivered' : 'uncertain',
        at: receipt.accepted_at ?? item.accepted_at,
      },
    };
  } catch (error) {
    // Missing receipts are terminal; transient transport or server errors retry on a later cut.
    if (signal.aborted || (error instanceof ApiError && error.status === 404))
      return { kind: 'resolved' };
    return { kind: 'retry', item };
  }
}

/** The task-keyed timeline knows the chat identity even before its history loads. */
export function useOutgoingCue(
  task: string,
  state: TaskState | undefined,
  steering: readonly SteeringItem[],
  jump?: (cursor: number, signal: AbortSignal) => Promise<unknown>,
) {
  const [dismissed, saveDismissals] = useStoredValue(
    dismissalPrefix + task,
    noDismissals,
    readDismissals,
    (keys) => JSON.stringify([...keys]),
    true,
  );
  const [observed, setObserved] = useState<ReadonlySet<string>>(() => new Set());
  const [reveal, setReveal] = useState<{
    task: string;
    operation: string;
    item?: SteeringItem;
    revision?: number;
  }>();
  const [feedback, setFeedback] = useState<{ task: string; busy: boolean; error?: string }>();
  const busy = feedback?.task === task && !!feedback?.busy;
  const error = feedback?.task === task ? feedback?.error : undefined;
  const active = useRef<{ task: string; controller: AbortController }>(undefined);
  const seen = useCallback((key: string, group = key) => {
    setObserved((old) => (old.has(key) ? old : new Set([...old, key, group])));
  }, []);
  useEffect(
    () => () => {
      if (active.current && active.current.task === task) {
        active.current.controller.abort();
        active.current = undefined;
      }
    },
    [task],
  );
  const [recovered, setRecovered] = useState<{ task: string; targets: readonly Target[] }>();
  const recovery = useRef<CutRecovery>(undefined);
  useEffect(() => {
    if (!task) return;
    const controller = new AbortController();
    recovery.current = {
      task,
      controller,
      pending: [],
      retrying: new Map(),
      reads: Promise.resolve(),
    };
    return () => controller.abort();
  }, [task]);
  const cut = state?.skippedCut;
  useEffect(() => {
    const job = recovery.current;
    if (!job || job.task !== task) return;
    const { pending, cut: previous } = job;
    job.pending = steering.filter((item) => !item.exception);
    for (const item of steering) job.retrying.delete(item.operation_id);
    job.cut = cut;
    if (!cut || cut === previous) return;
    // Retry older missing rows, preferring the previous cut's preview for any overlap.
    const candidates = new Map(job.retrying);
    job.retrying.clear();
    for (const item of pending) candidates.set(item.operation_id, item);
    const missing = [...candidates.values()].filter((item) => !cut.has(item.operation_id));
    if (!missing.length) return;
    const { signal } = job.controller;
    job.reads = job.reads.then(async () => {
      for (let i = 0; i < missing.length && !signal.aborted; i += receiptBatchSize) {
        const results = await Promise.all(
          missing.slice(i, i + receiptBatchSize).map((item) => readException(item, signal)),
        );
        if (signal.aborted) return;
        const found: Target[] = [];
        for (const outcome of results) {
          if (outcome.kind === 'found') found.push(outcome.target);
          else if (outcome.kind === 'retry')
            job.retrying.set(outcome.item.operation_id, outcome.item);
        }
        if (found.length)
          setRecovered((old) => ({
            task: job.task,
            targets: [...(old?.task === job.task ? old.targets : []), ...found],
          }));
      }
    });
  }, [cut, steering, task]);
  const targets = new Map<string, Target>();
  if (recovered?.task === task) {
    for (const target of recovered?.targets ?? []) targets.set(target.key, target);
  }
  for (const [key, change] of state?.outgoingChanges ?? []) {
    if (!change.exception || change.returned) continue;
    targets.set(key, {
      key,
      ...targets.get(key),
      operation: change.operation_id,
      status: change.exception.status,
      at: change.acceptedAt ?? targets.get(key)?.at,
      placement:
        change.placement ??
        (change.origin === 'ordinary' ? change.target_cursor : targets.get(key)?.placement),
    });
  }
  for (const item of steering) {
    if (!item.exception) continue;
    const key = outgoingKey({ ...item, origin: 'steer' });
    if (!targets.get(key)?.placement)
      targets.set(key, {
        key,
        operation: item.operation_id,
        status: item.exception.status,
        at: item.accepted_at,
      });
  }
  // A posted row gives the exact jump target and supersedes its attempt or pending target.
  for (const row of [...(state?.timeline ?? []), ...(state?.outgoingTransfers ?? [])]) {
    if (!row.outgoing?.exception) continue;
    targets.delete(outgoingKey(row.outgoing));
    const key = outgoingExceptionKey(row.outgoing);
    targets.set(key, {
      key,
      group: outgoingKey(row.outgoing),
      placement: row.cursor,
      operation: row.outgoing.operation_id,
      status: row.outgoing.exception.status,
      at: row.outgoing.accepted_at,
    });
  }
  // Visibility is row-specific. Explicit dismissal follows the failure from its change to history.
  function unacknowledged({ key, group }: Target) {
    return !observed.has(key) && !dismissed.has(group ?? key);
  }
  const target = [...targets.values()].find(unacknowledged);
  const pinned = state?.chat?.controls?.steering_revision;
  const latest = useRef({ steering, pinned });
  latest.current = { steering, pinned };
  async function locate(next = target, allowPending = true) {
    if (!task || !next || !jump || active.current) return;
    const controller = new AbortController();
    const { signal } = controller;
    active.current = { task, controller };
    setFeedback({ task, busy: true });
    try {
      if (next.placement) {
        await jump(next.placement, signal);
        return;
      }
      if (!next.operation) return;
      const operation = next.operation;
      if (allowPending && latest.current.steering.some((item) => item.operation_id === operation)) {
        setReveal({ task, operation });
        return;
      }
      const receipt =
        next.admission === undefined ? await fetchReceipt(operation, signal) : undefined;
      if (receipt?.disposition === 'withdrawn') {
        seen(next.key);
        return;
      }
      if (receipt?.placement_cursor) {
        await jump(receipt.placement_cursor, signal);
        return;
      }
      const admission = receipt?.admission_cursor ?? next.admission;
      if (!admission) return;
      const page = await fetchSteering(task, admission - 1, signal);
      const item =
        page.steering_revision === latest.current.pinned &&
        page.items.find((candidate) => candidate.operation_id === operation);
      if (item) {
        setReveal({ task, operation, item, revision: page.steering_revision });
        return;
      }
      // A transfer can commit after lookup and before the continuation read.
      const moved = await fetchReceipt(operation, signal);
      if (moved.placement_cursor) await jump(moved.placement_cursor, signal);
      else if (moved.disposition === 'withdrawn') seen(next.key);
      else throw new Error('The correction moved while opening it. Try again.');
    } catch (cause) {
      if (!signal.aborted)
        setFeedback({
          task,
          busy: false,
          error: cause instanceof Error ? cause.message : String(cause),
        });
    } finally {
      if (active.current?.controller === controller) {
        active.current = undefined;
        setFeedback((previous) =>
          previous?.task === task && previous.busy ? { task, busy: false } : previous,
        );
      }
    }
  }
  const requested = reveal?.task === task ? reveal : undefined;
  const item = requested?.revision === pinned ? requested?.item : undefined;
  const moved =
    requested && !item && !steering.some((row) => row.operation_id === requested.operation);
  const resolveMove = useEffectEvent((operation: string) => {
    const next = [...targets.values()].find((entry) => entry.operation === operation);
    if (!next || !unacknowledged(next)) return;
    void locate(next, false);
  });
  const requestedOperation = requested?.operation;
  useEffect(() => {
    if (!moved || !requestedOperation || busy) return;
    setReveal(undefined);
    resolveMove(requestedOperation);
  }, [moved, requestedOperation, busy]);
  function dismiss() {
    if (!target) return;
    active.current?.controller.abort();
    active.current = undefined;
    setFeedback(undefined);
    setReveal(undefined);
    saveDismissals(new Set([...dismissed, target.group ?? target.key]));
  }
  return { target, locate, requested, item, seen, dismiss, busy, error };
}
