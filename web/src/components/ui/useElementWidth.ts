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

/** Evaluates whether an observed element width falls below a threshold, ignoring unmeasured widths. */
export function isBelowWidth(width: number, threshold: number): boolean {
  return width > 0 && width < threshold;
}
