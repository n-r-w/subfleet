import { act, renderHook } from '@testing-library/react';
import type { PropsWithChildren } from 'react';
import { MemoryRouter, useLocation, useNavigate } from 'react-router';
import { expect, it, onTestFinished, vi } from 'vitest';
import { usePanels } from './usePanels';

/** Hosts the panel state at a real router location. */
function Router({ children }: PropsWithChildren) {
  return <MemoryRouter>{children}</MemoryRouter>;
}

// Desktop exposure includes both dock preference buckets, not the floating overlay.
it.each([
  [919, false],
  [920, true],
  [1119, true],
  [1120, true],
])('reports desktop capability independently of saved visibility at %i px', (width, desktop) => {
  // Arrange a viewport on one side of the responsive boundaries.
  vi.stubGlobal('innerWidth', width);
  onTestFinished(() => {
    vi.unstubAllGlobals();
  });
  const { result } = renderHook(usePanels, { wrapper: Router });

  // Act by closing the Inspector.
  act(() => result.current.activity.close());

  // Assert that closing a dock does not change the layout capability.
  expect(result.current.desktop).toBe(desktop);
  expect(result.current.activity.visible).toBe(false);
});

// Explicit opening is idempotent and a subsequent manual closure persists.
it('opens the Inspector explicitly without undoing a later manual closure', () => {
  // Arrange a manually closed Inspector.
  const { result, unmount } = renderHook(usePanels, { wrapper: Router });
  act(() => result.current.activity.close());

  // Act twice, as when another project is selected in an already open Inspector.
  act(() => result.current.activity.open());
  act(() => result.current.activity.open());

  // Assert that explicit opening does not toggle the panel off.
  expect(result.current.activity.visible).toBe(true);

  // Act by closing the panel and mounting a new Workbench.
  act(() => result.current.activity.close());
  unmount();
  const reopened = renderHook(usePanels, { wrapper: Router });

  // Assert that the latest manual preference wins.
  expect(reopened.result.current.activity.visible).toBe(false);
});

// A narrow inspection is visible even if the drawer was open on its earlier visit.
it('suppresses an Activity source when traversal returns to an inspection', () => {
  // Arrange
  vi.stubGlobal('innerWidth', 720);
  onTestFinished(() => {
    vi.unstubAllGlobals();
  });
  const { result } = renderHook(
    () => ({ panels: usePanels(!!useLocation().search), navigate: useNavigate() }),
    { wrapper: Router },
  );
  act(() => void result.current.navigate('/tasks/t?grant=file'));
  act(() => result.current.panels.activity.open());
  expect(result.current.panels.overlay).toBe('Activity');
  // Act
  act(() => void result.current.navigate('/tasks/t'));
  act(() => void result.current.navigate(-1));
  // Assert
  expect(result.current.panels.overlay).toBeUndefined();
});
