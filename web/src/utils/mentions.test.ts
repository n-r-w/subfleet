import { describe, expect, it } from 'vitest';
import { matchRanges, mentionHighlightQueries } from './mentions';

describe('mentions helpers', () => {
  // Ranked search can highlight parent context; direct paths highlight only the basename fragment.
  it.each([
    ['issues', 'issues', 'issues'],
    ['src/i', 'i', ''],
    ['~/notes/re', 're', ''],
    ['internal/', '', ''],
    ['./', '', ''],
    ['/', '', ''],
    ['../', '', ''],
    ['./src/i', 'i', ''],
  ])('uses the varying fragment of %s for direct-path highlights', (query, name, parent) => {
    // Act on the typed query.
    const result = mentionHighlightQueries(query);
    // Assert the parent prefix does not compete with basename matches.
    expect(result).toEqual({ name, parent });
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
