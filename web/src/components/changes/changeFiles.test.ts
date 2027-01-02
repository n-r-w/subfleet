import { describe, expect, it } from 'vitest';
import type { Changes } from '../../api/types';
import { ancestorDirectories } from '../../state/useFileBrowser';
import {
  countLocalLayers,
  diffFiles,
  fileGroups,
  knownDeletedPaths,
  projectFileTarget,
  showInFilesLabels,
} from './changeFiles';
import { checkoutState } from './fixtures.testdata';

describe('Show in Files path resolution', () => {
  // Resolves a changed file inside the workspace root and reports clear disabled reasons otherwise.
  it('resolves project-relative targets and explains unavailable states', () => {
    // Assert subdirectory-registered workspace rebases the path to the Files root.
    expect(
      projectFileTarget({ absPath: '/repo/sub/src/app.ts', baseDir: '/repo/sub', deleted: false }),
    ).toEqual({ path: 'src/app.ts' });

    // Assert deleted files report the deletion reason even when outside the registered base.
    expect(
      projectFileTarget({ absPath: '/repo/README.md', baseDir: '/repo/sub', deleted: true }),
    ).toEqual({
      disabledReason: showInFilesLabels.deleted,
      shortReason: showInFilesLabels.deletedShort,
    });

    // Assert files outside the registered base report the outside reason.
    expect(
      projectFileTarget({ absPath: '/repo/README.md', baseDir: '/repo/sub', deleted: false }),
    ).toEqual({
      disabledReason: showInFilesLabels.outside,
      shortReason: showInFilesLabels.outsideShort,
    });

    // Assert unregistered workspaces without a base directory report unavailability.
    expect(projectFileTarget({ absPath: '/repo/src/app.ts', deleted: false })).toEqual({
      disabledReason: showInFilesLabels.unavailable,
      shortReason: showInFilesLabels.unavailableShort,
    });
  });

  // Collects each parent directory so lazy tree branches can expand in one pass.
  it('computes ancestor directory membership for nested and root files', () => {
    expect(new Set(ancestorDirectories('web/src/components/changes/ChangesTree.tsx'))).toEqual(
      new Set(['web', 'web/src', 'web/src/components', 'web/src/components/changes']),
    );
    expect(ancestorDirectories('go.mod')).toEqual([]);
  });
});

describe('Conflict grouping and layer counts', () => {
  // Separates unmerged conflicts into their own top group without duplicating them into Staged or Changes.
  it('groups conflicts separately, excludes them from local counts, and orders diff stepping cleanly', () => {
    // Arrange a checkout with UU/UD/DD conflicts alongside staged, unstaged, and committed files.
    const data: Changes = {
      root: '/repo',
      branch: 'master',
      unborn: false,

      git_state: {
        ...checkoutState,
        has_conflicts: true,
        conflict_files: ['src/both.go', 'src/deleted_by_them.go', 'src/both_deleted.go'],
      },
      files: [
        {
          path: 'src/both.go',
          preview: 'conflict',
          index: { status: 'U' },
          worktree: { status: 'U' },
        },
        {
          path: 'src/deleted_by_them.go',
          preview: 'conflict',
          index: { status: 'U' },
          worktree: { status: 'D' },
        },
        {
          path: 'src/both_deleted.go',
          preview: 'conflict',
          index: { status: 'D' },
          worktree: { status: 'D' },
        },
        {
          path: 'src/staged.go',
          preview: 'text',
          index: { status: 'M', lines: { added: 3, removed: 1 } },
          worktree: { status: '' },
        },
        {
          path: 'src/unstaged.go',
          preview: 'text',
          index: { status: '' },
          worktree: { status: 'M', lines: { added: 2, removed: 0 } },
        },
      ],
      committed: {
        base_ref: 'refs/remotes/origin/master',
        commit_count: 1,
        files: [{ path: 'README.md', status: 'M', added: 1, removed: 0, preview: 'text' }],
      },
    };

    // Act by projecting tree groups, local layer counts, deleted paths, and diff navigation order.
    const groups = fileGroups(data);
    const counts = countLocalLayers([
      ...data.files,
      { path: 'nested', preview: 'directory', index: { status: '' }, worktree: { status: '?' } },
    ]);
    const deleted = knownDeletedPaths(data);
    const stepping = diffFiles(data, false, 'unstaged');

    // Assert Conflicts leads the tree with ! markers and exact pairs while Staged and Changes stay unpolluted.
    expect(groups.map((group) => group.kind)).toEqual([
      'conflicts',
      'staged',
      'unstaged',
      'committed',
    ]);
    expect(groups[0]).toEqual({
      kind: 'conflicts',
      name: 'Conflicts',
      scope: { layer: 'unstaged' },
      files: [
        {
          path: 'src/both.go',
          status: '!',
          preview: 'conflict',
          original: undefined,
          conflictPair: 'UU',
        },
        {
          path: 'src/deleted_by_them.go',
          status: '!',
          preview: 'conflict',
          original: undefined,
          conflictPair: 'UD',
        },
        {
          path: 'src/both_deleted.go',
          status: '!',
          preview: 'conflict',
          original: undefined,
          conflictPair: 'DD',
        },
      ],
    });
    expect(groups[1]?.files.map((file) => file.path)).toEqual(['src/staged.go']);
    expect(groups[2]?.files.map((file) => file.path)).toEqual(['src/unstaged.go']);
    expect(counts).toEqual({ staged: 1, unstaged: 1 });

    // Assert only both-deleted (DD) conflicts are treated as absent on disk, keeping UD openable.
    expect(deleted.has('src/both_deleted.go')).toBe(true);
    expect(deleted.has('src/deleted_by_them.go')).toBe(false);
    expect(deleted.has('src/both.go')).toBe(false);

    // Assert stepping visits Conflicts, Staged, Changes, and Committed once each without switching layers.
    expect(stepping).toEqual([
      { layer: 'unstaged', path: 'src/both.go' },
      { layer: 'unstaged', path: 'src/deleted_by_them.go' },
      { layer: 'unstaged', path: 'src/both_deleted.go' },
      { layer: 'staged', path: 'src/staged.go' },
      { layer: 'unstaged', path: 'src/unstaged.go' },
      { layer: 'committed', base: 'refs/remotes/origin/master', path: 'README.md' },
    ]);
  });
});
