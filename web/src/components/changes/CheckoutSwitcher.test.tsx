import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { ConfigProvider } from 'antd';
import type { ReactElement } from 'react';
import { describe, expect, it, vi } from 'vitest';
import { ApiError } from '../../api/client';
import type { Changes, WorkspaceTarget } from '../../api/types';
import type { Review } from '../../state/useReview';
import ChangesPanel from './ChangesPanel';
import { CheckoutIdentity } from './CheckoutIdentity';
import type { ReviewWorkspace } from './CheckoutSwitcher';
import { checkoutState } from './fixtures.testdata';
import type { CheckoutProps } from './useCheckout';

/** Renders a component with AntD motion disabled for deterministic popover visibility in jsdom. */
function renderWithoutMotion(ui: ReactElement) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const wrap = (node: ReactElement) => (
    <QueryClientProvider client={client}>
      <ConfigProvider theme={{ token: { motion: false } }}>{node}</ConfigProvider>
    </QueryClientProvider>
  );
  const result = render(wrap(ui));
  return {
    ...result,
    rerender: (next: ReactElement) => result.rerender(wrap(next)),
  };
}

/** Opens the checkout switcher popover and waits for AntD's portal visibility to settle. */
async function openSwitcher(trigger: HTMLElement) {
  fireEvent.click(trigger);
  const dialog = await screen.findByRole('dialog', { name: 'Switch checkout' });
  await waitFor(() => expect(dialog).toBeVisible());
  return dialog;
}

/** Builds a minimal checkout hook result for component tests. */
function makeCheckout({
  data,
  error,
}: {
  /** Loaded checkout data, when available. */
  data?: Changes;
  /** Read failure, when simulating an error fallback. */
  error?: Error;
}): CheckoutProps['checkout'] {
  return {
    data,
    error: error ?? null,
    isError: Boolean(error),
    isFetching: false,
    isPending: !data && !error,
    isPlaceholderData: false,
    recoverable: false,
    removed: false,
    manual: false,
    automatic: false,
    refresh: vi.fn(),
    refetch: vi.fn(),
  } as unknown as CheckoutProps['checkout'];
}

/** Builds a ChangesPanel element with shared inert review and Git collaborators. */
function makePanel({
  target,
  data,
  linkedRoot = false,
  homePath,
  select = vi.fn(),
}: {
  /** Active task or project checkout target. */
  target: WorkspaceTarget;
  /** Loaded checkout data for the panel. */
  data: Changes;
  /** Whether the root checkout is itself a linked worktree. */
  linkedRoot?: boolean;
  /** Operator home directory used to abbreviate displayed paths. */
  homePath?: string;
  /** Handler called when switching checkouts. */
  select?: (session?: string) => void;
}) {
  const review = {
    panel: 'changes',
    diffSelection: undefined,
    diffBase: undefined,
    diffCommit: undefined,
    path: null,
    closeDiff: vi.fn(),
  } as unknown as Review;
  return (
    <ChangesPanel
      target={target}
      linkedRoot={linkedRoot}
      homePath={homePath}
      checkout={makeCheckout({ data })}
      review={review}
      scope={{}}
      setScope={vi.fn()}
      work={new Map()}
      updateWork={vi.fn()}
      open={vi.fn()}
      select={select}
      openReview={vi.fn()}
    />
  );
}

/** Creates a Changes snapshot with the given root identity and subagent workspaces. */
function makeChanges(workspaces: ReviewWorkspace[], overrides: Partial<Changes> = {}): Changes {
  return {
    root: '/home/dev/repo',
    branch: 'master',
    root_branch: 'master',
    root_path: '/home/dev/repo',
    unborn: false,
    restricted: false,
    files: [],
    workspaces: [
      { physical_cwd: '/home/dev/repo', root: '/home/dev/repo', shared: false },
      ...workspaces,
    ],
    ...overrides,
  };
}

/** Builds a linked active subagent checkout entry. */
function activeWorkspace(
  sessionId: string,
  branch: string,
  path: string,
  extra: Partial<ReviewWorkspace> = {},
): ReviewWorkspace {
  return {
    session_id: sessionId,
    branch,
    root: path,
    physical_cwd: path,
    session_count: 1,
    shared: false,
    ...extra,
  };
}

/** Builds a removed subagent checkout entry matching daemon missing_directory responses. */
function removedWorkspace(sessionId: string, path: string, sessionCount = 1): ReviewWorkspace {
  return {
    session_id: sessionId,
    physical_cwd: path,
    session_count: sessionCount,
    shared: sessionCount > 1,
    problem: { code: 'missing_directory', error: 'Directory missing' },
  };
}

describe('CheckoutIdentity header switcher and popover', () => {
  // Keeps the Changes header unchanged when no active subagent worktrees exist or in Project View.
  it('omits the header switcher when no active subagent worktrees exist or in Project View', () => {
    // Arrange a chat checkout with no subagent worktrees and a project target.
    const select = vi.fn();
    const { rerender } = renderWithoutMotion(
      <CheckoutIdentity
        target={{ kind: 'task', taskId: 't1' }}
        homePath="/home/dev"
        checkout={makeCheckout({ data: makeChanges([]) })}
        select={select}
      />,
    );

    // Assert the quiet default header omits the switcher and bottom disclosures.
    expect(screen.queryByRole('button', { name: /Subagent checkouts/ })).toBeNull();
    expect(screen.queryByText('Removed subagent checkouts')).toBeNull();

    // Act by rendering a Project View checkout with empty workspaces.
    rerender(
      <CheckoutIdentity
        target={{ kind: 'project', projectKey: 'proj-1' }}
        homePath="/home/dev"
        checkout={makeCheckout({ data: makeChanges([], { workspaces: [] }) })}
        select={select}
      />,
    );

    // Assert Project View remains unchanged without a subagent switcher.
    expect(screen.queryByRole('button', { name: /Subagent checkouts/ })).toBeNull();
  });

  // Keeps historical deleted worktrees quiet below the tree when zero active subagent worktrees remain.
  it('omits the header trigger and keeps a quiet collapsed bottom disclosure when only removed worktrees remain', () => {
    // Arrange two removed worktrees on root, then a cold route to a single removed worktree.
    const data = makeChanges([
      removedWorkspace('rem-1', '/home/dev/wt-old-a', 3),
      removedWorkspace('rem-2', '/tmp/wt-old-b'),
    ]);
    const { rerender } = renderWithoutMotion(
      <CheckoutIdentity
        target={{ kind: 'task', taskId: 't1' }}
        homePath="/home/dev"
        checkout={makeCheckout({ data })}
        select={vi.fn()}
      />,
    );

    // Assert no header trigger competes for attention and the bottom disclosure starts collapsed.
    expect(screen.queryByRole('button', { name: /Subagent checkouts/ })).toBeNull();
    const summary = screen.getByText('Removed subagent checkouts');
    expect(summary).toBeVisible();
    expect(within(summary.closest('summary') as HTMLElement).getByText('2')).toBeVisible();
    expect(screen.getByText('~/wt-old-a')).not.toBeVisible();

    // Act by expanding the bottom disclosure.
    fireEvent.click(summary);

    // Assert removed entries reveal with abbreviated path, absolute path, and session count.
    expect(screen.getByText('~/wt-old-a')).toBeVisible();
    expect(screen.getByText('×3')).toBeVisible();
    expect(screen.getByText('/tmp/wt-old-b')).toBeVisible();

    // Act by opening a cold route directly to a sole removed subagent worktree.
    const missingError = new ApiError(422, 'Directory missing', undefined, undefined, {
      code: 'missing_directory',
      error: 'Directory missing',
      root_branch: 'master',
      root_path: '/home/dev/repo',
      workspaces: [
        { physical_cwd: '/home/dev/repo', root: '/home/dev/repo', shared: false },
        removedWorkspace('rem-only', '/tmp/wt-gone-only'),
      ],
    });
    rerender(
      <CheckoutIdentity
        target={{ kind: 'task', taskId: 't1', sessionId: 'rem-only' }}
        homePath="/home/dev"
        checkout={makeCheckout({ error: missingError })}
        select={vi.fn()}
      />,
    );

    // Assert Back to root stays available, no trigger renders, and the sole removed worktree remains in history.
    expect(screen.getByRole('button', { name: 'Back to master' })).toBeVisible();
    expect(screen.queryByRole('button', { name: /Subagent checkouts/ })).toBeNull();
    expect(screen.getByText('Removed subagent checkouts')).toBeVisible();
  });

  // Opens the same popover uniformly when only one active subagent worktree exists.
  it('opens the uniform popover for 1 active worktree, distinguishes linked chat roots, and switches on selection', async () => {
    // Arrange a linked-worktree chat with exactly one active subagent worktree.
    const select = vi.fn();
    const data = makeChanges([
      activeWorkspace('s1', 'feat/worktree-one', '/home/dev/wt-one', {
        session_count: 4,
        shared: true,
      }),
    ]);
    renderWithoutMotion(
      <CheckoutIdentity
        target={{ kind: 'task', taskId: 't1' }}
        homePath="/home/dev"
        linkedRoot
        checkout={makeCheckout({ data })}
        select={select}
      />,
    );

    // Act by clicking the compact header switcher trigger.
    const trigger = screen.getByRole('button', { name: /Subagent checkouts.*1/ });
    expect(trigger).toHaveTextContent('1');
    expect(trigger.querySelector('[data-entity="worktree"]')).toBeVisible();
    expect(trigger).not.toHaveAttribute('data-active-worktree');
    const dialog = await openSwitcher(trigger);

    // Assert clicking opens the popover rather than switching immediately, and shows both rows.
    expect(select).not.toHaveBeenCalled();
    const rootOption = within(dialog).getByRole('button', { name: /master/ });
    expect(rootOption).toHaveAttribute('aria-current', 'true');
    expect(rootOption.querySelector('[data-entity="worktree"]')).toBeVisible();
    expect(within(rootOption).getByText('~/repo')).toBeVisible();

    const subOption = within(dialog).getByRole('button', { name: /feat\/worktree-one/ });
    expect(subOption).not.toHaveAttribute('aria-current', 'true');
    expect(within(subOption).getByText('~/wt-one')).toBeVisible();
    expect(within(subOption).getByText('×4')).toBeVisible();

    // Act by selecting the subagent checkout.
    fireEvent.click(subOption);

    // Assert selection switches directly and closes the popover.
    expect(select).toHaveBeenCalledWith('s1');
    await waitFor(() =>
      expect(screen.queryByRole('dialog', { name: 'Switch checkout' })).toBeNull(),
    );
  });

  // Preserves active highlight, sibling switching, popover-local removed history, and scroll reset via ChangesPanel keying.
  it('keeps total count, active highlight, Back to root, sibling switching, popover-local removed disclosure, and scroll behavior', async () => {
    // Arrange a ChangesPanel viewing subagent s1 among 2 active checkouts and 1 removed worktree.
    const select = vi.fn();
    const workspaces = [
      activeWorkspace('s1', 'feat/alpha', '/tmp/wt-alpha', { session_count: 2, shared: true }),
      activeWorkspace('s2', 'feat/beta', '/tmp/wt-beta'),
      removedWorkspace('rem-1', '/tmp/wt-gone'),
    ];
    const renderCheckout = (sessionId: string, root: string, branch: string) =>
      makePanel({
        target: { kind: 'task', taskId: 't1', sessionId },
        homePath: '/home/dev',
        select,
        data: makeChanges(workspaces, { root, branch, git_state: { ...checkoutState, branch } }),
      });
    const { container, rerender } = renderWithoutMotion(
      renderCheckout('s1', '/tmp/wt-alpha', 'feat/alpha'),
    );

    const scroller = container.querySelector(
      '.sf-changes > .sf-scroll:last-child',
    ) as HTMLDivElement;
    scroller.scrollTop = 180;

    // Assert Back to root stays visible, bottom removed disclosure is omitted, and trigger highlights active worktree with total count.
    expect(screen.getByRole('button', { name: 'Back to master' })).toBeVisible();
    expect(screen.queryByText('Removed subagent checkouts')).toBeNull();
    const trigger = screen.getByRole('button', { name: /Subagent checkouts.*2/ });
    expect(trigger).toHaveAttribute('data-active-worktree', 'true');

    // Act by opening the popover and verifying scroll position stays intact.
    const dialog = await openSwitcher(trigger);
    expect(scroller.scrollTop).toBe(180);

    // Assert Chat checkout uses project folder icon, active worktree is marked current, and removed disclosure lives inside the popover.
    const rootOption = within(dialog).getByRole('button', { name: /master/ });
    expect(rootOption.querySelector('[data-entity="project"]')).toBeVisible();
    expect(rootOption).not.toHaveAttribute('aria-current', 'true');
    expect(within(dialog).getByRole('button', { name: /feat\/alpha/ })).toHaveAttribute(
      'aria-current',
      'true',
    );
    const removedSummary = within(dialog).getByText('Removed subagent checkouts');
    expect(within(dialog).getByText('/tmp/wt-gone')).not.toBeVisible();
    fireEvent.click(removedSummary);
    expect(within(dialog).getByText('/tmp/wt-gone')).toBeVisible();

    // Act by clicking the already-active checkout; popover closes without calling select or moving scroll.
    fireEvent.click(within(dialog).getByRole('button', { name: /feat\/alpha/ }));
    expect(select).not.toHaveBeenCalled();
    await waitFor(() =>
      expect(screen.queryByRole('dialog', { name: 'Switch checkout' })).toBeNull(),
    );
    expect(scroller.scrollTop).toBe(180);

    // Act by reopening and switching directly to sibling s2.
    const reopened = await openSwitcher(trigger);
    fireEvent.click(within(reopened).getByRole('button', { name: /feat\/beta/ }));
    expect(select).toHaveBeenCalledWith('s2');

    // Act by updating ChangesPanel to the selected sibling checkout.
    rerender(renderCheckout('s2', '/tmp/wt-beta', 'feat/beta'));

    // Assert the new keyed file-tree scroll container starts at top.
    const nextScroller = container.querySelector(
      '.sf-changes > .sf-scroll:last-child',
    ) as HTMLDivElement;
    expect(nextScroller.scrollTop).toBe(0);
  });

  // Enables inline filtering only for large rosters and filters independently by branch or path.
  it('shows inline filtering only at 5+ active worktrees, filters by branch or path, and dismisses cleanly on Escape', async () => {
    // Arrange 4 active worktrees first to verify the threshold, then 5 active + 1 removed.
    const four = [1, 2, 3, 4].map((n) =>
      activeWorkspace(`s${n}`, `feat/branch-${n}`, `/home/dev/wt-${n}`),
    );
    const { rerender } = renderWithoutMotion(
      <CheckoutIdentity
        target={{ kind: 'task', taskId: 't1' }}
        homePath="/home/dev"
        checkout={makeCheckout({ data: makeChanges(four) })}
        select={vi.fn()}
      />,
    );

    // Act by opening with 4 worktrees and confirming no search box is rendered.
    const trigger = screen.getByRole('button', { name: /Subagent checkouts.*4/ });
    const dialogFour = await openSwitcher(trigger);
    expect(within(dialogFour).queryByRole('searchbox', { name: 'Filter checkouts' })).toBeNull();
    fireEvent.keyDown(document, { key: 'Escape' });
    await waitFor(() =>
      expect(screen.queryByRole('dialog', { name: 'Switch checkout' })).toBeNull(),
    );
    expect(document.activeElement).toBe(trigger);

    // Arrange 5 active worktrees plus 1 removed worktree where branch and path carry distinct terms.
    const five = [
      ...four,
      activeWorkspace('s5', 'fix/token-refresh', '/home/dev/wt-quota'),
      removedWorkspace('rem-1', '/tmp/wt-old'),
    ];
    rerender(
      <CheckoutIdentity
        target={{ kind: 'task', taskId: 't1' }}
        homePath="/home/dev"
        checkout={makeCheckout({ data: makeChanges(five) })}
        select={vi.fn()}
      />,
    );

    // Act by filtering by branch-only substring not present in the path.
    const triggerFive = screen.getByRole('button', { name: /Subagent checkouts.*5/ });
    const dialog = await openSwitcher(triggerFive);
    const search = within(dialog).getByRole('searchbox', { name: 'Filter checkouts' });
    fireEvent.change(search, { target: { value: 'token-refresh' } });

    // Assert branch match works and removed disclosure hides while filtering.
    expect(within(dialog).getByRole('button', { name: /fix\/token-refresh/ })).toBeVisible();
    expect(within(dialog).queryByRole('button', { name: /feat\/branch-1/ })).toBeNull();
    expect(within(dialog).queryByText('Removed subagent checkouts')).toBeNull();

    // Act by filtering by abbreviated path distinct from the branch name.
    fireEvent.change(search, { target: { value: '~/wt-quota' } });
    expect(within(dialog).getByRole('button', { name: /fix\/token-refresh/ })).toBeVisible();

    // Act by entering a non-matching query.
    fireEvent.change(search, { target: { value: 'does-not-exist' } });
    expect(within(dialog).getByText('No matching checkouts.')).toBeVisible();

    // Act by dismissing with Escape and reopening.
    fireEvent.keyDown(document, { key: 'Escape' });
    await waitFor(() =>
      expect(screen.queryByRole('dialog', { name: 'Switch checkout' })).toBeNull(),
    );
    expect(document.activeElement).toBe(triggerFive);
    const reopened = await openSwitcher(triggerFive);
    expect(within(reopened).getByRole('searchbox', { name: 'Filter checkouts' })).toHaveValue('');
  });

  // Keeps error-fallback headers navigable and surfaces inline checkout diagnostics inside the popover.
  it('keeps the header switcher interactive in error fallbacks and displays inline checkout diagnostics', async () => {
    // Arrange a protected subagent checkout error carrying navigable workspaces and diagnostics.
    const select = vi.fn();
    const workspaces: ReviewWorkspace[] = [
      { physical_cwd: '/home/dev/repo', root: '/home/dev/repo', shared: false },
      activeWorkspace('s-broken', 'feat/protected', '/tmp/wt-protected', {
        problem: { code: 'protected', error: 'Outside allowed roots' },
      }),
      {
        session_id: 's-nongit',
        physical_cwd: '/tmp/plain-dir',
        shared: false,
        problem: { code: 'not_repository', error: 'Not a git repo' },
      },
      activeWorkspace('s-healthy', 'feat/healthy', '/tmp/wt-healthy'),
    ];
    const error = new ApiError(403, 'Checkout unavailable', undefined, undefined, {
      code: 'protected',
      error: 'Checkout unavailable',
      root_branch: 'master',
      root_path: '/home/dev/repo',
      workspaces,
    });
    renderWithoutMotion(
      <CheckoutIdentity
        target={{ kind: 'task', taskId: 't1', sessionId: 's-broken' }}
        homePath="/home/dev"
        checkout={makeCheckout({ error })}
        select={select}
      />,
    );

    // Act by opening the header switcher from the error fallback header.
    const trigger = screen.getByRole('button', { name: /Subagent checkouts.*3/ });
    expect(trigger).toHaveAttribute('data-active-worktree', 'true');
    const dialog = await openSwitcher(trigger);

    // Assert broken and non-Git diagnostics appear inline and healthy sibling is immediately selectable.
    expect(within(dialog).getByText('Outside allowed roots')).toBeVisible();
    const nonGitOption = within(dialog).getByRole('button', { name: /\/tmp\/plain-dir/ });
    expect(within(nonGitOption).getByText('Not a Git repository')).toBeVisible();
    expect(within(nonGitOption).getAllByText('/tmp/plain-dir')).toHaveLength(1);

    fireEvent.click(within(dialog).getByRole('button', { name: /feat\/healthy/ }));
    expect(select).toHaveBeenCalledWith('s-healthy');
  });
});

describe('ChangesPanel branch selector worktree orientation', () => {
  // Shows the worktree icon in BranchPicker for task worktrees while keeping Project View unchanged.
  it('renders the worktree icon for linked and subagent task checkouts but leaves Project View unchanged', () => {
    // Arrange a base checkout payload reused across target and linkedRoot variations.
    const data = makeChanges([], { git_state: checkoutState, workspaces: [] });

    // Act by rendering a main chat checkout first.
    const { rerender } = renderWithoutMotion(
      makePanel({ target: { kind: 'task', taskId: 't1' }, data }),
    );
    // Assert main chat checkout keeps the generic branch icon.
    expect(
      screen.getByRole('button', { name: 'Branches' }).querySelector('[data-entity="worktree"]'),
    ).toBeNull();

    // Act by rendering a subagent task checkout.
    rerender(makePanel({ target: { kind: 'task', taskId: 't1', sessionId: 's1' }, data }));
    // Assert subagent checkout renders the worktree icon inside BranchPicker.
    expect(
      screen.getByRole('button', { name: 'Branches' }).querySelector('[data-entity="worktree"]'),
    ).toBeVisible();

    // Act by rendering a linked chat root checkout.
    rerender(makePanel({ target: { kind: 'task', taskId: 't1' }, data, linkedRoot: true }));
    // Assert linked chat checkout renders the worktree icon inside BranchPicker.
    expect(
      screen.getByRole('button', { name: 'Branches' }).querySelector('[data-entity="worktree"]'),
    ).toBeVisible();

    // Act by rendering a linked Project View checkout.
    rerender(
      makePanel({
        target: { kind: 'project', projectKey: 'proj-1', worktreeId: 'wt-1' },
        data,
        linkedRoot: true,
      }),
    );
    // Assert Project View keeps its existing generic branch icon unchanged.
    expect(
      screen.getByRole('button', { name: 'Branches' }).querySelector('[data-entity="worktree"]'),
    ).toBeNull();
  });
});
