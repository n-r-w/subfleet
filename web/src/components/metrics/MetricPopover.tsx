import { Popover } from 'antd';
import { type ReactNode, type RefObject, useEffect, useRef, useState } from 'react';
import { type ContextUsageDisplay, contextWindowTitle, sessionUsageTitle } from './metricsFormat';
import './session-metrics.css';

// Hover triggering applies only when the primary pointer supports hover.
const hoverQuery = '(hover: hover)';
// AntD popover container selector used for hover re-entry and outside-click detection.
const popoverSelector = '.ant-popover';

/** Popover root class shared across read-only session metric indicators. */
export const metricPopoverRootClass = 'sf-metrics-popover';

/** Shared inline middle-dot separator rendered between adjacent metric indicators. */
export const metricsSeparator = (
  <span className="sf-metrics-sep" aria-hidden="true">
    {' · '}
  </span>
);

/** Surface variants supported by read-only session metric indicators. */
export type MetricSurface = 'composer' | 'header' | 'card' | 'bar';

/** Shared hook returning AntD popover props, trigger handlers, and pin state for hover/touch overlays. */
export function usePinnedPopover(
  triggerRef: RefObject<HTMLElement | null>,
  popoverRef: RefObject<HTMLElement | null>,
  nestedRef?: RefObject<HTMLElement | null>,
  nestedOpen = false,
  setNestedOpen?: (open: boolean) => void,
) {
  const [open, setOpen] = useState(false);
  const keepOpen = useRef(false);
  const hoverCapable = window.matchMedia?.(hoverQuery)?.matches !== false;

  // Non-touch pointer re-entry restores standard hover-leave dismissal.
  const clearHoverPin = ({ pointerType }: Pick<PointerEvent, 'pointerType'>) => {
    if (pointerType !== 'touch') keepOpen.current = false;
  };

  useEffect(() => {
    if (!open && !nestedOpen) return;
    const getPopup = () => popoverRef.current?.closest<HTMLElement>(popoverSelector);
    const popup = getPopup();
    // Dismiss pinned popovers only on pointerdowns outside the trigger, popover, and optional nested confirmation.
    function dismissOutside({ target, pointerType }: PointerEvent) {
      if (!(target instanceof Node)) return;
      if (nestedRef?.current?.closest('.ant-popconfirm')?.contains(target)) return;
      const inTrigger = triggerRef.current?.contains(target);
      if (getPopup()?.contains(target) || inTrigger) {
        if (open && (pointerType !== 'touch' || inTrigger)) keepOpen.current = false;
        return;
      }
      keepOpen.current = false;
      setNestedOpen?.(false);
      setOpen(false);
    }
    const onPopupEnter = ({ pointerType }: PointerEvent) => {
      if (pointerType !== 'touch') keepOpen.current = false;
    };
    document.addEventListener('pointerdown', dismissOutside, true);
    popup?.addEventListener('pointerenter', onPopupEnter);
    return () => {
      document.removeEventListener('pointerdown', dismissOutside, true);
      popup?.removeEventListener('pointerenter', onPopupEnter);
    };
  }, [open, nestedOpen, nestedRef, setNestedOpen, popoverRef, triggerRef]);

  return [
    {
      trigger: hoverCapable ? (['hover', 'click'] as ('hover' | 'click')[]) : ('click' as const),
      open: open || nestedOpen,
      // Ignores hover dismissal while pinned by touch or while a nested confirmation is open.
      onOpenChange: (next: boolean) => {
        if (!next && (nestedOpen || keepOpen.current)) return;
        setOpen(next);
      },
    },
    {
      // Pins touch-initiated opens so compatibility mouse-leave does not close the popover immediately.
      onPointerDown: ({ pointerType }: Pick<PointerEvent, 'pointerType'>) => {
        if (pointerType === 'touch' && !open && !nestedOpen) keepOpen.current = true;
      },
      onPointerEnter: clearHoverPin,
    },
    setOpen,
    keepOpen,
  ] as const;
}

/** Props for the shared hover/tap read-only metric popover wrapper. */
export interface MetricPopoverProps {
  /** Surface determining popover placement, header separator, and trigger data attribute. */
  surface: MetricSurface;
  /** Read-only popover body content. */
  content: ReactNode;
  /** Accessible summary label for non-meter cumulative usage triggers. */
  label?: string;
  /** Context meter display model applying meter ARIA attributes, heading, and severity tone. */
  meter?: ContextUsageDisplay;
  /** Inline trigger content displayed on the surface. */
  children: ReactNode;
}

/** Renders a read-only metric indicator with hover, touch-pinned tap, and click-isolated popover behavior. */
export function MetricPopover({ surface, content, label, meter, children }: MetricPopoverProps) {
  const triggerRef = useRef<HTMLSpanElement>(null);
  const popoverRef = useRef<HTMLDivElement>(null);
  const [popoverProps, triggerHandlers] = usePinnedPopover(triggerRef, popoverRef);
  const title = meter ? contextWindowTitle : sessionUsageTitle;

  const popover = (
    <Popover
      fresh
      {...popoverProps}
      placement={surface === 'header' ? 'bottomRight' : 'topRight'}
      classNames={{ root: metricPopoverRootClass }}
      title={title}
      content={
        <div ref={popoverRef} className="sf-metrics-body">
          {content}
        </div>
      }
    >
      <span
        ref={triggerRef}
        className={meter ? 'sf-subagent-ctx' : 'sf-session-usage'}
        data-surface={surface}
        {...triggerHandlers}
        {...(meter && {
          role: 'meter' as const,
          'aria-label': title,
          'aria-valuemin': 0,
          'aria-valuemax': 100,
          'aria-valuenow': meter.clampedPct,
          'aria-valuetext': meter.detail,
          'data-tone': meter.tone,
        })}
      >
        {meter ? (
          children
        ) : (
          <>
            <span className="sf-sr-only">{label}</span>
            <span aria-hidden="true">{children}</span>
          </>
        )}
      </span>
    </Popover>
  );

  // Compose the indicator once, keeping folded meter usage outside the meter and surface wrappers conditional.
  const item = (
    <>
      {surface === 'header' && metricsSeparator}
      {popover}
      {meter && label && <span className="sf-sr-only">{label}</span>}
    </>
  );

  if (surface === 'bar') return <span className="sf-archived-metrics">{item}</span>;
  if (surface === 'header' && !meter) return <span className="sf-header-usage">{item}</span>;
  return item;
}
