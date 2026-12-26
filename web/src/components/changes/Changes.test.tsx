import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { renderHook, waitFor } from '@testing-library/react';
import type { PropsWithChildren } from 'react';
import { expect, it, vi } from 'vitest';
import { fetchChanges, fetchOutcomes } from '../../api/client';
import type { TaskState } from '../../state/taskHistory';
import { useOutcomes } from '../../state/useOutcomes';
import { useCheckout } from './Changes';

vi.mock('../../api/client', () => ({ fetchChanges: vi.fn(), fetchOutcomes: vi.fn() }));

// Only a settlement refreshes Changes, even if a reply becomes unread in a detached timeline.
it('refreshes checkout on settlement but not on the first reply', async () => {
  // Arrange a historical task window with no prior outcome.
  const client = new QueryClient();
  const snapshot = {
    task: { id: 'detached' },
    sessions: [],
    snapshotCursor: 120,
    transportCursor: 120,
    has_after: true,
    history: { settlement: 3 },
  } as unknown as TaskState;
  vi.mocked(fetchOutcomes).mockResolvedValue({ outcomes: [] });
  vi.mocked(fetchChanges).mockClear();
  vi.mocked(fetchChanges).mockImplementation(async () => {
    throw new Error('test checkout');
  });
  const wrapper = ({ children }: PropsWithChildren) => (
    <QueryClientProvider client={client}>{children}</QueryClientProvider>
  );
  const { result } = renderHook(
    () => {
      const outcomes = useOutcomes(snapshot);
      useCheckout(snapshot, undefined, true, outcomes.outcomeCursor);
      return outcomes.unseen;
    },
    { wrapper },
  );
  await waitFor(() => expect(fetchChanges).toHaveBeenCalledTimes(1));

  // Act: publish the first reply without changing the historical window.
  vi.mocked(fetchOutcomes).mockResolvedValue({
    outcomes: [{ id: 'detached', cursor: 0, attention_cursor: 123 }],
  });
  await client.invalidateQueries({ queryKey: ['outcomes'] });

  // Assert the reply is unread without triggering a checkout read.
  await waitFor(() => expect(result.current.get('detached')).toBe('Updated'));
  expect(fetchChanges).toHaveBeenCalledTimes(1);

  // Act: a delegated agent settles without adding operator-facing attention.
  vi.mocked(fetchOutcomes).mockResolvedValue({
    outcomes: [{ id: 'detached', cursor: 124, attention_cursor: 123 }],
  });
  await client.invalidateQueries({ queryKey: ['outcomes'] });

  // Assert Changes reads again without a timeline change.
  await waitFor(() => expect(fetchChanges).toHaveBeenCalledTimes(2));
});
