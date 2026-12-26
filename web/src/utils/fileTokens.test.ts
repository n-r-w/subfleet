import { describe, expect, it } from 'vitest';
import { fileTokens, promptFileTokens } from './fileTokens';

// Exercises literal reference boundaries without inventing file grants.
describe('transcript file tokens', () => {
  // Delimiters, adjacent references, and sentence punctuation preserve exact offsets.
  it('finds whole literal spans and tokens inside an ungranted command', () => {
    // Arrange grants for the expected path strings, including a partial collision.
    const expected = [
      'docs/My Notes.md#L12-L15',
      "docs/O'Brien.md#L4",
      '.env',
      'LICENSE#L12',
      '#notes.md',
      'docs/c#guide.md#L12',
      'internal/retry.go#L31',
      './foo.go',
      './bar.go',
      'a(b).go',
    ];
    const targets = new Map(
      [...expected, 'Notes.md#L12-L15'].map((raw_target) => [
        raw_target,
        { raw_target, token: raw_target },
      ]),
    );
    const source =
      '"docs/My Notes.md#L12-L15"`docs/O\'Brien.md#L4` ".env" "LICENSE#L12" "#notes.md" docs/c#guide.md#L12 [see internal/retry.go#L31] `go test ./foo.go ./bar.go` {(a(b).go),} "ordinary words"';
    // Act on the literal transcript.
    const matches = [...fileTokens(source, targets)];
    // Assert that only the granted paths are emitted, without their delimiters.
    expect(matches.map(({ link }) => link.raw_target)).toEqual(expected);
    expect(matches.map(({ start, length }) => source.slice(start, start + length))).toEqual(
      expected,
    );
  });

  // Delimited locators normalize long dashes but quoted paths never cross a line break.
  it('normalizes range dashes and leaves fenced or indented examples unlinked', () => {
    // Arrange the same path in prose and examples.
    const raw_target = 'a b.go#L1-L2';
    const targets = new Map([[raw_target, { raw_target, token: 'range' }]]);
    const source = '"a b.go#L1–L2"\n```\n"a b.go#L1–L2"\n```\n    "a b.go#L1–L2"\n"a\nb.go#L1-L2"';
    // Act on the prompt containing those examples.
    const matches = [...promptFileTokens(source, targets)];
    // Assert only the first range is a link, at the exact displayed coordinates.
    expect(matches).toEqual([
      { link: targets.get(raw_target), start: 1, length: raw_target.length },
    ]);
  });
});
