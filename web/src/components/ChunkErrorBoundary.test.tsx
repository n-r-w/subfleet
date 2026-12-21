import { fireEvent, render, screen } from '@testing-library/react';
import { lazy, Suspense } from 'react';
import { afterEach, expect, it, vi } from 'vitest';
import { ChunkErrorBoundary } from './ChunkErrorBoundary';

afterEach(() => vi.unstubAllGlobals());

// A rejected import leaves the surrounding UI intact until the operator explicitly reloads.
it('offers explicit reload after a viewer chunk rejection', async () => {
  // Arrange a failing lazy import and observe requests to reload the document.
  const BrokenViewer = lazy(() => Promise.reject(new Error('chunk unavailable')));
  const reload = vi.fn();
  vi.stubGlobal('location', { reload });

  // Act by rendering the lazy viewer inside the workbench.
  render(
    <>
      <textarea aria-label="Draft" defaultValue="keep this draft" />
      <ChunkErrorBoundary navigation={<button type="button">Close viewer</button>}>
        <Suspense fallback="Loading">
          <BrokenViewer />
        </Suspense>
      </ChunkErrorBoundary>
    </>,
  );

  // Assert the failure is local and never triggers an automatic reload.
  expect(await screen.findByRole('alert')).toBeVisible();
  expect(screen.getByRole('button', { name: 'Close viewer' })).toBeVisible();
  expect(screen.getByRole('textbox', { name: 'Draft' })).toHaveValue('keep this draft');
  expect(reload).not.toHaveBeenCalled();

  // Act by choosing the recovery action; assert precisely one reload.
  fireEvent.click(screen.getByRole('button', { name: 'Reload page' }));
  expect(reload).toHaveBeenCalledTimes(1);
});
