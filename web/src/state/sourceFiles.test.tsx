import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { act, render, renderHook } from '@testing-library/react';
import { expect, it, vi } from 'vitest';
import type { Activity, TaskSnapshot, TranscriptEntry } from '../api/types';
import { detail } from '../test/fixtures';
import { transcriptHistory } from '../test/transcript';
import { AVAILABILITY_TTL_MS } from './fileAvailabilityStore';
import {
  cachedFileGrant,
  renewFileGrant,
  sessionEntryDetailKey,
  taskActivityDetailKey,
  taskInlineFileSource,
  useRetainedSessionTool,
  useRetainedTaskTool,
  useSessionFiles,
} from './sourceFiles';
import { appendActivity, itemKey, type TaskState, taskState } from './taskHistory';
import { joinTaskPage, retainTaskCut } from './taskWindow';

// A detached child marker remains the display endpoint through reconnect and pagination.
it('repairs missed nested completion without attaching the live tail', () => {
  // Arrange two commands, with a failure arriving beyond the retained window.
  const client = new QueryClient();
  const taskKey = ['task', detail.task.id];
  const first = { id: 'one', name: 'bash', state: 'pending' as const };
  const second = { ...first, id: 'two' };
  const failed = { ...second, state: 'failed' as const };
  const succeeded = { ...first, state: 'succeeded' as const };
  const call = {
    cursor: 2,
    kind: 'tool_call',
    created_at: detail.task.created_at,
    chat: {
      attempt_id: 1,
      item_id: 'invoke',
      tool_id: 'script',
      tool: 'codemode',
      nested_tools: [first, second],
      tool_payload_deferred: true,
    },
  } satisfies Activity;
  const page = {
    ...detail,
    cursor: 4,
    timeline: [call],
    has_after: true,
    count_before: 1,
    count_within: 1,
    count_after: 2,
    history_indices: [1],
  } as TaskSnapshot;
  const completed_at = '2026-01-01T00:01:00Z';
  const marker = {
    ...call,
    cursor: 5,
    completed_at,
    chat: { ...call.chat, item_id: 'update', tool_anchor_cursor: 2, nested_tools: [first, failed] },
  };
  const updated = appendActivity(taskState(page), marker);
  if (!updated) throw new Error('Missing retained window');
  const retained = retainTaskCut(
    updated,
    {
      ...page,
      cursor: 6,
      timeline: [
        { ...marker, cursor: 6, chat: { ...marker.chat, nested_tools: [succeeded, failed] } },
      ],
    },
    2,
    1,
    false,
  );
  const row = retained.history.rows.first();
  const mark = retained.toolRevisions.get(itemKey(call));
  if (!row || !mark?.stale) throw new Error('Missing stale script');
  const version = { revision: mark.revision, grantEpoch: retained.grantEpoch };
  const payload = {
    resolved_cursor: 2,
    completed_at,
    kind: 'tool_result',
    nested_tools: [
      { ...succeeded, command: 'task check', output: 'passed' },
      { ...failed, command: 'task lint', output: 'diagnostic' },
    ],
  };
  client.setQueryData(taskKey, retained);
  client.setQueryData(taskActivityDetailKey(detail.task.id, row, version), payload);

  // Act when the retained detail read recovers the missed completion.
  renderHook(() => useRetainedTaskTool(detail.task.id, row, version, true), {
    wrapper: ({ children }) => (
      <QueryClientProvider client={client}>{children}</QueryClientProvider>
    ),
  });

  // Assert only display state changes, and a prepend cannot restore pending activity.
  const repaired = client.getQueryData<TaskState>(taskKey);
  const current = repaired?.history.rows.first();
  if (!repaired || !current) throw new Error('Missing repaired script');
  expect(current.chat?.nested_tools).toEqual([succeeded, failed]);
  expect(repaired.toolRevisions.get(itemKey(call))?.stale).toBeFalsy();
  expect(repaired.loadedBounds).toEqual(updated.loadedBounds);
  expect(repaired.timeline.toArray()).toEqual([call]);
  expect(client.getQueryData(taskActivityDetailKey(detail.task.id, current, version))).toEqual(
    payload,
  );
  const older = joinTaskPage(
    repaired,
    {
      ...page,
      timeline: [{ cursor: 1, kind: 'turn_started', created_at: call.created_at }, call],
      count_before: 0,
      count_within: 2,
      history_indices: [0, 1],
    },
    true,
    3,
  );
  expect(older.history.rows.last()?.chat?.nested_tools).toEqual([succeeded, failed]);
});

// A session repair uses the server preview, retaining the existing preview only if the server omitted it.
it.each([true, false])('keeps session tool bodies separate (server preview=%s)', (hasPreview) => {
  // Arrange a stale retained slot and a settled detail with distinct subject, arguments and result.
  const client = new QueryClient();
  const sessionId = 'session';
  const sessionKey = ['sessionDetail', sessionId];
  const version = { revision: 1, grantEpoch: 0 };
  const entry: TranscriptEntry = {
    index: 8,
    slot: 2,
    kind: 'tool',
    hidden: false,
    turn_number: 1,
    created_at: detail.task.created_at,
    status: 'info',
    tool_preview: 'Original compact preview',
    tool_state: 'succeeded',
    nested_tools: [{ id: 'one', name: 'bash', state: 'pending' as const }],
  };
  const state = {
    history: transcriptHistory([entry]),
    toolRevisions: { '8:2': { revision: 1, stale: true } },
  };
  client.setQueryData(sessionKey, state);
  const payload = {
    tool_state: 'succeeded' as const,
    nested_tools: [
      {
        id: 'one',
        name: 'bash',
        state: 'failed' as const,
        command: 'task lint',
        output: 'diagnostic',
      },
    ],
    subject: 'Command '.repeat(200),
    detail: 'Details from the read',
    tool_args: [{ key: 'cmd', value: 'command' }],
    result: 'Long output '.repeat(200),
    tool_preview: hasPreview ? 'Server compact preview' : undefined,
  };
  client.setQueryData(sessionEntryDetailKey(sessionId, entry, version), payload);

  // Act when the retained slot's read becomes ready while its disclosure is closed.
  renderHook(() => useRetainedSessionTool(detail.task.id, sessionId, entry, version, true), {
    wrapper: ({ children }) => (
      <QueryClientProvider client={client}>{children}</QueryClientProvider>
    ),
  });

  // Assert the row contains only compact data and the settled slot's detail still has the full body.
  expect(client.getQueryData<typeof state>(sessionKey)?.history[0]?.entry).toMatchObject({
    tool_state: payload.tool_state,

    tool_preview: payload.tool_preview ?? entry.tool_preview,
    subject: undefined,
    detail: undefined,
    result: undefined,
    text: undefined,
    tool_args: undefined,
    tool_payload_deferred: true,
  });
  expect(client.getQueryData<typeof state>(sessionKey)?.history[0]?.entry?.nested_tools).toEqual([
    { id: 'one', name: 'bash', state: 'failed' },
  ]);
  const settled = { ...entry, tool_state: payload.tool_state, nested_tools: payload.nested_tools };
  expect(sessionEntryDetailKey(sessionId, settled, version)).not.toEqual(
    sessionEntryDetailKey(sessionId, entry, version),
  );
  expect(client.getQueryData(sessionEntryDetailKey(sessionId, settled, version))).toEqual(payload);
});

// Both wire projections resolve and renew only the requested spelling in the exact detail cache.
it.each(['task', 'session'] as const)(
  'renews %s detail grants even on a cold viewer open',
  async (kind) => {
    // Arrange two revisions and two argument targets.
    const client = new QueryClient();
    const version = { revision: 1, grantEpoch: 5 };
    const entry: TranscriptEntry = {
      index: 8,
      slot: 2,
      kind: 'tool',
      hidden: false,
      turn_number: 1,
      created_at: '2026-01-01T00:00:00Z',
      status: 'success',
    };
    const activity = {
      cursor: 9,
      kind: 'tool_result',
      created_at: entry.created_at,
      chat: { attempt_id: 1, item_id: 'tool', tool_id: 'tool' },
    };
    const argKey = ' raw\r\n key ';
    const raw = ' path ';
    const link = (token: string, raw_target = raw) => ({ token, raw_target });
    const payload = (token: string, other: string, value = 'original') =>
      kind === 'task'
        ? {
            tool_args: { [argKey]: value },
            tool_arg_links: { [argKey]: [link(token), link(other, 'other')] },
          }
        : {
            tool_args: [{ key: argKey, value, file_links: [link(token), link(other, 'other')] }],
          };
    const key = (revision: number) =>
      kind === 'task'
        ? taskActivityDetailKey('task', activity, { ...version, revision })
        : sessionEntryDetailKey('session', entry, { ...version, revision });
    const origin =
      kind === 'task'
        ? {
            id: 'task',
            source: {
              kind,
              cursor: 9,
              item: 'tool:1:tool',
              argKey,
              detailKey: taskActivityDetailKey('task', activity, version),
            },
          }
        : {
            id: 'session',
            source: {
              kind,
              cursor: 8,
              slot: 2,
              argKey,
              detailKey: sessionEntryDetailKey('session', entry, version),
            },
          };
    client.setQueryData(key(0), payload('old-revision', 'unrelated'));
    const fetch = vi
      .spyOn(globalThis, 'fetch')
      .mockImplementation(async () =>
        Response.json(payload('renewed', 'do-not-patch', 'not a replacement body')),
      );
    const signal = new AbortController().signal;
    try {
      // Act by renewing from URL coordinates alone, without a cached payload version.
      const coldOrigin = { ...origin, source: { ...origin.source, detailKey: undefined } };
      expect(await renewFileGrant(client, coldOrigin, raw, signal)).toEqual(link('renewed'));

      // Assert a cold open uses the detail route, returns its grant, and doesn't plant stale detail.
      expect(fetch.mock.calls[0]?.[0]).toBe(
        kind === 'task'
          ? '/api/v1/web/tasks/task/activity/9'
          : '/api/v1/sessions/session/entries/8?slot=2',
      );
      expect(client.getQueryData(key(1))).toBeUndefined();

      // Act with a current payload already in cache.
      client.setQueryData(key(1), payload('expired', 'keep'));
      expect(cachedFileGrant(client, origin, raw)).toEqual(link('expired'));
      await renewFileGrant(client, origin, raw, signal);

      // Assert only the selected grant in the exact revision changed.
      expect(cachedFileGrant(client, origin, raw)).toEqual(link('renewed'));
      expect(cachedFileGrant(client, origin, 'other')).toEqual(link('keep', 'other'));
      expect(cachedFileGrant(client, origin, raw.trim())).toBeUndefined();
      expect(client.getQueryData(key(0))).toEqual(payload('old-revision', 'unrelated'));
      expect(client.getQueryData(key(1))).toMatchObject({
        tool_args: kind === 'task' ? { [argKey]: 'original' } : [{ value: 'original' }],
      });
    } finally {
      fetch.mockRestore();
    }
  },
);

// Outgoing prompts and live prose renew the same way, without matching tool identities.
it.each(['answer', 'prompt'] as const)(
  'renews %s links at the canonical position',
  async (kind) => {
    // Arrange a canonical prompt placement or a prose item whose display cursor advanced.
    const link = { token: 'prose-grant', raw_target: 'notes.md' };
    const fact: Activity = {
      cursor: 4,
      kind: kind === 'prompt' ? 'ordinary_posted' : 'text',
      created_at: '2026-01-01T00:00:00Z',
      ...(kind === 'prompt'
        ? {
            outgoing: {
              origin: 'ordinary',
              attempt_id: 1,
              item_id: 'answer',
              operation_id: 'answer',
              text: 'Read notes.md',
              images: [],
              file_links: [link],
            },
          }
        : { chat: { attempt_id: 1, item_id: 'answer', file_links: [link] } }),
    };
    const source = taskInlineFileSource({
      ...fact,
      cursor: kind === 'prompt' ? 4 : 12,
      firstDisplayCursor: fact.cursor,
    });
    const other = {
      ...fact,
      outgoing: undefined,
      kind: 'tool_call',
      chat: {
        attempt_id: 1,
        item_id: 'answer',
        tool_id: 'answer',
        file_links: [{ ...link, token: 'wrong-scope' }],
      },
    };
    const fetch = vi
      .spyOn(globalThis, 'fetch')
      .mockResolvedValue(Response.json({ timeline: [other, fact] }));
    try {
      // Act by opening from the retained canonical source coordinate.
      const grant = await renewFileGrant(
        new QueryClient(),
        { id: 'task', source },
        link.raw_target,
        new AbortController().signal,
      );

      // Assert a bounded prose page satisfies the read at the first fact.
      expect(fetch.mock.calls.map(([url]) => url)).toEqual([
        '/api/v1/web/tasks/task?before=5&limit=5',
      ]);
      expect(grant).toEqual(link);
    } finally {
      fetch.mockRestore();
    }
  },
);

// A mounted session tool uses the same automatic renewal path as the transcript body.
function Tool({ args }: { args: NonNullable<TranscriptEntry['tool_args']> }) {
  useSessionFiles('session', {
    index: 4,
    kind: 'tool',
    hidden: false,
    turn_number: 1,
    created_at: '2026-01-01T00:00:00Z',
    status: 'success',
    tool_args: args,
  });
  return null;
}

// A replacement that was positively checked can renew after a later independent expiry.
it('renews a previously available replacement on stale revisit', async () => {
  // Arrange a source which progresses from A to B to C and a probe whose results can change.
  vi.useFakeTimers();
  const arg = (token: string) => ({
    key: 'file',
    value: 'file.md',
    file_links: [{ raw_target: 'file.md', token }],
  });
  const observed = new Set(['b']);
  const renewals: string[] = [];
  vi.stubGlobal(
    'fetch',
    vi.fn(async (url: string) => {
      if (url.includes('/file-availability?')) {
        const tokens = new URL(url, location.href).searchParams.getAll('token');
        return Response.json({
          available: tokens.filter((token) => observed.has(token)),
          expired: tokens.filter((token) => !observed.has(token)),
        });
      }
      const token = renewals.length ? 'c' : 'b';
      renewals.push(token);
      return Response.json({
        tool_args: [arg(token)],
      });
    }),
  );
  const client = new QueryClient();
  const view = (token: string) => (
    <QueryClientProvider client={client}>
      <Tool args={[arg(token)]} />
    </QueryClientProvider>
  );
  const rendered = render(view('a'));
  const frame = () => act(() => vi.advanceTimersByTimeAsync(16));
  try {
    // Act by renewing A and positively checking replacement B.
    await frame();
    rendered.rerender(view('b'));
    await frame();
    expect(renewals).toEqual(['b']);

    // Act by revisiting B after its availability expires without unmounting the source.
    observed.delete('b');
    await act(() => vi.advanceTimersByTimeAsync(AVAILABILITY_TTL_MS));
    rendered.rerender(view('b'));
    await frame();

    // Assert a second renewal is now allowed for the same argument.
    expect(renewals).toEqual(['b', 'c']);
  } finally {
    rendered.unmount();
    vi.clearAllTimers();
    vi.useRealTimers();
    vi.unstubAllGlobals();
  }
});

// Distinct expired arguments can renew independently without retrying already attempted grants.
it('renews a second expired argument in the same row and epoch', async () => {
  // Arrange a missing file and two independently expiring arguments on the same row.
  vi.useFakeTimers();
  const arg = (key: string, token: string) => ({
    key,
    value: `${key}.md`,
    file_links: [{ raw_target: `${key}.md`, token }],
  });
  const first = arg('first', 'expired-first');
  const second = arg('second', 'expired-second');
  const missing = arg('missing', 'missing');
  const replacement = arg('second', 'expired-replacement');
  const renewals: string[] = [];
  const fetcher = vi.fn(async (url: string) => {
    if (url.includes('/file-availability?')) {
      const tokens = new URL(url, location.href).searchParams.getAll('token');
      return Response.json({
        available: [],
        expired: tokens.filter((token) => token !== 'missing'),
      });
    }
    renewals.push(url);
    return Response.json({
      tool_args: [replacement],
    });
  });
  vi.stubGlobal('fetch', fetcher);
  const client = new QueryClient();
  const frame = () => act(() => vi.advanceTimersByTimeAsync(16));
  const view = (args: NonNullable<TranscriptEntry['tool_args']>) => (
    <QueryClientProvider client={client}>
      <Tool args={args} />
    </QueryClientProvider>
  );
  const rendered = render(view([missing]));
  try {
    await frame();
    expect(renewals).toHaveLength(0);
    rendered.rerender(view([first, missing]));
    await frame();
    expect(renewals).toHaveLength(1);

    // Act by adding a second expired grant and another occurrence of the first token.
    rendered.rerender(
      view([{ ...first, file_links: [...first.file_links, ...first.file_links] }, second, missing]),
    );

    // Assert a second targeted renewal occurs without remounting the source.
    await frame();
    expect(renewals).toHaveLength(2);

    // Act by presenting the replacement grant, which is itself expired when checked.
    rendered.rerender(view([first, replacement, missing]));
    await frame();

    // Assert renewed replacements cannot start an automatic renewal chain.
    expect(renewals).toHaveLength(2);
  } finally {
    // Dispose subscriptions before switching their pending frame callbacks back to real timers.
    rendered.unmount();
    vi.clearAllTimers();
    vi.useRealTimers();
    vi.unstubAllGlobals();
  }
});
