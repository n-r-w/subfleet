import { type RefObject, useEffect, useEffectEvent } from 'react';
import { ApiError, fetchReceipt, fetchTask } from '../api/client';
import type { Chat, Receipt } from '../api/types';
import { hasAdmission } from './outgoingProjection';
import { keyOf, type Local, type Operation, operationOwner } from './workbenchJournal';
import type { WorkbenchJournalStore } from './workbenchJournalStore';

// Preserve API error details when displaying a receipt or owner read failure.
function pollingError(error: unknown): Error {
  return error instanceof Error ? error : new Error(String(error));
}

// Polls outstanding journal entries and reconciles confirmed deletions of known owners.
export function useReceiptPolling({
  live,
  pending,
  task,
  attemptSnapshot,
  store,
  sending,
  reconcile,
  report,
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
  /** Surfaces task or receipt errors to the operator. */
  report: (key: string, error?: Error) => void;
  onDeleted: (ids: string[]) => void;
}) {
  // Returns whether the current entry still needs polling after an authoritative read.
  const check = useEffectEvent(async (op: Operation, signal: AbortSignal) => {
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
      const key = keyOf(op.intent);
      if (error instanceof ApiError && error.status === 404) {
        const owner = operationOwner(op);
        if (owner !== undefined) {
          // A receipt can disappear with its owner; archived owners are still readable.
          try {
            await fetchTask(owner, {}, signal);
            if (stale()) return false;
            report(key);
          } catch (taskError) {
            if (stale()) return false;
            if (taskError instanceof ApiError && taskError.status === 404) {
              report(key);
              onDeleted([owner]);
              return false;
            }
            report(key, pollingError(taskError));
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
      } else report(key, pollingError(error));
    }
    return true;
  });

  useEffect(() => {
    if (!live) {
      // Reconcile on reconnect even if a POST is still hung on the old connection.
      sending.current.clear();
      return;
    }
    if (!Object.keys(pending).length) return;
    const controller = new AbortController();
    const timers = new Map<string, ReturnType<typeof setTimeout>>();
    async function poll(op: Operation) {
      if (!(await check(op, controller.signal)) || controller.signal.aborted) return;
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
}
