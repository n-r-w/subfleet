import { useLayoutEffect, useMemo, useReducer, useState } from 'react';
import { groupStreamItems, type Step, setGroupMembers } from '../../state/stepGroups';

// Owns disclosure for the current stream independently of virtual row lifetimes.
export function useStepGroups<T extends { key: string }>(
  items: readonly T[],
  classify: (item: T) => Step | undefined,
  persisted?: Set<string>,
) {
  const [local] = useState(() => new Set<string>());
  const members = persisted ?? local;
  const [version, invalidate] = useReducer((current: number) => current + 1, 0);
  // biome-ignore lint/correctness/useExhaustiveDependencies: A toggle changes membership without changing set identity.
  const rows = useMemo(
    () => groupStreamItems(items, classify, members),
    [items, classify, members, version],
  );
  useLayoutEffect(() => {
    for (const row of rows)
      if (row.kind === 'group-header' && row.expanded) setGroupMembers(members, row.members, true);
  }, [members, rows]);
  return {
    rows,
    toggle: (group: readonly T[], open: boolean) => {
      setGroupMembers(members, group, open);
      invalidate();
    },
  };
}
