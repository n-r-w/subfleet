import { useQueryClient } from '@tanstack/react-query';
import { get, set } from 'idb-keyval';
import { useCallback, useEffect, useRef, useState } from 'react';
import { ApiError, fetchReceipt, submit } from '../api/client';
import type { ImagePart, Intent, PendingMessage, Receipt } from '../api/types';
import type { TaskState } from './taskHistory';
import { usePreference } from './usePreference';

function randomId() {
  return Array.from(crypto.getRandomValues(new Uint8Array(16)), (b) =>
    b.toString(16).padStart(2, '0'),
  ).join('');
}

export type Attachment = ImagePart | { id: string; file: File };
export type Draft = {
  text: string;
  images: Attachment[];
  // Prompt entries retain their kind across local persistence and retry.
  command?: { command: string; epoch: number; capability_revision: number; kind?: 'prompt_bound' };
};
// Local draft bound to a single saved revision under a queue-wide hold.
export type Edit = Draft & {
  // Pending message ID.
  item: number;
  // Version displayed when selecting the row.
  revision: number;
  // Successful pause operation, retained across local row switches.
  owner: string;
  // Queue snapshot at acquisition, before the pause advanced the queue revision.
  beforePause: number;
};
// Start from saved content, never from another row's unsaved draft.
export function queueEdit(
  { id, text, images, revision, binding }: PendingMessage,
  owner: string,
  beforePause: number,
): Edit {
  const command = binding
    ? {
        command: binding.token,
        kind: binding.kind,
        epoch: binding.epoch,
        capability_revision: binding.capability_revision,
      }
    : undefined;
  return { item: id, text, images, revision, owner, beforePause, command };
}
type Typing = {
  id: string;
  text: string;
  command?: Draft['command'];
  parts: string[];
  item?: number;
  revision?: number;
};
export type Operation = {
  id: string;
  intent: Intent;
  receipt?: Receipt;
  error?: string;
  source?: Draft;
};
type Local = {
  drafts: Record<string, Draft>;
  edits: Record<string, Edit>;
  pending: Record<string, Operation>;
  created?: string;
  stops?: Record<string, { id: string; generation: string }>;
  failed?: Record<string, Operation[]>;
};
// Interruptions must remain available even while a submission is unanswered.
export function stopKey(task: string, session?: string) {
  return JSON.stringify(['stop', task, session]);
}
function keyOf(intent: Intent) {
  if (intent.kind === 'stop') return stopKey(intent.task, intent.body.session_id);
  return intent.kind === 'create' ? 'create' : intent.task;
}

// Only an unresolved HTTP intent locks mutations. Once admitted, a turn
// may still be awaiting native delivery while the operator appends work.
function blocking(state: Local, key: string) {
  const unresolved = Object.values(state.pending).filter(
    (op) => !op.receipt && keyOf(op.intent) === key,
  );
  // A content-free reopen may be needed before retrying the original Send.
  return unresolved.find((op) => op.intent.kind === 'open') ?? unresolved[0];
}

function blocksOpen(op?: Operation) {
  return !!op && !(op.intent.kind === 'send' && op.error);
}

function failures(state: Local, key: string, op: Operation, failed: boolean) {
  // A different draft or a content-free mutation never consumes recoverable input.
  const keep = (state.failed?.[key] ?? []).filter(
    (old) => old.source && old.source !== op.source && old.receipt?.delivery !== 'acknowledged',
  );
  if (failed) keep.push(op);
  return { ...state.failed, [key]: keep };
}

const tabKey = 'subfleet:tab';
const liveKey = 'subfleet:live-tab';

// A copied tab and a reload after a renderer crash both lack a clean handoff.
// Silence permits reading a snapshot, never taking ownership of its journal.
async function orphanedJournal(tab: string) {
  const probe = new BroadcastChannel(`workbench:${tab}`);
  const alive = await new Promise<boolean>((resolve) => {
    const timeout = setTimeout(() => resolve(false), 200);
    probe.onmessage = ({ data }) => {
      if (data !== 'owned') return;
      clearTimeout(timeout);
      resolve(true);
    };
    probe.postMessage('probe');
  });
  probe.close();
  if (!alive) return get<Local>(`workbench:${tab}`);
}

export type Workbench = ReturnType<typeof useWorkbench>;

export function useWorkbench(live: boolean, snapshot?: TaskState) {
  const client = useQueryClient();
  const [storageError, setStorageError] = useState<string>();
  const [ready, setReady] = useState(false);
  const [errors, setErrors] = useState<Record<string, Error | undefined>>({});
  const [launchIn, setLaunchIn] = useState<string>();
  const sendingMode = usePreference('subfleet:sending', 'queue', 'steer');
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
    let handoff: (() => void) | undefined;
    async function restore() {
      let tab = sessionStorage.getItem(tabKey) ?? randomId();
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
      key.current = `workbench:${tab}`;
      if (navigator.locks) sessionStorage.setItem(tabKey, tab);
      else {
        // Plain HTTP: only reuse a key explicitly handed off by a departing document.
        const previous = sessionStorage.getItem(liveKey);
        if (previous) {
          const snapshot = await orphanedJournal(previous);
          if (!active) return;
          if (snapshot) await set(key.current, snapshot);
          if (!active) return;
        }
        const channel = new BroadcastChannel(key.current);
        channel.onmessage = ({ data }) => {
          if (data === 'probe') channel.postMessage('owned');
        };
        sessionStorage.removeItem(tabKey);
        sessionStorage.setItem(liveKey, tab);
        handoff = () => {
          channel.close();
          sessionStorage.removeItem(liveKey);
          sessionStorage.setItem(tabKey, tab);
        };
      }
      const saved = (await get<Local>(key.current)) ?? current.current;
      if (!active) return;
      const tail = sessionStorage.getItem(key.current);
      if (tail) {
        const { id, text, command, parts, item, revision }: Typing = JSON.parse(tail);
        const previous = item === undefined ? saved.drafts[id] : saved.edits[id];
        const images = previous?.images ?? [];
        // Picking a command can change its binding without editing the text.
        const selectionChanged =
          item === undefined &&
          (command?.kind !== previous?.command?.kind ||
            command?.command !== previous?.command?.command ||
            command?.epoch !== previous?.command?.epoch ||
            command?.capability_revision !== previous?.command?.capability_revision);
        // Never reconstruct text without its exact set of attachments.
        if (
          parts.length === images.length &&
          parts.every((part, i) => part === images[i]?.id) &&
          (text !== previous?.text || selectionChanged)
        ) {
          if (item === undefined) saved.drafts[id] = { text, command, images };
          else if (saved.edits[id]?.item === item && saved.edits[id]?.revision === revision)
            saved.edits[id] = { ...saved.edits[id], text, command };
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
      if (event.persisted) return;
      handoff?.();
      if (typing.current) sessionStorage.setItem(key.current, JSON.stringify(typing.current));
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
      handoff?.();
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

  function edit(id: string, value: Edit) {
    const state = current.current;
    void save(
      { ...state, edits: { ...state.edits, [id]: value } },
      {
        id,
        text: value.text,
        item: value.item,
        command: value.command,
        revision: value.revision,
        parts: value.images.map((img) => img.id),
      },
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
      if (intent.kind === 'stop') {
        const pending = { ...state.pending };
        delete pending[op.id];
        const drafts = { ...state.drafts };
        if (op.source && drafts[intent.task] === op.source)
          drafts[intent.task] = { text: '', images: op.source.images };
        client.setQueryData(['stopReceipt', op.id], receipt);
        report(key);
        void save({
          ...state,
          pending,
          drafts,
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
      const accepted = receipt.delivery === 'acknowledged';
      const waiting =
        receipt.disposition === 'admitted' &&
        !accepted &&
        ['send', 'resume', 'steer', 'command'].includes(intent.kind);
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
          edits[key] = queueEdit(intent.item, op.id, intent.beforePause);
        } else if (
          (intent.kind === 'edit' || intent.kind === 'cancel_edit') &&
          edits[key] === op.source
        )
          delete edits[key];
        else if (op.source && drafts[key] === op.source) {
          if (intent.kind === 'workflow' && op.source.images.length)
            drafts[key] = { text: '', images: op.source.images };
          else delete drafts[key];
        }
      }
      report(key);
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
    const reopening = intent.kind === 'open' && !retry && !blocksOpen(existing);
    if (!enabled || (!reopening && existing !== retry) || (retry && sending.current.has(retry.id)))
      return;
    const source = retry
      ? retry.source
      : intent.kind === 'edit' || intent.kind === 'cancel_edit'
        ? current.current.edits[key]
        : intent.kind === 'stop' && intent.command
          ? current.current.drafts[intent.task]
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
        if (retry) pending[op.id] = retry;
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
      let edits = state.edits;
      let failed = state.failed;
      if (error instanceof ApiError && (error.status === 400 || error.status === 409)) {
        delete pending[op.id];
        if (intent.kind === 'stop') {
          report(key, error);
          void client.invalidateQueries({ queryKey: ['stopScope', intent.task] });
        } else if (intent.kind === 'cancel_edit' && error.status === 409) {
          // A revoked hold cannot be released. Honor the discard locally and refresh recovery.
          if (state.edits[key] === op.source) {
            edits = { ...state.edits };
            delete edits[key];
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
        else if (op.source) failed = failures(state, key, { ...op, error: error.message }, true);
        else report(key, error);
        void client.invalidateQueries({
          queryKey: ['task', intent.kind === 'stop' ? intent.task : key],
        });
      } else pending[op.id] = { ...op, error: String(error) };
      void save({ ...state, edits, pending, failed });
    } finally {
      sending.current.delete(op.id);
    }
  }

  function consume(id: string, op: Operation, restore: boolean) {
    const state = current.current;
    const remaining = state.failed?.[id]?.filter((item) => item.id !== op.id) ?? [];
    const drafts =
      restore && op.source && !state.drafts[id]
        ? { ...state.drafts, [id]: op.source }
        : state.drafts;
    void save({ ...state, drafts, failed: { ...state.failed, [id]: remaining } });
  }

  function acknowledgeCreation() {
    void save({ ...current.current, created: undefined });
  }

  return {
    local,
    pending: (id: string) => blocking(local, id),
    blocksOpen: (id: string) => blocksOpen(blocking(local, id)),
    consume,
    ready,
    enabled,
    live,
    storageError,
    errors,
    draft,
    edit,
    launchIn,
    setLaunchIn,
    sending: sendingMode,
    run,
    acknowledgeCreation,
    report,
  };
}
