import { render, screen } from '@testing-library/react';
import { afterEach, expect, it, vi } from 'vitest';
import { EntityTiming, OperationTiming } from './Timing';

afterEach(() => vi.useRealTimers());

// Entity timing pairs creation with the settled or live elapsed span.
it('shows creation time and measures elapsed time to last activity or the live clock', () => {
  // Arrange known local timestamps and a later wall clock.
  const createdAt = new Date(2026, 11, 21, 1, 21, 38).toISOString();
  const latestActivityAt = new Date(2026, 11, 21, 1, 25, 38).toISOString();
  vi.useFakeTimers();
  vi.setSystemTime(Date.parse(latestActivityAt) + 60000);
  const props = {
    createdAt,
    latestActivityAt,
    active: false,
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

// Operation timing places a leading control before duration and minute-only time, marks live spans, and supports explicit duration overrides.
it('shows only valid operation durations next to a timestamp with pending marker and tooltip precision', () => {
  // Arrange a start timestamp and a pending span.
  const timestamp = new Date(2026, 11, 21, 1, 21, 38).toISOString();
  vi.useFakeTimers();
  vi.setSystemTime(Date.parse(timestamp) + 10000);
  // Act and assert a pending operation with a leading action marks itself pending.
  const { container, rerender } = render(
    <OperationTiming timestamp={timestamp} pending leading={<button type="button">Copy</button>} />,
  );
  const pill = container.querySelector('.sf-op-timing');
  expect(pill).toHaveAttribute('data-pending', 'true');
  expect(pill).toHaveAttribute('data-timing-label', 'Dec 21, 01:21:38 · 10s');
  expect(container).toHaveTextContent(/^Copy10s01:21$/);
  expect(screen.getByTitle('Dec 21, 01:21:38')).toHaveTextContent('01:21');

  // Act and assert a settled operation omits data-pending while keeping duration and timing label.
  rerender(
    <OperationTiming
      timestamp={timestamp}
      completedAt={new Date(Date.parse(timestamp) + 10000).toISOString()}
    />,
  );
  expect(container.querySelector('.sf-op-timing')).not.toHaveAttribute('data-pending');
  expect(container.querySelector('.sf-op-timing')).toHaveAttribute(
    'data-timing-label',
    'Dec 21, 01:21:38 · 10s',
  );
  expect(container).toHaveTextContent(/^10s01:21$/);

  // Act and assert an explicit duration override (used by step groups) pairs start time and duration.
  rerender(<OperationTiming timestamp={timestamp} durationMs={46000} pending />);
  const groupPill = container.querySelector('.sf-op-timing');
  expect(groupPill).toHaveAttribute('data-pending', 'true');
  expect(groupPill).toHaveAttribute('data-timing-label', 'Dec 21, 01:21:38 · 46s');
  expect(container).toHaveTextContent(/^46s01:21$/);

  // Act and assert an instantaneous row omits duration and pending marker.
  rerender(<OperationTiming timestamp={timestamp} />);
  expect(container.querySelector('.sf-op-timing')).not.toHaveAttribute('data-pending');
  expect(container.querySelector('.sf-op-timing')).toHaveAttribute(
    'data-timing-label',
    'Dec 21, 01:21:38',
  );
  expect(container).toHaveTextContent(/^01:21$/);
});
