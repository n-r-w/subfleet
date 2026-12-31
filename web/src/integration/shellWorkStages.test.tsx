import { act, fireEvent, screen, waitFor, within } from '@testing-library/react';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import type { WorkStage } from '../api/types';
import { registerMonitorShellHooks } from '../test/monitorShell';
import { browse, detail, page, StubEventSource, task } from '../test/shell';

/** Catalog fixture with distinct stages in one category to exercise grouping and search. */
const stage = {
  id: 'opaque-review',
  name: 'PR review',
  category: 'waiting',
  sort_order: 0,
  active_task_count: 1,
  archived_task_count: 0,
} satisfies WorkStage;
const qa = { ...stage, id: 'opaque-qa', name: 'QA review', sort_order: 1 };
const hold = {
  ...stage,
  id: 'opaque-hold',
  name: 'Blocked',
  category: 'on_hold',
} satisfies WorkStage;
const catalog = [stage, qa, hold];

/** Observe stage reads without counting unrelated bootstrap requests. */
function isCatalog(input: RequestInfo | URL) {
  return String(input).endsWith('/work-stages');
}

/** Get the installed workbench stream or fail without silently skipping sync assertions. */
function fleetChanged() {
  const stream = StubEventSource.instances[0];
  if (!stream) throw new Error('Missing workbench stream');
  act(() => stream.emitEvent('fleet_changed', {}));
}

/** Address the compact task strip without conflating sidebar text with the header. */
function header() {
  const element = document.querySelector<HTMLElement>('.sf-task-meta');
  if (!element) throw new Error('Missing task metadata');
  return within(element);
}

/** Wait for the parent menu to finish its initial keyboard focus before opening its picker. */
async function openStageSubmenu(target: HTMLElement) {
  fireEvent.contextMenu(target, { button: 2, clientX: 75, clientY: 130 });
  const trigger = await screen.findByRole('menuitem', { name: 'Set stage' });
  await waitFor(() =>
    expect(screen.getByRole('menu')).toContainElement(document.activeElement as HTMLElement),
  );
  fireEvent.click(trigger);
  return trigger;
}

describe('Workbench stages', () => {
  registerMonitorShellHooks();
  beforeEach(() => localStorage.clear());

  // Both active task kinds omit the header chip when unstaged and show a read-only badge once assigned.
  it.each(['managed', 'external'] as const)(
    'assigns a stage via the %s card menu and renders a read-only header badge',
    async (kind) => {
      // Arrange a task, a larger catalog, and an endpoint that persists assignment.
      let assigned: WorkStage | undefined;
      const put = vi.fn();
      const fetch = vi.fn(async (input, init?: RequestInit) => {
        const url = new URL(String(input), location.origin);
        if (isCatalog(input))
          return Response.json({
            stages: [
              ...catalog,
              ...Array.from({ length: 3 }, (_, i) => ({
                ...qa,
                id: `other-${i}`,
                name: `Other ${i}`,
              })),
            ],
          });
        if (url.pathname.endsWith('/outcomes'))
          return Response.json({ outcomes_cut: 'boot:1', outcomes: [] });
        if (url.pathname.endsWith('/work-stage')) {
          put(JSON.parse(String(init?.body)));
          assigned = stage;
          return Response.json({ task_id: task.id, work_stage: stage });
        }
        const item = { ...task, kind, work_stage: assigned };
        if (url.pathname.endsWith(task.id)) return Response.json({ ...detail, task: item });
        return Response.json({ ...page, tasks: [{ group_key: task.project.key, task: item }] });
      });
      globalThis.fetch = fetch;
      browse(`/tasks/${task.id}`);
      await screen.findByTitle('Check dependencies');
      expect(header().queryByRole('button', { name: 'Set stage' })).toBeNull();
      expect(header().queryByText('Set stage')).toBeNull();
      expect(fetch.mock.calls.some(([input]) => isCatalog(input))).toBe(false);

      // Act by opening Set stage from the sidebar card menu and picking via keyboard.
      const anchor = await screen.findByRole('button', { name: `Actions for ${task.title}` });
      if (kind === 'managed') await openStageSubmenu(anchor);
      else {
        fireEvent.click(anchor);
        fireEvent.click(await screen.findByRole('menuitem', { name: 'Set stage' }));
      }
      const search = await screen.findByRole('combobox', { name: 'Filter stages' });
      await waitFor(() => expect(search).toHaveFocus());
      fireEvent.change(search, { target: { value: 'PR' } });
      expect(within(screen.getByRole('listbox')).getAllByRole('option')).toHaveLength(1);
      if (kind === 'managed')
        expect(screen.getByRole('menuitem', { name: 'Set stage' })).toHaveAttribute(
          'aria-expanded',
          'true',
        );
      fireEvent.keyDown(search, { key: 'ArrowDown' });
      fireEvent.keyDown(search, { key: 'Enter' });

      // Assert the mutation, read-only header badge, and sidebar parked fold.
      await waitFor(() => expect(put).toHaveBeenCalledWith({ stage_id: stage.id }));
      expect(await header().findByTitle(stage.name)).toBeVisible();
      expect(screen.queryByRole('listbox')).toBeNull();
      expect(screen.queryByRole('menu')).toBeNull();
      expect(header().queryByRole('button', { name: stage.name })).toBeNull();
      const parked = await screen.findByRole('button', { name: /Waiting & on hold/ });
      expect(parked).toHaveAttribute('aria-expanded', 'false');
      expect(parked.closest('.sf-parked-group')).not.toBeNull();
      expect(within(parked).getByRole('img', { name: 'Current chat' })).toBeVisible();
    },
  );

  // The keyboard can clear an assignment, and a rejected write leaves the picker recoverable.
  it('clears a stage after an inline assignment error', async () => {
    // Arrange a staged detail and a transport that rejects the first clear.
    let assigned: WorkStage | undefined = qa;
    const writes = vi.fn();
    globalThis.fetch = vi.fn(async (input, init?: RequestInit) => {
      const path = new URL(String(input), location.origin).pathname;
      if (isCatalog(input)) return Response.json({ stages: catalog });
      if (path.endsWith('/outcomes'))
        return Response.json({ outcomes_cut: 'boot:1', outcomes: [] });
      if (path.endsWith('/work-stage')) {
        writes(JSON.parse(String(init?.body)));
        if (writes.mock.calls.length === 1)
          return Response.json({ error: 'Stage changed elsewhere' }, { status: 409 });
        assigned = undefined;
        return Response.json({ task_id: task.id });
      }
      const item = { ...task, work_stage: assigned };
      if (path.endsWith(task.id)) return Response.json({ ...detail, task: item });
      return Response.json({
        ...page,
        tasks: [{ group_key: task.project.key, task: item }],
      });
    });
    localStorage.setItem('subfleet:fold-parked', 'false');
    browse(`/tasks/${task.id}`);
    await screen.findByTitle('Check dependencies');
    expect(header().getByTitle(qa.name)).toBeVisible();
    expect(header().queryByRole('button', { name: qa.name })).toBeNull();

    // Act by using the card menu picker and ArrowUp to wrap to No stage.
    const anchor = await screen.findByRole('button', { name: `Actions for ${task.title}` });
    const trigger = await openStageSubmenu(anchor);
    const search = await screen.findByRole('combobox', { name: 'Filter stages' });
    expect(screen.getByRole('option', { name: qa.name, selected: true })).toBeInTheDocument();
    fireEvent.keyDown(search, { key: 'ArrowUp' });
    fireEvent.keyDown(search, { key: 'Enter' });

    // Assert the original error and badge remain; retry via the Unstaged search alias.
    expect(await screen.findByRole('alert')).toHaveTextContent('Stage changed elsewhere');
    expect(header().getByTitle(qa.name)).toBeVisible();
    expect(trigger).toHaveAttribute('aria-expanded', 'true');
    fireEvent.change(search, { target: { value: 'unstaged' } });
    expect(within(screen.getByRole('listbox')).getAllByRole('option')).toEqual([
      screen.getByRole('option', { name: 'No stage' }),
    ]);
    fireEvent.keyDown(search, { key: 'Enter' });
    await waitFor(() => expect(header().queryByTitle(qa.name)).toBeNull());
    expect(header().queryByText('Set stage')).toBeNull();
    expect(writes.mock.calls).toEqual([[{}], [{}]]);
    expect(screen.queryByRole('menu')).toBeNull();
    expect(screen.queryByRole('listbox')).toBeNull();
    expect(screen.getByRole('button', { name: `Actions for ${task.title}` })).toBeVisible();
  });

  // An archived task retains its stage but never exposes an assignment trigger.
  it('displays the archived stage as an indicator without loading the catalog', async () => {
    // Arrange and open an archived task detail.
    const archived = { ...task, archived: true, work_stage: stage };
    const fetch = vi.fn(async (input) =>
      Response.json(
        String(input).endsWith(task.id)
          ? { ...detail, task: archived }
          : String(input).endsWith('/outcomes')
            ? { outcomes_cut: 'boot:1', outcomes: [] }
            : page,
      ),
    );
    globalThis.fetch = fetch;
    browse(`/tasks/${task.id}`);
    await screen.findByTitle('Check dependencies');

    // Assert the visible stage name is read-only and no options were loaded.
    expect(header().getByTitle(stage.name)).toBeVisible();
    expect(header().queryByRole('button', { name: stage.name })).not.toBeInTheDocument();
    expect(fetch.mock.calls.some(([input]) => isCatalog(input))).toBe(false);
  });

  // A repeated right-click on the button must replace its open stage picker.
  it('switches from a button picker back to the context menu without stacking', async () => {
    // Arrange the catalog and a chat with a button-opened picker.
    globalThis.fetch = vi.fn(async (input) =>
      Response.json(
        isCatalog(input)
          ? { stages: catalog }
          : String(input).endsWith('/outcomes')
            ? { outcomes_cut: 'boot:1', outcomes: [] }
            : page,
      ),
    );
    browse();
    const button = await screen.findByRole('button', { name: `Actions for ${task.title}` });
    fireEvent.click(button);
    fireEvent.click(await screen.findByRole('menuitem', { name: 'Set stage' }));
    await screen.findByRole('listbox');

    // Act on the same trigger.
    fireEvent.contextMenu(button, { button: 2 });

    // Assert the new menu is the only actionable surface.
    await screen.findByRole('menu');
    await waitFor(() => expect(screen.queryByRole('listbox')).toBeNull());
  });

  // Escape works even when no stage options have loaded.
  it('dismisses the nested picker from its panel before the catalog arrives', async () => {
    // Arrange a pending catalog request.
    let finish!: (response: Response) => void;
    const pending = new Promise<Response>((resolve) => {
      finish = resolve;
    });
    globalThis.fetch = vi.fn(async (input) =>
      isCatalog(input)
        ? pending
        : Response.json(
            String(input).endsWith('/outcomes') ? { outcomes_cut: 'boot:1', outcomes: [] } : page,
          ),
    );
    browse();
    const button = await screen.findByRole('button', { name: `Actions for ${task.title}` });
    await openStageSubmenu(button);
    const panel = await screen.findByRole('dialog', { name: 'Set stage' });

    // Act outside the still-unmounted options list.
    panel.focus();
    fireEvent.keyDown(panel, { key: 'Escape', keyCode: 27 });

    // Assert keyboard focus returns and both surfaces close.
    expect(screen.queryByRole('menu')).toBeNull();
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(button).toHaveFocus();
    finish(Response.json({ stages: catalog }));
  });

  // Toggling the nested picker must not strand focus on the parent or reuse a stale filter.
  it('reopens the stage submenu with a fresh searchable catalog', async () => {
    // Arrange a chat menu with several stages.
    globalThis.fetch = vi.fn(async (input) =>
      Response.json(
        isCatalog(input)
          ? { stages: catalog }
          : String(input).endsWith('/outcomes')
            ? { outcomes_cut: 'boot:1', outcomes: [] }
            : page,
      ),
    );
    browse();
    const trigger = await openStageSubmenu(
      await screen.findByRole('button', { name: `Actions for ${task.title}` }),
    );
    const filter = await screen.findByRole('combobox', { name: 'Filter stages' });
    fireEvent.change(filter, { target: { value: 'missing' } });

    // Act by closing only the submenu and reopening it.
    fireEvent.click(trigger);
    await waitFor(() => expect(trigger).toHaveAttribute('aria-expanded', 'false'));
    // Reopen on a subsequent frame, after the submenu has handled the closing click.
    await act(() => new Promise<void>((resolve) => requestAnimationFrame(() => resolve())));
    fireEvent.click(trigger);
    await waitFor(() => expect(trigger).toHaveAttribute('aria-expanded', 'true'));

    // Assert a fresh list receives keyboard input.
    await waitFor(() =>
      expect(screen.getByRole('combobox', { name: 'Filter stages' })).toHaveValue(''),
    );
    await waitFor(() => expect(screen.getByRole('listbox')).toHaveFocus());
  });

  // The card menu opens the same picker and keeps its anchor revealed until dismissal.
  it.each([
    ['managed', 'button'],
    ['external', 'button'],
    ['managed', 'context'],
    ['external', 'context'],
  ] as const)('opens Set stage from an active %s card via %s', async (kind, trigger) => {
    // Arrange a staged card and its catalog.
    globalThis.fetch = vi.fn(async (input) =>
      Response.json(
        isCatalog(input)
          ? { stages: catalog }
          : String(input).endsWith('/outcomes')
            ? { outcomes_cut: 'boot:1', outcomes: [] }
            : {
                ...page,
                tasks: [{ ...page.tasks[0], task: { ...task, kind, work_stage: stage } }],
                groups: [{ ...page.groups[0], waiting_count: 1 }],
              },
      ),
    );
    localStorage.setItem('subfleet:fold-parked', 'false');
    browse();
    const anchor = await screen.findByRole('button', { name: `Actions for ${task.title}` });

    // Act through the row menu then cancel with Escape.
    if (trigger === 'context') await openStageSubmenu(screen.getByTitle(stage.name));
    else {
      fireEvent.click(anchor);
      fireEvent.click(await screen.findByRole('menuitem', { name: 'Set stage' }));
    }
    const selected = await screen.findByRole('option', { name: stage.name, selected: true });
    expect(anchor).toHaveAttribute('aria-expanded', 'true');
    // Assert a context picker keeps its parent available; the button uses its own popover.
    if (trigger === 'context') {
      expect(screen.getByRole('menuitem', { name: 'Set stage' })).toHaveAttribute(
        'aria-expanded',
        'true',
      );
      expect(screen.getByRole('menuitem', { name: 'Archive' })).toBeInTheDocument();
    } else await waitFor(() => expect(screen.queryByRole('menu')).toBeNull());

    // Act by cancelling the assignment.
    fireEvent.keyDown(selected, { key: 'Escape' });

    // Assert focus returns and the popup closes without changing the card.
    expect(anchor).toHaveFocus();
    expect(anchor).toHaveAttribute('aria-expanded', 'false');
    expect(screen.queryByRole('dialog', { name: 'Set stage' })).not.toBeInTheDocument();
    expect(screen.getByTitle(stage.name)).toBeVisible();
  });

  // Lifecycle navigation follows the rendered order across the parked disclosure boundary.
  it.each([false, true])(
    'chooses a visible neighbor with parked expansion %s',
    async (expanded) => {
      // Arrange server order with an unparked predecessor, the selected chat, and a parked successor.
      let archived = false;
      const earlier = { ...task, id: 'previous', title: 'Previous visible chat' };
      const next = { ...task, id: 'next', title: 'Next parked chat', work_stage: stage };
      if (expanded)
        localStorage.setItem(
          'subfleet:expanded-parked-projects',
          JSON.stringify([task.project.key]),
        );
      globalThis.fetch = vi.fn(async (input) => {
        const path = new URL(String(input), location.origin).pathname;
        if (path.endsWith('/outcomes'))
          return Response.json({ outcomes_cut: 'boot:1', outcomes: [] });
        if (path.endsWith('/archive')) {
          archived = true;
          return Response.json({ task_ids: [task.id], archived: true });
        }
        if (path.endsWith('/tasks')) {
          const tasks = archived ? [earlier, next] : [earlier, task, next];
          return Response.json({
            ...page,
            tasks: tasks.map((item) => ({ group_key: item.project.key, task: item })),
            groups: [{ ...page.groups[0], count: tasks.length, waiting_count: 1 }],
          });
        }
        const item = path.endsWith(earlier.id)
          ? earlier
          : path.endsWith(next.id)
            ? next
            : { ...task, archived };
        return Response.json({ ...detail, task: item });
      });
      browse(`/tasks/${task.id}`);
      await screen.findByTitle('Check dependencies');

      // Act by archiving the selected chat from its card menu.
      fireEvent.click(await screen.findByRole('button', { name: `Actions for ${task.title}` }));
      fireEvent.click(await screen.findByRole('menuitem', { name: 'Archive' }));

      // Assert a collapsed parked row is never used as a neighbor; its expanded card can be.
      const neighbor = await screen.findByRole('button', {
        name: expanded
          ? /^(?!Actions for).*Next parked chat/
          : /^(?!Actions for).*Previous visible chat/,
      });
      await waitFor(() => expect(neighbor).toHaveAttribute('aria-current', 'page'));
    },
  );

  // A full non-parked page can expose the next parked page without consuming active card slots.
  it('folds parked work even before its page arrives and bypasses folding under text search', async () => {
    // Arrange 30 loaded non-parked chats followed by two parked chats on the next page.
    const primary = Array.from({ length: 30 }, (_, index) => ({
      ...task,
      id: `primary-${index}`,
      title: `Primary ${index}`,
    }));
    const parked = [
      { ...task, id: 'parked-1', title: 'Review parked', work_stage: stage },
      { ...task, id: 'parked-2', title: 'Blocked parked', work_stage: hold },
    ];
    let failPage = true;
    const readOffset = vi.fn();
    globalThis.fetch = vi.fn(async (input) => {
      const url = new URL(String(input), location.origin);
      if (url.pathname.endsWith('/outcomes'))
        return Response.json({ outcomes_cut: 'boot:1', outcomes: [] });
      const offset = Number(url.searchParams.get('offset'));
      readOffset(offset);
      const searching = !!url.searchParams.get('q');
      const rows = searching ? parked : offset ? parked : primary;
      if (offset && failPage) return Response.json({ error: 'Page unavailable' }, { status: 500 });
      return Response.json({
        ...page,
        tasks: rows.map((item) => ({ group_key: item.project.key, task: item })),
        groups: [
          { ...page.groups[0], count: searching ? 2 : 32, waiting_count: 1, on_hold_count: 1 },
        ],
        total: 32,
        matching: searching ? 2 : 32,
        has_more: !searching && offset === 0,
      });
    });
    browse();
    const parkedToggle = await screen.findByRole('button', { name: /Waiting & on hold/ });

    // Assert six primary slots and counts even when no parked card has arrived.
    expect(screen.getAllByRole('button', { name: /^(?!Actions for).*Primary / })).toHaveLength(6);
    expect(parkedToggle).toHaveAttribute('aria-expanded', 'false');
    expect(within(parkedToggle).getByRole('img', { name: '1 waiting' })).toBeVisible();
    expect(within(parkedToggle).getByRole('img', { name: '1 on hold' })).toBeVisible();

    // Act by expanding and retrying an unsuccessful next page.
    fireEvent.click(parkedToggle);
    fireEvent.click(screen.getByRole('button', { name: 'Load more (2)' }));
    const retry = await screen.findByRole('button', { name: 'Retry (2)' });
    expect(screen.getByRole('alert')).toHaveTextContent('Page unavailable');
    failPage = false;
    fireEvent.click(retry);
    await screen.findByRole('button', { name: /^(?!Actions for).*Review parked/ });

    // Assert page advance, parked order after primary cards, and independent expansion persistence.
    expect(readOffset).toHaveBeenLastCalledWith(30);
    expect(screen.getAllByRole('button', { name: /^(?!Actions for).*Primary / })).toHaveLength(6);
    expect(
      screen
        .getAllByRole('button', { name: /^(?!Actions for).*(Review|Blocked) parked/ })
        .map((node) => node.textContent),
    ).toEqual([
      expect.stringContaining('Review parked'),
      expect.stringContaining('Blocked parked'),
    ]);
    expect(localStorage.getItem('subfleet:expanded-parked-projects')).toBe(
      JSON.stringify([task.project.key]),
    );

    // Act by collapsing the parked row and searching; assert matching cards are direct results.
    fireEvent.click(parkedToggle);
    expect(
      screen.queryByRole('button', { name: /^(?!Actions for).*Review parked/ }),
    ).not.toBeInTheDocument();
    fireEvent.change(screen.getByRole('textbox', { name: 'Search projects & chats' }), {
      target: { value: 'parked' },
    });
    await screen.findByRole('button', { name: /^(?!Actions for).*Review parked/ });
    expect(screen.queryByRole('button', { name: /Waiting & on hold/ })).not.toBeInTheDocument();
  });

  // Category operations affect visible matches only; SSE removes deleted filters while closed.
  it('multiselects by visible category matches and prunes a deleted stage after a successful refresh', async () => {
    // Arrange a live catalog that can fail and then omit a deleted entry.
    let stages = catalog;
    let fail = false;
    const queries = vi.fn();
    const fetch = vi.fn(async (input) => {
      const url = new URL(String(input), location.origin);
      if (isCatalog(input))
        return fail
          ? Response.json({ error: 'Offline' }, { status: 500 })
          : Response.json({ stages });
      if (url.pathname.endsWith('/outcomes'))
        return Response.json({ outcomes_cut: 'boot:1', outcomes: [] });
      if (url.pathname.endsWith('/project-groups'))
        return Response.json({ groups: [], ungrouped_count: 0, total_project_count: 0 });
      queries(url.searchParams.getAll('stage'));
      return Response.json(page);
    });
    globalThis.fetch = fetch;
    browse();
    await screen.findByText(task.title);
    expect(fetch.mock.calls.some(([input]) => isCatalog(input))).toBe(false);

    // Act on filtered category actions directly inside the floating popover, keeping a previously selected nonmatching stage.
    fireEvent.click(screen.getByRole('button', { name: 'Filters' }));
    const search = await screen.findByRole('searchbox', { name: 'Filter stages' });
    fireEvent.click(await screen.findByRole('checkbox', { name: qa.name }));
    fireEvent.change(search, { target: { value: 'PR' } });
    fireEvent.click(screen.getByRole('button', { name: 'Select all: Waiting' }));
    await waitFor(() => expect(queries).toHaveBeenLastCalledWith([qa.id, stage.id]));
    fireEvent.click(screen.getByRole('button', { name: 'Clear: Waiting' }));
    await waitFor(() => expect(queries).toHaveBeenLastCalledWith([qa.id]));
    fireEvent.change(search, { target: { value: 'unstaged' } });
    fireEvent.click(screen.getByRole('checkbox', { name: 'No stage' }));
    fireEvent.keyDown(search, { key: 'Escape' });
    const trigger = screen.getByRole('button', { name: 'Filters (2 active)' });
    expect(trigger).toHaveAttribute('aria-expanded', 'false');
    await waitFor(() => expect(queries).toHaveBeenLastCalledWith(['none', qa.id]));

    // Assert failure preserves both selections; a later successful read prunes QA only.
    fail = true;
    fleetChanged();
    await waitFor(() =>
      expect(fetch.mock.calls.filter(([input]) => isCatalog(input))).toHaveLength(2),
    );
    expect(queries).toHaveBeenLastCalledWith(['none', qa.id]);
    fail = false;
    stages = [stage, hold];
    fleetChanged();
    await waitFor(() => expect(queries).toHaveBeenLastCalledWith(['none']));
    expect(screen.getByRole('button', { name: 'Remove No stage stage filter' })).toBeVisible();
    fireEvent.click(screen.getByRole('button', { name: 'Filters (1 active)' }));
    fireEvent.click(await screen.findByRole('button', { name: 'Clear stages' }));
    expect(screen.getByRole('button', { name: 'Filters' })).toBeVisible();
  });

  // Work-stage badges share the timing row so active workflows keep the full metadata line.
  it('places the work-stage badge on the timing row alongside active count and leaves metadata for workflows', async () => {
    // Arrange two staged active cards: one without an active workflow and one with both workflow and active subagents.
    const activeStage = {
      ...stage,
      id: 'opaque-progress',
      name: 'In progress',
      category: 'active' as const,
    };
    const stagedOnly = {
      ...task,
      id: 'staged-only',
      title: 'Staged without workflow',
      work_stage: activeStage,
      workflow: undefined,
      active_count: 0,
    };
    const stagedWithWorkflow = {
      ...task,
      id: 'staged-with-workflow',
      title: 'Staged with workflow',
      work_stage: activeStage,
      active_count: 2,
      workflow: {
        run_id: 'run-1',
        workflow_id: 'subagent-coding',
        stage_id: 'verify',
        stage_summary: 'Verify changes',
        description: 'Verify',
        cwd: task.project.path,
        status: 'active' as const,
        revision: 1,
      },
    };
    globalThis.fetch = vi.fn(async (input) => {
      const path = new URL(String(input), location.origin).pathname;
      if (path.endsWith('/outcomes'))
        return Response.json({ outcomes_cut: 'boot:1', outcomes: [] });
      if (path.endsWith(stagedOnly.id)) return Response.json({ ...detail, task: stagedOnly });
      return Response.json({
        ...page,
        tasks: [stagedOnly, stagedWithWorkflow].map((item) => ({
          group_key: item.project.key,
          task: item,
        })),
        groups: [{ ...page.groups[0], count: 2 }],
        matching: 2,
        total: 2,
      });
    });

    // Act by opening the sidebar with both cards visible.
    browse(`/tasks/${stagedOnly.id}`);
    const plainCard = await screen.findByRole('button', {
      name: /^(?!Actions for).*Staged without workflow/,
    });
    const workflowCard = await screen.findByRole('button', {
      name: /^(?!Actions for).*Staged with workflow/,
    });

    // Assert the card without a workflow omits .sf-card-meta and keeps the stage badge on .sf-card-time.
    expect(plainCard.querySelector('.sf-card-meta')).toBeNull();
    const plainTime = plainCard.querySelector('.sf-card-time') as HTMLElement;
    expect(plainTime).not.toBeNull();
    expect(within(plainTime).getByTitle(activeStage.name)).toBeVisible();

    // Assert the card with a workflow keeps only the workflow in .sf-card-meta and puts stage plus active count in .sf-card-time.
    const workflowMeta = workflowCard.querySelector('.sf-card-meta') as HTMLElement;
    expect(workflowMeta).not.toBeNull();
    expect(workflowMeta).toHaveTextContent('subagent-coding');
    expect(within(workflowMeta).queryByTitle(activeStage.name)).toBeNull();
    const workflowTime = workflowCard.querySelector('.sf-card-time') as HTMLElement;
    expect(workflowTime).not.toBeNull();
    expect(within(workflowTime).getByTitle(activeStage.name)).toBeVisible();
    expect(within(workflowTime).getByRole('img', { name: '2 active' })).toHaveTextContent(/^2$/);
  });
});
