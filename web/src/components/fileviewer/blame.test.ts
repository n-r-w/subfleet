import { expect, it } from 'vitest';
import type { WebFileBlameCommit, WebFileResponse } from '../../api/types';
import { belongsToFilesCheckout, blameAgeBucket, blameButtonState, slicePageBlame } from './blame';

/** A successful source inspection used to vary one eligibility condition at a time. */
const file: WebFileResponse = {
  token: 'file',
  path: '/repo/file.ts',
  name: 'file.ts',
  preview_kind: 'text',
  size: 1,
  text: 'a',
  media_type: 'text/plain',
  origin: { kind: 'task', id: 'task' },
};

/** Presentation takes precedence over staleness, then emptiness, then Git availability. */
it('explains the first reason Git blame cannot be shown', () => {
  // Arrange a stale empty file with a known Git status.
  const blocked = {
    file: { ...file, text: '' },
    mode: 'preview',
    stale: true,
    status: 'untracked',
  } as const;
  // Act and assert each stage of the precedence.
  expect(blameButtonState({ ...blocked, file: { ...blocked.file, preview_kind: 'pdf' } })).toBe(
    'hidden',
  );
  expect(
    blameButtonState({ ...blocked, file: { ...blocked.file, preview_kind: 'markdown' } }),
  ).toEqual({ kind: 'disabled', reason: 'Switch to Raw to view Git blame' });
  expect(blameButtonState(blocked)).toEqual({ kind: 'disabled', reason: 'File is out of date' });
  expect(blameButtonState({ ...blocked, stale: false })).toEqual({
    kind: 'disabled',
    reason: 'File is empty',
  });
  expect(blameButtonState({ ...blocked, stale: false, file })).toEqual({
    kind: 'disabled',
    reason: 'File is not tracked by Git',
  });
  expect(blameButtonState({ mode: 'raw', file })).toEqual({ kind: 'enabled' });
});

/** The reasons distinguish Git availability from a file's tracking state. */
it.each([
  ['not_in_repository', 'File is not in a Git repository'],
  ['git_unavailable', 'Git is not available on the host'],
  ['no_commits', 'Repository has no commits yet'],
] as const)('explains unavailable Git status %s', (status, reason) => {
  expect(blameButtonState({ file, mode: 'raw', status })).toEqual({ kind: 'disabled', reason });
});

/** Both recency cutoffs include their final instant. */
it('buckets committed lines by authored time', () => {
  // Arrange a reference instant and a day in milliseconds.
  const now = Date.UTC(2026, 1, 1);
  const day = 86_400_000;
  // Act and assert the recency transitions.
  expect(blameAgeBucket(new Date(now - 7 * day).toISOString(), now)).toBe('recent');
  expect(blameAgeBucket(new Date(now - 7 * day - 1).toISOString(), now)).toBe('mid');
  expect(blameAgeBucket(new Date(now - 30 * day).toISOString(), now)).toBe('mid');
  expect(blameAgeBucket(new Date(now - 30 * day - 1).toISOString(), now)).toBe('old');
});

/** Files ownership is required even if a path appears in Project scope. */
it('observes only the Files checkout', () => {
  // Arrange a Files workspace and its checkout base.
  const filesTarget = { kind: 'task', taskId: 'task' } as const;
  const checkout = { filesTarget, registeredBase: '/repo' };
  // Act and assert project, contained, sibling, and ownerless contexts.
  expect(belongsToFilesCheckout({ filesTarget, browserScope: 'project' })).toBe(true);
  expect(belongsToFilesCheckout({ ...checkout, filePath: '/repo/src/main.ts' })).toBe(true);
  expect(belongsToFilesCheckout({ ...checkout, filePath: '/repo-other/main.ts' })).toBe(false);
  expect(belongsToFilesCheckout({ browserScope: 'project' })).toBe(false);
});

/** A page beginning inside an earlier block repeats its label without merging separated blocks. */
it('projects the visible block positions across a page boundary', () => {
  // Arrange contiguous commits and a working-tree block between them.
  const commit: WebFileBlameCommit = {
    oid: 'oid',
    short_oid: 'oid',
    author: 'Ada',
    subject: '',
    authored_at: '2026-01-01T00:00:00Z',
  };
  const blame = {
    content_hash: 'hash',
    line_count: 7,
    commits: [commit],
    blocks: [
      { start_line: 1, end_line: 4, commit_oid: commit.oid },
      { start_line: 5, end_line: 5 },
      { start_line: 6, end_line: 7, commit_oid: commit.oid },
    ],
  };
  // Act by starting inside the first block.
  const rows = slicePageBlame(blame, 3, 6);
  // Assert labels repeat only at the visible start and distinct block boundaries.
  expect(rows).toEqual([
    { blockIndex: 0, isBlockStart: true, commit, uncommitted: false },
    { blockIndex: 0, isBlockStart: false, commit, uncommitted: false },
    { blockIndex: 1, isBlockStart: true, uncommitted: true },
    { blockIndex: 2, isBlockStart: true, commit, uncommitted: false },
  ]);
});
