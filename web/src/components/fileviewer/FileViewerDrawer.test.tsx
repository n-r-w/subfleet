import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { fireEvent, render, screen } from '@testing-library/react';
import { MemoryRouter } from 'react-router';
import { expect, it, vi } from 'vitest';
import type { SessionDetailCache, TranscriptEntry, WebSessionDetail } from '../../api/types';
import { createSessionDetailCache } from '../../state/sessionCache';
import { useReview } from '../../state/useReview';
import { transcriptHistory } from '../../test/transcript';
import { FileViewerDrawer } from './FileViewerDrawer';

const moduleLoads = vi.hoisted(() => ({ count: 0 }));
vi.mock('./FileViewer', () => {
  moduleLoads.count++;
  return {
    FileViewer: () => {
      throw new Error('viewer unavailable');
    },
  };
});

// Supplies a real review location and a workbench control for opening its file drawer.
function Harness({ session }: { session: SessionDetailCache }) {
  const review = useReview('t1', 's1');
  return (
    <>
      <button
        type="button"
        onClick={() =>
          review.openFile({ token: 'grant', sourceRef: { entryIndex: 1, rawTarget: 'x' } })
        }
      >
        Open file
      </button>
      <FileViewerDrawer
        review={review}
        session={session}
        sessionId="s1"
        refetch={async () => ({ isError: false, data: session })}
      />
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
  render(
    <QueryClientProvider client={client}>
      <MemoryRouter initialEntries={['/tasks/t1/sessions/s1']}>
        <Harness session={session} />
      </MemoryRouter>
    </QueryClientProvider>,
  );
  expect(moduleLoads.count).toBe(0);

  // Act by opening the file and waiting for the viewer to fail.
  fireEvent.click(screen.getByRole('button', { name: 'Open file' }));
  expect(await screen.findByRole('alert')).toBeVisible();
  expect(moduleLoads.count).toBe(1);
  expect(screen.queryByRole('button', { name: 'Back' })).not.toBeInTheDocument();

  // Act by closing the unavailable viewer; assert the underlying view is reachable.
  fireEvent.click(screen.getByRole('button', { name: 'Close' }));
  expect(await screen.findByRole('button', { name: 'Open file' })).toBeVisible();
  expect(screen.queryByRole('alert')).not.toBeInTheDocument();
});
