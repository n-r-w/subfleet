import { QueryClient } from '@tanstack/react-query';
import { act, fireEvent, screen, waitFor } from '@testing-library/react';
import { expect, it, vi } from 'vitest';
import { FileAvailabilityStore } from '../state/fileAvailabilityStore';
import { alpha, beta, fleet } from '../test/lifecycle';
import { browse, page, StubEventSource } from '../test/shell';
import { activity, managed, peer, typeText } from '../test/workbench';

const renders = vi.hoisted(() => ({ sidebar: vi.fn(), header: vi.fn(), history: vi.fn() }));
vi.mock(import('../components/chats/Chats'), async (load) => {
  const actual = await load();
  return {
    ...actual,
    Chats: (props: Parameters<typeof actual.Chats>[0]) => {
      renders.sidebar();
      return <actual.Chats {...props} />;
    },
  };
});
vi.mock(import('../components/task/TaskHeader'), async (load) => {
  const actual = await load();
  return {
    ...actual,
    TaskHeader: (props: Parameters<typeof actual.TaskHeader>[0]) => {
      renders.header();
      return <actual.TaskHeader {...props} />;
    },
  };
});
vi.mock(import('../components/transcript/History'), async (load) => {
  const actual = await load();
  return {
    ...actual,
    History: (props: Parameters<typeof actual.History>[0]) => {
      renders.history();
      return <actual.History {...props} />;
    },
  };
});

/** Wait for the selected route's stream rather than the previous connection. */
async function subscription(id: string) {
  return waitFor(() => {
    const stream = StubEventSource.instances.at(-1);
    if (!stream) throw new Error('Missing stream');
    expect(new URL(stream.url, location.origin).searchParams.get('task')).toBe(id);
    return stream;
  });
}

/** Selects the chat, leaving the row menu untouched. */
async function select(title: string) {
  fireEvent.click(
    await screen.findByRole('button', { name: new RegExp(`^(?!Actions for).*${title}`) }),
  );
}

/** Finds the delivery action, which requires confirmed metadata even though draft typing does not. */
const send = () => screen.getByRole('button', { name: 'Send ↵' });

/** Prepares a nonempty local draft so only metadata confirmation gates sending. */
async function draft() {
  const field = await screen.findByLabelText('Instruction');
  await waitFor(() => expect(field).toHaveAttribute('contenteditable', 'true'));
  typeText(field, 'keep this draft');
}

// A warm empty chat needs no HTTP validation even if a different chat changed its queue.
it('opens one stream per switch and confirms a warm empty chat without REST reads', async () => {
  // Arrange two chats, an empty B and a mutable A snapshot.
  let queueRevision = 0;
  const { calls } = fleet([alpha, beta], {
    intercept(path) {
      if (path === `tasks/${alpha.id}`)
        return Response.json({
          ...managed,
          metadata_digest: `boot:a-${queueRevision}`,
          chat: { ...managed.chat, revision: queueRevision },
        });
      if (path === `tasks/${beta.id}`)
        return Response.json({ ...managed, task: beta, cursor: 0, metadata_digest: 'boot:b' });
    },
  });
  browse(`/tasks/${alpha.id}`);
  const a = await subscription(alpha.id);
  const fleetReads = () =>
    calls.filter(([path]) => path.startsWith('tasks?') || path === 'tasks/outcomes').length;
  const bReads = () => calls.filter(([path]) => path === `tasks/${beta.id}`).length;
  const beforeInitialSync = fleetReads();
  act(() => a.emitOpen());
  // Wait for the one-time initial stream-sync outcomes reconciliation before measuring task switches.
  await waitFor(() => expect(fleetReads()).toBe(beforeInitialSync + 1));
  const initialFleetReads = fleetReads();

  // Act: open uncached B, then return to A for an unrelated update.
  await select(beta.title);
  const b = await subscription(beta.id);
  act(() => b.emitOpen());
  // Assert one target lookup, one targeted replacement and no fleet reads.
  await draft();
  await waitFor(() => expect(send()).toBeEnabled());
  expect(bReads()).toBe(1);
  expect(StubEventSource.instances).toHaveLength(2);
  expect(fleetReads()).toBe(initialFleetReads);

  // Act: change A's queue revision and revisit the unchanged B.
  await select(alpha.title);
  const a2 = await subscription(alpha.id);
  act(() => a2.emitOpen());
  queueRevision++;
  act(() => {
    a2.emitEvent('task_changed', {});
    a2.emitEvent('fleet_changed', {});
  });
  await waitFor(() => expect(fleetReads()).toBe(initialFleetReads + 2));
  await select(beta.title);
  const b2 = await subscription(beta.id);
  act(() => b2.emitOpen({ synced: false }));
  // Assert B is locked until the exact empty cut is confirmed, with no B or fleet refetch.
  expect(send()).toBeDisabled();
  expect(new URL(b2.url, location.origin).searchParams.get('after_seq')).toBe('0');
  act(() => b2.emitEvent('stream_synced', { boot_id: 'boot', task_synced: true }));
  await waitFor(() => expect(send()).toBeEnabled());
  expect(bReads()).toBe(1);
  expect(fleetReads()).toBe(initialFleetReads + 2);
  expect(StubEventSource.instances).toHaveLength(4);
});

// Revealing a tab does not revoke a quiet reconnect's proof or accidentally unlock a mismatch.
it.each([true, false])('keeps hidden reconnect proof after reveal (match: %s)', async (match) => {
  // Arrange a confirmed attached task and track its metadata reads.
  const visibility = vi.spyOn(document, 'visibilityState', 'get').mockReturnValue('visible');
  const { calls } = fleet([alpha, beta]);
  browse(`/tasks/${alpha.id}`);
  const stream = await subscription(alpha.id);
  act(() => stream.emitOpen());
  await draft();
  await waitFor(() => expect(send()).toBeEnabled());
  const reads = () => calls.filter(([path]) => path === `tasks/${alpha.id}`).length;
  const initial = reads();
  try {
    // Act by receiving sync while hidden, then revealing before any independent mutation.
    visibility.mockReturnValue('hidden');
    await act(async () => {
      document.dispatchEvent(new Event('visibilitychange'));
      stream.emitError();
    });
    expect(send()).toBeDisabled();
    await act(async () => {
      stream.emitOpen({ synced: false });
      stream.emitEvent('stream_synced', { boot_id: 'boot', task_synced: match });
    });
    visibility.mockReturnValue('visible');
    await act(async () => document.dispatchEvent(new Event('visibilitychange')));

    // Assert a quiet match needs no read and a mismatch needs fresh metadata.
    expect(reads()).toBe(initial);
    if (match) expect(send()).toBeEnabled();
    else {
      expect(send()).toBeDisabled();
      await act(async () => stream.emitEvent('task_changed', {}));
      await waitFor(() => expect(send()).toBeEnabled());
      expect(reads()).toBe(initial + 1);
    }
  } finally {
    visibility.mockRestore();
  }
});

// A warm route can keep its prose while withholding cached grants until daemon identity is known.
it.each(['boot', 'next'])('gates cached transcript links until %s sync', async (boot) => {
  // Arrange a cached link and a reboot that issues a different token for the same text.
  let servingBoot = 'boot';
  const row = activity(7, 'turn_finished', 'Saved answer. [existing](file.md)');
  const batches: string[] = [];
  fleet([alpha, beta], {
    intercept(path) {
      if (path === `tasks/${alpha.id}`)
        return Response.json({
          ...managed,
          cursor: 7,
          metadata_digest: `${servingBoot}:task`,
          timeline: [
            {
              ...row,
              chat: { ...row.chat, file_links: [{ raw_target: 'file.md', token: servingBoot }] },
            },
          ],
        });
      if (path.startsWith('file-availability?')) {
        const tokens = new URLSearchParams(path.split('?')[1]).getAll('token');
        batches.push(...tokens);
        return Response.json({
          available: tokens.filter((token) => token === servingBoot),
          expired: [],
        });
      }
    },
  });
  browse(`/tasks/${alpha.id}`);
  const a = await subscription(alpha.id);
  act(() => a.emitOpen());
  expect(await screen.findByRole('link', { name: 'existing' })).toHaveAttribute(
    'href',
    '/files/boot',
  );
  await select(beta.title);
  const b = await subscription(beta.id);
  act(() => b.emitOpen());
  servingBoot = boot;
  await select(alpha.title);
  const reopened = await subscription(alpha.id);
  await act(async () => reopened.emitOpen({ synced: false }));

  // Assert that text stays visible, but the cached destination is not actionable before sync.
  await waitFor(() => expect(screen.getByText(/Saved answer/)).toBeVisible());
  expect(screen.queryByRole('link', { name: 'existing' })).not.toBeInTheDocument();

  // Act by confirming continuity or handing off to the new daemon.
  await act(async () =>
    reopened.emitEvent('stream_synced', { boot_id: boot, task_synced: boot === 'boot' }),
  );
  if (boot === 'next') {
    expect(screen.queryByRole('link', { name: 'existing' })).not.toBeInTheDocument();
    await act(async () => reopened.emitEvent('workspace_changed', { rev: 1 }));
  }
  // Assert immediate same-boot reuse; after restart only the new checked link is actionable.
  const link =
    boot === 'boot'
      ? screen.getByRole('link', { name: 'existing' })
      : await screen.findByRole('link', { name: 'existing' });
  expect(link).toHaveAttribute('href', `/files/${boot}`);
  if (boot === 'boot') expect(batches).toEqual(['boot']);
});

// The workspace frame is the sole reconciliation for a coupled opening mismatch.
it('reconciles an opening registry mismatch once across separate event turns', async () => {
  // Arrange a selected warm task and independently count metadata and Stop scope reads.
  let name = alpha.project.name;
  let finish!: (response: Response) => void;
  const refreshed = new Promise<Response>((resolve) => {
    finish = resolve;
  });
  let hold = false;
  const { calls } = fleet([alpha, beta], {
    intercept(path) {
      if (path === `tasks/${alpha.id}`) {
        if (hold) return refreshed;
        return Response.json({
          ...managed,
          metadata_digest: `boot:${name}`,
          task: { ...alpha, project: { ...alpha.project, name } },
        });
      }
    },
  });
  browse(`/tasks/${alpha.id}`);
  const a = await subscription(alpha.id);
  act(() => a.emitOpen());
  const reads = () => calls.filter(([path]) => path === `tasks/${alpha.id}`).length;
  const stops = () => calls.filter(([path]) => path === `tasks/${alpha.id}/stop-scope`).length;
  await waitFor(() => expect(stops()).toBe(1));
  await select(beta.title);
  const b = await subscription(beta.id);
  act(() => b.emitOpen());
  await select(alpha.title);
  const reopened = await subscription(alpha.id);
  name = 'Renamed project';
  hold = true;

  // Act: sync alone is not a request; the next browser event covers the task and workspace.
  await act(async () => {
    reopened.emitOpen({ synced: false });
    reopened.emitEvent('stream_synced', { boot_id: 'boot', task_synced: false });
  });
  expect(reads()).toBe(1);
  await act(async () => reopened.emitEvent('workspace_changed', { rev: 2 }));
  await waitFor(() => expect(reads()).toBe(2));
  expect(stops()).toBe(1);
  hold = false;
  await act(async () =>
    finish(
      Response.json({
        ...managed,
        metadata_digest: `boot:${name}`,
        task: { ...alpha, project: { ...alpha.project, name } },
      }),
    ),
  );
  await waitFor(() => expect(stops()).toBe(2));
  expect(reads()).toBe(2);

  // Act and assert: a later independent task mutation still refreshes both endpoints.
  await act(async () => reopened.emitEvent('task_changed', {}));
  await waitFor(() => {
    expect(reads()).toBe(3);
    expect(stops()).toBe(3);
  });
});

// A registry change invalidates inactive task metadata without retiring same-boot grants.
it('reads fresh project metadata when revisiting an inactive chat', async () => {
  // Arrange B as a cached chat and let A observe the registry signal.
  const reset = vi.spyOn(FileAvailabilityStore.prototype, 'setEpoch');
  let name = beta.project.name;
  let bReads = 0;
  fleet([alpha, beta], {
    intercept(path) {
      if (path !== `tasks/${beta.id}`) return;
      bReads++;
      return Response.json({
        ...managed,
        metadata_digest: `boot:${name}`,
        task: {
          ...beta,
          project: { ...beta.project, name },
        },
      });
    },
  });
  const { client } = browse(`/tasks/${beta.id}`);
  const b = await subscription(beta.id);
  act(() => b.emitOpen());
  await select(alpha.title);
  const a = await subscription(alpha.id);
  act(() => a.emitOpen());
  // Act: rename the project without a daemon restart.
  name = 'Renamed project';
  await act(async () => a.emitEvent('workspace_changed', { rev: 2 }));
  // Assert B was marked stale without fetching it in the background.
  expect(bReads).toBe(1);
  // Act and assert: revisiting B reads and displays the renamed project.
  await select(beta.title);
  await waitFor(() => {
    expect(bReads).toBe(2);
    expect(client.getQueryData(['task', beta.id])).toMatchObject({ task: { project: { name } } });
  });
  expect(reset).not.toHaveBeenCalled();
  reset.mockRestore();
});

// Both initial mixed reads and warm handoffs detect a silent boot change and retire grants.
it.each(['cold', 'warm', 'outcomes-only'])(
  'revalidates grants after a silent restart during a %s handoff',
  async (visit) => {
    // Arrange an older target digest and, on cold open, fleet cuts already from the new daemon.
    const reset = vi.spyOn(FileAvailabilityStore.prototype, 'setEpoch');
    let reads = 0;
    let restarted = visit !== 'warm';
    let finish!: (response: Response) => void;
    const refreshed = new Promise<Response>((resolve) => {
      finish = resolve;
    });
    fleet([alpha, beta], {
      intercept(path) {
        if (path.startsWith('tasks?') && restarted) {
          return Response.json({ ...page, fleet_cut: 'next:1:1' });
        }
        if (path === 'tasks/outcomes' && restarted)
          return Response.json({
            outcomes_cut: visit === 'outcomes-only' && reads < 2 ? 'boot:1' : 'next:1',
            outcomes: [],
          });
        if (path === `tasks/${alpha.id}`) {
          reads++;
          return reads > 1 && restarted
            ? refreshed
            : Response.json(
                visit === 'outcomes-only' ? { ...managed, metadata_digest: 'next:task' } : managed,
              );
        }
      },
    });
    browse(`/tasks/${alpha.id}`);
    let stream = await subscription(alpha.id);
    if (visit === 'warm') {
      act(() => stream.emitOpen());
      await select(beta.title);
      const b = await subscription(beta.id);
      act(() => b.emitOpen());
      restarted = true;
      await select(alpha.title);
      stream = await subscription(alpha.id);
    }
    // Act: the new daemon confirms its identity and accepts only its own task digest.
    await act(async () => {
      stream.emitOpen({ synced: false });
      stream.emitEvent('stream_synced', {
        boot_id: 'next',
        task_synced: visit === 'outcomes-only',
      });
      if (visit === 'warm') {
        stream.emitEvent('fleet_changed', {});
        stream.emitEvent('workspace_changed', { rev: 1 });
      } else if (visit === 'cold') stream.emitEvent('task_changed', {});
    });
    if (visit === 'outcomes-only') {
      await act(async () => stream.emitEvent('outcomes_changed', {}));
      // Assert sync did not preempt the guaranteed workspace reconciliation.
      expect(reads).toBe(1);
      await act(async () => stream.emitEvent('workspace_changed', { rev: 1 }));
    }
    // Assert one grant epoch reset and exactly one post-subscription read while controls are locked.
    await waitFor(() => expect(reads).toBe(2));
    expect(reset).toHaveBeenCalledExactlyOnceWith(1);
    await draft();
    expect(send()).toBeDisabled();
    // Act and assert: one fresh grant-bearing cut restores controls without opening another stream.
    await act(async () => finish(Response.json({ ...managed, metadata_digest: 'next:task' })));
    await waitFor(() => expect(send()).toBeEnabled());
    expect(StubEventSource.instances.at(-1)).toBe(stream);
    expect(reads).toBe(2);
    reset.mockRestore();
  },
);

// Background attention refreshes outcomes without touching any task or stop-scope request.
it('reads only outcomes on outcomes_changed', async () => {
  // Arrange a quiet, watched chat with active fleet observers.
  const { calls } = fleet([alpha, beta]);
  browse(`/tasks/${alpha.id}`);
  const stream = await subscription(alpha.id);
  await act(async () => stream.emitOpen());
  const start = calls.length;

  // Act by delivering a cursor-free attention signal from another chat.
  await act(async () => stream.emitEvent('outcomes_changed', {}));

  // Assert the only request was the outcomes refresh.
  expect(calls.slice(start).map(([path]) => path)).toEqual(['tasks/outcomes']);
});

// An omitted fleet cut must not let a response from before subscription resurrect a deleted chat.
it('fences the cutless list read and refreshes only the unproven family', async () => {
  // Arrange a pending stale page and a settled independent outcomes cut.
  let reads = 0;
  let outcomes = 0;
  let finish!: (response: Response) => void;
  const delayed = new Promise<Response>((resolve) => {
    finish = resolve;
  });
  peer((path) => {
    if (path === 'tasks/outcomes') {
      outcomes++;
      return Response.json({ outcomes_cut: 'boot:1', outcomes: [] });
    }
    if (path.startsWith('tasks?'))
      return ++reads === 1 ? delayed : Response.json({ ...page, tasks: [] });
  });
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false, staleTime: Infinity } },
  });
  client.setQueryData(['outcomes'], { outcomes_cut: 'boot:1', outcomes: [] });
  browse('/', { client });
  const stream = StubEventSource.instances[0];
  if (!stream) throw new Error('Missing fleet stream');
  const params = new URL(stream.url, location.origin).searchParams;
  expect(params.has('fleet_cut')).toBe(false);
  expect(params.get('outcomes_cut')).toBe('boot:1');
  // Act: establish the connection and release the stale, pre-deletion inventory.
  await act(async () => stream.emitOpen());
  await waitFor(() => expect(reads).toBe(2));
  await act(async () => finish(Response.json(page)));
  // Assert the old response cannot overwrite the post-subscription reconciliation.
  expect(
    client.getQueriesData<{ pages: Array<{ tasks: unknown[] }> }>({ queryKey: ['tasks'] })[0]?.[1]
      ?.pages[0]?.tasks,
  ).toEqual([]);
  expect(screen.queryByText(alpha.title)).not.toBeInTheDocument();
  // Initial stream_synced reconciles outcomes once to converge project-group memberships.
  await waitFor(() => expect(outcomes).toBe(1));
});

// Typing in a mounted Workbench only updates the editor subscribers.
it('does not render the sidebar, task header, or timeline on composer typing', async () => {
  // Arrange a fully loaded task and record renders after its composer is enabled.
  peer((path) =>
    path === `tasks/${alpha.id}`
      ? Response.json({ ...managed, timeline: [activity(9, 'text', 'Previous answer')] })
      : undefined,
  );
  browse(`/tasks/${alpha.id}`);
  const stream = await subscription(alpha.id);
  act(() => stream.emitOpen());
  await screen.findByText('Previous answer');
  await draft();
  await waitFor(() => expect(send()).toBeEnabled());
  for (const render of Object.values(renders)) {
    expect(render).toHaveBeenCalled();
    render.mockClear();
  }
  // Act: edit the draft through CodeMirror's typing transaction.
  const editor = screen.getByLabelText('Instruction');
  typeText(editor, 'isolated draft');
  // Assert the active editor changed while unrelated React components did not render.
  expect(editor).toHaveTextContent('isolated draft');
  for (const render of Object.values(renders)) expect(render).not.toHaveBeenCalled();
});
