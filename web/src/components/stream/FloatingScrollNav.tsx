import { LoadingOutlined } from '@ant-design/icons';
import type { ReactNode } from 'react';
import { useDelayedValue } from '../../state/useDelayedValue';
import { HistoryScrollbar } from './HistoryScrollbar';
import type { useStreamScroll } from './useStreamScroll';
import './floatingScrollNav.css';

// Accessible names for the icon-only controls and paging feedback.
const TOP = 'Jump to top';
const LATEST = 'Jump to latest';
const LOADING = 'Loading activity';
const RETRY = 'Retry';

// Frame the scroll viewport with floating navigation and in-flow recovery feedback.
export function FloatingScrollNav({
  nav,
  busy,
  error,
  viewportId,
  className,
  children,
  footer,
  find,
  notice,
}: {
  /** Visibility and navigation callbacks for this stream. */
  nav: ReturnType<typeof useStreamScroll>;
  /** Whether a page is loading. */
  busy: boolean;
  /** Last page read error. */
  error?: Error;
  /** ID of the controlled scroll viewport. */
  viewportId: string;
  /** Surface-specific styling on the rail's stable region. */
  className: string;
  /** Scrollable content and any viewport-specific empty state. */
  children: ReactNode;
  /** Optional live progress below the scroller and beside the rail. */
  footer?: ReactNode;
  /** Optional non-modal find controls anchored inside the viewport. */
  find?: ReactNode;
  /** Non-blocking feedback when a search anchor disappeared. */
  notice?: string;
}) {
  const loading = useDelayedValue(busy ? LOADING : undefined, { immediateHide: !!error });
  const feedbackClass = nav.feedbackAtTop
    ? 'sf-page-feedback sf-page-feedback-top'
    : 'sf-page-feedback';
  return (
    <div className={`sf-stream-viewport ${className}${find ? ' sf-stream-has-find' : ''}`}>
      {notice && (
        <div role="status" className="sf-memory-jump-notice">
          {notice}
        </div>
      )}
      {error && (
        <div className="sf-page-error" role="alert">
          {error.message}{' '}
          <button type="button" onClick={nav.retry}>
            {RETRY}
          </button>
        </div>
      )}
      <div className="sf-stream-body">
        {children}
        {find}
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
        {!error && loading && (
          <div className={feedbackClass} role="status" aria-label={loading}>
            <LoadingOutlined spin />
          </div>
        )}
      </div>
      {footer}
      {nav.hasScrollbar && (
        <HistoryScrollbar
          subscribeModel={nav.subscribeModel}
          getModelSnapshot={nav.getModelSnapshot}
          readModel={nav.readModel}
          move={nav.move}
          scrollBy={nav.scrollBy}
          jumpTop={nav.jumpTop}
          jumpLatest={nav.jumpLatest}
          viewportId={viewportId}
        />
      )}
    </div>
  );
}
