import ts from 'typescript';
import { expect, it } from 'vitest';
import {
  computePacePercent,
  formatCalendarDate,
  formatCalendarDateTime,
  formatDateTime,
  formatDuration,
  formatFullCalendarDateTime,
  formatFullDateTime,
  formatQuotaCountdownFull,
  formatQuotaCountdownShort,
  formatQuotaCredits,
  formatRelativeAgo,
  formatTime,
} from './time';

// Dates use local clock fields with fixed English labels, including midnight and full tooltip precision.
it('formats dates and times without locale or day-relative output', () => {
  // Arrange local times irrespective of the machine's time zone.
  const stamp = new Date(2026, 11, 21, 1, 21, 38).toISOString();
  const midnight = new Date(2026, 0, 5).toISOString();
  // Act and assert each visible and tooltip format.
  expect(formatTime(stamp)).toBe('01:21');
  expect(formatDateTime(stamp)).toBe('Dec 21, 01:21');
  expect(formatFullDateTime(stamp)).toBe('Dec 21, 01:21:38');
  expect(formatFullDateTime(midnight)).toBe('Jan 5, 00:00:00');
  for (const format of [formatTime, formatDateTime, formatFullDateTime]) {
    expect(format('now')).toBe('now');
    expect(format()).toBe('');
    expect(format('')).toBe('');
  }
});

/** Blame timestamps include the local year only when it differs from the reference year. */
it('includes the year on blame timestamps outside the current local year', () => {
  // Arrange local times on either side of the year boundary.
  const reference = new Date(2026, 11, 30);
  const recent = new Date(2026, 11, 29, 1, 30).toISOString();
  const older = new Date(2025, 10, 14, 16, 42).toISOString();
  // Act and assert each visible and tooltip format.
  expect(formatCalendarDate(recent, reference)).toBe('Dec 29');
  expect(formatCalendarDateTime(recent, reference)).toBe('Dec 29, 01:30');
  expect(formatFullCalendarDateTime(recent, reference)).toBe('Dec 29, 01:30:00');
  expect(formatCalendarDate(older, reference)).toBe('Nov 14, 2025');
  expect(formatCalendarDateTime(older, reference)).toBe('Nov 14, 2025, 16:42');
  expect(formatFullCalendarDateTime(older, reference)).toBe('Nov 14, 2025, 16:42:00');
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

// Reports executable locale formatting calls rather than source text that merely mentions them.
function hasLocaleCall(source: string, path = 'sample.tsx') {
  const file = ts.createSourceFile(path, source, ts.ScriptTarget.Latest);
  const names = new Set(['toLocaleString', 'toLocaleDateString', 'toLocaleTimeString']);
  function visit(node: ts.Node): true | undefined {
    if (ts.isCallExpression(node)) {
      const callee = node.expression;
      const name = ts.isPropertyAccessExpression(callee)
        ? callee.name.text
        : ts.isElementAccessExpression(callee) && ts.isStringLiteral(callee.argumentExpression)
          ? callee.argumentExpression.text
          : undefined;
      if (name && names.has(name)) return true;
    }
    return ts.forEachChild(node, visit);
  }
  return visit(file) === true;
}

// Locale formatting syntax may be optional, bracketed or split across lines.
it.each([
  ['date.toLocaleTimeString()', true],
  ['date.\n toLocaleString()', true],
  ['date?.toLocaleDateString?.()', true],
  ['date["toLocaleString"]()', true],
  ['date?.["toLocaleTimeString"]?.()', true],
  ['// date.toLocaleString()\n"date.toLocaleTimeString()"', false],
  ['const method = date.toLocaleDateString;', false],
])('recognizes locale calls in %j: %s', (source, expected) => {
  expect(hasLocaleCall(source)).toBe(expected);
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
    .filter(([path, source]) => hasLocaleCall(source, path))
    .map(([path]) => path);
  // Assert no other module calls those methods.
  expect(offenders).toEqual([]);
});

// Compact and full quota countdowns follow fixed unit cutoffs from 0m up to days.
it('formats compact and full quota reset countdowns across all unit boundaries', () => {
  // Arrange millisecond spans spanning zero, sub-minute, minute, hour, and day boundaries.
  const cases: readonly [number, string, string][] = [
    [-5000, '0m', '0m'],
    [0, '0m', '0m'],
    [1, '<1m', '<1m'],
    [59_999, '<1m', '<1m'],
    [60_000, '1m', '1m'],
    [42 * 60_000, '42m', '42m'],
    [59 * 60_000 + 59_000, '59m', '59m'],
    [3_600_000, '1h', '1h:00m'],
    [72 * 60_000, '1h', '1h:12m'],
    [3 * 3_600_000 + 30 * 60_000, '3h', '3h:30m'],
    [23 * 3_600_000 + 59 * 60_000, '23h', '23h:59m'],
    [24 * 3_600_000, '1d', '1d 0h'],
    [(4 * 24 + 2) * 3_600_000, '4d', '4d 2h'],
    [(6 * 24 + 9) * 3_600_000 + 45 * 60_000, '6d', '6d 9h'],
  ];

  // Act and assert each compact and full countdown representation.
  for (const [ms, expectedShort, expectedFull] of cases) {
    expect(formatQuotaCountdownShort(ms)).toBe(expectedShort);
    expect(formatQuotaCountdownFull(ms)).toBe(expectedFull);
  }
  expect(formatQuotaCountdownShort(Number.NaN)).toBe('');
  expect(formatQuotaCountdownFull(Number.POSITIVE_INFINITY)).toBe('');
});

// Pace tick percentage reflects remaining or elapsed share and rejects missing or invalid bounds.
it('computes clamped pace percentages for remaining and used display modes', () => {
  // Arrange a 5-hour window with a known reset timestamp.
  const durationSeconds = 5 * 3600;
  const resetMs = Date.UTC(2026, 11, 30, 15, 0, 0);
  const resetIso = new Date(resetMs).toISOString();
  const midNow = resetMs - 3.5 * 3600 * 1000; // 70% remaining, 30% elapsed.

  // Act and assert valid, boundary-clamped, and missing inputs.
  expect(computePacePercent(resetIso, durationSeconds, midNow, 'remaining')).toBe(70);
  expect(computePacePercent(resetIso, durationSeconds, midNow, 'used')).toBe(30);
  expect(computePacePercent(resetIso, durationSeconds, resetMs + 60_000, 'remaining')).toBe(0);
  expect(computePacePercent(resetIso, durationSeconds, resetMs + 60_000, 'used')).toBe(100);
  expect(
    computePacePercent(resetIso, durationSeconds, resetMs - durationSeconds * 2000, 'remaining'),
  ).toBe(100);
  expect(
    computePacePercent(resetIso, durationSeconds, resetMs - durationSeconds * 2000, 'used'),
  ).toBe(0);
  expect(computePacePercent(undefined, durationSeconds, midNow, 'remaining')).toBeNull();
  expect(computePacePercent('not-a-date', durationSeconds, midNow, 'remaining')).toBeNull();
  expect(computePacePercent(resetIso, 0, midNow, 'remaining')).toBeNull();
  expect(computePacePercent(resetIso, -60, midNow, 'remaining')).toBeNull();
  expect(computePacePercent(resetIso, undefined, midNow, 'remaining')).toBeNull();
});

// Credit summaries preserve unitless numbers cleanly without inventing currency symbols.
it('formats unlimited and numeric subscription credits cleanly', () => {
  // Act and assert unlimited, large rounded, small decimal, and missing balances.
  expect(formatQuotaCredits({ unlimited: true })).toBe('Credits: Unlimited');
  expect(formatQuotaCredits({ unlimited: true, balance: '123' })).toBe('Credits: Unlimited');
  expect(formatQuotaCredits({ unlimited: false, balance: '62238.3570750000' })).toBe(
    'Credits: 62,238',
  );
  expect(formatQuotaCredits({ unlimited: false, balance: '100.6' })).toBe('Credits: 101');
  expect(formatQuotaCredits({ unlimited: false, balance: '14.50' })).toBe('Credits: 14.5');
  expect(formatQuotaCredits({ unlimited: false, balance: '14.00' })).toBe('Credits: 14');
  expect(formatQuotaCredits({ unlimited: false, balance: '12.345' })).toBe('Credits: 12.35');
  expect(formatQuotaCredits({ unlimited: false, balance: '0' })).toBe('Credits: 0');
  expect(formatQuotaCredits({ unlimited: false })).toBe('');
  expect(formatQuotaCredits({ unlimited: false, balance: '   ' })).toBe('');
});

// Relative failure ages reuse canonical duration units and clamp future or invalid timestamps safely.
it('formats past millisecond timestamps as compact relative ages', () => {
  // Arrange a fixed reference instant and representative elapsed offsets.
  const nowMs = Date.UTC(2026, 11, 31, 12, 0, 0);

  // Act and assert seconds, minutes, hours, multi-day, future-clamped, and invalid inputs.
  expect(formatRelativeAgo(nowMs + 5_000, nowMs)).toBe('0s ago');
  expect(formatRelativeAgo(nowMs - 12_000, nowMs)).toBe('12s ago');
  expect(formatRelativeAgo(nowMs - 2 * 60_000, nowMs)).toBe('2m ago');
  expect(formatRelativeAgo(nowMs - (2 * 60 + 5) * 60_000, nowMs)).toBe('2h:05m ago');
  expect(formatRelativeAgo(nowMs - 3 * 24 * 60 * 60_000, nowMs)).toBe('72h:00m ago');
  expect(formatRelativeAgo(Number.NaN, nowMs)).toBe('');
});
