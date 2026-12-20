import { act, fireEvent, screen, waitFor, within } from '@testing-library/react';
import { get, set } from 'idb-keyval';
import { expect, it } from 'vitest';
import type { Local, Operation } from '../state/workbenchJournal';
import { action, alpha, beta, fleet, project } from '../test/lifecycle';
import { browse, StubEventSource } from '../test/shell';
import { connect, managed, typeText } from '../test/workbench';

// A project conflict can invalidate the membership preview or fence an otherwise idle operation.
it.each(['stop', 'summary error', 'excluded'])(
  'handles a project delete conflict: %s',
  async (scenario) => {
    // Arrange two histories and a conflict that arrives together with a third history.
    const request = `projects/${project}?scope=all&stop_active=false`;
    let conflict = false;
    const { calls } = fleet([alpha, { ...beta, archived: true }], {
      intercept(path, items) {
        if (path === `projects/${project}/summary` && conflict && scenario === 'summary error')
          return Response.json({ error: 'Summary unavailable' }, { status: 500 });
        if (path !== request) return;
        conflict = true;
        items.set('new', { ...alpha, id: 'new' });
        return Response.json(
          {
            error: 'Lifecycle already in progress',
            running_chats: scenario === 'excluded' ? 0 : 1,
            active_subagents: 0,
            external_active_sessions: scenario === 'excluded' ? 0 : 1,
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
    if (scenario !== 'stop') {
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
    expect(refreshed).toHaveTextContent('1 running chat');
    expect(refreshed).toHaveTextContent(/external CLI processes.*not.*closed/i);
    fireEvent.click(within(refreshed).getByRole('button', { name: 'Stop & Delete' }));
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
  fireEvent.click(screen.getByRole('button', { name: /^Archive/ }));
  fireEvent.click(await screen.findByRole('button', { name: /^(?!Actions for).*Plan migration/ }));
  await waitFor(() =>
    expect(calls.filter(([path]) => path === detail).length).toBeGreaterThan(reads),
  );

  // Assert cached content is visible without a composer or stop query.
  expect(screen.getByText('Plan migration', { selector: '.sf-task-head strong' })).toBeVisible();
  expect(screen.queryByRole('textbox', { name: 'Instruction' })).not.toBeInTheDocument();
  expect(calls.filter(([path]) => path.startsWith(`${detail}/stop-scope`))).toHaveLength(stops);
  await act(async () => resolve(Response.json({ ...managed, task: { ...alpha, archived: true } })));
  expect(await screen.findByRole('button', { name: 'Restore chat' })).toBeVisible();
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
  act(() => StubEventSource.instances.at(-1)?.emitEvent('fleet_changed', {}));
  await waitFor(() =>
    expect(
      screen.queryByRole('button', { name: /^(?!Actions for).*Plan migration/ }),
    ).not.toBeInTheDocument(),
  );
  expect(screen.getByRole('textbox', { name: 'Instruction' })).toBeVisible();
  await act(async () => resolve(Response.json({ ...managed, task: { ...alpha, archived: true } })));

  // Assert the forward tie from the former visible order and retained draft.
  await waitFor(() =>
    expect(screen.getByRole('button', { name: /^(?!Actions for).*Forward/ })).toHaveAttribute(
      'aria-current',
      'page',
    ),
  );
  expect((await get<Local>(key))?.drafts[alpha.id]?.text).toBe('keep my draft');
});

// Receipt loss reconciles only an admitted operation whose owning task is also gone.
it('checks owners of recovered missing receipts without purging archived or unreceipted work', async () => {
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
    intent: { kind: 'send', task, body: { text: 'message' }, images: [] },
    receipt: admitted
      ? { operation_id: id, task_id: task, epoch: 1, kind: 'send', disposition: 'admitted' }
      : undefined,
  });
  const pending = {
    deleted: op('deleted', alpha.id, true),
    archived: op('archived', beta.id, true),
    uncertain: op('uncertain', 'unknown', false),
  };
  const key = 'workbench:receipt-recovery';
  sessionStorage.setItem('subfleet:tab', 'receipt-recovery');
  await set(key, {
    drafts: { [alpha.id]: draft, [beta.id]: draft, unknown: draft },
    edits: {},
    pending,
  } satisfies Local);

  // Act by reconnecting the journal owner, without selecting a task.
  browse();
  await connect();

  // Assert only confirmed deleted work is removed from the polling journal.
  await waitFor(async () => expect((await get<Local>(key))?.pending.deleted).toBeUndefined());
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

// Archive starts expanded and counts hidden items without modifying active disclosure.
it('keeps archive project collapse independent from active projects', async () => {
  // Arrange an active collapsed project with one archived chat.
  fleet([alpha, { ...beta, archived: true }]);
  localStorage.setItem('subfleet:collapsed-projects', JSON.stringify([project]));
  browse();
  const group = () => screen.findByRole('button', { name: /alpha-repo/, expanded: false });
  await group();

  // Act in Archive and collapse its initially expanded project.
  fireEvent.click(screen.getByRole('button', { name: /^Archive/ }));
  expect(await screen.findByRole('button', { name: /^(?!Actions for).*Neighbor/ })).toBeVisible();
  fireEvent.click(await screen.findByRole('button', { name: /alpha-repo/, expanded: true }));

  // Assert the count and unchanged Active disclosure.
  expect(await group()).toHaveTextContent(/alpha-repo\s*1/);
  fireEvent.click(screen.getByRole('button', { name: /Back to chats/ }));
  expect(await group()).toBeVisible();
});
