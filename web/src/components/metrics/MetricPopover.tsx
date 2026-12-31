import { Popover } from 'antd';
import {
  type MouseEvent,
  type ReactNode,
  type RefObject,
  useCallback,
  useEffect,
  useRef,
  useState,
} from 'react';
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

// Stops clicks on metric triggers and portaled popovers from activating parent cards.
function stopClickPropagation(event: MouseEvent) {
  event.stopPropagation();
}

/** Shared hook returning AntD popover props, trigger handlers, and pin state for hover/touch overlays. */
export function usePinnedPopover(
  triggerRef: RefObject<HTMLElement | null>,
  popoverRef: RefObject<HTMLElement | null>,
  nestedRef?: RefObject<HTMLElement | null>,
  nestedOpen = false,
  setNestedOpen?: (open: boolean) => void,
) {
  const [open, setOpen] = useState(false);
  const [hoverCapable, setHoverCapable] = useState(true);
  const keepOpen = useRef(false);

  // Non-touch pointer re-entry restores standard hover-leave dismissal.
  const onPointerEnter = useCallback(({ pointerType }: Pick<PointerEvent, 'pointerType'>) => {
    if (pointerType !== 'touch') keepOpen.current = false;
  }, []);

  useEffect(() => {
    const media = window.matchMedia?.(hoverQuery);
    if (!media) return;
    const updateHover = ({ matches }: MediaQueryList | MediaQueryListEvent) =>
      setHoverCapable(matches);
    updateHover(media);
    media.addEventListener('change', updateHover);
    return () => media.removeEventListener('change', updateHover);
  }, []);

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
    document.addEventListener('pointerdown', dismissOutside, true);
    popup?.addEventListener('pointerenter', onPointerEnter);
    return () => {
      document.removeEventListener('pointerdown', dismissOutside, true);
      popup?.removeEventListener('pointerenter', onPointerEnter);
    };
  }, [open, nestedOpen, nestedRef, setNestedOpen, popoverRef, onPointerEnter, triggerRef]);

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
      onPointerEnter,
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

  return (
    <>
      {surface === 'header' && metricsSeparator}
      <Popover
        fresh
        {...popoverProps}
        placement={surface === 'header' ? 'bottomRight' : 'topRight'}
        classNames={{ root: metricPopoverRootClass }}
        title={
          /* biome-ignore lint/a11y/useKeyWithClickEvents: Stops portaled click bubbling into enclosing clickable cards. */
          /* biome-ignore lint/a11y/noStaticElementInteractions: Read-only popover heading isolates pointer clicks from parent cards. */
          <div ref={popoverRef} onClick={stopClickPropagation}>
            {title}
          </div>
        }
        content={
          /* biome-ignore lint/a11y/useKeyWithClickEvents: Stops portaled click bubbling into enclosing clickable cards. */
          /* biome-ignore lint/a11y/noStaticElementInteractions: Read-only popover body isolates pointer clicks from parent cards. */
          <div className="sf-metrics-body" onClick={stopClickPropagation}>
            {content}
          </div>
        }
      >
        {/* biome-ignore lint/a11y/useKeyWithClickEvents: Non-focusable read-only indicator stops pointer clicks from activating parent cards. */}
        {/* biome-ignore lint/a11y/noStaticElementInteractions: Non-focusable read-only indicator uses click isolation only for clickable cards. */}
        {/* biome-ignore lint/a11y/useAriaPropsSupportedByRole: Read-only indicator exposes an accessible summary without button semantics. */}
        <span
          ref={triggerRef}
          className={meter ? 'sf-subagent-ctx' : 'sf-session-usage'}
          role={meter ? 'meter' : undefined}
          aria-label={meter ? title : label}
          aria-valuemin={meter ? 0 : undefined}
          aria-valuemax={meter ? 100 : undefined}
          aria-valuenow={meter?.clampedPct}
          aria-valuetext={meter?.detail}
          data-tone={meter?.tone}
          data-surface={surface}
          data-metrics-trigger="true"
          onClick={stopClickPropagation}
          {...triggerHandlers}
        >
          {children}
        </span>
      </Popover>
    </>
  );
}
