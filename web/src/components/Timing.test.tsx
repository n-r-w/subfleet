import { render, screen } from '@testing-library/react';
import { expect, it } from 'vitest';
import { EntityTiming, OperationTiming } from './Timing';

// Entity timing pairs creation with the settled or live elapsed span.
it('shows creation time and measures elapsed time to last activity or the live clock', () => {
  // Arrange known local timestamps and a later wall clock.
  const createdAt = new Date(2026, 11, 21, 1, 21, 38).toISOString();
  const latestActivityAt = new Date(2026, 11, 21, 1, 25, 38).toISOString();
  const props = {
    createdAt,
    latestActivityAt,
    active: false,
    now: Date.parse(latestActivityAt) + 60000,
  };
  // Act by rendering a settled entity.
  const { rerender, container } = render(<EntityTiming {...props} />);
  // Assert creation time, its full tooltip, and elapsed time to the last activity.
  expect(container).toHaveTextContent('Dec 21, 01:21, 4m');
  expect(screen.getByTitle('Dec 21, 01:21:38')).toHaveAttribute('datetime', createdAt);

  // Act by making the entity active.
  rerender(<EntityTiming {...props} active />);
  // Assert only the duration changes to use the live clock.
  expect(container).toHaveTextContent('Dec 21, 01:21, 5m');

  // Act by removing the creation time.
  rerender(<EntityTiming {...props} createdAt={undefined} />);
  // Assert there is no misleading fallback timestamp or duration.
  expect(container).toBeEmptyDOMElement();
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
