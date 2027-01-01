import { act, fireEvent, screen, waitFor, within } from '@testing-library/react';
import { beforeEach, expect, it, vi } from 'vitest';
import type { Changes } from '../../api/types';
import { registerMonitorShellHooks } from '../../test/monitorShell';
import { browse, detail, page, task } from '../../test/shell';
import { checkoutState, mixedChanges, reviewStatus } from './fixtures.testdata';

registerMonitorShellHooks();

/** Provides a running shell with changing checkout snapshots and records explicit writes. */
function installCheckout(
  initial: Changes,
  onCommit?: () => unknown,
  onReview = () => Promise.resolve(Response.json(reviewStatus)),
  onGitPost?: (endpoint: string) => Response | undefined,
) {
  let checkout = initial;
  const requests: { endpoint: string; body: Record<string, unknown> }[] = [];
  const reads: URL[] = [];
  const reviews: URL[] = [];
  globalThis.fetch = vi.fn(async (input, init) => {
    const url = new URL(String(input), location.origin);
    if (url.pathname.endsWith('/outcomes'))
      return Response.json({ outcomes_cut: 'boot:1', outcomes: [] });
    if (url.pathname.endsWith('/orch-alpha')) return Response.json({ ...detail, task });
    if (url.pathname.endsWith('/changes')) return Response.json(checkout);
    if (url.pathname.endsWith('/diff')) {
      reads.push(url);
      const reqLayer = url.searchParams.get('layer') ?? 'local';
      const reqPath = url.searchParams.get('path') ?? '';
      const sections =
        reqLayer === 'staged'
          ? [
              {
                section: 'staged',
                kind: 'metadata',
                editable: false,
                plain_patch: 'staged only patch',
              },
            ]
          : reqLayer === 'unstaged'
            ? [
                {
                  section: 'unstaged',
                  kind: 'metadata',
                  editable: false,
                  plain_patch: 'working copy patch',
                },
              ]
            : reqLayer === 'commit' || reqLayer === 'committed'
              ? [
                  {
                    section: reqLayer,
                    kind: 'metadata',
                    editable: false,
                    plain_patch: 'example patch',
                  },
                ]
              : [
                  {
                    section: 'staged',
                    kind: 'metadata',
                    editable: false,
                    plain_patch: 'staged only patch',
                  },
                  {
                    section: 'unstaged',
                    kind: 'metadata',
                    editable: false,
                    plain_patch: 'working copy patch',
                  },
                ];
      return Response.json({
        file: {
          path: reqPath,
          preview: 'text',
          index: { status: '' },
          worktree: { status: '' },
        },
        sections,
        committed_layer: { status: 'A', lines: { added: 5, removed: 0 } },
      });
    }
    if (url.pathname.includes('/git/') && init?.method === 'POST') {
      const endpoint = url.pathname.split('/').at(-1) ?? '';
      requests.push({
        endpoint,
        body: JSON.parse(String(init.body)),
      });
      const override = onGitPost?.(endpoint);
      if (override) return override;
      if (url.pathname.endsWith('/draft-commit'))
        return Response.json({ message: 'Generated from index', index_hash: 'index-1' });
      if (url.pathname.endsWith('/commit'))
        return Response.json(
          onCommit?.() ?? { committed: true, commit_oid: 'new', short_oid: 'new' },
        );
      return Response.json({});
    }
    if (url.pathname.endsWith('/git/review')) {
      reviews.push(url);
      return onReview();
    }
    return Response.json(page);
  });
  return {
    requests,
    reads,
    reviews,
    replace: (value: Changes) => {
      checkout = value;
    },
  };
}

beforeEach(() => localStorage.clear());

// The bar owns linked checkout identity and the branch picker denotes a Git action.
it('presents the current branch in the bar with a neutral branch picker', async () => {
  // Arrange
  installCheckout(mixedChanges);
  const normal = globalThis.fetch;
  vi.stubGlobal('fetch', async (input: RequestInfo | URL, init?: RequestInit) =>
    String(input).endsWith('/checkouts')
      ? Response.json({
          workspaces: [
            { physical_cwd: '/main', branch: 'main' },
            { physical_cwd: '/repo', branch: 'old', session_ids: ['s', 'peer'], is_main: false },
          ],
        })
      : normal(input, init),
  );
  // Act
  browse('/tasks/orch-alpha?panel=changes&worktree=s');
  const picker = await screen.findByRole('button', { name: 'Branches' });
  // Assert
  expect(picker.querySelector('[aria-label="branches"]')).toBeTruthy();
  expect(screen.getAllByTitle('/repo').some((el) => el.textContent === 'feat')).toBe(true);
});

it('groups independent Git history and PR failures in one tooltip without displacing Push', async () => {
  // Arrange
  installCheckout(
    {
      ...mixedChanges,
      files: [],
      git_state: { ...checkoutState, ahead: 7, behind: 0, history_error: 'history unavailable' },
    },
    undefined,
    async () =>
      Response.json({
        ...reviewStatus,
        provider: 'github',
        lookup_status: 'error',
        lookup_error: 'TLS handshake timeout',
      }),
  );
  browse('/tasks/orch-alpha?panel=changes');
  // Act
  // The pending header is replaced once the selected checkout is loaded.
  const refresh = await waitFor(() => {
    const button = screen.getByRole('button', { name: 'Refresh changes' });
    expect(button).toHaveAttribute('aria-description', 'Automatic update failed. Click to retry.');
    return button;
  });
  expect(screen.queryByText('history unavailable')).toBeNull();
  fireEvent.mouseEnter(refresh);
  // Assert
  const tip = await screen.findByRole('tooltip');
  expect(tip).toHaveTextContent('PR status');
  expect(tip).toHaveTextContent('TLS handshake timeout');
  expect(tip).toHaveTextContent('history unavailable');
  expect(screen.getByRole('button', { name: 'Push' })).toBeEnabled();
});

it('keeps the last checkout visible on a focus failure and reports an explicit refresh failure', async () => {
  // Arrange
  installCheckout(mixedChanges);
  const fetch = globalThis.fetch;
  browse('/tasks/orch-alpha?panel=changes');
  await screen.findAllByRole('button', { name: 'new.ts' });
  globalThis.fetch = async (input, init) =>
    String(input).includes('/changes')
      ? Response.json({ error: 'temporary checkout failure' }, { status: 502 })
      : fetch(input, init);
  // Act
  fireEvent(window, new Event('focus'));
  // Assert
  const refresh = screen.getByRole('button', { name: 'Refresh changes' });
  await waitFor(() =>
    expect(refresh).toHaveAttribute('aria-description', 'Automatic update failed. Click to retry.'),
  );
  expect(screen.getAllByRole('button', { name: 'new.ts' })[0]).toBeVisible();
  expect(screen.queryByText('temporary checkout failure')).toBeNull();
  fireEvent.click(screen.getByRole('button', { name: 'Refresh changes' }));
  await waitFor(() =>
    expect(refresh).toHaveAttribute('aria-description', 'Refresh failed. Click to retry.'),
  );
  fireEvent.focus(refresh);
  expect(await screen.findByRole('tooltip')).toHaveTextContent('temporary checkout failure');
});

// Staging and unstaging use only the selected Git layer, including both ends of a rename.
it('stages the working copy and unstages both paths of a rename', async () => {
  // Arrange
  const { requests } = installCheckout(mixedChanges);
  browse('/tasks/orch-alpha?panel=changes');
  const choices = await screen.findAllByRole('button', { name: 'new.ts' });
  const staged = within(choices[0]?.parentElement as HTMLElement);
  const unstaged = within(choices[1]?.parentElement as HTMLElement);
  // Act
  fireEvent.click(unstaged.getByRole('button', { name: 'Stage' }));
  // Assert
  await waitFor(() =>
    expect(requests).toContainEqual({
      endpoint: 'stage',
      body: { root: '/repo', paths: ['src/new.ts'] },
    }),
  );
  // Act
  await waitFor(() => expect(staged.getByRole('button', { name: 'Unstage' })).toBeEnabled());
  fireEvent.click(staged.getByRole('button', { name: 'Unstage' }));
  // Assert
  await waitFor(() =>
    expect(requests).toContainEqual({
      endpoint: 'unstage',
      body: { root: '/repo', paths: ['old/previous.ts', 'src/new.ts'] },
    }),
  );
});

// Destructive scope is captured at confirmation, not re-expanded when the checkout updates.
it('deletes only confirmed untracked leaves and discards only tracked changes', async () => {
  // Arrange
  const fixture = installCheckout(mixedChanges);
  browse('/tasks/orch-alpha?panel=changes');
  // Act
  fireEvent.click(await screen.findByRole('button', { name: 'Changes actions' }));
  fireEvent.click(await screen.findByRole('menuitem', { name: 'Delete untracked files (1)' }));
  const modalTitle = await screen.findByText('Delete untracked files?');
  const modal = within(modalTitle.closest('[role="dialog"]') as HTMLElement);
  // Assert
  await waitFor(() => expect(modal.getByText('src/ignored.txt')).toBeVisible());
  // Act: an external write arrives while confirmation is open.
  fixture.replace({
    ...mixedChanges,
    files: [
      ...mixedChanges.files,
      { path: 'src/later.txt', index: { status: '' }, worktree: { status: '?' }, preview: 'text' },
    ],
  });
  act(() => window.dispatchEvent(new Event('focus')));
  await waitFor(() => expect(screen.getByRole('button', { name: 'later.txt' })).toBeVisible());
  fireEvent.click(modal.getByRole('button', { name: 'Delete (1)' }));
  // Assert
  await waitFor(() =>
    expect(fixture.requests).toContainEqual({
      endpoint: 'delete-untracked',
      body: { root: '/repo', paths: ['src/ignored.txt'] },
    }),
  );
  // Act
  await waitFor(() => expect(screen.getByRole('button', { name: 'Discard all' })).toBeEnabled());
  fireEvent.click(screen.getByRole('button', { name: 'Discard all' }));
  const discardTitle = await screen.findByText('Discard unstaged changes?');
  const discard = within(discardTitle.closest('[role="dialog"]') as HTMLElement);
  fireEvent.click(discard.getByRole('button', { name: 'Discard (1)' }));
  // Assert
  await waitFor(() =>
    expect(fixture.requests).toContainEqual({
      endpoint: 'discard',
      body: { root: '/repo', paths: ['src/new.ts'] },
    }),
  );
});

// A live update cannot turn an already open discard into permission to delete.
it('freezes the operation of an open single-file confirmation', async () => {
  // Arrange an unstaged edit to a file that is also staged.
  const fixture = installCheckout(mixedChanges);
  browse('/tasks/orch-alpha?panel=changes');
  const [, unstaged] = await screen.findAllByRole('button', { name: 'new.ts' });
  const row = within(unstaged?.parentElement as HTMLElement);
  fireEvent.click(row.getByRole('button', { name: 'Discard' }));
  await waitFor(() => expect(screen.getByText('Discard unstaged changes?')).toBeVisible());

  // Act by observing the file become untracked while the confirmation remains open.
  fixture.replace({
    ...mixedChanges,
    files: mixedChanges.files.map((file) =>
      file.path === 'src/new.ts'
        ? { ...file, index: { status: '' }, worktree: { status: '?' } }
        : file,
    ),
  });
  act(() => window.dispatchEvent(new Event('focus')));
  await waitFor(() => expect(screen.getAllByRole('button', { name: 'new.ts' })).toHaveLength(1));

  // Assert the original authorization cannot execute against the new status.
  await waitFor(() => expect(screen.getByText('Discard unstaged changes?')).toBeVisible());
  expect(screen.queryByText('Delete untracked file?')).toBeNull();
  const confirm = screen
    .getAllByRole('button', { name: 'Discard' })
    .find((button) => button.textContent);
  expect(confirm).toBeDisabled();
  if (confirm) fireEvent.click(confirm);
  expect(fixture.requests).toEqual([]);
});

// A pending hosting lookup must not keep local operations busy.
it('releases Stage before hosted review refresh finishes and omits the implicit base', async () => {
  // Arrange a branch whose second hosted lookup stays pending.
  let calls = 0;
  let finish: ((value: Response) => void) | undefined;
  const fixture = installCheckout(mixedChanges, undefined, () =>
    ++calls === 1
      ? Promise.resolve(Response.json(reviewStatus))
      : new Promise((resolve) => {
          finish = resolve;
        }),
  );
  browse('/tasks/orch-alpha?panel=changes');
  const [, unstaged] = await screen.findAllByRole('button', { name: 'new.ts' });
  const stage = within(unstaged?.parentElement as HTMLElement).getByRole('button', {
    name: 'Stage',
  });
  await waitFor(() => expect(calls).toBe(1));

  // Act by staging and waiting for the hosted invalidation to start.
  fireEvent.click(stage);
  await waitFor(() => expect(calls).toBe(2));

  // Assert checkout commands are available again while the hosted response is pending.
  expect(fixture.reviews[0]?.searchParams.has('target')).toBe(false);
  await waitFor(() => expect(stage).toBeEnabled());
  finish?.(Response.json(reviewStatus));
});

// A fallback list from a different base must not open the same path under the old base.
it('rejects fallback membership for a pinned committed diff', async () => {
  // Arrange a file that also occurs against the fallback comparison base.
  const fixture = installCheckout({
    ...mixedChanges,
    committed: {
      base_ref: 'refs/heads/main',
      files: [{ path: 'report.txt', status: 'M', preview: 'text' }],
      commit_count: 1,
    },
  });
  // Act by reopening a diff for a deleted base (the Changes response uses main).
  browse(
    '/tasks/orch-alpha?panel=changes&root=%2Frepo&diff=report.txt&layer=committed&base=refs%2Fheads%2Fgone',
  );
  // Assert no misleading patch is requested.
  const drawer = within(await screen.findByLabelText('Diff'));
  expect(await drawer.findByRole('alert')).toBeVisible();
  expect(fixture.reads).toEqual([]);
});

// Display labels do not change navigation identity, and historical diffs expose status and stats.
it('shows a short committed base and the committed diff status', async () => {
  // Arrange a branch comparison against a canonical tracking ref.
  const base = 'refs/remotes/origin/main';
  const fixture = installCheckout({
    ...mixedChanges,
    git_state: { ...checkoutState, compare_refs: [base, 'origin/release'] },
    committed: {
      base_ref: base,
      files: [{ path: 'report.txt', status: 'A', added: 5, preview: 'text' }],
      commit_count: 1,
    },
  });
  browse('/tasks/orch-alpha?panel=changes');

  // Act by inspecting the branch and scope selectors, then opening the committed file.
  fireEvent.click(await screen.findByRole('button', { name: 'Branches' }));
  expect(await screen.findByRole('button', { name: 'feat', current: true })).toBeDisabled();
  fireEvent.click(screen.getByRole('button', { name: 'Review scope' }));
  expect(
    await screen.findByRole('button', { name: 'All changes', current: true }),
  ).toBeInTheDocument();
  expect(screen.getByRole('button', { name: 'Compare to origin/main ›' })).toHaveAttribute(
    'title',
    base,
  );
  fireEvent.click(screen.getByRole('button', { name: 'Compare to origin/main ›' }));
  expect(
    await screen.findByRole('button', { name: 'origin/main', current: true }),
  ).toBeInTheDocument();
  expect(
    screen.getByRole('button', { name: 'origin/release', current: false }),
  ).toBeInTheDocument();
  fireEvent.click(await screen.findByRole('button', { name: 'report.txt' }));

  // Assert the patch label and badge are human-readable, while the request retains the full ref.
  const drawer = within(await screen.findByLabelText('Diff'));
  expect(await drawer.findByRole('heading', { name: 'Committed (origin/main)' })).toHaveAttribute(
    'title',
    base,
  );
  expect(drawer.getByTitle('Committed · Added')).toHaveTextContent('A');
  expect(drawer.getByText('+5')).toBeVisible();
  expect(fixture.reads[0]?.searchParams.get('base')).toBe(base);
});

// A fresh index invalidates a generated message without losing the text.
it('requires acknowledging an old generated draft before commit', async () => {
  // Arrange
  const fixture = installCheckout(mixedChanges);
  browse('/tasks/orch-alpha?panel=changes');
  // Act
  fireEvent.click(await screen.findByRole('button', { name: 'Generate commit message' }));
  fireEvent.change(await screen.findByDisplayValue('Generated from index'), {
    target: { value: 'Edited generated text' },
  });
  fixture.replace({ ...mixedChanges, git_state: { ...checkoutState, index_hash: 'index-2' } });
  fireEvent.click(screen.getByRole('button', { name: 'Refresh changes' }));
  // Assert
  expect(await screen.findByRole('button', { name: 'Keep draft' })).toBeVisible();
  expect(screen.getByRole('button', { name: 'Commit' })).toBeDisabled();
  // Act
  fireEvent.click(screen.getByRole('button', { name: 'Keep draft' }));
  fixture.replace({ ...mixedChanges, git_state: { ...checkoutState, index_hash: 'index-3' } });
  fireEvent.click(screen.getByRole('button', { name: 'Refresh changes' }));
  // Assert the next staging change requires a new acknowledgement without losing the edit.
  expect(await screen.findByRole('button', { name: 'Keep draft' })).toBeVisible();
  expect(screen.getByDisplayValue('Edited generated text')).toBeVisible();
  // Act by acknowledging the current index and committing.
  fireEvent.click(screen.getByRole('button', { name: 'Keep draft' }));
  fireEvent.click(screen.getByRole('button', { name: 'Commit' }));
  // Assert
  await waitFor(() =>
    expect(fixture.requests).toContainEqual({
      endpoint: 'commit',
      body: {
        root: '/repo',
        expected_branch: 'feat',
        expected_index_hash: 'index-3',
        message: 'Edited generated text',
      },
    }),
  );
});

// First publication is confirmed before consuming the index; a remote rejection takes precedence over stale tracking data.
it('confirms Commit & Push and recommends Fetch when the remote rejects the push', async () => {
  // Arrange an unpublished branch with a staged rename.
  const state = {
    ...checkoutState,
    upstream: undefined,
    upstream_remote: undefined,
    upstream_branch: undefined,
  };
  const initial = { ...mixedChanges, git_state: state };
  let commitCount = 0;
  const fixture = installCheckout(initial, () => {
    commitCount += 1;
    fixture.replace({
      ...initial,
      files: initial.files.map((file) => ({ ...file, index: { status: '' } })),
    });
    if (commitCount > 1) return { committed: true, commit_oid: 'next', short_oid: 'next' };
    return {
      committed: true,
      commit_oid: 'new',
      short_oid: 'new',
      push_succeeded: false,
      push_error_kind: 'non_fast_forward',
      push_error: 'Remote advanced',
    };
  });
  browse('/tasks/orch-alpha?panel=changes');
  fireEvent.change(await screen.findByRole('textbox', { name: 'Commit message' }), {
    target: { value: 'Ship it' },
  });
  // Act by selecting the combined operation.
  fireEvent.click(screen.getByRole('button', { name: 'Other Git actions' }));
  fireEvent.click(await screen.findByRole('menuitem', { name: 'Commit & Push' }));
  // Assert that no mutation happens before confirmation.
  expect(await screen.findByText('feat → origin/feat')).toBeInTheDocument();
  expect(fixture.requests).toEqual([]);
  // Act by confirming the displayed publication destination.
  fireEvent.click(await screen.findByRole('button', { name: 'Commit & Push' }));
  // Assert the combined request and recovery based on the original failure, not on the cached delta.
  await waitFor(() =>
    expect(fixture.requests).toEqual([
      {
        endpoint: 'commit',
        body: {
          root: '/repo',
          expected_branch: 'feat',
          expected_index_hash: 'index-1',
          message: 'Ship it',
          push: true,
          remote: 'origin',
          destination_branch: 'feat',
          set_upstream: true,
        },
      },
    ]),
  );
  expect(await screen.findByText(/Committed locally \(new\).*Remote advanced/)).toBeVisible();
  const fetchButton = await screen.findByRole('button', { name: 'Fetch' });
  await waitFor(() => expect(fetchButton).toBeEnabled());

  // Act by staging and committing another local change without attempting a push.
  const row = within(screen.getByRole('button', { name: 'new.ts' }).parentElement as HTMLElement);
  fireEvent.click(row.getByRole('button', { name: 'Stage' }));
  fixture.replace(initial);
  fireEvent.change(await screen.findByRole('textbox', { name: 'Commit message' }), {
    target: { value: 'Local follow-up' },
  });
  const commitButton = screen.getByRole('button', { name: 'Commit' });
  await waitFor(() => expect(commitButton).toBeEnabled());
  fireEvent.click(commitButton);
  // Assert a standalone commit does not resolve the rejected push.
  await waitFor(() =>
    expect(fixture.requests.at(-1)).toEqual({
      endpoint: 'commit',
      body: {
        root: '/repo',
        expected_branch: 'feat',
        expected_index_hash: 'index-1',
        message: 'Local follow-up',
      },
    }),
  );
  await waitFor(() => expect(screen.getByRole('button', { name: 'Fetch' })).toBeEnabled());
  expect(screen.getByText(/Push failed: Remote advanced/)).toBeVisible();

  // Act by fetching and revealing actual divergence.
  fixture.replace({ ...initial, files: [], git_state: { ...checkoutState, ahead: 1, behind: 1 } });
  fireEvent.click(screen.getByRole('button', { name: 'Fetch' }));
  // Assert live divergence, not the earlier push failure, controls the recommendation.
  expect(await screen.findByText(/This branch and its upstream have diverged/)).toBeVisible();
  expect(screen.getByRole('button', { name: 'Fetch' })).toBeEnabled();

  // Act by refreshing after another client reconciles the outgoing side.
  fixture.replace({ ...initial, files: [], git_state: { ...checkoutState, ahead: 0, behind: 1 } });
  fireEvent.click(screen.getByRole('button', { name: 'Refresh changes' }));
  // Assert a behind-only checkout can pull rather than repeatedly fetching.
  expect(await screen.findByRole('button', { name: 'Pull' })).toBeEnabled();
  expect(screen.queryByText(/Push failed: Remote advanced/)).toBeNull();
});

// Staged and unstaged entries can have the same path but must show different patches.
it('switches between layers of the same path without showing the other patch', async () => {
  // Arrange
  installCheckout(mixedChanges);
  browse('/tasks/orch-alpha?panel=changes');
  const [staged, unstaged] = await screen.findAllByRole('button', { name: 'new.ts' });
  if (!staged || !unstaged) throw Error('Expected both entries for the partially staged file');
  // Act
  fireEvent.click(staged);
  const diff = within(await screen.findByLabelText('Diff'));
  // Assert
  expect(await diff.findByText('staged only patch')).toBeVisible();
  expect(diff.queryByText('working copy patch')).toBeNull();
  // Act
  fireEvent.click(unstaged);
  // Assert
  const next = within(await screen.findByLabelText('Diff'));
  expect(await next.findByText('working copy patch')).toBeVisible();
  expect(next.queryByText('staged only patch')).toBeNull();
});

// A direct historical URL must work with a clean index and page inside the chosen commit.
it('opens and pages historical diffs without local file membership', async () => {
  // Arrange
  const files = ['match-first.txt', 'other.txt', 'match-last.txt'].map((path) => ({
    path,
    status: 'M',
    preview: 'text' as const,
  }));
  const selected = {
    oid: 'old',
    short_oid: 'old',
    subject: 'History',
    author: 'Fixture',
    committed_at_ms: 0,
    files,
  };
  const fixture = installCheckout({
    ...mixedChanges,
    files: [],
    selected_commit: selected,
    recent_commits: [selected],
  });
  // Act
  browse('/tasks/orch-alpha?panel=changes&commit=old');
  // Act by selecting the commit, filtering its paths and opening the first match.
  fireEvent.click(await screen.findByRole('button', { name: 'Review scope' }));
  fireEvent.click(await screen.findByRole('button', { name: 'History' }));
  fireEvent.click(screen.getByRole('button', { name: 'Search files' }));
  fireEvent.change(screen.getByRole('textbox', { name: 'Search file paths' }), {
    target: { value: 'match' },
  });
  fireEvent.click(await screen.findByRole('button', { name: 'match-first.txt' }));
  // Assert
  const drawer = within(await screen.findByLabelText('Diff'));
  expect(await drawer.findByText('old History')).toBeVisible();
  // Act
  fireEvent.click(drawer.getByRole('button', { name: 'Next file' }));
  // Assert
  await waitFor(() =>
    expect(
      fixture.reads.map(({ searchParams }) => [
        searchParams.get('path'),
        searchParams.get('layer'),
        searchParams.get('commit'),
      ]),
    ).toEqual([
      ['match-first.txt', 'commit', 'old'],
      ['match-last.txt', 'commit', 'old'],
    ]),
  );
});

// The review shortcut keeps its action label separate from muted target context and opens the form.
it('renders the review shortcut as a standalone action link beside its target branch', async () => {
  // Arrange a checkout with local edits and a ready review target.
  installCheckout(mixedChanges);
  browse('/tasks/orch-alpha?panel=changes');

  // Act by activating the inline review shortcut.
  const shortcut = await screen.findByRole('button', { name: 'Create MR' });
  expect(screen.getByText('→ main')).toBeVisible();
  fireEvent.click(shortcut);

  // Assert the hosted review form opens for the selected pair.
  expect(await screen.findByLabelText('Hosted review')).toBeVisible();
});

// Pushing updates hosted review eligibility cleanly and Refresh changes rechecks external host changes.
it('rechecks hosted review after push and manual refresh without showing stale Up to date', async () => {
  // Arrange an ahead branch whose post-push review lookup is initially delayed.
  const aheadCheckout: Changes = {
    ...mixedChanges,
    files: [],
    git_state: { ...checkoutState, ahead: 1, behind: 0, upstream_oid: 'old-oid' },
  };
  const syncedCheckout: Changes = {
    ...mixedChanges,
    files: [],
    git_state: { ...checkoutState, ahead: 0, behind: 0, upstream_oid: checkoutState.head_oid },
  };
  let pushed = false;
  let releasePostPushReview!: () => void;
  const postPushReview = new Promise<void>((resolve) => {
    releasePostPushReview = resolve;
  });
  let existingReview: typeof reviewStatus.existing;
  const fixture = installCheckout(aheadCheckout, undefined, () => {
    if (!pushed) return Promise.resolve(Response.json({ ...reviewStatus, source_ahead: 1 }));
    if (existingReview)
      return Promise.resolve(
        Response.json({ ...reviewStatus, lookup_status: 'found', existing: existingReview }),
      );
    return postPushReview.then(() => Response.json(reviewStatus));
  });
  browse('/tasks/orch-alpha?panel=changes');

  // Act by pushing the outgoing commit and holding the post-push hosted lookup open.
  const push = await screen.findByRole('button', { name: 'Push' });
  pushed = true;
  fixture.replace(syncedCheckout);
  fireEvent.click(push);

  // Assert the panel indicates review checking rather than reporting a false disabled Up to date.
  await waitFor(() => expect(screen.queryByRole('button', { name: 'Up to date' })).toBeNull());
  expect(await screen.findByRole('button', { name: /Checking status/i })).toBeDisabled();

  // Act by opening the command menu while the lookup is still pending.
  const menu = screen.getByRole('button', { name: 'Other Git actions' });
  fireEvent.click(menu);

  // Assert Fetch is available before the recommendation changes.
  await waitFor(() => expect(screen.getByRole('menuitem', { name: 'Fetch' })).toBeVisible());

  // Act by resolving the post-push review lookup with the menu open.
  releasePostPushReview();

  // Assert the new recommendation preserves the open menu and its trigger.
  expect(await screen.findByRole('button', { name: 'Create MR' })).toBeEnabled();
  expect(screen.getByRole('button', { name: 'Other Git actions' })).toBe(menu);
  expect(screen.getByRole('menuitem', { name: 'Fetch' })).toBeVisible();
  fireEvent.click(menu);

  // Act by creating the review externally and clicking Refresh changes.
  existingReview = {
    number: 6,
    title: 'External MR',
    url: 'https://gitlab.example/team/repo/-/merge_requests/6',
    draft: false,
    state: 'open',
  };
  fireEvent.click(screen.getByRole('button', { name: 'Refresh changes' }));

  // Assert manual refresh rechecks hosted review status and upgrades the CTA to Open MR !6.
  expect(await screen.findByRole('link', { name: 'Open MR !6' })).toHaveAttribute(
    'href',
    existingReview.url,
  );
  expect(screen.getByRole('button', { name: 'Other Git actions' })).toBe(menu);
});

// A merged review replaces Create MR with a neutral link both before and after remote branch pruning.
it('shows a neutral merged link and deleted-remote tracking state instead of Create MR or Publish', async () => {
  // Arrange a clean synced branch whose MR is merged, then prune the remote tracking branch with a deferred recheck.
  const cleanBeforeFetch: Changes = {
    ...mixedChanges,
    files: [],
    git_state: { ...checkoutState, ahead: 0, behind: 0, upstream_oid: checkoutState.head_oid },
  };
  const cleanAfterFetch: Changes = {
    ...cleanBeforeFetch,
    git_state: {
      ...checkoutState,
      upstream_gone: true,
      upstream_oid: undefined,
      ahead: 0,
      behind: 0,
    },
  };
  const merged = {
    number: 708,
    title: 'Delegated approvers',
    url: 'https://gitlab.example/mtsdocs/api/-/merge_requests/708',
    draft: false,
    state: 'merged' as const,
  };
  let calls = 0;
  let releasePrunedLookup!: () => void;
  const prunedLookup = new Promise<void>((resolve) => {
    releasePrunedLookup = resolve;
  });
  const fixture = installCheckout(cleanBeforeFetch, undefined, () => {
    calls += 1;
    const response = Response.json({ ...reviewStatus, lookup_status: 'found', existing: merged });
    return calls === 1 ? Promise.resolve(response) : prunedLookup.then(() => response);
  });
  browse('/tasks/orch-alpha?panel=changes');

  // Assert the merged MR renders as a neutral non-primary link rather than Create MR.
  const link = await screen.findByRole('link', { name: /MR !708.*Merged/ });
  expect(link).toHaveAttribute('href', merged.url);
  expect(link).not.toHaveClass('ant-btn-primary');
  expect(screen.getByRole('button', { name: 'Other Git actions' })).not.toHaveClass(
    'ant-btn-primary',
  );
  expect(screen.queryByRole('button', { name: 'Create MR' })).toBeNull();

  // Act by pruning the remote tracking branch and holding the post-prune lookup open.
  fixture.replace(cleanAfterFetch);
  fireEvent.click(screen.getByRole('button', { name: 'Refresh changes' }));

  // Assert the tracking line reports deletion and holds Checking status while lookup is pending.
  expect(await screen.findByText('deleted on remote')).toBeVisible();
  expect(screen.queryByText('↑0 ↓0')).toBeNull();
  expect(await screen.findByRole('button', { name: /Checking status/i })).toBeDisabled();
  expect(screen.queryByRole('button', { name: 'Publish Branch' })).toBeNull();

  // Act by settling the post-prune lookup and opening the Git menu.
  releasePrunedLookup();
  const prunedLink = await screen.findByRole('link', { name: /MR !708.*Merged/ });
  expect(prunedLink).toHaveAttribute('href', merged.url);
  expect(screen.queryByRole('button', { name: 'Publish Branch' })).toBeNull();
  fireEvent.click(screen.getByRole('button', { name: 'Other Git actions' }));
  await waitFor(() => expect(screen.getByRole('menuitem', { name: 'Fetch' })).toBeVisible());
});

// Deleting an unmerged remote branch lets the operator republish safely, rejects stale confirmations, and surfaces lookup errors.
it('guards republication on gone upstreams across remote names, local upstreams, lookup errors, and stale confirmations', async () => {
  // Arrange a gone remote branch with a distinct remote branch name whose lookup initially fails.
  const goneRemoteCheckout: Changes = {
    ...mixedChanges,
    files: [],
    git_state: {
      ...checkoutState,
      upstream: 'origin/remote-feat',
      upstream_remote: 'origin',
      upstream_branch: 'remote-feat',
      upstream_oid: undefined,
      upstream_gone: true,
    },
  };
  let reviewResponse: typeof reviewStatus = {
    ...reviewStatus,
    source_published: false,
    lookup_status: 'error',
    lookup_error: 'glab timed out',
  };
  const fixture = installCheckout(goneRemoteCheckout, undefined, () =>
    Promise.resolve(Response.json(reviewResponse)),
  );
  browse('/tasks/orch-alpha?panel=changes');

  // Assert a background failure leaves republication blocked without exposing the diagnostic.
  expect(await screen.findByText('deleted on remote')).toBeVisible();
  const refresh = screen.getByRole('button', { name: 'Refresh changes' });
  await waitFor(() =>
    expect(refresh).toHaveAttribute('aria-description', 'Automatic update failed. Click to retry.'),
  );
  expect(fixture.reviews.length).toBeGreaterThan(1);
  expect(screen.queryByRole('button', { name: 'Refresh' })).toBeNull();
  expect(screen.queryByText(/glab timed out/)).toBeNull();

  // Act and assert that an explicit refresh reports the diagnostic.
  fireEvent.click(screen.getByRole('button', { name: 'Refresh changes' }));
  await waitFor(() =>
    expect(refresh).toHaveAttribute('aria-description', 'Refresh failed. Click to retry.'),
  );
  expect(screen.queryByText(/glab timed out/)).toBeNull();
  fireEvent.mouseEnter(refresh);
  const tip = await screen.findByRole('tooltip');
  expect(tip).toHaveTextContent('MR status');
  expect(tip).toHaveTextContent('glab timed out');
  fireEvent.mouseLeave(refresh);

  const openPublishConfirmation = async () => {
    fireEvent.click(await screen.findByRole('button', { name: 'Publish Branch' }));
    await waitFor(() =>
      expect(screen.getAllByRole('button', { name: 'Publish Branch' }).length).toBeGreaterThan(1),
    );
  };

  // Act by resolving the lookup via Refresh, opening confirmation, and discovering a merge before confirming.
  reviewResponse = { ...reviewStatus, source_published: false, lookup_status: 'not_found' };
  fireEvent.click(refresh);
  await openPublishConfirmation();
  expect(refresh).not.toHaveAttribute('aria-description');
  reviewResponse = {
    ...reviewStatus,
    source_published: false,
    lookup_status: 'found',
    existing: {
      number: 708,
      title: 'Merged MR',
      url: 'https://gitlab.example/mtsdocs/api/-/merge_requests/708',
      draft: false,
      state: 'merged',
    },
  };
  act(() => window.dispatchEvent(new Event('focus')));
  await screen.findByRole('link', { name: /MR !708.*Merged/ });
  fireEvent.click(screen.getByRole('button', { name: 'Publish Branch' }));

  // Assert the stale confirmation refuses to publish after the branch was discovered to be merged.
  expect(
    await screen.findByText('The checkout changed. Choose the Git action again.'),
  ).toBeVisible();
  expect(fixture.requests).toEqual([]);

  // Act by switching to an unmerged gone remote branch and confirming republication.
  reviewResponse = { ...reviewStatus, source_published: false, lookup_status: 'not_found' };
  act(() => window.dispatchEvent(new Event('focus')));
  await openPublishConfirmation();
  fireEvent.click(screen.getAllByRole('button', { name: 'Publish Branch' }).at(-1) as HTMLElement);

  // Assert the original configured remote and remote branch stay paired.
  await waitFor(() =>
    expect(fixture.requests).toContainEqual({
      endpoint: 'push',
      body: {
        root: '/repo',
        remote: 'origin',
        destination_branch: 'remote-feat',
        set_upstream: true,
      },
    }),
  );

  // Arrange a local tracking branch (upstream_remote = '.') whose tracked local main was deleted.
  fixture.replace({
    ...goneRemoteCheckout,
    git_state: {
      ...checkoutState,
      branch: 'feat',
      upstream: 'main',
      upstream_remote: '.',
      upstream_branch: 'main',
      upstream_oid: undefined,
      upstream_gone: true,
    },
  });
  fireEvent.click(screen.getByRole('button', { name: 'Refresh changes' }));

  // Assert local tracking deletion is labeled locally and publishes the current branch, never origin/main.
  expect(await screen.findByText('upstream deleted')).toBeVisible();
  await openPublishConfirmation();
  fireEvent.click(screen.getAllByRole('button', { name: 'Publish Branch' }).at(-1) as HTMLElement);
  await waitFor(() =>
    expect(fixture.requests).toContainEqual({
      endpoint: 'push',
      body: {
        root: '/repo',
        remote: 'origin',
        destination_branch: 'feat',
        set_upstream: true,
      },
    }),
  );
});

// A slow provider keeps the common refresh locked even after local Git has returned.
it('waits for the remote lookup before allowing another refresh', async () => {
  // Arrange a cached negative lookup and a slow focus update.
  const syncedCheckout: Changes = {
    ...mixedChanges,
    files: [],
    git_state: { ...checkoutState, ahead: 0, behind: 0, upstream_oid: checkoutState.head_oid },
  };
  let callCount = 0;
  let releaseFocusLookup!: () => void;
  const focusLookup = new Promise<void>((resolve) => {
    releaseFocusLookup = resolve;
  });
  const created = {
    number: 7,
    title: 'Fresh MR',
    url: 'https://gitlab.example/team/repo/-/merge_requests/7',
    draft: false,
    state: 'open' as const,
  };
  installCheckout(syncedCheckout, undefined, () => {
    callCount += 1;
    if (callCount === 1)
      return Promise.resolve(Response.json({ ...reviewStatus, commit_count: 0 }));
    if (callCount === 2)
      return focusLookup.then(() => Response.json({ ...reviewStatus, commit_count: 0 }));
    return Promise.resolve(
      Response.json({ ...reviewStatus, lookup_status: 'found', existing: created }),
    );
  });
  browse('/tasks/orch-alpha?panel=changes');

  // Assert the initial cached negative result settles as Up to date.
  expect(await screen.findByRole('button', { name: 'Up to date' })).toBeDisabled();

  // Act by triggering a window focus refetch that stays in flight.
  fireEvent(window, new Event('focus'));

  // Assert Checking status replaces disabled Up to date during the cached refetch.
  expect(await screen.findByRole('button', { name: /Checking status/i })).toBeDisabled();

  // Act: a click while the remote is still busy must not issue another request.
  const refresh = screen.getByRole('button', { name: 'Refresh changes' });
  expect(refresh).toHaveAttribute('aria-busy', 'true');
  fireEvent.click(refresh);
  fireEvent.mouseEnter(refresh);
  expect(await screen.findByRole('tooltip')).toHaveTextContent('Refreshing…');
  expect(callCount).toBe(2);
  releaseFocusLookup();

  // Assert a new explicit check can run after both reads settle.
  await waitFor(() => expect(refresh).toHaveAttribute('aria-busy', 'false'));
  fireEvent.click(refresh);
  await waitFor(() =>
    expect(screen.getByRole('link', { name: 'Open MR !7' })).toHaveAttribute('href', created.url),
  );
});

// Plain directories without Git are a normal state, not an alert with technical error details.
it('shows non-Git directories as a neutral state without alert chrome or duplicate refresh', async () => {
  // Arrange a task checkout response reporting not_repository for a plain folder.
  globalThis.fetch = vi.fn(async (input) => {
    const url = new URL(String(input), location.origin);
    if (url.pathname.endsWith('/outcomes'))
      return Response.json({ outcomes_cut: 'boot:1', outcomes: [] });
    if (url.pathname.endsWith('/orch-alpha')) return Response.json({ ...detail, task });
    if (url.pathname.endsWith('/changes'))
      return Response.json(
        {
          code: 'not_repository',
          error: 'git rev-parse: not a Git repository exit status 128',
          root_path: '/work/plain',
        },
        { status: 422 },
      );
    return Response.json(page);
  });

  // Act by opening the Changes panel for the non-Git task.
  browse('/tasks/orch-alpha?panel=changes');

  // Assert neutral messaging without role=alert, technical details, or a second Refresh button.
  expect(await screen.findByText('Not a Git repository')).toBeVisible();
  expect(screen.queryByRole('alert')).toBeNull();
  expect(screen.queryByText('Technical details')).toBeNull();
  expect(screen.queryByRole('button', { name: 'Refresh' })).toBeNull();
  expect(screen.getByRole('button', { name: 'Refresh changes' })).toBeVisible();
});

// Cold failures use the same header control without adding a separate recovery row.
it('reports a missing Git executable on the refresh control and locks it while retrying', async () => {
  // Arrange a repeatable review error whose second read pauses in flight.
  let calls = 0;
  let releaseRetry!: () => void;
  const retryHold = new Promise<void>((resolve) => {
    releaseRetry = resolve;
  });
  globalThis.fetch = vi.fn(async (input) => {
    const url = new URL(String(input), location.origin);
    if (url.pathname.endsWith('/outcomes'))
      return Response.json({ outcomes_cut: 'boot:1', outcomes: [] });
    if (url.pathname.endsWith('/orch-alpha')) return Response.json({ ...detail, task });
    if (url.pathname.endsWith('/changes')) {
      calls += 1;
      if (calls === 2) await retryHold;
      return Response.json(
        {
          code: 'git_unavailable',
          error: 'exec: "git": executable file not found in $PATH',
          root_path: '/work/repo',
        },
        { status: 503 },
      );
    }
    return Response.json(page);
  });
  browse('/tasks/orch-alpha?panel=changes');
  const refresh = await screen.findByRole('button', { name: 'Refresh changes' });
  await waitFor(() =>
    expect(refresh).toHaveAttribute('aria-description', 'Automatic update failed. Click to retry.'),
  );
  // Act
  fireEvent.click(refresh);
  await waitFor(() => expect(calls).toBe(2));
  fireEvent.click(refresh);
  // Assert
  expect(refresh).toHaveAttribute('aria-disabled', 'true');
  await act(async () => releaseRetry());
  await waitFor(() =>
    expect(refresh).toHaveAttribute('aria-description', 'Refresh failed. Click to retry.'),
  );
  expect(calls).toBe(2);
  fireEvent.focus(refresh);
  expect(await screen.findByRole('tooltip')).toHaveTextContent('executable file not found');
});

// Changes group and directory disclosures keep interactive controls outside summary and restore summary focus on Escape.
it('keeps Changes disclosure summaries free of interactive controls and restores folder focus on Escape', async () => {
  // Arrange a Changes tree with top-level groups and a nested directory containing file rows.
  installCheckout(mixedChanges);
  browse('/tasks/orch-alpha?panel=changes');
  const [folderLabel] = await screen.findAllByText('src');
  const folderSummary = folderLabel?.closest('summary') as HTMLElement;

  // Assert no disclosure summary in Changes nests interactive controls.
  const summaries = Array.from(document.querySelectorAll('.sf-git-disclosure > details > summary'));
  expect(summaries.length).toBeGreaterThanOrEqual(2);
  for (const summary of summaries) {
    expect(
      summary.querySelector('button, a[href], input, select, textarea, [tabindex]'),
    ).toBeNull();
  }

  // Act by opening the folder context menu from its summary and dismissing it with Escape.
  expect(fireEvent.contextMenu(folderSummary, { button: 2 })).toBe(false);
  const menu = await screen.findByRole('menu');
  fireEvent.keyDown(menu, { key: 'Escape', keyCode: 27 });

  // Assert the menu closes and keyboard focus returns to the folder summary, not a child file button.
  await waitFor(() => expect(screen.queryByRole('menu')).toBeNull());
  expect(folderSummary).toHaveFocus();
});

// Conflicted checkouts list unmerged paths in a dedicated Conflicts group with a single-line header notice and no commit composer.
it('renders conflicts in a dedicated tree group without duplicating them in the header or other layers', async () => {
  // Arrange a checkout containing conflicted files alongside one genuinely staged file.
  const conflictedCheckout: Changes = {
    root: '/work/repo',
    branch: 'master',
    unborn: false,
    restricted: false,

    git_state: {
      ...checkoutState,
      branch: 'master',
      has_conflicts: true,
      conflict_files: ['internal/driver/acp.go', 'internal/driver/pi.go'],
    },
    files: [
      {
        path: 'internal/driver/acp.go',
        preview: 'conflict',
        index: { status: 'U' },
        worktree: { status: 'U' },
      },
      {
        path: 'internal/driver/pi.go',
        preview: 'conflict',
        index: { status: 'U' },
        worktree: { status: 'D' },
      },
      {
        path: 'cmd/main.go',
        preview: 'text',
        index: { status: 'M', lines: { added: 4, removed: 1 } },
        worktree: { status: '' },
      },
    ],
  };
  const { reads } = installCheckout(conflictedCheckout);

  // Act by opening the Changes panel and clicking a conflicted file.
  browse('/tasks/orch-alpha?panel=changes');
  const inspector = within(screen.getByRole('complementary', { name: 'Inspector' }));
  const notice = await inspector.findByRole('status');

  // Assert the header notice stays a single line without a bullet list and hides Commit message while blocked.
  expect(notice).toHaveTextContent(/^Resolve conflicts before continuing\.$/);
  expect(notice.querySelector('ul')).toBeNull();
  expect(screen.queryByRole('textbox', { name: 'Commit message' })).toBeNull();

  // Assert Conflicts leads the tree with red ! markers, no duplicate conflict word, no Stage/Unstage buttons, and accurate Staged count.
  const conflictsGroup = document.querySelector('.sf-git-group[data-group="conflicts"]');
  expect(conflictsGroup).not.toBeNull();
  const scopedConflicts = within(conflictsGroup as HTMLElement);
  expect(scopedConflicts.getByText('Conflicts')).toBeVisible();
  expect(scopedConflicts.getByText('2')).toBeVisible();
  expect(scopedConflicts.getByTitle('Unmerged conflict (UU)')).toHaveTextContent('!');
  expect(scopedConflicts.getByTitle('Unmerged conflict (UD)')).toHaveTextContent('!');
  expect(scopedConflicts.queryByText('conflict')).toBeNull();
  expect(scopedConflicts.queryByRole('button', { name: /stage|unstage|discard/i })).toBeNull();
  expect(inspector.getAllByRole('button', { name: /acp\.go/ })).toHaveLength(1);
  const stagedGroup = document.querySelector('.sf-git-group[data-group="staged"]');
  expect(stagedGroup).not.toBeNull();
  expect(within(stagedGroup as HTMLElement).getByText('1')).toBeVisible();

  // Act by clicking the conflicted file row.
  fireEvent.click(scopedConflicts.getByRole('button', { name: /acp\.go/ }));

  // Assert Diff opens using the unstaged layer so the backend returns a single conflict section.
  await waitFor(() =>
    expect(reads.some((url) => url.searchParams.get('path') === 'internal/driver/acp.go')).toBe(
      true,
    ),
  );
  const conflictRead = reads.find(
    (url) => url.searchParams.get('path') === 'internal/driver/acp.go',
  );
  expect(conflictRead?.searchParams.get('layer')).toBe('unstaged');
});

// Protected-only conflicts omit an empty Conflicts group while retaining the header notice.
it('keeps the single-line conflict notice when host policy hides every conflicted file', async () => {
  // Arrange a conflicted checkout whose visible file list has no unmerged entries.
  installCheckout({
    root: '/work/repo',
    branch: 'master',
    unborn: false,
    restricted: true,

    git_state: {
      ...checkoutState,
      branch: 'master',
      has_conflicts: true,
      conflict_files: [],
    },
    files: [],
  });

  // Act by opening Changes.
  browse('/tasks/orch-alpha?panel=changes');
  const inspector = within(screen.getByRole('complementary', { name: 'Inspector' }));
  const notice = await inspector.findByRole('status');

  // Assert the notice explains why commits are blocked without rendering an empty Conflicts group.
  expect(notice).toHaveTextContent(/^Resolve conflicts before continuing\.$/);
  expect(document.querySelector('.sf-git-group[data-group="conflicts"]')).toBeNull();
});

// Multi-line Git command failures stay compact in the Changes header and disclose verbatim output on demand.
it('keeps multi-line checkout conflicts compact with a Details popover and dismiss control', async () => {
  // Arrange a checkout whose branch switch fails with a multi-line Git overwrite list.
  const checkoutError = [
    'switching branches would overwrite local changes',
    'git switch: exit status 1: error: Your local changes to the following files would be overwritten by checkout:',
    '\tweb/src/components/changes/ChangesPanel.tsx',
    '\tweb/src/components/changes/changes.css',
  ].join('\n');
  installCheckout(mixedChanges, undefined, undefined, (endpoint) =>
    endpoint === 'checkout'
      ? Response.json({ code: 'checkout_conflict', error: checkoutError }, { status: 409 })
      : undefined,
  );

  // Act by switching to another local branch from the branch picker.
  browse('/tasks/orch-alpha?panel=changes');
  fireEvent.click(await screen.findByRole('button', { name: 'Branches' }));
  fireEvent.click(await screen.findByRole('button', { name: 'fix' }));

  // Assert the compact header alert shows the summary without dumping the file list inline.
  const inspector = within(screen.getByRole('complementary', { name: 'Inspector' }));
  const alert = await inspector.findByRole('alert');
  expect(alert).toHaveTextContent('switching branches would overwrite local changes');
  expect(alert).not.toHaveTextContent('ChangesPanel.tsx');

  // Act by opening Details from the compact banner.
  fireEvent.click(within(alert).getByRole('button', { name: 'Details' }));

  // Assert the popover displays the action-scoped title and verbatim CLI diagnostic.
  const dialog = await screen.findByRole('dialog', { name: 'Switch branch failed' });
  expect(dialog).toHaveTextContent('ChangesPanel.tsx');
  expect(dialog).toHaveTextContent('changes.css');

  // Act by dismissing the error banner.
  fireEvent.click(within(alert).getByRole('button', { name: 'Dismiss error' }));

  // Assert the alert and its details popover are cleared.
  await waitFor(() => expect(inspector.queryByRole('alert')).toBeNull());
  expect(screen.queryByRole('dialog', { name: 'Switch branch failed' })).toBeNull();
});

// Dismissing a partial Commit & Push alert hides the banner without losing the Fetch recovery recommendation.
it('discloses multi-line partial push errors and preserves Fetch recovery after dismiss', async () => {
  // Arrange a staged checkout whose Commit & Push commits locally and fails push with multi-line stderr.
  const pushStderr = [
    'To github.com:n-r-w/subfleet-go.git',
    ' ! [rejected] feat -> feat (fetch first)',
    'error: failed to push some refs',
  ].join('\n');
  const initial: Changes = {
    ...mixedChanges,
    git_state: {
      ...checkoutState,
      upstream: 'origin/feat',
      upstream_remote: 'origin',
      upstream_branch: 'feat',
      ahead: 0,
      behind: 0,
    },
  };
  const fixture = installCheckout(initial, () => {
    fixture.replace({
      ...initial,
      files: [],
      git_state: { ...checkoutState, ahead: 1, behind: 0 },
    });
    return {
      committed: true,
      commit_oid: 'abc1234full',
      short_oid: 'abc1234',
      push_succeeded: false,
      push_error_kind: 'non_fast_forward',
      push_error: pushStderr,
    };
  });

  // Act by running Commit & Push.
  browse('/tasks/orch-alpha?panel=changes');
  fireEvent.change(await screen.findByRole('textbox', { name: 'Commit message' }), {
    target: { value: 'Ship changes' },
  });
  fireEvent.click(screen.getByRole('button', { name: 'Other Git actions' }));
  fireEvent.click(await screen.findByRole('menuitem', { name: 'Commit & Push' }));

  // Assert the compact summary stays concise and opens the raw push output on Details.
  const inspector = within(screen.getByRole('complementary', { name: 'Inspector' }));
  const alert = await inspector.findByRole('alert');
  expect(alert).toHaveTextContent('Committed locally (abc1234). Push failed.');
  expect(alert).not.toHaveTextContent('fetch first');
  fireEvent.click(within(alert).getByRole('button', { name: 'Details' }));
  const dialog = await screen.findByRole('dialog', { name: 'Push failed after local commit' });
  expect(dialog).toHaveTextContent('! [rejected] feat -> feat (fetch first)');

  // Act by dismissing the banner.
  fireEvent.click(within(alert).getByRole('button', { name: 'Dismiss error' }));

  // Assert the banner closes while Fetch remains the recommended recovery command.
  await waitFor(() => expect(inspector.queryByRole('alert')).toBeNull());
  expect(screen.getByRole('button', { name: 'Fetch' })).toBeEnabled();
});

// Draft generation errors and initial repository diagnostics use the same compact dismissible banner.
it('keeps draft generation and initial Git diagnostics compact and dismissible', async () => {
  // Arrange a checkout with a multi-line initial Git error and a failing commit-draft backend.
  const initialError = 'initial git probe failed\ngit status: exit status 128: bad index';
  const draftError = 'writing backend failed\ncodex: exit status 1: rate limited';
  installCheckout(
    { ...mixedChanges, initial_git_error: initialError },
    undefined,
    undefined,
    (endpoint) =>
      endpoint === 'draft-commit'
        ? Response.json({ code: 'command_failed', error: draftError }, { status: 502 })
        : undefined,
  );

  // Act by opening Changes and triggering commit draft generation.
  browse('/tasks/orch-alpha?panel=changes');
  const inspector = within(screen.getByRole('complementary', { name: 'Inspector' }));
  const initialAlert = await inspector.findByRole('alert');
  expect(initialAlert).toHaveTextContent('initial git probe failed');
  expect(initialAlert).not.toHaveTextContent('bad index');
  fireEvent.click(within(initialAlert).getByRole('button', { name: 'Dismiss error' }));
  await waitFor(() => expect(inspector.queryByRole('alert')).toBeNull());

  fireEvent.click(screen.getByRole('button', { name: 'Generate commit message' }));

  // Assert the draft error stays compact, reveals details on demand, and dismisses cleanly.
  const draftAlert = await inspector.findByRole('alert');
  expect(draftAlert).toHaveTextContent('writing backend failed');
  expect(draftAlert).not.toHaveTextContent('rate limited');
  fireEvent.click(within(draftAlert).getByRole('button', { name: 'Details' }));
  expect(await screen.findByRole('dialog', { name: 'Commit draft failed' })).toHaveTextContent(
    'rate limited',
  );
  fireEvent.click(within(draftAlert).getByRole('button', { name: 'Dismiss error' }));
  await waitFor(() => expect(inspector.queryByRole('alert')).toBeNull());
});
