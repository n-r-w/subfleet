import { act, fireEvent, screen, waitFor, within } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import { board, stages } from '../test/board';
import {
  advanceSession,
  availableResponse,
  entry,
  original,
  registerMonitorShellHooks,
  renderSession,
  SAMPLE_SESSIONS,
  snapshot,
  taskStream,
} from '../test/monitorShell';
import {
  browse,
  detail,
  PRIOR_DAY_ISO,
  page,
  StubEventSource,
  task,
  wheelEarlier,
} from '../test/shell';
import { transcriptHistory } from '../test/transcript';

describe('MonitorShell cached data preservation and timestamps', () => {
  registerMonitorShellHooks();

  // Activity shows only positive active subagent counts for the selected chat.
  it.each([0, 123])('shows the Activity count for %i active subagents', async (active) => {
    // Arrange a chat with a known active count.
    globalThis.fetch = vi.fn(async (input) => {
      const { pathname } = new URL(String(input), location.origin);
      if (pathname.endsWith('/outcomes'))
        return Response.json({ outcomes_cut: 'boot:1', outcomes: [] });
      if (pathname.endsWith('/orch-alpha'))
        return Response.json({ ...detail, task: { ...task, active_count: active } });
      return Response.json(page);
    });

    // Act by opening the chat.
    browse('/tasks/orch-alpha');
    const activity = await screen.findByRole('button', { name: 'Show activity' });

    // Assert the full count is visible or omitted when idle.
    if (active) expect(within(activity).getByText(String(active))).toBeVisible();
    else expect(activity).not.toHaveTextContent(/\d/);
  });

  // Group membership is local to each session and discarded on confirmed deletion.
  it('restores a session group after a view switch but not after its session is deleted', async () => {
    // Arrange two session views with overlapping numeric member keys.
    const grouped = [
      { ...original, index: 1, kind: 'thinking', text: 'First fixture thought' },
      { ...original, index: 2, kind: 'thinking', text: 'Second fixture thought' },
    ];
    globalThis.fetch = vi.fn(async (input) => {
      const url = String(input);
      if (!url.includes('/sessions/')) return Response.json(page);
      const id = url.includes('/sessions/other') ? 'other' : 'sf-cached-1';
      return Response.json({
        ...snapshot,
        session: { ...snapshot.session, id },
        history: transcriptHistory(grouped),
      });
    });
    renderSession();
    const group = () => screen.findByRole('button', { name: /2 thoughts/ });
    fireEvent.click(await group());
    expect(await group()).toHaveAttribute('aria-expanded', 'true');

    // Act by switching sessions and returning while the first is still present.
    fireEvent.click(screen.getByText('switch session'));
    await waitFor(async () => expect(await group()).toHaveAttribute('aria-expanded', 'false'));
    fireEvent.click(screen.getByText('return to session'));
    await waitFor(async () => expect(await group()).toHaveAttribute('aria-expanded', 'true'));

    // Act by deleting the first session from another view, then reopening its fixture key.
    fireEvent.click(screen.getByText('switch session'));
    await waitFor(async () => expect(await group()).toHaveAttribute('aria-expanded', 'false'));
    const stream = await taskStream();
    act(() => stream?.emitEvent('tasks_deleted', { task_ids: ['sf-cached-1'] }));
    fireEvent.click(screen.getByText('return to session'));
    // Assert a reused fixture identity does not resurrect the deleted session's group membership.
    expect(await group()).toHaveAttribute('aria-expanded', 'false');
  });

  it.each([503, 404])(
    'handles a %i detail refresh after the task stream reconnects',
    async (status) => {
      // Arrange a detail failure during reconnect, followed by new activity.
      let requests = 0;
      let recovered = false;
      globalThis.fetch = vi.fn(async (input: RequestInfo | URL) => {
        const url = String(input);
        if (url.includes('/file-availability?')) return availableResponse(url);
        if (recovered)
          return Response.json({
            ...snapshot,
            cursor: 10,
            history: transcriptHistory([entry('live')]),
          });
        if (++requests === 1) return Response.json(snapshot);
        return Response.json({ error: 'refresh failed' }, { status });
      });
      const client = renderSession();
      const stream = await taskStream();

      // Act by reconnecting and letting detail retries finish.
      act(() => {
        stream?.emitError();
        stream?.emitOpen();
      });
      await waitFor(() =>
        expect(client.getQueryState(['sessionDetail', 'sf-cached-1'])?.status).toBe('error'),
      );

      // Assert a missing session stays unavailable; a transient failure can recover.
      if (status === 404) {
        expect(screen.queryByText('refresh failed')).not.toBeInTheDocument();
        expect(StubEventSource.instances.at(-1)?.url).not.toContain('session=');
        return;
      }
      expect(await screen.findByText('Data out of date')).toBeVisible();
      expect(StubEventSource.instances.at(-1)).toBe(stream);
      recovered = true;
      advanceSession(10);
      await screen.findByText('Answer', { selector: '.sf-entry-tag' });
      expect(await screen.findByRole('link', { name: 'src' })).toHaveAttribute(
        'href',
        '/files/live#L2',
      );
    },
  );

  // Restores pause state, scroll position, and expanded panels after returning to a session.
  it('restores a paused, expanded transcript after switching sessions', async () => {
    // Arrange a session transcript with expandable content.
    globalThis.fetch = vi.fn(async (input) =>
      Response.json({
        ...snapshot,
        session: { ...snapshot.session, id: String(input).split('/').at(-1) },
        history: transcriptHistory([
          original,
          { ...original, index: 2, kind: 'thinking', text: 'analysis\nmore' },
        ]),
      }),
    );
    renderSession();
    // Act: expand entries, scroll up to pause follow, switch away, and return.
    fireEvent.click(await screen.findByRole('button', { name: /analysis/ }));
    const scroll = screen.getByTestId('transcript-scroll-container');
    Object.defineProperties(scroll, { scrollHeight: { value: 900 }, clientHeight: { value: 300 } });
    scroll.scrollTop = 600;
    fireEvent.scroll(scroll);
    fireEvent.wheel(scroll, { deltaY: -582 });
    scroll.scrollTop = 18;
    fireEvent.scroll(scroll);
    fireEvent.click(screen.getByText('switch session'));
    await screen.findByRole('button', { name: /analysis/ });
    fireEvent.click(screen.getByText('return to session'));
    // Assert the restored viewport stays paused and the same row stays expanded.
    expect(await screen.findByRole('button', { name: /analysis/ })).toHaveAttribute(
      'aria-expanded',
      'true',
    );
    const restored = screen.getByTestId('transcript-scroll-container');
    expect(restored.scrollTop).toBe(18);
    Object.defineProperties(restored, {
      scrollHeight: { value: 900 },
      clientHeight: { value: 300 },
    });
    fireEvent.scroll(restored);
    expect(screen.getByRole('button', { name: 'Jump to latest' })).toBeVisible();
  });

  // A refresh arriving before the reopened transcript reports its viewport respects saved intent.
  it.each(['detached', 'following'] as const)(
    'reconciles an early disjoint refresh for a %s reader',
    async (reader) => {
      // Arrange two sessions and a tail that advances while the first is not selected.
      const first = 'sf-cached-1';
      const passage = (index: number, text: string) => ({ ...original, index, text });
      const older = [passage(1, 'Cached reading passage'), passage(2, 'Cached tail')];
      const cursor = detail.cursor + 100;
      const latest = passage(cursor, 'Disjoint live tail');
      const fetch = vi.fn(async (input: RequestInfo | URL) => {
        const url = new URL(String(input), location.origin);
        if (!url.pathname.includes('/sessions/')) return Response.json({});
        const id = url.pathname.split('/').at(-1);
        const refresh = id === first && url.searchParams.has('limit');
        const entries = refresh ? [latest] : id === first ? older : [passage(1, 'Other session')];
        return Response.json({
          ...snapshot,
          cursor: refresh ? cursor : snapshot.cursor,
          session: { ...snapshot.session, id, transcript_cursor: refresh ? cursor : 0 },
          history: transcriptHistory(entries),
          has_before: refresh,
          count_before: refresh ? older.length : 0,
          count_within: entries.length,
          history_indices: entries.map((_, i) => i + (refresh ? older.length : 0)),
        });
      });
      globalThis.fetch = fetch;
      const client = renderSession();
      await screen.findByText('Cached reading passage');
      await taskStream();
      if (reader === 'detached') {
        const scroll = screen.getByTestId('transcript-scroll-container');
        Object.defineProperties(scroll, {
          scrollHeight: { value: 900 },
          clientHeight: { value: 300 },
        });
        scroll.scrollTop = 600;
        fireEvent.wheel(scroll, { deltaY: -582 });
        scroll.scrollTop = 18;
        fireEvent.scroll(scroll);
      }

      // Act by receiving live output from another view, then reopening without a measured span.
      fireEvent.click(screen.getByText('switch session'));
      await screen.findByText('Other session');
      advanceSession(cursor);
      fireEvent.click(screen.getByText('return to session'));
      const key = ['sessionDetail', first];
      await waitFor(() => {
        expect(
          fetch.mock.calls.some(([input]) => String(input).includes(`/sessions/${first}?limit=`)),
        ).toBe(true);
        expect(client.isFetching({ queryKey: key })).toBe(0);
      });

      // Assert a detached passage survives and can go Latest, while a following one reaches the new tail.
      if (reader === 'detached') {
        expect(await screen.findByText('Cached reading passage')).toBeInTheDocument();
        expect(screen.queryByText('Disjoint live tail')).not.toBeInTheDocument();
        expect(client.getQueryData(key)).toMatchObject({ has_after: true });
        expect(screen.getByRole('button', { name: 'Jump to latest' })).toBeVisible();
      } else {
        expect(await screen.findByText('Disjoint live tail')).toBeInTheDocument();
        expect(screen.queryByText('Cached reading passage')).not.toBeInTheDocument();
        expect(client.getQueryData(key)).toMatchObject({ has_after: false });
      }
    },
  );

  // A short transcript must not consume adjacent pages while the board covers it.
  it('resumes detail underfill only after closing the workspace board', async () => {
    // Arrange a pending initial detail read and one measured row below the board.
    let release!: () => void;
    const pending = new Promise<void>((resolve) => {
      release = resolve;
    });
    const height = Object.getOwnPropertyDescriptor(Element.prototype, 'clientHeight')?.get;
    vi.spyOn(Element.prototype, 'clientHeight', 'get').mockImplementation(function (this: Element) {
      return this.getAttribute('data-testid') === 'transcript-scroll-container'
        ? 600
        : (height?.call(this) ?? 0);
    });
    const fetch = vi.fn(async (input: RequestInfo | URL) => {
      const url = new URL(String(input), location.origin);
      if (url.pathname.endsWith('/board')) return Response.json(board());
      if (url.pathname.endsWith('/work-stages')) return Response.json({ stages });
      if (!url.pathname.includes('/sessions/')) return Response.json({});
      const older = url.searchParams.has('before');
      if (!older) await pending;
      const entry = older
        ? { ...original, text: 'Older transcript answer' }
        : { ...original, index: 2, text: 'Short transcript answer' };
      return Response.json({
        ...snapshot,
        history: transcriptHistory([entry]),
        has_before: !older,
        count_before: older ? 0 : 1,
        count_within: 1,
        count_after: older ? 1 : 0,
        history_indices: [older ? 0 : 1],
      });
    });
    globalThis.fetch = fetch;
    renderSession();
    fireEvent.click(screen.getByRole('button', { name: 'Workspace board', pressed: false }));
    const overlay = await screen.findByRole('region', { name: 'Workspace board' });

    // Act by finishing the initial read while the board still covers the transcript.
    release();
    await screen.findByText('Short transcript answer');
    await act(() => new Promise<void>((resolve) => requestAnimationFrame(() => resolve())));

    // Assert no preceding page was fetched while covered.
    const preceding = () =>
      fetch.mock.calls.filter(([input]) =>
        new URL(String(input), location.origin).searchParams.has('before'),
      );
    expect(preceding()).toHaveLength(0);

    // Act and assert: uncovering the viewport resumes its underfill read.
    fireEvent.click(within(overlay).getByRole('button', { name: 'Close workspace board' }));
    expect(await screen.findByText('Older transcript answer')).toBeInTheDocument();
    expect(preceding()).toHaveLength(1);
  });

  it('opens a delegated session from the flat list and returns to a paged timeline', async () => {
    localStorage.clear();
    globalThis.fetch = vi.fn(async (input) => {
      const url = new URL(String(input), location.origin);
      if (url.pathname.endsWith('/outcomes'))
        return Response.json({ outcomes_cut: 'boot:1', outcomes: [] });
      if (url.pathname.endsWith('/sf-cached-1'))
        return Response.json({ ...snapshot, history: transcriptHistory([original]) });
      if (!url.pathname.endsWith('/orch-alpha')) return Response.json(page);
      const older = url.searchParams.get('before') === '7';
      return Response.json({
        ...detail,
        task: { ...task, title: 'Cached task description', active_count: 2 },
        sessions: [
          ...SAMPLE_SESSIONS.map((s) => ({ ...s, local_id: 'compact-ref' })),
          { ...SAMPLE_SESSIONS[0], id: 'sf-other', local_id: 'other', description: 'Second' },
        ],
        has_before: !older,
        timeline: older
          ? [
              {
                kind: 'session_created',
                cursor: 1,
                session_id: 'sf-cached-1',
                created_at: PRIOR_DAY_ISO,
              },
            ]
          : [
              ...detail.timeline,
              {
                kind: 'tool_call',
                created_at: PRIOR_DAY_ISO,
                cursor: 8,
                action: {
                  id: 's',
                  tool: 'subagent_start',
                  target_id: 'sf-cached-1',
                  targets: [],
                  invoked: 8,
                  invoked_at: PRIOR_DAY_ISO,
                  effect: 9,
                  returned: 10,
                },
              },
            ],
      });
    });
    browse('/tasks/orch-alpha');
    expect(screen.queryByText('Earlier activity')).toBeNull();
    const main = within(screen.getByRole('main'));
    expect(await main.findByText('External session', { selector: 'header strong' })).toBeVisible();
    const count = main.getByTitle('2 active');
    expect(count).toHaveTextContent(/^2$/);
    expect(count).toHaveAttribute('aria-label', '2 active');
    expect(main.queryByText(/Delegated sessions/)).toBeNull();
    expect(main.queryByText(/observed origin/)).toBeNull();
    const start = await main.findByRole('button', {
      name: 'coder · Cached task description',
    });
    expect(start).toHaveAttribute('title', 'coder · Cached task description');
    expect(start.closest('details')).toBeNull();
    expect(start.parentElement?.querySelector('svg[data-entity="subagent"]')).toHaveAttribute(
      'data-call-state',
      'succeeded',
    );
    expect(start.parentElement).not.toHaveTextContent('Started');
    fireEvent.click(start);
    await screen.findByLabelText('Session detail');
    fireEvent.click(screen.getByRole('button', { name: 'Back' }));
    act(() => StubEventSource.instances.at(-1)?.emitOpen());
    wheelEarlier();
    await waitFor(() => expect(screen.getByTitle('Session created')).toBeVisible());
    const inspector = screen.getByRole('complementary', { name: 'Inspector' });
    expect(within(inspector).getByLabelText('Search subagents')).toBeVisible();
    const list = within(inspector).getByRole('list', { name: 'Subagents' });
    expect(within(list).getAllByRole('button')).toHaveLength(2);
    fireEvent.click(within(list).getAllByRole('button')[0] as HTMLElement);
    await waitFor(() =>
      expect(screen.getByText('Answer', { selector: '.sf-entry-tag' })).toBeVisible(),
    );
    expect(screen.queryByRole('button', { name: /stop|send|steer/i })).toBeNull();
    fireEvent.click(screen.getByRole('button', { name: 'Back' }));
    await waitFor(() => expect(screen.getByTitle('Session created')).toBeVisible());
    expect(screen.getByTitle('Check dependencies')).toBeVisible();
  });

  it('shows root activity, independent child settlements, and both external waits', async () => {
    const session = snapshot.session;
    // Arrange the strict wire shape: own activity plus a direct-child settlement.
    const step = detail.timeline[0];
    const action = (tool: string, cursor: number) => ({
      cursor,
      kind: 'tool_call',
      created_at: PRIOR_DAY_ISO,
      action: {
        tool,
        id: tool,
        caller_prompt: 1,
        target_prompt: 2,
        invoked: cursor,
        invoked_at: PRIOR_DAY_ISO,
        returned: cursor + 1,
        target_id: tool === 'subagent_wait' ? undefined : session.id,
        targets: [{ local_id: 'one', session_id: session.id, outcome: 'completed' }],
      },
    });
    const timeline = [
      step,
      {
        cursor: 8,
        created_at: PRIOR_DAY_ISO,
        kind: 'turn_finished',
        child_settlement: {
          session_id: session.id,
          agent: session.agent,
          description: session.description,
          prompt_number: 1,
          outcome: 'completed',
        },
      },
      action('subagent_wait', 9),
      {
        ...action('subagent_wait', 10),
        action: {
          ...action('subagent_wait', 10).action,
          id: 'timed-out-wait',
          timed_out: true,
        },
      },
      action('subagent_send', 11),
      {
        ...action('subagent_start', 12),
        action: { ...action('subagent_start', 12).action, returned: undefined },
      },
      {
        ...action('subagent_start', 13),
        action: {
          ...action('subagent_start', 13).action,
          id: 'failed',
          diagnostic: 'no resources',
        },
      },
    ];
    globalThis.fetch = vi.fn(async (input) =>
      Response.json(
        String(input).endsWith('/outcomes')
          ? { outcomes_cut: 'boot:1', outcomes: [] }
          : String(input).endsWith('/orch-alpha')
            ? { ...detail, cursor: 14, sessions: [session], timeline }
            : page,
      ),
    );
    browse('/tasks/orch-alpha');
    const main = within(screen.getByRole('main'));
    // Assert own workflow rows and the child's completion retain their separate axes.
    const finished = (await main.findByText('Finished ·')).closest('article');
    if (!finished) throw Error('Missing result article');
    expect(
      await within(finished).findByRole('button', { name: 'coder · Cached task description' }),
    ).toBeVisible();
    expect(within(finished).getByRole('img', { name: 'Agent: succeeded' })).toBeVisible();
    expect(main.getByRole('img', { name: 'Workflow' })).toBeVisible();
    expect(main.getByRole('img', { name: 'Agent: running' })).toBeVisible();
    expect(main.getByRole('img', { name: 'Agent: failed' })).toBeVisible();
    // Act by opening the failed call and the timed-out wait after the routine wait.
    fireEvent.click(main.getByRole('button', { name: 'Start details' }));
    expect(main.getByText('no resources')).toBeVisible();
    const waitIcons = main.getAllByRole('img', { name: 'Wait: succeeded' });
    expect(waitIcons).toHaveLength(2);
    const waitIcon = waitIcons[1] as HTMLElement;
    fireEvent.click(waitIcon);
    const expanded = waitIcon.closest('details');
    if (!expanded) throw Error('Missing action details');
    // Assert the target description is not repeated on the collapsed row.
    expect(expanded).toHaveAttribute('open');
    expect(expanded).toHaveTextContent('Timed out');
    expect(expanded.querySelector('summary')).toHaveTextContent('Wait · coder');
    expect(expanded.querySelector('summary')).not.toHaveTextContent('Cached task description');
    expect(
      (await within(expanded).findByRole('button', { name: 'coder' })).closest('[title]'),
    ).toHaveAttribute('title', 'Cached task description');
  });

  it('opens root progress in the header and expands readable workflow changes without run identifiers', async () => {
    const run = {
      run_id: 'opaque',
      workflow_id: 'coding',
      stage_id: 'test',
      stage_summary: 'Exercise changes',
      description: 'Build feature',
      cwd: '/other',
      status: 'active',
      revision: 417,
    };
    const event = {
      ...run,
      kind: 'transition',
      from: { id: 'build', summary: 'Build the patch' },
      to: { id: 'test' },
      ground: 'user_requests_fix',
      basis: 'Patch built',
    };
    const timeline = [
      { ...detail.timeline[0], workflow: event },
      {
        ...detail.timeline[0],
        cursor: 8,
        workflow: {
          ...event,
          kind: 'replace',
          successor_id: 'opaque-next',
          successor_workflow_id: 'review',
          successor_stage: { id: 'inspect' },
        },
      },
    ];
    globalThis.fetch = vi.fn(async (input) =>
      Response.json(
        String(input).endsWith('/outcomes')
          ? { outcomes_cut: 'boot:1', outcomes: [] }
          : String(input).endsWith('/orch-alpha')
            ? { ...detail, workflows: [run], timeline }
            : page,
      ),
    );
    browse('/tasks/orch-alpha');
    const pill = await screen.findByRole('button', { name: 'coding · test' });
    expect(pill.closest('header')).toHaveTextContent(task.title);
    expect(pill.querySelector('[data-entity="workflow"]')).toBeVisible();
    expect(document.body).not.toHaveTextContent('↗');
    expect(screen.getByText('No subagents yet')).toBeVisible();
    fireEvent.click(pill);
    await waitFor(() => expect(screen.getByText('Exercise changes')).toBeVisible());
    expect(screen.getByText('Build feature')).toBeVisible();
    expect(screen.getByText('/other')).toBeVisible();
    const step = await screen.findByTitle('coding · build → test');
    expect(step).toHaveTextContent('coding · build → test');
    expect(step.closest('summary')).toHaveTextContent('Patch built');
    expect(step.closest('summary')).toHaveTextContent('Fix requested');
    expect(step.closest('details')).not.toHaveAttribute('open');
    fireEvent.click(step);
    await waitFor(() => expect(step.closest('details')).toHaveTextContent('Build the patch'));
    const replacement = screen.getByTitle('coding → review');
    expect(replacement).toHaveTextContent('coding → review');
    await waitFor(() => expect(replacement).toBeVisible());
    fireEvent.click(replacement);
    await waitFor(() =>
      expect(replacement.closest('details')).toHaveTextContent('review · inspect'),
    );
    expect(document.body).not.toHaveTextContent(/Run ID|Revision|Successor run|opaque|417/);
  });

  it('uses the same saved runs in Activity and the Session badge even with incomplete history', async () => {
    // Arrange an assignment that failed before acceptance, without an exit event.
    localStorage.clear();
    const run = {
      session_id: 'sf-cached-1',
      run_id: 'run-1',
      workflow_id: 'audit',
      stage_id: 'plan',
      status: 'failed',
      revision: 2,
      cwd: '/work',
      physical_cwd: '/work',
    };
    let runs = [run];
    let rootOwner: string | undefined;
    globalThis.fetch = vi.fn(async (input) => {
      const url = String(input);
      if (url.endsWith('/outcomes')) return Response.json({ outcomes_cut: 'boot:1', outcomes: [] });
      if (url.endsWith('/sf-cached-1'))
        return Response.json({
          ...snapshot,
          history: transcriptHistory([
            {
              ...original,
              kind: 'workflow',
              workflow: {
                run_id: run.run_id,
                workflow_id: run.workflow_id,
                revision: 1,
                kind: 'initial_workflow',
                to: { id: 'plan', summary: 'Plan the audit' },
                created_at: PRIOR_DAY_ISO,
              },
            },
          ]),
        });
      if (url.endsWith('/orch-alpha'))
        return Response.json({
          ...detail,
          sessions: [...SAMPLE_SESSIONS, { ...SAMPLE_SESSIONS[0], id: 'other' }],
          workflows: [
            {
              ...run,
              session_id: rootOwner,
              run_id: 'root',
              workflow_id: 'orchestrate',
              status: 'active',
            },
            {
              ...run,
              run_id: 'sibling',
              session_id: 'other',
              workflow_id: 'other',
              status: 'active',
            },
            // The API orders each owner's runs active first, then newest first.
            ...runs.toReversed(),
            { ...run, session_id: '', run_id: 'prior-root', workflow_id: 'legacy' },
          ],
        });
      return Response.json(page);
    });

    // Act by opening the session directly.
    browse('/tasks/orch-alpha/sessions/sf-cached-1');
    const session = within(await screen.findByRole('region', { name: 'Session detail' }));
    const activity = within(await screen.findByRole('complementary', { name: 'Inspector' }));
    // Assert the original assignment remains in history, but is no longer active.
    const card = within(
      (await activity.findByRole('list'))
        .querySelector('button[aria-current="true"]')
        ?.closest('.sf-session-card') as HTMLElement,
    );
    expect(card.queryByTitle(/^audit · plan/m)).toBeNull();
    expect(card.queryByTitle(/^other · plan/m)).toBeNull();
    const sibling = within(
      activity
        .getByRole('list')
        .querySelector('button.sf-session-select:not([aria-current])')
        ?.closest('.sf-session-card') as HTMLElement,
    );
    expect(sibling.getByTitle(/^other · plan · active/m)).toHaveAttribute('data-state', 'active');
    expect(activity.queryByText(/orchestrate|legacy/)).toBeNull();
    expect(activity.getAllByTitle(/· plan · active/)).toHaveLength(1);
    await waitFor(() => expect(session.getByTitle('audit · plan')).toBeVisible());
    expect(session.queryByTitle(/^Workflow audit · stage plan/)).toBeNull();
    expect(session.queryByTitle(/^Workflow other · stage plan/)).toBeNull();

    // Act on fresh task snapshots while the historical entries stay unchanged.
    const refresh = () =>
      act(() => StubEventSource.instances.at(-1)?.emitEvent('task_changed', {}));
    const next = { ...run, run_id: 'run-2', workflow_id: 'coding', status: 'active', revision: 1 };
    rootOwner = '';
    runs = [run, next];
    refresh();
    // Assert activation and a stage transition come from the selected session's current run.
    expect(await session.findByTitle(/^Workflow coding · stage plan/)).toHaveTextContent(
      'coding · plan',
    );
    const advanced = { ...next, stage_id: 'build', revision: 2 };
    runs = [run, advanced];
    refresh();
    expect(await session.findByTitle(/^Workflow coding · stage build/)).toHaveTextContent(
      'coding · build',
    );
    expect(activity.queryByText(/orchestrate/)).toBeNull();
    expect(card.getByTitle(/^coding · build · active/m)).toHaveAttribute('data-state', 'active');
    expect(activity.queryByTitle(/^audit · plan/m)).toBeNull();

    // Act by replacing that run, then exiting the successor.
    const replaced = { ...advanced, status: 'replaced', revision: 3 };
    const successor = { ...next, run_id: 'run-3', workflow_id: 'review' };
    runs = [run, replaced, successor];
    refresh();
    // Assert the replacement is visible in both views and exit removes only the badge.
    expect(await session.findByTitle(/^Workflow review · stage plan/)).toHaveTextContent(
      'review · plan',
    );
    expect(activity.getByTitle(/^review · plan · active/m)).toHaveAttribute('data-state', 'active');
    runs = [run, replaced, { ...successor, status: 'exited', revision: 2 }];
    refresh();
    await waitFor(() => expect(card.queryByTitle(/^review · plan/m)).toBeNull());
    expect(activity.queryByTitle(/^coding · build/m)).toBeNull();
    expect(session.queryByTitle(/^Workflow review · stage plan/)).toBeNull();

    // Act by activating a new run after exit.
    runs = [...runs, { ...next, run_id: 'run-4', workflow_id: 'check' }];
    refresh();
    // Assert a prior exit cannot hide the new stage.
    expect(await session.findByTitle(/^Workflow check · stage plan/)).toHaveTextContent(
      'check · plan',
    );
  });
});
