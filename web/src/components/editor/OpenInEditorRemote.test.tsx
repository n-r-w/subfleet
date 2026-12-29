// @vitest-environment-options {"url":"http://workbox.test:7777"}
import { fireEvent, render, screen } from '@testing-library/react';
import { afterEach, expect, it, vi } from 'vitest';
import { ExternalEditorProvider } from '../../state/useExternalEditor';
import { OpenInEditorButton } from './OpenInEditorButton';

afterEach(() => {
  vi.restoreAllMocks();
});

// Nested views resolve automatic SSH with the nearest available daemon username.
it('inherits and overrides daemon usernames across nested remote views', () => {
  // Arrange nested launchers on a non-loopback host and capture their desktop handoffs.
  const launch = vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(() => {});
  render(
    <ExternalEditorProvider hostUser="outer">
      <ExternalEditorProvider>
        <OpenInEditorButton absPath="/inherited" isDir={false} />
        <ExternalEditorProvider hostUser="inner">
          <OpenInEditorButton absPath="/overridden" isDir={false} />
          <ExternalEditorProvider>
            <OpenInEditorButton absPath="/inner-inherited" isDir={false} />
          </ExternalEditorProvider>
        </ExternalEditorProvider>
        <OpenInEditorButton absPath="/outer" isDir={false} />
      </ExternalEditorProvider>
    </ExternalEditorProvider>,
  );

  // Act by launching each target directly.
  for (const button of screen.getAllByRole('button', { name: 'Open in VS Code' })) {
    fireEvent.click(button);
  }

  // Assert that overrides stay within their scope and descendants inherit them.
  expect(
    launch.mock.contexts.map((link) => (link as HTMLAnchorElement).getAttribute('href')),
  ).toEqual([
    'vscode://vscode-remote/ssh-remote+outer@workbox.test/inherited:1',
    'vscode://vscode-remote/ssh-remote+inner@workbox.test/overridden:1',
    'vscode://vscode-remote/ssh-remote+inner@workbox.test/inner-inherited:1',
    'vscode://vscode-remote/ssh-remote+outer@workbox.test/outer:1',
  ]);
});
