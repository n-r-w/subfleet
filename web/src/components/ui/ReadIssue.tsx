import { Button } from 'antd';
import type { ReactNode } from 'react';
import { useManualRead } from '../../state/readFeedback';

/** Local freshness labels and recovery copy. */
const labels = {
  stale: 'Data out of date',
  unavailable: 'Data unavailable',
  hint: 'Automatic update failed. Refresh to check again.',
  retry: 'Retry',
};

/** A quiet freshness indication near the affected data. */
export function ReadStatus({
  stale,
  label,
}: {
  /** A usable snapshot remains visible. */ stale: boolean;
  /** More specific status for views with multiple independent reads. */ label?: string;
}) {
  return (
    <small role="status" title={labels.hint}>
      {label ?? (stale ? labels.stale : labels.unavailable)}
    </small>
  );
}

/** A read whose retry can report its own result independently of background updates. */
interface ReadQuery {
  /** Most recent read failure. */ error: Error | null | undefined;
  /** Last usable snapshot. */ data: unknown;
  /** Whether a read is already running. */ isFetching?: boolean;
  /** Explicit retry for these data. */ refetch: () => Promise<{ error: Error | null }>;
}

/** Show diagnostics only for an unsuccessful explicit retry. */
export function ReadIssue({
  query,
  diagnostic,
  disabled,
  label,
}: {
  /** Already formatted failure for a classified rejection, also on manual retry. */ diagnostic?: ReactNode;
  /** Read affected by the failure. */ query: ReadQuery;
  /** Recovery is currently unavailable. */ disabled?: boolean;
  /** Scope-specific freshness label. */ label?: string;
}) {
  const { refresh, failure } = useManualRead(query.refetch);
  if (!query.error) return null;
  return (
    <div>
      {diagnostic ??
        (query.error === failure ? (
          <span role="alert">{failure.message}</span>
        ) : (
          <ReadStatus stale={query.data !== undefined} label={label} />
        ))}{' '}
      <Button
        size="small"
        loading={query.isFetching}
        disabled={disabled || query.isFetching}
        onClick={() => void refresh()}
      >
        {labels.retry}
      </Button>
    </div>
  );
}
