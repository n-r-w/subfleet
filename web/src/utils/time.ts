import type { QuotaDisplayMode, WebQuotaCredits } from '../api/types';

// Fixed month names keep the local calendar date independent of browser locale.
const MONTHS = ['Jan', 'Feb', 'Mar', 'Apr', 'May', 'Jun', 'Jul', 'Aug', 'Sep', 'Oct', 'Nov', 'Dec'];

// Pads minutes, seconds and clock hours to a stable width.
function pad2(value: number) {
  return String(value).padStart(2, '0');
}

// Formats local fields only when the input describes a valid moment.
function formatLocal(iso: string | undefined, format: (date: Date) => string) {
  if (!iso) return '';
  const date = new Date(iso);
  return Number.isNaN(date.getTime()) ? iso : format(date);
}

// Formats the local month and unpadded day.
function calendarDate(date: Date) {
  return `${MONTHS[date.getMonth()]} ${date.getDate()}`;
}

// Formats local clock time without seconds.
function clockTime(date: Date) {
  return `${pad2(date.getHours())}:${pad2(date.getMinutes())}`;
}

// Formats a local clock time to minute precision.
export function formatTime(iso?: string) {
  return formatLocal(iso, clockTime);
}

// Formats a visible entity timestamp.
export function formatDateTime(iso?: string) {
  return formatLocal(iso, (date) => `${calendarDate(date)}, ${clockTime(date)}`);
}

// Formats a timestamp tooltip with seconds.
export function formatFullDateTime(iso?: string) {
  return formatLocal(
    iso,
    (date) => `${calendarDate(date)}, ${clockTime(date)}:${pad2(date.getSeconds())}`,
  );
}

/** Adds a year only when the date and reference have different local years. */
function yearAwareDate(date: Date, reference: Date) {
  const day = calendarDate(date);
  return date.getFullYear() === reference.getFullYear() ? day : `${day}, ${date.getFullYear()}`;
}

/** Formats the local calendar date, including the year outside the reference year. */
export function formatCalendarDate(iso?: string, reference = new Date()) {
  return formatLocal(iso, (date) => yearAwareDate(date, reference));
}

/** Formats a year-aware local timestamp to minute precision. */
export function formatCalendarDateTime(iso?: string, reference = new Date()) {
  return formatLocal(iso, (date) => `${yearAwareDate(date, reference)}, ${clockTime(date)}`);
}

/** Formats a year-aware local timestamp to second precision. */
export function formatFullCalendarDateTime(iso?: string, reference = new Date()) {
  return formatLocal(
    iso,
    (date) => `${yearAwareDate(date, reference)}, ${clockTime(date)}:${pad2(date.getSeconds())}`,
  );
}

/** Suffix appended to compact relative elapsed ages. */
const RELATIVE_AGO_SUFFIX = ' ago';

/** Formats a past epoch millisecond timestamp as a compact human-readable relative age. */
export function formatRelativeAgo(occurredAtMs: number, nowMs = Date.now()): string {
  if (!Number.isFinite(occurredAtMs) || !Number.isFinite(nowMs)) return '';
  const elapsedMs = Math.max(0, nowMs - occurredAtMs);
  if (elapsedMs >= DAY_MS) {
    return `${Math.floor(elapsedMs / DAY_MS)}d${RELATIVE_AGO_SUFFIX}`;
  }
  return `${formatDuration(elapsedMs)}${RELATIVE_AGO_SUFFIX}`;
}

// Formats elapsed milliseconds to the largest display unit, clamping negative spans.
export function formatDuration(ms: number) {
  if (!Number.isFinite(ms)) return '';
  const seconds = Math.max(0, Math.floor(ms / 1000));
  if (seconds < 60) return `${seconds}s`;
  const minutes = Math.floor(seconds / 60);
  if (minutes < 60) return `${minutes}m`;
  return `${Math.floor(minutes / 60)}h:${pad2(minutes % 60)}m`;
}

/** Millisecond thresholds shared by quota reset countdown formatters. */
const MINUTE_MS = 60_000;
const HOUR_MS = 60 * MINUTE_MS;
const DAY_MS = 24 * HOUR_MS;

/** Fixed English number formatters for unitless subscription credit balances. */
const WHOLE_CREDITS_FORMAT = new Intl.NumberFormat('en-US', {
  maximumFractionDigits: 0,
});
const DECIMAL_CREDITS_FORMAT = new Intl.NumberFormat('en-US', {
  maximumFractionDigits: 2,
});
/** Stable prefix and unlimited label for formatted subscription credit balances. */
const CREDITS_PREFIX = 'Credits: ';
const CREDITS_UNLIMITED_LABEL = `${CREDITS_PREFIX}Unlimited`;

/** Formats a compact reset countdown for the TopBar micro-bar labels. */
export function formatQuotaCountdownShort(ms: number): string {
  if (!Number.isFinite(ms)) return '';
  if (ms <= 0) return '0m';
  if (ms < MINUTE_MS) return '<1m';
  if (ms < HOUR_MS) return `${Math.floor(ms / MINUTE_MS)}m`;
  if (ms < DAY_MS) return `${Math.floor(ms / HOUR_MS)}h`;
  return `${Math.floor(ms / DAY_MS)}d`;
}

/** Formats a detailed reset countdown for exhausted windows and breakdown rows. */
export function formatQuotaCountdownFull(ms: number): string {
  if (!Number.isFinite(ms)) return '';
  if (ms <= 0) return '0m';
  if (ms < MINUTE_MS) return '<1m';
  if (ms < HOUR_MS) return `${Math.floor(ms / MINUTE_MS)}m`;
  if (ms < DAY_MS) {
    const totalMinutes = Math.floor(ms / MINUTE_MS);
    return `${Math.floor(totalMinutes / 60)}h:${pad2(totalMinutes % 60)}m`;
  }
  const totalHours = Math.floor(ms / HOUR_MS);
  return `${Math.floor(totalHours / 24)}d ${totalHours % 24}h`;
}

/** Computes the clamped [0, 100] remaining or elapsed time share for a quota window pace tick. */
export function computePacePercent(
  resetAtIso: string | undefined,
  durationSeconds: number | undefined,
  nowMs: number,
  mode: QuotaDisplayMode,
): number | null {
  if (
    !resetAtIso ||
    !durationSeconds ||
    !Number.isFinite(durationSeconds) ||
    durationSeconds <= 0
  ) {
    return null;
  }
  if (!Number.isFinite(nowMs)) return null;
  const resetMs = Date.parse(resetAtIso);
  if (!Number.isFinite(resetMs)) return null;
  const remainingRatio = Math.max(0, Math.min(1, (resetMs - nowMs) / (durationSeconds * 1000)));
  const remainingPct = Math.round(remainingRatio * 100);
  return mode === 'used' ? 100 - remainingPct : remainingPct;
}

/** Formats optional subscription credits without inventing a currency symbol. */
export function formatQuotaCredits(credits: WebQuotaCredits): string {
  if (credits.unlimited) return CREDITS_UNLIMITED_LABEL;
  const trimmed = credits.balance?.trim() ?? '';
  if (!trimmed) return '';
  const value = Number(trimmed);
  if (!Number.isFinite(value)) return `${CREDITS_PREFIX}${trimmed}`;
  const formatted =
    Math.abs(value) >= 100
      ? WHOLE_CREDITS_FORMAT.format(Math.round(value))
      : DECIMAL_CREDITS_FORMAT.format(value);
  return `${CREDITS_PREFIX}${formatted}`;
}
