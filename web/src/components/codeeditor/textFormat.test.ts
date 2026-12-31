import { describe, expect, it } from 'vitest';
import { countSourceLines, parseDiskText, serializeDiskText } from './textFormat';

describe('textFormat', () => {
  // LF, CRLF, BOM, and exact trailing-newline presence/absence round-trip byte-for-byte.
  it.each([
    ['empty file', '', { eol: '\n', hasBom: false, mixedEol: false }, 0],
    [
      'single LF line without trailing newline',
      'alpha',
      { eol: '\n', hasBom: false, mixedEol: false },
      1,
    ],
    [
      'LF lines with trailing newline',
      'alpha\nbeta\n',
      { eol: '\n', hasBom: false, mixedEol: false },
      2,
    ],
    [
      'CRLF lines with trailing newline',
      'alpha\r\nbeta\r\n',
      { eol: '\r\n', hasBom: false, mixedEol: false },
      2,
    ],
    [
      'CRLF lines without trailing newline',
      'alpha\r\nbeta',
      { eol: '\r\n', hasBom: false, mixedEol: false },
      2,
    ],
    [
      'UTF-8 BOM with CRLF',
      '\uFEFFfirst\r\nsecond\r\n',
      { eol: '\r\n', hasBom: true, mixedEol: false },
      2,
    ],
    ['UTF-8 BOM with LF', '\uFEFFonly', { eol: '\n', hasBom: true, mixedEol: false }, 1],
    ['single newline file', '\n', { eol: '\n', hasBom: false, mixedEol: false }, 1],
  ] as const)(
    'round-trips %s and counts real source lines accurately',
    (_label, raw, expectedFormat, expectedLines) => {
      // Arrange & Act by parsing disk text and serializing back.
      const parsed = parseDiskText(raw);
      const serialized = serializeDiskText(parsed.doc, parsed.format);

      // Assert exact format detection, byte-for-byte serialization, and line count parity.
      expect(parsed.format).toEqual(expectedFormat);
      expect(serialized).toBe(raw);
      expect(countSourceLines(parsed.doc)).toBe(expectedLines);
      expect(countSourceLines(raw)).toBe(expectedLines);
    },
  );

  // Mixed line endings and lone CR detect dominant EOL and normalize only when serialized.
  it('detects mixed line endings and lone CR and chooses the dominant separator', () => {
    // Arrange a file with mostly CRLF plus one LF, and a file with lone CR.
    const mostlyCrlf = 'one\r\ntwo\r\nthree\nfour';
    const loneCr = 'one\rtwo\rthree';

    // Act by parsing and serializing both inputs.
    const parsedCrlf = parseDiskText(mostlyCrlf);
    const parsedCr = parseDiskText(loneCr);

    // Assert mixedEol is flagged and serialization uses dominant EOL.
    expect(parsedCrlf.format).toEqual({ eol: '\r\n', hasBom: false, mixedEol: true });
    expect(serializeDiskText(parsedCrlf.doc, parsedCrlf.format)).toBe(
      'one\r\ntwo\r\nthree\r\nfour',
    );
    expect(parsedCr.format).toEqual({ eol: '\n', hasBom: false, mixedEol: true });
    expect(serializeDiskText(parsedCr.doc, parsedCr.format)).toBe('one\ntwo\nthree');
  });
});
