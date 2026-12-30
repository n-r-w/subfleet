import { describe, expect, it } from 'vitest';
import { ancestorDirectories } from '../../state/useFileBrowser';
import { projectFileTarget, showInFilesLabels } from './changeFiles';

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
