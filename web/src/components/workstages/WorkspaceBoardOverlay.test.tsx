import { act, fireEvent, screen, waitFor, within } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import type { TaskCard } from '../../api/types';
import {
  board,
  boardTask,
  cell,
  lane,
  otherProject,
  qa,
  research,
  stages,
  taskRows,
  waiting,
} from '../../test/board';
import { registerMonitorShellHooks } from '../../test/monitorShell';
import { browse, page, StubEventSource, task } from '../../test/shell';

/** Opens the normal application route and returns the accessible cover. */
async function openBoard() {
  browse();
  fireEvent.click(screen.getByRole('button', { name: 'Workspace board', pressed: false }));
  return within(await screen.findByRole('region', { name: 'Workspace board' }));
}

/** Minimal native transfer payload as supplied by the browser. */
function transfer() {
  return { setData: vi.fn(), effectAllowed: '', dropEffect: '' };
}

describe('Workspace board', () => {
  registerMonitorShellHooks();

  // Initial discovery, lane disclosure, paging and focus all use the bounded board projection.
  it('auto-reveals Unstaged without a second read, pages lanes, and keeps focus through a zero-match search', async () => {
    // Arrange twin project names whose long paths only differ near the end.
    const prefix = '/home/alex/projects/shared/workbench/clones/';
    const primary = { ...task.project, path: `${prefix}primary/${task.project.name}` };
    const alternate = { ...otherProject, path: `${prefix}secondary/${task.project.name}` };
    const projects = [primary, alternate];
    const queries = vi.fn();
    const first = lane(
      { ...boardTask, project: primary },
      {
        counts: { ...board().counts, unstaged: 1 },
      },
    );
    const second = lane({
      ...boardTask,
      id: 'other-chat',
      title: 'Other chat',
      project: alternate,
    });
    globalThis.fetch = vi.fn(async (input) => {
      const url = new URL(String(input), location.origin);
      const q = url.searchParams;
      if (url.pathname.endsWith('/board')) {
        queries(Object.fromEntries(q));
        if (q.get('q'))
          return Response.json(board([], { projects: q.get('project') ? [alternate] : [] }));
        if (q.get('project')) return Response.json(board([second], { projects }));
        if (q.get('lane_offset') === '1') return Response.json(board([second], { projects }));
        return Response.json(
          board([first], { projects, counts: first.counts, has_more_lanes: true }),
        );
      }
      if (url.pathname.endsWith('/project-groups'))
        return Response.json({ groups: [], ungrouped_count: 0, total_project_count: 0 });
      if (url.pathname.endsWith('/work-stages')) return Response.json({ stages });
      return Response.json({ ...page, outcomes: [] });
    });

    // Act and assert: one initial read reveals the populated column.
    const scope = await openBoard();
    const unstage = await scope.findByRole('button', { name: 'Unstaged 1', pressed: true });
    expect(queries).toHaveBeenCalledExactlyOnceWith(
      expect.objectContaining({ include_unstaged: 'true', cell_limit: '20' }),
    );
    expect(scope.getByRole('link', { name: task.title })).toBeVisible();
    const collapse = scope.getByRole('button', {
      name: new RegExp(task.project.name),
      expanded: true,
    });
    fireEvent.click(collapse);
    expect(scope.queryByRole('link', { name: task.title })).toBeNull();
    fireEvent.click(collapse);
    fireEvent.click(await scope.findByRole('button', { name: 'Load more projects' }));
    expect(await scope.findByRole('link', { name: 'Other chat' })).toBeVisible();
    expect(queries).toHaveBeenCalledWith(expect.objectContaining({ lane_offset: '1' }));

    // Act and assert: an explicit hide sends false; the selector distinguishes duplicate names by path.
    fireEvent.click(unstage);
    await waitFor(() =>
      expect(queries).toHaveBeenCalledWith(expect.objectContaining({ include_unstaged: 'false' })),
    );
    fireEvent.mouseDown(scope.getByRole('combobox', { name: 'Project scope' }));
    const option = await screen.findByRole('option', { name: /secondary/ });
    expect(within(option).getByTitle(alternate.path)).toHaveTextContent(task.project.name);
    expect(
      within(screen.getByRole('option', { name: /primary/ })).getByTitle(primary.path),
    ).toHaveTextContent(task.project.name);
    fireEvent.click(option);
    await waitFor(() =>
      expect(queries).toHaveBeenCalledWith(
        expect.objectContaining({ project: 'other', cell_limit: '100' }),
      ),
    );
    const input = scope.getByRole('textbox', { name: 'Search board' });
    fireEvent.change(input, { target: { value: 'absent' } });
    await waitFor(() =>
      expect(queries).toHaveBeenCalledWith(
        expect.objectContaining({ q: 'absent', project: 'other' }),
      ),
    );
    expect(scope.getByRole('heading', { name: otherProject.name })).toBeVisible();
  });

  // A refresh of existing lanes must finish before the operator can page the overview.
  it('keeps the first-page refresh intact while additional projects are available', async () => {
    // Arrange a pending first-page refresh and a distinct continuation lane.
    const initial = lane(boardTask, { counts: { ...board().counts, unstaged: 1 } });
    const changed = lane({ ...boardTask, work_stage: waiting });
    const nextTask = {
      ...boardTask,
      id: 'later',
      project: otherProject,
      title: 'Continuation chat',
    };
    const nextPage = vi.fn();
    let finishRefresh!: (response: Response) => void;
    const refresh = new Promise<Response>((resolve) => {
      finishRefresh = resolve;
    });
    let signal: AbortSignal | undefined;
    let invalidated = false;
    globalThis.fetch = vi.fn(async (input, init) => {
      const url = new URL(String(input), location.origin);
      if (url.pathname.endsWith('/board')) {
        if (url.searchParams.get('lane_offset') === '1') {
          nextPage();
          return Response.json(board([lane(nextTask)]));
        }
        if (invalidated) {
          signal = init?.signal ?? undefined;
          return refresh;
        }
        return Response.json(board([initial], { counts: initial.counts, has_more_lanes: true }));
      }
      if (url.pathname.endsWith('/work-stages')) return Response.json({ stages });
      return Response.json({ ...page, outcomes: [] });
    });

    // Act and assert: a fleet notification temporarily disables the paging action.
    const scope = await openBoard();
    const more = await scope.findByRole('button', { name: 'Load more projects' });
    expect(more).toBeEnabled();
    invalidated = true;
    act(() => StubEventSource.instances.at(-1)?.emitEvent('fleet_changed', {}));
    await waitFor(() => {
      expect(signal).toBeDefined();
      expect(more).toBeDisabled();
    });
    fireEvent.click(more);
    expect(nextPage).not.toHaveBeenCalled();
    expect(signal?.aborted).toBe(false);

    // Act and assert: the refreshed assignment and the next lane coexist after paging.
    finishRefresh(
      Response.json(board([changed], { counts: initial.counts, has_more_lanes: true })),
    );
    const firstCard = await scope.findByRole('button', { name: waiting.name });
    await waitFor(() => expect(more).toBeEnabled());
    fireEvent.click(more);
    expect(await scope.findByRole('link', { name: nextTask.title })).toBeVisible();
    expect(firstCard).toBeVisible();
    expect(nextPage).toHaveBeenCalledTimes(1);
    expect(signal?.aborted).toBe(false);
  });

  // Focus paging advances by raw rows and never mixes pages from different board searches.
  it('switches to a focused lane and loads clean column continuations', async () => {
    // Arrange a capped Waiting cell and two continuation pages with a duplicate across the boundary.
    const initial: TaskCard = { ...boardTask, work_stage: waiting };
    const loaded = { ...initial, id: 'tail', title: 'First tail card' };
    const last = { ...initial, id: 'last', title: 'Last tail card' };
    const first = lane(initial, { waiting: cell([initial], 4) });
    const tasks = vi.fn();
    let catalog = stages;
    globalThis.fetch = vi.fn(async (input) => {
      const url = new URL(String(input), location.origin);
      if (url.pathname.endsWith('/work-stages')) return Response.json({ stages: catalog });
      if (url.pathname.endsWith('/board'))
        return Response.json(board(url.searchParams.get('q') ? [] : [first]));
      const tokens = url.searchParams.getAll('stage');
      if (tokens.length) {
        tasks(Object.fromEntries(url.searchParams), tokens);
        return Response.json(
          url.searchParams.get('offset') === '1'
            ? taskRows([initial, loaded], true, 4)
            : taskRows([last], false, 4),
        );
      }
      return Response.json({ ...page, outcomes: [] });
    });

    // Act and assert: cell disclosure switches to focus, where the next clicks load raw pages.
    const scope = await openBoard();
    fireEvent.click(await scope.findByRole('button', { name: '+3 more' }));
    expect(await scope.findByRole('heading', { name: task.project.name })).toBeVisible();
    fireEvent.click(await scope.findByRole('button', { name: '+3 more' }));
    expect(await scope.findByRole('link', { name: loaded.title })).toBeVisible();
    expect(scope.getAllByRole('link', { name: initial.title })).toHaveLength(1);
    expect(tasks).toHaveBeenCalledWith(
      expect.objectContaining({
        offset: '1',
        limit: '50',
        project: task.project.key,
        task_sort: 'stage',
      }),
      [qa.id, waiting.id],
    );
    fireEvent.click(scope.getByRole('button', { name: '+2 more' }));
    expect(await scope.findByRole('link', { name: last.title })).toBeVisible();
    expect(tasks).toHaveBeenLastCalledWith(expect.objectContaining({ offset: '3' }), [
      qa.id,
      waiting.id,
    ]);

    // Act and assert: a live catalog change invalidates the old tail and changes the stage filter.
    catalog = stages.filter(({ id }) => id !== qa.id).concat({ ...qa, category: 'research' });
    const stream = StubEventSource.instances[0];
    if (!stream) throw new Error('Missing workbench stream');
    act(() => stream.emitEvent('fleet_changed', {}));
    await waitFor(() => expect(scope.queryByRole('link', { name: loaded.title })).toBeNull());
    fireEvent.click(await scope.findByRole('button', { name: '+3 more' }));
    await waitFor(() =>
      expect(tasks).toHaveBeenLastCalledWith(expect.objectContaining({ offset: '1' }), [
        waiting.id,
      ]),
    );
    expect(await scope.findByRole('link', { name: loaded.title })).toBeVisible();

    // Act and assert: a new search discards the old tail instead of appending to it.
    fireEvent.change(scope.getByRole('textbox', { name: 'Search board' }), {
      target: { value: 'nothing' },
    });
    await waitFor(() => expect(scope.queryByRole('link', { name: loaded.title })).toBeNull());
    expect(scope.queryByRole('link', { name: last.title })).toBeNull();
    expect(tasks).not.toHaveBeenCalledWith(
      expect.objectContaining({ q: 'nothing' }),
      expect.anything(),
    );
  });

  // Direct stage edits and drops share the normal assignment API but not the chat link.
  it('rejects invalid targets and adapts valid drops without adding targets to the lane', async () => {
    // Arrange one staged card and another project to reject.
    let assignment: TaskCard['work_stage'] = research;
    const mutations = vi.fn();
    globalThis.fetch = vi.fn(async (input, init) => {
      const url = new URL(String(input), location.origin);
      if (url.pathname.endsWith('/work-stages')) return Response.json({ stages });
      if (url.pathname.endsWith('/work-stage')) {
        const { stage_id } = JSON.parse(String(init?.body));
        mutations(stage_id);
        assignment = stages.find((stage) => stage.id === stage_id);
        return Response.json({ task_id: task.id, work_stage: assignment });
      }
      if (url.pathname.endsWith('/board'))
        return Response.json(
          board([
            lane({ ...boardTask, work_stage: assignment }),
            lane({
              ...boardTask,
              id: 'other-chat',
              title: 'Other chat',
              project: otherProject,
              work_stage: waiting,
            }),
          ]),
        );
      return Response.json({ ...page, outcomes: [] });
    });

    // Act and assert: the clickable stage chip is always visible, and reveal Unstaged even at zero.
    const scope = await openBoard();
    const change = await scope.findByRole('button', { name: research.name });
    fireEvent.click(change);
    const assignmentPicker = await screen.findByRole('dialog', { name: 'Set stage' });
    const assignmentOptions = within(assignmentPicker);
    const list = assignmentOptions.getByRole('listbox');
    await waitFor(() => expect(list).toHaveFocus());
    expect(list).toHaveAttribute(
      'aria-activedescendant',
      assignmentOptions.getByRole('option', { name: research.name }).id,
    );
    expect(assignmentOptions.getByRole('combobox')).toBeInTheDocument();
    fireEvent.keyDown(list, { key: 'ArrowUp' });
    expect(list).toHaveAttribute(
      'aria-activedescendant',
      assignmentOptions.getByRole('option', { name: 'No stage' }).id,
    );
    fireEvent.keyDown(list, { key: 'Escape' });
    expect(change).toHaveFocus();
    fireEvent.click(scope.getByRole('button', { name: 'Unstaged', pressed: false }));
    const lanes = scope.getAllByRole('group');
    const [firstLane, secondLane] = lanes;
    if (!firstLane || !secondLane) throw new Error('Missing fixture lanes');
    const first = within(firstLane);
    const second = within(secondLane);
    const waitingCell = first.getByRole('region', { name: 'Waiting' });
    const empty = first.getByRole('region', { name: 'Active' });
    const cross = second.getByRole('region', { name: 'Waiting' });
    const columns = first.getAllByRole('region');

    function drag(link: HTMLElement, target: HTMLElement) {
      const dataTransfer = transfer();
      fireEvent.dragStart(link, { dataTransfer });
      fireEvent.dragOver(target, { dataTransfer });
      fireEvent.drop(target, { dataTransfer, clientX: 120, clientY: 130 });
    }

    // Act and assert: reject wrong project and empty catalog category, then cancel a targeted picker.
    const link = first.getByRole('link', { name: task.title });
    drag(link, cross);
    drag(link, empty);
    expect(mutations).not.toHaveBeenCalled();
    drag(link, waitingCell);
    const picker = await screen.findByRole('dialog', { name: 'Waiting' });
    expect(first.getAllByRole('region')).toEqual(columns);
    expect(within(picker).getAllByRole('option')).toHaveLength(2);
    const options = within(picker);
    expect(options.queryByRole('combobox')).not.toBeInTheDocument();
    const dropList = options.getByRole('listbox');
    expect(dropList).toHaveFocus();
    fireEvent.keyDown(dropList, { key: 'Escape' });
    expect(picker).not.toBeInTheDocument();
    expect(mutations).not.toHaveBeenCalled();

    // Act and assert: Enter assigns the first stage, then clear and assign to a single stage.
    drag(link, waitingCell);
    const compact = await screen.findByRole('dialog', { name: 'Waiting' });
    fireEvent.keyDown(within(compact).getByRole('listbox'), { key: 'Enter' });
    await waitFor(() => expect(mutations).toHaveBeenCalledWith(waiting.id));
    const moved = await within(waitingCell).findByRole('link', { name: task.title });
    const unstaged = first.getByRole('region', { name: 'Unstaged' });
    drag(moved, unstaged);
    await waitFor(() => expect(mutations).toHaveBeenCalledWith(undefined));
    drag(
      await within(unstaged).findByRole('link', { name: task.title }),
      first.getByRole('region', { name: 'Research' }),
    );
    await waitFor(() => expect(mutations).toHaveBeenLastCalledWith(research.id));
    expect(screen.queryByRole('dialog', { name: 'Research' })).toBeNull();

    // Act and assert: a one-click card stage edit removes the old trigger and hands focus to the frame.
    const researchCell = within(first.getByRole('region', { name: 'Research' }));
    const edit = await researchCell.findByRole('button', { name: research.name });
    fireEvent.click(edit);
    fireEvent.click(await screen.findByRole('option', { name: waiting.name }));
    await within(waitingCell).findByRole('link', { name: task.title });
    expect(screen.getByRole('region', { name: 'Workspace board' })).toHaveFocus();
  });

  // A larger destination catalog opens with search focused and supports keyboard selection.
  it('filters a drop category with more than five stages', async () => {
    // Arrange a board with six Waiting stages and a draggable Research chat.
    const catalog = [
      ...stages,
      ...Array.from({ length: 4 }, (_, index) => ({
        ...waiting,
        id: `waiting-${index}`,
        name: `Waiting option ${index}`,
        sort_order: index + 2,
      })),
    ];
    const mutations = vi.fn();
    globalThis.fetch = vi.fn(async (input, init) => {
      const url = new URL(String(input), location.origin);
      if (url.pathname.endsWith('/work-stages')) return Response.json({ stages: catalog });
      if (url.pathname.endsWith('/work-stage')) {
        mutations(JSON.parse(String(init?.body)).stage_id);
        return Response.json({});
      }
      if (url.pathname.endsWith('/board'))
        return Response.json(board([lane({ ...boardTask, work_stage: research })]));
      return Response.json({ ...page, outcomes: [] });
    });
    const scope = await openBoard();
    const link = await scope.findByRole('link', { name: task.title });
    const target = scope.getByRole('region', { name: 'Waiting' });
    const dataTransfer = transfer();

    // Act by dropping into Waiting and filtering down to QA.
    fireEvent.dragStart(link, { dataTransfer });
    fireEvent.drop(target, { dataTransfer, clientX: 120, clientY: 130 });
    const picker = within(await screen.findByRole('dialog', { name: 'Waiting' }));
    const search = picker.getByRole('combobox');
    expect(search).toHaveFocus();
    fireEvent.change(search, { target: { value: qa.name } });
    expect(picker.getAllByRole('option')).toHaveLength(1);
    fireEvent.keyDown(search, { key: 'Enter' });

    // Assert the matching stage is sent to the assignment API.
    await waitFor(() => expect(mutations).toHaveBeenCalledWith(qa.id));
  });

  // Board project and focused column continuations lock with spinners, track fresh counts, and avoid stale remount retries.
  it('locks board project and column continuations with spinners and inline retry', async () => {
    // Arrange a paginated board overview and a capped Waiting column with controllable responses.
    const initial: TaskCard = { ...boardTask, work_stage: waiting };
    const tailOne = { ...initial, id: 'tail-1', title: 'Tail card 1' };
    const extraLane = lane({
      ...initial,
      id: 'extra-task',
      project: otherProject,
      title: 'Extra lane card',
    });
    const firstLane = lane(initial, { waiting: cell([initial], 4) });
    let laneNextCalls = 0;
    let laneNextSignal: AbortSignal | undefined;
    let resolveLaneNext: ((response: Response) => void) | undefined;
    let colCalls = 0;
    let colSignal: AbortSignal | undefined;
    let resolveCol: ((response: Response) => void) | undefined;
    let deferColRefresh = false;
    let resolveColRefresh: ((response: Response) => void) | undefined;
    globalThis.fetch = vi.fn(async (input, init) => {
      const url = new URL(String(input), location.origin);
      if (url.pathname.endsWith('/work-stages')) return Response.json({ stages });
      if (url.pathname.endsWith('/board')) {
        if (url.searchParams.get('q')) return Response.json(board([]));
        if (url.searchParams.get('lane_offset') === '1') {
          laneNextCalls += 1;
          laneNextSignal = init?.signal ?? undefined;
          return new Promise<Response>((resolve) => {
            resolveLaneNext = resolve;
          });
        }
        return Response.json(
          board([firstLane], {
            counts: { ...board().counts, waiting: 4 },
            total_lanes: 3,
            has_more_lanes: true,
          }),
        );
      }
      if (url.searchParams.getAll('stage').length > 0) {
        if (deferColRefresh) {
          return new Promise<Response>((resolve) => {
            resolveColRefresh = resolve;
          });
        }
        colCalls += 1;
        colSignal = init?.signal ?? undefined;
        return new Promise<Response>((resolve) => {
          resolveCol = resolve;
        });
      }
      return Response.json({ ...page, outcomes: [] });
    });

    // Act by clicking Load more projects twice while the continuation is in flight.
    const scope = await openBoard();
    const loadProjects = await scope.findByRole('button', { name: 'Load more projects (2)' });
    fireEvent.click(loadProjects);
    fireEvent.click(loadProjects);

    // Assert project continuation locks with busy feedback and does not duplicate or abort the request.
    await waitFor(() => expect(loadProjects).toBeDisabled());
    expect(loadProjects).toHaveAttribute('aria-busy', 'true');
    expect(laneNextCalls).toBe(1);
    expect(laneNextSignal?.aborted).toBe(false);

    // Act by failing and retrying the project continuation.
    resolveLaneNext?.(Response.json({ error: 'Lane page failed' }, { status: 500 }));
    const retryProjects = await scope.findByRole('button', { name: 'Retry (2)' });
    expect(retryProjects.closest('.sf-board-continuation')).toContainElement(
      scope.getByRole('alert'),
    );
    fireEvent.click(retryProjects);
    await waitFor(() => expect(laneNextCalls).toBe(2));
    resolveLaneNext?.(Response.json(board([extraLane], { total_lanes: 2, has_more_lanes: false })));
    expect(await scope.findByRole('link', { name: 'Extra lane card' })).toBeVisible();

    // Act by focusing the project and clicking the column continuation twice while in flight.
    fireEvent.click(scope.getByRole('button', { name: '+3 more' }));
    const colMore = await scope.findByRole('button', { name: '+3 more' });
    fireEvent.click(colMore);
    fireEvent.click(colMore);

    // Assert column continuation keeps its label, locks with busy state, and ignores repeat clicks.
    await waitFor(() => expect(colMore).toBeDisabled());
    expect(colMore).toHaveTextContent('+3 more');
    expect(colMore).toHaveAttribute('aria-busy', 'true');
    expect(colCalls).toBe(1);
    expect(colSignal?.aborted).toBe(false);

    // Act by failing, retrying, and settling one continuation page whose newer matching total grew to 5.
    resolveCol?.(Response.json({ error: 'Column page failed' }, { status: 500 }));
    const retryCol = await scope.findByRole('button', { name: 'Retry (3)' });
    expect(retryCol.closest('.sf-board-column-continuation')).toContainElement(
      scope.getByRole('alert'),
    );
    fireEvent.click(retryCol);
    await waitFor(() => expect(colCalls).toBe(2));
    resolveCol?.(Response.json(taskRows([tailOne], true, 5)));
    expect(await scope.findByRole('link', { name: tailOne.title })).toBeVisible();
    const nextColMore = await scope.findByRole('button', { name: '+3 more' });

    // Act by triggering an unrelated background refresh on the column.
    deferColRefresh = true;
    act(() => StubEventSource.instances.at(-1)?.emitEvent('fleet_changed', {}));
    await waitFor(() => expect(nextColMore).toBeDisabled());

    // Assert background refresh disables the column button without showing busy spinner state.
    expect(nextColMore).not.toHaveAttribute('aria-busy', 'true');
    deferColRefresh = false;
    resolveColRefresh?.(Response.json(taskRows([tailOne], true, 5)));
    await waitFor(() => expect(nextColMore).toBeEnabled());

    // Act by failing page 2, leaving via search, and returning to remount FocusedCards.
    fireEvent.click(nextColMore);
    await waitFor(() => expect(colCalls).toBe(3));
    resolveCol?.(Response.json({ error: 'Second tail failed' }, { status: 500 }));
    await scope.findByRole('button', { name: 'Retry (3)' });
    const searchInput = scope.getByRole('textbox', { name: 'Search board' });
    fireEvent.change(searchInput, { target: { value: 'absent' } });
    await waitFor(() => expect(scope.queryByRole('link', { name: tailOne.title })).toBeNull());
    fireEvent.change(searchInput, { target: { value: '' } });

    // Assert remounting clears hidden cached error/Retry presentation and restores normal +3 more.
    expect(await scope.findByRole('button', { name: '+3 more' })).toBeEnabled();
    expect(scope.queryByRole('alert')).toBeNull();
  });
});
