import { useQueryClient } from '@tanstack/react-query';
import { get, set } from 'idb-keyval';
import { useCallback, useEffect, useRef, useState } from 'react';
import { ApiError, fetchReceipt, submit } from '../api/client';
import type { Intent, Receipt, TaskSnapshot } from '../api/types';

function randomId() {
  return Array.from(crypto.getRandomValues(new Uint8Array(16)), (b) =>
    b.toString(16).padStart(2, '0'),
  ).join('');
}

type Operation = { id: string; intent: Intent; receipt?: Receipt; error?: string };
type Local = {
  drafts: Record<string, string>;
  pending: Record<string, Operation>;
  created?: string;
  failed?: Record<string, Intent>;
};
function keyOf(intent: Intent) {
  return intent.kind === 'create' ? 'create' : intent.task;
}

export type Workbench = ReturnType<typeof useWorkbench>;

export function useWorkbench(live: boolean, snapshot?: TaskSnapshot) {
  const client = useQueryClient();
  const [storageError, setStorageError] = useState<string>();
  const [ready, setReady] = useState(false);
  const [errors, setErrors] = useState<Record<string, Error | undefined>>({});
  const [local, setLocal] = useState<Local>({ drafts: {}, pending: {} });
  const current = useRef(local);
  const key = useRef('');
  const sending = useRef(new Set<string>());

  const unavailable = useCallback((error: unknown) => {
    setStorageError(
      `Local recovery is unavailable. Enable browser storage before submitting. ${String(error)}`,
    );
  }, []);

  useEffect(() => {
    let active = true;
    async function restore() {
      const tab = sessionStorage.getItem('subfleet:tab') ?? randomId();
      sessionStorage.setItem('subfleet:tab', tab);
      key.current = `workbench:${tab}`;
      const saved = await get<Local>(key.current);
      if (!active) return;
      if (saved) {
        current.current = saved;
        setLocal(saved);
      }
      setReady(true);
    }
    void restore().catch((error) => {
      if (active) {
        unavailable(error);
        setReady(true);
      }
    });
    return () => {
      active = false;
    };
  }, [unavailable]);

  // Update the in-memory view synchronously, including any edits made while a
  // previous write or request was outstanding. IndexedDB serializes the writes.
  const save = useCallback(
    async (next: Local) => {
      current.current = next;
      setLocal(next);
      try {
        await set(key.current, next);
        return true;
      } catch (error) {
        unavailable(error);
        return false;
      }
    },
    [unavailable],
  );

  const draft = useCallback(
    (id: string, text: string) => {
      const state = current.current;
      const drafts = { ...state.drafts };
      if (text) drafts[id] = text;
      else delete drafts[id];
      void save({ ...state, drafts });
    },
    [save],
  );

  const report = useCallback((key: string, error?: Error) => {
    setErrors((old) => ({ ...old, [key]: error }));
  }, []);

  const reconcile = useCallback(
    (op: Operation, receipt: Receipt) => {
      const { intent } = op;
      const key = keyOf(intent);
      const state = current.current;
      if (state.pending[key]?.id !== op.id) return;
      const pending = { ...state.pending };
      const drafts = { ...state.drafts };
      const failed = { ...state.failed };
      if (receipt.disposition === 'failed') failed[key] = intent;
      else delete failed[key];
      const waiting = receipt.disposition === 'admitted' && intent.kind === 'send';
      if (waiting) pending[key] = { id: op.id, intent, receipt };
      else delete pending[key];
      if (
        intent.kind === 'send' &&
        receipt.disposition === 'completed' &&
        drafts[key] === intent.body.text
      )
        delete drafts[key];
      report(key, receipt.error ? new Error(receipt.error) : undefined);
      void save({
        ...state,
        pending,
        drafts,
        failed,
        created: intent.kind === 'create' ? receipt.task_id : state.created,
      });
      if (!op.receipt || !waiting) {
        void client.invalidateQueries({ queryKey: ['task', receipt.task_id] });
        void client.invalidateQueries({ queryKey: ['tasks'] });
      }
    },
    [client, save, report],
  );

  // A committed instruction can precede the terminal receipt by minutes.
  useEffect(() => {
    if (snapshot?.chat?.delivery !== 'acknowledged') return;
    const id = snapshot.task.id;
    const op = local.pending[id];
    if (
      op?.receipt &&
      op.receipt.attempt_id === snapshot.chat.attempt_id &&
      op.intent.kind === 'send' &&
      local.drafts[id] === op.intent.body.text
    )
      draft(id, '');
  }, [snapshot, local, draft]);

  useEffect(() => {
    if (!live) {
      // Reconcile on reconnect even if a POST is still hung on the old connection.
      sending.current.clear();
      return;
    }
    if (!Object.keys(local.pending).length) return;
    const controller = new AbortController();
    const timers = new Map<string, ReturnType<typeof setTimeout>>();
    async function check(op: Operation) {
      if (controller.signal.aborted) return;
      if (!sending.current.has(op.id)) {
        try {
          const receipt = await fetchReceipt(op.id, controller.signal);
          if (controller.signal.aborted) return;
          if (!op.receipt || receipt.disposition !== 'admitted') {
            reconcile(op, receipt);
            return;
          }
        } catch (error) {
          if (controller.signal.aborted) return;
          // Even a 404 cannot prove that the original request won't arrive.
          const key = keyOf(op.intent);
          if (error instanceof ApiError && error.status === 404) {
            const state = current.current;
            if (!op.error && !op.receipt && state.pending[key] === op) {
              void save({
                ...state,
                pending: { ...state.pending, [key]: { ...op, error: 'Receipt not found yet.' } },
              });
              return;
            }
          } else report(key, error as Error);
        }
      }
      timers.set(
        op.id,
        setTimeout(() => void check(op), op.receipt ? 3000 : 1500),
      );
    }
    for (const op of Object.values(local.pending)) void check(op);
    return () => {
      controller.abort();
      for (const timer of timers.values()) clearTimeout(timer);
    };
  }, [live, local.pending, reconcile, report, save]);

  const enabled = ready && live && !storageError;
  async function run(intent: Intent, retry?: Operation) {
    const key = keyOf(intent);
    const existing = current.current.pending[key];
    if (!enabled || existing !== retry || (retry && sending.current.has(retry.id))) return;
    const op: Operation = { id: retry?.id ?? randomId(), intent };
    sending.current.add(op.id);
    report(key);
    try {
      const state = current.current;
      if (!(await save({ ...state, pending: { ...state.pending, [key]: op } }))) {
        // This request never left the browser. Preserve newer edits and, for
        // an explicit retry, the original unresolved operation.
        const pending = { ...current.current.pending };
        if (existing) pending[key] = existing;
        else delete pending[key];
        current.current = { ...current.current, pending };
        setLocal(current.current);
        return;
      }
      const receipt = await submit(intent, op.id);
      if (current.current.pending[key] !== op) return;
      reconcile(op, receipt);
      return receipt;
    } catch (error) {
      const state = current.current;
      if (state.pending[key] !== op) return;
      const pending = { ...state.pending };
      if (error instanceof ApiError && (error.status === 400 || error.status === 409)) {
        delete pending[key];
        report(key, error);
        void client.invalidateQueries({ queryKey: ['task', key] });
      } else pending[key] = { ...op, error: String(error) };
      void save({
        ...state,
        pending,
        failed: pending[key] ? state.failed : { ...state.failed, [key]: intent },
      });
    } finally {
      sending.current.delete(op.id);
    }
  }

  function acknowledgeCreation() {
    void save({ ...current.current, created: undefined });
  }

  return {
    local,
    ready,
    enabled,
    live,
    storageError,
    errors,
    draft,
    run,
    acknowledgeCreation,
    report,
  };
}
