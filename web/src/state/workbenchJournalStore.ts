import { delMany, set, setMany } from 'idb-keyval';
import {
  createContext,
  createElement,
  type ReactNode,
  useCallback,
  useContext,
  useSyncExternalStore,
} from 'react';
import {
  applyTyping,
  blobKey,
  createDehydrator,
  type Draft,
  type Edit,
  hydrate,
  journalKey,
  type Local,
  type Operation,
  orphanedJournal,
  randomId,
  reachableBlobs,
  readJournal,
  type Typing,
  typingKey,
  verifyBlobKeys,
  withoutTasks,
} from './workbenchJournal';

// Session markers distinguish an owned journal from a cleanly handed-off tab.
const tabKey = 'subfleet:tab';
const liveKey = 'subfleet:live-tab';
const lockName = (tab: string) => `subfleet:${tab}`;

// Storage failure blocks all mutation dispatch until the journal can be restored.
const storageUnavailable =
  'Local recovery is unavailable. Enable browser storage before submitting.';

// Cold consumers see no new snapshot during editor typing.
type Cold = {
  /** Non-editor journal entries, with identities taken from the authoritative graph. */
  local: Omit<Local, EditorKind>;
  /** Journal ownership and restore have settled. */
  ready: boolean;
  /** Storage error gating mutation dispatch, including its original cause. */
  storageError?: string;
};

// A fresh reservation can be polled only once the writer has allowed its POST to start.
type Reservation = {
  /** New operation identity, before durability. */
  op: Operation;
  /** Previous unresolved operation to retain if a retry cannot be persisted. */
  retry?: Operation;
  /** Caller awaiting the captured write. */
  commit: ReturnType<typeof waiter<boolean>>;
  /** Pollers awaiting dispatch or rollback. */
  dispatch: ReturnType<typeof waiter<void>>;
};

// Resolves once an asynchronous journal boundary has been crossed.
function waiter<T>() {
  let resolve!: (value: T) => void;
  const promise = new Promise<T>((done) => {
    resolve = done;
  });
  return { promise, resolve };
}

// The editor index and its keyed notification channel.
type EditorKind = 'drafts' | 'edits';

// React notification callback with no payload.
type Listener = () => void;

// Owns one tab's recovery graph, binary namespace, and publication/commit boundaries.
export class WorkbenchJournalStore {
  /** Latest graph; mutations compose synchronously even while a write is in flight. */
  private current: Local = { drafts: {}, edits: {}, pending: {} };
  /** Stable snapshot for non-typing consumers. */
  private cold: Cold = { local: { pending: this.current.pending }, ready: false };
  /** Tab namespace once ownership is established. */
  private tab = '';
  /** Deletions can arrive before the asynchronous journal handoff finishes. */
  private restoringDeletes: Set<string> | undefined = new Set();
  /** Cold React subscriptions share one channel. */
  private readonly coldListeners = new Set<Listener>();
  /** React draft subscriptions by task. */
  private readonly draftListeners = new Map<string, Set<Listener>>();
  /** React edit subscriptions by task. */
  private readonly editListeners = new Map<string, Set<Listener>>();
  /** Latest uncommitted handoff for each editor. */
  private readonly dirtyTails = new Map<string, Typing>();
  /** One File per known upload key. */
  private files = new Map<string, File>();
  /** Files that must be written before the next referencing journal. */
  private readonly unwritten = new Map<string, File>();
  /** Unreferenced keys and the first generation whose commit lets us retire them. */
  private readonly retired = new Map<string, number>();
  /** Transform cache scoped to immutable source nodes in this journal. */
  private readonly dehydrate = createDehydrator();
  /** Latest requested journal generation. */
  private writeGen = 0;
  /** Latest successfully stored journal generation. */
  private committedGen = 0;
  /** Whether the single-flight writer is active. */
  private writing = false;
  /** Unsettled reservations by the generation that must persist them. */
  private readonly waiters = new Map<number, Reservation>();
  /** Reservations not yet dispatched, keyed by operation identity rather than idempotency key. */
  private readonly reserving = new Map<Operation, Reservation>();

  /** Gets the authoritative journal for imperative mutations. */
  getLocal = () => this.current;

  /** Gets the current cold snapshot for React. */
  getCold = () => this.cold;

  /** Adds a listener to the cold channel. */
  subscribeCold = (listener: Listener) => {
    this.coldListeners.add(listener);
    return () => {
      this.coldListeners.delete(listener);
    };
  };

  /** Subscribes only to changes in the selected editor. */
  subscribeEditor(kind: EditorKind, id: string, listener: Listener) {
    const channel = kind === 'drafts' ? this.draftListeners : this.editListeners;
    const listeners = channel.get(id) ?? new Set<Listener>();
    channel.set(id, listeners);
    listeners.add(listener);
    return () => {
      listeners.delete(listener);
      if (!listeners.size) channel.delete(id);
    };
  }

  /** True while an uncommitted handoff exists, including an intentional erase. */
  tracksTyping(id: string) {
    for (const tail of this.dirtyTails.values()) if (tail.id === id) return true;
    return false;
  }

  /** Acquires ownership, restores the tab, and listens for a clean page exit. */
  open() {
    let active = true;
    let release: (() => void) | undefined;
    let handoff: (() => void) | undefined;
    const locks = navigator.locks;
    const restore = async () => {
      let tab = sessionStorage.getItem(tabKey) ?? randomId();
      // A duplicate may copy sessionStorage, but cannot take a live owner's lock.
      while (locks) {
        const held = await new Promise<boolean>((resolve, reject) => {
          void locks
            .request(lockName(tab), { ifAvailable: true }, (lock) => {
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
      this.tab = tab;
      const key = journalKey(tab);
      let recovered: Awaited<ReturnType<typeof readJournal>>;
      let orphan: string | undefined;
      let claimHTTP: (() => void) | undefined;
      if (locks) sessionStorage.setItem(tabKey, tab);
      else {
        // Plain HTTP only reuses a clean handoff, or copies a silent owner's snapshot.
        const previous = sessionStorage.getItem(liveKey);
        if (previous && previous !== tab) {
          recovered = await orphanedJournal(previous);
          if (!active) return;
          if (recovered) orphan = previous;
        }
        claimHTTP = () => {
          const channel = new BroadcastChannel(key);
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
        };
        if (!orphan) claimHTTP();
      }
      recovered ??= await readJournal(tab);
      if (!active) return;
      let state = recovered ? hydrate(recovered.stored, recovered.files) : this.current;
      const files = recovered?.files ?? new Map<string, File>();
      const tailKey = orphan ? journalKey(orphan) : key;
      const tail = sessionStorage.getItem(tailKey);
      if (tail) state = applyTyping(state, tail);
      if (orphan && files.size)
        await setMany(Array.from(files, ([id, file]) => [blobKey(tab, id), file]));
      // Deletions during restore join this write or the next one before the store becomes ready.
      let flush = !!(orphan || tail);
      let purged = false;
      const deleted = this.restoringDeletes;
      while (active && (flush || deleted?.size)) {
        if (deleted?.size) {
          state = withoutTasks(state, deleted);
          deleted.clear();
          purged = true;
        }
        await set(key, this.dehydrate(state));
        flush = false;
      }
      if (!active) return;
      // A crash mid-copy must leave sessionStorage pointing to the intact orphan.
      if (orphan) claimHTTP?.();
      if (tail) sessionStorage.removeItem(tailKey);
      this.restoringDeletes = undefined;
      this.files = files;
      if (purged || tail) {
        this.retireUnreachable(state, this.committedGen);
        this.deleteRetired();
      }
      this.cold = { ...this.cold, ready: true };
      this.publish(state);
    };
    const pageHide = (event: PageTransitionEvent) => {
      if (event.persisted) return;
      if (!this.restoringDeletes && this.dirtyTails.size)
        sessionStorage.setItem(
          journalKey(this.tab),
          JSON.stringify(Array.from(this.dirtyTails.values())),
        );
      handoff?.();
    };
    window.addEventListener('pagehide', pageHide);
    void restore().catch((error: unknown) => {
      if (active) {
        this.cold = { ...this.cold, ready: true };
        this.unavailable(error);
      }
    });
    return () => {
      active = false;
      window.removeEventListener('pagehide', pageHide);
      release?.();
      handoff?.();
    };
  }

  /** Updates the task draft, retaining deliberate erase-to-empty handoffs. */
  draft = (id: string, value: Draft) => {
    if (!this.cold.ready) return;
    const { drafts } = this.current;
    const updated = { ...drafts };
    if (value.text || value.images.length) updated[id] = value;
    else delete updated[id];
    this.changeEditor({ ...this.current, drafts: updated }, 'drafts', id, value);
  };

  /** Updates a held edit or replaces one row with another under the same queue hold. */
  edit = (id: string, value: Edit) => {
    if (!this.cold.ready) return;
    const old = this.current.edits[id];
    const switched =
      value.item !== old?.item || value.revision !== old?.revision || value.owner !== old?.owner;
    this.changeEditor(
      { ...this.current, edits: { ...this.current.edits, [id]: value } },
      'edits',
      id,
      value,
      value,
      switched,
    );
  };

  /** Saves a cold journal change, optionally releasing sources removed by that mutation. */
  save = (next: Local, collect = false) => {
    const gen = ++this.writeGen;
    if (collect) this.retireUnreachable(next, gen);
    this.publish(next);
    this.startWrite();
  };

  /** Clears deleted tasks before any late result can settle their journal entries. */
  purge(ids: ReadonlySet<string>) {
    if (this.restoringDeletes) {
      for (const id of ids) this.restoringDeletes.add(id);
      return;
    }
    for (const [key, tail] of this.dirtyTails) {
      if (ids.has(tail.id)) this.dirtyTails.delete(key);
    }
    this.save(withoutTasks(this.current, ids), true);
  }

  /** Reserves an operation synchronously and resolves only after its captured commit. */
  reserve(op: Operation, retry?: Operation) {
    const reservation: Reservation = {
      op,
      retry,
      commit: waiter<boolean>(),
      dispatch: waiter<void>(),
    };
    try {
      if (op.source) this.retain(op.source);
    } catch (error) {
      this.unavailable(error);
      return Promise.resolve(false);
    }
    this.reserving.set(op, reservation);
    this.waiters.set(this.writeGen + 1, reservation);
    this.save({ ...this.current, pending: { ...this.current.pending, [op.id]: op } });
    return reservation.commit.promise;
  }

  /** Returns a gate only for a newly reserved operation whose initial POST cannot yet be polled. */
  dispatchGate(op: Operation) {
    return this.reserving.get(op)?.dispatch.promise;
  }

  /** Releases polling after the POST starts, or if the reservation will never dispatch. */
  finishReservation(op: Operation) {
    const reservation = this.reserving.get(op);
    this.reserving.delete(op);
    reservation?.dispatch.resolve();
  }

  /** Publishes an editor change without scanning graph reachability on text/binding changes. */
  private changeEditor(
    next: Local,
    kind: EditorKind,
    id: string,
    value: Draft,
    hold?: Edit,
    switched = false,
  ) {
    const previous = this.current[kind][id];
    const oldImages = previous?.images ?? [];
    const imagesChanged =
      value.images !== oldImages &&
      (oldImages.length !== value.images.length ||
        oldImages.some((part, i) => part !== value.images[i]));
    const gen = ++this.writeGen;
    if (imagesChanged) this.retain(value);
    if (switched || (imagesChanged && oldImages.some((old) => !value.images.includes(old))))
      this.retireUnreachable(next, gen);
    if (switched) {
      this.publish(next);
    } else {
      const tail = {
        id,
        text: value.text,
        command: value.command,
        parts: value.images.map((image) => image.id),
        ...(hold && { item: hold.item, revision: hold.revision, owner: hold.owner }),
      };
      this.dirtyTails.set(typingKey(tail), tail);
      this.current = next;
      const channel = kind === 'drafts' ? this.draftListeners : this.editListeners;
      for (const listener of channel.get(id) ?? []) listener();
    }
    this.startWrite();
  }

  /** Registers new files and protects any key revived by a newer mutation. */
  private retain(source: Draft) {
    for (const part of source.images) {
      if (!('file' in part)) continue;
      if (!part.file) throw new Error(`Missing local attachment ${part.id}.`);
      this.retired.delete(part.id);
      if (this.files.has(part.id)) continue;
      this.files.set(part.id, part.file);
      this.unwritten.set(part.id, part.file);
    }
  }

  /** Marks garbage against the graph that removes its last reference. */
  private retireUnreachable(next: Local, gen: number) {
    const reachable = reachableBlobs(next);
    for (const id of this.files.keys()) {
      if (reachable.has(id)) this.retired.delete(id);
      else if (!this.retired.has(id)) this.retired.set(id, gen);
    }
  }

  /** Deletes only garbage whose replacing journal is already durable. */
  private deleteRetired() {
    const keys: string[] = [];
    for (const [id, gen] of this.retired) {
      if (gen > this.committedGen) continue;
      this.retired.delete(id);
      this.files.delete(id);
      this.unwritten.delete(id);
      keys.push(blobKey(this.tab, id));
    }
    if (keys.length) void delMany(keys).catch((error) => this.unavailable(error));
  }

  /** Publishes a cold change and notifies only the editor entries it replaced. */
  private publish(next: Local) {
    const previous = this.current;
    this.current = next;
    const { pending, failed, stops, created } = next;
    this.cold = { ...this.cold, local: { pending, failed, stops, created } };
    for (const [key, { id, item }] of this.dirtyTails) {
      const kind = item === undefined ? 'drafts' : 'edits';
      if (next[kind][id] !== previous[kind][id]) this.dirtyTails.delete(key);
    }
    const notify = (kind: EditorKind, channel: Map<string, Set<Listener>>) => {
      for (const [id, listeners] of channel) {
        if (next[kind][id] !== previous[kind][id]) for (const listener of listeners) listener();
      }
    };
    notify('drafts', this.draftListeners);
    notify('edits', this.editListeners);
    for (const listener of this.coldListeners) listener();
  }

  /** Starts immediately when idle; concurrent changes coalesce into the next generation. */
  private startWrite() {
    // A restore failure must not let fresh editor text overwrite the unread journal.
    if (this.writing || this.restoringDeletes) return;
    this.writing = true;
    void this.write();
  }

  /** Flushes a captured generation and settles only reservations included in that write. */
  private async write() {
    const gen = this.writeGen;
    const next = this.current;
    const tails = new Map(this.dirtyTails);
    const files = new Map(this.unwritten);
    try {
      if (files.size) {
        await setMany(Array.from(files, ([id, file]) => [blobKey(this.tab, id), file]));
        for (const [id, file] of files)
          if (this.unwritten.get(id) === file) this.unwritten.delete(id);
      }
      // Verify only captured reservations; typing never reads attachment keys.
      const reservedFiles = new Set<string>();
      for (const [target, { op }] of this.waiters) {
        if (target > gen) break;
        if (next.pending[op.id] !== op) continue;
        for (const part of op.source?.images ?? []) if ('file' in part) reservedFiles.add(part.id);
      }
      if (reservedFiles.size) await verifyBlobKeys(this.tab, reservedFiles);
      await set(journalKey(this.tab), this.dehydrate(next));
      this.committedGen = gen;
      for (const [key, tail] of tails)
        if (this.dirtyTails.get(key) === tail) this.dirtyTails.delete(key);
      this.deleteRetired();
      for (const [target, { commit }] of this.waiters) {
        if (target > gen) break;
        this.waiters.delete(target);
        commit.resolve(true);
      }
    } catch (error) {
      // Roll back before capturing any newer write, without rolling back newer typing.
      let pending: Local['pending'] | undefined;
      for (const [target, { op, retry, commit }] of this.waiters) {
        if (target > gen) break;
        this.waiters.delete(target);
        if (this.current.pending[op.id] === op) {
          pending ??= { ...this.current.pending };
          if (retry) pending[op.id] = retry;
          else delete pending[op.id];
        }
        this.finishReservation(op);
        commit.resolve(false);
      }
      if (pending) {
        const rolledBack = { ...this.current, pending };
        this.retireUnreachable(rolledBack, this.writeGen);
        this.publish(rolledBack);
      }
      this.unavailable(error);
    } finally {
      this.writing = false;
      if (gen < this.writeGen) this.startWrite();
    }
  }

  /** Surfaces the original storage error without changing the user-visible editor content. */
  private unavailable(error: unknown) {
    this.cold = { ...this.cold, storageError: `${storageUnavailable} ${String(error)}` };
    for (const listener of this.coldListeners) listener();
  }
}

// Optional during the shell handoff: existing consumers may pass the same store as a prop.
export const WorkbenchJournalContext = createContext<WorkbenchJournalStore | undefined>(undefined);

// Provides the shell-owned store without moving typing subscriptions up the tree.
export function WorkbenchJournalProvider({
  store,
  children,
}: {
  store: WorkbenchJournalStore;
  children: ReactNode;
}) {
  return createElement(WorkbenchJournalContext.Provider, { value: store }, children);
}

// Reads the provider or the temporary shell prop, without subscribing to editor updates.
function useJournal(fallback?: WorkbenchJournalStore) {
  const store = useContext(WorkbenchJournalContext) ?? fallback;
  if (!store) throw new Error('Workbench journal provider is missing.');
  return store;
}

// Subscribes to stops, creates, pending operations, and storage readiness, not typing.
export function useWorkbenchCold(store: WorkbenchJournalStore) {
  return useSyncExternalStore(store.subscribeCold, store.getCold);
}

// Selects a stable editor entry or primitive directly from the latest journal.
function useEditor<T>(
  kind: EditorKind,
  key: string,
  fallback: WorkbenchJournalStore | undefined,
  select: (local: Local) => T,
) {
  const store = useJournal(fallback);
  const subscribe = useCallback(
    (listener: Listener) => store.subscribeEditor(kind, key, listener),
    [store, kind, key],
  );
  return useSyncExternalStore(subscribe, () => select(store.getLocal()));
}

// Reads the current draft for one task, from context or the same store passed as a prop.
export function useDraft(key: string, fallback?: WorkbenchJournalStore) {
  return useEditor('drafts', key, fallback, (local) => local.drafts[key]);
}

// Reads the current held edit for one task, from context or the same store passed as a prop.
export function useQueueEdit(key: string, fallback?: WorkbenchJournalStore) {
  return useEditor('edits', key, fallback, (local) => local.edits[key]);
}

// Recovery cards only need to know whether the editor is empty, the same source, or newer work.
export function useRecoverySource(
  key: string,
  edit: boolean,
  source: Draft | undefined,
  fallback?: WorkbenchJournalStore,
) {
  const kind = edit ? 'edits' : 'drafts';
  return useEditor(kind, key, fallback, (local) => {
    if (!source) return 'same';
    const editor = local[kind][key];
    return editor === source ? 'same' : editor ? 'different' : 'empty';
  });
}
