import type { ReactNode } from 'react';
import { formatDateTime, formatDuration, formatFullDateTime, formatTime } from '../utils/time';

// Entity timing spans creation to latest activity, or to the live clock while active.
interface EntityTimingProps {
  createdAt?: string; // Entity creation stamp.
  latestActivityAt?: string; // Most recent recorded activity stamp.
  active: boolean; // Whether the entity is still running.
  now: number; // Current wall-clock sample in milliseconds.
  displayAt?: 'latest' | 'created'; // Moment shown alongside the elapsed span.
}

// Shows the chosen entity date and time alongside the elapsed span when known.
export function EntityTiming({
  createdAt,
  latestActivityAt,
  active,
  now,
  displayAt = 'latest',
}: EntityTimingProps) {
  const stamp = displayAt === 'created' ? createdAt : latestActivityAt;
  const end = active ? now : Date.parse(latestActivityAt ?? '');
  const duration = formatDuration(end - Date.parse(createdAt ?? ''));
  return (
    <>
      {stamp && (
        <time dateTime={stamp} title={formatFullDateTime(stamp)}>
          {formatDateTime(stamp)}
        </time>
      )}
      {duration && (stamp ? `, ${duration}` : duration)}
    </>
  );
}

// Operation timing accepts either a settled execution span or an active clock sample.
interface OperationTimingProps {
  timestamp?: string; // Start or instantaneous event stamp.
  completedAt?: string; // Authoritative finish stamp, if recorded.
  pending?: boolean; // Whether execution has yet to finish.
  now?: number; // Current wall-clock sample for a pending operation.
  leading?: ReactNode; // Optional control before the duration and time.
  className?: string; // Additional row-specific styling hook.
}

// Pins minute-precision time to the right of any duration and leading control.
export function OperationTiming({
  timestamp,
  completedAt,
  pending,
  now,
  leading,
  className,
}: OperationTimingProps) {
  const end = pending ? (now ?? Number.NaN) : Date.parse(completedAt ?? '');
  const duration = formatDuration(end - Date.parse(timestamp ?? ''));
  return (
    <span className={className ? `sf-op-timing ${className}` : 'sf-op-timing'}>
      {leading}
      {duration && <span className="sf-op-duration">{duration}</span>}
      <time className="sf-op-time" dateTime={timestamp} title={formatFullDateTime(timestamp)}>
        {formatTime(timestamp)}
      </time>
    </span>
  );
}
