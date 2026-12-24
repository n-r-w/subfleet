import { fireEvent, render, screen } from '@testing-library/react';
import { afterEach, expect, it, vi } from 'vitest';
import { App } from '../App';

vi.mock('../components/fileviewer/FileViewerPage', () => ({
  FileViewerPage: () => {
    throw new Error('viewer unavailable');
  },
}));
vi.mock('../components/shell/MonitorShell', () => ({ MonitorShell: () => <main>Workbench</main> }));

afterEach(() => window.history.replaceState({}, '', '/'));

// A viewer route failure leaves an in-app path back to the workbench.
it('keeps Back available when the standalone viewer fails', async () => {
  // Arrange a direct deep link and a viewer that cannot render.
  window.history.replaceState({}, '', '/files/grant');

  // Act by opening the standalone route and leaving the failed viewer.
  render(<App />);
  expect(await screen.findByRole('alert')).toBeVisible();
  const exit = screen.getByRole('link', { name: 'Return to workbench' });
  expect(exit.closest('.sf-viewer-actions')).toBeInTheDocument();
  fireEvent.click(exit);

  // Assert the workbench is available without a document reload.
  expect(screen.getByRole('main')).toHaveTextContent('Workbench');
});
