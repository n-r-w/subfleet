import { fireEvent, screen, within } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import { browse } from '../test/shell';
import { peer } from '../test/workbench';

vi.mock('@pierre/diffs/react', () => {
  throw new Error('Diff chunk unavailable');
});

describe('Managed workbench', () => {
  // An unavailable diff renderer does not remove navigation or the rest of the Workbench.
  it('contains a rejected lazy diff and keeps Back usable', async () => {
    // Arrange a text file with a hunk so opening it loads the rejected module.
    const file = { path: 'src/Header.tsx', worktree: { status: 'M' }, index: {}, preview: 'text' };
    peer((path) => {
      if (path.split('?')[0] === 'tasks/orch-alpha/changes')
        return Response.json({ root: '/actual', branch: 'main', files: [file], workspaces: [] });
      if (path.startsWith('tasks/orch-alpha/diff?'))
        return Response.json({
          file,
          worktree: '--- a/src/Header.tsx\n+++ b/src/Header.tsx\n@@ -1 +1 @@\n-old\n+new',
        });
    });
    browse('/tasks/orch-alpha');

    // Act by opening the hunk from the workbench inspector.
    fireEvent.click(await screen.findByRole('button', { name: 'Changes' }));
    fireEvent.click(await screen.findByRole('button', { name: /Header\.tsx/ }));

    // Assert the failure is inline with a recovery action and Back still works.
    const diff = within(await screen.findByRole('region', { name: 'Diff' }));
    expect(await diff.findByText('The diff preview could not be loaded.')).toBeVisible();
    expect(diff.getByRole('button', { name: 'Reload page' })).toBeVisible();
    expect(diff.getByText('Header.tsx')).toBeVisible();
    fireEvent.click(diff.getByRole('button', { name: 'Back' }));
    expect(screen.queryByRole('region', { name: 'Diff' })).toBeNull();
    expect(screen.getByRole('button', { name: /Header\.tsx/ })).toBeVisible();
    expect(screen.getByLabelText('Instruction')).toBeVisible();
  });
});
