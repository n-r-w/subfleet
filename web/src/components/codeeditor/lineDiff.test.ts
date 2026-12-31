import { diff } from '@codemirror/merge';
import { expect, it } from 'vitest';
import { DIFF_CONFIG } from './lineDiff';

// A single insertion can appear to split a word across unrelated calls.
it('keeps a repeated argument in a new call out of the original line', () => {
  // Arrange
  const before = 'foo(bar)';
  const after = 'foo(baz)\nlog(bar)';

  // Act
  const changes = diff(before, after, DIFF_CONFIG);

  // Assert
  expect(changes.map((c) => [before.slice(c.fromA, c.toA), after.slice(c.fromB, c.toB)])).toEqual([
    ['r', 'z'],
    ['', '\nlog(bar)'],
  ]);
});

// A blank first line must not disappear when the following line is also edited.
it('preserves a leading insertion next to an inline replacement', () => {
  // Arrange
  const before = 'return oldValue;';
  const after = '\nreturn newValue;';

  // Act
  const changes = diff(before, after, DIFF_CONFIG);

  // Assert
  expect(changes.map((c) => [before.slice(c.fromA, c.toA), after.slice(c.fromB, c.toB)])).toEqual([
    ['', '\n'],
    ['old', 'new'],
  ]);
});
