import { Text } from '@codemirror/state';

/** Inclusive 1-based source line range, independent of incoming navigation locators. */
export interface LineRange {
  /** First selected source line (1-based). */
  start: number;
  /** Last selected source line (1-based, inclusive). */
  end: number;
}

/** Disk encoding attributes preserved across logical LF editing sessions. */
export interface TextFormat {
  /** Dominant line separator preserved on save ('\n' or '\r\n'). */
  eol: '\n' | '\r\n';
  /** Whether the original disk bytes began with a UTF-8 BOM (\uFEFF). */
  hasBom: boolean;
  /** Whether the original disk bytes mixed separators or contained lone CR (\r). */
  mixedEol: boolean;
}

/** Result of parsing raw disk text into a logical LF CodeMirror document and format metadata. */
export interface ParsedDiskText {
  /** Normalized logical LF CodeMirror 6 Text document. */
  doc: Text;
  /** Original disk encoding metadata restored on demand. */
  format: TextFormat;
}

/** UTF-8 byte order mark prefix stripped during logical editing and restored on save. */
const UTF8_BOM = '\uFEFF';
/** Line break pattern matching CRLF, lone CR, or LF. */
const LINE_BREAK_PATTERN = /\r\n|\r|\n/g;
/** Split pattern matching CRLF, lone CR, or LF. */
const LINE_SPLIT_PATTERN = /\r\n|\r|\n/;

/** Parses raw disk text into a logical LF CodeMirror Text document while capturing BOM and EOL metadata. */
export function parseDiskText(raw: string): ParsedDiskText {
  const hasBom = raw.startsWith(UTF8_BOM);
  const body = hasBom ? raw.slice(1) : raw;

  let crlfCount = 0;
  let lfCount = 0;
  let crCount = 0;
  for (const match of body.matchAll(LINE_BREAK_PATTERN)) {
    const token = match[0];
    if (token === '\r\n') crlfCount += 1;
    else if (token === '\n') lfCount += 1;
    else crCount += 1;
  }

  const mixedEol = crCount > 0 || (crlfCount > 0 && lfCount > 0);
  const eol: '\n' | '\r\n' = crlfCount > lfCount ? '\r\n' : '\n';
  const doc = Text.of(body.split(LINE_SPLIT_PATTERN));

  return { doc, format: { eol, hasBom, mixedEol } };
}

/** Serializes a logical LF CodeMirror Text document back to exact disk bytes using its recorded format. */
export function serializeDiskText(doc: Text, format: TextFormat): string {
  const prefix = format.hasBom ? UTF8_BOM : '';
  return prefix + doc.sliceString(0, doc.length, format.eol);
}

/**
 * Counts real source lines, excluding any phantom empty trailing line created by a final newline.
 * Matches server Git blame row counts and line-reference bounds.
 */
export function countSourceLines(docOrText: Text | string): number {
  if (typeof docOrText === 'string') {
    if (!docOrText) return 0;
    const body = docOrText.startsWith(UTF8_BOM) ? docOrText.slice(1) : docOrText;
    if (!body) return 0;
    return body.replace(LINE_BREAK_PATTERN, '\n').replace(/\n$/, '').split('\n').length;
  }
  if (docOrText.length === 0) return 0;
  const last = docOrText.line(docOrText.lines);
  return docOrText.lines > 1 && last.length === 0 ? docOrText.lines - 1 : docOrText.lines;
}

/**
 * Extracts inclusive 1-based source lines without the final line's terminator, excluding any phantom EOF line.
 */
export function sourceExcerpt(doc: Text, range: LineRange, eol: '\n' | '\r\n' = '\n'): string {
  const total = countSourceLines(doc);
  if (total === 0) return '';
  const start = Math.max(1, Math.min(range.start, total));
  const end = Math.max(start, Math.min(range.end, total));
  return doc.sliceString(doc.line(start).from, doc.line(end).to, eol);
}
