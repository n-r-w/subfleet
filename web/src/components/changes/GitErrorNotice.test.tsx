import { act, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { App as AntApp, ConfigProvider } from 'antd';
import type { ReactElement } from 'react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { formatGitErrorDisplay, GitErrorNotice } from './GitErrorNotice';

/** Renders with AntD motion disabled for deterministic popover visibility in jsdom. */
function renderNotice(node: ReactElement) {
  return render(
    <ConfigProvider theme={{ token: { motion: false } }}>
      <AntApp>{node}</AntApp>
    </ConfigProvider>,
  );
}

/** Sets window width and notifies resize listeners for responsive placement checks. */
function setViewportWidth(width: number) {
  act(() => {
    Object.defineProperty(window, 'innerWidth', {
      configurable: true,
      writable: true,
      value: width,
    });
    window.dispatchEvent(new Event('resize'));
  });
}

describe('formatGitErrorDisplay', () => {
  // Verifies short single-line errors render in full without hiding details.
  it('keeps short single-line errors inline without details', () => {
    // Arrange
    const message = 'The checkout changed. Choose the Git action again.';

    // Act
    const result = formatGitErrorDisplay(message);

    // Assert
    expect(result).toEqual({
      summary: message,
      detail: message,
      hasDetails: false,
      lineCount: 1,
    });
  });

  // Verifies multi-line Git errors keep the first line as summary and preserve verbatim output.
  it('splits multi-line CLI errors into a first-line summary and verbatim detail', () => {
    // Arrange
    const message = [
      'switching branches would overwrite local changes',
      'git switch: exit status 1: error: Your local changes to the following files would be overwritten by checkout:',
      '\tweb/src/components/changes/ChangesPanel.tsx',
      'Aborting',
    ].join('\n');

    // Act
    const result = formatGitErrorDisplay(message);

    // Assert
    expect(result.summary).toBe('switching branches would overwrite local changes');
    expect(result.detail).toBe(message);
    expect(result.hasDetails).toBe(true);
    expect(result.lineCount).toBe(4);
  });

  // Verifies a single very long diagnostic line offers Details without inflating the line count hint.
  it('enables details for an oversized single-line diagnostic', () => {
    // Arrange
    const message = `git push failed: ${'remote-diagnostic-segment-'.repeat(8)}`;

    // Act
    const result = formatGitErrorDisplay(message);

    // Assert
    expect(result.summary).toBe(message);
    expect(result.detail).toBe(message);
    expect(result.hasDetails).toBe(true);
    expect(result.lineCount).toBe(1);
  });

  // Verifies prefixed partial failures keep short push errors directly visible inline.
  it('combines prefix with short single-line push errors inline', () => {
    // Arrange
    const prefix = 'Committed locally (a4f9c2e). Push failed';

    // Act
    const result = formatGitErrorDisplay('Remote advanced', prefix);

    // Assert
    expect(result).toEqual({
      summary: 'Committed locally (a4f9c2e). Push failed: Remote advanced',
      detail: 'Remote advanced',
      hasDetails: false,
      lineCount: 1,
    });
  });

  // Verifies prefixed partial failures keep raw multi-line git push stderr behind Details.
  it('keeps multi-line raw push stderr out of the compact summary when prefixed', () => {
    // Arrange
    const prefix = 'Committed locally (a4f9c2e). Push failed';
    const message = [
      'To github.com:n-r-w/subfleet-go.git',
      ' ! [rejected] master -> master (fetch first)',
      'error: failed to push some refs',
    ].join('\n');

    // Act
    const result = formatGitErrorDisplay(message, prefix);

    // Assert
    expect(result.summary).toBe('Committed locally (a4f9c2e). Push failed.');
    expect(result.detail).toBe(message);
    expect(result.hasDetails).toBe(true);
    expect(result.lineCount).toBe(3);
  });

  // Verifies prefixed multi-line failures include a concise human cause line when present.
  it('keeps a concise first cause line alongside the prefix for multi-line failures', () => {
    // Arrange
    const prefix = 'Committed locally (a4f9c2e). Push failed';
    const message = [
      'the branches have diverged',
      'git push: exit status 1: ! [rejected] master -> master (non-fast-forward)',
    ].join('\n');

    // Act
    const result = formatGitErrorDisplay(message, prefix);

    // Assert
    expect(result.summary).toBe(
      'Committed locally (a4f9c2e). Push failed: the branches have diverged',
    );
    expect(result.detail).toBe(message);
    expect(result.hasDetails).toBe(true);
    expect(result.lineCount).toBe(2);
  });
});

describe('GitErrorNotice', () => {
  afterEach(() => {
    setViewportWidth(1024);
  });

  // Verifies short errors show directly with dismiss support and no Details popover trigger.
  it('renders short errors inline with dismiss and omits Details', () => {
    // Arrange
    const onDismiss = vi.fn();
    renderNotice(<GitErrorNotice message="Nothing is staged." onDismiss={onDismiss} />);

    // Act & Assert
    expect(screen.getByRole('alert')).toHaveTextContent('Nothing is staged.');
    expect(screen.queryByRole('button', { name: 'Details' })).toBeNull();
    fireEvent.click(screen.getByRole('button', { name: 'Dismiss error' }));
    expect(onDismiss).toHaveBeenCalledTimes(1);
  });

  // Verifies multi-line errors keep raw output behind the popover and dismiss on Escape with focus return.
  it('opens verbatim output in a popover on Details and closes on Escape', async () => {
    // Arrange
    setViewportWidth(1280);
    const fullError = [
      'switching branches would overwrite local changes',
      'git switch: exit status 1: error: Your local changes to the following files would be overwritten:',
      '\tweb/src/components/changes/ChangesPanel.tsx',
      '\tweb/src/components/changes/changes.css',
    ].join('\n');
    renderNotice(
      <GitErrorNotice title="Switch branch failed" message={fullError} onDismiss={vi.fn()} />,
    );

    // Assert collapsed banner hides the raw file list while exposing the summary and line hint.
    expect(screen.getByRole('alert')).toHaveTextContent(
      'switching branches would overwrite local changes',
    );
    expect(screen.getByRole('alert')).toHaveTextContent('4 lines');
    expect(screen.queryByText(/ChangesPanel\.tsx/)).toBeNull();

    // Act by opening Details.
    const detailsTrigger = screen.getByRole('button', { name: 'Details' });
    fireEvent.click(detailsTrigger);

    // Assert popover renders title, verbatim diagnostic, Copy control, and left placement on desktop.
    const dialog = await screen.findByRole('dialog', { name: 'Switch branch failed' });
    await waitFor(() => expect(dialog).toBeVisible());
    expect(dialog).toHaveTextContent('ChangesPanel.tsx');
    expect(dialog).toHaveTextContent('changes.css');
    expect(screen.getByRole('button', { name: 'Copy' })).toBeVisible();
    expect(dialog.closest('.ant-popover')?.className).toContain('ant-popover-placement-leftTop');

    // Act by pressing Escape to dismiss the popover.
    fireEvent.keyDown(document, { key: 'Escape' });

    // Assert popover closes and focus returns to the Details trigger.
    await waitFor(() =>
      expect(screen.queryByRole('dialog', { name: 'Switch branch failed' })).toBeNull(),
    );
    expect(screen.getByRole('button', { name: 'Details' })).toHaveFocus();
  });

  // Verifies narrow viewports anchor the details popover below the banner rather than off-screen to the left.
  it('uses bottom placement on narrow viewports', async () => {
    // Arrange
    setViewportWidth(720);
    const fullError = 'Commit failed\ngit commit: exit status 1: lint error in ChangesPanel.tsx';
    renderNotice(<GitErrorNotice title="Commit failed" message={fullError} />);

    // Act
    fireEvent.click(screen.getByRole('button', { name: 'Details' }));

    // Assert
    const dialog = await screen.findByRole('dialog', { name: 'Commit failed' });
    expect(dialog.closest('.ant-popover')?.className).toContain('ant-popover-placement-bottomLeft');
  });

  // Verifies crossing the desktop/narrow breakpoint closes the popover rather than stranding it.
  it('closes the details popover when crossing the desktop layout breakpoint', async () => {
    // Arrange
    setViewportWidth(1280);
    renderNotice(
      <GitErrorNotice
        title="Push failed"
        message={'push rejected\n! [rejected] master -> master'}
      />,
    );
    fireEvent.click(screen.getByRole('button', { name: 'Details' }));
    expect(await screen.findByRole('dialog', { name: 'Push failed' })).toBeInTheDocument();

    // Act
    setViewportWidth(720);

    // Assert
    await waitFor(() => expect(screen.queryByRole('dialog', { name: 'Push failed' })).toBeNull());
  });
});
