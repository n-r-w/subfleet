import { act, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, expect, it, vi } from 'vitest';
import { ExternalEditorProvider } from '../../state/useExternalEditor';
import { OpenInEditorButton } from './OpenInEditorButton';

afterEach(() => {
  vi.restoreAllMocks();
  localStorage.clear();
});

// Choosing a preset launches it and immediately changes all buttons in the tab.
it('launches and remembers the chosen preset, including across nested providers', async () => {
  // Arrange two controls sharing the browser's fallback preferences after invalid stored data.
  localStorage.setItem('subfleet.externalEditor.id', 'unknown');
  localStorage.setItem('subfleet.externalEditor.connection', '{');
  const urls: string[] = [];
  vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(function (
    this: HTMLAnchorElement,
  ) {
    urls.push(this.getAttribute('href') ?? '');
  });
  render(
    <ExternalEditorProvider>
      <OpenInEditorButton absPath="/one.repo" isDir />
      <ExternalEditorProvider>
        <OpenInEditorButton absPath="/two" isDir={false} line={22} />
      </ExternalEditorProvider>
    </ExternalEditorProvider>,
  );
  // Act by clicking the default launcher.
  const [first] = screen.getAllByRole('button', { name: 'Open in VS Code' });
  if (!first) throw Error('Missing first launcher');
  fireEvent.click(first);
  // Assert the default launches the directory.
  expect(urls).toEqual(['vscode://file/one.repo/?windowId=_blank']);

  // Act by selecting Zed from the nested picker.
  const [, second] = screen.getAllByRole('button', { name: 'Choose external editor' });
  if (!second) throw Error('Missing second launcher menu');
  fireEvent.click(second);
  fireEvent.click(await screen.findByRole('menuitem', { name: 'Zed' }));
  // Assert selection launches and persists the preset, dismisses the picker, and restores focus.
  expect(second).toHaveAttribute('aria-expanded', 'false');
  expect(second).toHaveFocus();
  expect(urls.at(-1)).toBe('zed://file/two:22');
  expect(screen.getAllByRole('button', { name: 'Open in Zed' })).toHaveLength(2);
  expect(localStorage.getItem('subfleet.externalEditor.id')).toBe('zed');
  // Act and assert: a different tab changes the selection back to Cursor.
  act(() =>
    window.dispatchEvent(
      new StorageEvent('storage', {
        key: 'subfleet.externalEditor.id',
        newValue: 'cursor',
        storageArea: localStorage,
      }),
    ),
  );
  const cursorButtons = screen.getAllByRole('button', { name: 'Open in Cursor' });
  expect(cursorButtons).toHaveLength(2);
  // Act and assert: a connection change from that tab also reaches nested controls.
  act(() =>
    window.dispatchEvent(
      new StorageEvent('storage', {
        key: 'subfleet.externalEditor.connection',
        newValue: JSON.stringify({ mode: 'ssh', sshHost: 'devbox' }),
        storageArea: localStorage,
      }),
    ),
  );
  const [, nested] = cursorButtons;
  if (!nested) throw Error('Missing nested launcher');
  fireEvent.click(nested);
  expect(urls.at(-1)).toBe('cursor://vscode-remote/ssh-remote+devbox/two:22');
});

// An SSH tunnel override can be edited without dismissing the preset menu.
it('applies a validated SSH alias and resets to automatic loopback targeting', async () => {
  // Arrange a local worktree and capture the launches.
  const urls: string[] = [];
  vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(function (
    this: HTMLAnchorElement,
  ) {
    urls.push(this.getAttribute('href') ?? '');
  });
  render(
    <ExternalEditorProvider>
      <OpenInEditorButton absPath="/work" isDir />
    </ExternalEditorProvider>,
  );
  // Act: open the footer and try a malformed host before applying an alias.
  fireEvent.click(screen.getByRole('button', { name: 'Choose external editor' }));
  fireEvent.click(await screen.findByRole('button', { name: 'Local machine · auto' }));
  fireEvent.click(screen.getByRole('button', { name: 'Custom SSH' }));
  const host = screen.getByRole('textbox', { name: 'SSH host' });
  fireEvent.change(host, { target: { value: 'bad/host' } });
  // Assert invalid input is identified and an unapplied option does not offer a reset.
  expect(host).toHaveAttribute('aria-invalid', 'true');
  expect(screen.getByRole('button', { name: 'Apply' })).toBeDisabled();
  expect(screen.queryByRole('button', { name: 'Reset to auto' })).toBeNull();
  // Act by applying a valid alias.
  fireEvent.change(host, { target: { value: 'devbox' } });
  fireEvent.click(screen.getByRole('button', { name: 'Apply' }));
  // Assert the menu stays open and the override takes effect.
  expect(screen.getByRole('button', { name: 'Choose external editor' })).toHaveAttribute(
    'aria-expanded',
    'true',
  );
  expect(screen.getByRole('button', { name: 'devbox · custom' })).toBeInTheDocument();
  fireEvent.click(screen.getByRole('button', { name: 'Open in VS Code' }));
  expect(urls.at(-1)).toBe('vscode://vscode-remote/ssh-remote+devbox/work/?windowId=_blank');
  // Act and assert: reset from the footer and launch locally again.
  if (!screen.queryByRole('button', { name: 'Reset to auto' })) {
    if (!screen.queryByRole('button', { name: 'devbox · custom' }))
      fireEvent.click(screen.getByRole('button', { name: 'Choose external editor' }));
    fireEvent.click(await screen.findByRole('button', { name: 'devbox · custom' }));
  }
  fireEvent.click(screen.getByRole('button', { name: 'Reset to auto' }));
  fireEvent.click(screen.getByRole('button', { name: 'Open in VS Code' }));
  expect(urls.at(-1)).toBe('vscode://file/work/?windowId=_blank');
});
