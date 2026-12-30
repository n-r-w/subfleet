import { createStore, promisifyRequest } from 'idb-keyval';
import type { ImagePart, Intent, PendingMessage, Receipt } from '../api/types';
import { leadingToken } from '../components/composer/commands';

// A saved image reference or a local upload not yet submitted.
export type Attachment = ImagePart | { id: string; file: File };

// Unsubmitted composer content, including the binding of a selected prompt.
export type Draft = {
  /** Restored text may repeat already-delivered work. */
  uncertain?: boolean;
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
  /** Operation identity for a correction; ordinary Queue edits are keyed by item. */
  target?: string;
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
  /** Hold identity, distinguishing a cancelled and reopened edit of the same revision. */
  owner?: string;
};

// Durable intent and its latest known result.
export type Operation<Source = Draft> = {
  /** Idempotency key. */
  id: string;
  /** Submitted or recoverable request. */
  intent: Intent;
  /** Last established server disposition. */
  receipt?: Receipt;
  /** Latest submission or receipt error. */
  error?: string;
  /** Exact editor content used to form the request. */
  source?: Source;
};

// Tab-owned journal with independent recovery entries for each task.
export type Local<Content = Draft, Hold = Edit> = {
  /** Unsubmitted composer work, by task. */
  drafts: Record<string, Content>;
  /** Held queue edits, by task. */
  edits: Record<string, Hold>;
  /** Unsettled requests, by operation ID. */
  pending: Record<string, Operation<Content>>;
  /** Newly created task awaiting navigation. */
  created?: string;
  /** Stop operations by task and optional branch. */
  stops?: Record<string, { id: string; generation: string }>;
  /** Recoverable failed submissions, by mutation key. */
  failed?: Record<string, Operation<Content>[]>;
};

// Disk representation of an upload; the File itself is stored at blobKey(tab, id).
type StoredAttachment = ImagePart | { kind: 'local'; id: string };

// Journal graph with binary references in place of Files.
export type StoredLocal = Local<
  Omit<Draft, 'images'> & { images: StoredAttachment[] },
  Omit<Edit, 'images'> & { images: StoredAttachment[] }
>;

// Creates an identifier for a tab or operation, including on plain HTTP.
export function randomId() {
  return Array.from(crypto.getRandomValues(new Uint8Array(16)), (b) =>
    b.toString(16).padStart(2, '0'),
  ).join('');
}

// Tab ownership and attachment keys use disjoint namespaces.
export const journalKey = (tab: string) => `workbench:${tab}`;
export const blobKey = (tab: string, id: string) => `workbench:blob:${tab}:${id}`;

// Enumerates every path that can keep an upload alive, including failed operations.
function* sources<Part>(state: Local<{ images: Part[] }, { images: Part[] }>) {
  yield* Object.values(state.drafts);
  yield* Object.values(state.edits);
  for (const op of Object.values(state.pending)) if (op.source) yield op.source;
  for (const ops of Object.values(state.failed ?? {})) {
    for (const op of ops) if (op.source) yield op.source;
  }
}

// Finds the upload keys still referenced by an in-memory journal.
export function reachableBlobs(state: Local) {
  const ids = new Set<string>();
  for (const { images } of sources(state)) {
    for (const part of images) if ('file' in part) ids.add(part.id);
  }
  return ids;
}

// Rewrites each immutable source once, so references shared by editor and operation stay shared.
function mapAttachments<From, To>(convert: (part: From) => To) {
  const mapped = new WeakMap<object, object>();
  const lists = new WeakMap<From[], To[]>();
  function index<T, U>(values: Record<string, T>, convert: (entry: T) => U): Record<string, U> {
    const cached = mapped.get(values) as Record<string, U> | undefined;
    if (cached) return cached;
    const next = Object.fromEntries(
      Object.entries(values).map(([key, value]) => [key, convert(value)]),
    );
    mapped.set(values, next);
    return next;
  }
  function source<T extends { images: From[] }>(value: T): Omit<T, 'images'> & { images: To[] } {
    const cached = mapped.get(value) as (Omit<T, 'images'> & { images: To[] }) | undefined;
    if (cached) return cached;
    let images = lists.get(value.images);
    if (!images) {
      images = value.images.map(convert);
      lists.set(value.images, images);
    }
    const next = { ...value, images };
    mapped.set(value, next);
    return next;
  }
  function operation<T extends { images: From[] }>(op: Operation<T>) {
    return { ...op, source: op.source && source(op.source) };
  }
  return <D extends { images: From[] }, E extends { images: From[] }>(state: Local<D, E>) => ({
    ...state,
    drafts: index(state.drafts, (value) => source(value)),
    edits: index(state.edits, (value) => source(value)),
    pending: index(state.pending, (op) => operation(op)),
    failed: state.failed && index(state.failed, (ops) => ops.map(operation)),
  });
}

// Caches lightweight attachment lists and source transforms across successive writes.
export function createDehydrator(): (state: Local) => StoredLocal {
  return mapAttachments<Attachment, StoredAttachment>((part) =>
    'file' in part ? { kind: 'local', id: part.id } : part,
  );
}

// Resolves references once per load and fails closed if any upload is missing.
export function hydrate(state: StoredLocal, files: ReadonlyMap<string, File>): Local {
  return mapAttachments<StoredAttachment, Attachment>((part) => {
    if ('file' in part) throw new Error('Invalid stored attachment.');
    if (!('kind' in part)) return part;
    const file = files.get(part.id);
    if (!file) throw new Error(`Missing local attachment ${part.id}.`);
    return { id: part.id, file };
  })(state);
}

// idb-keyval's default database, opened explicitly for a multi-step readonly transaction.
const journalDB = createStore('keyval-store', 'keyval');

// Ensures a reservation's local uploads are durable without loading the File bodies again.
export function verifyBlobKeys(tab: string, ids: ReadonlySet<string>) {
  return journalDB('readonly', (store) =>
    Promise.all(
      Array.from(ids, async (id) => {
        if ((await promisifyRequest(store.getKey(blobKey(tab, id)))) === undefined)
          throw new Error(`Missing local attachment ${id}.`);
      }),
    ),
  );
}

// Reads a journal and all of its reachable Files in one snapshot, even during orphan cleanup.
export function readJournal(tab: string) {
  return journalDB(
    'readonly',
    (store) =>
      new Promise<{ stored: StoredLocal; files: Map<string, File> } | undefined>(
        (resolve, reject) => {
          const request = store.get(journalKey(tab));
          request.onerror = () => reject(request.error);
          request.onsuccess = () => {
            const stored = request.result as StoredLocal | undefined;
            if (!stored) return resolve(undefined);
            const ids = new Set<string>();
            for (const { images } of sources(stored)) {
              for (const part of images) if ('kind' in part) ids.add(part.id);
            }
            // Request the blobs while the readonly transaction is active.
            resolve(
              Promise.all(
                Array.from(ids, async (id) => {
                  const file = await promisifyRequest<File | undefined>(
                    store.get(blobKey(tab, id)),
                  );
                  if (!file) throw new Error(`Missing local attachment ${id}.`);
                  return [id, file] as const;
                }),
              ).then((entries) => ({ stored, files: new Map(entries) })),
            );
          };
        },
      ),
  );
}

// Identifies a typing tail independently of the active queue row or hold generation.
export function typingKey({ id, item }: Pick<Typing, 'id' | 'item'>) {
  return `${id}:${item ?? 'draft'}`;
}

// Replays a clean-exit handoff against the last committed attachments and edit hold.
export function applyTyping(state: Local, raw: string): Local {
  const tails: Typing[] = JSON.parse(raw);
  if (!Array.isArray(tails)) throw new Error('Invalid typing handoff.');
  const { drafts, edits } = state;
  const next = { ...state, drafts: { ...drafts }, edits: { ...edits } };
  for (const { id, text, command, parts, item, revision, owner } of tails) {
    const edit = item === undefined ? undefined : edits[id];
    if (
      item !== undefined &&
      (!edit || edit.item !== item || edit.revision !== revision || edit.owner !== owner)
    )
      continue;
    const previous = edit ?? drafts[id];
    const images = previous?.images ?? [];
    // Only replay removals: every requested ID must match a committed part in order.
    let index = 0;
    const retained = images.filter(({ id }) => {
      if (id !== parts[index]) return false;
      index++;
      return true;
    });
    if (index !== parts.length) continue;
    const sameImages = retained.length === images.length;
    const token = command && leadingToken(text);
    if (
      command &&
      (!token ||
        command.command !== token ||
        !Number.isSafeInteger(command.epoch) ||
        !Number.isSafeInteger(command.capability_revision) ||
        (command.kind !== undefined && command.kind !== 'prompt_bound'))
    )
      continue;
    if (sameImages && previous?.text === text && sameCommand(previous.command, command)) continue;
    const draft = {
      text,
      command,
      images: sameImages ? images : retained,
      ...(previous?.uncertain ? { uncertain: true } : {}),
    };
    if (edit) next.edits[id] = { ...edit, ...draft };
    else if (text || retained.length) next.drafts[id] = draft;
    else delete next.drafts[id];
  }
  return next;
}

// Replaying an already committed tail must not break source identity.
function sameCommand(left: Draft['command'], right: Draft['command']) {
  return (
    left?.command === right?.command &&
    left?.kind === right?.kind &&
    left?.epoch === right?.epoch &&
    left?.capability_revision === right?.capability_revision &&
    left?.restoring === right?.restoring
  );
}

// Interruptions must remain available even while a submission is unanswered.
export function stopKey(task: string, session?: string) {
  return JSON.stringify(['stop', task, session]);
}

/** Separates correction drafts from the main draft and held Queue editor. */
export function steeringEditKey(task: string) {
  return JSON.stringify(['steering', task]);
}

// Journal indexes reuse the mutation scope; stops may target a specific branch.
export function keyOf(intent: Intent) {
  if (intent.kind === 'stop') return stopKey(intent.task, intent.body.session_id);
  return intent.kind === 'create' ? 'create' : intent.task;
}

// Only an unresolved HTTP intent locks mutations. Once admitted, a turn
// may still be awaiting native delivery while the operator appends work.
export function blocking(state: Pick<Local, 'pending'>, key: string) {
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

/** Retires only rejections tied to the exact editor source consumed by admission. */
export function withoutFailedSource(
  failed: Local['failed'],
  key: string,
  source: Operation['source'],
) {
  const entries = failed?.[key];
  if (!source || !entries?.some((entry) => entry.source === source)) return failed;
  return { ...failed, [key]: entries.filter((entry) => entry.source !== source) };
}

// Preserve independently recoverable failures when settling a mutation.
export function failures(state: Local, key: string, op: Operation, failed: boolean) {
  // A different draft or a content-free mutation never consumes recoverable input.
  const keep = (withoutFailedSource(state.failed, key, op.source)?.[key] ?? []).filter(
    (old) => old.source && old.receipt?.delivery !== 'acknowledged',
  );
  if (failed) keep.push(op);
  return { ...state.failed, [key]: keep };
}

// A copied tab and a reload after a renderer crash both lack a clean handoff.
// Silence permits reading a snapshot, never taking ownership of its journal.
export async function orphanedJournal(tab: string) {
  const probe = new BroadcastChannel(journalKey(tab));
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
  if (!alive) return readJournal(tab);
}

// Match both task keys and compound stop keys without interpreting ordinary task IDs.
export function matchesTaskKey(key: string, ids: ReadonlySet<string>) {
  if (ids.has(key)) return true;
  if (!key.startsWith('["stop",') && !key.startsWith('["steering",')) return false;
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
