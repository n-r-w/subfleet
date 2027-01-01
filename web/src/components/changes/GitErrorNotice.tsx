import { CloseOutlined } from '@ant-design/icons';
import { Popover } from 'antd';
import { useEffect, useEffectEvent, useRef, useState, useSyncExternalStore } from 'react';
import { CopyButton } from '../ui/CopyButton';
import { pickerAlign } from '../ui/popupAlign';
import { IconButton } from '../ui/ViewHeader';

/** Viewport width at which the right Inspector switches between docked and overlay layout. */
const desktopBreakpoint = 920;

/** Maximum single-line diagnostic length kept inline without a Details popover. */
const maxInlineLength = 140;

/** Maximum concise cause length appended to a structured prefix on multi-line failures. */
const maxPrefixedCauseLength = 90;

/** Horizontal clearance from the Changes sidebar border when opening to the left on desktop. */
const desktopPopoverOffset: [number, number] = [-14, 0];

/** Vertical clearance below the error banner on narrow and mobile viewports. */
const narrowPopoverOffset: [number, number] = [0, 6];

/** Leading raw CLI transport/output prefixes omitted from a compact prefixed summary. */
const rawCliPrefix = /^(?:To |! |remote:|git |error:|fatal:)/i;

/** Stable user-facing labels for the compact Git error banner and details popover. */
const labels = {
  defaultTitle: 'Git error',
  details: 'Details',
  hideDetails: 'Hide details',
  dismiss: 'Dismiss error',
  dismissTooltip: 'Dismiss',
  closeDetails: 'Close details',
  closeTooltip: 'Close',
  linesSuffix: 'lines',
};

/** Parsed summary and full diagnostic segments for a Changes panel error notice. */
export interface GitErrorDisplay {
  /** Concise summary shown inside the compact inline banner. */
  summary: string;
  /** Full verbatim diagnostic rendered in the details popover when overflowed. */
  detail: string;
  /** Whether the error carries extra lines or length disclosed behind Details. */
  hasDetails: boolean;
  /** Line count of the full diagnostic for multi-line hints. */
  lineCount: number;
}

/** Props for rendering a compact dismissible Git error banner with on-demand details. */
export interface GitErrorNoticeProps {
  /** Action-scoped title shown in the details popover header. */
  title?: string;
  /** Optional structured lead-in kept ahead of the diagnostic summary. */
  prefix?: string;
  /** Original error message or CLI diagnostic to display. */
  message: string;
  /** Dismisses the inline banner when provided. */
  onDismiss?: () => void;
}

/** Subscribes to viewport resizes so popover placement matches docked vs overlay Inspector width. */
function subscribeResize(notify: () => void) {
  window.addEventListener('resize', notify);
  return () => window.removeEventListener('resize', notify);
}

/** Tracks whether the desktop docked layout has room to open details to the left of Changes. */
function useDesktopViewport() {
  return useSyncExternalStore(
    subscribeResize,
    () => typeof window === 'undefined' || window.innerWidth >= desktopBreakpoint,
    () => true,
  );
}

/** Splits an error message into a compact banner summary and verbatim diagnostic payload. */
export function formatGitErrorDisplay(message: string, prefix?: string): GitErrorDisplay {
  const detail = message.trim();
  const lines = detail ? detail.split(/\r?\n/) : [];
  const firstLine = lines.find((line) => line.trim().length > 0)?.trim() ?? '';
  const lineCount = lines.length;
  const combinedInline = prefix
    ? firstLine
      ? `${prefix}: ${firstLine}`
      : `${prefix}.`
    : firstLine;
  const hasDetails = lineCount > 1 || combinedInline.length > maxInlineLength;

  // Keep short errors complete inline; keep raw multi-line stderr behind the Details popover.
  if (!prefix) {
    return {
      summary: firstLine,
      detail,
      hasDetails,
      lineCount,
    };
  }
  if (!hasDetails) {
    return {
      summary: combinedInline,
      detail,
      hasDetails: false,
      lineCount,
    };
  }
  const readableCause =
    firstLine.length > 0 &&
    firstLine.length <= maxPrefixedCauseLength &&
    !rawCliPrefix.test(firstLine);
  return {
    summary: readableCause ? `${prefix}: ${firstLine}` : `${prefix}.`,
    detail,
    hasDetails: true,
    lineCount,
  };
}

/** Renders a compact dismissible Git error banner with an anchored details popover. */
export function GitErrorNotice({ title, prefix, message, onDismiss }: GitErrorNoticeProps) {
  const display = formatGitErrorDisplay(message, prefix);
  const desktop = useDesktopViewport();
  const bannerRef = useRef<HTMLDivElement>(null);
  const popoverRef = useRef<HTMLDivElement>(null);
  const triggerRef = useRef<HTMLButtonElement>(null);
  // Reset open state whenever the diagnostic or desktop/overlay layout mode changes.
  const identity = `${desktop ? 'd' : 'n'}\n${prefix ?? ''}\n${message}`;
  const [openFor, setOpenFor] = useState<string>();
  const open = display.hasDetails && openFor === identity;
  const heading = title ?? labels.defaultTitle;

  const closeAndRestoreFocus = () => {
    setOpenFor(undefined);
    if (triggerRef.current?.isConnected) {
      triggerRef.current.focus({ preventScroll: true });
    }
  };

  // Dismiss the details popover on Escape before the shell handles Escape for floating sidebars.
  const onEscape = useEffectEvent((event: KeyboardEvent) => {
    if (event.key !== 'Escape' || event.defaultPrevented) return;
    // Leave Escape to CopyButton's manual copy fallback modal when open.
    if (document.querySelector('.ant-modal')) return;
    event.preventDefault();
    event.stopPropagation();
    closeAndRestoreFocus();
  });

  // Close the popover when clicking outside both the banner and the portaled dialog.
  const onOutsidePointer = useEffectEvent((event: PointerEvent) => {
    if (!(event.target instanceof Node) || document.querySelector('.ant-modal')) return;
    if (popoverRef.current?.contains(event.target) || bannerRef.current?.contains(event.target)) {
      return;
    }
    setOpenFor(undefined);
  });

  useEffect(() => {
    if (!open) return;
    const keyDown = (event: KeyboardEvent) => onEscape(event);
    const pointerDown = (event: PointerEvent) => onOutsidePointer(event);
    document.addEventListener('keydown', keyDown);
    document.addEventListener('pointerdown', pointerDown);
    return () => {
      document.removeEventListener('keydown', keyDown);
      document.removeEventListener('pointerdown', pointerDown);
    };
  }, [open]);

  // Close the portaled popover if its host banner is hidden (for example when the overlay drawer closes).
  useEffect(() => {
    const banner = bannerRef.current;
    if (!open || !banner || typeof ResizeObserver === 'undefined') return;
    let hadSize = false;
    const observer = new ResizeObserver(([entry]) => {
      const visible = !!entry && (entry.contentRect.width > 0 || entry.contentRect.height > 0);
      if (visible) hadSize = true;
      else if (hadSize) setOpenFor(undefined);
    });
    observer.observe(banner);
    return () => observer.disconnect();
  }, [open]);

  if (!display.summary) return null;

  const handleDismiss = () => {
    setOpenFor(undefined);
    onDismiss?.();
  };

  const banner = (
    <div ref={bannerRef} role="alert" className="sf-git-error-banner">
      <div className="sf-git-error-top">
        <div
          className={
            display.hasDetails
              ? 'sf-git-error-summary'
              : 'sf-git-error-summary sf-git-error-summary-full'
          }
        >
          {display.summary}
        </div>
        {onDismiss && (
          <button
            type="button"
            className="sf-git-error-dismiss"
            aria-label={labels.dismiss}
            title={labels.dismissTooltip}
            onClick={handleDismiss}
          >
            <CloseOutlined aria-hidden />
          </button>
        )}
      </div>
      {display.hasDetails && (
        <div className="sf-git-error-actions">
          <button
            ref={triggerRef}
            type="button"
            className="sf-git-error-details-trigger"
            aria-expanded={open}
            aria-haspopup="dialog"
            onClick={() => setOpenFor(open ? undefined : identity)}
          >
            {open ? labels.hideDetails : labels.details}
          </button>
          {display.lineCount > 1 && (
            <span className="sf-git-error-lines">
              {display.lineCount} {labels.linesSuffix}
            </span>
          )}
        </div>
      )}
    </div>
  );

  if (!display.hasDetails) return banner;

  return (
    <Popover
      trigger={[]}
      open={open}
      placement={desktop ? 'leftTop' : 'bottomLeft'}
      arrow={false}
      align={{
        ...pickerAlign,
        offset: desktop ? desktopPopoverOffset : narrowPopoverOffset,
      }}
      destroyOnHidden
      classNames={{
        root: 'sf-git-error-popover-root',
        container: 'sf-git-error-popover-container',
      }}
      content={
        <div ref={popoverRef} role="dialog" aria-label={heading} className="sf-git-error-popover">
          <div className="sf-git-error-popover-head">
            <strong className="sf-git-error-popover-title">{heading}</strong>
            <div className="sf-git-error-popover-actions">
              <CopyButton text={display.detail} payload />
              <IconButton
                label={labels.closeDetails}
                title={labels.closeTooltip}
                icon={<CloseOutlined aria-hidden />}
                onClick={closeAndRestoreFocus}
              />
            </div>
          </div>
          {prefix && <div className="sf-git-error-popover-lead">{display.summary}</div>}
          <pre className="sf-git-error-popover-pre">{display.detail}</pre>
        </div>
      }
    >
      {banner}
    </Popover>
  );
}
