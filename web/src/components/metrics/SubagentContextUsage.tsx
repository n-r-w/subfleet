import { Popover } from 'antd';
import { type MouseEvent, useCallback, useEffect, useRef, useState } from 'react';
import type { WebContextUsage } from '../../api/types';
import { formatContextUsage } from './metricsFormat';
import './session-metrics.css';

// Stable UI label, media query, and popover root class for subagent context meters.
const contextWindowTitle = 'Context window';
const hoverQuery = '(hover: hover)';
const popoverRootClass = 'sf-subagent-ctx-popover';

// Stops clicks on the trigger and portaled popover from bubbling into clickable parent cards.
function stopClickPropagation(event: MouseEvent) {
  event.stopPropagation();
}

/** Props for the compact read-only subagent context window indicator. */
export interface SubagentContextUsageProps {
  /** Latest reported context window usage for the subagent, if available. */
  usage?: WebContextUsage;
  /** Surface where the indicator is rendered. */
  surface: 'header' | 'card';
}

/** Renders a compact read-only context window ring and percentage with a detail popover. */
export function SubagentContextUsage({ usage, surface }: SubagentContextUsageProps) {
  const [popoverOpen, setPopoverOpen] = useState(false);
  const [hoverCapable, setHoverCapable] = useState(true);
  const triggerRef = useRef<HTMLSpanElement>(null);
  const popoverRef = useRef<HTMLDivElement>(null);
  const keepOpenOnLeave = useRef(false);

  // Non-touch pointer re-entry restores standard hover-leave dismissal.
  const releasePin = useCallback(({ pointerType }: Pick<PointerEvent, 'pointerType'>) => {
    if (pointerType !== 'touch') keepOpenOnLeave.current = false;
  }, []);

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

  const display = formatContextUsage(usage);

  // Close an open popover immediately if telemetry is cleared or becomes invalid.
  if (!display && popoverOpen) {
    keepOpenOnLeave.current = false;
    setPopoverOpen(false);
  }

  useEffect(() => {
    if (!popoverOpen) return;
    const popup = popoverRef.current?.closest<HTMLElement>('.ant-popover');
    // Dismiss touch-pinned popovers only on pointerdowns outside both the trigger and portaled body.
    function dismissOutside({ target, pointerType }: PointerEvent) {
      if (!(target instanceof Node)) return;
      if (
        popoverRef.current?.closest('.ant-popover')?.contains(target) ||
        triggerRef.current?.contains(target)
      ) {
        if (pointerType !== 'touch' || triggerRef.current?.contains(target)) {
          keepOpenOnLeave.current = false;
        }
        return;
      }
      keepOpenOnLeave.current = false;
      setPopoverOpen(false);
    }
    document.addEventListener('pointerdown', dismissOutside, true);
    popup?.addEventListener('pointerenter', releasePin);
    return () => {
      document.removeEventListener('pointerdown', dismissOutside, true);
      popup?.removeEventListener('pointerenter', releasePin);
    };
  }, [popoverOpen, releasePin]);

  if (!display) return null;

  return (
    <Popover
      fresh
      trigger={hoverCapable ? ['hover', 'click'] : 'click'}
      placement={surface === 'header' ? 'bottomRight' : 'topRight'}
      classNames={{ root: popoverRootClass }}
      open={popoverOpen}
      onOpenChange={(open) => {
        // Ignore compatibility mouse-leave dismissal while pinned open by a touch tap.
        if (!open && keepOpenOnLeave.current) return;
        setPopoverOpen(open);
      }}
      title={
        /* biome-ignore lint/a11y/useKeyWithClickEvents: Stops portaled click bubbling into enclosing clickable cards. */
        /* biome-ignore lint/a11y/noStaticElementInteractions: Read-only popover heading isolates pointer clicks from parent cards. */
        <div ref={popoverRef} data-metrics-popover="true" onClick={stopClickPropagation}>
          {contextWindowTitle}
        </div>
      }
      content={
        /* biome-ignore lint/a11y/useKeyWithClickEvents: Stops portaled click bubbling into enclosing clickable cards. */
        /* biome-ignore lint/a11y/noStaticElementInteractions: Read-only popover body isolates pointer clicks from parent cards. */
        <div
          className="sf-subagent-ctx-popover-body"
          data-metrics-popover="true"
          onClick={stopClickPropagation}
        >
          <div className="sf-subagent-ctx-value">{display.detail}</div>
          <div className="sf-subagent-ctx-track" aria-hidden="true">
            <div
              className="sf-subagent-ctx-fill"
              style={{ background: display.toneColor, width: `${display.clampedPct}%` }}
            />
          </div>
        </div>
      }
    >
      {/* biome-ignore lint/a11y/useKeyWithClickEvents: Non-focusable read-only indicator stops pointer clicks from activating parent cards. */}
      {/* biome-ignore lint/a11y/useSemanticElements: Inline SVG ring and percentage layout require a span container with meter semantics. */}
      <span
        ref={triggerRef}
        className="sf-subagent-ctx"
        role="meter"
        aria-label={contextWindowTitle}
        aria-valuemin={0}
        aria-valuemax={100}
        aria-valuenow={display.clampedPct}
        aria-valuetext={display.detail}
        data-tone={display.tone}
        data-surface={surface}
        data-metrics-trigger="true"
        onClick={stopClickPropagation}
        onPointerDown={(event) => {
          // Pin touch-initiated opens so compatibility mouse-leave does not close the popover immediately.
          if (event.pointerType === 'touch' && !popoverOpen) {
            keepOpenOnLeave.current = true;
          }
        }}
        onPointerEnter={releasePin}
      >
        <svg
          className="sf-subagent-ctx-ring"
          viewBox="0 0 14 14"
          aria-hidden="true"
          fill="none"
          strokeWidth="1.8"
        >
          <circle cx="7" cy="7" r="5.5" stroke="var(--sf-border)" />
          <circle
            cx="7"
            cy="7"
            r="5.5"
            stroke={display.toneColor}
            pathLength={100}
            strokeDasharray={`${display.clampedPct} 100`}
            transform="rotate(-90 7 7)"
          />
        </svg>
        <span className="sf-subagent-ctx-pct">{display.clampedPct}%</span>
      </span>
    </Popover>
  );
}
