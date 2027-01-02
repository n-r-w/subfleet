import { EditorView } from '@codemirror/view';
import { act, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { App as AntApp, ConfigProvider } from 'antd';
import { StrictMode } from 'react';
import { createMemoryRouter, type Location, RouterProvider } from 'react-router';
import { beforeEach, expect, it, vi } from 'vitest';
import * as client from '../api/client';
import { toCodePosition } from '../components/codenav/host';
import { useCodeNavigation } from '../components/codenav/useCodeNavigation';
import { DirtyGuardProvider, useDirtyGuard } from './DirtyGuardContext';
import { NavigationHistoryProvider, useNavigationHistory } from './NavigationHistoryContext';
import type { BrowserHistoryBounds } from './navigationHistory';

const snapshot = {
  kind: 'file',
  documentKey: 'file',
  mode: 'raw',
  scrollLeft: 10,
  scrollTop: 42,
} as const;
const reveal = { kind: 'lines', lineStart: 4 } as const;
const destination = { line: 1, character: 2, end_line: 1, end_character: 3 };
beforeEach(() => sessionStorage.clear());
function Probe({
  report,
}: {
  report: (
    history: ReturnType<typeof useNavigationHistory>,
    lookup: ReturnType<typeof useCodeNavigation>,
    register: ReturnType<typeof useDirtyGuard>['register'],
  ) => void;
}) {
  const history = useNavigationHistory();
  const lookup = useCodeNavigation(
    { source: { token: 'a' }, revision: { expected_hash: 'hash' }, path: 'a.ts', onJump: vi.fn() },
    undefined,
    history.visitId,
  );
  report(history, lookup, useDirtyGuard().register);
  return null;
}
async function mount(
  initial: Partial<Location> = {
    pathname: '/tasks/t',
    search: '?panel=files',
    hash: '#L4',
    state: { extra: 1 },
  },
  getBrowserBounds: () => BrowserHistoryBounds = () => ({}),
) {
  let history!: ReturnType<typeof useNavigationHistory>;
  let register!: ReturnType<typeof useDirtyGuard>['register'];
  let lookup!: ReturnType<typeof useCodeNavigation>;
  const router = createMemoryRouter(
    [
      {
        path: '*',
        element: (
          <NavigationHistoryProvider getBrowserBounds={getBrowserBounds}>
            <DirtyGuardProvider>
              <Probe
                report={(value, active, subscribe) => {
                  register = subscribe;
                  history = value;
                  lookup = active;
                }}
              />
            </DirtyGuardProvider>
          </NavigationHistoryProvider>
        ),
      },
    ],
    { initialEntries: [initial] },
  );
  const navigate = vi.spyOn(router, 'navigate');
  const view = render(
    <StrictMode>
      <ConfigProvider theme={{ token: { motion: false } }}>
        <AntApp>
          <RouterProvider router={router} />
        </AntApp>
      </ConfigProvider>
    </StrictMode>,
  );
  const location = () => router.state.location;
  await waitFor(() => expect(location().state?.nav?.visitId).toBeTruthy());
  return {
    nav: () => history,
    register,
    lookup: () => lookup,
    navigate,
    location,
    unmount: view.unmount,
    go: async (to: string | number, state?: unknown, replace = false) =>
      act(async () => {
        if (typeof to === 'number') await router.navigate(to);
        else await router.navigate(to, { state, replace });
      }),
  };
}
// A new visit to the same file must invalidate outstanding editor requests.
it('cancels a pending lookup on same-document push', async () => {
  // Arrange
  const { nav, go, lookup } = await mount({ pathname: '/files/a' });
  const request = vi.spyOn(client, 'navigateCode').mockImplementation(() => new Promise(() => {}));
  const view = new EditorView();
  try {
    const range = { line: 1, character: 2, end_line: 1, end_character: 3 };
    // Act
    act(() => lookup().findReferences?.(view, { range, left: 0, top: 0 }));
    await go('/files/a', nav().buildPushState());
    // Assert
    expect(request.mock.calls[0]?.[2]?.aborted).toBe(true);
  } finally {
    view.destroy();
    request.mockRestore();
  }
});
// Only coordinates belong in the persisted origin.
it('projects plain coordinates from a resolved symbol', () => {
  // Arrange
  const range = { line: 1, character: 2, end_line: 1, end_character: 3 };
  const hit = { ...range, token: 'a' };
  // Act
  const position = toCodePosition(hit);
  // Assert
  expect(position).toEqual(range);
});
// The toolbar and Close share live predecessor bounds.
it('stops offering a previous visit after browser eviction', async () => {
  // Arrange
  const bounds = { currentIndex: 0 };
  const { nav, go, navigate } = await mount({ pathname: '/tasks/t' }, () => bounds);
  bounds.currentIndex = 1;
  await go('/tasks/t?grant=file', nav().buildPushState());
  const back = nav().controls.back;
  expect(back).toBeDefined();
  expect(nav().getLiveWorkbenchAnchors().rootClosePopOffset).toBe(1);

  // Act: browser retention changes between render and click.
  bounds.currentIndex = 0;
  navigate.mockClear();
  back?.();

  // Assert
  expect(navigate).not.toHaveBeenCalled();
  expect(nav().getLiveWorkbenchAnchors()).toMatchObject({
    canStepBack: false,
    rootClosePopOffset: null,
  });
});
// A copied tab can retain snapshots without retaining their browser entries.
it('rechecks browser bounds before traversing a restored trail', async () => {
  // Arrange: reload at the first of two known visits.
  const first = await mount();
  await first.go('/tasks/b', first.nav().buildPushState());
  await first.go(-1);
  first.unmount();
  const bounds = { currentIndex: 0, canGoForward: true };
  const restored = await mount(first.location(), () => bounds);
  const forward = restored.nav().controls.forward;
  expect(forward).toBeDefined();

  // Act: the browser no longer exposes the successor.
  bounds.canGoForward = false;
  forward?.();
  restored.unmount();
  const copy = await mount(first.location(), () => bounds);

  // Assert
  expect(restored.navigate).not.toHaveBeenCalled();
  expect(copy.nav().controls.forward).toBeUndefined();
});

// Initial tagging must survive Strict Mode without duplicating history writes.
it('seeds once and preserves pending reveals only until acknowledged', async () => {
  // Arrange
  const { nav, navigate, location, go } = await mount();
  expect(navigate).toHaveBeenCalledTimes(1);
  expect(location()).toMatchObject({ hash: '#L4', search: '?panel=files', state: { extra: 1 } });
  const state = nav().buildPushState(reveal, { extra: 2 });
  // Act
  await go('/tasks/t?grant=a', state);
  await go('?grant=a&panel=files', nav().buildPreferenceReplaceState(location()), true);
  expect(location().state).toEqual(state);
  nav().acknowledgeReveal(state.nav.visitId);
  await go('?grant=a&panel=changes', nav().buildPreferenceReplaceState(location()), true);
  // Assert
  expect(location().state).toEqual({ extra: 2, nav: { visitId: state.nav.visitId } });
  expect(nav().getLiveWorkbenchAnchors().basePopOffset).toBe(1);
});
// Matching jumps save the departing selection; commands are not arrival state.
it('commits origins and commands once and flushes active positions on pagehide', async () => {
  // Arrange
  const { nav, location, go, unmount } = await mount();
  const fromVisitId = location().state.nav.visitId;
  const state = nav().stageSymbolJump(destination, snapshot);
  const toVisitId = state.nav.visitId;
  const run = vi.fn();
  nav().stageCommand({ targetVisitId: toVisitId, run });
  // Act
  await go('/tasks/t?grant=a', state);
  expect(run).toHaveBeenCalledOnce();
  await go(-1);
  nav().stageCommand({ targetVisitId: toVisitId, run });
  await go(1);
  nav().registerActiveCapture(() => nav().positions.set(toVisitId, snapshot));
  window.dispatchEvent(new Event('pagehide'));
  unmount();
  const restored = await mount(location());
  // Assert
  expect(run).toHaveBeenCalledOnce();
  expect(restored.nav().positions.get(fromVisitId, 'file')).toEqual(snapshot);
  expect(restored.nav().positions.get(toVisitId, 'file')).toEqual(snapshot);
  expect(restored.nav().getLiveWorkbenchAnchors().basePopOffset).toBe(1);
});
// A blocked and cancelled symbol jump must leave the edited visit intact.
it('drops staged origin and command on blocker cancellation', async () => {
  // Arrange
  const { register, nav, go } = await mount({ pathname: '/tasks/t', search: '?grant=a' });
  const unregister = register({ isDirty: () => true, save: async () => false, discard: vi.fn() });
  const state = nav().stageSymbolJump(destination, snapshot);
  const fromVisitId = nav().visitId;
  const run = vi.fn();
  nav().stageCommand({ targetVisitId: state.nav.visitId, run });
  // Act
  await go('/tasks/t?grant=b', state);
  fireEvent.click(await screen.findByRole('button', { name: 'Cancel' }));
  await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
  expect(nav().visitId).toBe(fromVisitId);
  unregister();
  await go('/tasks/t?grant=b', state);
  // Assert
  expect(nav().positions.get(fromVisitId, 'file')).toBeUndefined();
  expect(run).not.toHaveBeenCalled();
});
// A different transition cancels staged work and replacement drops obsolete snapshots.
it('abandons mismatched origins and never runs a replace command', async () => {
  // Arrange
  const { nav, go, location } = await mount();
  const fromVisitId = location().state.nav.visitId;
  nav().stageSymbolJump(destination, snapshot);
  // Act
  await go('/tasks/t?grant=a', nav().buildPushState());
  expect(nav().positions.get(fromVisitId, 'file')).toBeUndefined();
  const old = location().state.nav.visitId;
  nav().positions.set(old, snapshot);
  const replacement = nav().buildSemanticReplaceState();
  const run = vi.fn();
  nav().stageCommand({ targetVisitId: replacement.nav.visitId, run });
  await go('/tasks/t', replacement, true);
  // Assert
  expect(run).not.toHaveBeenCalled();
  expect(nav().positions.get(old, 'file')).toBeUndefined();
  expect(nav().trail.entries).toHaveLength(2);
});

// A targeted close may traverse history or replace a cold inspection exactly once.
it('runs explicit close commands only on the matching traversal', async () => {
  // Arrange
  const { nav, go } = await mount();
  const targetVisitId = nav().visitId;
  await go('/tasks/t?grant=a', nav().buildPushState());
  const run = vi.fn();
  // Act
  nav().stageCommand({ targetVisitId, action: 'POP', run });
  await go(-1);
  await go(1);
  await go(-1);
  // Assert
  expect(run).toHaveBeenCalledOnce();
  // Act
  await go(1);
  nav().stageCommand({ targetVisitId, action: 'POP', run });
  await go('/tasks/t?grant=b', nav().buildPushState());
  await go(-1);
  await go(-1);
  expect(run).toHaveBeenCalledOnce();
  await go(1);
  const state = nav().buildSemanticReplaceState();
  nav().stageCommand({ targetVisitId: state.nav.visitId, action: 'REPLACE', run });
  await go('/tasks/t', state, true);
  // Assert
  expect(run).toHaveBeenCalledTimes(2);
});
