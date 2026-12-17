import { describe, expect, it } from 'vitest';
import { formatShortTime } from './format';

describe('formatShortTime', () => {
  // Verifies Finding #8: same local calendar day renders time-only while prior days include month and day.
  it('renders time-only for today and includes month and day for prior days', () => {
    const referenceNow = new Date(2026, 11, 17, 15, 30, 0); // Dec 17, 2026 15:30:00 local
    const sameDay = new Date(2026, 11, 17, 9, 5, 42);
    const priorDaySameYear = new Date(2026, 11, 15, 14, 22, 10);
    const priorYear = new Date(2025, 10, 3, 8, 15, 0);

    const sameDayFormatted = formatShortTime(sameDay.toISOString(), referenceNow);
    const priorDayFormatted = formatShortTime(priorDaySameYear.toISOString(), referenceNow);
    const priorYearFormatted = formatShortTime(priorYear.toISOString(), referenceNow);

    const expectedSameDay = sameDay.toLocaleTimeString(undefined, {
      hour: '2-digit',
      minute: '2-digit',
      second: '2-digit',
      hour12: false,
    });
    const expectedPriorDay = priorDaySameYear.toLocaleString(undefined, {
      month: 'short',
      day: '2-digit',
      hour: '2-digit',
      minute: '2-digit',
      hour12: false,
    });
    const expectedPriorYear = priorYear.toLocaleString(undefined, {
      year: 'numeric',
      month: 'short',
      day: '2-digit',
      hour: '2-digit',
      minute: '2-digit',
      hour12: false,
    });

    expect(sameDayFormatted).toBe(expectedSameDay);
    expect(priorDayFormatted).toBe(expectedPriorDay);
    expect(priorDayFormatted).not.toBe(
      priorDaySameYear.toLocaleTimeString(undefined, {
        hour: '2-digit',
        minute: '2-digit',
        second: '2-digit',
        hour12: false,
      }),
    );
    expect(priorYearFormatted).toBe(expectedPriorYear);
  });

  it('handles empty and invalid timestamps gracefully', () => {
    expect(formatShortTime(undefined)).toBe('');
    expect(formatShortTime('not-a-date')).toBe('not-a-date');
  });
});
