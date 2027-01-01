import { useCallback, useLayoutEffect, useMemo, useRef, useState } from 'react';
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

/** Memoizes the panel by its visible state and geometry, not by stored-value setter identity. */
function usePanel(
  side: Side,
  fixed: boolean,
  visible: boolean,
  width: number,
  limit: number,
  setPreference: (value: 'open' | 'closed') => void,
  setWidth: (value: number) => void,
  setFloating: (value: Side | undefined) => void,
  sources: Set<string>,
) {
  const setters = useRef({ setPreference, setWidth });
  useLayoutEffect(() => {
    setters.current = { setPreference, setWidth };
  }, [setPreference, setWidth]);
  return useMemo(() => {
    const { min, initial } = sizes[side];
    const close = () => {
      if (side === 'Activity') sources.clear();
      setters.current.setPreference('closed');
      setFloating(undefined);
    };
    const open = () => {
      setters.current.setPreference('open');
      if (!fixed) setFloating(side);
    };
    return {
      side,
      visible,
      fixed,
      open,
      close,
      toggle: visible ? close : open,
      width,
      min,
      max: limit,
      resize: (value: number) =>
        setters.current.setWidth(Math.min(limit, Math.max(min, Math.round(value)))),
      reset: () => setters.current.setWidth(initial),
    };
  }, [side, fixed, visible, width, limit, setFloating, sources]);
}

/** Owns docked geometry and route-local floating panel visibility. */
export function usePanels(centerStageActive = false) {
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
  const [sources] = useState(() => new Set<string>());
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
      sources.clear();
    } else if (previous.current !== key && navigation === 'POP') {
      setFloating(!centerStageActive && sources.has(key) ? 'Activity' : undefined);
    } else if (floating === 'Activity') sources.add(key);
    previous.current = key;
  }, [desktop, key, navigation, floating, sources, centerStageActive]);

  const overlay = desktop ? undefined : floating;
  const chats = usePanel(
    'Chats',
    desktop,
    desktop ? left === 'open' : overlay === 'Chats',
    leftWidth,
    Math.min(sizes.Chats.max, budget - rightWidth),
    setLeft,
    setChatsWidth,
    setFloating,
    sources,
  );
  const activity = usePanel(
    'Activity',
    desktop,
    desktop ? right === 'open' : overlay === 'Activity',
    rightWidth,
    rightLimit,
    setRight,
    setActivityWidth,
    setFloating,
    sources,
  );
  const dismiss = useCallback(
    (forgetInspectorSource = false) => {
      if (forgetInspectorSource) sources.delete(key);
      setFloating(undefined);
    },
    [key, sources],
  );
  return { container, desktop, overlay, dismiss, chats, activity };
}
