import { useLayoutEffect, useRef } from 'react';
import type { MemoryJump } from '../../state/memoryJump';
import type { groupStreamItems } from '../../state/stepGroups';
import type { HistoryTarget } from './historyCoordinates';

/** Landing inputs shared by Main Chat and Subagent Detail. */
export interface MemoryLanding {
  /** Target whose loaded page has been published. */
  jump?: MemoryJump;
  /** Reports a centered cursor that has no exact visible entry. */
  onMissing?: () => void;
}

/** Resolves an exact display item after expanding its containing group. */
export function useMemoryLanding<T extends { key: string }>(
  rows: ReturnType<typeof groupStreamItems<T>>,
  landing: MemoryLanding | undefined,
  capturedKey: string | undefined,
  toggleGroup: (members: readonly T[], open: boolean) => void,
): HistoryTarget | undefined {
  const jump = landing?.jump;
  const handled = useRef<number | undefined>(undefined);
  const displayIndex = rows.findIndex(
    (row) => row.kind !== 'group-header' && row.key === capturedKey,
  );
  useLayoutEffect(() => {
    if (!jump || handled.current === jump.token) return;
    if (displayIndex >= 0) {
      handled.current = jump.token;
      return;
    }
    const group = rows.find(
      (row) => row.kind === 'group-header' && row.members.some((item) => item.key === capturedKey),
    );
    if (group?.kind === 'group-header') toggleGroup(group.members, true);
    else {
      handled.current = jump.token;
      landing?.onMissing?.();
    }
  }, [capturedKey, displayIndex, jump, landing, rows, toggleGroup]);
  return jump && displayIndex >= 0 ? { displayIndex, version: jump.token } : undefined;
}
