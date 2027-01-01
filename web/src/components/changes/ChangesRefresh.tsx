import { LoadingOutlined, ReloadOutlined } from '@ant-design/icons';
import { Tooltip } from 'antd';
import { useDelayedValue } from '../../state/useDelayedValue';
import { IconButton } from '../ui/ViewHeader';
import { isNotRepository } from './checkoutView';
import { reviewKind, type useReviewStatus } from './reviewPair';
import type { CheckoutProps } from './useCheckout';

/** Header feedback and labels for each independently refreshed source. */
const labels = {
  refresh: 'Refresh changes',
  busy: 'Refreshing…',
  retry: 'Click to retry',
  automatic: 'Automatic update failed. Click to retry.',
  manual: 'Refresh failed. Click to retry.',
  changes: 'Changes unavailable',
  stale: 'Changes out of date',
  history: 'Commit history unavailable',
  unknown: 'Pull or merge request status',
  unavailable: 'unavailable',
  outdated: 'out of date',
};

/** One fixed-size refresh target for local Git and the current branch's remote status. */
export function ChangesRefresh({
  checkout,
  hosted,
  onRefresh,
}: Pick<CheckoutProps, 'checkout'> & {
  /** Remote lookup for the selected checkout, when available. */
  hosted?: ReturnType<typeof useReviewStatus>;
  /** Refreshes local and remote data together. */
  onRefresh?: () => void;
}) {
  const busy = checkout.isFetching || !!hosted?.isFetching;
  const spinning = useDelayedValue(busy ? true : undefined, {
    delayInitial: true,
    showDelayMs: 150,
    immediateHide: true,
  });
  const issues = [];
  if (checkout.error && !checkout.removed && !isNotRepository(checkout.error)) {
    issues.push({
      label: checkout.recoverable ? labels.stale : labels.changes,
      message: checkout.error.message,
      manual: checkout.manual,
    });
  }
  const history = checkout.data?.git_state?.history_error;
  if (history && !checkout.isPlaceholderData && !checkout.error)
    issues.push({ label: labels.history, message: history, manual: checkout.manual });
  if (hosted?.error) {
    const kind =
      hosted.provider === 'github' || hosted.provider === 'gitlab'
        ? `${reviewKind(hosted.provider)} status`
        : labels.unknown;
    issues.push({
      label: `${kind} ${hosted.data ? labels.outdated : labels.unavailable}`,
      message: hosted.error.message,
      manual: hosted.manualError,
    });
  }
  const failed = issues.some((issue) => issue.manual);
  const problem = !busy && issues.length > 0;
  const tip = busy ? (
    labels.busy
  ) : !problem ? (
    labels.refresh
  ) : (
    <div className="sf-refresh-details">
      {issues.map(({ label, message }) => (
        <div key={label}>
          <strong>{label}</strong>
          <div>{message}</div>
        </div>
      ))}
      <strong>{labels.retry}</strong>
    </div>
  );
  return (
    <Tooltip title={tip} trigger={['hover', 'focus']} placement="bottomRight">
      <IconButton
        title=""
        label={labels.refresh}
        aria-description={problem ? (failed ? labels.manual : labels.automatic) : undefined}
        aria-busy={busy}
        aria-disabled={busy}
        className="sf-changes-refresh"
        icon={
          <span
            className="sf-refresh-glyph"
            data-issue={problem ? (failed ? 'error' : 'warning') : undefined}
            aria-hidden
          >
            {spinning ? <LoadingOutlined spin /> : <ReloadOutlined />}
          </span>
        }
        onClick={() => {
          if (busy) return;
          if (onRefresh) onRefresh();
          else void checkout.refresh();
        }}
      />
    </Tooltip>
  );
}
