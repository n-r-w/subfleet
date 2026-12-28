import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { act, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { afterEach, expect, it, vi } from 'vitest';
import { checkoutState, reviewStatus } from './fixtures.testdata';
import GitReviewDrawer from './GitReviewDrawer';
import type { ReviewContext } from './reviewPair';

/** Mounts the review form with the real HTTP client and a fresh cache. */
function openReview(status = reviewStatus) {
  const context: ReviewContext = {
    task: 'task',
    pair: { root: '/repo', remote: 'origin', source_branch: 'feat', target_branch: 'origin/main' },
    state: checkoutState,
    status,
  };
  return render(
    <QueryClientProvider client={new QueryClient()}>
      <GitReviewDrawer context={context} drafts={new Map()} close={vi.fn()} />
    </QueryClientProvider>,
  );
}

afterEach(() => vi.unstubAllGlobals());

// A known request replaces all creation fields.
it('opens an existing MR instead of creating a duplicate', async () => {
  // Arrange
  vi.stubGlobal(
    'fetch',
    vi.fn(async () =>
      Response.json({
        ...reviewStatus,
        lookup_status: 'found',
        existing: { number: 42, title: 'Review', url: 'https://example.test/42', draft: false },
      }),
    ),
  );
  // Act
  openReview();
  // Assert
  const link = await screen.findByRole('link', { name: 'Open MR !42' });
  expect(link).toHaveAttribute('target', '_blank');
  expect(link).toHaveAttribute('rel', 'noopener noreferrer');
  expect(screen.queryByRole('textbox', { name: 'Title' })).toBeNull();
});

// Uncertain submission keeps the draft and blocks retry until an explicit lookup succeeds.
it('requires a recheck after an uncertain submission and then creates a draft', async () => {
  // Arrange
  let attempt = 0;
  const create = vi.fn();
  vi.stubGlobal(
    'fetch',
    vi.fn(async (_input, options) => {
      if (options?.method === 'POST') {
        create(JSON.parse(options.body));
        attempt += 1;
        if (attempt === 1)
          return Response.json(
            { error: 'Connection closed after submit', code: 'command_failed' },
            { status: 502 },
          );
        return Response.json({
          review: { number: 43, title: 'Example', url: 'https://example.test/43', draft: true },
        });
      }
      return Response.json(reviewStatus);
    }),
  );
  openReview();
  // Act
  fireEvent.change(await screen.findByRole('textbox', { name: 'Title' }), {
    target: { value: 'Example' },
  });
  fireEvent.click(screen.getByRole('checkbox', { name: 'Draft' }));
  fireEvent.click(screen.getByRole('button', { name: 'Create draft MR' }));
  // Assert
  expect(await screen.findByText('Connection closed after submit')).toBeVisible();
  expect(screen.getByRole('button', { name: 'Create draft MR' })).toBeDisabled();
  expect(screen.getByRole('textbox', { name: 'Title' })).toHaveValue('Example');
  // Act
  fireEvent.click(screen.getByRole('button', { name: 'Recheck open MR' }));
  await waitFor(() =>
    expect(screen.getByRole('button', { name: 'Create draft MR' })).toBeEnabled(),
  );
  fireEvent.click(screen.getByRole('button', { name: 'Create draft MR' }));
  // Assert
  expect(await screen.findByRole('link', { name: 'Open MR !43' })).toHaveAttribute(
    'href',
    'https://example.test/43',
  );
  expect(create).toHaveBeenLastCalledWith({
    root: '/repo',
    remote: 'origin',
    source_branch: 'feat',
    target_branch: 'origin/main',
    title: 'Example',
    description: '',
    draft: true,
  });
});

// Text drafting and copying work without a usable hosting CLI; changing refs aborts drafting.
it('cancels the old pair’s generation and keeps both copy controls in fallback', async () => {
  // Arrange
  const fallback = {
    ...reviewStatus,
    cli_status: 'unauthenticated' as const,
    cli_reason: 'Run glab auth login',
    lookup_status: 'unavailable' as const,
  };
  let signal: AbortSignal | undefined;
  let finish: ((response: Response) => void) | undefined;
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input, options) => {
      if (String(input).endsWith('/draft-review')) {
        signal = options.signal;
        return new Promise<Response>((resolve) => {
          finish = resolve;
        });
      }
      return Response.json(fallback);
    }),
  );
  openReview(fallback);
  // Act
  fireEvent.click(await screen.findByRole('button', { name: 'Generate title and description' }));
  fireEvent.mouseDown(screen.getByRole('combobox', { name: 'Source branch' }));
  const option = (await screen.findAllByText('fix')).find(
    (element) => !element.closest('[role="listbox"]'),
  );
  if (!option) throw Error('Source branch option not rendered');
  fireEvent.click(option);
  // Assert
  expect(signal?.aborted).toBe(true);
  await act(async () => {
    finish?.(Response.json({ title: 'Late', description: 'Late body' }));
  });
  expect(await screen.findByRole('textbox', { name: 'Title' })).toHaveValue('');
  expect(screen.getByRole('button', { name: 'Copy title' })).toBeEnabled();
  expect(screen.getByRole('button', { name: 'Copy description' })).toBeEnabled();
  expect(screen.getByText('Run glab auth login')).toBeVisible();
  expect(screen.queryByRole('checkbox', { name: 'Draft' })).toBeNull();
});
