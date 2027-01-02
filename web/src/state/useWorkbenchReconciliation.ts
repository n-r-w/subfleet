import { useQueryClient } from '@tanstack/react-query';
import { useCallback, useEffect, useRef } from 'react';
import type { Receipt } from '../api/types';
import { hasAdmission, projectedAdmission } from './outgoingProjection';
import { nextReadSequence } from './readSequence';
import type { TaskState } from './taskHistory';
import {
  failures,
  keyOf,
  type Local,
  type Operation,
  operationOwner,
  queueEdit,
  steeringEditKey,
  withoutFailedSource,
} from './workbenchJournal';
import type { WorkbenchJournalStore } from './workbenchJournalStore';

// Settles the same journal operations from POST results, polling and selected task evidence.
export function useWorkbenchReconciliation(
  store: WorkbenchJournalStore,
  pendingEntries: Local['pending'],
  snapshot: TaskState | undefined,
  report: (key: string, error?: Error) => void,
) {
  const client = useQueryClient();
  const save = store.save;
  const admissionReads = useRef(new WeakMap<Operation, number>());

  const reconcile = useCallback(
    (op: Operation, receipt: Receipt) => {
      const { intent } = op;
      const key = keyOf(intent);
      const state = store.getLocal();
      if (state.pending[op.id] !== op) return;
      if (intent.kind === 'stop') {
        const pending = { ...state.pending };
        delete pending[op.id];
        client.setQueryData(['stopReceipt', op.id], receipt);
        report(key);
        void save({
          ...state,
          pending,
          stops: { ...state.stops, [key]: { id: op.id, generation: intent.generation } },
        });
        void client.invalidateQueries({ queryKey: ['stopScope', intent.task] });
        void client.invalidateQueries({ queryKey: ['task', intent.task] });
        void client.invalidateQueries({ queryKey: ['tasks'] });
        return;
      }
      const pending = { ...state.pending };
      const drafts = { ...state.drafts };
      const edits = { ...state.edits };
      if (hasAdmission(op, receipt)) {
        const admitted = { ...op, error: undefined, receipt };
        pending[op.id] = admitted;
        admissionReads.current.set(admitted, nextReadSequence());
        if (op.source && drafts[key] === op.source) delete drafts[key];
        save(
          { ...state, pending, drafts, failed: withoutFailedSource(state.failed, key, op.source) },
          true,
        );
        report(key);
        void client.invalidateQueries({ queryKey: ['task', receipt.task_id] });
        void client.invalidateQueries({ queryKey: ['tasks'] });
        return;
      }
      const accepted = receipt.delivery === 'acknowledged';
      const waiting =
        receipt.disposition === 'admitted' &&
        !accepted &&
        ['send', 'resume', 'steer', 'command', 'compact'].includes(intent.kind);
      if (waiting) pending[op.id] = { ...op, receipt };
      else delete pending[op.id];
      const failed = waiting
        ? state.failed
        : failures(
            state,
            key,
            { ...op, receipt, error: undefined },
            receipt.disposition === 'failed' || receipt.disposition === 'uncertain',
          );
      // References survive a structured clone of the journal. Never erase
      // later typing, even a cancel/reopen of the same item with identical text.
      if (accepted || receipt.disposition === 'completed' || waiting) {
        if (intent.kind === 'pause' && receipt.disposition === 'completed') {
          edits[key] = queueEdit(
            { ...intent.item, revision: receipt.revision ?? intent.item.revision },
            intent.owner ?? op.id,
            intent.beforePause,
          );
        } else if (intent.kind === 'hold_steer' && receipt.disposition === 'completed') {
          const item = intent.item;
          edits[steeringEditKey(key)] = {
            ...queueEdit(
              {
                ...item,
                id: item.admission_cursor,
                revision: receipt.revision ?? item.edit_revision,
              },
              intent.owner ?? op.id,
              intent.beforeHold,
            ),
            target: item.operation_id,
          };
        } else if (
          (intent.kind === 'save_steer' || intent.kind === 'cancel_steer') &&
          edits[steeringEditKey(key)] === op.source
        ) {
          delete edits[steeringEditKey(key)];
        } else if (
          (intent.kind === 'edit' || intent.kind === 'cancel_edit') &&
          edits[key] === op.source
        )
          delete edits[key];
        else if (op.source && drafts[key] === op.source) delete drafts[key];
      }
      report(key);
      save(
        {
          ...state,
          pending,
          drafts,
          edits,
          failed,
          created: intent.kind === 'create' ? receipt.task_id : state.created,
        },
        true,
      );
      if (!op.receipt || !waiting) {
        void client.invalidateQueries({ queryKey: ['task', receipt.task_id] });
        void client.invalidateQueries({ queryKey: ['tasks'] });
      }
    },
    [client, save, report, store],
  );

  // A pinned server representation can arrive before the first receipt.
  useEffect(() => {
    if (!snapshot) return;
    const state = store.getLocal();
    const pending = { ...state.pending };
    const drafts = { ...state.drafts };
    let changed = false;
    let failed = state.failed;
    for (const op of Object.values(pendingEntries)) {
      if (
        state.pending[op.id] !== op ||
        !['send', 'queue', 'steer'].includes(op.intent.kind) ||
        operationOwner(op) !== snapshot.task.id
      )
        continue;
      const receipt = op.receipt;
      const pinned =
        receipt &&
        hasAdmission(op, receipt) &&
        snapshot.metadataSeq > (admissionReads.current.get(op) ?? 0) &&
        (receipt.queue_revision === undefined ||
          (snapshot.chat?.controls?.queue_revision ?? 0) >= receipt.queue_revision) &&
        snapshot.snapshotCursor >=
          Math.max(receipt.admission_cursor ?? 0, receipt.placement_cursor ?? 0);
      if (!projectedAdmission(snapshot, op) && !pinned) continue;
      if (op.source && drafts[snapshot.task.id] === op.source) delete drafts[snapshot.task.id];
      failed = withoutFailedSource(failed, snapshot.task.id, op.source);
      delete pending[op.id];
      changed = true;
    }
    if (changed) save({ ...state, pending, drafts, failed }, true);
  }, [snapshot, pendingEntries, store, save]);

  // A committed instruction can precede the terminal receipt by minutes.
  useEffect(() => {
    if (snapshot?.chat?.delivery !== 'acknowledged') return;
    const id = snapshot.task.id;
    for (const op of Object.values(pendingEntries)) {
      if (
        keyOf(op.intent) === id &&
        op.receipt &&
        !hasAdmission(op, op.receipt) &&
        op.receipt.attempt_id === snapshot.chat.attempt_id &&
        (op.intent.kind === 'send' || op.intent.kind === 'resume')
      )
        reconcile(op, { ...op.receipt, delivery: 'acknowledged' });
    }
  }, [snapshot, pendingEntries, reconcile]);

  return reconcile;
}
