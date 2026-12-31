import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { ConfigProvider } from 'antd';
import { createRef, type ReactNode } from 'react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import type { TaskState } from '../../state/taskHistory';
import { ExternalEditorProvider } from '../../state/useExternalEditor';
import { stubElementWidth } from '../../test/layout';
import type { TaskLifecycle } from '../chats/useTaskLifecycle';
import { IconButton } from '../ui/ViewHeader';
import { TaskHeader } from './TaskHeader';

/** Minimal managed chat snapshot with configurable activity state and linked checkout. */
function makeSnapshot(options?: { active?: boolean; removedWorktree?: boolean }): TaskState {
  const active = options?.active ?? false;
  return {
    task: {
      id: 'task-1',
      kind: 'managed',
      status: active ? 'working' : 'ready',
      title: 'Fix responsive top bar clipping',
      project: { key: 'subfleet', name: 'subfleet-go', path: '/repo', is_git: true },
      configuration: 'antigravity',
      initiator: 'orchestrator',
      cwd: '/repo',
      physical_cwd: '/repo',
      archived: false,
      active_count: 0,
      updated_at: '2026-12-30T09:00:00Z',
      created_at: '2026-12-30T08:00:00Z',
      worktree: {
        id: 'wt-1',
        is_linked: true,
        path: '/repo-wt',
        branch: 'feat/bars',
        chat_count: 2,
        removed: options?.removedWorktree ?? false,
        branch_exists: true,
        branch_occupied: false,
      },
    },
    chat: {
      status: active ? 'working' : 'ready',
      epoch: 1,
      can_open: false,
      can_send: !active,
      controls: {
        can_select_workflow: true,
        queue: [],
        steering: [],
        queue_paused: false,
      },
    },
    sessions: [],
    workflows: [],
    has_before: false,
    has_after: false,
  } as unknown as TaskState;
}

/** Renders TaskHeader at a given width with shared providers and reusable spy handles. */
function mountTaskHeader(options: {
  width: number;
  snapshot: TaskState;
  stop?: ReactNode;
  findControl?: ReactNode;
}) {
  stubElementWidth('sf-task-head', options.width);
  const requestRename = vi.fn();
  const item = vi.fn().mockResolvedValue(undefined);
  const lifecycle = {
    rename: undefined,
    requestRename,
    item,
    restore: vi.fn(),
  } as unknown as TaskLifecycle;
  const work = {
    enabled: true,
    live: true,
    pending: vi.fn(() => undefined),
    blocksOpen: vi.fn(() => false),
    run: vi.fn().mockResolvedValue(true),
    setLaunchPreset: vi.fn(),
  } as unknown as Parameters<typeof TaskHeader>[0]['work'];
  const buildElement = (snapshot: TaskState) => (
    <ConfigProvider theme={{ token: { motion: false } }}>
      <ExternalEditorProvider hostUser="dev">
        <TaskHeader
          snapshot={snapshot}
          work={work}
          current
          confirmed
          checkout={snapshot.task.worktree}
          stop={options.stop ?? null}
          findControl={options.findControl}
          lifecycle={lifecycle}
          recovery={createRef()}
        />
      </ExternalEditorProvider>
    </ConfigProvider>
  );
  const view = render(buildElement(options.snapshot));
  return {
    ...view,
    rerenderSnapshot: (snapshot: TaskState) => view.rerender(buildElement(snapshot)),
    requestRename,
    item,
  };
}

afterEach(() => {
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
  localStorage.clear();
});

describe('TaskHeader responsive overflow', () => {
  // Active narrow chats keep Stop and Find pinned, rename locally without navigation, and route delete to lifecycle confirmation.
  it('opens local rename without navigating and delegates active delete from the overflow menu', async () => {
    // Arrange a narrow 340px active chat header.
    const snapshot = makeSnapshot({ active: true });
    const { requestRename, item } = mountTaskHeader({
      width: 340,
      snapshot,
      stop: <IconButton label="Stop" icon="■" onClick={vi.fn()} />,
      findControl: <IconButton label="Find in conversation" icon="?" onClick={vi.fn()} />,
    });

    // Assert primary controls stay inline and secondary buttons collapse into More actions.
    expect(screen.getByText('Fix responsive top bar clipping')).toBeVisible();
    expect(screen.getByRole('button', { name: 'Stop' })).toBeVisible();
    expect(screen.getByRole('button', { name: 'Find in conversation' })).toBeVisible();
    expect(screen.queryByRole('button', { name: 'Rename chat' })).toBeNull();
    expect(screen.queryByRole('button', { name: 'Archive' })).toBeNull();

    // Act by opening the overflow menu and selecting Rename chat.
    const more = screen.getByRole('button', { name: 'More actions' });
    fireEvent.click(more);
    fireEvent.click(await screen.findByRole('menuitem', { name: 'Rename chat' }));

    // Assert the local rename form opens inline without invoking sidebar navigation.
    expect(await screen.findByRole('textbox', { name: 'Chat title' })).toBeVisible();
    expect(requestRename).not.toHaveBeenCalled();
    fireEvent.click(screen.getByRole('button', { name: 'Cancel' }));

    // Act by selecting Delete permanently on an active chat.
    fireEvent.click(more);
    fireEvent.click(await screen.findByRole('menuitem', { name: 'Delete permanently' }));
    // Assert active deletion routes to the lifecycle confirmation flow rather than inline Popconfirm.
    expect(item).toHaveBeenCalledWith('deleteTask', snapshot.task);
  });

  // Idle narrow chats anchor delete confirmation to the trigger, restore focus on Escape, and clear transient overlays across transitions.
  it('clears transient delete confirmation on Escape, resize, or activity transitions without disabling the trigger', async () => {
    // Arrange a narrow idle chat with controllable resize notifications.
    let resize: ((width: number) => void) | undefined;
    vi.stubGlobal(
      'ResizeObserver',
      class {
        constructor(private callback: ResizeObserverCallback) {}
        observe() {
          resize = (width) =>
            this.callback(
              [
                {
                  borderBoxSize: [{ inlineSize: width, blockSize: 40 }],
                } as unknown as ResizeObserverEntry,
              ],
              this,
            );
        }
        unobserve() {}
        disconnect() {}
      },
    );
    const idleSnapshot = makeSnapshot({ active: false });
    const activeSnapshot = makeSnapshot({ active: true });
    const { rerenderSnapshot } = mountTaskHeader({ width: 340, snapshot: idleSnapshot });
    const more = screen.getByRole('button', { name: 'More actions' });

    // Act by opening inline delete confirmation and pressing Escape.
    fireEvent.click(more);
    fireEvent.click(await screen.findByRole('menuitem', { name: 'Delete permanently' }));
    await waitFor(() =>
      expect(
        screen.getByText(/Delete “Fix responsive top bar clipping” permanently\?/),
      ).toBeVisible(),
    );
    fireEvent.keyDown(document, { key: 'Escape' });

    // Assert confirmation closes and focus returns to the enabled overflow trigger.
    await waitFor(() =>
      expect(
        screen.queryByText(/Delete “Fix responsive top bar clipping” permanently\?/),
      ).not.toBeVisible(),
    );
    expect(more).toBeEnabled();
    expect(more).toHaveFocus();

    // Act by reopening confirmation and transitioning the task to active while it is open.
    fireEvent.click(more);
    fireEvent.click(await screen.findByRole('menuitem', { name: 'Delete permanently' }));
    await waitFor(() =>
      expect(
        screen.getByText(/Delete “Fix responsive top bar clipping” permanently\?/),
      ).toBeVisible(),
    );
    rerenderSnapshot(activeSnapshot);

    // Assert the confirmation retires and the overflow trigger stays usable.
    await waitFor(() =>
      expect(
        screen.queryByText(/Delete “Fix responsive top bar clipping” permanently\?/),
      ).toBeNull(),
    );
    expect(screen.getByRole('button', { name: 'More actions' })).toBeEnabled();

    // Act by opening the menu, widening above 520px, and narrowing back below 520px.
    rerenderSnapshot(idleSnapshot);
    fireEvent.click(screen.getByRole('button', { name: 'More actions' }));
    await waitFor(() => expect(screen.getByRole('menuitem', { name: 'Archive' })).toBeVisible());
    act(() => resize?.(640));
    expect(screen.queryByRole('button', { name: 'More actions' })).toBeNull();
    act(() => resize?.(340));

    // Assert returning to compact does not spontaneously reopen the previous menu.
    expect(screen.getByRole('button', { name: 'More actions' })).toBeVisible();
    expect(screen.queryByRole('menuitem', { name: 'Archive' })).toBeNull();
  });

  // Compact headers preserve external editor connection override settings inside the editor submenu.
  it('allows changing the external editor connection override from a compact header', async () => {
    // Arrange a narrow active header where Open in VS Code overflows into More actions.
    const urls: string[] = [];
    vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(function (
      this: HTMLAnchorElement,
    ) {
      urls.push(this.getAttribute('href') ?? '');
    });
    mountTaskHeader({
      width: 340,
      snapshot: makeSnapshot({ active: true }),
      stop: <IconButton label="Stop" icon="■" onClick={vi.fn()} />,
      findControl: <IconButton label="Find in conversation" icon="?" onClick={vi.fn()} />,
    });

    // Act by opening More actions, expanding Open in VS Code, and opening Connection settings.
    const more = screen.getByRole('button', { name: 'More actions' });
    fireEvent.click(more);
    const editorTitle = await screen.findByText('Open in VS Code');
    const arrow = editorTitle
      .closest('.sf-editor-submenu')
      ?.querySelector('.sf-editor-submenu-arrow');
    expect(arrow).not.toBeNull();
    if (arrow) fireEvent.click(arrow);
    fireEvent.click(await screen.findByRole('menuitem', { name: /Connection/i }));

    // Assert the connection override dialog opens, saves a custom SSH host, and applies to the next launch.
    const dialog = await screen.findByRole('dialog', { name: 'External editor connection' });
    fireEvent.click(within(dialog).getByRole('button', { name: 'Custom SSH' }));
    const hostInput = within(dialog).getByRole('textbox', { name: 'SSH host' });
    fireEvent.change(hostInput, { target: { value: 'devbox' } });
    fireEvent.click(within(dialog).getByRole('button', { name: 'Apply' }));
    expect(within(dialog).getByRole('button', { name: 'devbox · custom' })).toBeInTheDocument();
    fireEvent.click(within(dialog).getByRole('button', { name: 'Close' }));

    fireEvent.click(more);
    fireEvent.click(await screen.findByText('Open in VS Code'));
    expect(urls.at(-1)).toBe('vscode://vscode-remote/ssh-remote+devbox/repo/?windowId=_blank');
  });

  // Removed checkouts keep Open in Editor visible as a disabled item with its explanation inside More actions.
  it('shows unavailable editor reason in the overflow menu when the worktree was removed', async () => {
    // Arrange an ultra-narrow chat header whose linked worktree was removed from disk.
    mountTaskHeader({ width: 290, snapshot: makeSnapshot({ removedWorktree: true }) });

    // Act by opening the overflow menu.
    fireEvent.click(screen.getByRole('button', { name: 'More actions' }));

    // Assert the editor menu item is disabled and carries its removal reason.
    const editorItem = await screen.findByRole('menuitem', { name: /Open in VS Code/i });
    expect(editorItem).toHaveAttribute('aria-disabled', 'true');
    await waitFor(() => expect(editorItem).toHaveTextContent('Worktree was removed'));
  });

  // Gradual Priority+ overflow keeps higher-priority chat actions inline until space runs out.
  it('folds chat lifecycle actions before workflow and editor as the header narrows', async () => {
    // Arrange an active chat header with controllable ResizeObserver notifications.
    let resize: ((width: number) => void) | undefined;
    vi.stubGlobal(
      'ResizeObserver',
      class {
        constructor(private callback: ResizeObserverCallback) {}
        observe() {
          resize = (width) =>
            this.callback(
              [
                {
                  borderBoxSize: [{ inlineSize: width, blockSize: 40 }],
                } as unknown as ResizeObserverEntry,
              ],
              this,
            );
        }
        unobserve() {}
        disconnect() {}
      },
    );
    mountTaskHeader({
      width: 480,
      snapshot: makeSnapshot({ active: true }),
      stop: <IconButton label="Stop" icon="■" onClick={vi.fn()} />,
      findControl: <IconButton label="Find in conversation" icon="?" onClick={vi.fn()} />,
    });

    // Assert all actions stay inline at 480px without an overflow trigger.
    expect(screen.getByRole('button', { name: 'Choose workflow' })).toBeVisible();
    expect(screen.getByRole('button', { name: 'Archive' })).toBeVisible();
    expect(screen.queryByRole('button', { name: 'More actions' })).toBeNull();

    // Act by narrowing to 440px where Archive and Delete overflow while Choose workflow stays inline.
    act(() => resize?.(440));
    expect(screen.getByRole('button', { name: 'Choose workflow' })).toBeVisible();
    expect(screen.queryByRole('button', { name: 'Archive' })).toBeNull();
    expect(screen.getByRole('button', { name: 'More actions' })).toBeVisible();

    // Act by narrowing to 340px where Choose workflow also folds into More actions.
    act(() => resize?.(340));
    expect(screen.queryByRole('button', { name: 'Choose workflow' })).toBeNull();
    expect(screen.getByRole('button', { name: 'Stop' })).toBeVisible();
    expect(screen.getByRole('button', { name: 'Find in conversation' })).toBeVisible();
  });

  // Startup failures after admitting an early prompt must surface Retry launch and Launch failed instead of Resume chat.
  it('labels startup failure recovery as Retry launch even when attempt_id is present', () => {
    // Arrange a failed chat with launch_failed true and an admitted startup attempt_id.
    const base = makeSnapshot();
    const failedLaunch = {
      ...base,
      chat: {
        ...base.chat,
        status: 'failed',
        attempt_id: 1,
        launch_failed: true,
        can_open: true,
        can_send: false,
      },
    } as unknown as TaskState;

    // Act by mounting the chat header at desktop width.
    mountTaskHeader({ width: 640, snapshot: failedLaunch });

    // Assert Retry launch and Launch failed appear instead of Resume chat.
    expect(screen.getByRole('button', { name: 'Retry launch' })).toBeVisible();
    expect(screen.queryByRole('button', { name: 'Resume chat' })).toBeNull();
    expect(screen.getByText('Launch failed')).toBeVisible();
  });
});
