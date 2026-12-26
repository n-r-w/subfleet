import { LoadingOutlined } from '@ant-design/icons';
import { useDelayedValue } from '../../state/useDelayedValue';
import { HistoryScrollbar } from './HistoryScrollbar';
import type { useStreamScroll } from './useStreamScroll';
import './floatingScrollNav.css';

// Accessible names for the icon-only controls and paging feedback.
const TOP = 'Jump to top';
const LATEST = 'Jump to latest';
const LOADING = 'Loading activity';
const RETRY = 'Retry';

// Controls float inside the viewport so they never change its measurements.
export function FloatingScrollNav({
  nav,
  busy,
  error,
  viewportId,
}: {
  /** Visibility and navigation callbacks for this stream. */
  nav: ReturnType<typeof useStreamScroll>;
  /** Whether a page is loading. */
  busy: boolean;
  /** Last page read error. */
  error?: Error;
  /** ID of the controlled scroll viewport. */
  viewportId: string;
}) {
  const loading = useDelayedValue(busy ? LOADING : undefined, { immediateHide: !!error });
  const feedbackClass = nav.feedbackAtTop
    ? 'sf-page-feedback sf-page-feedback-top'
    : 'sf-page-feedback';
  return (
    <>
      {nav.scrollbar && <HistoryScrollbar model={nav.scrollbar} viewportId={viewportId} />}
      {nav.showTop && (
        <button
          className="sf-float-nav sf-float-top"
          type="button"
          title={TOP}
          aria-label={TOP}
          onClick={nav.jumpTop}
        >
          ↑
        </button>
      )}
      {nav.showLatest && (
        <button
          className="sf-float-nav sf-float-bottom"
          type="button"
          title={LATEST}
          aria-label={LATEST}
          onClick={nav.jumpLatest}
        >
          ↓
        </button>
      )}
      {error ? (
        <div className={feedbackClass} role="alert">
          {error.message}{' '}
          <button type="button" onClick={nav.retry}>
            {RETRY}
          </button>
        </div>
      ) : (
        loading && (
          <div className={feedbackClass} role="status" aria-label={loading}>
            <LoadingOutlined spin />
          </div>
        )
      )}
    </>
  );
}
