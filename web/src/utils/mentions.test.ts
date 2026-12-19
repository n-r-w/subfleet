import { describe, expect, it } from 'vitest';
import { matchRanges, splitMentionPath } from './mentions';

describe('mentions helpers', () => {
  it('splits directory, nested file, and root file paths cleanly', () => {
    expect(splitMentionPath('docs/specs/issues/')).toEqual({
      isDir: true,
      name: 'issues/',
      parent: 'docs/specs',
    });
    expect(splitMentionPath('docs/specs/issues/issues.md')).toEqual({
      isDir: false,
      name: 'issues.md',
      parent: 'docs/specs/issues',
    });
    expect(splitMentionPath('README.md')).toEqual({
      isDir: false,
      name: 'README.md',
      parent: '',
    });
  });

  it('prefers contiguous substring match and falls back to merged subsequence ranges', () => {
    expect(matchRanges('issues.md', 'ISS')).toEqual([[0, 3]]);
    expect(matchRanges('Disclosure.tsx', 'issues')).toEqual([
      [1, 3],
      [6, 8],
      [9, 10],
      [12, 13],
    ]);
    expect(matchRanges('README.md', 'issues')).toEqual([]);
  });
});
