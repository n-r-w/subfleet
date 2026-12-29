import { act, fireEvent, screen, waitFor, within } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import { AVAILABILITY_TTL_MS } from '../state/fileAvailabilityStore';
import { browse, page, StubEventSource, task, wheelEarlier } from '../test/shell';
import { activity, connect, managed, peer } from '../test/workbench';

describe('Managed workbench', () => {
  // Valid grants for missing files must stay non-clickable without triggering a renewal fetch.
  it('skips renewal for valid grants whose files do not exist on disk', async () => {
    // Arrange a row referencing one existing file and one non-existent target with valid grants.
    let renewals = 0;
    peer((path) => {
      if (path === 'tasks/orch-alpha')
        return Response.json({
          ...managed,
          timeline: [
            {
              ...activity(7, 'turn_finished', ''),
              chat: {
                attempt_id: 1,
                item_id: 'reply',
                text: '[docs](doc.md) `too_many_pings`',
                file_links: [
                  { raw_target: 'doc.md', token: 'doc-token' },
                  { raw_target: 'too_many_pings', token: 'missing-token' },
                ],
              },
            },
          ],
        });
      if (path.startsWith('tasks/orch-alpha?before=')) {
        renewals++;
        return Response.json(managed);
      }
      if (path.startsWith('file-availability?'))
        return Response.json({ available: ['doc-token'], expired: [] });
    });

    // Act by rendering the task and waiting for availability to settle.
    browse('/tasks/orch-alpha');
    await connect();
    expect(await screen.findByRole('link', { name: 'docs' })).toHaveAttribute(
      'href',
      '/files/doc-token',
    );
    expect(screen.getByText('too_many_pings')).not.toHaveAttribute('href');

    // Assert no renewal page read was triggered for the non-existent valid grant.
    expect(renewals).toBe(0);
  });

  it('opens only available task grants, refreshing the original item on expiry', async () => {
    let expired = false;
    peer((path) => {
      if (path === 'tasks/orch-alpha' || path === 'tasks/orch-alpha?before=8&limit=5')
        return Response.json({
          ...managed,
          timeline: [
            {
              ...activity(7, 'turn_finished', ''),
              chat: {
                attempt_id: 1,
                item_id: 'reply',
                text: '[docs](doc.md) [missing](other.md)',
                file_links: [
                  { raw_target: 'doc.md', token: expired ? 'new' : 'old' },
                  { raw_target: 'other.md', token: 'missing' },
                ],
              },
            },
          ],
        });
      if (path.startsWith('file-availability?'))
        return Response.json({ available: ['old', 'new'], expired: [] });
      if (path === 'files/old') {
        expired = true;
        return Response.json({ code: 'grant_invalid', error: 'expired' }, { status: 404 });
      }
      if (path === 'files/new')
        return Response.json({
          token: 'new',
          origin: { kind: 'task', id: task.id },
          name: 'doc.md',
          path: '/actual/doc.md',
          preview_kind: 'markdown',
          text: 'Fresh evidence',
        });
    });
    browse('/tasks/orch-alpha');
    await connect();
    fireEvent.click(await screen.findByRole('link', { name: 'docs' }));
    expect(screen.getByText('missing')).not.toHaveAttribute('href');
    expect(await screen.findByText('Fresh evidence')).toBeVisible();
    // Assert a separate tab will inspect the same managed grant as the drawer.
    expect(screen.getByRole('link', { name: 'Open in new tab' })).toHaveAttribute(
      'href',
      '/files/new',
    );
  });

  // Transcript traffic stays live while host availability and grant renewal wait for reveal.
  it('defers reconnect grant checks and new links while hidden', async () => {
    // Arrange a mounted task link and record targeted availability and renewal reads.
    const visibility = vi.spyOn(document, 'visibilityState', 'get').mockReturnValue('visible');
    const linked = (cursor: number, name: string) => {
      const row = activity(cursor, 'turn_finished', `[${name}](${name}.md)`, false, cursor);
      return {
        ...row,
        chat: { ...row.chat, file_links: [{ raw_target: `${name}.md`, token: name }] },
      };
    };
    const first = linked(7, 'existing');
    const next = linked(9, 'arrived');
    const batches: string[][] = [];
    let renewals = 0;
    let restarted = false;
    peer((path) => {
      if (path === 'tasks/orch-alpha')
        return Response.json({
          ...managed,
          metadata_digest: restarted ? 'next:task' : managed.metadata_digest,
          cursor: first.cursor,
          timeline: [first],
        });
      if (path.startsWith('file-availability?')) {
        const tokens = new URLSearchParams(path.split('?')[1]).getAll('token');
        batches.push(tokens);
        return Response.json({ available: tokens, expired: [] });
      }
      if (path.startsWith('tasks/orch-alpha?before=')) renewals++;
    });
    browse('/tasks/orch-alpha');
    await connect();
    expect(await screen.findByRole('link', { name: 'existing' })).toBeVisible();
    const stream = StubEventSource.instances.at(-1);
    batches.length = 0;

    // Act by hiding the document, reconnecting and delivering another linked transcript row.
    visibility.mockReturnValue('hidden');
    await act(async () => {
      document.dispatchEvent(new Event('visibilitychange'));
      restarted = true;
      stream?.emitError();
      stream?.emitOpen({ synced: false });
      stream?.emitEvent('stream_synced', { boot_id: 'next', task_synced: false });
      stream?.emitEvent('workspace_changed', { rev: 1 });
      stream?.emitEvent('task_activity', next);
    });
    expect(await screen.findByText('arrived')).toBeVisible();
    expect(batches).toEqual([]);
    expect(renewals).toBe(0);

    // Act and assert: the visible workspace accounts for both grants on reveal.
    visibility.mockReturnValue('visible');
    await act(async () => document.dispatchEvent(new Event('visibilitychange')));
    expect(await screen.findByRole('link', { name: 'arrived' })).toBeVisible();
    expect(batches.flat().sort()).toEqual(['arrived', 'existing']);
    expect(renewals).toBe(0);
    visibility.mockRestore();
  });

  // A probe that finishes in a hidden tab must not start a targeted renewal until reveal.
  it('defers renewal when a pending availability pass completes while hidden', async () => {
    // Arrange a linked task row with an in-flight availability request.
    const visibility = vi.spyOn(document, 'visibilityState', 'get').mockReturnValue('visible');
    let release!: () => void;
    const first = new Promise<Response>((resolve) => {
      release = () => resolve(Response.json({ available: [], expired: ['old'] }));
    });
    const row = activity(7, 'turn_finished', '[linked](file.md)');
    let checks = 0;
    let renewals = 0;
    peer((path) => {
      if (path === 'tasks/orch-alpha' || path.startsWith('tasks/orch-alpha?before=')) {
        const renewing = path.includes('?before=');
        if (renewing) renewals++;
        const token = renewing ? 'fresh' : 'old';
        return Response.json({
          ...managed,
          timeline: [
            { ...row, chat: { ...row.chat, file_links: [{ raw_target: 'file.md', token }] } },
          ],
        });
      }
      if (path.startsWith('file-availability?')) {
        checks++;
        return checks === 1
          ? first
          : Response.json(
              path.includes('token=fresh')
                ? { available: ['fresh'], expired: [] }
                : { available: [], expired: ['old'] },
            );
      }
    });
    browse('/tasks/orch-alpha');
    await connect();
    await waitFor(() => expect(checks).toBe(1));

    // Act and assert: an expired grant reported while hidden cannot renew its source.
    visibility.mockReturnValue('hidden');
    await act(async () => {
      document.dispatchEvent(new Event('visibilitychange'));
      release();
    });
    expect(checks).toBe(1);
    expect(renewals).toBe(0);

    // Act and assert: one targeted renewal repairs the existing row on reveal.
    visibility.mockReturnValue('visible');
    await act(async () => document.dispatchEvent(new Event('visibilitychange')));
    expect(await screen.findByRole('link', { name: 'linked' })).toHaveAttribute(
      'href',
      '/files/fresh',
    );
    expect(renewals).toBe(1);
    // The completed probe is still fresh on reveal; only the replacement needs a new check.
    expect(checks).toBe(2);
    visibility.mockRestore();
  });

  // A row consumes its bounded renewal only after all availability batches are accounted for.
  it.each([false, true])(
    'renews 129 expired grants together (second batch first: %s)',
    async (reverse) => {
      // Arrange one answer with enough independent grants to require two availability requests.
      const files = Array.from({ length: 129 }, (_, i) => `file-${i}.md`);
      const renewal = 'tasks/orch-alpha?before=8&limit=5';
      const renewals: string[] = [];
      const availability = new Map<number, () => void>();
      peer((path) => {
        if (path === 'tasks/orch-alpha' || path === renewal) {
          const refresh = path === renewal;
          if (refresh) renewals.push(path);
          const row = activity(
            7,
            'turn_finished',
            files.map((name) => `[${name}](${name})`).join(' '),
          );
          return Response.json({
            ...managed,
            timeline: [
              {
                ...row,
                chat: {
                  ...row.chat,
                  file_links: files.map((raw_target, i) => ({
                    raw_target,
                    token: `${refresh ? 'new' : 'old'}-${i}`,
                  })),
                },
              },
            ],
          });
        }
        if (path.startsWith('file-availability?')) {
          const tokens = new URLSearchParams(path.split('?')[1]).getAll('token');
          if (tokens[0]?.startsWith('old-'))
            return new Promise<Response>((resolve) =>
              availability.set(tokens.length, () =>
                resolve(Response.json({ available: [], expired: tokens })),
              ),
            );
          return Response.json({ available: tokens, expired: [] });
        }
      });
      browse('/tasks/orch-alpha');
      await connect();
      await waitFor(() => expect([...availability.keys()].sort((a, b) => a - b)).toEqual([1, 128]));

      // Act: complete both batches in the chosen order.
      await act(async () => availability.get(reverse ? 1 : 128)?.());
      await act(async () => availability.get(reverse ? 128 : 1)?.());

      // Assert every renewed target is clickable after exactly one source read.
      await waitFor(() => {
        expect(screen.getByRole('link', { name: 'file-0.md' })).toBeVisible();
        expect(screen.getByRole('link', { name: 'file-128.md' })).toBeVisible();
        expect(screen.getAllByRole('link', { name: /^file-\d+\.md$/ })).toHaveLength(129);
      });
      expect(renewals).toEqual([renewal]);
    },
  );

  // Build a timeline page with a retained and a removed source path.
  function linkedPage(kept: string, removed: string) {
    const row = activity(7, 'turn_finished', '[keep](kept.md) [remove](removed.md)');
    const file_links = [
      { raw_target: 'kept.md', token: kept },
      { raw_target: 'removed.md', token: removed },
    ];
    return Response.json({
      ...managed,
      timeline: [{ ...row, chat: { ...row.chat, file_links } }],
    });
  }

  it('renews earlier task links in place on reconnect and rechecks removed files', async () => {
    // Arrange a page which will be retained outside the next snapshot.
    let restarted = false;
    let active = 0;
    let earlierReads = 0;
    const other = { ...task, id: 'beta', title: 'Other task' };
    peer((path) => {
      if (path.startsWith('tasks?'))
        return Response.json({
          ...page,
          tasks: [...page.tasks, { group_key: other.project.key, task: other }],
        });
      if (path === 'tasks/beta') return Response.json({ ...managed, task: other });
      if (path === 'tasks/orch-alpha')
        return Response.json({
          ...managed,
          task: { ...managed.task, active_count: active },
          metadata_digest: restarted ? 'next:task' : managed.metadata_digest,
          has_before: true,
          timeline: [activity(9, 'input_sent', 'Recent', false, 2, 'instruction')],
        });
      if (path.startsWith('tasks/orch-alpha?before=')) {
        earlierReads++;
        return linkedPage(restarted ? 'fresh' : 'old', restarted ? 'removed' : 'present');
      }
      if (path.startsWith('file-availability?')) {
        const tokens = new URLSearchParams(path.split('?')[1]).getAll('token');
        return Response.json(
          restarted
            ? {
                available: tokens.filter((token) => token === 'fresh'),
                expired: tokens.filter((token) => token === 'old' || token === 'present'),
              }
            : { available: ['old', 'present'], expired: [] },
        );
      }
    });
    browse('/tasks/orch-alpha');
    await screen.findByText('Recent');
    await connect();
    wheelEarlier();
    const anchor = (await screen.findByRole('link', { name: 'keep' })).closest('article');
    expect(screen.getByRole('link', { name: 'remove' })).toBeVisible();

    // Act by reopening the stream after the daemon lost its grant store.
    restarted = true;
    const stream = StubEventSource.instances.at(-1);
    act(() => {
      stream?.emitError();
      stream?.emitOpen({ synced: false });
      stream?.emitEvent('stream_synced', { boot_id: 'next', task_synced: false });
      stream?.emitEvent('workspace_changed', { rev: 1 });
    });

    // Assert the existing row stays mounted and only a surviving file activates.
    await waitFor(() =>
      expect(screen.getByRole('link', { name: 'keep' })).toHaveAttribute('href', '/files/fresh'),
    );
    expect(screen.getByText('keep').closest('article')).toBe(anchor);
    expect(screen.getByText('remove')).not.toHaveAttribute('href');
    expect(screen.queryByText('Earlier activity')).toBeNull();

    // Act on an unrelated controls refresh, then unmount and revisit the page.
    active = 4;
    act(() => stream?.emitEvent('task_changed', {}));
    expect(await screen.findByTitle('4 active')).toHaveTextContent(/^4$/);
    expect(earlierReads).toBe(2);
    fireEvent.click(screen.getByRole('button', { name: /^(?!Actions for).*Other task/ }));
    await waitFor(() => expect(anchor).not.toBeInTheDocument());
    fireEvent.click(screen.getByRole('button', { name: /^(?!Actions for).*Plan migration/ }));

    // Allow the revisited stream to prove continuity with the restarted daemon.
    await waitFor(() => expect(StubEventSource.instances.at(-1)?.url).toContain('task=orch-alpha'));
    await act(async () => {
      const revisited = StubEventSource.instances.at(-1);
      revisited?.emitOpen({ synced: false });
      revisited?.emitEvent('stream_synced', { boot_id: 'next', task_synced: true });
    });
    // Assert a remounted row requests availability with the renewed grant.
    expect(await screen.findByRole('link', { name: 'keep' })).toHaveAttribute(
      'href',
      '/files/fresh',
    );
    expect(screen.getByText('remove')).not.toHaveAttribute('href');
  });

  // A stale virtual revisit rechecks the retained row without renewing valid missing grants.
  it('renews expired links on a stale virtual remount without retrying removed paths', async ({
    onTestFinished,
  }) => {
    // Arrange a retained page outside the latest snapshot and enough rows to scroll it away.
    const realNow = Date.now;
    let offset = 0;
    const clock = vi.spyOn(Date, 'now').mockImplementation(() => realNow() + offset);
    onTestFinished(() => clock.mockRestore());
    let expired = false;
    const reads: string[] = [];
    const checks: string[] = [];
    peer((path) => {
      if (path === 'tasks/orch-alpha')
        return Response.json({
          ...managed,
          cursor: 28,
          has_before: true,
          timeline: Array.from({ length: 20 }, (_, i) =>
            activity(i + 9, 'input_sent', `Recent ${i}`, false, i + 2, 'instruction'),
          ),
        });
      if (path.startsWith('tasks/orch-alpha?before=')) {
        reads.push(path);
        return linkedPage(expired ? 'fresh' : 'old', 'removed');
      }
      if (path.startsWith('file-availability?')) {
        checks.push(path);
        const tokens = new URLSearchParams(path.split('?')[1]).getAll('token');
        return Response.json(
          expired
            ? {
                available: tokens.filter((token) => token === 'fresh'),
                expired: tokens.filter((token) => token === 'old'),
              }
            : { available: ['old', 'removed'], expired: [] },
        );
      }
    });
    const view = browse('/tasks/orch-alpha');
    await connect();
    // Wait for the virtual viewport to render the tail before prepending a page.
    await screen.findByText('Recent 19');
    wheelEarlier();
    const scroller = view.container.querySelector('.sf-timeline') as HTMLElement;
    Object.defineProperties(scroller, {
      scrollHeight: { value: 1050 },
      offsetHeight: { value: 600 },
      clientHeight: { value: 600 },
    });
    fireEvent.scroll(scroller, { target: { scrollTop: 0 } });
    const original = await screen.findByRole('link', { name: 'keep' });
    expect(screen.getByRole('link', { name: 'remove' })).toBeVisible();

    // Act by using the header shortcut and returning after grant expiry.
    const latest = await screen.findByRole('button', { name: 'Jump to latest' });
    expect(latest.closest('header')).toBeNull();
    expect(screen.queryByText('Ready')).toBeNull();
    expired = true;
    fireEvent.click(latest);
    // jsdom does not dispatch the native scroll event produced by scrollToIndex.
    fireEvent.scroll(scroller, { target: { scrollTop: 450 } });
    expect(await screen.findByText('Recent 19')).toBeVisible();
    await waitFor(() => expect(screen.queryByLabelText('Jump to latest')).toBeNull());
    await waitFor(() => expect(original).not.toBeInTheDocument());
    offset = AVAILABILITY_TTL_MS;
    fireEvent.scroll(scroller, { target: { scrollTop: 0 } });

    // Assert one source read, rechecking only the changed token.
    expect(await screen.findByRole('link', { name: 'keep' })).toHaveAttribute(
      'href',
      '/files/fresh',
    );
    expect(screen.getByText('remove')).not.toHaveAttribute('href');
    expect(reads).toEqual([
      'tasks/orch-alpha?before=9&limit=50',
      'tasks/orch-alpha?before=8&limit=5',
    ]);
    expect(checks[0]).toBe('file-availability?token=old&token=removed');
    expect(checks.at(-1)).toBe('file-availability?token=fresh');
  });

  it('renders complete earlier logical items from one edge request', async () => {
    // Arrange the reserved input, bodyless acceptance and a split reply before a complete page.
    const writeText = vi.fn().mockResolvedValue(undefined);
    vi.stubGlobal('navigator', { ...navigator, clipboard: { writeText } });
    const input = activity(4, 'input_sent', 'Original request', false, 2, 'instruction');
    const accepted = activity(5, 'turn_accepted', '', false, 2, 'instruction');
    const rows = [
      { ...input, chat: { ...input.chat, images: [{ id: 'preview' }] } },
      { ...accepted, chat: { ...accepted.chat, delivery: 'acknowledged' } },
      activity(6, 'text', 'First ', true, 2),
      activity(7, 'text', 'part', true, 2),
    ];
    const prior = [
      activity(1, 'input_sent', 'Earlier request', false, 1, 'instruction'),
      activity(2, 'text', 'Earlier ', true),
      activity(3, 'text', 'reply', true),
    ];
    let finishPrior: () => void;
    const preceding = new Promise<Response>((resolve) => {
      finishPrior = () => resolve(Response.json({ ...managed, timeline: prior }));
    });
    const reads: string[] = [];
    peer((path) => {
      if (path === 'tasks/orch-alpha')
        return Response.json({
          ...managed,
          has_before: true,
          timeline: [activity(9, 'input_sent', 'Next request', false, 3, 'instruction')],
        });
      if (path.startsWith('tasks/orch-alpha?before=')) reads.push(path);
      if (path === 'tasks/orch-alpha?before=9&limit=50')
        return Response.json({ ...managed, has_before: true, timeline: rows });
      if (path === 'tasks/orch-alpha?before=4&limit=50') return preceding;
    });
    browse('/tasks/orch-alpha');
    await screen.findByText('Next request');
    await connect();

    // Act once, even when acceptance became a separate row at first output.
    const scroller = wheelEarlier();
    Object.defineProperties(scroller, {
      clientHeight: { value: 600 },
      scrollHeight: { value: 200 },
    });

    // Assert complete, ordered messages with original attachment and copy payloads.
    const first = await screen.findByText('Original request');
    await waitFor(() => expect(first).toBeVisible());
    const instruction = within(first.closest('article') ?? first);
    expect(instruction.queryByText('Pending')).toBeNull();
    expect(instruction.queryByText('Accepted')).toBeNull();
    expect(instruction.getByRole('img', { name: 'Attachment 1' })).toHaveAttribute(
      'src',
      '/api/v1/web/tasks/orch-alpha/images/preview',
    );
    expect(screen.getAllByText('Original request')).toHaveLength(1);
    const reply = screen.getByText('First part');
    expect(first.compareDocumentPosition(reply) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    fireEvent.contextMenu(instruction.getByText('Original request'), {
      button: 2,
      clientX: 80,
      clientY: 60,
    });
    fireEvent.click(await screen.findByRole('menuitem', { name: /Copy message/ }));
    await waitFor(() => expect(writeText).toHaveBeenCalledWith('Original request'));
    fireEvent.contextMenu(reply, { button: 2, clientX: 80, clientY: 120 });
    fireEvent.click(await screen.findByRole('menuitem', { name: /Copy message/ }));
    await waitFor(() =>
      expect(writeText.mock.calls).toEqual([['Original request'], ['First part']]),
    );
    // The short page still fits the viewport, so Virtuoso reaches the new start.
    await waitFor(() =>
      expect(reads).toEqual([
        'tasks/orch-alpha?before=9&limit=50',
        'tasks/orch-alpha?before=4&limit=50',
      ]),
    );
    expect(screen.queryByText('reply')).toBeNull();
    expect(screen.queryByText('Earlier request')).toBeNull();

    // Act by completing the automatic request for the preceding turn.
    expect(await screen.findByRole('status', { name: 'Loading activity' })).toBeVisible();
    await act(async () => finishPrior());

    // Assert the omitted prefix is still reachable and appears exactly once.
    expect(await screen.findByText('Earlier reply')).toBeVisible();
    expect(screen.queryByText('Earlier activity')).toBeNull();
  });
});
