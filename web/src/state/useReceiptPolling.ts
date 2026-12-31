import { type RefObject, useEffect, useEffectEvent, useRef, useState } from 'react';
import { ApiError, fetchReceipt, fetchTask } from '../api/client';
import type { Chat, Receipt } from '../api/types';
import { hasAdmission } from './outgoingProjection';
import { type Local, type Operation, operationOwner } from './workbenchJournal';
import type { WorkbenchJournalStore } from './workbenchJournalStore';

// Polls outstanding journal entries and reconciles confirmed deletions of known owners.
export function useReceiptPolling({
  live,
  pending,
  task,
  attemptSnapshot,
  store,
  sending,
  reconcile,
  onDeleted,
}: {
  live: boolean;
  pending: Local['pending'];
  // Selected task ID scoping attemptSnapshot to matching pending entries.
  task?: string;
  // Selected attempt's snapshot evidence, not an operation result.
  attemptSnapshot?: Pick<Chat, 'attempt_id' | 'status' | 'delivery'>;
  /** Authoritative journal, including reservations that have not yet dispatched. */
  store: WorkbenchJournalStore;
  /** POSTs on the current live connection. */
  sending: RefObject<Set<Operation>>;
  /** Applies a receipt only to the same current operation. */
  reconcile: (op: Operation, receipt: Receipt) => void;
  onDeleted: (ids: string[]) => void;
}) {
  const [unavailable, setUnavailable] = useState<Record<string, Error>>({});
  // A failed probe is not a failed command. Keep it separate from the operation journal.
  function record(op: Operation, error?: Error) {
    setUnavailable((previous) => {
      if (!error && !previous[op.id]) return previous;
      const next = { ...previous };
      if (error) next[op.id] = error;
      else delete next[op.id];
      return next;
    });
  }
  const polling = useRef<AbortSignal>(undefined);
  const [retrying, setRetrying] = useState(false);
  function failed(op: Operation, reason: unknown) {
    const error = reason instanceof Error ? reason : new Error(String(reason));
    record(op, error);
    return error;
  }
  // Errors keep the original command pending. Only a confirmed result can settle it.
  async function check(op: Operation, signal: AbortSignal) {
    const stale = () => signal.aborted || store.getLocal().pending[op.id] !== op;
    if (stale() || (op.receipt && hasAdmission(op, op.receipt))) return false;
    // Disconnect may release dispatched POSTs for recovery, but cannot supersede initial dispatch.
    const gate = store.dispatchGate(op);
    if (gate) await gate;
    if (stale()) return false;
    if (sending.current.has(op)) return true;
    try {
      const receipt = await fetchReceipt(op.id, signal);
      if (stale()) return false;
      record(op);
      if (
        !op.receipt ||
        receipt.disposition !== 'admitted' ||
        receipt.delivery === 'acknowledged'
      ) {
        reconcile(op, receipt);
        return false;
      }
    } catch (error) {
      if (stale()) return false;
      if (error instanceof ApiError && error.status === 404) {
        const owner = operationOwner(op);
        if (owner !== undefined) {
          // A receipt can disappear with its owner; archived owners are still readable.
          try {
            await fetchTask(owner, {}, signal);
            if (stale()) return false;
            record(op);
          } catch (taskError) {
            if (stale()) return false;
            if (taskError instanceof ApiError && taskError.status === 404) {
              record(op);
              onDeleted([owner]);
              return false;
            }
            return failed(op, taskError);
          }
        }
        // Without a receipt the original POST may still arrive, even after a 404.
        const state = store.getLocal();
        if (!op.error && !op.receipt && state.pending[op.id] === op) {
          store.save({
            ...state,
            pending: { ...state.pending, [op.id]: { ...op, error: 'Receipt not found yet.' } },
          });
          return false;
        }
      } else return failed(op, error);
    }
    return true;
  }
  const pollOnce = useEffectEvent(check);

  useEffect(() => {
    if (!live) {
      // Reconcile on reconnect even if a POST is still hung on the old connection.
      sending.current.clear();
      return;
    }
    if (!Object.keys(pending).length) return;
    const controller = new AbortController();
    polling.current = controller.signal;
    const timers = new Map<string, ReturnType<typeof setTimeout>>();
    async function poll(op: Operation) {
      if (!(await pollOnce(op, controller.signal)) || controller.signal.aborted) return;
      timers.set(
        op.id,
        setTimeout(() => void poll(op), op.receipt ? 3000 : 1500),
      );
    }
    for (const op of Object.values(pending)) void poll(op);
    return () => {
      controller.abort();
      for (const timer of timers.values()) clearTimeout(timer);
    };
  }, [live, pending, sending]);

  const checkSettledAttempt = useEffectEvent(
    (task: string, attempt: number, signal: AbortSignal) => {
      for (const op of Object.values(store.getLocal().pending)) {
        const { intent } = op;
        // Daemon recovery can rebind the same attempt to a different handle epoch.
        if (
          (intent.kind === 'send' || intent.kind === 'resume') &&
          intent.task === task &&
          op.receipt?.attempt_id === attempt
        )
          void check(op, signal);
      }
    },
  );
  const { attempt_id: attempt, status, delivery } = attemptSnapshot ?? {};
  useEffect(() => {
    if (!live || task === undefined || attempt === undefined) return;
    if (
      status !== 'failed' &&
      delivery !== 'refused' &&
      delivery !== 'uncertain' &&
      delivery !== 'canceled'
    )
      return;
    // Only a new settled state prompts a check. If still admitted, normal polling continues.
    const controller = new AbortController();
    checkSettledAttempt(task, attempt, controller.signal);
    return () => controller.abort();
  }, [live, task, attempt, status, delivery]);
  const id = Object.keys(unavailable).find((id) => pending[id]);
  const op = id && pending[id];
  if (!op) return;
  return {
    error: unavailable[op.id],
    data: op.receipt,
    isFetching: retrying,
    refetch: async () => {
      const signal = polling.current;
      if (!signal || signal.aborted) return { error: null };
      setRetrying(true);
      try {
        const result = await check(op, signal);
        return { error: result instanceof Error ? result : null };
      } finally {
        setRetrying(false);
      }
    },
  };
}
