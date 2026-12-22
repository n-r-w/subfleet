import { render, screen } from '@testing-library/react';
import { expect, it } from 'vitest';
import { EntityTiming, OperationTiming } from './Timing';

// Card timing uses latest activity and header timing uses creation, but both share the same elapsed span.
it('shows entity timing with the chosen timestamp and the settled elapsed span', () => {
  // Arrange known local timestamps and a later wall clock.
  const createdAt = new Date(2026, 11, 21, 1, 21, 38).toISOString();
  const latestActivityAt = new Date(2026, 11, 21, 1, 25, 38).toISOString();
  const props = {
    createdAt,
    latestActivityAt,
    active: false,
    now: Date.parse(latestActivityAt) + 60000,
  };
  // Act by rendering a card timestamp.
  const { rerender, container } = render(<EntityTiming {...props} />);
  // Assert the visible date, elapsed duration and full tooltip.
  expect(container).toHaveTextContent('Dec 21, 01:25, 4m');
  expect(screen.getByTitle('Dec 21, 01:25:38')).toHaveAttribute('datetime', latestActivityAt);
  // Act and assert the header preserves elapsed duration while changing the displayed moment.
  rerender(<EntityTiming {...props} displayAt="created" />);
  expect(container).toHaveTextContent('Dec 21, 01:21, 4m');
  // Act and assert invalid creation cannot supply an elapsed duration.
  rerender(<EntityTiming {...props} createdAt="now" />);
  expect(container).toHaveTextContent(/^Dec 21, 01:25$/);
});

// Operation timing places a leading control before duration and minute-only time, and omits unavailable spans.
it('shows only valid operation durations next to a timestamp with full tooltip precision', () => {
  // Arrange a start timestamp and a pending span.
  const timestamp = new Date(2026, 11, 21, 1, 21, 38).toISOString();
  // Act and assert a pending operation with a leading action.
  const { container, rerender } = render(
    <OperationTiming
      timestamp={timestamp}
      pending
      now={Date.parse(timestamp) + 10000}
      leading={<button type="button">Copy</button>}
    />,
  );
  expect(container).toHaveTextContent(/^Copy10s01:21$/);
  expect(screen.getByTitle('Dec 21, 01:21:38')).toHaveTextContent('01:21');
  // Act and assert an instantaneous row omits duration.
  rerender(<OperationTiming timestamp={timestamp} />);
  expect(container).toHaveTextContent(/^01:21$/);
});
