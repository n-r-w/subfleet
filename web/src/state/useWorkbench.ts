import { useQueryClient } from '@tanstack/react-query';
import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react';
import { ApiError, fetchOriginalImage, submit } from '../api/client';
import { type ImagePart, type Intent, isMessageIntent, type Receipt } from '../api/types';
import { uploads } from '../components/composer/Attachments';
import { hasAdmission, projectedAdmission } from './outgoingProjection';
import { nextReadSequence } from './readSequence';
import type { TaskState } from './taskHistory';
import { usePreference } from './usePreference';
import { useReceiptPolling } from './useReceiptPolling';
import {
  blocking,
  blocksOpen,
  failures,
  keyOf,
  matchesTaskKey,
  type Operation,
  operationOwner,
  queueEdit,
  randomId,
  steeringEditKey,
} from './workbenchJournal';
import { useWorkbenchCold, WorkbenchJournalStore } from './workbenchJournalStore';

export {
  type Attachment,
  type Draft,
  type Edit,
  type Operation,
  queueEdit,
  randomId,
  stopKey,
} from './workbenchJournal';

/** Initial project, checkout and branch choices for New chat. */
export interface LaunchPreset {
  /** Project identity. */
  projectKey?: string;
  /** Initial folder when no project entry is available. */
  cwd?: string;
  /** Initial workspace mode. */
  mode?: 'main' | 'new_worktree' | 'existing';
  /** Registered checkout to reuse. */
  worktreeId?: string;
  /** Fully qualified Git base ref from the originating checkout, when known. */
  baseRef?: string;
  /** Prefer checking out that branch without creating another branch. */
  checkoutDirectly?: boolean;
}

// Tab-local recovery state and managed mutations used by Workbench views.
export type Workbench = ReturnType<typeof useWorkbench>;

// Owns the tab journal and subscribes the shell only to cold changes.
export function useWorkbench(
  live: boolean,
  snapshot: TaskState | undefined,
  onDeleted: (ids: string[]) => void,
  setLaunchPreset: (preset?: LaunchPreset) => void,
) {
  const client = useQueryClient();
  const [store] = useState(() => new WorkbenchJournalStore());
  const { local, ready, storageError } = useWorkbenchCold(store);
  const [errors, setErrors] = useState<Record<string, Error | undefined>>({});
  const [sendingMode, setSendingMode] = usePreference('subfleet:sending', 'queue', 'steer');
  const sendingModeSetter = useRef(setSendingMode);
  useLayoutEffect(() => {
    sendingModeSetter.current = setSendingMode;
  }, [setSendingMode]);
  const sendingPreference = useMemo(
    () => [sendingMode, (next: typeof sendingMode) => sendingModeSetter.current(next)] as const,
    [sendingMode],
  );
  const sending = useRef(new Set<Operation>());
  const save = store.save;
  const admissionReads = useRef(new WeakMap<Operation, number>());
  const selected = useRef<{ task: string }>(undefined);
  const taskId = snapshot?.task.id;
  useLayoutEffect(() => {
    selected.current = taskId ? { task: taskId } : undefined;
    return () => {
      selected.current = undefined;
    };
  }, [taskId]);

  useEffect(() => store.open(), [store]);

  // Detect recovery state even when its task is not in the current inventory.
  function tracksTask(id: string) {
    const { created, drafts, edits, failed, pending, stops } = store.getLocal();
    if (
      created === id ||
      store.tracksTyping(id) ||
      drafts[id] ||
      edits[id] ||
      edits[steeringEditKey(id)]
    )
      return true;
    const ids = new Set([id]);
    return (
      Object.values(pending).some((op) => operationOwner(op) === id) ||
      [failed, stops].some((entries) =>
        Object.keys(entries ?? {}).some((key) => matchesTaskKey(key, ids)),
      )
    );
  }

  // Clear a confirmed deletion synchronously so late receipts cannot settle it.
  function purgeTasks(taskIds: string[]) {
    const ids = new Set(taskIds);
    for (const [key, stop] of Object.entries(store.getLocal().stops ?? {})) {
      if (matchesTaskKey(key, ids)) client.removeQueries({ queryKey: ['stopReceipt', stop.id] });
    }
    setErrors((previous) =>
      Object.fromEntries(Object.entries(previous).filter(([key]) => !matchesTaskKey(key, ids))),
    );
    store.purge(ids);
  }

  const report = useCallback((key: string, error?: Error) => {
    setErrors((old) => ({ ...old, [key]: error }));
  }, []);

  const reconcile = useCallback(
    (op: Operation, receipt: Receipt, initial = false) => {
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
        // Only a commit response can combine a correction's original body with its initial manifest.
        const admitted = {
          ...op,
          error: undefined,
          receipt:
            initial && intent.kind === 'steer' && receipt.edit_revision === 0
              ? { ...receipt, text: op.source?.text ?? '' }
              : receipt,
        };
        pending[op.id] = admitted;
        admissionReads.current.set(admitted, nextReadSequence());
        if (op.source && drafts[key] === op.source) delete drafts[key];
        save({ ...state, pending, drafts }, true);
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
    for (const op of Object.values(local.pending)) {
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
      delete pending[op.id];
      changed = true;
    }
    if (changed) save({ ...state, pending, drafts }, true);
  }, [snapshot, local.pending, store, save]);

  // A committed instruction can precede the terminal receipt by minutes.
  useEffect(() => {
    if (snapshot?.chat?.delivery !== 'acknowledged') return;
    const id = snapshot.task.id;
    for (const op of Object.values(local.pending)) {
      if (
        keyOf(op.intent) === id &&
        op.receipt &&
        op.receipt.attempt_id === snapshot.chat.attempt_id &&
        (op.intent.kind === 'send' || op.intent.kind === 'resume')
      )
        reconcile(op, { ...op.receipt, delivery: 'acknowledged' });
    }
  }, [snapshot, local.pending, reconcile]);

  useReceiptPolling({
    live,
    pending: local.pending,
    task: snapshot?.task.id,
    attemptSnapshot: snapshot?.chat,
    store,
    sending,
    reconcile,
    report,
    onDeleted,
  });

  const enabled = ready && live && !storageError;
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
      const files = uploads(op.source?.images ?? []);
      sending.current.add(op);
      const dispatched = submit(intent, op.id, files);
      store.finishReservation(op);
      const receipt = await dispatched;
      if (store.getLocal().pending[op.id] !== op) return;
      reconcile(op, receipt, !retry);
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
            new Error(
              'This message changed, was already sent, or the queue is being edited elsewhere. Check the queue.',
              {
                cause: error,
              },
            ),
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

  function consume(id: string, op: Operation, restore: boolean) {
    const state = store.getLocal();
    const remaining = state.failed?.[id]?.filter((item) => item.id !== op.id) ?? [];
    let drafts = state.drafts;
    if (restore && op.source && !drafts[id]) {
      const { source } = op;
      const restored =
        source.command?.kind === 'prompt_bound'
          ? { ...source, command: { ...source.command, restoring: true } }
          : source;
      drafts = { ...drafts, [id]: restored };
    }
    save({ ...state, drafts, failed: { ...state.failed, [id]: remaining } }, true);
  }

  /** Restores original image parts as independent files without overwriting subsequent typing. */
  async function restoreDraft(
    id: string,
    text: string,
    manifest: readonly ImagePart[],
    uncertain: boolean,
    signal?: AbortSignal,
  ) {
    const selection = selected.current;
    if (selection?.task !== id || signal?.aborted) return false;
    const draft = store.getLocal().drafts[id];
    const occupied = 'Clear the current draft before restoring this message.';
    const superseded = 'Draft changed while restoring. Check the draft, then try again.';
    if (draft?.text || draft?.images.length || blocking(store.getLocal(), id))
      throw new Error(occupied);
    // Observe the hot channel: typing and clearing can leave the same empty draft reference.
    let changed = false;
    const unsubscribe = store.subscribeEditor('drafts', id, () => {
      changed = true;
    });
    try {
      const images = await Promise.all(
        manifest.map(async (part) => {
          const bytes = await fetchOriginalImage(id, part.id, signal);
          return { id: randomId(), file: new File([bytes], part.id, { type: part.media_type }) };
        }),
      );
      if (signal?.aborted || selected.current !== selection) return false;
      if (changed || blocking(store.getLocal(), id)) throw new Error(superseded);
      store.draft(id, { text, images, ...(uncertain ? { uncertain } : {}) });
      return true;
    } finally {
      unsubscribe();
    }
  }

  function acknowledgeCreation() {
    save({ ...store.getLocal(), created: undefined });
  }

  return {
    store,
    local,
    pending: (id: string) => blocking(local, id),
    blocksOpen: (id: string) => blocksOpen(blocking(local, id)),
    consume,
    restoreDraft,
    ready,
    enabled,
    live,
    storageError,
    errors,
    draft: store.draft,
    edit: store.edit,
    setLaunchPreset,
    sending: sendingPreference,
    run,
    acknowledgeCreation,
    purgeTasks,
    tracksTask,
    report,
  };
}
