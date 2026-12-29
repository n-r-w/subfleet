import type { FetchStatus } from '@tanstack/react-query';
import { useEffect, useRef } from 'react';
import { useWorkspaceVisible, workspaceVisible } from './workspaceVisibility';

/** Coalesces hints to one trailing read when the current request settles. */
export function useMonitorRead(
  key: string,
  tick: number,
  status: FetchStatus,
  read: () => void,
  enabled = true,
) {
  const visible = useWorkspaceVisible();
  const seen = useRef({ key, tick: 0 });
  useEffect(() => {
    if (seen.current.key !== key) seen.current = { key, tick: 0 };
    if (
      !enabled ||
      !visible ||
      !workspaceVisible() ||
      status !== 'idle' ||
      !tick ||
      tick === seen.current.tick
    )
      return;
    seen.current.tick = tick;
    read();
  }, [key, tick, visible, status, read, enabled]);
}
