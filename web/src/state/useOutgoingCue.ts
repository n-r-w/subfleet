import { useCallback, useEffect, useEffectEvent, useRef, useState } from 'react';
import { fetchReceipt, fetchSteering } from '../api/client';
import type { SteeringItem } from '../api/types';
import { outgoingExceptionKey, outgoingKey } from './outgoing';
import type { TaskState } from './taskHistory';

/** A known delivery problem, with a durable identity and whichever location is currently known. */
interface Target {
  /** Identity for local visibility acknowledgement. */
  key: string;
  /** An ordinary placement or posted correction coordinate. */
  placement?: number;
  /** The correction identity used to recheck its place after a stream gap. */
  operation?: string;
}

/** Provides a cue for the open chat only, without modifying unread state or following. */
export function useOutgoingCue(
  state: TaskState | undefined,
  steering: readonly SteeringItem[],
  jump?: (cursor: number, signal: AbortSignal) => Promise<unknown>,
) {
  const task = state?.task.id;
  const [observed, setObserved] = useState<{ task?: string; ids: ReadonlySet<string> }>({
    ids: new Set(),
  });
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
  const seen = useCallback(
    (key: string, group = key) => {
      setObserved((old) =>
        old.task === task && old.ids.has(key)
          ? old
          : { task, ids: new Set(old.task === task ? [...old.ids, key, group] : [key, group]) },
      );
    },
    [task],
  );
  useEffect(
    () => () => {
      if (active.current && active.current.task === task) {
        active.current.controller.abort();
        active.current = undefined;
      }
    },
    [task],
  );
  const targets = new Map<string, Target>();
  for (const [key, change] of state?.outgoingChanges ?? []) {
    if (!change.exception || change.returned) continue;
    targets.set(key, {
      key,
      operation: change.operation_id,
      placement:
        change.placement ?? (change.origin === 'ordinary' ? change.target_cursor : undefined),
    });
  }
  for (const item of steering) {
    if (!item.exception) continue;
    const key = outgoingKey({ ...item, origin: 'steer' });
    targets.set(key, { key, operation: item.operation_id });
  }
  for (const row of [...(state?.timeline ?? []), ...(state?.outgoingTransfers ?? [])]) {
    if (!row.outgoing?.exception) continue;
    targets.delete(outgoingKey(row.outgoing));
    const key = outgoingExceptionKey(row.outgoing);
    targets.set(key, { key, placement: row.cursor, operation: row.outgoing.operation_id });
  }
  const target = [...targets.values()].find(
    ({ key }) => observed.task !== task || !observed.ids.has(key),
  );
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
      const receipt = await fetchReceipt(operation, signal);
      if (receipt.disposition === 'withdrawn') {
        seen(next.key);
        return;
      }
      if (receipt.placement_cursor) {
        await jump(receipt.placement_cursor, signal);
        return;
      }
      if (!receipt.admission_cursor) return;
      const page = await fetchSteering(task, receipt.admission_cursor - 1, signal);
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
    if (!next || (observed.task === task && observed.ids.has(next.key))) return;
    void locate(next, false);
  });
  const requestedOperation = requested?.operation;
  useEffect(() => {
    if (!moved || !requestedOperation || busy) return;
    setReveal(undefined);
    resolveMove(requestedOperation);
  }, [moved, requestedOperation, busy]);
  return { target, locate, requested, item, seen, busy, error };
}
