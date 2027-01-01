import { act, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { App as AntApp, ConfigProvider } from 'antd';
import { useRef, useState } from 'react';
import {
  createMemoryRouter,
  Link,
  Outlet,
  RouterProvider,
  useLocation,
  useNavigate,
} from 'react-router';
import { describe, expect, it, vi } from 'vitest';
import { NavigationRouter } from '../test/NavigationRouter';
import { DirtyGuardProvider, useDirtyGuard, useDirtyGuardRegistration } from './DirtyGuardContext';
import { NavigationHistoryProvider } from './NavigationHistoryContext';

/** Minimal harness exposing guard registration and a guarded navigation trigger. */
function GuardHarness({
  label = 'main.go',
  initialDirty,
  isSaving,
  onSave,
  onDiscard,
  onNavigate,
  onCancel,
}: {
  label?: string;
  initialDirty: boolean;
  isSaving?: () => boolean;
  onSave: () => Promise<boolean>;
  onDiscard: () => void;
  onNavigate: () => void;
  onCancel?: () => void;
}) {
  const [dirty, setDirty] = useState(initialDirty);
  const dirtyRef = useRef(initialDirty);
  const { confirmNavigation } = useDirtyGuard();
  useDirtyGuardRegistration(
    {
      isDirty: () => dirtyRef.current,
      isSaving,
      save: async () => {
        const ok = await onSave();
        if (ok) {
          dirtyRef.current = false;
          setDirty(false);
        }
        return ok;
      },
      discard: () => {
        onDiscard();
        dirtyRef.current = false;
        setDirty(false);
      },
      label,
    },
    dirty,
  );
  return (
    <button type="button" onClick={() => confirmNavigation(onNavigate, onCancel)}>
      Leave
    </button>
  );
}

function renderHarness(props: Parameters<typeof GuardHarness>[0]) {
  return render(
    <ConfigProvider theme={{ token: { motion: false } }}>
      <AntApp>
        <NavigationRouter>
          <DirtyGuardProvider>
            <GuardHarness {...props} />
          </DirtyGuardProvider>
        </NavigationRouter>
      </AntApp>
    </ConfigProvider>,
  );
}

/** Root layout mounting DirtyGuardProvider inside a data router. */
function DataRouterRootLayout() {
  return (
    <NavigationHistoryProvider storage={null} getBrowserBounds={() => ({})}>
      <DirtyGuardProvider>
        <Outlet />
      </DirtyGuardProvider>
    </NavigationHistoryProvider>
  );
}

/** Dirty file route used to verify data-router blocking on Link and browser Back navigation. */
function DirtyFilePage({
  isSaving,
  onSave,
  onDiscard,
}: {
  /** Optional in-flight save predicate for deferred router-blocker tests. */
  isSaving?: () => boolean;
  /** Save handler invoked when the guard modal chooses Save. */
  onSave: () => Promise<boolean>;
  /** Discard handler invoked when the guard modal chooses Discard. */
  onDiscard: () => void;
}) {
  const location = useLocation();
  const navigate = useNavigate();
  const [dirty, setDirty] = useState(true);
  const dirtyRef = useRef(true);
  useDirtyGuardRegistration(
    {
      isDirty: () => dirtyRef.current,
      isSaving,
      save: async () => {
        const ok = await onSave();
        if (ok) {
          dirtyRef.current = false;
          setDirty(false);
        }
        return ok;
      },
      discard: () => {
        onDiscard();
        dirtyRef.current = false;
        setDirty(false);
      },
      label: 'app.ts',
    },
    dirty,
  );
  return (
    <div>
      <output data-testid="loc">{`${location.pathname}${location.search}${location.hash}`}</output>
      <Link to="/files/tok1#L42">Same file hash</Link>
      <button
        type="button"
        onClick={() => void navigate('/files/tok1?panel=changes', { replace: true })}
      >
        Switch panel
      </button>
      <Link to="/other">Other route</Link>
    </div>
  );
}

describe('DirtyGuardContext', () => {
  // Each endangered draft is independently readable.
  it('lists every named draft in the confirmation', async () => {
    // Arrange
    const props = { initialDirty: true, onSave: vi.fn(), onDiscard: vi.fn(), onNavigate: vi.fn() };
    render(
      <AntApp>
        <NavigationRouter>
          <DirtyGuardProvider>
            <GuardHarness {...props} />
            <GuardHarness {...props} label="other.ts" />
          </DirtyGuardProvider>
        </NavigationRouter>
      </AntApp>,
    );
    // Act
    const [leave] = screen.getAllByRole('button', { name: 'Leave' });
    if (!leave) throw Error('Missing leave action');
    fireEvent.click(leave);
    // Assert
    expect((await screen.findAllByRole('listitem')).map((item) => item.textContent)).toEqual([
      'main.go',
      'other.ts',
    ]);
  });
  // Clean buffers run navigation synchronously without opening a confirmation modal.
  it('proceeds immediately without prompting when the active editor is clean', () => {
    // Arrange a clean registered editor.
    const onNavigate = vi.fn();
    renderHarness({
      initialDirty: false,
      onSave: vi.fn().mockResolvedValue(true),
      onDiscard: vi.fn(),
      onNavigate,
    });

    // Act by triggering guarded navigation.
    fireEvent.click(screen.getByRole('button', { name: 'Leave' }));

    // Assert navigation ran immediately with no modal shown.
    expect(onNavigate).toHaveBeenCalledOnce();
    expect(screen.queryByRole('dialog')).toBeNull();
  });

  // Choosing Save proceeds only when save succeeds and leaves the buffer clean.
  it('awaits Save and proceeds only when save succeeds and clears dirty state', async () => {
    // Arrange a dirty editor whose save succeeds.
    const onNavigate = vi.fn();
    const onSave = vi.fn().mockResolvedValue(true);
    renderHarness({
      initialDirty: true,
      onSave,
      onDiscard: vi.fn(),
      onNavigate,
    });

    // Act by triggering navigation and clicking Save.
    fireEvent.click(screen.getByRole('button', { name: 'Leave' }));
    expect(await screen.findByText(/main\.go/)).toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: 'Save' }));

    // Assert save ran and navigation proceeded once clean.
    await waitFor(() => expect(onNavigate).toHaveBeenCalledOnce());
    expect(onSave).toHaveBeenCalledOnce();
  });

  // A failed save cancels navigation so the user can resolve the inline error or conflict.
  it('aborts navigation when Save fails', async () => {
    // Arrange a dirty editor whose save rejects with conflict/failure.
    const onNavigate = vi.fn();
    const onSave = vi.fn().mockResolvedValue(false);
    renderHarness({
      initialDirty: true,
      onSave,
      onDiscard: vi.fn(),
      onNavigate,
    });

    // Act by clicking Save in the confirmation modal.
    fireEvent.click(screen.getByRole('button', { name: 'Leave' }));
    fireEvent.click(await screen.findByRole('button', { name: 'Save' }));

    // Assert the modal closes without executing navigation.
    await waitFor(() => expect(onSave).toHaveBeenCalledOnce());
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    expect(onNavigate).not.toHaveBeenCalled();
  });

  // Choosing Discard calls discard and proceeds; Cancel stays on the current view.
  it('handles Discard and Cancel actions and manages beforeunload strictly while dirty', async () => {
    // Arrange a dirty editor.
    const onNavigate = vi.fn();
    const onDiscard = vi.fn();
    renderHarness({
      initialDirty: true,
      onSave: vi.fn().mockResolvedValue(true),
      onDiscard,
      onNavigate,
    });

    // Act: dispatch beforeunload while dirty and verify it calls preventDefault.
    const dirtyUnload = new Event('beforeunload', { cancelable: true });
    window.dispatchEvent(dirtyUnload);
    expect(dirtyUnload.defaultPrevented).toBe(true);

    // Act: open guard and choose Cancel.
    fireEvent.click(screen.getByRole('button', { name: 'Leave' }));
    fireEvent.click(await screen.findByRole('button', { name: 'Cancel' }));
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    expect(onDiscard).not.toHaveBeenCalled();
    expect(onNavigate).not.toHaveBeenCalled();

    // Act: reopen guard and choose Discard.
    fireEvent.click(screen.getByRole('button', { name: 'Leave' }));
    fireEvent.click(await screen.findByRole('button', { name: 'Discard' }));

    // Assert discard and navigation ran, and beforeunload is no longer prevented.
    await waitFor(() => expect(onNavigate).toHaveBeenCalledOnce());
    expect(onDiscard).toHaveBeenCalledOnce();
    const cleanUnload = new Event('beforeunload', { cancelable: true });
    await act(async () => {
      window.dispatchEvent(cleanUnload);
    });
    expect(cleanUnload.defaultPrevented).toBe(false);
  });

  // Data-router blocking guards browser Back (POP) and direct Link transitions without double prompts.
  it('blocks browser Back and Link navigation inside a data router while allowing non-destructive jumps', async () => {
    // Arrange a createMemoryRouter app with a dirty editor on /files/tok1 and a sibling route /other.
    const onSave = vi.fn().mockResolvedValue(false);
    const onDiscard = vi.fn();

    const router = createMemoryRouter(
      [
        {
          element: <DataRouterRootLayout />,
          children: [
            { path: '/start', element: <div data-testid="start">Start</div> },
            {
              path: '/files/:token',
              element: <DirtyFilePage onSave={onSave} onDiscard={onDiscard} />,
            },
            { path: '/other', element: <div data-testid="other">Other</div> },
          ],
        },
      ],
      { initialEntries: ['/start', '/files/tok1?panel=files'], initialIndex: 1 },
    );

    render(
      <ConfigProvider theme={{ token: { motion: false } }}>
        <AntApp>
          <RouterProvider router={router} />
        </AntApp>
      </ConfigProvider>,
    );

    // Act & Assert: same-file hash jump is allowed without prompting.
    fireEvent.click(screen.getByRole('link', { name: 'Same file hash' }));
    await waitFor(() => expect(screen.getByTestId('loc')).toHaveTextContent('/files/tok1#L42'));
    expect(screen.queryByRole('dialog')).toBeNull();

    // Act & Assert: same-document POP keeps the draft alive.
    await act(async () => {
      await router.navigate(-1);
    });
    expect(router.state.location.search).toBe('?panel=files');
    await act(async () => {
      await router.navigate(1);
    });
    // Act & Assert: browser Back (POP) to /start is blocked; Cancel keeps URL and draft intact.
    await act(async () => {
      await router.navigate(-2);
    });
    expect(await screen.findByText(/app\.ts/)).toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: 'Cancel' }));
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    expect(screen.getByTestId('loc')).toHaveTextContent('/files/tok1#L42');

    // Act & Assert: Link navigation to /other is blocked; failed Save keeps URL intact.
    fireEvent.click(screen.getByRole('link', { name: 'Other route' }));
    fireEvent.click(await screen.findByRole('button', { name: 'Save' }));
    await waitFor(() => expect(onSave).toHaveBeenCalledOnce());
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    expect(screen.getByTestId('loc')).toHaveTextContent('/files/tok1#L42');

    // Act & Assert: browser Back with Discard navigates once to /start with no second prompt.
    await act(async () => {
      await router.navigate(-2);
    });
    fireEvent.click(await screen.findByRole('button', { name: 'Discard' }));
    expect(await screen.findByTestId('start')).toBeInTheDocument();
    expect(onDiscard).toHaveBeenCalledOnce();
    expect(screen.queryByRole('dialog')).toBeNull();
  });

  // Two drafts share a decision, including partial save failure.
  it.each([
    ['Cancel', true, false],
    ['Discard all', true, true],
    ['Save all', true, true],
    ['Save all', false, false],
  ] as const)('handles %s with second save success %s', async (action, ok, leaves) => {
    // Arrange
    const discard = vi.fn(),
      save = vi.fn().mockResolvedValueOnce(true).mockResolvedValueOnce(ok),
      leave = vi.fn();
    const props = { initialDirty: true, onSave: save, onDiscard: discard, onNavigate: leave };
    render(
      <ConfigProvider theme={{ token: { motion: false } }}>
        <AntApp>
          <NavigationRouter>
            <DirtyGuardProvider>
              <GuardHarness {...props} />
              <GuardHarness {...props} />
            </DirtyGuardProvider>
          </NavigationRouter>
        </AntApp>
      </ConfigProvider>,
    );
    // Act
    const [leaveButton] = screen.getAllByRole('button', { name: 'Leave' });
    if (!leaveButton) throw Error('Missing leave action');
    fireEvent.click(leaveButton);
    fireEvent.click(await screen.findByRole('button', { name: action }));
    // Assert
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    expect(discard).toHaveBeenCalledTimes(action === 'Discard all' ? 2 : 0);
    expect(save).toHaveBeenCalledTimes(action === 'Save all' ? 2 : 0);
    expect(leave).toHaveBeenCalledTimes(leaves ? 1 : 0);
  });
  // A stale save must not proceed or reset a newer blocked departure.
  it('keeps the newest blocker live across an earlier save', async () => {
    // Arrange
    let finish!: (ok: boolean) => void;
    const pending = new Promise<boolean>((resolve) => {
      finish = resolve;
    });
    const router = createMemoryRouter(
      [
        {
          element: <DataRouterRootLayout />,
          children: [
            {
              path: '/files/:token',
              element: <DirtyFilePage onSave={() => pending} onDiscard={vi.fn()} />,
            },
            { path: '*', element: <div /> },
          ],
        },
      ],
      { initialEntries: ['/files/a'] },
    );
    render(
      <ConfigProvider theme={{ token: { motion: false } }}>
        <AntApp>
          <RouterProvider router={router} />
        </AntApp>
      </ConfigProvider>,
    );
    // Act
    await act(async () => {
      await router.navigate('/first');
    });
    fireEvent.click(await screen.findByRole('button', { name: 'Save' }));
    fireEvent.keyDown(screen.getByRole('dialog'), { key: 'Escape', keyCode: 27 });
    expect(screen.getByRole('button', { name: 'Discard' })).toBeDisabled();
    await act(async () => {
      await router.navigate('/second');
    });
    await act(async () => finish(true));
    // Assert
    expect(router.state.location.pathname).toBe('/files/a');
    fireEvent.click(await screen.findByRole('button', { name: 'Discard' }));
    await waitFor(() => expect(router.state.location.pathname).toBe('/second'));
  });

  // Joins an in-flight save before prompting only the remaining non-saving dirty draft.
  it('joins an in-flight save first and then prompts remaining dirty drafts', async () => {
    // Arrange
    let finishInFlight!: (ok: boolean) => void;
    let inFlight = true;
    const inFlightSave = vi.fn(
      () =>
        new Promise<boolean>((resolve) => {
          finishInFlight = (ok) => {
            inFlight = false;
            resolve(ok);
          };
        }),
    );
    const inFlightDiscard = vi.fn();
    const otherSave = vi.fn().mockResolvedValue(true);
    const otherDiscard = vi.fn();
    const leave = vi.fn();
    const cancel = vi.fn();
    render(
      <ConfigProvider theme={{ token: { motion: false } }}>
        <AntApp>
          <NavigationRouter>
            <DirtyGuardProvider>
              <GuardHarness
                label="Settings"
                initialDirty
                isSaving={() => inFlight}
                onSave={inFlightSave}
                onDiscard={inFlightDiscard}
                onNavigate={leave}
                onCancel={cancel}
              />
              <GuardHarness
                label="main.go"
                initialDirty
                onSave={otherSave}
                onDiscard={otherDiscard}
                onNavigate={leave}
                onCancel={cancel}
              />
            </DirtyGuardProvider>
          </NavigationRouter>
        </AntApp>
      </ConfigProvider>,
    );

    // Act: leave while Settings is mid-save and main.go still has unsaved edits.
    const [leaveButton] = screen.getAllByRole('button', { name: 'Leave' });
    if (!leaveButton) throw Error('Missing leave action');
    fireEvent.click(leaveButton);

    // Assert: no Discard modal appears while the in-flight save is pending.
    expect(inFlightSave).toHaveBeenCalledOnce();
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(leave).not.toHaveBeenCalled();

    // Act: finish Settings save; assert only main.go is prompted and discarding proceeds.
    await act(async () => finishInFlight(true));
    const dialog = await screen.findByRole('dialog');
    expect(dialog).toHaveTextContent('Save or discard your changes to main.go before leaving?');
    fireEvent.click(screen.getByRole('button', { name: 'Discard' }));

    await waitFor(() => expect(leave).toHaveBeenCalledOnce());
    expect(inFlightDiscard).not.toHaveBeenCalled();
    expect(otherDiscard).toHaveBeenCalledOnce();
    expect(cancel).not.toHaveBeenCalled();
  });

  // Cancels departure without prompting other drafts when an in-flight save fails.
  it('cancels navigation when a joined in-flight save fails', async () => {
    // Arrange
    let finishInFlight!: (ok: boolean) => void;
    let inFlight = true;
    const inFlightSave = vi.fn(
      () =>
        new Promise<boolean>((resolve) => {
          finishInFlight = (ok) => {
            inFlight = false;
            resolve(ok);
          };
        }),
    );
    const otherDiscard = vi.fn();
    const leave = vi.fn();
    const cancel = vi.fn();
    render(
      <ConfigProvider theme={{ token: { motion: false } }}>
        <AntApp>
          <NavigationRouter>
            <DirtyGuardProvider>
              <GuardHarness
                label="Settings"
                initialDirty
                isSaving={() => inFlight}
                onSave={inFlightSave}
                onDiscard={vi.fn()}
                onNavigate={leave}
                onCancel={cancel}
              />
              <GuardHarness
                label="main.go"
                initialDirty
                onSave={vi.fn().mockResolvedValue(true)}
                onDiscard={otherDiscard}
                onNavigate={leave}
                onCancel={cancel}
              />
            </DirtyGuardProvider>
          </NavigationRouter>
        </AntApp>
      </ConfigProvider>,
    );

    // Act: trigger departure while Settings is mid-save and then fail that save.
    const [leaveButton] = screen.getAllByRole('button', { name: 'Leave' });
    if (!leaveButton) throw Error('Missing leave action');
    fireEvent.click(leaveButton);
    await act(async () => finishInFlight(false));

    // Assert: navigation cancels cleanly without prompting or discarding main.go.
    await waitFor(() => expect(cancel).toHaveBeenCalledOnce());
    expect(leave).not.toHaveBeenCalled();
    expect(otherDiscard).not.toHaveBeenCalled();
    expect(screen.queryByRole('dialog')).toBeNull();
  });

  // A newer router transition supersedes an earlier transition waiting on an in-flight save.
  it('hands off an in-flight save join to the newest blocked router transition', async () => {
    // Arrange
    let finish!: (ok: boolean) => void;
    let inFlight = true;
    const pending = new Promise<boolean>((resolve) => {
      finish = (ok) => {
        inFlight = false;
        resolve(ok);
      };
    });
    const router = createMemoryRouter(
      [
        {
          element: <DataRouterRootLayout />,
          children: [
            {
              path: '/files/:token',
              element: (
                <DirtyFilePage
                  isSaving={() => inFlight}
                  onSave={() => pending}
                  onDiscard={vi.fn()}
                />
              ),
            },
            { path: '*', element: <div /> },
          ],
        },
      ],
      { initialEntries: ['/files/a'] },
    );
    render(
      <ConfigProvider theme={{ token: { motion: false } }}>
        <AntApp>
          <RouterProvider router={router} />
        </AntApp>
      </ConfigProvider>,
    );

    // Act: start two route departures while the save is still pending, then complete the save.
    await act(async () => {
      await router.navigate('/first');
    });
    expect(screen.queryByRole('dialog')).toBeNull();
    await act(async () => {
      await router.navigate('/second');
    });
    await act(async () => finish(true));

    // Assert: only the newest destination proceeds once the in-flight save clears the draft.
    await waitFor(() => expect(router.state.location.pathname).toBe('/second'));
    expect(screen.queryByRole('dialog')).toBeNull();
  });
});
