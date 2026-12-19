import { useLayoutEffect, useRef, useState } from 'react';
import { useLocation, useNavigationType } from 'react-router';

type Side = 'Chats' | 'Activity';
type Layout = { pins: Side[]; closed: Side[] };
const storageKey = 'subfleet:layout';

function readLayout(): Layout {
  try {
    const saved = JSON.parse(localStorage.getItem(storageKey) ?? 'null');
    if (Array.isArray(saved?.pins) && Array.isArray(saved.closed)) return saved;
  } catch {
    /* Storage may be disabled. */
  }
  return { pins: ['Chats', 'Activity'], closed: [] };
}

export function usePanels() {
  const container = useRef<HTMLDivElement>(null);
  const [layout, setLayout] = useState(readLayout);
  const [capacity, setCapacity] = useState(2);
  const [floating, setFloating] = useState<Side>();
  const { key } = useLocation();
  const navigation = useNavigationType();
  const sources = useRef(new Set<string>());
  const previous = useRef(key);
  useLayoutEffect(() => {
    const observer = new ResizeObserver(([entry]) => {
      if (!entry) return;
      const width = entry.contentRect.width;
      setCapacity(width >= 980 ? 2 : width >= 640 ? 1 : 0);
    });
    if (container.current) observer.observe(container.current);
    return () => observer.disconnect();
  }, []);
  const docked = layout.pins.filter((side) => !layout.closed.includes(side)).slice(0, capacity);
  const overlay = floating && !docked.includes(floating) ? floating : undefined;
  useLayoutEffect(() => {
    if (previous.current !== key && navigation === 'POP') {
      setFloating(sources.current.has(key) ? 'Activity' : undefined);
    } else if (overlay === 'Activity') sources.current.add(key);
    previous.current = key;
  }, [key, navigation, overlay]);
  useLayoutEffect(() => {
    if (floating && !overlay) setFloating(undefined);
  }, [floating, overlay]);

  function update(next: Layout) {
    setLayout(next);
    try {
      localStorage.setItem(storageKey, JSON.stringify(next));
    } catch {
      /* In-memory layout still works. */
    }
  }
  function panel(side: Side) {
    const pinned = layout.pins.includes(side);
    const fixed = docked.includes(side);
    const visible = fixed || side === overlay;
    function close() {
      if (side === 'Activity') sources.current.delete(key);
      if (pinned) update({ ...layout, closed: [...layout.closed, side] });
      if (side === overlay) setFloating(undefined);
    }
    function toggle() {
      if (visible) return close();
      // Reopening yields priority to any already docked panel.
      const pins = pinned ? [...layout.pins.filter((p) => p !== side), side] : layout.pins;
      update({ pins, closed: layout.closed.filter((p) => p !== side) });
      setFloating(side);
    }
    function pin() {
      update({
        ...layout,
        pins: pinned ? layout.pins.filter((p) => p !== side) : [...layout.pins, side],
      });
      setFloating(side);
    }
    return { side, visible, pinned, fixed, toggle, pin, close };
  }
  return {
    container,
    overlay,
    dismiss: () => setFloating(undefined),
    chats: panel('Chats'),
    activity: panel('Activity'),
  };
}
