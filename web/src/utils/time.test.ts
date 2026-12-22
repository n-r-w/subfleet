import { expect, it } from 'vitest';
import {
  formatDate,
  formatDateTime,
  formatDuration,
  formatEntityTiming,
  formatFullDateTime,
  formatTime,
} from './time';

// Dates use local clock fields with fixed English labels, including midnight and full tooltip precision.
it('formats dates and times without locale or day-relative output', () => {
  // Arrange local times irrespective of the machine's time zone.
  const stamp = new Date(2026, 11, 21, 1, 21, 38).toISOString();
  const midnight = new Date(2026, 0, 5).toISOString();
  // Act and assert each visible and tooltip format.
  expect(formatDate(stamp)).toBe('Dec 21');
  expect(formatTime(stamp)).toBe('01:21');
  expect(formatDateTime(stamp)).toBe('Dec 21, 01:21');
  expect(formatFullDateTime(stamp)).toBe('Dec 21, 01:21:38');
  expect(formatFullDateTime(midnight)).toBe('Jan 5, 00:00:00');
  for (const format of [formatDate, formatTime, formatDateTime, formatFullDateTime]) {
    expect(format('now')).toBe('now');
    expect(format()).toBe('');
    expect(format('')).toBe('');
  }
});

// Duration truncates at the displayed unit and pads only minutes in hour-long spans.
it.each([
  [-1, '0s'],
  [0, '0s'],
  [10000, '10s'],
  [59999, '59s'],
  [60000, '1m'],
  [240123, '4m'],
  [3599999, '59m'],
  [3600000, '1h:00m'],
  [18300000, '5h:05m'],
  [18600000, '5h:10m'],
])('formats %d milliseconds as %s', (ms, expected) => {
  expect(formatDuration(ms)).toBe(expected);
});

// Entity timing adds a duration only when the caller provides a finite elapsed span.
it('composes entity date, time and optional duration', () => {
  // Arrange a valid local timestamp.
  const stamp = new Date(2026, 11, 21, 1, 21, 38).toISOString();
  // Act and assert both complete and date-only compositions.
  expect(formatEntityTiming(stamp, 240000)).toBe('Dec 21, 01:21, 4m');
  for (const duration of [undefined, Number.NaN, Number.POSITIVE_INFINITY]) {
    expect(formatEntityTiming(stamp, duration)).toBe('Dec 21, 01:21');
  }
  expect(formatEntityTiming('now')).toBe('now');
  expect(formatEntityTiming()).toBe('');
});

// Production modules must not bypass the timing formatter with locale-specific calls.
it('keeps locale-dependent formatting out of other modules', () => {
  // Arrange the production source tree, excluding this formatter and test modules.
  const sources = import.meta.glob<string>(
    ['../**/*.{ts,tsx}', '!../**/*.{test,spec}.{ts,tsx}', '!./time.ts'],
    { eager: true, query: '?raw', import: 'default' },
  );
  expect(Object.keys(sources)).toContain('./format.ts');
  expect(Object.keys(sources)).not.toContain('./time.ts');
  // Act by collecting source paths using locale-dependent calls.
  const offenders = Object.entries(sources)
    .filter(([, source]) => /\.toLocale(?:Date|Time)?String\s*\(/u.test(source))
    .map(([path]) => path);
  // Assert no other module calls those methods.
  expect(offenders).toEqual([]);
});
