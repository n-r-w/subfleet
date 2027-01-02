import { render, screen } from '@testing-library/react';
import { afterEach, expect, it, vi } from 'vitest';
import { App } from '../App';

vi.mock('../components/fileviewer/FileViewerPage', () => ({
  FileViewerPage: () => {
    throw new Error('viewer unavailable');
  },
}));

afterEach(() => window.history.replaceState({}, '', '/'));

// A standalone viewer route failure stays contained with an inline reload prompt.
it('renders an inline reload recovery alert when the standalone viewer fails', async () => {
  // Arrange a direct file viewer link and a viewer module that fails to render.
  window.history.replaceState({}, '', '/files/grant');

  // Act by rendering the standalone route.
  render(<App />);

  // Assert the chunk boundary shows the error alert and reload action.
  expect(await screen.findByRole('alert')).toBeVisible();
  expect(screen.getByRole('button', { name: 'Reload page' })).toBeVisible();
  expect(screen.getByRole('button', { name: 'Back' })).toBeDisabled();
  expect(screen.getByRole('button', { name: 'Forward' })).toBeDisabled();
});
