import { useLayoutEffect, useRef, useState } from 'react';
import { useLocation, useNavigationType } from 'react-router';
import { usePreference } from './usePreference';

type Side = 'Chats' | 'Activity';

export function usePanels() {
  const container = useRef<HTMLDivElement>(null);
  const [left, setLeft] = usePreference('subfleet:chats', 'open', 'closed');
  const [right, setRight] = usePreference('subfleet:activity', 'open', 'closed');
  const [desktop, setDesktop] = useState(true);
  const [floating, setFloating] = useState<Side>();
  const { key } = useLocation();
  const navigation = useNavigationType();
  const sources = useRef(new Set<string>());
  const previous = useRef(key);

  useLayoutEffect(() => {
    const observer = new ResizeObserver(([entry]) => {
      if (entry) setDesktop(entry.contentRect.width >= 920);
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
    function toggle() {
      if (visible) return close();
      setPreference('open');
      if (!desktop) setFloating(side);
    }
    return { side, visible, fixed: desktop, toggle, close };
  }
  return {
    container,
    overlay,
    dismiss: () => setFloating(undefined),
    chats: panel('Chats'),
    activity: panel('Activity'),
  };
}
