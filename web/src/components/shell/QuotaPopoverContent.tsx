import { ReloadOutlined } from '@ant-design/icons';
import { Button } from 'antd';
import { useEffect, useRef } from 'react';
import type { QuotaDisplayMode, WebQuotaSubscription, WebQuotaWindow } from '../../api/types';
import { useLiveTick } from '../../state/useLiveNow';
import type { QuotaController } from '../../state/useQuota';
import {
  computePacePercent,
  formatFullCalendarDateTime,
  formatQuotaCountdownFull,
  formatQuotaCredits,
  formatTime,
} from '../../utils/time';
import { IconButton } from '../ui/ViewHeader';
import {
  displayPercent,
  isStaleSubscription,
  QUOTA_TITLE,
  toneColor,
  WARNING_REMAINING_MAX,
} from './quotaMetrics';
import './QuotaPopoverContent.css';

/** Stable labels and diagnostics rendered inside the quota breakdown popover. */
const QUOTA_MODE_GROUP_LABEL = 'Quota display mode';
const MODE_REMAINING_LABEL = 'Remaining';
const MODE_USED_LABEL = 'Used';
const MODE_REMAINING_TITLE = 'Show remaining quota';
const MODE_USED_TITLE = 'Show used quota';
const REFRESH_LABEL = 'Refresh quotas';
const RETRY_LABEL = 'Retry';
const UPDATED_PREFIX = 'Updated ';
const STALE_PREFIX = 'Stale · ';
const UNUSED_RESET_DASH = '—';
const GENERIC_PROBE_ERROR = 'Refresh failed.';
const LOADING_ERROR_DETAIL = 'Loading error details…';

/** Renders one aligned breakdown row with bar, pace tick, tabular percentage, and reset countdown. */
function PopoverWindowRow({
  window: win,
  mode,
}: {
  /** Quota window rendered inside a popover group section. */
  window: WebQuotaWindow;
  /** Active display orientation. */
  mode: QuotaDisplayMode;
}) {
  const now = useLiveTick(Boolean(win.reset_at));
  const msLeft = win.reset_at && now !== undefined ? Date.parse(win.reset_at) - now : Number.NaN;
  const pct = displayPercent(win.remaining_percent, mode);
  const tickPct =
    now !== undefined ? computePacePercent(win.reset_at, win.duration_seconds, now, mode) : null;
  const color = toneColor(win.remaining_percent);
  const exhaustedEmpty = mode === 'remaining' && win.remaining_percent === 0;
  const resetFull = Number.isFinite(msLeft) ? formatQuotaCountdownFull(msLeft) : '';
  const resetAtLabel = win.reset_at ? formatFullCalendarDateTime(win.reset_at) : '';
  const modeWord = mode === 'used' ? 'used' : 'remaining';
  const paceNote =
    tickPct !== null
      ? mode === 'used'
        ? ` · ${tickPct}% of window elapsed`
        : ` · ${tickPct}% of window left`
      : '';
  const tooltip = resetAtLabel
    ? `${pct}% ${modeWord} · Resets ${resetAtLabel} (${resetFull} left)${paceNote}`
    : `${pct}% ${modeWord}`;

  return (
    <div className="sf-qp-row" title={tooltip}>
      <span className="sf-qp-win">{win.label}</span>
      <span className={`sf-qp-track${exhaustedEmpty ? ' is-exhausted-empty' : ''}`}>
        {pct > 0 && <span className="sf-qp-fill" style={{ width: `${pct}%`, background: color }} />}
        {tickPct !== null && <span className="sf-qp-tick" style={{ left: `${tickPct}%` }} />}
      </span>
      <span
        className="sf-qp-pct"
        style={{
          color: win.remaining_percent <= WARNING_REMAINING_MAX ? color : 'var(--sf-text)',
        }}
      >
        {pct}%
      </span>
      <span className={`sf-qp-reset${win.remaining_percent === 0 ? ' is-crit' : ''}`}>
        {resetFull || UNUSED_RESET_DASH}
      </span>
    </div>
  );
}

/** Renders one subscription section inside the breakdown popover. */
function PopoverSubscriptionSection({
  subscription,
  mode,
  detailLoading,
}: {
  /** Enabled subscription displayed inside the popover. */
  subscription: WebQuotaSubscription;
  /** Active display orientation. */
  mode: QuotaDisplayMode;
  /** Whether initial full detail is still loading. */
  detailLoading: boolean;
}) {
  const stale = isStaleSubscription(subscription);
  const groups = subscription.groups;
  const showGroupHeadings = (groups?.length ?? 0) > 1;
  const creditText = subscription.credits ? formatQuotaCredits(subscription.credits) : '';
  const errorText = subscription.has_error
    ? (subscription.error ?? (detailLoading ? LOADING_ERROR_DETAIL : GENERIC_PROBE_ERROR))
    : null;

  return (
    <section className="sf-qp-provider">
      <div className="sf-qp-provider-head">
        <span className="sf-qp-provider-title">
          {subscription.name}
          {subscription.plan && <span className="sf-qp-plan">· {subscription.plan}</span>}
        </span>
        {stale && subscription.updated_at && (
          <span
            className="sf-qp-stale-tag"
            title={formatFullCalendarDateTime(subscription.updated_at)}
          >
            {STALE_PREFIX}
            {formatTime(subscription.updated_at)}
          </span>
        )}
      </div>

      {groups !== undefined
        ? groups.map((group, idx) => (
            <div key={group.name || `group-${idx}`} className="sf-qp-group">
              {showGroupHeadings && group.name && (
                <div className="sf-qp-group-name" title={group.description}>
                  {group.name}
                </div>
              )}
              {group.windows.map((win) => (
                <PopoverWindowRow key={win.key} window={win} mode={mode} />
              ))}
            </div>
          ))
        : subscription.summary_windows.length > 0 && (
            <div className="sf-qp-group">
              {subscription.summary_windows.map((win) => (
                <PopoverWindowRow key={win.key} window={win} mode={mode} />
              ))}
            </div>
          )}

      {creditText && <div className="sf-qp-meta">{creditText}</div>}
      {errorText && (
        <div className="sf-qp-error" role="alert">
          {errorText}
        </div>
      )}
    </section>
  );
}

/** Props for the unified subscription quota breakdown popover body. */
export interface QuotaPopoverContentProps {
  /** Shared quota state and actions owned by MonitorShell. */
  quota: QuotaController;
}

/** Renders the unified single-level breakdown popover dialog for subscription quotas. */
export function QuotaPopoverContent({ quota }: QuotaPopoverContentProps) {
  const dialogRef = useRef<HTMLDivElement>(null);
  const hasAnyWindows = quota.visibleSubscriptions.some(
    (sub) =>
      sub.summary_windows.length > 0 || (sub.groups?.some((g) => g.windows.length > 0) ?? false),
  );

  // Move focus into the portaled dialog once on mount without stealing focus during live updates.
  useEffect(() => {
    const frame = requestAnimationFrame(() => {
      const dialog = dialogRef.current;
      if (!dialog || dialog.contains(document.activeElement)) return;
      dialog.focus({ preventScroll: true });
    });
    return () => cancelAnimationFrame(frame);
  }, []);

  return (
    <div
      ref={dialogRef}
      tabIndex={-1}
      className="sf-quota-popover"
      role="dialog"
      aria-label={QUOTA_TITLE}
    >
      <div className="sf-qp-head">
        <div className="sf-qp-head-left">
          <span className="sf-qp-title">{QUOTA_TITLE}</span>
          {quota.updatedAt && (
            <span className="sf-qp-updated" title={formatFullCalendarDateTime(quota.updatedAt)}>
              {UPDATED_PREFIX}
              {formatTime(quota.updatedAt)}
            </span>
          )}
        </div>
        <div className="sf-qp-head-right">
          <fieldset className="sf-qp-mode" aria-label={QUOTA_MODE_GROUP_LABEL}>
            <button
              type="button"
              className="sf-qp-mode-btn"
              aria-pressed={quota.displayMode === 'remaining'}
              title={MODE_REMAINING_TITLE}
              disabled={!hasAnyWindows}
              onClick={() => quota.setDisplayMode('remaining')}
            >
              {MODE_REMAINING_LABEL}
            </button>
            <button
              type="button"
              className="sf-qp-mode-btn"
              aria-pressed={quota.displayMode === 'used'}
              title={MODE_USED_TITLE}
              disabled={!hasAnyWindows}
              onClick={() => quota.setDisplayMode('used')}
            >
              {MODE_USED_LABEL}
            </button>
          </fieldset>
          <IconButton
            className="sf-qp-refresh"
            icon={<ReloadOutlined spin={quota.refreshing} />}
            label={REFRESH_LABEL}
            disabled={quota.refreshing || !quota.live}
            onClick={quota.refresh}
          />
        </div>
      </div>

      <div className="sf-qp-body">
        {quota.detailError && (
          <div className="sf-qp-banner-wrap">
            <div className="sf-qp-error sf-qp-inline-error" role="alert">
              <span>{quota.detailError}</span>
              <Button size="small" onClick={quota.retryDetail}>
                {RETRY_LABEL}
              </Button>
            </div>
          </div>
        )}
        {quota.saveError && (
          <div className="sf-qp-banner-wrap">
            <div className="sf-qp-error" role="alert">
              {quota.saveError}
            </div>
          </div>
        )}
        {quota.refreshError && (
          <div className="sf-qp-banner-wrap">
            <div className="sf-qp-error" role="alert">
              {quota.refreshError}
            </div>
          </div>
        )}
        {quota.visibleSubscriptions.map((sub) => (
          <PopoverSubscriptionSection
            key={sub.id}
            subscription={sub}
            mode={quota.displayMode}
            detailLoading={quota.detailLoading}
          />
        ))}
      </div>
    </div>
  );
}
