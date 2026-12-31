import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { ConfigProvider } from 'antd';
import { useState } from 'react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import type { useWorkStages } from '../../state/useWorkStages';
import { stages } from '../../test/board';

/** Catalog fixture mimicking a settled work-stage catalog query. */
const catalogFixture = {
  data: { stages },
  isPending: false,
  error: null,
  refetch: vi.fn(),
} as unknown as ReturnType<typeof useWorkStages>;

/** Stateful harness mounting the freshly imported StagesAndFoldingPopover. */
function renderPopover(
  Component: typeof import('./StagesAndFoldingPopover').StagesAndFoldingPopover,
) {
  function Host() {
    const [open, setOpen] = useState(false);
    const [fold, setFold] = useState(true);
    return (
      <ConfigProvider theme={{ token: { motion: false } }}>
        <Component
          open={open}
          onOpenChange={setOpen}
          catalog={catalogFixture}
          selectedStages={[]}
          onChangeStages={vi.fn()}
          foldParked={fold}
          onFoldParkedChange={setFold}
          search=""
        />
      </ConfigProvider>
    );
  }
  return render(<Host />);
}

afterEach(() => {
  cleanup();
  vi.resetModules();
  vi.restoreAllMocks();
});

describe('StagesAndFoldingPopover deferred loading', () => {
  // Deferred stage-filter mount places focus in search when the user has not moved inside the popover.
  it('focuses stage search when the deferred body mounts while focus remains on the trigger', async () => {
    // Arrange a fresh lazy StageFilterControl module pending manual resolution.
    let resolveChunk!: () => void;
    vi.doMock('../workstages/StageFilterControl', async (importOriginal) => {
      const actual = await importOriginal<typeof import('../workstages/StageFilterControl')>();
      return new Promise<typeof actual>((resolve) => {
        resolveChunk = () => resolve(actual);
      });
    });
    const { StagesAndFoldingPopover } = await import('./StagesAndFoldingPopover');
    renderPopover(StagesAndFoldingPopover);
    const trigger = screen.getByRole('button', { name: 'Filters' });
    trigger.focus();

    // Act by opening the popover before the lazy stage filter finishes loading.
    fireEvent.click(trigger);
    expect(await screen.findByText('Loading stages…')).toBeInTheDocument();
    expect(trigger).toHaveFocus();

    // Act by resolving the deferred module after the popover is already open.
    await waitFor(() => expect(resolveChunk).toBeDefined());
    await act(async () => {
      resolveChunk();
    });

    // Assert the stage search box receives focus once mounted.
    const search = await screen.findByRole('searchbox', { name: 'Filter stages' });
    await waitFor(() => expect(search).toHaveFocus());
  });

  // Deferred stage-filter mount avoids stealing focus if the user already moved to the folding checkbox.
  it('does not steal focus from the folding checkbox when the deferred body resolves', async () => {
    // Arrange a fresh lazy StageFilterControl module pending manual resolution.
    let resolveChunk!: () => void;
    vi.doMock('../workstages/StageFilterControl', async (importOriginal) => {
      const actual = await importOriginal<typeof import('../workstages/StageFilterControl')>();
      return new Promise<typeof actual>((resolve) => {
        resolveChunk = () => resolve(actual);
      });
    });
    const { StagesAndFoldingPopover } = await import('./StagesAndFoldingPopover');
    renderPopover(StagesAndFoldingPopover);
    const trigger = screen.getByRole('button', { name: 'Filters' });

    // Act by opening the popover and focusing the folding checkbox while stages load.
    fireEvent.click(trigger);
    const dialog = await screen.findByRole('dialog', { name: 'Stages and folding' });
    const checkbox = within(dialog).getByRole('checkbox', {
      name: 'Fold waiting & on hold inside projects',
    });
    checkbox.focus();
    expect(checkbox).toHaveFocus();

    // Act by resolving the deferred stage filter module.
    await waitFor(() => expect(resolveChunk).toBeDefined());
    await act(async () => {
      resolveChunk();
    });

    // Assert the search box mounts while focus stays on the folding checkbox.
    await within(dialog).findByRole('searchbox', { name: 'Filter stages' });
    expect(checkbox).toHaveFocus();
  });

  // Rejected stage-filter chunk renders inline recovery while leaving the folding control and dismissal intact.
  it('renders inline chunk recovery without unmounting the popover when the stage filter import fails', async () => {
    // Arrange a fresh lazy StageFilterControl module that rejects when opened.
    vi.spyOn(console, 'error').mockImplementation(() => {});
    let rejectChunk!: () => void;
    vi.doMock(
      '../workstages/StageFilterControl',
      () =>
        new Promise((_resolve, reject) => {
          rejectChunk = () => reject(new Error('Stage filter chunk unavailable'));
        }),
    );
    const { StagesAndFoldingPopover } = await import('./StagesAndFoldingPopover');
    renderPopover(StagesAndFoldingPopover);

    // Act by opening the popover and rejecting the dynamic import.
    fireEvent.click(screen.getByRole('button', { name: 'Filters' }));
    await waitFor(() => expect(rejectChunk).toBeDefined());
    await act(async () => {
      rejectChunk();
    });

    // Assert inline recovery renders inside the popover while the folding control remains usable.
    const dialog = await screen.findByRole('dialog', { name: 'Stages and folding' });
    expect(await within(dialog).findByText('Stage filters could not be loaded.')).toBeVisible();
    expect(within(dialog).getByRole('button', { name: 'Reload page' })).toBeVisible();
    expect(
      within(dialog).getByRole('checkbox', { name: 'Fold waiting & on hold inside projects' }),
    ).toBeVisible();
  });
});
