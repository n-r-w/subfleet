import { expect, it } from 'vitest';
import { groupStreamItems, setGroupMembers } from './stepGroups';

// A pinned row divides runs; a marked member opens its group as separate virtual rows.
it('flattens expanded children and leaves isolated steps and anchors ungrouped', () => {
  // Arrange adjacent steps, a pinned row, and an isolated step.
  const items = ['a', 'b', 'pin', 'c'].map((key) => ({ key }));
  // Act with only the second member marked as expanded.
  const rows = groupStreamItems(
    items,
    (item) => (item.key === 'pin' ? undefined : { name: 'read' }),
    new Set(['b']),
  );
  // Assert the members retain independent identities.
  expect(rows.map(({ kind, item }) => [kind, item.key])).toEqual([
    ['group-header', 'a'],
    ['group-child', 'a'],
    ['group-child', 'b'],
    ['item', 'pin'],
    ['item', 'c'],
  ]);
});

// Full membership, rather than a header key, carries expansion through window changes.
it('retains expanded groups through two-sided growth, cropping, merging and splitting', () => {
  // Arrange an open right-hand group and a collapsed left-hand group.
  const members = new Set<string>();
  const layout = (keys: string[]) =>
    groupStreamItems(
      keys.map((key) => ({ key })),
      ({ key }) => (key === '|' ? undefined : { name: 'read' }),
      members,
    );
  const groups = (keys: string[]) => layout(keys).filter((row) => row.kind === 'group-header');
  const open = groups(['a', 'b', '|', 'c', 'd'])[1];
  if (!open) throw new Error('Missing second group');
  setGroupMembers(members, open.members, true);

  // Act by merging, prepending and appending members in the same window.
  const merged = groups(['before', 'a', 'b', 'c', 'd', 'after'])[0];
  if (!merged) throw new Error('Missing merged group');
  expect(merged.expanded).toBe(true);
  setGroupMembers(members, merged.members, true);

  // Assert the cropped window starts at a different key and both split halves stay open.
  expect(groups(['d', 'after'])[0]?.expanded).toBe(true);
  const halves = groups(['a', 'b', '|', 'c', 'd']);
  expect(halves.map((row) => row.expanded)).toEqual([true, true]);

  // Act by collapsing one half and visiting its cropped window independently.
  const left = halves[0];
  if (!left) throw new Error('Missing left group');
  setGroupMembers(members, left.members, false);
  // Assert only the selected half closes and retained right members still win a merge.
  expect(groups(['a', 'b'])[0]?.expanded).toBe(false);
  expect(groups(['c', 'd'])[0]?.expanded).toBe(true);
  expect(groups(['a', 'b', 'c', 'd'])[0]?.expanded).toBe(true);
});
