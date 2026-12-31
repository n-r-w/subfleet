import { Popover } from 'antd';
import { type ButtonHTMLAttributes, Fragment, type Ref, useRef } from 'react';
import type { QuotaDisplayMode, WebQuotaSubscription, WebQuotaWindow } from '../../api/types';
import { useLiveTick } from '../../state/useLiveNow';
import type { QuotaController } from '../../state/useQuota';
import {
  computePacePercent,
  formatQuotaCountdownFull,
  formatQuotaCountdownShort,
} from '../../utils/time';
import { usePopconfirmEscape } from '../ui/usePopconfirmEscape';
import { QuotaPopoverContent } from './QuotaPopoverContent';
import {
  CRITICAL_REMAINING_MAX,
  displayPercent,
  isErrorOnlySubscription,
  isStaleSubscription,
  QUOTA_TITLE,
  toneColor,
  WARNING_REMAINING_MAX,
} from './quotaMetrics';
import './TopBarQuota.css';

/** Stable labels and cues rendered on the TopBar quota trigger strip. */
const COMPACT_FALLBACK_LABEL = 'Quota';
const REFRESH_FAILED_CUE = 'Refresh failed (click for details)';
const STALE_CUE = 'Stale (click for details)';

/** SVG circle radius used by the compact narrow/phone bottleneck gauge. */
const COMPACT_RING_RADIUS = 7.2;

/** Maps remaining capacity share to the semantic text-emphasis class. */
function toneClass(remainingPercent: number): string {
  if (remainingPercent <= CRITICAL_REMAINING_MAX) return 'is-crit';
  if (remainingPercent <= WARNING_REMAINING_MAX) return 'is-warn';
  return '';
}

/** Computes SVG dash metrics for the compact circular bottleneck gauge. */
function circleDash(radius: number, pct: number): { circumference: string; offset: string } {
  const circumference = 2 * Math.PI * radius;
  const clamped = Math.max(0, Math.min(100, pct));
  const offset = circumference - (clamped / 100) * circumference;
  return { circumference: circumference.toFixed(2), offset: offset.toFixed(2) };
}

/** Selects the lowest remaining window across enabled subscriptions, breaking ties by earliest reset. */
function findWorstWindow(
  subscriptions: WebQuotaSubscription[],
): { subscription: WebQuotaSubscription; window: WebQuotaWindow } | null {
  let worst: { subscription: WebQuotaSubscription; window: WebQuotaWindow } | null = null;
  for (const subscription of subscriptions) {
    for (const window of subscription.summary_windows) {
      if (!worst || window.remaining_percent < worst.window.remaining_percent) {
        worst = { subscription, window };
        continue;
      }
      if (window.remaining_percent === worst.window.remaining_percent) {
        const candidateMs = window.reset_at
          ? Date.parse(window.reset_at)
          : Number.POSITIVE_INFINITY;
        const currentMs = worst.window.reset_at
          ? Date.parse(worst.window.reset_at)
          : Number.POSITIVE_INFINITY;
        if (candidateMs < currentMs) {
          worst = { subscription, window };
        }
      }
    }
  }
  return worst;
}

/** Formats the closed TopBar trigger tooltip from bounded summary windows and status cues. */
function buildTriggerTooltip(
  subscriptions: WebQuotaSubscription[],
  mode: QuotaDisplayMode,
  nowMs: number,
): string {
  const modeWord = mode === 'used' ? 'used' : 'remaining';
  return subscriptions
    .map((sub) => {
      if (isErrorOnlySubscription(sub)) {
        return `${sub.name}: ${REFRESH_FAILED_CUE}`;
      }
      const windowsSummary = sub.summary_windows
        .map((win) => {
          const pct = displayPercent(win.remaining_percent, mode);
          const resetMs = win.reset_at ? Date.parse(win.reset_at) - nowMs : Number.NaN;
          const resetFull = Number.isFinite(resetMs) ? formatQuotaCountdownFull(resetMs) : '';
          return `${win.label} ${pct}% ${modeWord}${resetFull ? ` (${resetFull})` : ''}`;
        })
        .join(', ');
      const base = windowsSummary
        ? `${sub.name}: ${windowsSummary}`
        : sub.plan
          ? `${sub.name} · ${sub.plan}`
          : sub.name;
      if (isStaleSubscription(sub)) return `${base} · ${STALE_CUE}`;
      if (sub.has_error) return `${base} · ${REFRESH_FAILED_CUE}`;
      return base;
    })
    .join(' | ');
}

/** Renders one desktop TopBar micro-bar, pace tick, and short/exhausted reset countdown. */
function TopBarWindowRow({
  window: win,
  mode,
  single,
}: {
  /** Summarized quota window for this TopBar row. */
  window: WebQuotaWindow;
  /** Active display orientation. */
  mode: QuotaDisplayMode;
  /** Whether this subscription displays only one vertically centered bar. */
  single: boolean;
}) {
  const now = useLiveTick(Boolean(win.reset_at));
  const msLeft = win.reset_at && now !== undefined ? Date.parse(win.reset_at) - now : Number.NaN;
  const pct = displayPercent(win.remaining_percent, mode);
  const tickPct =
    now !== undefined ? computePacePercent(win.reset_at, win.duration_seconds, now, mode) : null;
  const color = toneColor(win.remaining_percent);
  const exhaustedEmpty = mode === 'remaining' && win.remaining_percent === 0;
  const timeText = Number.isFinite(msLeft)
    ? win.remaining_percent === 0
      ? formatQuotaCountdownFull(msLeft)
      : formatQuotaCountdownShort(msLeft)
    : win.key;

  return (
    <span className={`sf-q-bt-row${single ? ' is-single' : ''}`}>
      <span className={`sf-q-bt-track${exhaustedEmpty ? ' is-exhausted-empty' : ''}`}>
        {pct > 0 && (
          <span className="sf-q-bar-fill" style={{ width: `${pct}%`, background: color }} />
        )}
        {tickPct !== null && <span className="sf-q-pace-tick" style={{ left: `${tickPct}%` }} />}
      </span>
      <span className={`sf-q-bt-time ${toneClass(win.remaining_percent)}`.trim()}>{timeText}</span>
    </span>
  );
}

/** Renders one subscription slot inside the desktop TopBar strip. */
function TopBarSubscriptionItem({
  subscription,
  mode,
}: {
  /** Enabled subscription with summary data or probe error. */
  subscription: WebQuotaSubscription;
  /** Active display orientation. */
  mode: QuotaDisplayMode;
}) {
  if (isErrorOnlySubscription(subscription)) {
    return (
      <span className="sf-q-item is-error-only">
        <span className="sf-q-name">{subscription.short_name}</span>
        <span className="sf-q-stale-mark is-error" aria-hidden="true">
          !
        </span>
      </span>
    );
  }
  const stale = isStaleSubscription(subscription);
  const single = subscription.summary_windows.length === 1;
  return (
    <span className={`sf-q-item${stale ? ' is-stale' : ''}`}>
      <span className="sf-q-name">{subscription.short_name}</span>
      {subscription.summary_windows.length > 0 && (
        <span className="sf-q-bt-stack">
          {subscription.summary_windows.map((win) => (
            <TopBarWindowRow key={win.key} window={win} mode={mode} single={single} />
          ))}
        </span>
      )}
      {subscription.has_error && (
        <span className={stale ? 'sf-q-stale-mark' : 'sf-q-stale-mark is-error'} aria-hidden="true">
          !
        </span>
      )}
    </span>
  );
}

/** Renders the narrow (<920px) bottleneck gauge and phone (<=480px) ring-only icon content. */
function TopBarCompactGauge({
  subscriptions,
  mode,
}: {
  /** Enabled subscriptions with cached data or probe errors. */
  subscriptions: WebQuotaSubscription[];
  /** Active display orientation. */
  mode: QuotaDisplayMode;
}) {
  const worst = findWorstWindow(subscriptions);
  const needsCountdown = Boolean(worst?.window.reset_at && worst.window.remaining_percent === 0);
  const now = useLiveTick(needsCountdown);

  if (!worst) {
    const hasError = subscriptions.some((sub) => sub.has_error);
    if (hasError) {
      return (
        <span className="sf-q-compact-pill">
          <span className="sf-q-stale-mark is-error" aria-hidden="true">
            !
          </span>
          <span className="sf-q-compact-pct" style={{ color: 'var(--sf-q-crit)' }}>
            {COMPACT_FALLBACK_LABEL}
          </span>
        </span>
      );
    }
    return (
      <span className="sf-q-compact-pill">
        <svg width="18" height="18" viewBox="0 0 18 18" aria-hidden="true">
          <circle
            cx="9"
            cy="9"
            r={COMPACT_RING_RADIUS}
            fill="none"
            stroke="var(--sf-q-ok)"
            strokeWidth="2.2"
          />
        </svg>
        <span className="sf-q-compact-pct" style={{ color: 'var(--sf-text-muted)' }}>
          {COMPACT_FALLBACK_LABEL}
        </span>
      </span>
    );
  }

  const { window: worstWindow } = worst;
  const pct = displayPercent(worstWindow.remaining_percent, mode);
  const color = toneColor(worstWindow.remaining_percent);
  const exhaustedEmpty = mode === 'remaining' && worstWindow.remaining_percent === 0;
  const trackStroke = exhaustedEmpty
    ? 'color-mix(in srgb, var(--sf-q-crit) 72%, transparent)'
    : 'var(--sf-q-track)';
  const hasErrorOnly = subscriptions.some(isErrorOnlySubscription);
  const hasStaleOrError = subscriptions.some((sub) => sub.has_error);
  const arc = circleDash(COMPACT_RING_RADIUS, pct);
  const resetMs =
    needsCountdown && worstWindow.reset_at && now !== undefined
      ? Date.parse(worstWindow.reset_at) - now
      : Number.NaN;
  const resetFull = Number.isFinite(resetMs) ? formatQuotaCountdownFull(resetMs) : '';
  const text = resetFull ? `${pct}% · ${resetFull}` : `${pct}%`;

  return (
    <span className="sf-q-compact-pill">
      <svg width="18" height="18" viewBox="0 0 18 18" aria-hidden="true">
        <circle
          cx="9"
          cy="9"
          r={COMPACT_RING_RADIUS}
          fill="none"
          stroke={trackStroke}
          strokeWidth="2.2"
        />
        {exhaustedEmpty && <circle cx="9" cy="9" r="2.2" fill="var(--sf-q-crit)" />}
        {pct > 0 && (
          <circle
            cx="9"
            cy="9"
            r={COMPACT_RING_RADIUS}
            fill="none"
            stroke={color}
            strokeWidth="2.2"
            strokeDasharray={arc.circumference}
            strokeDashoffset={arc.offset}
            strokeLinecap="round"
            transform="rotate(-90 9 9)"
          />
        )}
      </svg>
      {hasStaleOrError && (
        <span className={`sf-q-compact-alert${hasErrorOnly ? ' is-error' : ''}`} aria-hidden="true">
          !
        </span>
      )}
      <span
        className="sf-q-compact-pct"
        style={{
          color:
            worstWindow.remaining_percent <= WARNING_REMAINING_MAX ? color : 'var(--sf-text-muted)',
        }}
      >
        {text}
      </span>
    </span>
  );
}

/** Interactive trigger button carrying the responsive quota strip and live tooltip summary. */
function QuotaTriggerButton({
  ref,
  subscriptions,
  mode,
  open,
  onOpen,
  onClick,
  ...rest
}: Omit<ButtonHTMLAttributes<HTMLButtonElement>, 'children' | 'title' | 'type'> & {
  /** Button element reference for focus restoration and popover anchoring. */
  ref?: Ref<HTMLButtonElement>;
  /** Enabled subscriptions with displayable state. */
  subscriptions: WebQuotaSubscription[];
  /** Active display orientation. */
  mode: QuotaDisplayMode;
  /** Whether the breakdown popover is open. */
  open: boolean;
  /** Explicit open handler compensating for AntD omitting click binding when closed content is hidden. */
  onOpen: () => void;
}) {
  const hasAnyReset = subscriptions.some((sub) =>
    sub.summary_windows.some((win) => Boolean(win.reset_at)),
  );
  const now = useLiveTick(!open && hasAnyReset);
  const tooltip = buildTriggerTooltip(subscriptions, mode, now ?? Date.now());

  return (
    <button
      {...rest}
      ref={ref}
      type="button"
      className="sf-quota-trigger"
      aria-haspopup="dialog"
      aria-expanded={open}
      aria-label={QUOTA_TITLE}
      title={tooltip}
      // AntD Popover skips click binding while content is omitted in the closed state.
      onClick={(event) => {
        onClick?.(event);
        if (!open) onOpen();
      }}
    >
      <span className="sf-q-full">
        {subscriptions.map((sub, idx) => (
          <Fragment key={sub.id}>
            {idx > 0 && <span className="sf-q-sep" aria-hidden="true" />}
            <TopBarSubscriptionItem subscription={sub} mode={mode} />
          </Fragment>
        ))}
      </span>
      <TopBarCompactGauge subscriptions={subscriptions} mode={mode} />
    </button>
  );
}

/** Props for the TopBar subscription quota strip and unified breakdown popover. */
export interface TopBarQuotaProps {
  /** Shared quota state and actions owned by MonitorShell. */
  quota: QuotaController;
}

/** Renders the responsive TopBar quota strip and unified per-group breakdown popover. */
export function TopBarQuota({ quota }: TopBarQuotaProps) {
  const triggerRef = useRef<HTMLButtonElement>(null);

  const visible = quota.live && quota.visibleSubscriptions.length > 0;
  const open = visible && quota.popoverOpen;

  function handleOpenChange(next: boolean) {
    quota.setPopoverOpen(next);
    if (!next) triggerRef.current?.focus();
  }

  usePopconfirmEscape(open, () => handleOpenChange(false));

  if (!visible) return null;

  return (
    <>
      <span className="sf-view-header-divider" aria-hidden="true" />
      <Popover
        fresh
        trigger="click"
        placement="bottomLeft"
        align={{ overflow: { adjustX: false, shiftX: true, adjustY: true } }}
        arrow={false}
        open={open}
        onOpenChange={handleOpenChange}
        destroyOnHidden
        classNames={{
          root: 'sf-quota-popover-root',
          container: 'sf-quota-popover-container',
        }}
        content={open && <QuotaPopoverContent quota={quota} />}
      >
        <QuotaTriggerButton
          ref={triggerRef}
          subscriptions={quota.visibleSubscriptions}
          mode={quota.displayMode}
          open={open}
          onOpen={() => handleOpenChange(true)}
        />
      </Popover>
    </>
  );
}
