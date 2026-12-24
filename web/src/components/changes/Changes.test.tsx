import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { renderHook, waitFor } from '@testing-library/react';
import type { PropsWithChildren } from 'react';
import { expect, it, vi } from 'vitest';
import { fetchChanges, fetchOutcomes } from '../../api/client';
import type { TaskState } from '../../state/taskHistory';
import { useOutcomes } from '../../state/useOutcomes';
import { useCheckout } from './Changes';

vi.mock('../../api/client', () => ({ fetchChanges: vi.fn(), fetchOutcomes: vi.fn() }));

// A fresh subtree outcome refreshes Changes while the task timeline stays detached.
it('refreshes checkout from the outcome cursor, independently of the timeline', async () => {
  // Arrange a historical task window and a later subtree outcome.
  const client = new QueryClient();
  const snapshot = {
    task: { id: 'detached' },
    sessions: [],
    snapshotCursor: 120,
    transportCursor: 120,
    has_after: true,
    history: { settlement: 3 },
  } as unknown as TaskState;
  vi.mocked(fetchOutcomes).mockResolvedValue({ outcomes: [{ id: 'detached', cursor: 120 }] });
  const remember = vi.fn();
  vi.mocked(fetchChanges).mockImplementation(async () => {
    throw new Error('test checkout');
  });
  const wrapper = ({ children }: PropsWithChildren) => (
    <QueryClientProvider client={client}>{children}</QueryClientProvider>
  );
  const { result } = renderHook(
    () => {
      const outcomes = useOutcomes(snapshot);
      useCheckout(snapshot, undefined, true, remember, outcomes.outcomeCursor);
      return outcomes.outcomeCursor;
    },
    { wrapper },
  );
  await waitFor(() => expect(result.current).toBe(120));

  // Act: publish a later outcome without changing the historical window.
  vi.mocked(fetchOutcomes).mockResolvedValue({ outcomes: [{ id: 'detached', cursor: 124 }] });
  vi.mocked(fetchChanges).mockClear();
  await client.invalidateQueries({ queryKey: ['outcomes'] });

  // Assert the checkout reads again without a corresponding timeline change.
  await waitFor(() => expect(fetchChanges).toHaveBeenCalledTimes(1));
});
