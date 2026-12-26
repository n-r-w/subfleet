import { describe, expect, it } from 'vitest';
import { buildFileReference, canDrillMentionPath, isStrictChildPath } from './fileReferences';

// Exercises the path forms and inverse grammar used by copy, insert, and mentions.
describe('file references', () => {
  const baseDir = '/home/lee/dev/atlas';
  // In-project references stay relative; out-of-project references default to absolute.
  it.each([
    [
      '/home/lee/dev/atlas//internal/retry.go',
      undefined,
      { start: 36, end: 31 },
      'internal/retry.go#L31-L36',
      'relative',
      true,
    ],
    [
      '/home/lee/notes/release.md',
      undefined,
      { start: 12, end: 12 },
      '/home/lee/notes/release.md#L12',
      'absolute',
      false,
    ],
    [
      '/home/lee/notes/release.md',
      'relative',
      { start: 12, end: 12 },
      '../../notes/release.md#L12',
      'relative',
      false,
    ],
    [
      '/home/lee/dev/atlas2/retry.go',
      undefined,
      undefined,
      '/home/lee/dev/atlas2/retry.go',
      'absolute',
      false,
    ],
    [
      '/home/lee/dev/atlas/docs/diagram.png',
      'absolute',
      undefined,
      '/home/lee/dev/atlas/docs/diagram.png',
      'absolute',
      true,
    ],
  ] as const)(
    'formats %s with the requested or default path form',
    (absPath, mode, lineRange, text, resolvedMode, isInsideBase) => {
      // Act against the registered working directory.
      const result = buildFileReference({ absPath, baseDir, mode, lineRange });
      // Assert the display reference and the path decision are consistent.
      expect(result).toMatchObject({ text, resolvedMode, isInsideBase });
    },
  );

  // Literal references are quoted only when required by the bare grammar.
  it.each([
    ['docs/My Notes.md', { start: 12, end: 15 }, '"docs/My Notes.md#L12-L15"'],
    ["docs/O'Brien.md", { start: 4, end: 4 }, '"docs/O\'Brien.md#L4"'],
    ['.env', undefined, '".env"'],
    ['.gitignore', undefined, '".gitignore"'],
    ['app.env', undefined, 'app.env'],
    ['LICENSE', { start: 12, end: 12 }, '"LICENSE#L12"'],
    ['#notes.md', undefined, '"#notes.md"'],
    ['docs/c#guide.md', { start: 12, end: 12 }, 'docs/c#guide.md#L12'],
    ['docs/Release Notes.rstx', undefined, '"docs/Release Notes.rstx"'],
    ['docs/a"b.md', undefined, '`docs/a"b.md`'],
    ['docs/LICENSE', { start: 12, end: 12 }, 'docs/LICENSE#L12'],
    ['example.dev/LICENSE', { start: 12, end: 12 }, '"example.dev/LICENSE#L12"'],
    ['docs/why?.md', undefined, '"docs/why?.md"'],
    ['Makefile', undefined, 'Makefile'],
    ['(draft).md', undefined, '"(draft).md"'],
  ] as const)('formats the literal file %s', (path, lineRange, expected) => {
    // Act with a file inside the registered root.
    const result = buildFileReference({ absPath: `${baseDir}/${path}`, baseDir, lineRange });
    // Assert the raw path has no locator or delimiters and the reference has both when needed.
    expect(result).toMatchObject({ text: expected, rawPath: path });
  });

  // Reserved leading components are disambiguated only in relative references.
  it.each([
    ['/repo/~/README.md', false, './~/README.md#L12'],
    ['/repo/data:notes.txt', false, './data:notes.txt#L12'],
    ['/repo/~', true, './~/'],
  ] as const)('keeps %s relative to the project', (absPath, isDir, text) => {
    // Act against the registered root with a locator for files.
    const result = buildFileReference({
      absPath,
      isDir,
      baseDir: '/repo',
      lineRange: { start: 12, end: 12 },
    });
    // Assert the reference cannot be interpreted as home-relative or as a URI.
    expect(result.text).toBe(text);
  });

  // Directories keep a trailing slash and never carry a line locator.
  it.each([
    ['internal//', 'internal/', 'internal/'],
    ['docs/My Folder/', 'docs/My Folder/', '"docs/My Folder/"'],
    ['', './', './'],
  ])('formats the directory %s', (path, rawPath, text) => {
    // Act with a directory and an inapplicable line range.
    const result = buildFileReference({
      absPath: `${baseDir}/${path}`,
      baseDir,
      isDir: true,
      lineRange: { start: 4, end: 4 },
    });
    // Assert the slash survives and no line locator is appended.
    expect(result).toEqual({ text, rawPath, resolvedMode: 'relative', isInsideBase: true });
  });

  // Root and missing-base requests remain usable without adding spurious slashes.
  it('handles root and unavailable bases', () => {
    // Act and assert absolute fallback and root-relative directory references.
    expect(buildFileReference({ absPath: '///', isDir: true, mode: 'relative' })).toEqual({
      text: '/',
      rawPath: '/',
      resolvedMode: 'absolute',
      isInsideBase: false,
    });
    expect(buildFileReference({ absPath: '/internal/', baseDir: '/', isDir: true }).text).toBe(
      'internal/',
    );
  });

  // Directory prefixes with mention boundaries cannot be drilled into.
  it.each([
    ['@scope/', false],
    ['my folder/', false],
    ['~/notes/', true],
    ['../', true],
    ['', false],
    [undefined, false],
  ] as const)('checks navigation for %s', (prefix, expected) => {
    // Act and assert the prefix fits one token only when it has no separators.
    expect(canDrillMentionPath(prefix)).toBe(expected);
  });

  // Strict child checks exclude the base directory itself and sibling prefixes.
  it.each([
    ['/home/lee/dev/atlas', '/home/lee/dev/atlas', false],
    ['/home/lee/dev/atlas/', '/home/lee/dev/atlas', false],
    ['/home/lee/dev/atlas/src', '/home/lee/dev/atlas', true],
    ['/home/lee/dev/atlas2/src', '/home/lee/dev/atlas', false],
    ['/etc/hosts', '/home/lee/dev/atlas', false],
    ['/tmp', '/', true],
    ['/', '/', false],
  ] as const)('checks strict child containment for %s inside %s', (absPath, base, expected) => {
    // Act and assert only strict descendants qualify for relative path actions.
    expect(isStrictChildPath(absPath, base)).toBe(expected);
  });
});
