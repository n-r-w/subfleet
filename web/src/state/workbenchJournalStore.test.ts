import 'fake-indexeddb/auto';
import { waitFor } from '@testing-library/react';
import * as idb from 'idb-keyval';
import { afterEach, expect, it, vi } from 'vitest';
import {
  applyTyping,
  blobKey,
  type Edit,
  journalKey,
  type Local,
  type Operation,
  type StoredLocal,
} from './workbenchJournal';
import { WorkbenchJournalStore } from './workbenchJournalStore';

vi.mock('idb-keyval', { spy: true });

// Storage is real fake IndexedDB; only fault scheduling and the host tab lifecycle are substituted.
const openTabs: (() => void)[] = [];
afterEach(() => {
  for (const close of openTabs.splice(0).reverse()) close();
  sessionStorage.clear();
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});

// Opens the journal against the current simulated browser session.
async function open() {
  const store = new WorkbenchJournalStore();
  openTabs.push(store.open());
  await waitFor(() => expect(store.getCold().ready).toBe(true));
  expect(store.getCold().storageError).toBeUndefined();
  return store;
}

// Constructs a browser File with clone support in the fake IndexedDB environment.
async function image(id: string) {
  const { File: NativeFile } = await vi.importActual<{ File: typeof File }>('node:buffer');
  return new NativeFile([id], `${id}.png`, { type: 'image/png' });
}

// A plain-HTTP crash recovery must copy exactly the reachable Files without treating silence as ownership.
it('copies a silent HTTP journal and every reachable File into a new tab namespace', async () => {
  // Arrange an orphan whose upload set spans all four independent recovery roots.
  const old = 'orphan';
  sessionStorage.setItem('subfleet:live-tab', old);
  vi.stubGlobal('navigator', {});
  const ref = (id: string) => ({ kind: 'local' as const, id });
  const saved = { id: 'saved', media_type: 'image/png', width: 1, height: 1, size: 2 };
  const draft = { text: 'draft', images: [ref('draft')] };
  const edit = {
    text: 'edit',
    images: [ref('edit'), saved, ref('draft')],
    item: 1,
    revision: 1,
    owner: 'hold',
    beforePause: 1,
  };
  const intent = { kind: 'queue', task: 'chat', body: { text: 'original' } } as const;
  const stored: StoredLocal = {
    drafts: { chat: draft },
    edits: { chat: edit },
    pending: {
      same: { id: 'same', intent, source: edit },
      waiting: { id: 'waiting', intent, source: { text: 'pending', images: [ref('pending')] } },
    },
    failed: {
      chat: [{ id: 'failure', intent, source: { text: 'failed', images: [ref('failure')] } }],
    },
  };
  const ids = ['draft', 'edit', 'pending', 'failure'];
  for (const id of [...ids, 'unused']) await idb.set(blobKey(old, id), await image(id));
  await idb.set(journalKey(old), stored);
  const writes = vi.spyOn(IDBObjectStore.prototype, 'put');

  // Act by recovering after the BroadcastChannel probe receives no owner reply.
  const store = await open();
  const tab = sessionStorage.getItem('subfleet:live-tab') ?? '';

  // Assert the copy uses the new namespace, keeps the ordered mixed attachment list and shares sources.
  expect(tab).not.toBe(old);
  expect(writes.mock.calls.map(([, key]) => key)).toEqual([
    ...ids.map((id) => blobKey(tab, id)),
    journalKey(tab),
  ]);
  const recovered = store.getLocal();
  expect(recovered.edits.chat).toBe(recovered.pending.same?.source);
  expect(recovered.edits.chat?.images.map((part) => part.id)).toEqual(['edit', 'saved', 'draft']);
  expect(
    recovered.drafts.chat?.images[0] && 'file' in recovered.drafts.chat.images[0]
      ? recovered.drafts.chat.images[0].file
      : null,
  ).toBe(
    recovered.edits.chat?.images[2] && 'file' in recovered.edits.chat.images[2]
      ? recovered.edits.chat.images[2].file
      : undefined,
  );
  for (const id of ids) {
    expect(await (await idb.get<File>(blobKey(tab, id)))?.text()).toBe(id);
    expect(await (await idb.get<File>(blobKey(old, id)))?.text()).toBe(id);
  }
  expect(await idb.get(blobKey(tab, 'unused'))).toBeUndefined();
  expect(await idb.get(journalKey(old))).toEqual(stored);
});

// A live plain-HTTP owner must answer duplication probes instead of lending its recovery state.
it('keeps duplicate HTTP tabs and their upload namespaces isolated', async () => {
  // Arrange a live owner with a committed draft and local upload.
  const old = 'live-http-owner';
  sessionStorage.setItem('subfleet:tab', old);
  vi.stubGlobal('navigator', {});
  const owner = await open();
  owner.draft('chat', {
    text: 'owner draft',
    images: [{ id: 'same', file: await image('owner') }],
  });
  await waitFor(async () =>
    expect((await idb.get<StoredLocal>(journalKey(old)))?.drafts.chat?.text).toBe('owner draft'),
  );

  // Act by opening a duplicate with the copied live-tab marker and attaching another file.
  const duplicate = await open();
  const tab = sessionStorage.getItem('subfleet:live-tab') ?? '';
  expect(duplicate.getLocal().drafts.chat).toBeUndefined();
  duplicate.draft('chat', {
    text: 'duplicate draft',
    images: [{ id: 'same', file: await image('duplicate') }],
  });
  await waitFor(async () =>
    expect((await idb.get<StoredLocal>(journalKey(tab)))?.drafts.chat?.text).toBe(
      'duplicate draft',
    ),
  );

  // Assert neither the original journal nor its blob was touched.
  expect(tab).not.toBe(old);
  expect((await idb.get<StoredLocal>(journalKey(old)))?.drafts.chat?.text).toBe('owner draft');
  expect(await (await idb.get<File>(blobKey(old, 'same')))?.text()).toBe('owner');
  expect(await (await idb.get<File>(blobKey(tab, 'same')))?.text()).toBe('duplicate');
});

// Garbage collection follows the generation removing the last reference, not the current editor alone.
it('protects blobs until the replacing journal commits and respects newer reservations', async () => {
  // Arrange a held row with a durably journaled local file and a gate on row replacement.
  const tab = 'blob-collection';
  const key = journalKey(tab);
  const upload = blobKey(tab, 'upload');
  sessionStorage.setItem('subfleet:tab', tab);
  const store = await open();
  const source: Edit = {
    item: 1,
    revision: 1,
    beforePause: 1,
    owner: 'hold',
    text: 'original',
    images: [{ id: 'upload', file: await image('upload') }],
  };
  store.edit('chat', source);
  await waitFor(async () => expect((await idb.get<StoredLocal>(key))?.edits.chat?.item).toBe(1));
  const real = await vi.importActual<typeof idb>('idb-keyval');
  let release!: () => void;
  const blocked = new Promise<void>((done) => {
    release = done;
  });
  let held = false;
  vi.mocked(idb.set).mockImplementation(async (name, value: Local, customStore) => {
    if (!held && name === key && value.edits.chat?.item === 2) {
      held = true;
      await blocked;
    }
    await real.set(name, value, customStore);
  });

  // Act by replacing the held row and reserving an operation with the old source during that write.
  store.edit('chat', { ...source, item: 2, text: 'different row', images: [] });
  expect(held).toBe(true);
  expect(await real.get<File>(upload)).toBeDefined();
  const op: Operation = {
    id: 'pending',
    intent: {
      kind: 'edit',
      task: 'chat',
      item: 1,
      body: { edit_owner: 'hold', revision: 1, text: source.text, image_ids: [''] },
    },
    source,
  };
  const reserved = store.reserve(op);
  release();
  expect(await reserved).toBe(true);
  store.finishReservation(op);

  // Assert the committed replacement did not delete the file a newer reservation reclaimed.
  expect(await real.get<File>(upload)).toBeDefined();
  expect((await real.get<StoredLocal>(key))?.pending.pending?.source?.images).toEqual([
    { kind: 'local', id: 'upload' },
  ]);

  // Act by settling the pending operation and retaining the source in a recoverable failure.
  store.save({ ...store.getLocal(), pending: {}, failed: { chat: [op] } }, true);

  // Assert that failure recovery still keeps the upload alive.
  await waitFor(async () =>
    expect((await real.get<StoredLocal>(key))?.failed?.chat).toHaveLength(1),
  );
  expect(await real.get<File>(upload)).toBeDefined();

  // Act by deleting the owning task, the final root for the upload.
  store.purge(new Set(['chat']));

  // Assert the blob is deleted only after the durable record no longer references it.
  await waitFor(async () => expect(await real.get(upload)).toBeUndefined());
  expect((await real.get<StoredLocal>(key))?.failed).toEqual({});
});

// Builds a committed local attachment for a tail replay.
async function part(id: string) {
  return { id, file: await image(id) };
}

// A pagehide tail can remove committed attachments without losing text or pending uploads.
it('restores a coalesced removal-only tail after pagehide', async () => {
  // Arrange committed images, including a file shared by a pending operation.
  const tab = 'removal-tail';
  const key = journalKey(tab);
  vi.stubGlobal('navigator', {});
  sessionStorage.setItem('subfleet:tab', tab);
  const store = await open();
  const [a, b, c, shared] = await Promise.all([part('a'), part('b'), part('c'), part('shared')]);
  const pending: Operation = {
    id: 'pending',
    intent: {
      kind: 'edit',
      task: 'hold',
      item: 1,
      body: { edit_owner: 'hold', revision: 1, text: '', image_ids: [''] },
    },
    source: { text: '', images: [shared] },
  };
  store.draft('chat', { text: 'old', images: [a, b, c] });
  store.draft('empty', { text: '', images: [shared] });
  expect(await store.reserve(pending)).toBe(true);
  store.finishReservation(pending);
  const real = await vi.importActual<typeof idb>('idb-keyval');
  // The held transaction belongs to the departing page and never completes.
  vi.mocked(idb.set).mockReturnValueOnce(new Promise<void>(() => {}));
  const command = {
    command: '/skill',
    kind: 'prompt_bound' as const,
    epoch: 2,
    capability_revision: 3,
  };

  // Act by leaving while the earlier write is held and the newer edits exist only in the tail.
  store.draft('chat', { text: 'earlier', images: [a, b, c] });
  store.draft('chat', { text: '/skill final', command, images: [a, c] });
  store.draft('empty', { text: '', images: [] });
  window.dispatchEvent(new Event('pagehide'));
  openTabs.pop()?.();
  expect((await real.get<StoredLocal>(key))?.drafts.chat?.text).toBe('old');
  const restored = await open();

  // Assert the restored graph keeps ordered parts and the pending source, but retires the orphan.
  expect(restored.getLocal().drafts.chat).toMatchObject({ text: '/skill final', command });
  expect(restored.getLocal().drafts.chat?.images.map(({ id }) => id)).toEqual(['a', 'c']);
  expect(restored.getLocal().drafts.empty).toBeUndefined();
  expect(restored.getLocal().pending.pending?.source?.images.map(({ id }) => id)).toEqual([
    'shared',
  ]);
  expect(await real.get(blobKey(tab, 'shared'))).toBeDefined();
  await waitFor(async () => expect(await real.get(blobKey(tab, 'b'))).toBeUndefined());
});

// A replay only changes a draft when the tail contains an admissible edit.
it('preserves identical sources and rejects unknown or reordered tail parts', async () => {
  // Arrange committed parts shared across several editor histories.
  const [a, b] = await Promise.all([part('a'), part('b')]);
  const draft = { text: 'unchanged', images: [a, b] };
  const state: Local = {
    drafts: { same: draft, unknown: draft, reordered: draft, removal: draft },
    edits: {},
    pending: {},
  };

  // Act by replaying identical, unresolvable, reordered and removal-only tails.
  const next = applyTyping(
    state,
    JSON.stringify([
      { id: 'same', text: draft.text, parts: ['a', 'b'] },
      { id: 'unknown', text: 'new', parts: ['z'] },
      { id: 'reordered', text: 'new', parts: ['b', 'a'] },
      { id: 'removal', text: draft.text, parts: ['b'] },
    ]),
  );

  // Assert only the removal changes source identity, reusing the committed binary part.
  expect(next.drafts.same).toBe(draft);
  expect(next.drafts.unknown).toBe(draft);
  expect(next.drafts.reordered).toBe(draft);
  expect(next.drafts.removal).not.toBe(draft);
  expect(next.drafts.removal?.images).toEqual([b]);
  expect(next.drafts.removal?.images[0]).toBe(b);
});

// Restoring multiple dirty tails respects erase-to-empty and discriminates cancelled/reopened holds.
it('restores valid typing tails without overwriting a reopened hold', async () => {
  // Arrange a clean handoff containing an intentional erase and tails for old and current holds.
  const tab = 'typing-array';
  const key = journalKey(tab);
  const hold = { owner: 'new', item: 1, revision: 4, beforePause: 1, text: '/skill', images: [] };
  const command = { command: '/skill', kind: 'prompt_bound', epoch: 2, capability_revision: 3 };
  await idb.set(key, {
    drafts: { erase: { text: 'erase me', images: [] } },
    edits: { stale: hold, active: hold },
    pending: {},
  } satisfies StoredLocal);
  vi.stubGlobal('navigator', {});
  sessionStorage.setItem('subfleet:tab', tab);
  sessionStorage.setItem(
    key,
    JSON.stringify([
      { id: 'erase', text: '', parts: [] },
      { id: 'stale', text: 'from old hold', item: 1, revision: 4, owner: 'old', parts: [] },
      { id: 'active', text: '/skill', command, item: 1, revision: 4, owner: 'new', parts: [] },
    ]),
  );

  // Act by opening the journal with both editors restored.
  const store = await open();

  // Assert only matching holds receive tails and storage is cleared after the combined write.
  expect(store.getLocal().drafts.erase).toBeUndefined();
  expect(store.getLocal().edits.stale).toEqual(hold);
  expect(store.getLocal().edits.active).toEqual({ ...hold, command });
  expect(sessionStorage.getItem(key)).toBeNull();
  expect(await idb.get<StoredLocal>(key)).toEqual(store.getLocal());
});
