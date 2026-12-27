import type { ReactNode } from 'react';
import { formatDateTime, formatDuration, formatFullDateTime, formatTime } from '../../utils/time';

// Entity timing spans creation to latest activity, or to the live clock while active.
interface EntityTimingProps {
  createdAt?: string; // Entity creation stamp.
  latestActivityAt?: string; // Most recent recorded activity stamp.
  active: boolean; // Whether the entity is still running.
  now: number; // Current wall-clock sample in milliseconds.
}

// Shows when the entity started and how long it has run.
export function EntityTiming({ createdAt, latestActivityAt, active, now }: EntityTimingProps) {
  if (!createdAt) return null;
  const end = active ? now : Date.parse(latestActivityAt ?? '');
  const duration = formatDuration(end - Date.parse(createdAt));
  return (
    <>
      <time dateTime={createdAt} title={formatFullDateTime(createdAt)}>
        {formatDateTime(createdAt)}
      </time>
      {duration && `, ${duration}`}
    </>
  );
}

// Operation timing accepts either a settled execution span or an active clock sample.
interface OperationTimingProps {
  timestamp?: string; // Start or instantaneous event stamp.
  completedAt?: string; // Authoritative finish stamp, if recorded.
  pending?: boolean; // Whether execution has yet to finish.
  now?: number; // Current wall-clock sample for a pending operation.
  durationMs?: number; // Optional precomputed span in milliseconds (for grouped rows).
  leading?: ReactNode; // Optional control before the duration and time.
  className?: string; // Additional row-specific styling hook.
}

// Carries timing metadata for the shared context menu and displays live durations while running.
export function OperationTiming({
  timestamp,
  completedAt,
  pending,
  now,
  durationMs,
  leading,
  className,
}: OperationTimingProps) {
  const end = pending ? (now ?? Number.NaN) : Date.parse(completedAt ?? '');
  const spanMs = durationMs ?? end - Date.parse(timestamp ?? '');
  const duration = formatDuration(spanMs);
  const livePending = Boolean(pending && duration);
  const fullStamp = formatFullDateTime(timestamp);
  const timingLabel = [fullStamp, duration].filter(Boolean).join(' · ');
  return (
    <span
      className={className ? `sf-op-timing ${className}` : 'sf-op-timing'}
      data-pending={livePending ? 'true' : undefined}
      data-timing-label={timingLabel || undefined}
    >
      {leading}
      {duration && <span className="sf-op-duration">{duration}</span>}
      <time className="sf-op-time" dateTime={timestamp} title={fullStamp}>
        {formatTime(timestamp)}
      </time>
    </span>
  );
}
