import { EditorView } from '@codemirror/view';
import { act, fireEvent, screen, waitFor, within } from '@testing-library/react';
import { get, set } from 'idb-keyval';
import { expect, it } from 'vitest';
import type { Local, Operation } from '../state/workbenchJournal';
import { action, alpha, beta, fleet, project } from '../test/lifecycle';
import { browse, page, StubEventSource } from '../test/shell';
import { connect, managed, typeText } from '../test/workbench';

// A sidebar selection allows local typing before either a first read or a cached refresh finishes.
it.each(['first', 'cached'])('keeps the draft editable during a %s chat read', async (visit) => {
  // Arrange a pending detail read for the selected chat.
  const detail = `tasks/${alpha.id}`;
  let resolve!: (response: Response) => void;
  const pending = new Promise<Response>((done) => {
    resolve = done;
  });
  let defer = false;
  const { calls } = fleet([alpha, beta], {
    intercept: (path) => (defer && path === detail ? pending.then((r) => r.clone()) : undefined),
  });
  browse(`/tasks/${visit === 'cached' ? alpha.id : beta.id}`);
  await connect();
  if (visit === 'cached') {
    await screen.findByText(alpha.title, { selector: '.sf-task-head strong' });
    fireEvent.click(await screen.findByRole('button', { name: /^(?!Actions for).*Neighbor/ }));
  }
  await screen.findByText(beta.title, { selector: '.sf-task-head strong' });
  defer = true;
  const reads = calls.filter(([path]) => path === detail).length;

  // Act by switching chats and trying Enter while the detail read is still pending.
  fireEvent.click(await screen.findByRole('button', { name: /^(?!Actions for).*Plan migration/ }));
  if (visit === 'cached') await connect({ taskId: alpha.id, mismatch: true });
  await waitFor(() =>
    expect(calls.filter(([path]) => path === detail).length).toBeGreaterThan(reads),
  );
  const field = screen.getByRole('textbox', { name: 'Instruction' });
  field.focus();
  typeText(field, 'early draft');
  const editor = EditorView.findFromDOM(field);
  act(() => editor?.dispatch({ selection: { anchor: 3 } }));
  fireEvent.keyDown(field, { key: 'Enter' });
  const send = () => screen.getByRole('button', { name: 'Send ↵' });

  // Assert submission stays unavailable while editing is local.
  expect(send()).toBeDisabled();
  expect(calls.some(([path]) => path.endsWith('/messages'))).toBe(false);

  // Act by completing the detail read.
  await act(async () => resolve(Response.json(managed)));
  if (visit === 'first') await connect({ taskId: alpha.id });

  // Assert the editor keeps the text, focus and caret as delivery becomes available.
  await waitFor(() => expect(send()).toBeEnabled());
  expect(field).toHaveFocus();
  expect(field).toHaveTextContent('early draft');
  expect(editor?.state.selection.main.head).toBe(3);
});

// Holds a fixture's HTTP response until the test releases that request.
function responseGate() {
  let resolve!: (response: Response) => void;
  const promise = new Promise<Response>((done) => {
    resolve = done;
  });
  return { promise, resolve };
}

// A project conflict can invalidate the membership preview or fence an otherwise idle operation.
it.each(['stop', 'refreshed work', 'summary error', 'excluded'])(
  'handles a project delete conflict: %s',
  async (scenario) => {
    // Arrange two histories and a conflict that arrives together with a third history.
    const request = `projects/${project}?scope=all&stop_active=false`;
    let conflict = false;
    const { calls } = fleet([alpha, { ...beta, archived: true }], {
      intercept(path, items) {
        if (path === `projects/${project}/summary` && conflict && scenario === 'summary error')
          return Response.json({ error: 'Summary unavailable' }, { status: 500 });
        if (path === `projects/${project}/summary` && conflict && scenario === 'refreshed work')
          return Response.json({
            project: alpha.project,
            active_count: 2,
            archived_count: 1,
            running_chats: 2,
            active_subagents: 1,
            external_active_sessions: 1,
          });
        if (path !== request) return;
        conflict = true;
        items.set('new', { ...alpha, id: 'new' });
        return Response.json(
          {
            error: 'Lifecycle already in progress',
            running_chats: scenario === 'excluded' ? 0 : 1,
            active_subagents: 0,
            external_active_sessions: scenario === 'stop' ? 1 : 0,
          },
          { status: 409 },
        );
      },
    });
    browse();
    // Act by confirming the first preview without stop authorization.
    await action('Actions for alpha-repo', 'Delete project permanently');
    const initial = await screen.findByRole('dialog');
    expect(initial).toHaveTextContent(/2 total items.*1 active.*1 archived/i);
    fireEvent.click(within(initial).getByRole('button', { name: 'Delete project permanently' }));

    // Assert only a successful refreshed preview can authorize the confirmed retry.
    if (scenario === 'excluded' || scenario === 'summary error') {
      await screen.findByText(
        scenario === 'excluded' ? 'Lifecycle already in progress' : 'Summary unavailable',
      );
      await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument());
      expect(calls.filter(([path]) => path.startsWith(`projects/${project}?`))).toHaveLength(1);
      return;
    }
    await waitFor(() =>
      expect(screen.getByRole('dialog')).toHaveTextContent(/3 total items.*2 active.*1 archived/i),
    );
    const refreshed = screen.getByRole('dialog');
    expect(refreshed).toHaveTextContent(scenario === 'stop' ? '1 running chat' : '2 running chats');
    if (scenario === 'refreshed work') expect(refreshed).toHaveTextContent('1 active subagent');
    expect(calls.filter(([path]) => path.startsWith(`projects/${project}?`))).toHaveLength(1);
    expect(refreshed).toHaveTextContent(/external CLI processes.*not.*closed/i);
    // Wait until the refreshed confirmation button clears its loading state before clicking.
    fireEvent.click(await within(refreshed).findByRole('button', { name: 'Stop & Delete' }));
    await waitFor(() =>
      expect(
        calls.filter(([path]) => path.startsWith(`projects/${project}?`)).map(([path]) => path),
      ).toEqual([request, `projects/${project}?scope=all&stop_active=true`]),
    );
  },
);

// Cached active detail stays inspectable, but never mounts controls during an archived re-entry read.
it('waits for the archived snapshot before enabling controls on re-entry', async () => {
  // Arrange an active cached chat and defer its next archived snapshot.
  let resolve!: (response: Response) => void;
  const response = new Promise<Response>((done) => {
    resolve = done;
  });
  const detail = `tasks/${alpha.id}`;
  const { calls } = fleet([alpha, beta], {
    intercept: (path, items) =>
      path === detail && items.get(alpha.id)?.archived
        ? response.then((value) => value.clone())
        : undefined,
  });
  browse(`/tasks/${alpha.id}`);
  await connect();
  await screen.findByRole('textbox', { name: 'Instruction' });
  await waitFor(() =>
    expect(calls.some(([path]) => path.startsWith(`${detail}/stop-scope`))).toBe(true),
  );
  await action('Actions for Plan migration', 'Archive');
  await waitFor(() =>
    expect(screen.getByRole('button', { name: /^(?!Actions for).*Neighbor/ })).toHaveAttribute(
      'aria-current',
      'page',
    ),
  );

  // Act by reopening the archived task before its deferred read resolves.
  const reads = calls.filter(([path]) => path === detail).length;
  const stops = calls.filter(([path]) => path.startsWith(`${detail}/stop-scope`)).length;
  fireEvent.click(
    within(screen.getByRole('complementary', { name: 'Chats' })).getByRole('button', {
      name: /^Archive/,
    }),
  );
  fireEvent.click(await screen.findByRole('button', { name: /^(?!Actions for).*Plan migration/ }));
  await waitFor(() =>
    expect(calls.filter(([path]) => path === detail).length).toBeGreaterThan(reads),
  );

  // Assert cached content is visible without a composer or stop query.
  expect(screen.getByText('Plan migration', { selector: '.sf-task-head strong' })).toBeVisible();
  expect(screen.queryByRole('textbox', { name: 'Instruction' })).not.toBeInTheDocument();
  expect(calls.filter(([path]) => path.startsWith(`${detail}/stop-scope`))).toHaveLength(stops);
  expect(screen.queryByRole('button', { name: 'Delete permanently' })).toBeNull();
  await act(async () => resolve(Response.json({ ...managed, task: { ...alpha, archived: true } })));
  expect(
    await within(screen.getByRole('main')).findByRole('button', { name: 'Restore chat' }),
  ).toBeVisible();
});

// A confirmed archive from another tab uses the old visible order without deleting the local draft.
it('moves to the original neighbor after a fleet refresh archives the selected chat', async () => {
  // Arrange the selected chat between two neighbors and hold the archived detail response.
  let resolve!: (response: Response) => void;
  const response = new Promise<Response>((done) => {
    resolve = done;
  });
  const { items } = fleet([beta, alpha, { ...beta, id: 'forward', title: 'Forward' }], {
    intercept: (path, tasks) =>
      path === `tasks/${alpha.id}` && tasks.get(alpha.id)?.archived ? response : undefined,
  });
  browse(`/tasks/${alpha.id}`);
  await connect();
  typeText(await screen.findByRole('textbox', { name: 'Instruction' }), 'keep my draft');
  const key = `workbench:${sessionStorage.getItem('subfleet:tab') ?? sessionStorage.getItem('subfleet:live-tab')}`;
  await waitFor(async () =>
    expect((await get<Local>(key))?.drafts[alpha.id]?.text).toBe('keep my draft'),
  );

  // Act by removing the row and then confirming the archive in the task read.
  items.set(alpha.id, { ...alpha, archived: true });
  act(() => {
    const stream = StubEventSource.instances.at(-1);
    stream?.emitEvent('fleet_changed', {});
    stream?.emitEvent('task_changed', {});
  });
  await waitFor(() =>
    expect(
      screen.queryByRole('button', { name: /^(?!Actions for).*Plan migration/ }),
    ).not.toBeInTheDocument(),
  );
  expect(screen.getByRole('textbox', { name: 'Instruction' })).toBeVisible();
  await act(async () => resolve(Response.json({ ...managed, task: { ...alpha, archived: true } })));

  // Assert the forward tie from the former visible order and retained draft.
  await waitFor(() =>
    expect(
      within(screen.getByRole('complementary', { name: 'Chats' })).getByRole('button', {
        name: /^(?!Actions for).*Forward/,
      }),
    ).toHaveAttribute('aria-current', 'page'),
  );
  expect((await get<Local>(key))?.drafts[alpha.id]?.text).toBe('keep my draft');
});

// A project archive keeps only surviving visible neighbors, regardless of request order.
it.each([
  ['list first', true],
  ['detail first', true],
  ['list first', false],
  ['detail first', false],
] as const)('reconciles a remote project archive (%s, survivor: %s)', async (order, survivor) => {
  // Arrange two rows in the archived project and optionally an unrelated row.
  const other = {
    ...beta,
    id: 'other',
    title: 'Other project chat',
    project: { ...beta.project, key: 'other-project', name: 'Gamma' },
  };
  const survivors = survivor ? [other] : [];
  const detail = responseGate();
  const list = responseGate();
  let retired = false;
  const { calls, items } = fleet([alpha, beta, ...survivors], {
    intercept(path) {
      if (!retired) return;
      if (path === `tasks/${alpha.id}`) return detail.promise.then((response) => response.clone());
      if (path.startsWith('tasks?')) return list.promise.then((response) => response.clone());
    },
  });
  browse(`/tasks/${alpha.id}`);
  await connect();
  await screen.findByRole('textbox', { name: 'Instruction' });
  await screen.findByRole('button', { name: /^(?!Actions for).*Neighbor/ });

  // Act by archiving both project members and holding the two independent refreshes.
  const reads = calls.length;
  retired = true;
  items.set(alpha.id, { ...alpha, archived: true });
  items.set(beta.id, { ...beta, archived: true });
  act(() => {
    const stream = StubEventSource.instances.at(-1);
    stream?.emitEvent('fleet_changed', {});
    stream?.emitEvent('task_changed', {});
  });
  await waitFor(() => {
    expect(calls.slice(reads).some(([path]) => path.startsWith('tasks?'))).toBe(true);
    expect(calls.slice(reads).some(([path]) => path === `tasks/${alpha.id}`)).toBe(true);
  });
  const listResponse = () =>
    Response.json({
      ...page,
      tasks: survivors.map((task) => ({ group_key: task.project.key, task })),
      groups: survivors.map((task) => ({
        key: task.project.key,
        count: 1,
        waiting_count: 0,
        on_hold_count: 0,
      })),
      archived_count: 2,
      total: survivors.length,
      matching: survivors.length,
    });
  const detailResponse = () => Response.json({ ...managed, task: { ...alpha, archived: true } });
  if (order === 'list first') {
    await act(async () => list.resolve(listResponse()));
    await waitFor(() =>
      expect(
        screen.queryByRole('button', { name: /^(?!Actions for).*Neighbor/ }),
      ).not.toBeInTheDocument(),
    );
    expect(screen.getByRole('textbox', { name: 'Instruction' })).toBeVisible();
    await act(async () => detail.resolve(detailResponse()));
  } else {
    await act(async () => detail.resolve(detailResponse()));
    expect(await screen.findByRole('button', { name: 'Restore chat' })).toBeVisible();
    await act(async () => list.resolve(listResponse()));
  }

  // Assert no archived sibling is selected, even when it was the nearest former row.
  await waitFor(() => {
    if (survivor)
      expect(
        screen.getByRole('button', { name: /^(?!Actions for).*Other project chat/ }),
      ).toHaveAttribute('aria-current', 'page');
    else expect(StubEventSource.instances.at(-1)?.url).not.toContain('task=');
    expect(screen.queryByRole('button', { name: 'Restore chat' })).not.toBeInTheDocument();
  });
});

// Receipt loss reconciles known missing owners and preserves readable owners and unknown creations.
it('checks known owners of recovered missing receipts', async () => {
  // Arrange three unselected journal owners: deleted, archived, and not yet receipted.
  const { calls } = fleet([{ ...beta, archived: true }], {
    intercept: (path) =>
      path.startsWith('operations/')
        ? Response.json({ error: 'Missing receipt' }, { status: 404 })
        : undefined,
  });
  const draft = { text: 'keep', images: [] };
  const op = (id: string, task: string, admitted: boolean): Operation => ({
    id,
    intent: { kind: 'send', task, body: { text: 'message' } },
    receipt: admitted
      ? { operation_id: id, task_id: task, epoch: 1, kind: 'send', disposition: 'admitted' }
      : undefined,
  });
  const pending: Local['pending'] = {
    deleted: op('deleted', alpha.id, true),
    archived: op('archived', beta.id, true),
    lost: op('lost', 'missing', false),
    uncertain: {
      id: 'uncertain',
      intent: {
        kind: 'create',
        body: { physical_cwd: '/work', cwd: '/work', configuration: 'demo', revision: '1' },
      },
    },
  };
  const key = 'workbench:receipt-recovery';
  sessionStorage.setItem('subfleet:tab', 'receipt-recovery');
  await set(key, {
    drafts: { [alpha.id]: draft, [beta.id]: draft, missing: draft, unknown: draft },
    edits: {},
    pending,
  } satisfies Local);

  // Act by reconnecting the journal owner, without selecting a task.
  browse();
  await connect();

  // Assert only confirmed deleted work is removed from the polling journal.
  await waitFor(async () => expect((await get<Local>(key))?.pending.deleted).toBeUndefined());
  await waitFor(async () => expect((await get<Local>(key))?.pending.lost).toBeUndefined());
  await waitFor(() => expect(calls.some(([path]) => path === `tasks/${beta.id}`)).toBe(true));
  await waitFor(async () => expect((await get<Local>(key))?.pending.uncertain?.error).toBeTruthy());
  const saved = await get<Local>(key);
  expect(saved?.drafts).toEqual({ [beta.id]: draft, unknown: draft });
  expect(saved?.pending.archived).toEqual(pending.archived);
  expect(calls.some(([path]) => path === 'tasks/unknown')).toBe(false);

  // Act by restarting live polling, then assert the deleted operation is not polled again.
  const polls = (id: string) => calls.filter(([path]) => path === `operations/${id}`).length;
  const archivedPolls = polls('archived');
  const deletedPolls = polls('deleted');
  act(() => StubEventSource.instances.at(-1)?.emitError());
  await connect();
  await waitFor(() => expect(polls('archived')).toBeGreaterThan(archivedPolls));
  expect(polls('deleted')).toBe(deletedPolls);
});

// An owner-read failure is visible without settling the journal; a later receipt clears the error.
it('reports owner probe errors and clears them on receipt recovery', async () => {
  // Arrange a pending rename and hold its receipt until the task snapshot is ready.
  const first = responseGate();
  const operation = {
    operation_id: 'rename',
    task_id: alpha.id,
    epoch: 1,
    kind: 'rename',
    disposition: 'completed',
  } as const;
  let recovered = false;
  let failOwner = false;
  fleet([alpha], {
    intercept(path) {
      if (path === 'operations/rename')
        return recovered
          ? Response.json(operation)
          : first.promise.then((response) => response.clone());
      if (failOwner && path === `tasks/${alpha.id}`)
        return Response.json({ error: 'Owner read unavailable' }, { status: 500 });
    },
  });
  const key = 'workbench:probe-error';
  sessionStorage.setItem('subfleet:tab', 'probe-error');
  await set(key, {
    drafts: {},
    edits: {},
    pending: {
      rename: {
        id: 'rename',
        intent: { kind: 'rename', task: alpha.id, body: { title: 'Updated' } },
      },
    },
  } satisfies Local);
  browse(`/tasks/${alpha.id}`);
  await connect();
  await screen.findByRole('textbox', { name: 'Instruction' });

  // Act by returning a missing receipt followed by a failed owner probe.
  failOwner = true;
  await act(async () =>
    first.resolve(Response.json({ error: 'Missing receipt' }, { status: 404 })),
  );

  // Assert a failed probe is distinct from a failed operation.
  expect(await screen.findByText('Operation status unavailable')).toBeVisible();
  expect(screen.queryByText('Owner read unavailable')).toBeNull();
  fireEvent.click(screen.getByRole('button', { name: 'Retry' }));
  expect(await screen.findByText('Owner read unavailable')).toBeVisible();
  expect((await get<Local>(key))?.pending.rename).toBeDefined();

  // Act on another connection after the receipt becomes readable again.
  recovered = true;
  failOwner = false;
  act(() => StubEventSource.instances.at(-1)?.emitError());
  await connect();

  // Assert receipt settlement removes the journal entry and its diagnostic.
  await waitFor(async () => expect((await get<Local>(key))?.pending.rename).toBeUndefined());
  expect(screen.queryByText('Operation status unavailable')).not.toBeInTheDocument();
});

// Archive starts expanded and counts hidden items without modifying active disclosure.
it('keeps archive project collapse independent from active projects', async () => {
  // Arrange an active collapsed project with one archived chat.
  fleet([alpha, { ...beta, archived: true }]);
  localStorage.setItem('subfleet:collapsed-projects', JSON.stringify([project]));
  browse();
  const group = () =>
    screen.findByRole('button', { name: /^(?!Actions for).*alpha-repo/, expanded: false });
  await group();

  // Act in Archive and collapse its initially expanded project.
  fireEvent.click(screen.getByRole('button', { name: /^Archive/ }));
  expect(await screen.findByRole('button', { name: /^(?!Actions for).*Neighbor/ })).toBeVisible();
  fireEvent.click(
    await screen.findByRole('button', { name: /^(?!Actions for).*alpha-repo/, expanded: true }),
  );

  // Assert the count and unchanged Active disclosure.
  expect(await group()).toHaveTextContent(/alpha-repo\s*1/);
  fireEvent.click(screen.getByRole('button', { name: /Back to chats/ }));
  expect(await group()).toBeVisible();
});
