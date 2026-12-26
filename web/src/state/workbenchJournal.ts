import { get } from 'idb-keyval';
import type { ImagePart, Intent, PendingMessage, Receipt } from '../api/types';

// A saved image reference or a local upload not yet submitted.
export type Attachment = ImagePart | { id: string; file: File };

// Unsubmitted composer content, including the binding of a selected prompt.
export type Draft = {
  /** Text in the editor. */
  text: string;
  /** Images in display and submission order. */
  images: Attachment[];
  /** Prompt selection retained across persistence and retry. */
  command?: {
    command: string;
    epoch: number;
    capability_revision: number;
    kind?: 'prompt_bound';
    /** Explicit recovery may select the same skill once when discovery finishes. */
    restoring?: boolean;
  };
};

// Local draft bound to a single saved revision under a queue-wide hold.
export type Edit = Draft & {
  /** Pending message ID. */
  item: number;
  /** Version displayed when selecting the row. */
  revision: number;
  /** Successful pause operation, retained across local row switches. */
  owner: string;
  /** Queue snapshot at acquisition, before the pause advanced the queue revision. */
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

// The most recent keystrokes, persisted separately on page exit if necessary.
export type Typing = {
  /** Owning task. */
  id: string;
  /** Latest editor text. */
  text: string;
  /** Prompt selection from the same edit. */
  command?: Draft['command'];
  /** Image IDs required for a faithful recovery. */
  parts: string[];
  /** Edited queue item, if any. */
  item?: number;
  /** Queue revision associated with that item. */
  revision?: number;
};

// Durable intent and its latest known result.
export type Operation = {
  /** Idempotency key. */
  id: string;
  /** Submitted or recoverable request. */
  intent: Intent;
  /** Last established server disposition. */
  receipt?: Receipt;
  /** Latest submission or receipt error. */
  error?: string;
  /** Exact editor content used to form the request. */
  source?: Draft;
};

// Tab-owned journal with independent recovery entries for each task.
export type Local = {
  /** Unsubmitted composer work, by task. */
  drafts: Record<string, Draft>;
  /** Held queue edits, by task. */
  edits: Record<string, Edit>;
  /** Unsettled requests, by operation ID. */
  pending: Record<string, Operation>;
  /** Newly created task awaiting navigation. */
  created?: string;
  /** Stop operations by task and optional branch. */
  stops?: Record<string, { id: string; generation: string }>;
  /** Recoverable failed submissions, by mutation key. */
  failed?: Record<string, Operation[]>;
};

// Interruptions must remain available even while a submission is unanswered.
export function stopKey(task: string, session?: string) {
  return JSON.stringify(['stop', task, session]);
}

// Journal indexes reuse the mutation scope; stops may target a specific branch.
export function keyOf(intent: Intent) {
  if (intent.kind === 'stop') return stopKey(intent.task, intent.body.session_id);
  return intent.kind === 'create' ? 'create' : intent.task;
}

// Only an unresolved HTTP intent locks mutations. Once admitted, a turn
// may still be awaiting native delivery while the operator appends work.
export function blocking(state: Local, key: string) {
  const unresolved = Object.values(state.pending).filter(
    (op) => !op.receipt && keyOf(op.intent) === key,
  );
  // A content-free reopen may be needed before retrying the original Send.
  return unresolved.find((op) => op.intent.kind === 'open') ?? unresolved[0];
}

// Reopening may recover an unresolved failed send, but not another in-flight mutation.
export function blocksOpen(op?: Operation) {
  return !!op && !(op.intent.kind === 'send' && op.error);
}

// Preserve independently recoverable failures when settling a mutation.
export function failures(state: Local, key: string, op: Operation, failed: boolean) {
  // A different draft or a content-free mutation never consumes recoverable input.
  const keep = (state.failed?.[key] ?? []).filter(
    (old) => old.source && old.source !== op.source && old.receipt?.delivery !== 'acknowledged',
  );
  if (failed) keep.push(op);
  return { ...state.failed, [key]: keep };
}

// A copied tab and a reload after a renderer crash both lack a clean handoff.
// Silence permits reading a snapshot, never taking ownership of its journal.
export async function orphanedJournal(tab: string) {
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

// Match both task keys and compound stop keys without interpreting ordinary task IDs.
export function matchesTaskKey(key: string, ids: ReadonlySet<string>) {
  if (ids.has(key)) return true;
  if (!key.startsWith('["stop",')) return false;
  const [, task] = JSON.parse(key) as [string, string, string | null];
  return ids.has(task);
}

// A receipt resolves creation ownership; all other operations already name their task.
export function operationOwner(op: Operation) {
  const { intent } = op;
  return op.receipt?.task_id ?? (intent.kind !== 'create' ? intent.task : undefined);
}

// Drop only recovery state whose owning task was permanently deleted.
export function withoutTasks(state: Local, ids: ReadonlySet<string>): Local {
  function keep<T>(entries: Record<string, T>) {
    return Object.fromEntries(Object.entries(entries).filter(([key]) => !matchesTaskKey(key, ids)));
  }
  return {
    drafts: keep(state.drafts),
    edits: keep(state.edits),
    pending: Object.fromEntries(
      Object.entries(state.pending).filter(([, op]) => {
        const owner = operationOwner(op);
        return owner === undefined || !ids.has(owner);
      }),
    ),
    created: state.created && ids.has(state.created) ? undefined : state.created,
    stops: state.stops && keep(state.stops),
    failed: state.failed && keep(state.failed),
  };
}
