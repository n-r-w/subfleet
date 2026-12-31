import { type RefCallback, type RefObject, useCallback, useLayoutEffect, useState } from 'react';

/**
 * Observes an element's border-box inline width across late mounts.
 * Starts at 0 while unmeasured (defaulting to wide) and retains the last positive width if a
 * measured element later collapses to 0px while detached or hidden.
 */
export function useElementWidth<T extends HTMLElement = HTMLElement>(
  externalRef?: RefObject<T | null>,
): [RefCallback<T>, number] {
  const [element, setElement] = useState<T | null>(null);
  const [width, setWidth] = useState(0);
  const setRef = useCallback(
    (node: T | null) => {
      if (externalRef) externalRef.current = node;
      setElement(node);
    },
    [externalRef],
  );

  useLayoutEffect(() => {
    if (!element) return;
    const measure = (next: number) => {
      if (next > 0) setWidth(next);
    };
    measure(element.getBoundingClientRect().width);
    if (typeof ResizeObserver === 'undefined') return;
    const observer = new ResizeObserver(([entry]) => {
      if (!entry) return;
      // Match getBoundingClientRect() border-box semantics; fall back to contentRect when unavailable.
      const inlineSize = entry.borderBoxSize?.[0]?.inlineSize ?? entry.contentRect.width;
      measure(inlineSize);
    });
    observer.observe(element, { box: 'border-box' });
    return () => observer.disconnect();
  }, [element]);

  return [setRef, width];
}

/** Fixed pixel metrics matching Web Workbench quiet-chrome header controls. */
export const HEADER_ACTION_GAP = 6;
export const ICON_ACTION_WIDTH = 26;
export const COMPACT_EDITOR_WIDTH = 48;
export const WIDE_EDITOR_WIDTH = 142;
/** Header width below which CSS container queries collapse Open in <Editor> to icon plus caret. */
export const EDITOR_WIDE_MIN_WIDTH = 700;

/** Describes one collapsible header action with its fixed inline width in priority order. */
export interface PriorityAction {
  /** Stable action key used to decide inline versus overflow rendering. */
  key: string;
  /** Inline width in CSS pixels when rendered directly in the header. */
  width: number;
}

/**
 * Splits collapsible actions into inline versus overflow keys by priority order (highest first)
 * given the measured bar width and fixed space reserved for padding, pinned controls, and title.
 *
 * Returns an empty set while unmeasured (barWidth <= 0), when every action fits without an
 * overflow trigger, or when a lone icon-sized action would not save space behind the trigger.
 */
export function selectOverflowActions(
  barWidth: number,
  reservedWidth: number,
  actionsByPriority: readonly PriorityAction[],
): ReadonlySet<string> {
  if (barWidth <= 0 || actionsByPriority.length === 0) return new Set();
  const [single] = actionsByPriority;
  if (actionsByPriority.length === 1 && single && single.width <= ICON_ACTION_WIDTH) {
    return new Set();
  }

  const available = barWidth - reservedWidth;
  const fullWidth =
    actionsByPriority.reduce((sum, item) => sum + item.width, 0) +
    Math.max(0, actionsByPriority.length - 1) * HEADER_ACTION_GAP;
  if (fullWidth <= available) return new Set();

  // Keep the highest-priority prefix that still leaves room for the trailing overflow button.
  let used = 0;
  let inlineCount = 0;
  const overflow = new Set<string>();
  let overflowing = false;
  for (const item of actionsByPriority) {
    const nextUsed = used + (inlineCount > 0 ? HEADER_ACTION_GAP : 0) + item.width;
    const neededWithTrigger = nextUsed + HEADER_ACTION_GAP + ICON_ACTION_WIDTH;
    if (!overflowing && neededWithTrigger <= available) {
      used = nextUsed;
      inlineCount += 1;
    } else {
      overflowing = true;
      overflow.add(item.key);
    }
  }
  return overflow;
}

/** Evaluates whether an observed element width falls below a threshold, ignoring unmeasured widths. */
export function isBelowWidth(width: number, threshold: number): boolean {
  return width > 0 && width < threshold;
}
