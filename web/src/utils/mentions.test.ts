import { describe, expect, it } from 'vitest';
import { matchRanges, mentionHighlightQueries } from './mentions';

describe('mentions helpers', () => {
  // Workspace search and direct path completion highlight separate name and parent context.
  it.each([
    ['issues', 'docs/specs/issues', 'issues', 'issues'],
    ['src/i', 'src', 'i', 'src'],
    ['~/notes/re', '~/notes/', 're', '~/notes'],
    ['internal/', 'internal/', '', 'internal'],
    ['./', undefined, '', ''],
    ['/', '/', '', '/'],
    ['../', '../', '', '..'],
    ['./src/i', 'src', 'i', 'src'],
    ['./src/i', './src/', 'i', './src'],
  ])(
    'splits the highlight query %s for the displayed parent %s',
    (query, parent, name, parentQuery) => {
      // Act on the structured suggestion context.
      const result = mentionHighlightQueries({ parent }, query);
      // Assert a directory prefix is not highlighted as a match in its child name.
      expect(result).toEqual({ name, parent: parentQuery });
    },
  );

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
