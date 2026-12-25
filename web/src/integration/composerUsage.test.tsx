import { fireEvent, screen, waitFor } from '@testing-library/react';
import { expect, it } from 'vitest';
import type { Chat } from '../api/types';
import { changed, controls } from '../test/composer';
import { browse } from '../test/shell';
import { connect, managed, peer, ready } from '../test/workbench';

it('refreshes and clears context usage without advancing the transcript', async () => {
  // Arrange a managed task with no initial estimate.
  let usage: Chat['context_usage'];
  peer((path) =>
    path === 'tasks/orch-alpha'
      ? Response.json({ ...managed, chat: { ...ready, controls, context_usage: usage } })
      : undefined,
  );
  browse('/tasks/orch-alpha');
  await connect();
  await screen.findByLabelText('Model');
  const meter = () => screen.queryByRole('meter', { name: /Context window/ });
  expect(meter()).toBeNull();

  // Act and assert zero is distinct from unknown.
  usage = { used_tokens: 0, limit_tokens: 100000 };
  changed();
  const ring = await screen.findByRole('meter', { name: /Context window/ });
  expect(ring).toHaveProperty('value', 0);
  fireEvent.mouseEnter(ring);
  await waitFor(() => expect(screen.getByText('0/100,000 (0%)')).toBeVisible());

  // Act on successive live updates while the detail stays open.
  for (const used of [32000, 70000, 90000, 100000, 120000]) {
    usage = { used_tokens: used, limit_tokens: 100000 };
    changed();
    // Assert the ring stays mounted, even at capacity.
    await waitFor(() => expect(ring).toHaveProperty('value', Math.min(100, used / 1000)));
    expect(meter()).toBe(ring);
  }
  expect(await screen.findByText('120,000/100,000 (120%)')).toBeVisible();

  // Act and assert leaving hides the detail and tapping opens it.
  fireEvent.mouseLeave(ring);
  await waitFor(() => expect(screen.getByText('120,000/100,000 (120%)')).not.toBeVisible());
  fireEvent.click(ring);
  await waitFor(() => expect(screen.getByText('120,000/100,000 (120%)')).toBeVisible());
  // Act on an explicit unknown after compaction.
  usage = undefined;
  changed();
  // Assert no placeholder remains.
  await waitFor(() => expect(meter()).toBeNull());
});
