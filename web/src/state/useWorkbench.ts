import { useQueryClient } from '@tanstack/react-query';
import { get, set } from 'idb-keyval';
import { useCallback, useEffect, useRef, useState } from 'react';
import { ApiError, fetchReceipt, submit } from '../api/client';
import type { ImagePart, Intent, Receipt, TaskSnapshot } from '../api/types';

function randomId() {
  return Array.from(crypto.getRandomValues(new Uint8Array(16)), (b) =>
    b.toString(16).padStart(2, '0'),
  ).join('');
}

export type Attachment = ImagePart | { id: string; file: File };
export type Draft = {
  text: string;
  images: Attachment[];
  command?: { command: string; epoch: number; capability_revision: number };
};
export type Edit = Draft & { item: number; revision: number };
type Typing = {
  id: string;
  text: string;
  command?: Draft['command'];
  parts: string[];
  item?: number;
  revision?: number;
};
type Operation = { id: string; intent: Intent; receipt?: Receipt; error?: string; source?: Draft };
type Local = {
  drafts: Record<string, Draft>;
  edits: Record<string, Edit>;
  pending: Record<string, Operation>;
  created?: string;
  failed?: Record<string, Operation>;
};
function keyOf(intent: Intent) {
  return intent.kind === 'create' ? 'create' : intent.task;
}

// Only an unresolved HTTP intent locks mutations. Once admitted, a turn
// may still be awaiting native delivery while the operator appends work.
function blocking(state: Local, key: string) {
  return Object.values(state.pending).find((op) => !op.receipt && keyOf(op.intent) === key);
}
export type Workbench = ReturnType<typeof useWorkbench>;

export function useWorkbench(live: boolean, snapshot?: TaskSnapshot) {
  const client = useQueryClient();
  const [storageError, setStorageError] = useState<string>();
  const [ready, setReady] = useState(false);
  const [errors, setErrors] = useState<Record<string, Error | undefined>>({});
  const [launchIn, setLaunchIn] = useState<string>();
  const [local, setLocal] = useState<Local>({ drafts: {}, edits: {}, pending: {} });
  const current = useRef(local);
  const key = useRef('');
  const sending = useRef(new Set<string>());
  const typing = useRef<Typing | undefined>(undefined);

  const unavailable = useCallback((error: unknown) => {
    setStorageError(
      `Local recovery is unavailable. Enable browser storage before submitting. ${String(error)}`,
    );
  }, []);

  useEffect(() => {
    let active = true;
    let release: (() => void) | undefined;
    async function restore() {
      let tab = sessionStorage.getItem('subfleet:tab') ?? randomId();
      // Duplicating a tab also copies sessionStorage. A live owner keeps
      // its journal; the duplicate starts a new one instead of sharing it.
      while (navigator.locks) {
        const held = await new Promise<boolean>((resolve, reject) => {
          void navigator.locks
            .request(`subfleet:${tab}`, { ifAvailable: true }, (lock) => {
              resolve(!!lock);
              if (lock && active)
                return new Promise<void>((done) => {
                  release = done;
                });
            })
            .catch(reject);
        });
        if (!active) return;
        if (held) break;
        tab = randomId();
      }
      sessionStorage.setItem('subfleet:tab', tab);
      key.current = `workbench:${tab}`;
      const saved = (await get<Local>(key.current)) ?? current.current;
      if (!active) return;
      const tail = sessionStorage.getItem(key.current);
      if (tail) {
        const { id, text, command, parts, item, revision }: Typing = JSON.parse(tail);
        const previous = item === undefined ? saved.drafts[id] : saved.edits[id];
        const images = previous?.images ?? [];
        // Never reconstruct text without its exact set of attachments.
        if (
          parts.length === images.length &&
          parts.every((part, i) => part === images[i]?.id) &&
          text !== previous?.text
        ) {
          if (item === undefined) saved.drafts[id] = { text, command, images };
          else if (saved.edits[id]?.item === item && saved.edits[id]?.revision === revision)
            saved.edits[id] = { ...saved.edits[id], text };
          await set(key.current, saved);
        }
        sessionStorage.removeItem(key.current);
      }
      if (!active) return;
      current.current = saved;
      setLocal(saved);
      setReady(true);
    }
    // Reload can abort IndexedDB writes queued behind large image blobs.
    // Hand off only the uncommitted keystrokes, never a request or a file.
    function pageHide(event: PageTransitionEvent) {
      if (!event.persisted && typing.current)
        sessionStorage.setItem(key.current, JSON.stringify(typing.current));
    }
    window.addEventListener('pagehide', pageHide);
    void restore().catch((error) => {
      if (active) {
        unavailable(error);
        setReady(true);
      }
    });
    return () => {
      active = false;
      window.removeEventListener('pagehide', pageHide);
      release?.();
    };
  }, [unavailable]);

  // Update the in-memory view synchronously, including any edits made while a
  // previous write or request was outstanding. IndexedDB serializes the writes.
  const save = useCallback(
    async (next: Local, change?: Typing) => {
      if (change) typing.current = change;
      current.current = next;
      setLocal(next);
      try {
        await set(key.current, next);
        if (typing.current === change) typing.current = undefined;
        return true;
      } catch (error) {
        unavailable(error);
        return false;
      }
    },
    [unavailable],
  );

  const draft = useCallback(
    (id: string, value: Draft) => {
      const state = current.current;
      const drafts = { ...state.drafts };
      if (value.text || value.images.length) drafts[id] = value;
      else delete drafts[id];
      void save(
        { ...state, drafts },
        { id, text: value.text, command: value.command, parts: value.images.map((img) => img.id) },
      );
    },
    [save],
  );

  function edit(id: string, value?: Edit) {
    const state = current.current;
    const edits = { ...state.edits };
    if (value) edits[id] = value;
    else delete edits[id];
    void save(
      { ...state, edits },
      value
        ? {
            id,
            text: value.text,
            item: value.item,
            revision: value.revision,
            parts: value.images.map((img) => img.id),
          }
        : undefined,
    );
  }

  const report = useCallback((key: string, error?: Error) => {
    setErrors((old) => ({ ...old, [key]: error }));
  }, []);

  const reconcile = useCallback(
    (op: Operation, receipt: Receipt) => {
      const { intent } = op;
      const key = keyOf(intent);
      const state = current.current;
      if (state.pending[op.id] !== op) return;
      const pending = { ...state.pending };
      const drafts = { ...state.drafts };
      const failed = { ...state.failed };
      const edits = { ...state.edits };
      const accepted = receipt.delivery === 'acknowledged';
      const waiting =
        receipt.disposition === 'admitted' &&
        !accepted &&
        ['send', 'resume', 'steer', 'command'].includes(intent.kind);
      if (waiting) pending[op.id] = { ...op, receipt };
      else delete pending[op.id];
      if (receipt.disposition === 'failed' || receipt.disposition === 'uncertain') {
        failed[key] = { ...op, receipt };
      } else if (!waiting) delete failed[key];
      // References survive a structured clone of the journal. Never erase
      // later typing, even a cancel/reopen of the same item with identical text.
      if (accepted || receipt.disposition === 'completed') {
        if (intent.kind === 'edit' && edits[key] === op.source) delete edits[key];
        else if (op.source && drafts[key] === op.source) {
          if (intent.kind === 'workflow' && op.source.images.length)
            drafts[key] = { text: '', images: op.source.images };
          else delete drafts[key];
        }
      }
      report(key, receipt.error ? new Error(receipt.error) : undefined);
      void save({
        ...state,
        pending,
        drafts,
        edits,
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
          if (
            !op.receipt ||
            receipt.disposition !== 'admitted' ||
            receipt.delivery === 'acknowledged'
          ) {
            reconcile(op, receipt);
            return;
          }
        } catch (error) {
          if (controller.signal.aborted) return;
          // Even a 404 cannot prove that the original request won't arrive.
          const key = keyOf(op.intent);
          if (error instanceof ApiError && error.status === 404) {
            const state = current.current;
            if (!op.error && !op.receipt && state.pending[op.id] === op) {
              void save({
                ...state,
                pending: { ...state.pending, [op.id]: { ...op, error: 'Receipt not found yet.' } },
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
    const existing = blocking(current.current, key);
    if (!enabled || existing !== retry || (retry && sending.current.has(retry.id))) return;
    const source = retry
      ? retry.source
      : intent.kind === 'edit'
        ? current.current.edits[key]
        : 'images' in intent || intent.kind === 'workflow'
          ? current.current.drafts[key]
          : undefined;
    const op: Operation = { id: retry?.id ?? randomId(), intent, source };
    sending.current.add(op.id);
    report(key);
    try {
      const state = current.current;
      if (!(await save({ ...state, pending: { ...state.pending, [op.id]: op } }))) {
        // This request never left the browser. Preserve newer edits and, for
        // an explicit retry, the original unresolved operation.
        const pending = { ...current.current.pending };
        if (existing) pending[op.id] = existing;
        else delete pending[op.id];
        current.current = { ...current.current, pending };
        setLocal(current.current);
        return;
      }
      const receipt = await submit(intent, op.id);
      if (current.current.pending[op.id] !== op) return;
      reconcile(op, receipt);
      return receipt;
    } catch (error) {
      const state = current.current;
      if (state.pending[op.id] !== op) return;
      const pending = { ...state.pending };
      if (error instanceof ApiError && (error.status === 400 || error.status === 409)) {
        delete pending[op.id];
        report(key, error);
        void client.invalidateQueries({ queryKey: ['task', key] });
      } else pending[op.id] = { ...op, error: String(error) };
      void save({
        ...state,
        pending,
        failed: pending[op.id] ? state.failed : { ...state.failed, [key]: op },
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
    pending: (id: string) => blocking(local, id),
    awaiting: (id: string) =>
      Object.values(local.pending).filter((op) => op.receipt && keyOf(op.intent) === id),
    ready,
    enabled,
    live,
    storageError,
    errors,
    draft,
    edit,
    launchIn,
    setLaunchIn,
    run,
    acknowledgeCreation,
    report,
  };
}
