import { act, fireEvent, screen, waitFor, within } from '@testing-library/react';
import { beforeEach, expect, it, vi } from 'vitest';
import type { Changes } from '../../api/types';
import { registerMonitorShellHooks } from '../../test/monitorShell';
import { browse, detail, page, task } from '../../test/shell';
import { checkoutState, mixedChanges, reviewStatus } from './fixtures.testdata';

registerMonitorShellHooks();

/** Provides a running shell with changing checkout snapshots and records explicit writes. */
function installCheckout(initial: Changes, onCommit?: () => unknown) {
  let checkout = initial;
  const requests: { endpoint: string; body: Record<string, unknown> }[] = [];
  const reads: URL[] = [];
  globalThis.fetch = vi.fn(async (input, init) => {
    const url = new URL(String(input), location.origin);
    if (url.pathname.endsWith('/outcomes')) return Response.json({ outcomes: [] });
    if (url.pathname.endsWith('/orch-alpha')) return Response.json({ ...detail, task });
    if (url.pathname.endsWith('/changes')) return Response.json(checkout);
    if (url.pathname.endsWith('/diff')) {
      reads.push(url);
      return Response.json({
        file: {
          path: url.searchParams.get('path'),
          preview: 'text',
          index: { status: '' },
          worktree: { status: '' },
        },
        index: 'staged only patch',
        worktree: 'working copy patch',
        committed: url.searchParams.has('commit') ? 'example patch' : undefined,
      });
    }
    if (url.pathname.includes('/git/') && init?.method === 'POST') {
      requests.push({
        endpoint: url.pathname.split('/').at(-1) ?? '',
        body: JSON.parse(String(init.body)),
      });
      if (url.pathname.endsWith('/draft-commit'))
        return Response.json({ message: 'Generated from index', index_hash: 'index-1' });
      if (url.pathname.endsWith('/commit'))
        return Response.json(
          onCommit?.() ?? { committed: true, commit_oid: 'new', short_oid: 'new' },
        );
      return Response.json({});
    }
    if (url.pathname.endsWith('/git/review')) return Response.json(reviewStatus);
    return Response.json(page);
  });
  return {
    requests,
    reads,
    replace: (value: Changes) => {
      checkout = value;
    },
  };
}

beforeEach(() => localStorage.clear());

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

// A fresh index invalidates a generated message without losing the text.
it('requires acknowledging an old generated draft before commit', async () => {
  // Arrange
  const fixture = installCheckout(mixedChanges);
  browse('/tasks/orch-alpha?panel=changes');
  // Act
  fireEvent.click(await screen.findByRole('button', { name: 'Generate commit message' }));
  await screen.findByDisplayValue('Generated from index');
  fixture.replace({ ...mixedChanges, git_state: { ...checkoutState, index_hash: 'index-2' } });
  fireEvent.click(screen.getByRole('button', { name: 'Refresh changes' }));
  // Assert
  expect(await screen.findByRole('button', { name: 'Keep draft' })).toBeVisible();
  expect(screen.getByRole('button', { name: 'Commit' })).toBeDisabled();
  // Act
  fireEvent.click(screen.getByRole('button', { name: 'Keep draft' }));
  fireEvent.click(screen.getByRole('button', { name: 'Commit' }));
  // Assert
  await waitFor(() =>
    expect(fixture.requests).toContainEqual({
      endpoint: 'commit',
      body: {
        root: '/repo',
        expected_branch: 'feat',
        expected_index_hash: 'index-2',
        message: 'Generated from index',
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
  const fixture = installCheckout(initial, () => {
    fixture.replace({
      ...initial,
      files: initial.files.map((file) => ({ ...file, index: { status: '' } })),
    });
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
  expect(await screen.findByRole('button', { name: 'Fetch' })).toBeEnabled();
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
  const files = ['first.txt', 'second.txt'].map((path) => ({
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
  browse('/tasks/orch-alpha?panel=changes&root=%2Frepo&diff=first.txt&layer=commit&commit=old');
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
      ['first.txt', 'commit', 'old'],
      ['second.txt', 'commit', 'old'],
    ]),
  );
});
