import { expect, it, vi } from 'vitest';
import {
  buildTrailEntry,
  buildWorkbenchSearch,
  createVisitId,
  defaultBrowserHistoryBounds,
  hydrateTrail,
  navigationDocumentKey,
  parseWorkbenchInspection,
  popTrailEntry,
  pushTrailEntry,
  resolveStandaloneDiffAnchors,
  resolveStandaloneFileAnchors,
  resolveWorkbenchAnchors,
  semanticReplaceTrailEntry,
} from './navigationHistory';

const task = '/tasks/t',
  a = `${task}?grant=a`,
  b = `${task}?grant=b`;
const loc = (url: string) => new URL(url, 'https://localhost');
const key = (url: string) => navigationDocumentKey(loc(url));
function trail(...urls: string[]) {
  const entries = urls.map((url, i) => buildTrailEntry(loc(url), String(i)));
  return { entries, cursor: entries.length - 1 };
}
// LAN tabs retain independent visits without secure-context APIs.
it('restores a plain HTTP trail without randomUUID', () => {
  // Arrange
  vi.stubGlobal('crypto', { getRandomValues: crypto.getRandomValues.bind(crypto) });
  try {
    // Act
    const first = buildTrailEntry(loc(a), createVisitId());
    const second = buildTrailEntry(loc(b), createVisitId());
    const entries = [first, second];
    const restored = hydrateTrail(JSON.stringify({ entries, cursor: 1 }), second, {
      currentIndex: 1,
    });
    // Assert
    expect(first.visitId).not.toBe(second.visitId);
    expect(restored).toEqual({ entries, cursor: 1 });
  } finally {
    vi.unstubAllGlobals();
  }
});
// Display hints must not rotate editors; actual checkout and document changes must.
it('keys rendered inspections independently of preferences', () => {
  expect(key(a)).toBe(key(`${a}&panel=files&tab=settings#L2`));
  expect(key(a)).not.toBe(key(b));
  expect(key(a)).not.toBe(key(`${a}&worktree=s`));
  expect(key(`${task}?review=1&remote=o`)).toBe(
    key(`${task}?remote=o&review=1&sourceBranch=a&targetBranch=b`),
  );
  expect(key(`${task}?diff=x&root=r`)).toBe(key(`${task}?diff=x&root=r&layer=bad`));
  expect(key(`${task}?diff=x&root=r`)).not.toBe(key(`${task}?diff=x&root=r&layer=staged`));
  expect(key('/projects/p?source=1&item=i&file=a')).toBe(key('/projects/p'));
  expect(key(`${task}?source=1&item=i&file=a`)).not.toBe(key(`${task}?source=2&item=i&file=a`));
  expect(key(`${task}?browse=host&path=x`)).not.toBe(key(`${task}?browse=project&path=x`));
});
// Close may reuse only a base with the same normalized selection.
it('distinguishes detail owners and preserves matching checkout history', () => {
  // Arrange
  const detail = `${task}/sessions/s`;
  // Act
  const changed = trail(task, detail, `${detail}?worktree_path=/a`);
  const same = trail(`${task}?worktree_path=/a`, `${detail}?worktree_path=/a`);
  // Assert
  expect(resolveWorkbenchAnchors(changed, {})).toMatchObject({
    rootClosePopOffset: null,
    canStepBack: true,
  });
  expect(resolveWorkbenchAnchors(same, {}).rootClosePopOffset).toBe(1);
  expect(
    resolveWorkbenchAnchors(trail(task, `${detail}?checkout=root`), {}).rootClosePopOffset,
  ).toBe(1);
  expect(key(`${detail}?grant=a`)).not.toBe(key(`${detail}?grant=a&checkout=root`));
  expect(key(`${a}&worktree_path=x`)).not.toBe(key(`${a}&worktree=x`));
  expect(key('/projects/p?grant=a&checkout=x')).not.toBe(
    key('/projects/p?grant=a&worktree_path=x'),
  );
});
// A replacement carries workspace preferences but never leaks the previous locator.
it('round trips a line grant over a transcript', () => {
  // Arrange
  const url = loc(`${task}?panel=files&worktree=w&source=1&item=i&file=a&file=b`);
  // Act
  const grant = parseWorkbenchInspection(loc(`${a}#L2-L4`));
  const search = buildWorkbenchSearch(url.search, grant);
  // Assert
  expect(grant).toEqual({ kind: 'grant', token: 'a', lineStart: 2, lineEnd: 4 });
  expect(Object.fromEntries(new URLSearchParams(search))).toEqual({
    panel: 'files',
    worktree: 'w',
    grant: 'a',
  });
});
// Forward sees the replacement base, not stale depth counters.
it('counts cold visits including slot zero and recomputes after replacing the origin', () => {
  // Arrange
  const cold = trail(a, b);
  expect(resolveWorkbenchAnchors(cold, {})).toMatchObject({
    basePopOffset: null,
    canStepBack: true,
  });
  // Act
  const back = popTrailEntry(cold, buildTrailEntry(loc(a), '0'), {});
  const replaced = semanticReplaceTrailEntry(back, buildTrailEntry(loc(task), 'base'));
  const forward = popTrailEntry(replaced, buildTrailEntry(loc(b), '1'), {});
  // Assert
  expect(resolveWorkbenchAnchors(forward, {})).toMatchObject({
    basePopOffset: 1,
    rootClosePopOffset: 1,
  });
});
// Close jumps directly to the verified main task or project screen.
it('resolves rootClosePopOffset across stacked sessions and inspections back to the main task or project', () => {
  // Arrange
  const s1 = `${task}/sessions/1`,
    s2 = `${task}/sessions/2`,
    s2FileA = `${s2}?grant=a`,
    s2FileB = `${s2}?grant=b`;
  // Act & Assert
  expect(resolveWorkbenchAnchors(trail(task), {})).toMatchObject({
    rootClosePopOffset: null,
  });
  expect(resolveWorkbenchAnchors(trail(task, a), {})).toMatchObject({
    rootClosePopOffset: 1,
  });
  expect(resolveWorkbenchAnchors(trail(task, s1, s2, s2FileA, s2FileB), {})).toMatchObject({
    basePopOffset: 2,
    rootClosePopOffset: 4,
  });
  expect(resolveWorkbenchAnchors(trail(task, s1, s2), {})).toMatchObject({
    rootClosePopOffset: 2,
  });
  expect(resolveWorkbenchAnchors(trail('/projects/p', s1, s2FileA), {})).toMatchObject({
    rootClosePopOffset: null,
    canStepBack: true,
  });
});
// A single-entry tab cannot traverse copied predecessors, but retains Forward snapshots.
it('bounds a copied trail without a Navigation API index', () => {
  // Arrange
  vi.stubGlobal('navigation', undefined);
  vi.stubGlobal('history', { length: 1 });
  const original = trail('/projects/p', task, a, b);
  // Act
  const loaded = hydrateTrail(
    JSON.stringify(original),
    buildTrailEntry(loc(task), '1'),
    defaultBrowserHistoryBounds(),
  );
  vi.unstubAllGlobals();
  const forward = popTrailEntry(loaded, buildTrailEntry(loc(b), '3'), { currentIndex: 2 });
  // Assert
  expect(loaded.cursor).toBe(0);
  expect(loaded.entries).toEqual(original.entries.slice(1));
  expect(resolveWorkbenchAnchors(forward, {}).basePopOffset).toBe(2);
  expect(resolveWorkbenchAnchors(forward, { currentIndex: 1 }).basePopOffset).toBeNull();
  expect(popTrailEntry(forward, buildTrailEntry(loc('/projects/p'), '0'), {}).entries).toEqual([
    original.entries[0],
  ]);
});
// Comparison stepping resets the standalone symbol drill origin.
it('distinguishes same-file, granted and cold diff drills', () => {
  // Arrange
  const diff = `${task}/diff?root=r&diff=a`,
    other = diff.replace('diff=a', 'diff=b'),
    c = `${diff}&grant=c`,
    d = `${diff}&grant=d`;
  const anchors = (...urls: string[]) => resolveStandaloneDiffAnchors(trail(...urls), {});
  // Act and assert
  expect(anchors(other, diff).canEscape).toBe(false);
  const jump = trail(other, diff, diff, c);
  const { pathname, search } = loc(diff);
  const target = { pathname, search, state: { nav: { visitId: '2', reveal: { kind: 'symbol' } } } };
  jump.entries[2] = buildTrailEntry(target, '2');
  expect(resolveStandaloneDiffAnchors(jump, {})).toMatchObject({
    canEscape: true,
    closePopOffset: 2,
  });
  expect(anchors(diff, c, d, diff)).toEqual({
    canEscape: false,
    closePopOffset: null,
    coldGrantStrip: false,
    coldGrantClose: false,
  });
  expect(anchors(c)).toEqual({
    canEscape: true,
    coldGrantStrip: true,
    coldGrantClose: false,
    closePopOffset: null,
  });
  expect(anchors(c, d)).toEqual({
    canEscape: true,
    coldGrantStrip: false,
    coldGrantClose: true,
    closePopOffset: null,
  });
});
// App retention and live browser retention independently limit Close.
it('caps pushes and clamps standalone traversal', () => {
  // Arrange
  let history = trail('/files/a');
  // Act
  for (let i = 1; i <= 110; i++)
    history = pushTrailEntry(history, buildTrailEntry(loc('/files/b'), String(i)));
  // Assert
  expect(resolveStandaloneFileAnchors(history, {}).closePopOffset).toBe(99);
  expect(resolveStandaloneFileAnchors(history, { currentIndex: 49 }).closePopOffset).toBe(49);
  expect(resolveStandaloneFileAnchors(history, { currentIndex: 0 }).canEscape).toBe(false);
});
