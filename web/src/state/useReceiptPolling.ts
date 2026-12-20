import { type RefObject, useEffect, useEffectEvent } from 'react';
import { ApiError, fetchReceipt, fetchTask } from '../api/client';
import type { Receipt } from '../api/types';
import { keyOf, type Local, type Operation, operationOwner } from './workbenchJournal';

// Preserve API error details when displaying a receipt or owner read failure.
function pollingError(error: unknown): Error {
  return error instanceof Error ? error : new Error(String(error));
}

// Polls outstanding journal entries and reconciles confirmed deletions of known owners.
export function useReceiptPolling({
  live,
  pending,
  current,
  sending,
  reconcile,
  report,
  save,
  onDeleted,
}: {
  live: boolean;
  pending: Local['pending'];
  current: RefObject<Local>;
  sending: RefObject<Set<string>>;
  reconcile: (op: Operation, receipt: Receipt) => void;
  report: (key: string, error?: Error) => void;
  save: (state: Local) => Promise<boolean>;
  onDeleted: (ids: string[]) => void;
}) {
  const reconcileDeleted = useEffectEvent(onDeleted);
  useEffect(() => {
    if (!live) {
      // Reconcile on reconnect even if a POST is still hung on the old connection.
      sending.current.clear();
      return;
    }
    if (!Object.keys(pending).length) return;
    const controller = new AbortController();
    const timers = new Map<string, ReturnType<typeof setTimeout>>();
    async function check(op: Operation) {
      if (controller.signal.aborted) return;
      if (!sending.current.has(op.id)) {
        try {
          const receipt = await fetchReceipt(op.id, controller.signal);
          if (controller.signal.aborted) return;
          if (
            !op.receipt ||
            receipt.disposition !== 'admitted' ||
            receipt.delivery === 'acknowledged'
          ) {
            reconcile(op, receipt);
            return;
          }
        } catch (error) {
          if (controller.signal.aborted || current.current.pending[op.id] !== op) return;
          const key = keyOf(op.intent);
          if (error instanceof ApiError && error.status === 404) {
            const owner = operationOwner(op);
            if (owner !== undefined) {
              // A receipt can disappear with its owner; archived owners are still readable.
              try {
                await fetchTask(owner, undefined, controller.signal);
                if (controller.signal.aborted || current.current.pending[op.id] !== op) return;
                report(key);
              } catch (taskError) {
                if (controller.signal.aborted || current.current.pending[op.id] !== op) return;
                if (taskError instanceof ApiError && taskError.status === 404) {
                  report(key);
                  reconcileDeleted([owner]);
                  return;
                }
                report(key, pollingError(taskError));
              }
            }
            // Without a receipt the original POST may still arrive, even after a 404.
            const state = current.current;
            if (!op.error && !op.receipt && state.pending[op.id] === op) {
              void save({
                ...state,
                pending: { ...state.pending, [op.id]: { ...op, error: 'Receipt not found yet.' } },
              });
              return;
            }
          } else report(key, pollingError(error));
        }
      }
      timers.set(
        op.id,
        setTimeout(() => void check(op), op.receipt ? 3000 : 1500),
      );
    }
    for (const op of Object.values(pending)) void check(op);
    return () => {
      controller.abort();
      for (const timer of timers.values()) clearTimeout(timer);
    };
  }, [current, live, pending, reconcile, report, save, sending]);
}
