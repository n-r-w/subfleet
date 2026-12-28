import { describe, expect, it } from 'vitest';
import type { components } from '../../api/schema.gen';
import { gitDecision } from './gitDecision';

const tracked: components['schemas']['WebGitCheckoutState'] = {
  head_oid: 'head',
  branch: 'feature',
  detached: false,
  unborn: false,
  index_hash: 'index',
  upstream: 'origin/feature',
  upstream_remote: 'origin',
  upstream_branch: 'feature',
  upstream_oid: 'previous',
  upstream_gone: false,
  upstream_unknown: false,
  remote: 'origin',
  remotes: ['origin'],
  ahead: 0,
  behind: 0,
  has_conflicts: false,
  conflict_files: [],
  compare_refs: [],
  local_branches: [],
};
const ready: components['schemas']['WebGitReviewStatus'] = {
  provider: 'gitlab',
  cli_status: 'ready',
  source_branch: 'feature',
  target_branch: 'main',
  source_published: true,
  source_ahead: 0,
  source_behind: 0,
  same_branch: false,
  commit_count: 2,
  lookup_status: 'not_found',
  source_branches: [],
  target_branches: [],
};
const base = { state: tracked, staged: 0, unstaged: 0, messageReady: false };
const partial = { committed: true, commit_oid: 'new', short_oid: 'new', push_succeeded: false };

describe('checkout command recommendations', () => {
  // Each observation has exactly one recommendation and does not repeat it in the menu.
  it.each([
    ['start', { unstaged: 2 }, 'stageAll'],
    ['mixed', { staged: 2, state: { ...tracked, ahead: 2 } }, 'commit'],
    ['partial work', { unstaged: 2, state: { ...tracked, ahead: 1 } }, 'push'],
    ['publish', { state: { ...tracked, upstream: undefined } }, 'publish'],
    ['behind', { state: { ...tracked, behind: 1 } }, 'pull'],
    ['diverged', { state: { ...tracked, behind: 1, ahead: 1 } }, 'fetch'],
    ['review', { review: ready }, 'review'],
    [
      'existing',
      {
        review: {
          ...ready,
          lookup_status: 'found',
          existing: { number: 2, title: 'Review', url: 'https://example.test/2', draft: false },
        },
      },
      'review',
    ],
    [
      'no CLI',
      { review: { ...ready, cli_status: 'missing', lookup_status: 'unavailable' } },
      'review',
    ],
    [
      'unauthenticated',
      { review: { ...ready, cli_status: 'unauthenticated', lookup_status: 'unavailable' } },
      'review',
    ],
    ['detached', { state: { ...tracked, detached: true } }, 'branch'],
    ['unborn', { state: { ...tracked, unborn: true } }, 'current'],
    ['no remote', { state: { ...tracked, remote: undefined, remotes: [] as string[] } }, 'current'],
    ['conflicts', { state: { ...tracked, has_conflicts: true }, staged: 2 }, 'refresh'],
    ['unverified', { state: undefined, staged: 2 }, 'refresh'],
    ['unknown tracking', { state: { ...tracked, upstream_unknown: true } }, 'fetch'],
    [
      'retry partial',
      { state: { ...tracked, ahead: 1 }, partial: { ...partial, push_error_kind: 'transport' } },
      'push',
    ],
    [
      'fetch after rejection',
      { partial: { ...partial, push_error_kind: 'non_fast_forward' } },
      'fetch',
    ],
  ] as const)('%s', (_name, facts, expected) => {
    // Arrange / Act: evaluate the supplied checkout observation.
    const result = gitDecision({ ...base, ...facts });
    // Assert: the recommendation appears only once.
    expect(result.primary).toBe(expected);
    expect(result.alternatives).not.toContain(expected);
  });

  // A known rejection blocks combined pushes until a new fetch.
  it('keeps Commit & Push out of recovery alternatives', () => {
    // Arrange a rejected partial push and newly staged changes.
    const rejected = { ...partial, push_error_kind: 'non_fast_forward' as const };
    // Act
    const result = gitDecision({
      ...base,
      state: { ...tracked, ahead: 1 },
      staged: 1,
      messageReady: true,
      partial: rejected,
    });
    // Assert
    expect(result.primary).toBe('commit');
    expect(result.alternatives).not.toContain('commitPush');
    expect(result.alternatives).toContain('fetch');
  });

  // An old push error is not evidence that refreshed tracking needs another Fetch.
  it('uses the live synchronization state after checking tracking', () => {
    // Arrange a prior transport failure and two current tracking observations.
    const recovered = { ...partial, push_error_kind: 'transport' as const };
    // Act
    const diverged = gitDecision({
      ...base,
      state: { ...tracked, ahead: 1, behind: 1 },
      partial: recovered,
    });
    const behind = gitDecision({ ...base, state: { ...tracked, behind: 1 }, partial: recovered });
    // Assert
    expect(diverged).toMatchObject({
      primary: 'fetch',
      notice: expect.stringContaining('diverged'),
    });
    expect(behind.primary).toBe('pull');
  });

  // Running and overlapping review states cannot create duplicate Git actions.
  it('disables the running slot and keeps review out of the Git menu', () => {
    // Arrange
    const facts = { ...base, staged: 1, review: ready };
    // Act
    const running = gitDecision({ ...facts, running: true });
    const overlap = gitDecision(facts);
    // Assert
    expect(running.disabled).toBe(true);
    expect(running.alternatives).toEqual([]);
    expect(overlap).toMatchObject({ primary: 'commit', disabled: true, shortcut: true });
    expect(overlap.alternatives).not.toContain('review');
  });
});
