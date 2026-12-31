import type { components } from '../../api/schema.gen';

/** Commands offered by the checkout decision area. */
export type GitAction =
  | 'refresh'
  | 'commit'
  | 'commitPush'
  | 'push'
  | 'publish'
  | 'pull'
  | 'fetch'
  | 'force'
  | 'stageAll'
  | 'branch'
  | 'review'
  | 'current';

/** Observations used by the action recommendation. */
interface Facts {
  /** Most recently verified checkout state. */
  state?: components['schemas']['WebGitCheckoutState'];
  /** Number of paths in the index. */
  staged: number;
  /** Number of paths with working-copy changes. */
  unstaged: number;
  /** Whether the current message can be committed. */
  messageReady: boolean;
  /** A mutation on this checkout is in flight. */
  running?: boolean;
  /** The commit succeeded but the following push failed. */
  partial?: components['schemas']['WebGitCommitResult'];
  /** Hosted status for the current source and comparison base. */
  review?: components['schemas']['WebGitReviewStatus'];
  /** Hosted status lookup is currently in flight. */
  checkingReview?: boolean;
  /** A failed lookup cannot confirm the remote branch is safe to republish. */
  reviewFailed?: boolean;
}

/** One recommendation, alternate commands and the separate hosted review shortcut. */
interface Decision {
  /** Recommended action. */
  primary: GitAction;
  /** Whether the recommendation may be invoked. */
  disabled: boolean;
  /** Git-only alternatives. */
  alternatives: GitAction[];
  /** Whether to show review separately below the Git command. */
  shortcut: boolean;
  /** Context necessary to understand the recommendation. */
  notice?: string;
}

/** True when the configured upstream points to a known non-local remote. */
export function hasConfiguredRemoteUpstream(state: components['schemas']['WebGitCheckoutState']) {
  return (
    !!state.upstream_remote &&
    state.upstream_remote !== '.' &&
    state.remotes.includes(state.upstream_remote)
  );
}

/** Recommends a command without starting it or changing its target. */
export function gitDecision({
  state,
  staged,
  unstaged,
  messageReady,
  running,
  partial,
  review,
  checkingReview,
  reviewFailed,
}: Facts): Decision {
  if (!state || running || state.has_conflicts) {
    return {
      primary: 'refresh',
      disabled: !!running,
      alternatives: [],
      shortcut: false,
      notice: state?.has_conflicts ? 'Resolve conflicts before continuing.' : undefined,
    };
  }
  const {
    ahead,
    behind,
    unborn,
    detached,
    upstream,
    upstream_oid,
    upstream_gone,
    upstream_unknown,
  } = state;
  const remote = state.remotes.length > 0;
  // A confirmed merged review suppresses outgoing push/publish/pull actions while keeping local editing and Fetch.
  if (review?.existing?.state === 'merged') {
    const mergedCommands: GitAction[] = remote ? ['fetch'] : [];
    const chooseMerged = (primary: GitAction, disabled = false, notice?: string): Decision => ({
      primary,
      disabled,
      notice,
      alternatives: mergedCommands.filter((command) => command !== primary),
      shortcut: primary !== 'review' && (staged > 0 || unstaged > 0),
    });
    if (staged) return chooseMerged('commit', !messageReady);
    if (unstaged) return chooseMerged('stageAll');
    if (detached) return chooseMerged('branch');
    if (unborn) return chooseMerged('current', true, 'No commits yet.');
    return chooseMerged('review');
  }
  const tracking =
    !!upstream && hasConfiguredRemoteUpstream(state) && !upstream_gone && !upstream_unknown;
  const remoteUpstreamGone =
    upstream_gone && !!state.upstream_remote && state.upstream_remote !== '.';
  const awaitingGoneReview = remoteUpstreamGone && !!checkingReview;
  const failedGoneReview = remoteUpstreamGone && reviewFailed;
  // A remote rejection is newer evidence than the locally cached tracking ref.
  const requiresFetch = partial?.push_error_kind === 'non_fast_forward';
  const push = tracking && !detached && !unborn && ahead > 0 && !behind && !requiresFetch;
  const publish =
    remote &&
    (!upstream || upstream_gone) &&
    !detached &&
    !unborn &&
    !requiresFetch &&
    !awaitingGoneReview;
  const pull = tracking && behind > 0 && !ahead;
  const force = tracking && !!upstream_oid && ahead > 0 && !unborn && !detached;
  const reviewable =
    !!review &&
    (!!review.existing ||
      (!review.same_branch &&
        review.commit_count > 0 &&
        review.source_published &&
        !review.source_ahead &&
        !review.source_behind));
  const commands: GitAction[] = [];
  if (
    staged &&
    messageReady &&
    !requiresFetch &&
    (publish ||
      (unborn && remote && !upstream && !detached) ||
      (tracking && !behind && !detached && !unborn))
  )
    commands.push('commitPush');
  if (push) commands.push('push');
  if (publish) commands.push('publish');
  if (pull) commands.push('pull');
  if (remote) commands.push('fetch');
  if (force) commands.push('force');
  const choose = (primary: GitAction, disabled = false, notice?: string): Decision => ({
    primary,
    disabled,
    notice,
    alternatives: commands.filter((command) => command !== primary),
    shortcut: reviewable && primary !== 'review' && (staged > 0 || unstaged > 0),
  });
  const out = push ? 'push' : publish && !failedGoneReview ? 'publish' : undefined;
  if (staged) return choose('commit', !messageReady);
  if (requiresFetch) {
    return choose('fetch', !remote);
  }
  if (partial && out) return choose(out);
  if (tracking && ahead && behind)
    return choose(
      'fetch',
      !remote,
      'This branch and its upstream have diverged. Fetch does not reconcile them.',
    );
  if (unstaged) return choose(out ?? 'stageAll');
  if (detached) return choose('branch');
  if (unborn) return choose('current', true, 'No commits yet.');
  if (!remote && !reviewable) return choose('current', true, 'No remote configured.');
  if (awaitingGoneReview) return choose('current', true);
  if (failedGoneReview) return choose('refresh', false);
  if (publish) return choose('publish');
  if (upstream_unknown) return choose('fetch', !remote, 'Refresh tracking information with Fetch.');
  if (pull) return choose('pull');
  if (out) return choose(out);
  if (reviewable) return choose('review');
  return choose('current', true);
}
