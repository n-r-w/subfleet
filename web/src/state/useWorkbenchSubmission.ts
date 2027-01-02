import { useQueryClient } from '@tanstack/react-query';
import { useRef } from 'react';
import { ApiError, submit } from '../api/client';
import { type Intent, isMessageIntent, type Receipt } from '../api/types';
import {
  blocking,
  blocksOpen,
  failures,
  keyOf,
  type Operation,
  randomId,
  steeringEditKey,
} from './workbenchJournal';
import type { WorkbenchJournalStore } from './workbenchJournalStore';

// Guidance for a pause rejected because the queue changed.
const pauseConflict =
  'This message changed, was already sent, or the queue is being edited elsewhere. Check the queue.';

// Reserves each operation durably before dispatch and shares in-flight identities with polling.
export function useWorkbenchSubmission(
  store: WorkbenchJournalStore,
  live: boolean,
  report: (key: string, error?: Error) => void,
  reconcile: (op: Operation, receipt: Receipt) => void,
) {
  const client = useQueryClient();
  const sending = useRef(new Set<Operation>());
  const save = store.save;

  async function run(intent: Intent, retry?: Operation) {
    const key = keyOf(intent);
    const state = store.getLocal();
    const existing = blocking(state, key);
    const reopening = intent.kind === 'open' && !retry && !blocksOpen(existing);
    if (
      !live ||
      !store.getCold().ready ||
      store.getCold().storageError ||
      (!reopening && existing !== retry) ||
      (retry && (sending.current.has(retry) || store.dispatchGate(retry)))
    )
      return;
    const source = retry
      ? retry.source
      : intent.kind === 'edit' || intent.kind === 'cancel_edit'
        ? state.edits[key]
        : intent.kind === 'save_steer' || intent.kind === 'cancel_steer'
          ? state.edits[steeringEditKey(key)]
          : isMessageIntent(intent) || (intent.kind === 'compact' && intent.fromDraft === true)
            ? state.drafts[key]
            : undefined;
    const op: Operation = { id: retry?.id ?? randomId(), intent, source };
    report(key);
    try {
      if (!(await store.reserve(op, retry)) || store.getLocal().pending[op.id] !== op) return;
      // The persisted operation owns the upload order even if the editor changed while waiting.
      const files = (op.source?.images ?? []).flatMap((part) =>
        'file' in part ? [part.file] : [],
      );
      sending.current.add(op);
      const dispatched = submit(intent, op.id, files);
      store.finishReservation(op);
      const receipt = await dispatched;
      if (store.getLocal().pending[op.id] !== op) return;
      reconcile(op, receipt);
      return receipt;
    } catch (error) {
      const state = store.getLocal();
      if (state.pending[op.id] !== op) return;
      const pending = { ...state.pending };
      let edits = state.edits;
      let failed = state.failed;
      if (error instanceof ApiError && (error.status === 400 || error.status === 409)) {
        delete pending[op.id];
        if (intent.kind === 'stop') {
          report(key, error);
          void client.invalidateQueries({ queryKey: ['stopScope', intent.task] });
        } else if (
          (intent.kind === 'cancel_edit' || intent.kind === 'cancel_steer') &&
          error.status === 409
        ) {
          // A revoked hold cannot be released. Honor the discard locally and refresh recovery.
          const editKey = intent.kind === 'cancel_steer' ? steeringEditKey(key) : key;
          if (state.edits[editKey] === op.source) {
            edits = { ...state.edits };
            delete edits[editKey];
          }
          report(key, error);
        } else if (intent.kind === 'pause' && error.status === 409)
          report(
            key,
            new Error(pauseConflict, {
              cause: error,
            }),
          );
        else if (
          intent.kind === 'hold_steer' ||
          intent.kind === 'withdraw_steer' ||
          intent.kind === 'save_steer'
        )
          report(key, error);
        else if (op.source) failed = failures(state, key, { ...op, error: error.message }, true);
        else report(key, error);
        void client.invalidateQueries({
          queryKey: ['task', intent.kind === 'stop' ? intent.task : key],
        });
      } else pending[op.id] = { ...op, error: String(error) };
      save({ ...state, edits, pending, failed }, pending[op.id] === undefined);
    } finally {
      store.finishReservation(op);
      sending.current.delete(op);
    }
  }

  return { run, sending };
}
