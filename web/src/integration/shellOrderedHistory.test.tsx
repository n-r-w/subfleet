import { act, fireEvent, screen, waitFor, within } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import { original, registerMonitorShellHooks, snapshot, taskStream } from '../test/monitorShell';
import { browse, detail, PRIOR_DAY_ISO, page, StubEventSource } from '../test/shell';
import { transcriptHistory } from '../test/transcript';

describe('MonitorShell cached data preservation and timestamps', () => {
  registerMonitorShellHooks();

  it.each(['/sessions/sf-cached-1', '/tasks/orch-alpha/sessions/sf-cached-1'])(
    'reads ordered history, nested waits and live faults at unchanged event seq via %s',
    checkOrderedHistory,
  );

  // Exercise endpoint supersession through each renderer and its actual paging owner.
  it.each([
    ['/tasks/orch-alpha', 'pending Home'],
    ['/sessions/sf-cached-1', 'pending Home'],
    ['/tasks/orch-alpha', 'failed seek'],
    ['/sessions/sf-cached-1', 'failed seek'],
  ] as const)('returns to the attached tail on %s after %s', async (path, prior) => {
    // Arrange an attached cut and a held head request or failed seek.
    const session = path.startsWith('/sessions');
    const cut = (text: string, head = false) => {
      const cursor = head ? 1 : text === 'Live tail' ? 8 : 9;
      const range = {
        cursor: 9,
        has_before: !head,
        has_after: head,
        count_before: head ? 0 : 99,
        count_within: 1,
        count_after: head ? 100 : 0,
        history_indices: [head ? 0 : 99],
      };
      return session
        ? {
            ...snapshot,
            ...range,
            history: transcriptHistory([{ ...original, index: cursor, text }]),
          }
        : {
            ...detail,
            ...range,
            timeline: [
              {
                cursor,
                created_at: PRIOR_DAY_ISO,
                kind: 'text',
                chat: { attempt_id: 1, item_id: String(cursor), text },
              },
            ],
          };
    };
    let releaseHead!: (response: Response) => void;
    const head = new Promise<Response>((resolve) => {
      releaseHead = resolve;
    });
    const headRead = vi.fn(() => head);
    const rejected = vi.fn(() => Response.json({ message: 'Seek failed' }, { status: 500 }));
    globalThis.fetch = vi.fn(async (input) => {
      const url = new URL(String(input), location.origin);
      if (url.pathname.endsWith('/outcomes'))
        return Response.json({ outcomes_cut: 'boot:1', outcomes: [] });
      if (session && url.pathname.endsWith('/orch-alpha')) return Response.json(detail);
      if (!url.pathname.endsWith(session ? '/sf-cached-1' : '/orch-alpha'))
        return Response.json(page);
      if (url.searchParams.get('after') === '0') return headRead();
      if (url.searchParams.has('seek')) return rejected();
      return Response.json(
        cut(url.searchParams.get('limit') === '50' ? 'Updated live tail' : 'Live tail'),
      );
    });
    browse(path);
    const bar = await screen.findByRole('scrollbar');
    await screen.findByText('Live tail');
    const stream = await taskStream();
    act(() => stream?.emitOpen());
    if (prior === 'pending Home') {
      fireEvent.keyDown(bar, { key: 'Home' });
      await waitFor(() => expect(headRead).toHaveBeenCalledOnce());
    } else {
      vi.spyOn(bar, 'getBoundingClientRect').mockReturnValue(DOMRect.fromRect({ height: 200 }));
      fireEvent.pointerDown(bar, { pointerId: 1, button: 0, clientY: 100 });
      const retry = await screen.findByRole('button', { name: 'Retry' });
      expect(screen.getByText('Live tail')).toBeInTheDocument();
      fireEvent.click(retry);
      await waitFor(() => expect(rejected).toHaveBeenCalledTimes(2));
      await screen.findByRole('button', { name: 'Retry' });
    }

    // Act by choosing the live end before releasing any older response.
    fireEvent.keyDown(bar, { key: 'End' });
    await screen.findByText('Updated live tail');
    await act(async () => {
      releaseHead(Response.json(cut('Obsolete head', true)));
    });

    // Assert that neither the obsolete window nor paging error wins over the tail.
    expect(screen.getByText('Updated live tail')).toBeInTheDocument();
    expect(screen.queryByText('Obsolete head')).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Retry' })).not.toBeInTheDocument();
  });

  // Exercise the same ordered history contract through both session routes.
  async function checkOrderedHistory(path: string) {
    // Arrange a wait whose invocation is older than the loaded task page.
    localStorage.clear();
    let fault: string | undefined;
    let stale = false;
    let cursor = 9;
    let reads = 0;
    const selectedSession = (message = fault) => ({
      ...snapshot.session,
      transcript_cursor: stale ? 13 : cursor >= 14 ? 14 : cursor >= 12 ? cursor : 9,
      waiting: cursor < 12,
      has_write_fault: !!message,
      write_fault: message ? { code: 'storage', message, uncertain: false } : undefined,
      last_activity_at: cursor >= 14 ? '2026-12-10T14:22:30Z' : undefined,
    });
    const action = {
      id: 'w',
      caller_session_id: 'sf-cached-1',
      tool: 'subagent_wait',
      invoked: 8,
      invoked_at: PRIOR_DAY_ISO,
      targets: [{ local_id: 'a', session_id: 'child' }],
    };
    globalThis.fetch = vi.fn(async (input) => {
      const url = String(input);
      if (url.endsWith('/outcomes')) return Response.json({ outcomes_cut: 'boot:1', outcomes: [] });
      if (new URL(url, location.origin).pathname.endsWith('/sf-cached-1')) {
        reads++;
        return Response.json({
          ...snapshot,
          cursor,
          session: selectedSession(),
          history: [
            ...transcriptHistory([{ ...original, index: 2, text: 'First answer' }]),
            {
              cursor: 3,
              prompt_number: 1,
              kind: 'turn_finished',
              outcome: 'completed',
              created_at: PRIOR_DAY_ISO,
            },
            ...transcriptHistory([
              { ...original, index: 6, turn_number: 2, kind: 'prompt', text: 'Second request' },
            ]),
            {
              cursor: 8,
              slot: 0,
              action: cursor < 12 ? action : { ...action, returned: 12, timed_out: true },
            },
            {
              ...transcriptHistory([
                {
                  ...original,
                  index: 9,
                  turn_number: 2,
                  text:
                    cursor >= 18
                      ? 'Reset answer'
                      : cursor >= 17
                        ? 'Recovered answer'
                        : 'Second answer',
                },
              ])[0],
              outcome: 'stopped',
              stopped_by: 'parent',
              created_at: PRIOR_DAY_ISO,
            },
          ],
        });
      }
      if (url.endsWith('/orch-alpha'))
        return Response.json({
          ...detail,
          cursor,
          task: { ...detail.task, title: cursor === 15 ? 'Updated name' : detail.task.title },
          sessions: [selectedSession(stale ? 'Already resolved' : fault)],
        });
      return Response.json(page);
    });
    // Act by entering the session directly or through its task.
    browse(path);
    const history = await screen.findByTestId('transcript-scroll-container');
    // Assert the same interleaving and subscription on both routes, omitting standalone completed rows.
    await waitFor(() =>
      expect(history).toHaveTextContent(/First answer.*Second request.*Subagent.*Second answer/),
    );
    expect(within(history).queryByText('completed')).toBeNull();
    expect(await within(history).findByRole('img', { name: 'Wait: running' })).toHaveAttribute(
      'data-call-state',
      'pending',
    );
    const answerPanel = within(history).getByText('Second answer').closest('.sf-entry-panel');
    expect(within(answerPanel as HTMLElement).getByText('Stopped')).toBeVisible();
    expect(history).not.toHaveTextContent(/\bstopped\s+by\b/i);
    const stream = await taskStream();
    expect(Object.fromEntries(new URL(stream?.url ?? '/', location.origin).searchParams)).toEqual({
      task: 'orch-alpha',
      after_seq: '9',
      task_digest: 'boot:task',
      fleet_cut: 'boot:1:1',
      outcomes_cut: 'boot:1',
      monitor: 'true',
    });
    expect(StubEventSource.instances.some(({ url }) => url.includes('session='))).toBe(false);
    // A sibling settlement and a root reply advance the task, not this transcript.
    cursor = 11;
    act(() => {
      stream?.emitEvent('task_activity', {
        cursor: 10,
        session_id: 'other',
        kind: 'turn_finished',
        created_at: PRIOR_DAY_ISO,
      });
      stream?.emitEvent('task_activity', {
        cursor: 11,
        kind: 'text',
        created_at: PRIOR_DAY_ISO,
        chat: { attempt_id: 1, item_id: 'reply', text: 'Root progress', delta: true },
      });
    });
    await screen.findByText('Root progress');
    expect(reads).toBe(1);

    // Act by receiving the nested wait's timed-out return.
    cursor = 12;
    act(() =>
      stream?.emitEvent('task_activity', {
        cursor,
        action: { ...action, returned: cursor, timed_out: true },
      }),
    );
    // Assert the wait header updates without disturbing the ordered history.
    expect(
      await within(history).findByRole('button', { name: /Subagent.*Timed out/ }),
    ).toBeVisible();
    expect(history).toHaveTextContent(/First answer.*Second request/);
    expect(reads).toBe(2);

    cursor = 13;
    act(() =>
      stream?.emitEvent('task_activity', {
        cursor,
        kind: 'turn_finished',
        session_id: 'sf-cached-1',
        created_at: PRIOR_DAY_ISO,
      }),
    );
    await waitFor(() => expect(reads).toBe(3));

    // Native output may change the session summary without a task timeline row.
    cursor = 14;
    act(() => stream?.emitEvent('task_changed', {}));
    await waitFor(() => expect(reads).toBe(4));

    // A snapshot can overtake a nested result whose invocation is outside the page.
    cursor = 15;
    act(() => stream?.emitEvent('task_changed', {}));
    await screen.findByText('Updated name');
    expect(reads).toBe(4);
    act(() =>
      stream?.emitEvent('task_activity', {
        cursor,
        action: { ...action, id: 'older', invoked: 3, returned: cursor },
      }),
    );
    expect(reads).toBe(4);

    // Act on fault changes independent of either history cursor.
    const pane = within(screen.getByRole('region', { name: 'Session detail' }));
    fault = 'Write failed';
    act(() => stream?.emitEvent('task_changed', {}));
    fireEvent.click(await pane.findByText('Technical details'));
    expect(await pane.findByText(fault)).toBeVisible();
    fault = 'Storage full';
    act(() => stream?.emitEvent('task_changed', {}));
    expect(await pane.findByText(fault)).toBeVisible();
    fault = undefined;
    act(() => stream?.emitEvent('task_changed', {}));
    // Assert recovery clears the original diagnostic without a new event.
    await waitFor(() => expect(pane.queryByText('Storage full')).toBeNull());
    expect(reads).toBe(4);

    // Act on an older transcript summary reporting a fault already cleared.
    stale = true;
    act(() => stream?.emitEvent('task_changed', {}));
    expect(reads).toBe(4);
    act(() =>
      stream?.emitEvent('task_activity', {
        cursor: 16,
        kind: 'text',
        created_at: PRIOR_DAY_ISO,
        chat: { attempt_id: 1, item_id: 'reply', text: 'Root finished' },
      }),
    );
    // Assert the stale summary neither wins nor triggers a refetch loop.
    await screen.findByText('Root finished');
    expect(pane.queryByText('Already resolved')).toBeNull();
    expect(reads).toBe(4);

    // Act by missing a change while disconnected, then resetting the stream.
    stale = false;
    cursor = 17;
    act(() => {
      stream?.emitError();
      stream?.emitOpen({ synced: false });
      stream?.emitEvent('stream_synced', { boot_id: 'boot', task_synced: true });
    });
    // Assert both reads retain ordered history without duplicating the wait.
    expect(await within(history).findByText('Recovered answer')).toBeVisible();
    cursor = 18;
    act(() => stream?.emitEvent('task_reset', {}));
    await waitFor(() => expect(StubEventSource.instances.at(-1)?.url).toContain('after_seq=18'));
    expect(await within(history).findByText('Reset answer')).toBeVisible();
    expect(within(history).getByRole('button', { name: /Subagent.*Timed out/ })).toBeVisible();
  }
});
