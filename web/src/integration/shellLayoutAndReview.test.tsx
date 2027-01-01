import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { describe, expect, it, onTestFinished, vi } from 'vitest';
import { checkoutState } from '../components/changes/fixtures.testdata';
import { registerMonitorShellHooks, SAMPLE_SESSIONS, snapshot } from '../test/monitorShell';
import { browse, detail, page, StubEventSource, task } from '../test/shell';

const terminalModule = vi.hoisted(() => ({ loaded: vi.fn() }));
vi.mock('../components/terminal/TerminalViewport', () => {
  terminalModule.loaded();
  return {
    defaultGrid: { cols: 80, rows: 24 },
    TerminalViewport: () => (
      <div className="sf-terminal-viewport">
        <textarea aria-label="Shell input" />
      </div>
    ),
  };
});

// Stubs clipboard writes without replacing navigator, which the patch renderer also uses.
function stubClipboard() {
  const writeText = vi.fn().mockResolvedValue(undefined);
  const descriptor = Object.getOwnPropertyDescriptor(navigator, 'clipboard');
  Object.defineProperty(navigator, 'clipboard', { configurable: true, value: { writeText } });
  onTestFinished(() => {
    if (descriptor) Object.defineProperty(navigator, 'clipboard', descriptor);
    else Reflect.deleteProperty(navigator, 'clipboard');
  });
  return writeText;
}

/** Supplies one local and one committed row to the real Workbench. */
function reviewComparisonFixture() {
  const local = {
    path: 'local.png',
    preview: 'binary',
    index: { status: '' },
    worktree: { status: 'M' },
  };
  const request = vi.fn(async (input: RequestInfo | URL) => {
    const url = new URL(String(input), location.origin);
    if (url.pathname.endsWith('/outcomes'))
      return Response.json({ outcomes_cut: 'boot:1', outcomes: [] });
    if (url.pathname.endsWith('/project-groups'))
      return Response.json({ groups: [], ungrouped_count: 0, total_project_count: 0 });
    if (url.pathname.endsWith('/changes')) {
      const base = url.searchParams.get('base') ?? 'origin/main';
      return Response.json({
        root: '/main',
        branch: 'feat',
        git_state: { ...checkoutState, base_ref: base },

        files: [local],
        committed: {
          base_ref: base,
          files: [{ path: 'history.png', status: 'M', preview: 'binary' }],
        },
      });
    }
    if (url.pathname.endsWith('/diff'))
      return Response.json({
        file: local,
        sections: [{ section: 'unstaged', kind: 'unavailable', editable: false }],
      });
    if (url.pathname.endsWith('/orch-alpha'))
      return Response.json({
        ...detail,
        task: { ...task, origin: 'registered', physical_cwd: '/main' },
      });
    return Response.json(page);
  });
  globalThis.fetch = request;
  return request;
}

describe('MonitorShell cached data preservation and timestamps', () => {
  registerMonitorShellHooks();

  // A disappeared path invalidates the previously usable Changes snapshot.
  it('explains a missing checkout in Changes and retries in place', async () => {
    // Arrange
    let missing = false;
    const normal = reviewComparisonFixture();
    globalThis.fetch = vi.fn(async (input) => {
      const url = new URL(String(input), location.origin);
      if (url.pathname.endsWith('/checkouts'))
        return Response.json({
          workspaces: [
            { physical_cwd: '/main', branch: 'main' },
            ...(missing
              ? []
              : [{ physical_cwd: '/linked', worktree_path: '/linked', branch: 'feat' }]),
          ],
        });
      if (url.pathname.endsWith('/changes') && missing)
        return Response.json(
          { code: 'missing_directory', error: 'lstat /linked' },
          { status: 422 },
        );
      return normal(input);
    });
    browse('/tasks/orch-alpha?panel=changes&worktree_path=/linked');
    const pane = within(await screen.findByRole('complementary', { name: 'Inspector' }));
    await pane.findByRole('button', { name: /local.png/ });
    // Act
    await waitFor(() =>
      expect(pane.getByLabelText('Refresh changes')).toHaveAttribute('aria-busy', 'false'),
    );
    missing = true;
    fireEvent.click(pane.getByLabelText('Refresh changes'));
    // Assert
    expect(await pane.findByRole('alert')).toHaveTextContent('Directory not found');
    expect(pane.queryByRole('button', { name: /local.png/ })).toBeNull();
    missing = false;
    fireEvent.click(pane.getByLabelText('Refresh changes'));
    await pane.findByRole('button', { name: /local.png/ });
  });

  // Reviews the selected checkout while retaining navigation back to the chat checkout.
  it('scopes changes and diff paging to the selected physical checkout and keeps review open independently', async () => {
    // Arrange server-deduplicated checkouts, including one unavailable checkout.
    localStorage.clear();
    const root = '/tmp/worktrees/other tree';
    const writeText = stubClipboard();
    let joined = false;
    let branch: string | undefined = 'fix/tax';
    const workspaces = [
      { physical_cwd: '/main', root: '/main', branch: 'trunk', is_main: true },
      {
        physical_cwd: '/tmp/worktrees/gone',
        session_ids: ['sf-old'],
        problem: { code: 'missing_directory', error: 'Directory vanished' },
      },
      {
        physical_cwd: '/bad',
        session_ids: ['sf-bad'],
        problem: { code: 'read_error', error: 'Permission denied' },
      },
      {
        physical_cwd: root,
        root,
        session_ids: ['sf-cached-1', 'sf-shared'],
        branch: 'fix/tax',
        is_main: false,
      },
    ];
    const files = ['src/a.ts', 'src/b.ts'].map((path) => ({
      path,
      original: path === 'src/a.ts' ? 'src/old.ts' : undefined,
      index: { status: path.endsWith('a.ts') ? 'R' : '', lines: { added: 1, removed: 2 } },
      worktree: { status: path.endsWith('a.ts') ? 'M' : '?', lines: { added: 2, removed: 0 } },
      preview: 'binary',
    }));
    const paths: string[] = [];
    let revoked = false;
    globalThis.fetch = vi.fn(async (input) => {
      const url = new URL(String(input), location.origin);
      if (url.pathname.endsWith('/outcomes'))
        return Response.json({ outcomes_cut: 'boot:1', outcomes: [] });
      if (url.pathname.endsWith('/project-groups'))
        return Response.json({ groups: [], ungrouped_count: 0, total_project_count: 0 });
      if (url.pathname.endsWith('/sf-cached-1')) return Response.json(snapshot);
      if (url.pathname.endsWith('/orch-alpha'))
        return Response.json({
          ...detail,
          task: { ...task, origin: 'registered', physical_cwd: '/main' },
          sessions: joined
            ? [
                ...SAMPLE_SESSIONS,
                { ...SAMPLE_SESSIONS[0], id: 'sf-shared', physical_cwd: '/main/sub' },
              ]
            : [],
        });
      if (url.pathname.endsWith('/checkouts'))
        return Response.json({ workspaces: joined ? workspaces : workspaces.slice(0, 1) });
      if (url.pathname.endsWith('/changes') && revoked)
        return Response.json({ code: 'protected', error: 'Checkout unavailable' }, { status: 403 });
      if (url.pathname.endsWith('/changes'))
        return Response.json(
          url.searchParams.get('session_id') === 'sf-cached-1'
            ? { root, branch, files }
            : { root: '/main', branch: 'trunk', restricted: true, files: [] },
        );
      if (url.pathname.endsWith('/diff')) {
        expect(url.searchParams.get('root')).toBe(root);
        expect(url.searchParams.get('session_id')).toBe('sf-cached-1');
        const path = url.searchParams.get('path') ?? '';
        paths.push(path);
        return Response.json({
          file: files.find((f) => f.path === path),
          sections: [{ section: 'unstaged', kind: 'unavailable', editable: false }],
        });
      }
      return Response.json({
        ...page,
        tasks: [
          { group_key: task.project.key, task: { ...task, physical_cwd: '/main/sub' } },
          {
            group_key: task.project.key,
            task: { ...task, id: 'other', title: 'Other checkout', physical_cwd: root },
          },
        ],
      });
    });
    // Act by opening Changes for the root chat.
    browse('/tasks/orch-alpha');
    fireEvent.click(await screen.findByRole('button', { name: 'Changes' }));
    // Assert the initial checkout metadata and diff state.
    expect(await screen.findByText(/restricted/i)).toBeVisible();
    expect(screen.queryByText(/clean|no local changes/i)).toBeNull();
    expect(
      within(screen.getByRole('complementary', { name: 'Inspector' })).getByText('/main'),
    ).toBeVisible();
    expect(screen.queryByRole('button', { name: /Switch checkout/ })).toBeNull();
    joined = true;
    act(() => StubEventSource.instances.at(-1)?.emitEvent('task_changed', {}));
    const switcher = await screen.findByRole('button', { name: 'Switch checkout (2)' });
    expect(switcher).toBeVisible();
    // Act by opening the header checkout switcher popover.
    fireEvent.click(switcher);
    const switcherDialog = await screen.findByRole('dialog', { name: 'Switch checkout' });
    await waitFor(() => expect(switcherDialog).toBeVisible());
    expect(within(switcherDialog).getByText('Subagent checkouts')).toBeVisible();
    expect(within(switcherDialog).getAllByRole('button', { name: /other tree/ })).toHaveLength(1);
    expect(within(switcherDialog).getByText('×2')).toBeVisible();
    expect(within(switcherDialog).getByText('Permission denied')).toBeVisible();
    expect(within(switcherDialog).getByTitle(root)).toHaveTextContent('…/worktrees/other tree');
    const removed = within(switcherDialog).getByTitle('/tmp/worktrees/gone');
    expect(removed).not.toBeVisible();
    const summary = within(switcherDialog).getByText('Removed subagent checkouts');
    expect(summary.querySelector('svg[aria-hidden="true"][width="12"][height="12"]')).toBeVisible();
    fireEvent.click(summary);
    expect(removed).toBeVisible();
    expect(removed).toHaveTextContent('…/worktrees/gone');
    expect(screen.queryByRole('alert')).toBeNull();
    // Act by entering the deduplicated subagent checkout from the popover.
    fireEvent.click(within(switcherDialog).getByRole('button', { name: /other tree/ }));
    await waitFor(() =>
      expect(screen.queryByRole('dialog', { name: 'Switch checkout' })).toBeNull(),
    );
    const inspector = screen.getByRole('complementary', { name: 'Inspector' });
    expect(screen.queryByLabelText('Session detail')).toBeNull();
    expect(within(inspector).queryByText(/view only/i)).toBeNull();
    const activeBranch = await within(inspector).findByText(/fix\/tax/);
    expect(activeBranch.parentElement?.querySelector('[data-entity="worktree"]')).toBeVisible();
    // Assert the return control names the chat's actual branch.
    expect(within(inspector).getByRole('button', { name: 'Back to trunk' })).toBeVisible();
    // Act: open the changed file's secondary actions without loading its binary diff.
    const fileButton = within(inspector).getByRole('button', { name: /a\.ts/ });
    expect(fireEvent.contextMenu(fileButton, { button: 2 })).toBe(false);
    fireEvent.click(await screen.findByRole('menuitem', { name: 'Copy relative path' }));
    // Assert the menu uses the listed path and falls back to this checkout, not the chat.
    expect(writeText).toHaveBeenLastCalledWith('src/a.ts');
    expect(paths).toEqual([]);
    expect(screen.queryByLabelText('Diff')).toBeNull();

    const file = within(fileButton);
    expect(file.getByTitle('Staged · Renamed')).toHaveTextContent('R');
    expect(file.getByTitle('Unstaged · Modified')).toHaveTextContent('M');
    expect(file.queryByText('−0')).toBeNull();
    expect(within(inspector).getByTitle('Untracked')).toHaveTextContent('U');
    fireEvent.click(within(inspector).getByRole('button', { name: /a\.ts/ }));
    await waitFor(() => expect(paths).toEqual(['src/a.ts']));
    const diffPane = within(await screen.findByLabelText('Diff'));
    // Assert header copy agrees with the side-panel reference without navigating away.
    fireEvent.click(diffPane.getByRole('button', { name: 'Copy file path' }));
    fireEvent.click(await screen.findByRole('menuitem', { name: 'Copy relative path' }));
    expect(writeText).toHaveBeenLastCalledWith('src/a.ts');
    expect(diffPane.getByTitle('fix/tax')).toHaveTextContent('fix/tax');
    expect(diffPane.getByTitle('fix/tax').querySelector('[data-entity="worktree"]')).toBeVisible();
    fireEvent.click(diffPane.getByLabelText('Next file'));
    await waitFor(() => expect(paths).toEqual(['src/a.ts', 'src/b.ts']));
    expect(within(inspector).getByRole('button', { name: /b\.ts/ })).toHaveAttribute(
      'aria-current',
      'true',
    );
    fireEvent.click(within(screen.getByLabelText('Diff')).getByRole('button', { name: 'Close' }));
    await waitFor(() => expect(screen.queryByLabelText('Diff')).toBeNull());
    expect(within(inspector).getByText(/fix\/tax/)).toBeVisible();
    branch = undefined;
    fireEvent.click(within(inspector).getByLabelText('Refresh changes'));
    expect(await within(inspector).findByText('Detached HEAD')).toBeVisible();
    fireEvent.click(within(inspector).getByRole('button', { name: /a\.ts/ }));
    const binaryDiff = within(await screen.findByLabelText('Diff'));
    await binaryDiff.findByText('Preview unavailable: binary');
    revoked = true;
    fireEvent.click(binaryDiff.getByLabelText('Refresh diff'));
    await waitFor(() => expect(binaryDiff.queryByText('Preview unavailable: binary')).toBeNull());
    expect(within(inspector).getByRole('alert')).toHaveTextContent('Checkout unavailable');
    expect(within(inspector).queryByRole('button', { name: /a\.ts/ })).toBeNull();
    expect(binaryDiff.getByLabelText('Next file')).toBeDisabled();
    expect(within(inspector).getByRole('button', { name: 'Back to trunk' })).toBeVisible();
    const errorSwitcher = within(inspector).getByRole('button', { name: 'Switch checkout (2)' });
    expect(errorSwitcher).toBeVisible();
    // Act by opening the switcher on the failed Changes refresh to confirm the prior roster stayed intact.
    fireEvent.click(errorSwitcher);
    const errorDialog = await screen.findByRole('dialog', { name: 'Switch checkout' });
    await waitFor(() => expect(errorDialog).toBeVisible());
    expect(within(errorDialog).getByRole('button', { name: /trunk/ })).toBeVisible();
    expect(within(errorDialog).getByRole('button', { name: /\/bad/ })).toBeVisible();
    expect(within(errorDialog).getByText('×2')).toBeVisible();
  });

  // The same effective identity drives row highlighting and click-to-close.
  it.each(['committed', 'local'])(
    'closes the highlighted %s comparison on the first click',
    async (layer) => {
      // Arrange a cold Workbench URL without an explicit base and list rows with concrete identities.
      const path = layer === 'committed' ? 'history.png' : 'local.png';
      reviewComparisonFixture();
      browse(`/tasks/orch-alpha?panel=changes&root=%2Fmain&diff=${path}&layer=${layer}`);
      const inspector = screen.getByRole('complementary', { name: 'Inspector' });
      const row = await within(inspector).findByRole('button', { name: new RegExp(path) });
      const diff = within(await screen.findByLabelText('Diff'));
      await diff.findByText('Preview unavailable: binary');
      expect(row).toHaveAttribute('aria-current', 'true');
      // Act by clicking the highlighted row once.
      fireEvent.click(row);
      // Assert the comparison closes rather than reopening at a concrete base or layer.
      await waitFor(() => expect(screen.queryByLabelText('Diff')).toBeNull());
    },
  );

  // A local Workbench row opens standalone with the list's requested comparison base.
  it('carries the active comparison base into a standalone link for a local file', async () => {
    // Arrange a remembered non-default base and a local Changes row.
    localStorage.setItem('subfleet.git.base:["/main","feat"]', 'origin/release');
    const request = reviewComparisonFixture();
    const open = vi.spyOn(window, 'open').mockReturnValue(null);
    onTestFinished(() => open.mockRestore());
    browse('/tasks/orch-alpha?panel=changes');
    const inspector = screen.getByRole('complementary', { name: 'Inspector' });
    const row = await within(inspector).findByRole('button', { name: /local\.png/ });
    await waitFor(() =>
      expect(
        request.mock.calls.some(([input]) => String(input).includes('base=origin%2Frelease')),
      ).toBe(true),
    );
    // Act by selecting the local row and sending it to a new tab.
    fireEvent.click(row);
    const diff = within(await screen.findByLabelText('Diff'));
    await diff.findByText('Preview unavailable: binary');
    fireEvent.click(diff.getByRole('button', { name: 'Open in new tab' }));
    // Assert the standalone locator carries the list base, not just the leaf identity.
    const url = new URL(String(open.mock.calls[0]?.[0]), location.origin);
    expect(url.searchParams.get('diff')).toBe('local.png');
    expect(url.searchParams.get('base')).toBe('origin/release');
  });

  // Unseen failure takes priority over a later update until the task becomes visible.
  it('only acknowledges a visible snapshot, keeping subsequent attention distinct from viewed failures', async () => {
    // Arrange a hidden task with an unseen failure followed by another attention event.
    localStorage.clear();
    let attentionCursor = 9;
    const chat = { ...task, kind: 'managed', status: 'working' };
    const visibility = vi.spyOn(document, 'visibilityState', 'get').mockReturnValue('hidden');
    const fetch = vi.fn(async (input: RequestInfo | URL) => {
      const url = String(input);
      if (url.endsWith('/outcomes'))
        return Response.json({
          outcomes_cut: 'boot:1',
          outcomes: [
            { id: chat.id, cursor: 8, attention_cursor: attentionCursor, failure_cursor: 8 },
          ],
        });
      if (url.endsWith('/project-groups'))
        return Response.json({ groups: [], ungrouped_count: 0, total_project_count: 0 });
      return Response.json(
        url.includes('/tasks/')
          ? { ...detail, task: chat }
          : { ...page, tasks: [{ group_key: chat.project.key, task: chat }] },
      );
    });

    globalThis.fetch = fetch;
    // Act by opening the task while the document remains hidden.
    const first = browse('/tasks/orch-alpha');
    await screen.findByTitle('Check dependencies');

    // Assert background signals and focus cannot request outcomes on the hidden page.
    await act(async () => {
      const stream = StubEventSource.instances.at(-1);
      stream?.emitOpen();
      stream?.emitEvent('fleet_changed', {});
      stream?.emitError();
      stream?.emitOpen();
      window.dispatchEvent(new Event('focus'));
    });
    const outcomesReads = () =>
      fetch.mock.calls.filter(([url]) => String(url).endsWith('/outcomes'));
    expect(outcomesReads()).toHaveLength(0);
    expect(localStorage.getItem(`subfleet:viewed:${chat.id}`)).toBeNull();

    // Act by making the selected task visible.
    visibility.mockReturnValue('visible');
    fireEvent(document, new Event('visibilitychange'));

    // Assert the returned page reads outcomes once and acknowledges the viewed failure.
    await waitFor(() => expect(outcomesReads()).toHaveLength(1));
    fireEvent(window, new Event('pagehide'));
    expect(localStorage.getItem(`subfleet:viewed:${chat.id}`)).not.toBeNull();
    expect(screen.queryByRole('button', { name: /Failed/ })).toBeNull();

    // Act by revisiting the list after new attention arrives without another settlement.
    first.unmount();
    attentionCursor++;
    browse();

    // Assert the latest attention is unread without resurrecting the viewed failure.
    const updatedCard = await screen.findByRole('button', { name: /Updated/ });
    expect(updatedCard).toBeVisible();
    expect(within(updatedCard).getByRole('img', { name: 'Updated' })).toHaveAttribute(
      'data-state',
      'Updated',
    );
    localStorage.clear();
  });

  // A mounted checkout can receive fleet and focus signals while the page is hidden.
  it('reconciles Changes once after a hidden fleet signal, focus, and reconnect', async () => {
    // Arrange a shown Changes projection with settled outcomes.
    const visibility = vi.spyOn(document, 'visibilityState', 'get').mockReturnValue('visible');
    const fetch = vi.fn(async (input: RequestInfo | URL) => {
      const url = new URL(String(input), location.origin);
      if (url.pathname.endsWith('/changes'))
        return Response.json({
          root: '/workspace',
          branch: 'main',

          unborn: false,
          restricted: false,
          files: [{ path: 'changed.md', preview: 'text', index: {}, worktree: { status: 'M' } }],
        });
      if (url.pathname.endsWith('/outcomes'))
        return Response.json({ outcomes_cut: 'boot:1', outcomes: [] });
      return Response.json(url.pathname.endsWith('/orch-alpha') ? detail : page);
    });
    globalThis.fetch = fetch;
    browse('/tasks/orch-alpha?panel=changes');
    await screen.findByRole('button', { name: /changed\.md/ });
    const reads = () =>
      fetch.mock.calls.filter(([url]) =>
        /\/(changes|outcomes)$/.test(new URL(String(url), location.origin).pathname),
      ).length;
    const before = reads();
    expect(before).toBe(2);

    // Act and assert: none of the background triggers starts a workspace HTTP read while hidden.
    const stream = StubEventSource.instances.at(-1);
    visibility.mockReturnValue('hidden');
    await act(async () => {
      document.dispatchEvent(new Event('visibilitychange'));
      stream?.emitOpen();
      stream?.emitEvent('fleet_changed', {});
      stream?.emitEvent('workspace_changed', { rev: 3 });
      stream?.emitError();
      stream?.emitOpen();
      window.dispatchEvent(new Event('focus'));
    });
    expect(reads()).toBe(before);

    // Act and assert: visibility alone reconciles both mounted projections once.
    visibility.mockReturnValue('visible');
    await act(async () => document.dispatchEvent(new Event('visibilitychange')));
    await waitFor(() => expect(reads()).toBe(before + 2));
    expect(screen.getByRole('button', { name: /changed\.md/ })).toBeVisible();
    visibility.mockRestore();
  });

  // Install controllable viewport measurements for the docked shells.
  function observeWidth() {
    let resize: (width: number) => void = () => {};
    vi.stubGlobal(
      'ResizeObserver',
      class {
        constructor(private callback: ResizeObserverCallback) {}
        observe(element: HTMLElement) {
          if (element.classList.contains('sf-work'))
            resize = (width) =>
              this.callback([{ contentRect: { width } } as ResizeObserverEntry], this);
        }
        unobserve() {}
        disconnect() {}
      },
    );
    return (width: number) => act(() => resize(width));
  }

  // Tab changes replace the current location; explicit dismissal clears the mobile Inspector source.
  it('replaces inspector tabs in history and remembers explicit dismissal', async () => {
    // Arrange two chat visits and a narrow viewport.
    localStorage.clear();
    const resize = observeWidth();
    globalThis.fetch = vi.fn(async (input) => {
      const url = String(input);
      if (url.endsWith('/outcomes')) return Response.json({ outcomes_cut: 'boot:1', outcomes: [] });
      if (new URL(url, location.origin).pathname.endsWith('/changes'))
        return Response.json({ root: '/main', files: [] });
      return Response.json(url.endsWith('/orch-alpha') ? detail : page);
    });
    const { router } = browse('/tasks/orch-alpha');
    await act(() => router.navigate('/tasks/orch-alpha'));
    resize(400);

    // Act and assert: Back leaves the Inspector source, Forward restores the same selected tab.
    fireEvent.click(screen.getByRole('button', { name: 'Activity, Changes, Files, and Terminal' }));
    fireEvent.click(await screen.findByRole('button', { name: 'Changes' }));
    expect(await screen.findByText('/main')).toBeVisible();
    await act(() => router.navigate(-1));
    expect(screen.queryByRole('complementary', { name: 'Inspector' })).toBeNull();
    await act(() => router.navigate(1));
    expect(await screen.findByText('/main')).toBeVisible();

    // Act and assert: explicit closure prevents reopening that same overlay on Forward.
    fireEvent.click(screen.getByLabelText('Close Inspector'));
    await act(() => router.navigate(-1));
    await act(() => router.navigate(1));
    expect(
      screen.getByRole('button', { name: 'Activity, Changes, Files, and Terminal' }),
    ).toHaveAttribute('aria-expanded', 'false');
    resize(1200);
    expect(
      screen.getByRole('button', { name: 'Activity, Changes, Files, and Terminal' }),
    ).toHaveAttribute('aria-expanded', 'false');
    fireEvent.click(screen.getByRole('button', { name: 'Activity, Changes, Files, and Terminal' }));
    expect(await screen.findByText('/main')).toBeVisible();
    expect(screen.queryByLabelText('Dismiss panel')).toBeNull();
    localStorage.clear();
  });

  // The modal has priority over the narrow Chats drawer, and dismissal restores panel toggle focus.
  it('dismisses New chat before Chats and restores overlay Escape and focus after Cancel', async () => {
    // Arrange the workbench at a narrow width with a launchable session.
    localStorage.clear();
    const resize = observeWidth();
    globalThis.fetch = vi.fn(async (input) => {
      const url = String(input);
      if (url.endsWith('/launch-options'))
        return Response.json({ configurations: [], workflows: [], directories: [] });
      if (url.endsWith('/projects'))
        return Response.json([{ ...task.project, root_path: task.project.path }]);
      return Response.json(
        url.endsWith('/outcomes') ? { outcomes_cut: 'boot:1', outcomes: [] } : page,
      );
    });
    browse();
    resize(760);
    act(() => StubEventSource.instances.at(-1)?.emitOpen());
    await screen.findByRole('status', { name: 'Connected' });
    const chats = screen.getByRole('button', { name: 'Chats' });
    // Act: open Chats from the toolbar, then dismiss the launch modal twice.
    chats.focus();
    fireEvent.click(chats);
    const launch = await screen.findByRole('button', { name: 'New chat in alpha-repo' });
    fireEvent.click(launch);
    const dialog = await screen.findByRole('dialog');
    expect(await within(dialog).findByText('alpha-repo')).toBeInTheDocument();
    fireEvent.keyDown(dialog, { key: 'Escape', keyCode: 27 });
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    expect(chats).toHaveAttribute('aria-expanded', 'true');
    fireEvent.click(launch);
    fireEvent.click(await screen.findByText('Cancel'));
    await waitFor(() => expect(screen.queryByRole('dialog', { hidden: true })).toBeNull());
    render(<div hidden role="dialog" />);
    fireEvent.keyDown(window, { key: 'Escape' });
    // Assert Escape dismisses the drawer and returns focus to its relocated button.
    expect(chats).toHaveAttribute('aria-expanded', 'false');
    expect(chats).toHaveFocus();

    // Act and assert the other drawer still closes from the backdrop.
    const activity = screen.getByRole('button', { name: 'Activity, Changes, Files, and Terminal' });
    activity.focus();
    fireEvent.click(activity);
    fireEvent.click(screen.getByRole('button', { name: 'Dismiss panel' }));
    expect(activity).toHaveAttribute('aria-expanded', 'false');
    expect(activity).toHaveFocus();
  });

  // Docked panel resizing retains saved widths and leaves room for the center transcript.
  it('drags and persists docked widths, protects the timeline and resets on double-click', async () => {
    localStorage.clear();
    globalThis.fetch = vi.fn(async (input) =>
      Response.json(
        String(input).endsWith('/outcomes') ? { outcomes_cut: 'boot:1', outcomes: [] } : page,
      ),
    );
    const resize = observeWidth();
    // Arrange a viewport wide enough to dock both panels.
    const first = browse();
    resize(1540);
    const handle = (side: string) =>
      screen.getByRole('separator', { name: `Resize ${side} panel` });
    // Act: drag both docked separators.
    for (const [side, dx] of [
      ['Chats', 70],
      ['Inspector', -480],
    ] as const) {
      const target = handle(side);
      target.setPointerCapture = vi.fn();
      fireEvent.pointerDown(target, { clientX: 500, button: 0, pointerId: 1 });
      fireEvent.pointerMove(target, { clientX: 500 + dx, pointerId: 1 });
      fireEvent.pointerUp(target, { pointerId: 1 });
    }
    // Assert the dragged widths survive a reload.
    expect(localStorage.getItem('subfleet:chats-width')).toBe('330');
    expect(localStorage.getItem('subfleet:activity-width')).toBe('800');
    first.unmount();
    browse();
    resize(1540);
    expect(handle('Chats')).toHaveAttribute('aria-valuenow', '330');
    expect(handle('Inspector')).toHaveAttribute('aria-valuenow', '800');
    resize(1200);
    expect(handle('Inspector')).toHaveAttribute('aria-valuenow', '510');
    expect(localStorage.getItem('subfleet:activity-width')).toBe('800');
    // Act and assert: the narrower overlay has a named toggle but no docked separator.
    resize(960);
    expect(screen.queryByRole('separator', { name: 'Resize Inspector panel' })).toBeNull();
    const bar = within(screen.getByRole('banner'));
    expect(bar.getByRole('button', { name: 'Chats' })).toBeVisible();
    fireEvent.click(bar.getByRole('button', { name: 'Activity, Changes, Files, and Terminal' }));
    resize(920);
    const width = (side: string) => Number(handle(side).getAttribute('aria-valuenow'));
    expect(width('Chats') + width('Inspector')).toBeLessThanOrEqual(560);
    resize(1300);
    fireEvent.doubleClick(handle('Chats'));
    fireEvent.doubleClick(handle('Inspector'));
    expect(width('Chats')).toBe(260);
    expect(width('Inspector')).toBe(320);
    resize(650);
    fireEvent.click(screen.getByRole('button', { name: 'Chats' }));
    expect(screen.queryByRole('separator')).toBeNull();
    await screen.findByText(task.title);
    localStorage.clear();
  });

  // Visibility settings are independent and survive layout changes and a reload.
  it('retains independent panel visibility across resize and reload without promoting a hidden side', async () => {
    localStorage.clear();
    globalThis.fetch = vi.fn(async (input) =>
      Response.json(
        String(input).endsWith('/outcomes') ? { outcomes_cut: 'boot:1', outcomes: [] } : page,
      ),
    );
    const resize = observeWidth();
    // Arrange both panel toggles and a viewport that can be resized during the test.
    const first = browse();
    const left = screen.getByRole('button', { name: 'Chats' });
    const right = screen.getByRole('button', { name: 'Activity, Changes, Files, and Terminal' });
    expect(screen.queryByLabelText(/pin |Close (Chats|Activity)/i)).toBeNull();
    // Act and assert: closing Chats does not hide Activity; narrow mode does not promote it.
    fireEvent.click(left);
    expect(right).toHaveAttribute('aria-expanded', 'true');
    fireEvent.click(left);
    resize(700);
    if (left.getAttribute('aria-expanded') === 'false') fireEvent.click(left);
    fireEvent.click(left);
    expect(right).toHaveAttribute('aria-expanded', 'false');
    // Act and assert: each overlay dismissal keeps Activity hidden after widening.
    for (const close of [
      () => fireEvent.click(screen.getByLabelText('Close Inspector')),
      () => fireEvent.keyDown(window, { key: 'Escape' }),
      () => fireEvent.click(screen.getByLabelText('Dismiss panel')),
    ]) {
      resize(700);
      fireEvent.click(
        screen.getByRole('button', { name: 'Activity, Changes, Files, and Terminal' }),
      );
      close();
      resize(1200);
      expect(
        screen.getByRole('button', { name: 'Activity, Changes, Files, and Terminal' }),
      ).toHaveAttribute('aria-expanded', 'false');
    }
    // Assert the independent visibility choices persist on reload.
    expect(left).toHaveAttribute('aria-expanded', 'false');
    fireEvent.click(left);
    first.unmount();
    browse();
    expect(screen.getByRole('button', { name: 'Chats' })).toHaveAttribute('aria-expanded', 'true');
    expect(
      screen.getByRole('button', { name: 'Activity, Changes, Files, and Terminal' }),
    ).toHaveAttribute('aria-expanded', 'false');
    localStorage.clear();
  });

  // Terminal preserves branch detail and does not attach while the Inspector is hidden.
  it('keeps terminal scope and focus distinct from review navigation', async () => {
    // Arrange a branch route with a closed desktop Inspector and a daemon-owned terminal.
    const resize = observeWidth();
    localStorage.setItem('subfleet:activity', 'closed');
    const terminalReads = vi.fn();
    let checkoutReads = 0;
    const entry = '/tasks/orch-alpha/sessions/sf-cached-1';
    const other = { ...task, id: 'other-chat', title: 'Another chat' };
    const changes = ['a.ts', 'b.ts'].map((path) => ({
      path,
      preview: 'binary',
      index: {},
      worktree: { status: 'M' },
    }));
    globalThis.fetch = vi.fn(async (input) => {
      const url = new URL(String(input), location.origin);
      if (url.pathname.endsWith('/checkouts'))
        return Response.json({
          workspaces: [
            { physical_cwd: '/main', branch: 'main' },
            { physical_cwd: '/linked', session_ids: ['sf-cached-1'], branch: 'topic' },
          ],
        });
      if (url.pathname.endsWith('/terminals')) {
        terminalReads(url.searchParams.get('session_id'));
        return Response.json({
          cwd: '/main',
          sessions: [{ id: 'term_a', title: 'Shell', status: 'running' }],
        });
      }
      if (url.pathname.endsWith('/outcomes'))
        return Response.json({ outcomes_cut: 'boot:1', outcomes: [] });
      if (url.pathname.endsWith('/project-groups'))
        return Response.json({ groups: [], ungrouped_count: 0, total_project_count: 0 });
      if (url.pathname.endsWith('/sf-cached-1')) return Response.json(snapshot);
      if (url.pathname.endsWith('/orch-alpha')) return Response.json(detail);
      if (url.pathname.endsWith('/other-chat')) return Response.json({ ...detail, task: other });
      if (url.pathname.endsWith('/changes')) {
        checkoutReads++;
        return Response.json({ root: '/main', files: changes });
      }
      if (url.pathname.endsWith('/diff'))
        return Response.json({
          file: changes.find((change) => change.path === url.searchParams.get('path')),
          sections: [{ section: 'unstaged', kind: 'unavailable', editable: false }],
        });
      return Response.json({
        ...page,
        tasks: [...page.tasks, { group_key: task.project.key, task: other }],
      });
    });
    const first = browse(`${entry}?panel=terminal`, { browser: true });
    resize(1400);
    await screen.findByLabelText('Session detail');
    await screen.findByText('Terminal');
    const toggle = () => screen.getByRole('button', { name: /Activity, Changes/ });
    expect(toggle()).toHaveAttribute('aria-expanded', 'false');
    expect(terminalReads).not.toHaveBeenCalled();
    expect(terminalModule.loaded).not.toHaveBeenCalled();
    first.unmount();

    // Act by selecting Terminal explicitly while viewing the branch.
    localStorage.setItem('subfleet:activity', 'open');
    const { client } = first;
    // A previous Files visit settled before delegation, and Activity has no live roster.
    client.setQueryData(['taskCheckouts', 'orch-alpha'], {
      signature: '[]',
      roster: { workspaces: [{ physical_cwd: '/main', branch: 'main' }] },
    });
    browse(entry, { browser: true, client });
    resize(1400);
    fireEvent.click(await screen.findByRole('button', { name: 'Terminal' }));
    const input = await screen.findByRole('textbox', { name: 'Shell input' });
    input.focus();
    fireEvent.keyDown(input, { key: 'Escape' });

    // Assert the branch pathname, terminal scope, and focus survive.
    expect(location.pathname).toBe(entry);
    expect(location.search).toBe('?panel=terminal');
    expect(terminalReads.mock.calls).toEqual([['sf-cached-1']]);
    expect(screen.getByLabelText('Session detail')).toBeVisible();
    expect(input).toHaveFocus();

    // Act and assert: expansion keeps the same terminal across the closed narrow-desktop bucket.
    const pane = screen.getByRole('complementary', { name: 'Inspector' });
    fireEvent.click(within(pane).getByRole('button', { name: 'Expand to full width' }));
    expect(toggle()).toHaveAttribute('aria-expanded', 'false');
    expect(screen.getByRole('main')).toHaveAttribute('inert');
    resize(1024);
    expect(screen.getByRole('textbox', { name: 'Shell input' })).toBe(input);
    fireEvent.keyDown(input, { key: 'Escape' });
    fireEvent.keyDown(window, { key: 'Escape' });
    expect(within(pane).getByRole('button', { name: 'Restore width' })).toBeVisible();

    // Act and assert: Top Bar Inspector reveals the saved dock in this bucket without detaching.
    fireEvent.click(toggle());
    expect(toggle()).toHaveAttribute('aria-expanded', 'true');
    expect(screen.getByRole('textbox', { name: 'Shell input' })).toBe(input);
    expect(screen.getByRole('main')).not.toHaveAttribute('inert');

    // Act and assert: below the desktop breakpoint focus is unavailable and Terminal detaches.
    fireEvent.click(within(pane).getByRole('button', { name: 'Expand to full width' }));
    resize(919);
    expect(screen.queryByRole('textbox', { name: 'Shell input' })).toBeNull();
    fireEvent.click(toggle());
    expect(await screen.findByRole('textbox', { name: 'Shell input' })).toBeVisible();
    expect(screen.queryByRole('button', { name: 'Expand to full width' })).toBeNull();
    resize(1400);

    // Act and assert: a diff opens over the same subagent and remains live beside Terminal.
    fireEvent.click(within(pane).getByRole('button', { name: 'Changes' }));
    fireEvent.click(await within(pane).findByRole('button', { name: /a\.ts/ }));
    const firstDiff = await screen.findByRole('region', { name: 'Diff' });
    expect(location.pathname).toBe(entry);
    fireEvent.click(within(pane).getByRole('button', { name: 'Terminal' }));
    const activeShell = await screen.findByRole('textbox', { name: 'Shell input' });
    expect(screen.getByRole('region', { name: 'Diff' })).toBe(firstDiff);
    await waitFor(() =>
      expect(within(firstDiff).getByRole('button', { name: 'Next file' })).toBeEnabled(),
    );
    fireEvent.keyDown(window, { key: ']' });
    await waitFor(() => expect(new URLSearchParams(location.search).get('diff')).toBe('b.ts'));
    fireEvent.keyDown(activeShell, { key: '[' });
    expect(new URLSearchParams(location.search).get('diff')).toBe('b.ts');
    await waitFor(() =>
      expect(
        within(screen.getByRole('region', { name: 'Diff' })).getByRole('button', {
          name: 'Previous file',
        }),
      ).toBeEnabled(),
    );
    fireEvent.keyDown(window, { key: '[' });
    await waitFor(() => expect(new URLSearchParams(location.search).get('diff')).toBe('a.ts'));
    expect(new URLSearchParams(location.search).get('panel')).toBe('terminal');
    expect(location.pathname).toBe(entry);
    expect(screen.getByRole('textbox', { name: 'Shell input' })).toBe(activeShell);

    // Act and assert: covering the existing diff suspends workspace reads and reveal reconciles once.
    const beforeCover = checkoutReads;
    fireEvent.click(within(pane).getByRole('button', { name: 'Expand to full width' }));
    await act(async () => window.dispatchEvent(new Event('focus')));
    expect(checkoutReads).toBe(beforeCover);
    fireEvent.click(within(pane).getByRole('button', { name: 'Restore width' }));
    await waitFor(() => expect(checkoutReads).toBe(beforeCover + 1));
    expect(screen.getByRole('textbox', { name: 'Shell input' })).toBe(activeShell);

    // Act by switching chats, then collapsing the Inspector.
    fireEvent.click(await screen.findByText('Another chat'));
    await waitFor(() => expect(terminalReads).toHaveBeenLastCalledWith(null));
    expect(location.pathname).toBe('/tasks/other-chat');
    expect(location.search).toBe('?panel=terminal');
    expect(screen.queryByLabelText('Session detail')).toBeNull();
    fireEvent.click(toggle());
    expect(screen.queryByRole('textbox', { name: 'Shell input' })).toBeNull();
  });

  // Reopening a review keeps navigation separate from the wrapped source lines.
  it('toggles detail and diff panes closed when re-clicking the selected sidebar item and places Back on the leading edge', async () => {
    // Arrange a task with one subagent and a long, indented change in each layer.
    const line = `  ${'x'.repeat(240)}  end`;
    localStorage.clear();
    const writeText = stubClipboard();
    const file = {
      path: 'src/app.ts',
      index: {},
      worktree: { status: 'M', lines: { added: 2, removed: 0 } },
    };
    globalThis.fetch = vi.fn(async (input) => {
      const url = String(input);
      if (url.endsWith('/outcomes')) return Response.json({ outcomes_cut: 'boot:1', outcomes: [] });
      if (new URL(url, location.origin).pathname.endsWith('/tasks/orch-alpha/changes'))
        return Response.json({
          root: '/main',
          branch: 'main',
          files: [file, { ...file, path: 'README.md' }],
        });
      if (url.includes('/tasks/orch-alpha/diff'))
        return Response.json({
          file: { ...file, preview: 'text' },
          sections: [
            {
              section: 'staged',
              kind: 'text',
              editable: false,
              old_name: file.path,
              new_name: file.path,
              old_content: 'old\n',
              new_content: `${line}\n`,
            },
            {
              section: 'unstaged',
              kind: 'text',
              editable: true,
              old_name: file.path,
              new_name: file.path,
              old_content: 'old\n',
              new_content: `${line}\n`,
              content_hash: 'h1',
            },
          ],
        });
      if (url.includes('/files/tree'))
        return Response.json({ root_path: '/main/src', path: '', truncated: false, entries: [] });
      if (url.includes('/sessions/sf-cached-1')) return Response.json(snapshot);
      return Response.json(
        url.includes('/tasks/orch-alpha')
          ? {
              ...detail,
              task: { ...task, origin: 'registered', physical_cwd: '/main/src' },
              sessions: SAMPLE_SESSIONS,
            }
          : page,
      );
    });
    browse('/tasks/orch-alpha');

    // Act: open a subagent from Activity and confirm Back leads the header.
    const inspector = screen.getByRole('complementary', { name: 'Inspector' });
    const subagentButton = () =>
      within(inspector).findByRole('button', { name: /Cached task description/ });
    const subagentCard = await subagentButton();
    fireEvent.click(subagentCard);
    const sessionPane = await screen.findByLabelText('Session detail');
    expect(within(sessionPane).getByRole('button', { name: 'Back' })).toBeVisible();
    expect(within(sessionPane).queryByRole('button', { name: 'Changes' })).toBeNull();
    expect(within(sessionPane).getByRole('button', { name: 'Close' })).toBeVisible();
    fireEvent.click(subagentCard);
    await waitFor(() => expect(screen.queryByLabelText('Session detail')).toBeNull());

    // Act: switch to Changes and open a file diff in the center stage.
    fireEvent.click(within(inspector).getByRole('button', { name: 'Changes' }));
    const fileBtn = await within(inspector).findByRole('button', { name: /app\.ts/ });
    const folder = within(inspector).getByText('src/').closest('summary') as HTMLElement;
    const checkoutRoot = within(inspector).getByText('./').closest('summary') as HTMLElement;

    // Act by collapsing the directory.
    fireEvent.click(folder);
    // Assert its file is hidden.
    expect(fileBtn).not.toBeVisible();
    // Act through the folder context menu.
    expect(fireEvent.contextMenu(folder, { button: 2 })).toBe(false);
    // Assert the registered base itself has no relative action.
    expect(screen.queryByRole('menuitem', { name: 'Copy relative path' })).toBeNull();
    // Act by copying the absolute path.
    fireEvent.click(await screen.findByRole('menuitem', { name: 'Copy absolute path' }));
    // Assert the directory remains collapsed.
    expect(writeText).toHaveBeenLastCalledWith('/main/src/');
    expect(fileBtn).not.toBeVisible();

    // Act: activate the checkout root's focusable overflow and deny clipboard access.
    const disclosure = checkoutRoot.closest('.sf-git-disclosure') as HTMLElement;
    const rootActions = disclosure.querySelector(
      ':scope > .sf-git-disclosure-actions',
    ) as HTMLElement;
    const trigger = within(rootActions).getByRole('button', { name: 'File actions' });
    expect(checkoutRoot).not.toContainElement(trigger);
    trigger.focus();
    expect(trigger).toHaveFocus();
    writeText.mockRejectedValueOnce(new Error('Clipboard denied'));
    fireEvent.click(trigger);
    const menu = await screen.findByRole('menu');
    expect(within(menu).queryByRole('menuitem', { name: 'Copy relative path' })).toBeNull();
    const absolute = within(menu).getByRole('menuitem', { name: 'Copy absolute path' });
    fireEvent.keyDown(trigger, { key: 'Tab', keyCode: 9 });
    const editor = within(menu).getByRole('menuitem', { name: 'Open in VS Code' });
    expect(editor).toHaveFocus();
    // jsdom has no layout boxes for AntD's arrow-key focus traversal.
    absolute.focus();
    fireEvent.keyDown(absolute, { key: 'Enter', keyCode: 13, which: 13 });
    // Assert the manual copy dialog contains the normalized root and leaves its group open.
    const copyField = await screen.findByRole('textbox', { name: 'Text to copy' });
    expect(copyField).toHaveValue('/main/');
    const manual = copyField.closest('[role="dialog"]') as HTMLElement;
    fireEvent.click(within(manual).getByRole('button', { name: 'Close' }));
    await waitFor(() => expect(manual).not.toBeVisible());
    expect(within(inspector).getByRole('button', { name: /README\.md/ })).toBeVisible();

    // Act on a file beneath the registered chat directory.
    fireEvent.click(folder);
    fireEvent.contextMenu(fileBtn, { button: 2 });
    fireEvent.click(await screen.findByRole('menuitem', { name: 'Copy relative path' }));
    // Assert paths use that base without opening a diff.
    expect(writeText).toHaveBeenLastCalledWith('app.ts');
    expect(screen.queryByLabelText('Diff')).toBeNull();
    fireEvent.click(fileBtn);
    const diffPane = await screen.findByLabelText('Diff');
    // Act by entering center focus and opening the path copy menu.
    const chatToggle = screen.getByRole('button', { name: 'Chats' });
    fireEvent.click(within(diffPane).getByRole('button', { name: 'Expand to full width' }));
    expect(chatToggle).toHaveAttribute('aria-expanded', 'false');
    fireEvent.click(within(diffPane).getByRole('button', { name: 'Copy file path' }));
    await waitFor(() => {
      expect(screen.getByRole('menuitem', { name: 'Copy relative path' })).toBeVisible();
      expect(screen.getByRole('menuitem', { name: 'Copy absolute path' })).toBeVisible();
    });
    // Assert successive Escapes dismiss the menu and restore width without dismissing the diff.
    fireEvent.keyDown(window, { key: 'Escape', keyCode: 27 });
    await waitFor(() => expect(screen.queryByRole('menu')).not.toBeInTheDocument());
    expect(within(diffPane).getByRole('button', { name: 'Restore width' })).toBeVisible();
    fireEvent.keyDown(window, { key: 'Escape' });
    expect(chatToggle).toHaveAttribute('aria-expanded', 'true');
    expect(within(diffPane).getByRole('button', { name: 'Back' })).toAppearBefore(
      within(diffPane).getByRole('button', { name: 'Previous file' }),
    );
    expect(within(diffPane).getByRole('button', { name: 'Close' })).toBeVisible();
    // Assert both layers soft-wrap without splitting or changing the source line.
    await waitFor(() => {
      const surfaces = diffPane.querySelectorAll('.sf-diff-surface');
      expect(surfaces).toHaveLength(2);
      for (const surface of surfaces) {
        expect(surface.querySelector('.cm-lineWrapping')).not.toBeNull();
        expect(surface.textContent).toContain(line);
      }
    });
    fireEvent.keyDown(window, { key: 'Escape' });
    await waitFor(() => expect(screen.queryByLabelText('Diff')).toBeNull());

    // Act and assert: selecting the active Changes row also toggles a diff closed.
    fireEvent.click(fileBtn);
    await screen.findByLabelText('Diff');
    fireEvent.click(fileBtn);
    await waitFor(() => expect(screen.queryByLabelText('Diff')).toBeNull());

    // Act and assert: Files leaves the same diff mounted.
    fireEvent.click(fileBtn);
    const activeDiff = await screen.findByLabelText('Diff');
    const files = within(inspector).getByRole('button', { name: 'Files' });
    fireEvent.click(files);
    await waitFor(() => expect(files).toHaveAttribute('aria-pressed', 'true'));
    expect(screen.getByLabelText('Diff')).toBe(activeDiff);

    // Act and assert: selecting Activity replaces the diff only once a subagent is chosen.
    fireEvent.click(within(inspector).getByRole('button', { name: 'Show activity' }));
    const subagent = await subagentButton();
    fireEvent.click(subagent);
    const activeSession = await screen.findByLabelText('Session detail');
    expect(screen.queryByLabelText('Diff')).toBeNull();
    fireEvent.click(files);
    expect(files).toHaveAttribute('aria-pressed', 'true');
    expect(screen.getByLabelText('Session detail')).toBe(activeSession);

    // Back restores the preceding comparison.
    fireEvent.click(within(activeSession).getByRole('button', { name: 'Back' }));
    await waitFor(() => expect(screen.queryByLabelText('Session detail')).toBeNull());
    expect(await screen.findByLabelText('Diff')).toBeVisible();
  });
});
