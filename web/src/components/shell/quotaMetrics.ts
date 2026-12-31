import type { QuotaDisplayMode, WebQuotaSubscription, WebQuotaWindow } from '../../api/types';
import { useLiveTick } from '../../state/useLiveNow';
import { computePacePercent } from '../../utils/time';

/** Shared heading and accessible label for the subscription quota strip and popover. */
export const QUOTA_TITLE = 'Subscription quota';

/** Health threshold percentages defined strictly on remaining capacity. */
export const CRITICAL_REMAINING_MAX = 10;
export const WARNING_REMAINING_MAX = 25;

/** Stable lowercase orientation words reused in quota tooltips. */
const MODE_REMAINING_WORD = 'remaining';
const MODE_USED_WORD = 'used';

/** Derived live presentation metrics shared by TopBar and popover quota window rows. */
interface QuotaWindowMetrics {
  /** Milliseconds remaining until reset, or NaN when reset_at is absent. */
  msLeft: number;
  /** Displayed capacity percentage adjusted for Remaining or Used orientation. */
  pct: number;
  /** Optional [0, 100] pace tick offset along the window bar. */
  tickPct: number | null;
  /** Semantic health CSS color token determined by remaining capacity. */
  color: string;
  /** Whether an exhausted window in Remaining mode should show the empty-critical track cue. */
  exhaustedEmpty: boolean;
}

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

/** Returns the stable lowercase tooltip wording for the active display orientation. */
export function quotaModeWord(mode: QuotaDisplayMode): string {
  return mode === 'used' ? MODE_USED_WORD : MODE_REMAINING_WORD;
}

/** Computes live remaining time, percentage, pace tick, and tone for one quota window row. */
export function useQuotaWindowMetrics(
  win: WebQuotaWindow,
  mode: QuotaDisplayMode,
): QuotaWindowMetrics {
  const now = useLiveTick(Boolean(win.reset_at));
  const msLeft = win.reset_at && now !== undefined ? Date.parse(win.reset_at) - now : Number.NaN;
  const pct = displayPercent(win.remaining_percent, mode);
  const tickPct =
    now !== undefined ? computePacePercent(win.reset_at, win.duration_seconds, now, mode) : null;
  const color = toneColor(win.remaining_percent);
  const exhaustedEmpty = mode === 'remaining' && win.remaining_percent === 0;
  return { msLeft, pct, tickPct, color, exhaustedEmpty };
}

/** Reports whether a subscription has stale cached data following a refresh failure. */
export function isStaleSubscription(sub: WebQuotaSubscription): boolean {
  return sub.has_error && Boolean(sub.updated_at);
}

/** Reports whether a subscription failed initially before any cached snapshot existed. */
export function isErrorOnlySubscription(sub: WebQuotaSubscription): boolean {
  return sub.has_error && !sub.updated_at && sub.summary_windows.length === 0;
}
