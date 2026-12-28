import { useLayoutEffect, useRef, useState } from 'react';
import { useLocation, useNavigationType } from 'react-router';
import { usePreference, useStoredValue } from './usePreference';

type Side = 'Chats' | 'Activity';

/** Shared defaults for docked panels, independent of the selected Inspector tab. */
const sizes = {
  Chats: { min: 200, initial: 260, max: 420 },
  Activity: { min: 240, initial: 320 },
};

/** Restores a saved docked width before applying the current viewport budget. */
function useWidth(side: Side) {
  const { min, initial } = sizes[side];
  return useStoredValue(`subfleet:${side.toLowerCase()}-width`, initial, (raw) => {
    const value = Number(raw);
    return Number.isFinite(value) && value >= min && (side !== 'Chats' || value <= sizes.Chats.max)
      ? value
      : initial;
  });
}

export function usePanels() {
  const container = useRef<HTMLDivElement>(null);
  const [left, setLeft] = usePreference('subfleet:chats', 'open', 'closed');
  const [wide, setWide] = usePreference('subfleet:activity', 'open', 'closed');
  const [narrow, setNarrow] = usePreference('subfleet:activity-narrow', 'closed', 'open');
  const [chatsWidth, setChatsWidth] = useWidth('Chats');
  const [activityWidth, setActivityWidth] = useWidth('Activity');
  const [width, setWidth] = useState(window.innerWidth);
  const desktop = width >= 920;
  const [right, setRight] = desktop && width < 1120 ? [narrow, setNarrow] : [wide, setWide];
  const budget = width - 360;
  const leftWidth =
    left === 'open'
      ? Math.min(chatsWidth, budget - (right === 'open' ? sizes.Activity.min : 0))
      : 0;
  const rightLimit = Math.max(sizes.Activity.min, budget - leftWidth);
  const rightWidth = right === 'open' ? Math.min(activityWidth, rightLimit) : 0;
  const [floating, setFloating] = useState<Side>();
  const { key } = useLocation();
  const navigation = useNavigationType();
  const sources = useRef(new Set<string>());
  const previous = useRef(key);

  useLayoutEffect(() => {
    const observer = new ResizeObserver(([entry]) => {
      if (entry) setWidth(Math.floor(entry.contentRect.width));
    });
    if (container.current) observer.observe(container.current);
    return () => observer.disconnect();
  }, []);

  // History remembers temporary inspector sources, never desktop visibility.
  useLayoutEffect(() => {
    if (desktop) {
      setFloating(undefined);
      sources.current.clear();
    } else if (previous.current !== key && navigation === 'POP') {
      setFloating(sources.current.has(key) ? 'Activity' : undefined);
    } else if (floating === 'Activity') sources.current.add(key);
    previous.current = key;
  }, [desktop, key, navigation, floating]);

  const overlay = desktop ? undefined : floating;
  function panel(side: Side) {
    const [preference, setPreference] = side === 'Chats' ? [left, setLeft] : [right, setRight];
    const visible = desktop ? preference === 'open' : overlay === side;
    function close() {
      if (side === 'Activity') sources.current.clear();
      setPreference('closed');
      setFloating(undefined);
    }
    function open() {
      setPreference('open');
      if (!desktop) setFloating(side);
    }
    function toggle() {
      if (visible) close();
      else open();
    }
    const chats = side === 'Chats';
    const { min, initial } = sizes[side];
    const limit = chats ? Math.min(sizes.Chats.max, budget - rightWidth) : rightLimit;
    const setWidth = chats ? setChatsWidth : setActivityWidth;
    return {
      side,
      visible,
      fixed: desktop,
      open,
      toggle,
      close,
      width: chats ? leftWidth : rightWidth,
      min,
      max: limit,
      resize: (value: number) => setWidth(Math.min(limit, Math.max(min, Math.round(value)))),
      reset: () => setWidth(initial),
    };
  }
  return {
    container,
    desktop,
    overlay,
    dismiss: (forgetInspectorSource = false) => {
      if (forgetInspectorSource) sources.current.delete(key);
      setFloating(undefined);
    },
    chats: panel('Chats'),
    activity: panel('Activity'),
  };
}
