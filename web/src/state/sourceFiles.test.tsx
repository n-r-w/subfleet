import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { act, render } from '@testing-library/react';
import { expect, it, vi } from 'vitest';
import type { TranscriptEntry } from '../api/types';
import { AVAILABILITY_TTL_MS } from './fileAvailabilityStore';
import { useSessionFiles } from './sourceFiles';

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
        history: [{ cursor: 4, slot: 0, entry: { tool_args: [arg(token)] } }],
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
      history: [{ cursor: 4, slot: 0, entry: { tool_args: [replacement] } }],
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
