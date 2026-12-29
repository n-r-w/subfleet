import { replaceEqualDeep } from '@tanstack/react-query';
import { useLayoutEffect, useRef } from 'react';

// An intermediate step eligible for grouping.
export type Step = {
  /** Tool or query name, when the step is a call. */
  name?: string;
  /** Reasoning text, when the step is a thought. */
  thought?: string;
  /** Start or instantaneous timestamp. */
  startedAt?: string;
  /** Finish stamp of an operation with an observed start. */
  endedAt?: string;
  /** Whether this intermediate call is currently executing. */
  pending?: boolean;
  /** Concise active-call preview shown on the collapsed group row while running. */
  activePreview?: string;
};

// Only successful calls and genuinely live unfinished calls may join a group.
export function isFoldableCall(state: string | undefined, pending: boolean): boolean {
  return state === 'succeeded' || (state === 'pending' && pending);
}

// A rendered row or an aggregate header, with individually virtualized children.
type StreamItem<T> =
  | { kind: 'item' | 'group-child'; key: string; item: T }
  | { kind: 'group-header'; key: string; item: T; members: T[]; steps: Step[]; expanded: boolean };

/** Reuses unchanged header steps and resolves disclosure against live group membership. */
export function useStepGroupHeaders<T>(
  rows: readonly StreamItem<T>[],
  toggle: (members: readonly T[], open: boolean) => void,
) {
  const latest = useRef({
    groups: new Map<string, Extract<StreamItem<T>, { kind: 'group-header' }>>(),
    buttons: new Map<string, { steps: readonly Step[]; onToggle: () => void }>(),
    toggle,
  });
  const groups = new Map<string, Extract<StreamItem<T>, { kind: 'group-header' }>>();
  const buttons = new Map<string, { steps: readonly Step[]; onToggle: () => void }>();
  for (const row of rows) {
    if (row.kind !== 'group-header') continue;
    const { key } = row;
    const previous = latest.current.buttons.get(key);
    groups.set(key, row);
    buttons.set(key, {
      steps: replaceEqualDeep(previous?.steps, row.steps),
      onToggle:
        previous?.onToggle ??
        (() => {
          const { groups, toggle } = latest.current;
          const current = groups.get(key);
          if (current) toggle(current.members, !current.expanded);
        }),
    });
  }
  useLayoutEffect(() => {
    latest.current = { groups, buttons, toggle };
  }, [groups, buttons, toggle]);
  return buttons;
}

// Flattens maximal contiguous runs of foldable items without modifying expansion state.
export function groupStreamItems<T extends { key: string }>(
  items: readonly T[],
  classify: (item: T) => Step | undefined,
  expandedMembers: ReadonlySet<string>,
): StreamItem<T>[] {
  const rows: StreamItem<T>[] = [];
  let members: T[] = [];
  let steps: Step[] = [];
  function flush() {
    const item = members[0];
    if (!item) return;
    if (members.length === 1) rows.push({ kind: 'item', key: item.key, item });
    else {
      const expanded = members.some(({ key }) => expandedMembers.has(key));
      rows.push({ kind: 'group-header', key: `group:${item.key}`, item, members, steps, expanded });
      if (expanded)
        for (const child of members)
          rows.push({ kind: 'group-child', key: child.key, item: child });
    }
    members = [];
    steps = [];
  }
  for (const item of items) {
    const step = classify(item);
    if (step) {
      members.push(item);
      steps.push(step);
    } else {
      flush();
      rows.push({ kind: 'item', key: item.key, item });
    }
  }
  flush();
  return rows;
}

// Shared fold eligibility for typed subagent operations, regardless of stream.
export function isIntermediateSubagent(op: string) {
  return op === 'init' || op === 'subagent_status' || op === 'subagent_list';
}

// Setup has its own icon; only read-only subagent queries use the calmer tone.
export function isSubagentQuery(op: string) {
  return isIntermediateSubagent(op) && op !== 'init';
}

// Applies disclosure to the whole group, including newly coalesced members.
export function setGroupMembers(
  expanded: Set<string>,
  members: readonly { key: string }[],
  open: boolean,
) {
  for (const { key } of members) {
    if (open) expanded.add(key);
    else expanded.delete(key);
  }
}
