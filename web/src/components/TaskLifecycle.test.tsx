import { act, fireEvent, screen, waitFor, within } from '@testing-library/react';
import { get, set } from 'idb-keyval';
import { expect, it } from 'vitest';
import { type Local, stopKey } from '../state/workbenchJournal';
import { ALPHA_PROJECT, browse, page, StubEventSource } from '../test/shell';
import { connect, managed, peer, ready, typeText } from '../test/workbench';

const alpha = managed.task;
const beta = { ...alpha, id: 'beta', title: 'Neighbor' };
const project = ALPHA_PROJECT.key;

function fleet(
  initial = [alpha, beta],
  options: { failed?: boolean; conflict?: boolean; nested?: boolean } = {},
) {
  const items = new Map(initial.map((item) => [item.id, { ...item }]));
  const calls: [string, Record<string, string>][] = [];
  const ids = (archived: boolean) =>
    [...items.values()].filter((item) => item.archived === archived);
  peer((path, body) => {
    calls.push([path, body]);
    const [url = '', query] = path.split('?');
    const params = new URLSearchParams(query);
    const [, itemId = ''] = url.split('/');
    const child = {
      id: 'child',
      root_orchestrator_id: alpha.id,
      agent: 'Worker',
      status: 'running',
      created_at: alpha.latest_activity_at,
      latest_activity_at: alpha.latest_activity_at,
    };
    if (!url && options.nested)
      return Response.json({
        session: child,
        entries: [],
        history: [],
        last_event_seq: 0,
        subagent_roles: {},
      });
    if (url === 'tasks') {
      const archived = params.get('archived') === 'true';
      const match = (item: typeof alpha) =>
        item.title.toLowerCase().includes(params.get('q') ?? '');
      const visible = ids(archived).filter(match);
      return Response.json({
        ...page,
        tasks: visible.map((task) => ({ group_key: task.project.key, task })),
        groups: [{ key: project, count: visible.length }],
        total: ids(archived).length,
        matching: visible.length,
        archived_count: ids(true).length,
        archive_matches: ids(true).filter(match).length,
      });
    }
    if (url === `projects/${project}/summary`)
      return Response.json({
        project: ALPHA_PROJECT,
        active_count: ids(false).length,
        archived_count: ids(true).length,
        running_chats: 0,
        active_subagents: 0,
        external_active_sessions: 0,
      });
    if (url === 'archive' || url === `projects/${project}` || params.has('stop_active')) {
      const removed =
        url === 'archive' || params.get('scope') === 'archived'
          ? ids(true).map(({ id }) => id)
          : url === `projects/${project}`
            ? [...items.keys()]
            : [itemId];
      for (const id of removed) items.delete(id);
      return Response.json({ deleted_ids: removed });
    }
    const mutation = /^(tasks|projects)\/([^/]+)\/(archive|restore)$/.exec(url);
    if (mutation) {
      const archived = mutation[3] === 'archive';
      if (archived && options.conflict && !body.stop_active)
        return Response.json(
          {
            error: 'Active work',
            running_chats: 0,
            active_subagents: 2,
            external_active_sessions: 1,
          },
          { status: 409 },
        );
      const target = mutation[1] === 'tasks' ? [itemId] : ids(!archived).map(({ id }) => id);
      const batch: unknown = body.task_ids;
      const changed = target.filter(
        (id) => items.has(id) && (!Array.isArray(batch) || batch.includes(id)),
      );
      for (const id of changed) {
        const item = items.get(id);
        if (item) item.archived = archived;
      }
      return Response.json({ task_ids: changed, archived });
    }
    if (/^tasks\/(?!outcomes$)[^/]+$/.test(url)) {
      const task = items.get(itemId);
      return task
        ? Response.json({
            ...managed,
            task,
            sessions: options.nested && task.id === alpha.id ? [child] : [],
            chat:
              task.kind === 'managed'
                ? options.failed
                  ? { ...ready, status: 'failed', can_send: false, can_open: true }
                  : ready
                : undefined,
          })
        : Response.json({ error: 'Task not found' }, { status: 404 });
    }
  });
  return { calls, items };
}

async function action(trigger: string, label: string) {
  fireEvent.click(await screen.findByRole('button', { name: trigger }));
  fireEvent.click(await screen.findByRole('menuitem', { name: label }));
}

// Archive search is discoverable even when active search has no results.
it('preserves the query when following Archive matches and distinguishes the empty states', async () => {
  // Arrange an archived-only match.
  fleet([alpha, { ...beta, archived: true }]);
  browse();
  // Act through active search and the Archive match hint.
  fireEvent.change(screen.getByRole('textbox', { name: 'Search chats' }), {
    target: { value: 'neighbor' },
  });
  fireEvent.click(await screen.findByRole('button', { name: /1 match in Archive/ }));
  const search = screen.getByRole('textbox', { name: 'Search archive' });
  // Assert matching state and then clear a no-match search.
  expect(search).toHaveValue('neighbor');
  await screen.findByRole('button', { name: /^(?!Actions for).*Neighbor/ });
  fireEvent.change(search, { target: { value: 'missing' } });
  await screen.findByText('No matching archived items');
  fireEvent.click(screen.getByRole('button', { name: 'Clear search' }));
  // Act and assert the destructive footer flow.
  fireEvent.click(await screen.findByRole('button', { name: /Empty archive/ }));
  const dialog = await screen.findByRole('dialog');
  expect(dialog).toHaveTextContent(/active.*unaffected/i);
  fireEvent.click(within(dialog).getByRole('button', { name: 'Empty archive' }));
  await screen.findByText('Archive is empty');
  expect(screen.queryByRole('button', { name: /Empty archive/ })).toBeNull();
});

// An idle archive selects the visible neighbor; Undo returns keyboard focus to the restored chat.
it('archives from the row, navigates to a neighbor, and activates and focuses on Undo', async () => {
  // Arrange a selected active chat with a neighbor.
  fleet();
  browse(`/tasks/${alpha.id}`);
  await connect();
  // Act and assert the immediate archive and navigation.
  await action('Actions for Plan migration', 'Archive');
  await waitFor(() =>
    expect(screen.getByRole('button', { name: /^(?!Actions for).*Neighbor/ })).toHaveAttribute(
      'aria-current',
      'page',
    ),
  );
  // Act and assert the one-shot focus after restore.
  fireEvent.click(await screen.findByRole('button', { name: 'Undo' }));
  await waitFor(() =>
    expect(
      screen.getByRole('button', { name: /^(?!Actions for).*Plan migration/ }),
    ).toHaveAttribute('aria-current', 'page'),
  );
  await waitFor(() => expect(document.activeElement).toHaveClass('cm-content'));
});

// Archived details are read-only even when opened directly from the active workspace.
it.each([false, true])(
  'restores a collapsed chat and directs focus to its available editor or recovery (%s)',
  async (failed) => {
    // Arrange an archived managed chat and a collapsed project.
    const { calls } = fleet([{ ...alpha, archived: true }, beta], { failed });
    localStorage.setItem('subfleet:collapsed-projects', JSON.stringify([project]));
    browse(`/tasks/${alpha.id}`);
    await connect();
    // Assert archived detail has no stop preview or mutations.
    await screen.findByText('Archived', { selector: '.sf-pill' });
    if (!failed) expect(screen.getByText('No recorded events')).toBeVisible();
    expect(screen.queryByRole('button', { name: 'Rename chat' })).toBeNull();
    expect(calls.some(([path]) => path.includes('stop-scope'))).toBe(false);
    // Act from the read-only bar and verify restored selection and focus.
    fireEvent.click(screen.getByRole('button', { name: 'Restore chat' }));
    await waitFor(() =>
      expect(
        screen.getByRole('button', { name: /^(?!Actions for).*Plan migration/ }),
      ).toHaveAttribute('aria-current', 'page'),
    );
    await waitFor(() =>
      failed
        ? expect(screen.getByRole('button', { name: 'Retry launch' })).toHaveFocus()
        : expect(document.activeElement).toHaveClass('cm-content'),
    );
    expect(calls.some(([path]) => path.endsWith('/open'))).toBe(false);
  },
);

// A structured active-work conflict promotes an idle archive click to a stop confirmation.
it('escalates header archive conflicts using live counts and external CLI wording', async () => {
  // Arrange a stale idle header.
  const { calls } = fleet([alpha], { conflict: true });
  browse(`/tasks/${alpha.id}`);
  // Act through the header menu.
  await action('Task actions', 'Archive');
  // Assert the escalation is truthful and confirm the explicit stop.
  const dialog = await screen.findByRole('dialog');
  expect(dialog).toHaveTextContent('2 active subagents');
  expect(dialog).toHaveTextContent(/external CLI processes.*not.*closed/i);
  expect(dialog).toHaveTextContent(/repository files.*not.*affected/i);
  fireEvent.click(within(dialog).getByRole('button', { name: 'Stop & Archive' }));
  await waitFor(() =>
    expect(calls).toContainEqual([`tasks/${alpha.id}/archive`, { stop_active: true }]),
  );
});

// A project archive Undo sends the exact committed batch, not all older Archive items.
it('undoes only the project batch and shows a whole-project delete breakdown', async () => {
  // Arrange older Archive history outside the newly archived batch.
  const { items, calls } = fleet([alpha, beta, { ...beta, id: 'older', archived: true }]);
  browse();
  // Act through the project menu and Undo.
  await action('Actions for alpha-repo', 'Archive project');
  fireEvent.click(await screen.findByRole('button', { name: 'Undo' }));
  // Assert exact batch membership and confirm the separate delete preview.
  await waitFor(() =>
    expect(calls).toContainEqual([
      `projects/${project}/restore`,
      { task_ids: [alpha.id, beta.id] },
    ]),
  );
  expect(items.get('older')?.archived).toBe(true);
  await action('Actions for alpha-repo', 'Delete project permanently');
  const dialog = await screen.findByRole('dialog');
  expect(dialog).toHaveTextContent(/3 total items.*2 active.*1 archived/i);
  fireEvent.click(within(dialog).getByRole('button', { name: 'Delete project permanently' }));
  await waitFor(() => expect(items.size).toBe(0));
});

// An idle row deletion must be explicitly confirmed, even for an open task.
it('anchors idle delete at the row and redirects after confirmation', async () => {
  // Arrange an idle chat and another visible row.
  const { items } = fleet();
  browse(`/tasks/${alpha.id}`);
  // Act through the row menu.
  await action('Actions for Plan migration', 'Delete permanently');
  // Assert the irreversible action is guarded by the anchored popover.
  const popover = await screen.findByRole('tooltip');
  expect(popover).toHaveTextContent(/repository files.*not.*affected/i);
  expect(items.has(alpha.id)).toBe(true);
  // Act outside the confirmation and assert that it dismisses without deleting.
  fireEvent.pointerDown(screen.getByRole('textbox', { name: 'Search chats' }));
  fireEvent.mouseDown(screen.getByRole('textbox', { name: 'Search chats' }));
  await waitFor(() => expect(screen.queryByRole('tooltip')).toBeNull());
  expect(items.has(alpha.id)).toBe(true);
  // Act through the same anchor and confirm.
  await action('Actions for Plan migration', 'Delete permanently');
  fireEvent.click(
    within(await screen.findByRole('tooltip')).getByRole('button', { name: 'Delete permanently' }),
  );
  await waitFor(() => expect(items.has(alpha.id)).toBe(false));
  await waitFor(() =>
    expect(screen.getByRole('button', { name: /^(?!Actions for).*Neighbor/ })).toHaveAttribute(
      'aria-current',
      'page',
    ),
  );
});

// A fleet deletion purges another task's draft without removing the current draft.
it('reconciles non-selected and selected deletions over the fleet stream', async () => {
  // Arrange two independently edited managed chats.
  const { items } = fleet();
  browse(`/tasks/${alpha.id}`);
  await connect();
  typeText(await screen.findByRole('textbox', { name: 'Instruction' }), 'deleted draft');
  fireEvent.click(await screen.findByRole('button', { name: /^(?!Actions for).*Neighbor/ }));
  await waitFor(() =>
    expect(screen.getByRole('textbox', { name: 'Instruction' })).not.toHaveTextContent(
      'deleted draft',
    ),
  );
  typeText(screen.getByRole('textbox', { name: 'Instruction' }), 'keep me');
  // Act and assert that removing the non-selected task does not interrupt the current chat.
  items.delete(alpha.id);
  act(() => StubEventSource.instances.at(-1)?.emitEvent('tasks_deleted', { task_ids: [alpha.id] }));
  await waitFor(() =>
    expect(screen.queryByRole('button', { name: /^(?!Actions for).*Plan migration/ })).toBeNull(),
  );
  expect(screen.getByRole('textbox', { name: 'Instruction' })).toHaveTextContent('keep me');
  await waitFor(async () => {
    const tab =
      sessionStorage.getItem('subfleet:live-tab') ?? sessionStorage.getItem('subfleet:tab');
    const local = await get<{ drafts: Record<string, { text: string }> }>(`workbench:${tab}`);
    expect(local?.drafts).toEqual({
      [beta.id]: { text: 'keep me', images: [], command: undefined },
    });
  });
  // Act and assert a selected task deletion with no remaining neighbor.
  items.delete(beta.id);
  act(() => StubEventSource.instances.at(-1)?.emitEvent('tasks_deleted', { task_ids: [beta.id] }));
  await screen.findByText('Choose a chat to inspect its activity');
});

// A row rename activates the chat and opens the same inline title editor.
it('starts inline rename from a different managed chat row', async () => {
  // Arrange two active chats, with the other chat already selected.
  fleet();
  browse(`/tasks/${beta.id}`);
  // Act from the first row's menu.
  await action('Actions for Plan migration', 'Rename');
  // Assert the title editor belongs to the task opened by the menu.
  const input = await screen.findByRole('textbox', { name: 'Chat title' });
  expect(input).toHaveValue(alpha.title);
  expect(input).toHaveFocus();
});

// Whole-project restore keeps the currently inspected chat, regardless of result order.
it('keeps the inspected chat when restoring a project from Archive', async () => {
  // Arrange two archived chats with the second already open.
  fleet([
    { ...alpha, archived: true },
    { ...beta, archived: true },
  ]);
  browse(`/tasks/${beta.id}`);
  fireEvent.click(await screen.findByRole('button', { name: /^Archive/ }));
  // Act through the Archive project menu.
  await action('Actions for alpha-repo', 'Restore project');
  // Assert the selected chat is still the second of the restored batch.
  await waitFor(() =>
    expect(screen.getByRole('button', { name: /^(?!Actions for).*Neighbor/ })).toHaveAttribute(
      'aria-current',
      'page',
    ),
  );
  expect(screen.getByRole('textbox', { name: 'Search chats' })).toBeVisible();
  await waitFor(() => expect(document.activeElement).toHaveClass('cm-content'));
});

// Archive-only project deletion makes its narrower scope explicit and preserves active work.
it('deletes only archived project items', async () => {
  // Arrange a project with an active and an archived task.
  const { items, calls } = fleet([alpha, { ...beta, archived: true }]);
  browse();
  fireEvent.click(await screen.findByRole('button', { name: /^Archive/ }));
  // Act through the Archive project menu.
  await action('Actions for alpha-repo', 'Delete archived');
  const dialog = await screen.findByRole('dialog');
  expect(dialog).toHaveTextContent(/active items in this project are unaffected/i);
  fireEvent.click(within(dialog).getByRole('button', { name: 'Delete archived' }));
  // Assert the server scope and the remaining project membership.
  await screen.findByText('Archive is empty');
  expect([...items.keys()]).toEqual([alpha.id]);
  expect(calls.some(([path]) => path.startsWith(`projects/${project}?scope=archived`))).toBe(true);
});

// A deletion arriving during IndexedDB recovery still removes task-owned entries permanently.
it('purges recovered edits, operation IDs, stops, failures, and typing without touching archived drafts', async () => {
  // Arrange a journal with a deleted task and a different archived draft.
  const { items, calls } = fleet([alpha, { ...beta, archived: true }]);
  const branch = stopKey(alpha.id, 'child');
  const draft = { text: 'still here', images: [] };
  const op = { id: 'pending', intent: { kind: 'open', task: alpha.id } } as const;
  const saved: Local = {
    created: alpha.id,
    drafts: { [alpha.id]: draft, [beta.id]: draft },
    edits: { [alpha.id]: { ...draft, item: 1, revision: 1, beforePause: 1, owner: 'edit' } },
    pending: { pending: op },
    stops: { [branch]: { id: 'stop', generation: '1:1' } },
    failed: { [alpha.id]: [op] },
  };
  const tab = 'lifecycle-purge-test';
  const key = `workbench:${tab}`;
  sessionStorage.setItem('subfleet:tab', tab);
  sessionStorage.setItem(key, JSON.stringify({ id: alpha.id, text: 'latest typing', parts: [] }));
  await set(key, saved);
  // Act via the fleet stream before opening or inspecting the task.
  browse();
  items.delete(alpha.id);
  act(() => StubEventSource.instances.at(-1)?.emitEvent('tasks_deleted', { task_ids: [alpha.id] }));
  await connect();
  // Assert only unrelated recovery state survives, including after reload of the journal.
  await waitFor(async () =>
    expect(await get(key)).toEqual({
      created: undefined,
      drafts: { [beta.id]: draft },
      edits: {},
      pending: {},
      stops: {},
      failed: {},
    }),
  );
  expect(sessionStorage.getItem(key)).toBeNull();
  expect(calls.some(([path]) => path === 'operations/pending')).toBe(false);
});

// Archived branch inspection must not request scoped stops, and deletion leaves the branch route.
it('keeps an archived nested session read-only and redirects when the root is deleted', async () => {
  // Arrange a nested session opened under an archived root.
  const { calls, items } = fleet([{ ...alpha, archived: true }, beta], { nested: true });
  browse(`/tasks/${alpha.id}/sessions/child`);
  await connect();
  const pane = await screen.findByRole('region', { name: 'Session detail' });
  await within(pane).findByText('Worker', { selector: 'strong' });
  // Assert stop previews and controls were never enabled.
  expect(within(pane).queryByRole('button', { name: /Stop/ })).toBeNull();
  expect(calls.some(([path]) => path.includes('stop-scope'))).toBe(false);
  // Act through fleet deletion and assert that the nested route no longer appears.
  items.delete(alpha.id);
  act(() => StubEventSource.instances.at(-1)?.emitEvent('tasks_deleted', { task_ids: [alpha.id] }));
  await waitFor(() => expect(screen.queryByRole('region', { name: 'Session detail' })).toBeNull());
});

// Neither collapsed rows nor rows beyond the six rendered slots are eligible fallback targets.
it('falls back to the next visible project after a deletion batch hides all same-project neighbors', async () => {
  // Arrange a late selected row substituted into slot six, plus collapsed and expanded projects.
  const peers = Array.from({ length: 7 }, (_, index) => ({
    ...beta,
    id: `row-${index}`,
    title: `Peer ${index}`,
  }));
  const hidden = {
    ...beta,
    id: 'hidden',
    project: { ...ALPHA_PROJECT, key: 'hidden', name: 'Collapsed' },
  };
  const other = {
    ...beta,
    id: 'visible',
    project: { ...ALPHA_PROJECT, key: 'visible', name: 'Visible' },
    title: 'Visible neighbor',
  };
  const { items } = fleet([...peers, alpha, hidden, other]);
  localStorage.setItem('subfleet:collapsed-projects', JSON.stringify(['hidden']));
  browse(`/tasks/${alpha.id}`);
  await screen.findByRole('button', { name: /Show more/ });
  expect(screen.queryByRole('button', { name: /Actions for Peer 5/ })).toBeNull();
  // Act on a fleet batch deleting every rendered same-project row.
  const removed = [...peers.slice(0, 5).map(({ id }) => id), alpha.id];
  for (const id of removed) items.delete(id);
  act(() => StubEventSource.instances.at(-1)?.emitEvent('tasks_deleted', { task_ids: removed }));
  // Assert selection went to a previously visible neighbor, not to a newly uncovered row.
  await waitFor(() =>
    expect(
      screen.getByRole('button', { name: /^(?!Actions for).*Visible neighbor/ }),
    ).toHaveAttribute('aria-current', 'page'),
  );
});

// A task cursor reset must not throw away a fleet deletion event already arriving on the same connection.
it('accepts a deletion batch while the watched snapshot resets', async () => {
  // Arrange the selected task and an independent item that another tab removes.
  const { items } = fleet();
  browse(`/tasks/${alpha.id}`);
  await waitFor(() => expect(StubEventSource.instances.at(-1)?.url).toContain(`task=${alpha.id}`));
  await connect();
  const stream = StubEventSource.instances.at(-1);
  // Act with a cursor reset followed by a deletion on the still-open fleet transport.
  items.delete(beta.id);
  act(() => {
    stream?.emitEvent('task_reset', {});
    expect(stream?.readyState).toBe(StubEventSource.OPEN);
    stream?.emitEvent('tasks_deleted', { task_ids: [beta.id] });
  });
  // Assert the unrelated item is discarded without clearing the selected task.
  await waitFor(() =>
    expect(screen.queryByRole('button', { name: 'Actions for Neighbor' })).toBeNull(),
  );
  expect(screen.getByRole('button', { name: /^(?!Actions for).*Plan migration/ })).toHaveAttribute(
    'aria-current',
    'page',
  );
});

// A direct link to a deleted task leaves no stale selected view.
it('clears selection on a confirmed task 404', async () => {
  // Arrange a missing task.
  fleet([]);
  // Act by opening its old URL.
  browse(`/tasks/${alpha.id}`);
  // Assert it returns to the workspace rather than displaying a stale task.
  await screen.findByText('Choose a chat to inspect its activity');
});
