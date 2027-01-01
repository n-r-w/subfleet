import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { act, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { useState } from 'react';
import { afterEach, expect, it, vi } from 'vitest';
import { checkoutState, mixedChanges, reviewStatus } from './fixtures.testdata';
import HostedReviewView from './HostedReviewView';
import { buildReviewContext, type ReviewContext, type ReviewDraft } from './reviewPair';

// Explicit branch locators override the verified checkout defaults.
it('resolves hosted comparison branches and review URL overrides', () => {
  // Arrange
  const target = { kind: 'task' as const, taskId: 'task' };
  const base = 'refs/remotes/origin/release';
  const data = { ...mixedChanges, git_state: { ...checkoutState, compare_refs: [base] } };
  const scope = { base, baseBranch: 'feat' };
  // Act
  const initial = buildReviewContext(target, data, scope);
  const explicit = buildReviewContext(target, data, scope, {
    source_branch: 'fix',
    target_branch: 'main',
  });
  // Assert
  expect(initial?.pair).toEqual({
    root: '/repo',
    remote: 'origin',
    source_branch: 'feat',
    target_branch: 'release',
  });
  expect(explicit?.pair).toMatchObject({ source_branch: 'fix', target_branch: 'main' });
});

/** Mounts the review form with the real HTTP client and a fresh cache. */
function openReview(
  status = reviewStatus,
  client = new QueryClient(),
  close = vi.fn(),
  actions = {},
) {
  const context: ReviewContext = {
    target: { kind: 'task', taskId: 'task' },
    pair: { root: '/repo', remote: 'origin', source_branch: 'feat', target_branch: undefined },
    state: checkoutState,
    status,
  };
  const host = (open: boolean) => (
    <QueryClientProvider client={client}>
      <Harness context={context} open={open} close={close} {...actions} />
    </QueryClientProvider>
  );
  const view = render(host(true));
  return (open: boolean) => view.rerender(host(open));
}

/** Keeps the pair store mounted as the form is closed and reopened. */
function Harness({
  context,
  open,
  close,
  onClose,
  onPairChange,
}: {
  onClose?: () => void;
  onPairChange?: (pair: ReviewContext['pair']) => void;
  context: ReviewContext;
  open: boolean;
  close: () => void;
}) {
  const [drafts, setDrafts] = useState(() => new Map<string, ReviewDraft>());
  const [pair, setPair] = useState(context.pair);
  return (
    open && (
      <HostedReviewView
        context={{ ...context, pair }}
        drafts={drafts}
        close={close}
        onClose={onClose}
        onPairChange={(next) => {
          setPair(next);
          onPairChange?.(next);
        }}
        updateDraft={(key, update) =>
          setDrafts((previous) => new Map(previous).set(key, update(previous.get(key))))
        }
      />
    )
  );
}

afterEach(() => vi.unstubAllGlobals());

// Back and Close delegate to distinct host actions.
it('delegates Back and Close to the host', () => {
  // Arrange an opened review draft.
  const back = vi.fn();
  vi.stubGlobal(
    'fetch',
    vi.fn(async () => Response.json(reviewStatus)),
  );
  const onClose = vi.fn();
  openReview(reviewStatus, new QueryClient(), back, { onClose });
  // Act by using the leading navigation command.
  fireEvent.click(screen.getByRole('button', { name: 'Back' }));
  // Assert navigation is delegated to the owning surface.
  expect(back).toHaveBeenCalledOnce();
  // Act and assert: Close returns to the root.
  fireEvent.click(screen.getByRole('button', { name: 'Close' }));
  expect(onClose).toHaveBeenCalledOnce();
});

// Retargeting the remote to another host does not reuse an old draft or retry gate.
it('isolates drafts and submission state when only the host changes', async () => {
  // Arrange two hosts for the same repository path and branch pair.
  const client = new QueryClient();
  let status = { ...reviewStatus, host: 'gitlab.first.example' };
  const failedSubmission = 'Connection closed after submit';
  vi.stubGlobal(
    'fetch',
    vi.fn(async (_input, options) =>
      options?.method === 'POST'
        ? Response.json({ error: failedSubmission, code: 'command_failed' }, { status: 502 })
        : Response.json(status),
    ),
  );
  const show = openReview(status, client);

  // Act by editing and attempting to submit to the first host.
  fireEvent.change(await screen.findByRole('textbox', { name: 'Title' }), {
    target: { value: 'First host draft' },
  });
  fireEvent.click(screen.getByRole('button', { name: 'Create MR' }));

  // Assert the first host retains its retry gate.
  expect(await screen.findByText(failedSubmission)).toBeVisible();

  // Act by reopening after retargeting the same remote alias.
  show(false);
  status = { ...status, host: 'gitlab.second.example' };
  await client.resetQueries();
  show(true);

  // Assert the replacement host has a fresh draft and can submit independently.
  const title = await screen.findByRole('textbox', { name: 'Title' });
  await waitFor(() => expect(title).toBeEnabled());
  expect(title).toHaveValue('');
  expect(screen.queryByText(failedSubmission)).toBeNull();
  fireEvent.change(title, { target: { value: 'Second host draft' } });
  await waitFor(() => expect(screen.getByRole('button', { name: 'Create MR' })).toBeEnabled());
});

// A late creation response for an earlier host must not overwrite the current host's confirmed link.
it('ignores a late creation receipt after an in-place host change', async () => {
  // Arrange deferred creation on host A, then an in-place refresh to host B.
  const client = new QueryClient();
  let status: typeof reviewStatus = { ...reviewStatus, host: 'gitlab.a.example' };
  let resolveA!: (response: Response) => void;
  let posts = 0;
  vi.stubGlobal(
    'fetch',
    vi.fn((_input, options) => {
      if (options?.method !== 'POST') return Promise.resolve(Response.json(status));
      posts += 1;
      if (posts === 1) return new Promise<Response>((resolve) => (resolveA = resolve));
      status = {
        ...status,
        lookup_status: 'found',
        existing: {
          number: 77,
          title: 'Host B MR',
          url: 'https://gitlab.b.example/77',
          draft: false,
          state: 'open',
        },
      };
      return Promise.resolve(Response.json({ review: status.existing }));
    }),
  );
  openReview(status, client);

  // Act by starting creation on host A, refreshing to host B without unmounting, and confirming B.
  fireEvent.change(await screen.findByRole('textbox', { name: 'Title' }), {
    target: { value: 'Host A MR' },
  });
  fireEvent.click(screen.getByRole('button', { name: 'Create MR' }));
  await waitFor(() => expect(posts).toBe(1));

  status = { ...reviewStatus, host: 'gitlab.b.example' };
  await act(async () => {
    await client.invalidateQueries();
  });
  const titleB = await screen.findByRole('textbox', { name: 'Title' });
  await waitFor(() => expect(titleB).toHaveValue(''));
  await waitFor(() => expect(titleB).toBeEnabled());
  fireEvent.change(titleB, { target: { value: 'Host B MR' } });
  fireEvent.click(screen.getByRole('button', { name: 'Create MR' }));
  const linkB = await screen.findByRole('link', { name: /Open MR !77/ });
  expect(linkB).toHaveAttribute('href', 'https://gitlab.b.example/77');

  // Act by resolving host A's creation after B is active while any follow-up lookup would error.
  status = {
    ...reviewStatus,
    host: 'gitlab.b.example',
    lookup_status: 'error',
    existing: undefined,
  };
  await act(async () => {
    resolveA(
      Response.json({
        review: {
          number: 55,
          title: 'Host A MR',
          url: 'https://gitlab.a.example/55',
          draft: false,
          state: 'open',
        },
      }),
    );
    await Promise.resolve();
  });

  // Assert host B's confirmed review link remains active.
  await waitFor(() =>
    expect(screen.getByRole('link', { name: /Open MR !77/ })).toHaveAttribute(
      'href',
      'https://gitlab.b.example/77',
    ),
  );
});

// A known request replaces all creation fields.
it('opens an existing MR instead of creating a duplicate', async () => {
  // Arrange
  vi.stubGlobal(
    'fetch',
    vi.fn(async () =>
      Response.json({
        ...reviewStatus,
        lookup_status: 'found',
        existing: {
          number: 42,
          title: 'Review',
          url: 'https://example.test/42',
          draft: false,
          state: 'open',
        },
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

/** Selects an option from the Ant Design Target branch combobox. */
async function pickTargetBranch(target: string) {
  fireEvent.mouseDown(screen.getByRole('combobox', { name: 'Target branch' }));
  const option = (await screen.findAllByText(target)).find(
    (element) => !element.closest('[role="listbox"]') && element.closest('.ant-select-item-option'),
  );
  if (!option) throw Error(`Target ${target} not rendered`);
  fireEvent.click(option);
}

// A merged request replaces creation fields and heading with merged status and a neutral browser link.
it('shows merged status instead of the creation form when the pair is already merged', async () => {
  // Arrange a host where main is already merged and release is still creatable.
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input) => {
      const target = new URL(String(input), location.origin).searchParams.get('target') ?? 'main';
      if (target === 'release') {
        return Response.json({ ...reviewStatus, target_branch: 'release' });
      }
      return Response.json({
        ...reviewStatus,
        target_branch: 'main',
        lookup_status: 'found',
        existing: {
          number: 708,
          title: 'Merged MR',
          url: 'https://example.test/708',
          draft: false,
          state: 'merged',
        },
      });
    }),
  );
  // Act
  openReview();
  // Assert the header reflects the existing MR rather than advertising Create MR.
  expect(await screen.findByText('MR !708 is already merged for these branches.')).toBeVisible();
  expect(screen.getByText('MR !708')).toBeVisible();
  expect(screen.queryByText('Create MR')).toBeNull();
  const link = screen.getByRole('link', { name: /MR !708.*Merged/ });
  expect(link).toHaveAttribute('href', 'https://example.test/708');
  expect(link).not.toHaveClass('ant-btn-primary');
  expect(screen.queryByRole('textbox', { name: 'Title' })).toBeNull();

  // Act by switching to an unmerged target branch.
  await pickTargetBranch('release');

  // Assert the creation heading and form return for the unmerged target.
  expect(await screen.findByRole('textbox', { name: 'Title' })).toBeEnabled();
  expect(screen.getAllByText('Create MR').length).toBeGreaterThanOrEqual(1);
});

// Uncertain submission keeps the draft and blocks retry until an explicit lookup succeeds.
it('requires a recheck after an uncertain submission and then creates a draft', async () => {
  // Arrange
  let attempt = 0;
  const created = {
    number: 43,
    title: 'Example',
    url: 'https://example.test/43',
    draft: true,
    state: 'open' as const,
  };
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
        return Response.json({ review: created });
      }
      return Response.json(
        attempt === 2
          ? { ...reviewStatus, lookup_status: 'found', existing: created }
          : reviewStatus,
      );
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
    target_branch: reviewStatus.target_branch,
    title: 'Example',
    description: '',
    draft: true,
  });
});

// Reopening the form after the hosted review closes shows the editable draft, not the receipt.
it('discards the creation receipt on close and trusts a fresh lookup on reopen', async () => {
  // Arrange an open review only after creation, then let it be closed externally.
  const created = {
    number: 44,
    title: 'Example',
    url: 'https://example.test/44',
    draft: false,
    state: 'open' as const,
  };
  let lookup = reviewStatus;
  const fetch = vi.fn(async (_input, options) => {
    if (options?.method === 'POST') {
      lookup = { ...reviewStatus, lookup_status: 'found', existing: created };
      return Response.json({ review: created });
    }
    return Response.json(lookup);
  });
  vi.stubGlobal('fetch', fetch);
  const show = openReview();

  // Act by creating, closing the form, then reopening after the host closes the review.
  fireEvent.change(await screen.findByRole('textbox', { name: 'Title' }), {
    target: { value: 'Example' },
  });
  fireEvent.click(screen.getByRole('button', { name: 'Create MR' }));
  expect(await screen.findByRole('link', { name: 'Open MR !44' })).toBeVisible();
  show(false);
  lookup = reviewStatus;
  fetch.mockClear();
  show(true);

  // Assert a fresh lookup restores the editable form while retaining the title.
  expect(await screen.findByRole('textbox', { name: 'Title' })).toHaveValue('Example');
  expect(screen.getByRole('textbox', { name: 'Description' })).toBeEnabled();
  expect(screen.queryByRole('link', { name: 'Open MR !44' })).toBeNull();
  expect(fetch).toHaveBeenCalled();
});

// Reselecting a canonical branch restores its draft even though it was initially inferred.
it('keeps canonical pair drafts when selecting another target and returning', async () => {
  // Arrange a host with a default target and a second selectable branch.
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input) => {
      const url = new URL(String(input), location.origin);
      return Response.json({
        ...reviewStatus,
        target_branch: url.searchParams.get('target') ?? 'main',
      });
    }),
  );
  const onPairChange = vi.fn();
  openReview(reviewStatus, new QueryClient(), vi.fn(), { onPairChange });
  fireEvent.change(await screen.findByRole('textbox', { name: 'Title' }), {
    target: { value: 'For main' },
  });

  // Act by moving to release and explicitly choosing main again.
  await pickTargetBranch('release');
  await waitFor(() => expect(screen.getByRole('textbox', { name: 'Title' })).toHaveValue(''));
  await pickTargetBranch('main');

  // Assert explicit and inferred selection address the same draft.
  expect(onPairChange.mock.calls.map(([pair]) => pair.target_branch)).toEqual(['release', 'main']);
  expect(await screen.findByDisplayValue('For main')).toBeVisible();
});

// A failed refresh must not turn cached absence into permission to create.
it('blocks creation after a background lookup fails without disabling drafting', async () => {
  // Arrange a ready pair and then fail its next lookup.
  let fail = false;
  const client = new QueryClient();
  vi.stubGlobal(
    'fetch',
    vi.fn(async () =>
      fail
        ? Response.json({ error: 'Lookup unavailable' }, { status: 502 })
        : Response.json(reviewStatus),
    ),
  );
  openReview(reviewStatus, client);
  fireEvent.change(await screen.findByRole('textbox', { name: 'Title' }), {
    target: { value: 'Manual' },
  });
  await waitFor(() => expect(screen.getByRole('button', { name: 'Create MR' })).toBeEnabled());

  // Act
  fail = true;
  await act(() => client.invalidateQueries({ queryKey: ['gitReview'] }));

  // Assert
  expect(await screen.findByText('Data out of date')).toBeVisible();
  expect(screen.queryByText('Lookup unavailable')).toBeNull();
  expect(screen.getByRole('button', { name: 'Create MR' })).toBeDisabled();
  expect(screen.getByRole('button', { name: 'Copy title' })).toBeEnabled();
  expect(screen.getByRole('textbox', { name: 'Title' })).toHaveValue('Manual');
});

// A submission lives beyond an individual form and never overwrites later edits.
it('keeps in-flight submission and recheck state across reopen', async () => {
  // Arrange a deferred POST and the same draft store across mounts.
  const client = new QueryClient();
  let finish: ((value: Response) => void) | undefined;
  const create = vi.fn(
    () =>
      new Promise<Response>((resolve) => {
        finish = resolve;
      }),
  );
  vi.stubGlobal(
    'fetch',
    vi.fn(async (_input, options) =>
      options?.method === 'POST' ? create() : Response.json(reviewStatus),
    ),
  );
  const show = openReview(reviewStatus, client);
  fireEvent.change(await screen.findByRole('textbox', { name: 'Title' }), {
    target: { value: 'Original' },
  });
  fireEvent.click(screen.getByRole('button', { name: 'Create MR' }));
  await waitFor(() => expect(create).toHaveBeenCalledTimes(1));

  // Act by reopening, editing the draft and receiving an uncertain response.
  show(false);
  show(true);
  const title = await screen.findByRole('textbox', { name: 'Title' });
  expect(screen.getByRole('button', { name: 'Create MR' })).toBeDisabled();
  fireEvent.change(title, { target: { value: 'Revised' } });
  await act(async () => finish?.(Response.json({ error: 'Submit timed out' }, { status: 502 })));

  // Assert the pair still requires a recheck and the last edit survives another reopen.
  expect(await screen.findByText('Submit timed out')).toBeVisible();
  expect(screen.getByRole('button', { name: 'Create MR' })).toBeDisabled();
  show(false);
  show(true);
  expect(await screen.findByDisplayValue('Revised')).toBeVisible();
  expect(screen.getByRole('button', { name: 'Create MR' })).toBeDisabled();
  expect(create).toHaveBeenCalledTimes(1);

  // Act by rechecking after the failure and assert a successful absence permits retry.
  const recheck = await screen.findByRole('button', { name: 'Recheck open MR' });
  await waitFor(() => expect(recheck).toBeEnabled());
  fireEvent.click(recheck);
  await waitFor(() => expect(screen.getByRole('button', { name: 'Create MR' })).toBeEnabled());
});

// Text drafting and copying work without a usable hosting CLI; changing refs aborts drafting.
it('cancels the old pair’s generation and keeps both copy controls in fallback', async () => {
  // Arrange
  const fallback = {
    ...reviewStatus,
    cli_status: 'unauthenticated' as const,
    cli_reason: 'run glab: auth login required',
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
  expect(screen.getByRole('button', { name: 'Copy title' })).toBeDisabled();
  expect(screen.getByRole('button', { name: 'Copy description' })).toBeDisabled();
  expect(screen.getByPlaceholderText('Title')).toBeVisible();
  expect(screen.getByPlaceholderText('Description')).toBeVisible();
  const warning = screen.getByText(fallback.cli_reason);
  expect(warning.textContent).toBe(fallback.cli_reason);
  expect(screen.queryByRole('checkbox', { name: 'Draft' })).toBeNull();
});
