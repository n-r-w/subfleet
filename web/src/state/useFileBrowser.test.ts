import { act, renderHook } from '@testing-library/react';
import { expect, it } from 'vitest';
import { type WorkspaceTarget, workspaceTargetKey } from '../api/types';
import { matchesRemovedWorkspace, useFileBrowser } from './useFileBrowser';

// A path identical to a retired session is still a separate owner.
it('retires member and grant keys only', () => {
  const event = { kind: 'member', session_id: 'a:b' } as const;
  expect(matchesRemovedWorkspace('task:t:session:a%3Ab', event)).toBe(true);
  expect(matchesRemovedWorkspace('member:a%3Ab', event)).toBe(true);
  expect(matchesRemovedWorkspace('task:t:path:a%3Ab', event)).toBe(false);
});
// Registration changes the selector, not the current file.
it('moves the active file into the registered scope', () => {
  // Arrange
  const target = { kind: 'project', projectKey: 'p', worktreePath: '/a' } as const;
  const registered = { kind: 'project', projectKey: 'p', worktreeId: 'id' } as const;
  const { result, rerender } = renderHook((t: WorkspaceTarget) => useFileBrowser(t), {
    initialProps: target as WorkspaceTarget,
  });
  act(() => result.current.revealProjectFile('a/b'));
  // Act
  act(() => result.current.rekeyScope(workspaceTargetKey(target), workspaceTargetKey(registered)));
  rerender(registered);
  // Assert
  expect(result.current.state.project.selectedPath).toBe('a/b');
});
