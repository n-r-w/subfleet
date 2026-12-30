import 'fake-indexeddb/auto';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { act, render, renderHook, waitFor } from '@testing-library/react';
import * as idb from 'idb-keyval';
import type { PropsWithChildren } from 'react';
import { afterEach, expect, it, vi } from 'vitest';
import { useWorkbench } from './useWorkbench';
import { blobKey, journalKey, type Local, type StoredLocal } from './workbenchJournal';
import { useDraft, usePendingEdit, type WorkbenchJournalStore } from './workbenchJournalStore';

vi.mock('idb-keyval', { spy: true });

// Controls the moment at which a simulated storage or network boundary settles.
function gate<T>() {
  let resolve!: (value: T) => void;
  const promise = new Promise<T>((done) => {
    resolve = done;
  });
  return { promise, resolve };
}

// Node's native multipart parser creates Files that fake IndexedDB can structured-clone.
async function nativeImage(name: string, text: string) {
  const { File: NativeFile } = await vi.importActual<{ File: typeof File }>('node:buffer');
  return new NativeFile([text], name, { type: 'image/png' });
}

// Represents a secure browser's exclusive non-blocking Web Locks acquisition.
function secureBrowser() {
  const held = new Set<string>();
  vi.stubGlobal('navigator', {
    locks: {
      request: async (
        name: string,
        _options: unknown,
        acquire: (lock: object | null) => unknown,
      ) => {
        await Promise.resolve();
        if (held.has(name)) return acquire(null);
        held.add(name);
        try {
          return await acquire({});
        } finally {
          held.delete(name);
        }
      },
    },
  });
}

// Mounts the real journal and polling hook with a private query cache.
function mount() {
  const client = new QueryClient();
  return renderHook(({ live }) => useWorkbench(live, undefined, vi.fn(), vi.fn()), {
    initialProps: { live: true },
    wrapper: ({ children }: PropsWithChildren) => (
      <QueryClientProvider client={client}>{children}</QueryClientProvider>
    ),
  });
}

// Simulates opening an existing secure tab journal.
function secureTab(tab: string) {
  sessionStorage.clear();
  sessionStorage.setItem('subfleet:tab', tab);
  secureBrowser();
  return mount();
}

afterEach(() => {
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});

// Identifies and records a single editor subscription to the shared test journal.
type EditorProbeProps = {
  /** Task whose editor is observed. */
  id: string;
  /** Journal owned by the work hook under test. */
  store: WorkbenchJournalStore;
  /** Records each render and its selected text. */
  observe: (text: string | undefined) => void;
};

// Observes one draft render without lifting its subscription into the test shell.
function DraftView({ id, store, observe }: EditorProbeProps) {
  const draft = useDraft(id, store);
  observe(draft?.text);
  return null;
}

// Observes the held queue editor independently of the corresponding draft.
function EditView({ id, store, observe }: EditorProbeProps) {
  const edit = usePendingEdit(id, store);
  observe(edit?.text);
  return null;
}

// Draft and queue typing stay within the matching editor subscriber, not the shell.
it('keeps shell and other editor subscriptions cold during typing', async () => {
  // Arrange a cold subscriber and three editor consumers, with a held queue row.
  const tab = 'cold-subscription';
  const { result } = secureTab(tab);
  await waitFor(() => expect(result.current.ready).toBe(true));
  const hold = { item: 1, revision: 1, owner: 'hold', beforePause: 1, text: 'queue', images: [] };
  act(() => result.current.edit('chat', hold));
  const cold = result.current;
  const updated = vi.fn();
  const unrelated = vi.fn();
  const heldEdit = vi.fn();
  render(
    <>
      <DraftView id="chat" store={cold.store} observe={updated} />
      <DraftView id="other" store={cold.store} observe={unrelated} />
      <EditView id="chat" store={cold.store} observe={heldEdit} />
    </>,
  );

  // Act by typing 35 times before the first write settles.
  act(() => {
    for (let i = 1; i <= 35; i++) result.current.draft('chat', { text: 'a'.repeat(i), images: [] });
  });

  // Assert only the selected draft receives the burst and reaches durable storage.
  await waitFor(async () =>
    expect((await idb.get<StoredLocal>(journalKey(tab)))?.drafts.chat?.text).toBe('a'.repeat(35)),
  );
  expect(result.current).toBe(cold);
  expect(updated).toHaveBeenLastCalledWith('a'.repeat(35));
  expect(unrelated).toHaveBeenCalledTimes(1);
  expect(heldEdit).toHaveBeenCalledTimes(1);

  // Act on the held edit without changing its row or owner.
  act(() => result.current.edit('chat', { ...hold, text: '' }));

  // Assert only the held edit receives its erase-to-empty change.
  expect(result.current).toBe(cold);
  expect(heldEdit).toHaveBeenLastCalledWith('');
  expect(updated).toHaveBeenCalledTimes(2);
  expect(unrelated).toHaveBeenCalledTimes(1);
});

// A secure duplicate copies the tab marker but cannot acquire the existing owner's Web Lock.
it('starts an empty secure journal when another document owns the copied tab key', async () => {
  // Arrange an existing owner with a committed draft and a copied tab marker.
  const tab = 'locked-tab';
  const owner = secureTab(tab);
  await waitFor(() => expect(owner.result.current.ready).toBe(true));
  act(() => owner.result.current.draft('chat', { text: 'only in original', images: [] }));
  await waitFor(async () =>
    expect((await idb.get<StoredLocal>(journalKey(tab)))?.drafts.chat?.text).toBe(
      'only in original',
    ),
  );

  // Act by opening a second document with the same session tab marker.
  const duplicate = mount();
  await waitFor(() => expect(duplicate.result.current.ready).toBe(true));

  // Assert the lock owner and the new tab do not share editor content or namespace.
  expect(sessionStorage.getItem('subfleet:tab')).not.toBe(tab);
  expect(duplicate.result.current.store.getLocal().drafts.chat).toBeUndefined();
  expect(owner.result.current.store.getLocal().drafts.chat?.text).toBe('only in original');
});

// A typing burst changes only the lightweight record and hands off exact editor content on exit.
it('restores a clean typing tail without rewriting journaled Files', async () => {
  // Arrange a real IndexedDB journal with one already committed local attachment.
  const tab = 'attachment-tail';
  const key = journalKey(tab);
  const imageKey = blobKey(tab, 'image');
  const real = await vi.importActual<typeof idb>('idb-keyval');
  const writes = vi.spyOn(IDBObjectStore.prototype, 'put');
  const first = secureTab(tab);
  await waitFor(() => expect(first.result.current.ready).toBe(true));
  const file = await nativeImage('one.png', 'image bytes');
  const images = [{ id: 'image', file }];
  act(() => first.result.current.draft('chat', { text: '/skill', images }));
  await waitFor(async () =>
    expect((await real.get<StoredLocal>(key))?.drafts.chat?.text).toBe('/skill'),
  );
  expect((await real.get<File>(imageKey))?.name).toBe('one.png');

  // Act by keeping subsequent writes in flight as typing and command selection continue.
  const blocked = gate<void>();
  const captured = gate<void>();
  vi.mocked(idb.set).mockImplementation(async (name, value, store) => {
    if (name === key) {
      captured.resolve();
      await blocked.promise;
      throw new Error('Renderer exited before commit');
    }
    await real.set(name, value, store);
  });
  const command = {
    command: '/skill',
    kind: 'prompt_bound',
    epoch: 1,
    capability_revision: 2,
  } as const;
  const text = `/skill ${'a'.repeat(35)}`;
  act(() => {
    for (let i = 1; i <= 35; i++)
      first.result.current.draft('chat', { text: `/skill ${'a'.repeat(i)}`, images, command });
  });
  await captured.promise;

  // Assert a clean exit saves the exact typing tail, without any blob rewrite.
  act(() => window.dispatchEvent(new Event('pagehide')));
  expect(JSON.parse(sessionStorage.getItem(key) ?? 'null')).toEqual([
    { id: 'chat', text, command, parts: ['image'] },
  ]);
  expect(writes.mock.calls.filter(([, name]) => name === imageKey)).toHaveLength(1);
  first.unmount();
  await act(async () => blocked.resolve());
  vi.mocked(idb.set).mockImplementation(real.set);

  // Act by reloading the same tab, using the existing session handoff.
  const second = mount();
  await waitFor(() => expect(second.result.current.ready).toBe(true));

  // Assert recovery commits the text, original command binding and ordered file reference.
  expect(sessionStorage.getItem(key)).toBeNull();
  expect((await real.get<StoredLocal>(key))?.drafts.chat).toEqual({
    text,
    command,
    images: [{ kind: 'local', id: 'image' }],
  });
  const restored = second.result.current.store.getLocal().drafts.chat?.images[0];
  expect(restored && 'file' in restored ? await restored.file.text() : null).toBe('image bytes');
  expect(writes.mock.calls.filter(([, name]) => name === imageKey)).toHaveLength(1);
});

// Idle persistence starts immediately, and a crash without pagehide cannot expose a newer dirty tail.
it('restores exactly the last IndexedDB commit after an abrupt exit', async () => {
  // Arrange a ready idle journal and a gate before its second write.
  const tab = 'abrupt-exit';
  const key = journalKey(tab);
  const first = secureTab(tab);
  await waitFor(() => expect(first.result.current.ready).toBe(true));
  const real = await vi.importActual<typeof idb>('idb-keyval');
  const blocked = gate<void>();
  vi.mocked(idb.set).mockImplementation(async (name, value: Local, store) => {
    if (value.drafts.chat?.text === 'not committed') {
      await blocked.promise;
      throw new Error('Renderer exited before commit');
    }
    await real.set(name, value, store);
  });
  const start = vi.mocked(idb.set).mock.calls.length;

  // Act by typing once when idle, then by typing a second time and exiting without pagehide.
  act(() => first.result.current.draft('chat', { text: 'committed', images: [] }));
  expect(idb.set).toHaveBeenCalledTimes(start + 1);
  await waitFor(async () =>
    expect((await real.get<StoredLocal>(key))?.drafts.chat?.text).toBe('committed'),
  );
  act(() => first.result.current.draft('chat', { text: 'not committed', images: [] }));
  first.unmount();
  await act(async () => blocked.resolve());
  vi.mocked(idb.set).mockImplementation(real.set);
  const second = mount();
  await waitFor(() => expect(second.result.current.ready).toBe(true));

  // Assert reload did not see the abandoned mutation.
  expect(second.result.current.store.getLocal().drafts.chat?.text).toBe('committed');
});

// Reconnecting while the first write is blocked must not turn a reservation into a 404 retry.
it('dispatches the first POST exactly once after a slow reservation commits', async () => {
  // Arrange a slow IndexedDB commit and a receipt endpoint returning not found.
  const tab = 'slow-reservation';
  const key = journalKey(tab);
  const real = await vi.importActual<typeof idb>('idb-keyval');
  const durable = gate<void>();
  const captured = gate<void>();
  vi.mocked(idb.set).mockImplementation(async (name, value: Local, store) => {
    if (name === key && Object.keys(value.pending).length) {
      captured.resolve();
      await durable.promise;
    }
    await real.set(name, value, store);
  });
  const post = gate<Response>();
  const posts: string[] = [];
  let receipted = false;
  const fetch = vi.fn(async (input: string, init?: RequestInit) => {
    if (!input.endsWith('/messages') || init?.method !== 'POST') {
      if (receipted && input.endsWith(`/operations/${posts[0]}`))
        return Response.json({ task_id: 'chat', operation_id: posts[0], disposition: 'completed' });
      return Response.json({}, { status: 404 });
    }
    const { operation_id } = JSON.parse(String((init.body as FormData).get('metadata')));
    expect((await real.get<StoredLocal>(key))?.pending[operation_id]).toBeDefined();
    posts.push(operation_id);
    return post.promise;
  });
  vi.stubGlobal('fetch', fetch);
  const { result, rerender } = secureTab(tab);
  await waitFor(() => expect(result.current.ready).toBe(true));

  // Act by submitting twice and reconnecting while the reservation is still uncommitted.
  const intent = { kind: 'send', task: 'chat', body: { text: 'hello' } } as const;
  let first: Promise<unknown> | undefined;
  act(() => {
    result.current.draft('chat', { text: 'hello', images: [] });
    first = result.current.run(intent);
    void result.current.run(intent);
  });
  await captured.promise;
  rerender({ live: false });
  rerender({ live: true });
  await act(async () => {});

  // Assert reconnect neither polls nor dispatches the uncommitted operation.
  expect(fetch).not.toHaveBeenCalled();

  // Act by committing the reservation, then reconnecting again while its POST response hangs.
  await act(async () => durable.resolve());
  await waitFor(() => expect(posts).toHaveLength(1));
  receipted = true;
  rerender({ live: false });
  rerender({ live: true });

  // Assert double submit dispatched once and reconnect recovered the already-dispatched receipt.
  await waitFor(async () =>
    expect((await real.get<StoredLocal>(key))?.drafts.chat).toBeUndefined(),
  );
  await act(async () => {
    post.resolve(
      Response.json({ task_id: 'chat', operation_id: posts[0], disposition: 'completed' }),
    );
    await first;
  });
  expect(posts).toHaveLength(1);
});

// Failed admission writes must be rolled back before coalesced newer typing is made durable.
it('does not persist a failed reservation in the trailing write', async () => {
  // Arrange a gate that fails only the first reservation, rather than its trailing write.
  const tab = 'failed-reservation';
  const key = journalKey(tab);
  const { result } = secureTab(tab);
  await waitFor(() => expect(result.current.ready).toBe(true));
  const real = await vi.importActual<typeof idb>('idb-keyval');
  const blocked = gate<void>();
  const captured = gate<void>();
  let first = true;
  vi.mocked(idb.set).mockImplementation(async (name, value: Local, store) => {
    if (name === key && first && Object.keys(value.pending).length) {
      first = false;
      captured.resolve();
      await blocked.promise;
      throw new Error('Failed admission write');
    }
    await real.set(name, value, store);
  });
  const fetch = vi.fn();
  vi.stubGlobal('fetch', fetch);

  // Act by submitting, typing a replacement during the outstanding write, and failing the write.
  let submitted: Promise<unknown> | undefined;
  act(() => {
    result.current.draft('chat', { text: 'original', images: [] });
    submitted = result.current.run({ kind: 'send', task: 'chat', body: { text: 'original' } });
  });
  await captured.promise;
  act(() => result.current.draft('chat', { text: 'newer', images: [] }));
  await act(async () => {
    blocked.resolve();
    await submitted;
  });

  // Assert newer typing was persisted without the unposted reservation.
  await waitFor(async () =>
    expect((await real.get<StoredLocal>(key))?.drafts.chat?.text).toBe('newer'),
  );
  expect((await real.get<StoredLocal>(key))?.pending).toEqual({});
  expect(result.current.storageError).toContain('Failed admission write');
  expect(fetch).not.toHaveBeenCalled();
});

// Neither a pending retry nor a new submission can omit a missing persisted upload.
it('blocks POST before recovering a journal with a missing File', async () => {
  // Arrange a broken blob reference, as if the browser lost the upload key.
  const tab = 'missing-file';
  const source = { text: 'missing upload', images: [{ id: 'gone', kind: 'local' as const }] };
  const intent = { kind: 'send' as const, task: 'chat', body: { text: source.text } };
  await idb.set(journalKey(tab), {
    drafts: { chat: source },
    edits: {},
    pending: { id: { id: 'id', intent, source } },
  } satisfies StoredLocal);
  const fetch = vi.fn();
  vi.stubGlobal('fetch', fetch);

  // Act by reopening the tab and attempting a submission.
  const { result } = secureTab(tab);
  await waitFor(() => expect(result.current.ready).toBe(true));
  await act(async () => {
    result.current.draft('chat', { text: 'still editable', images: [] });
    await result.current.run(intent);
  });

  // Assert storage errors gate submissions and editor writes without replacing the broken journal.
  expect(result.current.storageError).toContain('gone');
  expect(result.current.enabled).toBe(false);
  expect(fetch).not.toHaveBeenCalled();
  expect((await idb.get<StoredLocal>(journalKey(tab)))?.pending.id?.source).toEqual(source);
});

// A File retained by the editor is not enough if its durable key is gone at reservation time.
it('rejects sending an in-memory attachment whose durable blob key disappeared', async () => {
  // Arrange a journaled file that is still in the open editor when storage loses its blob key.
  const tab = 'missing-live-file';
  const { result } = secureTab(tab);
  await waitFor(() => expect(result.current.ready).toBe(true));
  const file = await nativeImage('missing.png', 'image bytes');
  act(() =>
    result.current.draft('chat', { text: 'missing upload', images: [{ id: 'gone', file }] }),
  );
  await waitFor(async () =>
    expect((await idb.get<StoredLocal>(journalKey(tab)))?.drafts.chat?.images).toHaveLength(1),
  );
  await idb.del(blobKey(tab, 'gone'));
  const fetch = vi.fn(async () => Response.json({}));
  vi.stubGlobal('fetch', fetch);

  // Act by trying to submit the editor contents.
  await act(async () => {
    await result.current.run({ kind: 'send', task: 'chat', body: { text: 'missing upload' } });
  });

  // Assert the operation was neither dispatched nor stored as awaiting a receipt.
  expect(fetch).not.toHaveBeenCalled();
  expect(result.current.storageError).toContain('gone');
  expect((await idb.get<StoredLocal>(journalKey(tab)))?.pending).toEqual({});
});

// One upload list survives a lost POST, a retry, an admitted reload, and a later refusal.
it('retries and restores the original multipart order while preserving later edits', async () => {
  // Arrange two uploads and an API peer that loses the first POST response.
  const tab = 'retry-files';
  const key = journalKey(tab);
  const native = await vi.importActual<{ File: typeof File; Blob: typeof Blob }>('node:buffer');
  vi.stubGlobal('File', native.File);
  vi.stubGlobal('Blob', native.Blob);
  const data = await new Response(new URLSearchParams()).formData();
  vi.stubGlobal('FormData', data.constructor);
  const first = await nativeImage('first.png', 'first bytes');
  const second = await nativeImage('second.png', 'second bytes');
  const body = { text: 'original' };
  const intent = { kind: 'send', task: 'chat', body } as const;
  const submissions: { id: string; text: string; bytes: string[] }[] = [];
  let refused = false;
  vi.stubGlobal(
    'fetch',
    vi.fn(async (url: string, init?: RequestInit) => {
      if (url.endsWith('/messages')) {
        const form = init?.body as FormData;
        const { operation_id: id, text } = JSON.parse(String(form.get('metadata')));
        const bytes = await Promise.all(
          form.getAll('images').map((file) => (typeof file === 'string' ? file : file.text())),
        );
        submissions.push({ id, text, bytes });
        if (submissions.length === 1) throw new Error('Lost POST response');
        return Response.json({ operation_id: id, task_id: 'chat', disposition: 'admitted' });
      }
      if (url.includes('/operations/')) {
        return refused
          ? Response.json({
              operation_id: submissions[0]?.id,
              task_id: 'chat',
              disposition: 'failed',
              delivery: 'refused',
            })
          : Response.json({}, { status: 404 });
      }
      return Response.json({});
    }),
  );
  const initial = secureTab(tab);
  await waitFor(() => expect(initial.result.current.ready).toBe(true));

  // Act by submitting, then replacing the editor with later work before the response settles.
  await act(async () => {
    initial.result.current.draft('chat', {
      text: body.text,
      images: [
        { id: 'first', file: first },
        { id: 'second', file: second },
      ],
    });
    const submitted = initial.result.current.run(intent);
    initial.result.current.draft('chat', { text: 'newer', images: [] });
    await submitted;
  });
  const id = submissions[0]?.id ?? '';
  await waitFor(async () =>
    expect((await idb.get<StoredLocal>(key))?.pending[id]?.error).toBeTruthy(),
  );
  initial.unmount();

  // Act by reloading and retrying the pending operation without changing the later editor.
  const reloaded = mount();
  await waitFor(() => expect(reloaded.result.current.pending('chat')?.id).toBe(id));
  await act(async () => {
    await reloaded.result.current.run(intent, reloaded.result.current.pending('chat'));
  });

  // Assert the same idempotency key and bytes are dispatched in the original order.
  expect(submissions).toEqual([
    { id, text: body.text, bytes: ['first bytes', 'second bytes'] },
    { id, text: body.text, bytes: ['first bytes', 'second bytes'] },
  ]);
  expect(reloaded.result.current.store.getLocal().drafts.chat?.text).toBe('newer');
  await waitFor(async () =>
    expect((await idb.get<StoredLocal>(key))?.pending[id]?.receipt?.disposition).toBe('admitted'),
  );
  reloaded.unmount();

  // Act by recovering the admitted operation after the daemon reports refusal.
  refused = true;
  const settled = mount();
  await waitFor(() => expect(settled.result.current.local.failed?.chat?.[0]?.id).toBe(id));

  // Assert failure did not consume later text; then clear it and restore the original draft.
  expect(settled.result.current.store.getLocal().drafts.chat?.text).toBe('newer');
  const failure = settled.result.current.local.failed?.chat?.[0];
  if (!failure) throw new Error('Expected recoverable refusal.');
  act(() => {
    settled.result.current.draft('chat', { text: '', images: [] });
    settled.result.current.consume('chat', failure, true);
  });
  const restored = settled.result.current.store.getLocal().drafts.chat;
  expect(restored?.text).toBe(body.text);
  expect(
    await Promise.all(
      restored?.images.map((image) => ('file' in image ? image.file.text() : image.id)) ?? [],
    ),
  ).toEqual(['first bytes', 'second bytes']);
});
