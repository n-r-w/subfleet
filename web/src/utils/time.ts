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

// Formats elapsed milliseconds to the largest display unit, clamping negative spans.
export function formatDuration(ms: number) {
  if (!Number.isFinite(ms)) return '';
  const seconds = Math.max(0, Math.floor(ms / 1000));
  if (seconds < 60) return `${seconds}s`;
  const minutes = Math.floor(seconds / 60);
  if (minutes < 60) return `${minutes}m`;
  return `${Math.floor(minutes / 60)}h:${pad2(minutes % 60)}m`;
}
