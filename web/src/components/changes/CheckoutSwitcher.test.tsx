import { fireEvent, render, renderHook, screen, waitFor, within } from '@testing-library/react';
import { expect, it, vi } from 'vitest';
import { usePopupHeight } from '../ui/popupAlign';
import { InspectorCheckoutBar } from './InspectorCheckoutBar';

// The list uses the larger side, including space exceeding a typical dialog height.
it('fits checkout lists above or below the trigger as the viewport changes', () => {
  // Arrange
  const trigger = document.createElement('button');
  vi.spyOn(trigger, 'getBoundingClientRect').mockReturnValue(new DOMRect(0, 480, 100, 26));
  try {
    // Act
    vi.stubGlobal('innerHeight', 1200);
    const ref = { current: trigger };
    const { result, rerender } = renderHook((open: boolean) => usePopupHeight(open, ref), {
      initialProps: false,
    });
    rerender(true);
    const below = result.current;
    vi.stubGlobal('innerHeight', 600);
    fireEvent(window, new Event('resize'));
    // Assert
    expect(below).toBe(678);
    expect(result.current).toBe(464);
  } finally {
    vi.unstubAllGlobals();
  }
});
// A linked chat may be inspecting the main checkout.
it('hides the quiet root and returns from a main alternate', () => {
  // Arrange
  const select = vi.fn();
  const props = {
    select,
    refresh: vi.fn(),
    root: { physical_cwd: '/chat', branch: 'chat', is_main: false },
    activeWorkspaces: [],
    removedWorkspaces: [],
  };
  const { container, rerender } = render(<InspectorCheckoutBar {...props} />);
  expect(container).toBeEmptyDOMElement();
  // Act
  rerender(
    <InspectorCheckoutBar
      {...props}
      worktreePath="/main"
      activeWorkspaces={[{ physical_cwd: '/main', worktree_path: '/main', is_main: true }]}
    />,
  );
  // Assert
  expect(screen.getByTitle('/main').querySelector('[data-entity="project"]')).toBeTruthy();
  fireEvent.click(screen.getByRole('button', { name: 'Back to chat' }));
  expect(select).toHaveBeenCalledWith({ kind: 'root' });
});
// Shared rows retain the exact Detail member, not the first sibling.
it('filters five live alternatives and groups archived sessions', async () => {
  // Arrange
  const select = vi.fn(),
    refresh = vi.fn();
  const activeWorkspaces = [
    { physical_cwd: '/group', branch: 'feature', session_ids: ['a', 'b'] },
    ...Array.from({ length: 4 }, (_, i) => ({ physical_cwd: `/w${i}`, worktree_path: `/w${i}` })),
  ];
  render(
    <InspectorCheckoutBar
      root={{ physical_cwd: '/chat' }}
      {...{ activeWorkspaces, select, refresh }}
      detailSession="b"
      removedWorkspaces={[{ physical_cwd: '/gone', session_ids: ['gone'] }]}
    />,
  );
  // Act
  fireEvent.click(screen.getByRole('button', { name: /Switch checkout/ }));
  const popup = within(await screen.findByRole('dialog'));
  // Assert
  expect(refresh).toHaveBeenCalledOnce();
  await waitFor(() => expect(popup.getByText('Other worktrees')).toBeVisible());
  expect(popup.getByText('×2')).toBeVisible();
  expect(popup.getByText('Removed subagent checkouts').closest('details')).not.toHaveAttribute(
    'open',
  );
  fireEvent.change(popup.getByRole('searchbox'), { target: { value: 'feature' } });
  expect(popup.queryByText('Other worktrees')).toBeNull();
  fireEvent.click(popup.getByText('feature'));
  expect(select).toHaveBeenCalledWith({ kind: 'session', sessionId: 'b' });
});
