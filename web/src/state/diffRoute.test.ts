import { expect, it } from 'vitest';
import { buildDiffRoute, diffViewKey, parseDiffSelection } from './diffRoute';

// Standalone links preserve checkout selectors, refs and display hints independently.
it('round trips a checkout comparison', () => {
  // Arrange paths and identifiers requiring escaping.
  const target = { kind: 'task', taskId: 't/1', sessionId: 's:2' } as const;
  const selection = {
    root: '/some repo',
    path: 'src/a+b.ts',
    layer: 'committed',
    base: 'refs/heads/main',
    baseDir: '/some repo',
    uncommitted: true,
  } as const;
  // Act by sharing the standalone URL.
  const url = new URL(buildDiffRoute(target, selection), 'http://localhost');
  // Assert scope and display values have distinct round trips.
  const alternate = { kind: 'task', taskId: 't/1', worktreePath: 's:2' } as const;
  expect(new URL(buildDiffRoute(alternate, selection), url).searchParams.get('worktree_path')).toBe(
    's:2',
  );
  expect(diffViewKey(alternate, selection)).not.toBe(diffViewKey(target, selection));
  expect(url.pathname).toBe('/tasks/t%2F1/diff');
  expect(url.searchParams.get('worktree')).toBe('s:2');
  expect(parseDiffSelection(url.searchParams)).toEqual(selection);
  expect(diffViewKey(target, { ...selection, baseDir: '/elsewhere' })).toBe(
    diffViewKey(target, selection),
  );
  expect(diffViewKey(target, { ...selection, path: 'other.ts' })).not.toBe(
    diffViewKey(target, selection),
  );
});

// A supplied but unsupported selector cannot silently open the combined local patch.
it('rejects unknown layers but defaults omitted layers to local', () => {
  // Arrange the smallest valid checkout locator.
  const params = new URLSearchParams({ root: '/root', diff: 'a.ts' });
  // Act and assert the legacy default applies only to omission.
  expect(parseDiffSelection(params)?.layer).toBe('local');
  params.set('layer', 'unexpected');
  expect(parseDiffSelection(params)).toBeUndefined();
});
