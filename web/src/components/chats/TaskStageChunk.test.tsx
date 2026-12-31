import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { act, cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { ConfigProvider } from 'antd';
import { afterEach, describe, expect, it, vi } from 'vitest';
import type { TaskCard } from '../../api/types';
import { task } from '../../test/shell';
import type { TaskLifecycle } from './useTaskLifecycle';

/** Managed task fixture for testing TaskLifecycleMenu stage picker chunk recovery. */
const stageTask: TaskCard = {
  ...task,
  kind: 'managed',
  origin: 'registered',
  status: 'finished',
};

/** Minimal TaskLifecycle stub for mounting TaskLifecycleMenu in isolation. */
const stubLifecycle = {
  archive: vi.fn(),
  restore: vi.fn(),
  remove: vi.fn(),
  rename: vi.fn(),
  empty: vi.fn(),
  removeProject: vi.fn(),
  deleteProject: vi.fn(),
  busy: false,
} as unknown as TaskLifecycle;

/** Renders a chat row with freshly imported ActionRow and TaskLifecycleMenu inside required providers. */
function renderMenuRow(
  Row: typeof import('../ui/ActionRow').ActionRow,
  Menu: typeof import('./TaskLifecycleMenu').TaskLifecycleMenu,
) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  return render(
    <QueryClientProvider client={client}>
      <ConfigProvider theme={{ token: { motion: false } }}>
        <Row className="sf-card-wrap">
          <button type="button" className="sf-card">
            {task.title}
          </button>
          <Menu
            task={stageTask}
            lifecycle={stubLifecycle}
            onCopyPath={vi.fn()}
            onCopyReference={vi.fn()}
          />
        </Row>
      </ConfigProvider>
    </QueryClientProvider>,
  );
}

afterEach(() => {
  cleanup();
  vi.resetModules();
  vi.restoreAllMocks();
});

describe('TaskLifecycleMenu stage picker chunk fallback', () => {
  // Button-initiated Set stage contains chunk failures inline without unmounting the chat row.
  it('renders inline recovery for button-initiated stage popover when chunk import fails', async () => {
    // Arrange a mounted chat row menu with a deferred failing StagePickerPopover import.
    vi.spyOn(console, 'error').mockImplementation(() => {});
    let rejectChunk!: () => void;
    vi.doMock(
      '../workstages/StagePickerPopover',
      () =>
        new Promise((_resolve, reject) => {
          rejectChunk = () => reject(new Error('Stage picker chunk unavailable'));
        }),
    );
    const [{ ActionRow }, { TaskLifecycleMenu }] = await Promise.all([
      import('../ui/ActionRow'),
      import('./TaskLifecycleMenu'),
    ]);
    renderMenuRow(ActionRow, TaskLifecycleMenu);

    // Act by opening the row menu, selecting Set stage, and rejecting the lazy chunk.
    fireEvent.click(screen.getByRole('button', { name: `Actions for ${task.title}` }));
    fireEvent.click(await screen.findByRole('menuitem', { name: 'Set stage' }));
    await waitFor(() => expect(rejectChunk).toBeDefined());
    await act(async () => {
      rejectChunk();
    });

    // Assert inline recovery renders while the chat row stays mounted.
    expect(await screen.findByText('Stage picker could not be loaded.')).toBeVisible();
    expect(screen.getByRole('button', { name: 'Reload page' })).toBeVisible();
    expect(screen.getByRole('button', { name: task.title })).toBeVisible();
  });

  // Right-click Set stage submenu contains chunk failures inline without unmounting the chat row.
  it('renders inline recovery for context-menu stage submenu when chunk import fails', async () => {
    // Arrange a mounted chat row menu with a deferred failing StagePickerPopover import.
    vi.spyOn(console, 'error').mockImplementation(() => {});
    let rejectChunk!: () => void;
    vi.doMock(
      '../workstages/StagePickerPopover',
      () =>
        new Promise((_resolve, reject) => {
          rejectChunk = () => reject(new Error('Stage picker chunk unavailable'));
        }),
    );
    const [{ ActionRow }, { TaskLifecycleMenu }] = await Promise.all([
      import('../ui/ActionRow'),
      import('./TaskLifecycleMenu'),
    ]);
    renderMenuRow(ActionRow, TaskLifecycleMenu);

    // Act by right-clicking the chat row, opening the Set stage submenu, and rejecting the lazy chunk.
    fireEvent.contextMenu(screen.getByRole('button', { name: task.title }), {
      button: 2,
      clientX: 40,
      clientY: 40,
    });
    const setStage = await screen.findByRole('menuitem', { name: 'Set stage' });
    await waitFor(() =>
      expect(screen.getByRole('menu')).toContainElement(document.activeElement as HTMLElement),
    );
    fireEvent.click(setStage);
    await waitFor(() => expect(rejectChunk).toBeDefined());
    await act(async () => {
      rejectChunk();
    });

    // Assert inline recovery renders inside the submenu while the chat row stays mounted.
    expect(await screen.findByText('Stage picker could not be loaded.')).toBeVisible();
    expect(screen.getByRole('button', { name: 'Reload page' })).toBeVisible();
    expect(screen.getByRole('button', { name: task.title })).toBeVisible();
  });
});
