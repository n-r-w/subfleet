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

/** Recommends a command without starting it or changing its target. */
export function gitDecision({
  state,
  staged,
  unstaged,
  messageReady,
  running,
  partial,
  review,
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
  const tracking =
    !!upstream &&
    state.remotes.includes(state.upstream_remote ?? '') &&
    !upstream_gone &&
    !upstream_unknown;
  // A remote rejection is newer evidence than the locally cached tracking ref.
  const requiresFetch = partial?.push_error_kind === 'non_fast_forward';
  const push = tracking && !detached && !unborn && ahead > 0 && !behind && !requiresFetch;
  const publish = remote && !upstream && !detached && !unborn && !requiresFetch;
  const pull = tracking && behind > 0 && !ahead;
  const force =
    tracking &&
    !!upstream_oid &&
    state.remotes.includes(state.upstream_remote ?? '') &&
    ahead > 0 &&
    !unborn &&
    !detached;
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
  if (push && remote) commands.push('push');
  if (publish) commands.push('publish');
  if (pull && remote) commands.push('pull');
  if (remote) commands.push('fetch');
  if (force) commands.push('force');
  const choose = (primary: GitAction, disabled = false, notice?: string): Decision => ({
    primary,
    disabled,
    notice,
    alternatives: commands.filter((command) => command !== primary),
    shortcut: reviewable && primary !== 'review' && (staged > 0 || unstaged > 0),
  });
  const out = push && remote ? 'push' : publish ? 'publish' : undefined;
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
  if (publish) return choose('publish');
  if (upstream_gone || upstream_unknown)
    return choose('fetch', !remote, 'Refresh tracking information with Fetch.');
  if (pull && remote) return choose('pull');
  if (out) return choose(out);
  if (reviewable) return choose('review');
  return choose('current', true);
}
