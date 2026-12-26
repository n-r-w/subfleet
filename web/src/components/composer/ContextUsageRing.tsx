import { CompressOutlined } from '@ant-design/icons';
import { Popconfirm, Popover, type TooltipRef } from 'antd';
import { useCallback, useEffect, useRef, useState } from 'react';
import type { Chat } from '../../api/types';
import { usePopconfirmEscape } from '../ui/usePopconfirmEscape';
import { IconButton } from '../ui/ViewHeader';

// Shared labels and grouping keep counts stable across browser locales.
const title = 'Context window';
const unknownMark = '–';
const unknownNote = 'Updates after next reply';
const counts = new Intl.NumberFormat('en-US');

// Hover triggering is useful only when the primary input supports it.
const hoverQuery = '(hover: hover)';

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
  /** Whether to show the compaction control. */
  compactSupported: boolean;
  /** Whether a new compaction can be requested now. */
  canCompact: boolean;
  /** Requests compaction after pointer confirmation. */
  onCompact: () => void;
}

// Shows the last reported footprint without taking focus away from the editor on hover.
export function ContextUsageRing({ usage, compactSupported, canCompact, onCompact }: Props) {
  const [popoverOpen, setPopoverOpen] = useState(false);
  const [confirmOpen, setConfirmOpen] = useState(false);
  const [hoverCapable, setHoverCapable] = useState(true);
  const ringRef = useRef<HTMLSpanElement>(null);
  const headerRef = useRef<HTMLDivElement>(null);
  const confirmRef = useRef<HTMLSpanElement>(null);
  const keepOpenOnLeave = useRef(false);
  const confirmation = useRef<TooltipRef>(null);
  const cancel = useRef<HTMLButtonElement>(null);
  const cancelProps = { autoFocus: true, ref: cancel };
  // Dismissing the portaled Popconfirm under the pointer leaves the outer Popover
  // unhovered and fires its mouse-leave close; pin it until re-entry or click-away.
  function pinUntilReentry() {
    const popup = headerRef.current?.closest('.ant-popover');
    if (!popup?.matches(':hover') && !ringRef.current?.matches(':hover')) {
      keepOpenOnLeave.current = true;
    }
  }
  // Non-touch re-entry restores normal hover-leave dismissal.
  const releasePin = useCallback(({ pointerType }: Pick<PointerEvent, 'pointerType'>) => {
    if (pointerType !== 'touch') keepOpenOnLeave.current = false;
  }, []);
  // A confirmation cannot outlive the availability it was opened against.
  if (!canCompact && confirmOpen) setConfirmOpen(false);
  usePopconfirmEscape(confirmOpen, () => {
    pinUntilReentry();
    setConfirmOpen(false);
    confirmation.current?.nativeElement?.focus();
  });
  useEffect(() => {
    const media = window.matchMedia?.(hoverQuery);
    if (!media) return;
    function updateHover({ matches }: MediaQueryList | MediaQueryListEvent) {
      setHoverCapable(matches);
    }
    updateHover(media);
    media.addEventListener('change', updateHover);
    return () => media.removeEventListener('change', updateHover);
  }, []);
  useEffect(() => {
    if (!popoverOpen && !confirmOpen) return;
    const popup = headerRef.current?.closest<HTMLElement>('.ant-popover');
    // AntD reports a visibility change without its cause. Only a pointer outside both
    // portaled surfaces and the ring should dismiss the usage detail as well.
    function dismissOutside({ target, pointerType }: PointerEvent) {
      if (!(target instanceof Node)) return;
      if (confirmRef.current?.closest('.ant-popconfirm')?.contains(target)) return;
      if (
        headerRef.current?.closest('.ant-popover')?.contains(target) ||
        ringRef.current?.contains(target)
      ) {
        if (popoverOpen && (pointerType !== 'touch' || ringRef.current?.contains(target))) {
          keepOpenOnLeave.current = false;
        }
        return;
      }
      keepOpenOnLeave.current = false;
      setConfirmOpen(false);
      setPopoverOpen(false);
    }
    document.addEventListener('pointerdown', dismissOutside, true);
    popup?.addEventListener('pointerenter', releasePin);
    return () => {
      document.removeEventListener('pointerdown', dismissOutside, true);
      popup?.removeEventListener('pointerenter', releasePin);
    };
  }, [popoverOpen, confirmOpen, releasePin]);
  const used = usage.used_tokens;
  const known = used !== undefined;
  const actual = known ? Math.round((100 * used) / usage.limit_tokens) : 0;
  const percent = known ? Math.min(100, actual) : 0;
  const tone =
    percent >= 90
      ? 'var(--sf-err-border)'
      : percent >= 70
        ? 'var(--sf-hl-warning)'
        : 'var(--sf-accent)';
  const label = known ? `${percent}%` : unknownMark;
  const limit = counts.format(usage.limit_tokens);
  const detail = known ? `${counts.format(used)}/${limit} (${actual}%)` : `${unknownMark}/${limit}`;
  const valueText = known ? detail : `${detail} · ${unknownNote}`;
  // Keep the nested portal in sync when both popovers close in the same render.
  return (
    <Popover
      fresh
      trigger={hoverCapable ? ['hover', 'click'] : 'click'}
      open={popoverOpen || confirmOpen}
      onOpenChange={(open) => {
        // Ignore hover dismissal during confirmation or while pinned after touch or Cancel.
        if (!open && (confirmOpen || keepOpenOnLeave.current)) return;
        setPopoverOpen(open);
      }}
      title={
        <div className="sf-context-header" ref={headerRef}>
          <span>{title}</span>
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
        <>
          <div>{detail}</div>
          {!known && <div className="sf-context-note">{unknownNote}</div>}
          <div className="sf-context-track" aria-hidden="true">
            <div style={{ background: tone, width: `${percent}%` }} />
          </div>
        </>
      }
    >
      <span
        className="sf-context-ring"
        ref={ringRef}
        onPointerDown={(event) => {
          // A compatibility mouse leave must not immediately undo a touch open.
          if (event.pointerType === 'touch' && !popoverOpen && !confirmOpen) {
            keepOpenOnLeave.current = true;
          }
        }}
        onPointerEnter={releasePin}
      >
        <meter aria-label={title} value={percent} min={0} max={100} aria-valuetext={valueText} />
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
            !known ? 'sf-context-unknown' : percent === 100 ? 'sf-context-full' : undefined
          }
        >
          {label}
        </span>
      </span>
    </Popover>
  );
}
