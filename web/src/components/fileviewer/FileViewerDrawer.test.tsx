import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { MemoryRouter } from 'react-router';
import { expect, it, vi } from 'vitest';
import type { TranscriptEntry, WebSessionDetail } from '../../api/types';
import { createSessionDetailCache } from '../../state/sessionCache';
import { useReview } from '../../state/useReview';
import { transcriptHistory } from '../../test/transcript';
import { FileViewerDrawer } from './FileViewerDrawer';

const moduleLoads = vi.hoisted(() => ({ count: 0, fail: true }));
vi.mock('./FileViewer', () => {
  moduleLoads.count++;
  return {
    FileViewer: ({ token }: { token: string }) => {
      if (moduleLoads.fail) throw new Error('viewer unavailable');
      return <output aria-label="Resolved grant">{token}</output>;
    },
  };
});

// Supplies a real review location and a workbench control for opening its file drawer.
function Harness() {
  const review = useReview('t1', 's1');
  return (
    <>
      <button
        type="button"
        onClick={() =>
          review.openFile({
            token: 'grant',
            sourceRef: { kind: 'session', cursor: 1, slot: 0, rawTarget: 'x' },
          })
        }
      >
        Open file
      </button>
      <FileViewerDrawer review={review} sessionId="s1" />
    </>
  );
}

// The drawer has no viewer code until opened, and can be closed after a viewer failure.
it('defers viewer code and keeps Close available on failure', async () => {
  // Arrange a resolved file link on a transcript and a viewer module that cannot render.
  const session = createSessionDetailCache({
    cursor: 1,
    has_before: false,
    has_after: false,
    session: { id: 's1', status: 'running' } as WebSessionDetail,
    last_event_seq: 1,
    project_key: 'p',
    subagent_roles: {},
    history: transcriptHistory<TranscriptEntry>([
      {
        index: 1,
        kind: 'answer',
        text: '[x](x)',
        created_at: 'now',
        hidden: false,
        turn_number: 1,
        status: 'info',
        file_links: [{ raw_target: 'x', token: 'grant' }],
      },
    ]),
  });
  const client = new QueryClient();
  client.setQueryData(['sessionDetail', 's1'], session);
  render(
    <QueryClientProvider client={client}>
      <MemoryRouter initialEntries={['/tasks/t1/sessions/s1']}>
        <Harness />
      </MemoryRouter>
    </QueryClientProvider>,
  );
  expect(moduleLoads.count).toBe(0);

  // Act by opening the file and waiting for the viewer to fail.
  fireEvent.click(screen.getByRole('button', { name: 'Open file' }));
  expect(await screen.findByRole('alert')).toBeVisible();
  expect(moduleLoads.count).toBe(1);
  const back = screen.getByRole('button', { name: 'Back' });
  const close = screen.getByRole('button', { name: 'Close' });
  expect(back).toAppearBefore(close);
  expect(back).toHaveAttribute('title', 'Back');
  expect(close).toHaveAttribute('title', 'Close');

  // Act by closing the unavailable viewer; assert the underlying view is reachable.
  fireEvent.click(screen.getByRole('button', { name: 'Close' }));
  expect(await screen.findByRole('button', { name: 'Open file' })).toBeVisible();
  expect(screen.queryByRole('alert')).not.toBeInTheDocument();
});

// Restore the drawer independently of any stream query.
function ColdDrawer({ session }: { session: boolean }) {
  const review = useReview('t1', session ? 's1' : undefined);
  return <FileViewerDrawer review={review} taskId="t1" sessionId={session ? 's1' : undefined} />;
}

// Cold nested query failures keep both ways out during loading and after failure.
it('keeps Back and Close in the nested query fallback', async () => {
  // Arrange an unresolved grant query on a cold nested file URL.
  let settle!: (response: Response) => void;
  vi.stubGlobal(
    'fetch',
    vi.fn(
      () =>
        new Promise<Response>((resolve) => {
          settle = resolve;
        }),
    ),
  );
  const client = new QueryClient();
  render(
    <QueryClientProvider client={client}>
      <MemoryRouter
        initialEntries={['/tasks/t1/sessions/s1?source=9&file=parent.md&file=child.md']}
      >
        <ColdDrawer session />
      </MemoryRouter>
    </QueryClientProvider>,
  );

  // Assert both actions are available while the grant query is pending.
  const back = await screen.findByRole('button', { name: 'Back' });
  const close = screen.getByRole('button', { name: 'Close' });
  expect(back).toAppearBefore(close);
  expect(screen.queryByRole('alert')).toBeNull();

  // Act: complete the lookup with no grant, then close the entire drawer.
  settle(Response.json({ history: [] }));
  expect(await screen.findByRole('alert')).toBeVisible();
  expect(screen.getByRole('button', { name: 'Back' })).toBe(back);
  expect(screen.getByRole('button', { name: 'Close' })).toBe(close);
  fireEvent.click(close);
  await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument());
  vi.unstubAllGlobals();
});

// A cold URL selects the exact recorded origin and argument, even without any loaded stream rows.
it.each(['session', 'task'] as const)(
  'restores a cold %s tool link from a five-item page',
  async (kind) => {
    // Arrange multiple grants with the same spelling at neighboring identities.
    const session = kind === 'session';
    const file = (token: string) => [{ raw_target: 'x', token }];
    const history = [0, 1].map((slot) => ({
      cursor: 9,
      slot,
      entry: {
        tool_args: [
          { key: 'other', file_links: file('other argument') },
          { key: 'path', file_links: file(slot === 1 ? 'exact' : 'wrong slot') },
        ],
      },
    }));
    const timeline = ['other', 'item'].map((item) => ({
      cursor: 9,
      kind: 'tool_call',
      chat: {
        attempt_id: 1,
        item_id: item,
        tool_arg_links: {
          other: file('other argument'),
          path: file(item === 'item' ? 'exact' : 'wrong row'),
        },
      },
    }));
    const fetch = vi.fn(async (url: string) =>
      Response.json(url.startsWith('/api/v1/sessions/') ? { history } : { timeline }),
    );
    vi.stubGlobal('fetch', fetch);
    moduleLoads.fail = false;
    try {
      const path = session
        ? '/tasks/t1/sessions/s1?source=9&slot=1'
        : '/tasks/t1?source=9&item=1%3Aitem';

      // Act by restoring the location before loading the task or session cache.
      render(
        <QueryClientProvider client={new QueryClient()}>
          <MemoryRouter initialEntries={[`${path}&arg=path&file=x`]}>
            <ColdDrawer session={session} />
          </MemoryRouter>
        </QueryClientProvider>,
      );

      // Assert a single bounded request resolved the specific argument on the specific row.
      expect(await screen.findByLabelText('Resolved grant')).toHaveTextContent('exact');
      expect(fetch.mock.calls.map(([url]) => url)).toEqual([
        session
          ? '/api/v1/sessions/s1?before=10&limit=5'
          : '/api/v1/web/tasks/t1?before=10&limit=5',
      ]);
    } finally {
      moduleLoads.fail = true;
      vi.unstubAllGlobals();
    }
  },
);
