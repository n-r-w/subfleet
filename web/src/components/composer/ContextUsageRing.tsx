import { CompressOutlined } from '@ant-design/icons';
import { Popconfirm, Popover, type TooltipRef } from 'antd';
import { useRef, useState } from 'react';
import type { Chat, WebSessionUsage } from '../../api/types';
import { metricPopoverRootClass, usePinnedPopover } from '../metrics/MetricPopover';
import {
  contextWindowTitle,
  formatContextUsage,
  formatExactTokens,
  formatSessionUsage,
  sessionUsageTitle,
} from '../metrics/metricsFormat';
import { SessionUsageBreakdown } from '../metrics/SessionUsageSummary';
import { usePopconfirmEscape } from '../ui/usePopconfirmEscape';
import { IconButton } from '../ui/ViewHeader';
import composerStyles from './Composer.module.css';

// Shared labels keep context window details consistent across managed chats.
const unknownMark = '–';
const unknownNote = 'Updates after next reply';

// The pointer trigger and confirmation use the same copy in every chat state.
const compactLabel = 'Compact context';
const confirmTitle = 'Compact context?';
const confirmDescription = 'The assistant may forget some details.';
const confirmLabel = 'Compact';
const cancelLabel = 'Cancel';

// Usage is independent of compaction capability and of in-flight admission.
interface Props {
  /** Latest backend estimate. */
  usage: NonNullable<Chat['context_usage']>;
  /** Latest reported cumulative token usage and cost for the session, if available. */
  sessionUsage?: WebSessionUsage;
  /** Whether to show the compaction control. */
  compactSupported: boolean;
  /** Whether a new compaction can be requested now. */
  canCompact: boolean;
  /** Requests compaction after pointer confirmation. */
  onCompact: () => void;
}

// Shows the last reported footprint without taking focus away from the editor on hover.
export function ContextUsageRing({
  usage,
  sessionUsage,
  compactSupported,
  canCompact,
  onCompact,
}: Props) {
  const [confirmOpen, setConfirmOpen] = useState(false);
  const ringRef = useRef<HTMLSpanElement>(null);
  const headerRef = useRef<HTMLDivElement>(null);
  const confirmRef = useRef<HTMLSpanElement>(null);
  const confirmation = useRef<TooltipRef>(null);
  const cancel = useRef<HTMLButtonElement>(null);
  const cancelProps = { autoFocus: true, ref: cancel };
  const [popoverProps, triggerHandlers, setPopoverOpen, keepOpenOnLeave] = usePinnedPopover(
    ringRef,
    headerRef,
    confirmRef,
    confirmOpen,
    setConfirmOpen,
  );
  // Dismissing the portaled Popconfirm under the pointer leaves the outer Popover
  // unhovered and fires its mouse-leave close; pin it until re-entry or click-away.
  function pinUntilReentry() {
    const popup = headerRef.current?.closest('.ant-popover');
    if (!popup?.matches(':hover') && !ringRef.current?.matches(':hover')) {
      keepOpenOnLeave.current = true;
    }
  }
  // A confirmation cannot outlive the availability it was opened against.
  if (!canCompact && confirmOpen) setConfirmOpen(false);
  usePopconfirmEscape(confirmOpen, () => {
    pinUntilReentry();
    setConfirmOpen(false);
    confirmation.current?.nativeElement?.focus();
  });
  const formatted = formatContextUsage(usage);
  const cumulative = formatSessionUsage(sessionUsage);
  const known = formatted !== undefined;
  const percent = formatted?.clampedPct ?? 0;
  const tone = formatted?.toneColor ?? 'var(--sf-accent)';
  const label = known ? `${percent}%` : unknownMark;
  const detail = formatted
    ? formatted.detail
    : `${unknownMark}/${formatExactTokens(usage.limit_tokens)}`;
  const valueText = known ? detail : `${detail} · ${unknownNote}`;
  // Keep the nested portal in sync when both popovers close in the same render.
  return (
    <Popover
      fresh
      placement="topRight"
      classNames={{ root: metricPopoverRootClass }}
      {...popoverProps}
      title={
        <div className={composerStyles.contextHeader} ref={headerRef}>
          <span>{contextWindowTitle}</span>
          {compactSupported && (
            <Popconfirm
              ref={confirmation}
              placement="topRight"
              open={confirmOpen}
              disabled={!canCompact}
              onOpenChange={setConfirmOpen}
              title={<span ref={confirmRef}>{confirmTitle}</span>}
              description={confirmDescription}
              okText={confirmLabel}
              cancelText={cancelLabel}
              cancelButtonProps={cancelProps}
              afterOpenChange={(open) => {
                // AntD retains the portal after closing, so refocus on each open.
                if (open) cancel.current?.focus();
              }}
              onCancel={pinUntilReentry}
              onConfirm={() => {
                keepOpenOnLeave.current = false;
                setConfirmOpen(false);
                setPopoverOpen(false);
                onCompact();
              }}
            >
              <IconButton
                label={compactLabel}
                icon={<CompressOutlined />}
                disabled={!canCompact}
                data-open={confirmOpen || undefined}
              />
            </Popconfirm>
          )}
        </div>
      }
      content={
        <div className="sf-metrics-body">
          <div>{detail}</div>
          {!known && <div className={composerStyles.contextNote}>{unknownNote}</div>}
          <div className="sf-context-track" aria-hidden="true">
            <div style={{ background: tone, width: `${percent}%` }} />
          </div>
          {cumulative && (
            <section>
              <strong>{sessionUsageTitle}</strong>
              <SessionUsageBreakdown rows={cumulative.rows} />
            </section>
          )}
        </div>
      }
    >
      <span className={composerStyles.contextRing} ref={ringRef} {...triggerHandlers}>
        <meter
          aria-label={contextWindowTitle}
          value={percent}
          min={0}
          max={100}
          aria-valuetext={valueText}
        />
        {cumulative && <span className="sf-sr-only">{cumulative.ariaLabel}</span>}
        <svg viewBox="0 0 26 26" aria-hidden="true" fill="none" strokeWidth="2">
          <circle cx="13" cy="13" r="12" stroke="var(--sf-border)" />
          {known && (
            <circle
              cx="13"
              cy="13"
              r="12"
              stroke={tone}
              pathLength="100"
              strokeDasharray={`${percent} 100`}
              transform="rotate(-90 13 13)"
            />
          )}
        </svg>
        <span
          aria-hidden="true"
          className={
            !known
              ? composerStyles.contextUnknown
              : percent === 100
                ? composerStyles.contextFull
                : undefined
          }
        >
          {label}
        </span>
      </span>
    </Popover>
  );
}
