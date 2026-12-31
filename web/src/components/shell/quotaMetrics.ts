import type { QuotaDisplayMode, WebQuotaSubscription } from '../../api/types';

/** Shared heading and accessible label for the subscription quota strip and popover. */
export const QUOTA_TITLE = 'Subscription quota';

/** Health threshold percentages defined strictly on remaining capacity. */
export const CRITICAL_REMAINING_MAX = 10;
export const WARNING_REMAINING_MAX = 25;

/** Maps remaining capacity share to the semantic health CSS token. */
export function toneColor(remainingPercent: number): string {
  if (remainingPercent <= CRITICAL_REMAINING_MAX) return 'var(--sf-q-crit)';
  if (remainingPercent <= WARNING_REMAINING_MAX) return 'var(--sf-q-warn)';
  return 'var(--sf-q-ok)';
}

/** Converts remaining capacity into the visible percentage for the active display mode. */
export function displayPercent(remainingPercent: number, mode: QuotaDisplayMode): number {
  return mode === 'used' ? 100 - remainingPercent : remainingPercent;
}

/** Reports whether a subscription has stale cached data following a refresh failure. */
export function isStaleSubscription(sub: WebQuotaSubscription): boolean {
  return sub.has_error && Boolean(sub.updated_at);
}

/** Reports whether a subscription failed initially before any cached snapshot existed. */
export function isErrorOnlySubscription(sub: WebQuotaSubscription): boolean {
  return sub.has_error && !sub.updated_at && sub.summary_windows.length === 0;
}
