import hljs from 'highlight.js/lib/core';
import bash from 'highlight.js/lib/languages/bash';
import c from 'highlight.js/lib/languages/c';
import cpp from 'highlight.js/lib/languages/cpp';
import css from 'highlight.js/lib/languages/css';
import diff from 'highlight.js/lib/languages/diff';
import dockerfile from 'highlight.js/lib/languages/dockerfile';
import go from 'highlight.js/lib/languages/go';
import ini from 'highlight.js/lib/languages/ini';
import java from 'highlight.js/lib/languages/java';
import javascript from 'highlight.js/lib/languages/javascript';
import json from 'highlight.js/lib/languages/json';
import kotlin from 'highlight.js/lib/languages/kotlin';
import makefile from 'highlight.js/lib/languages/makefile';
import markdown from 'highlight.js/lib/languages/markdown';
import php from 'highlight.js/lib/languages/php';
import plaintext from 'highlight.js/lib/languages/plaintext';
import protobuf from 'highlight.js/lib/languages/protobuf';
import python from 'highlight.js/lib/languages/python';
import ruby from 'highlight.js/lib/languages/ruby';
import rust from 'highlight.js/lib/languages/rust';
import scss from 'highlight.js/lib/languages/scss';
import shell from 'highlight.js/lib/languages/shell';
import sql from 'highlight.js/lib/languages/sql';
import typescript from 'highlight.js/lib/languages/typescript';
import xml from 'highlight.js/lib/languages/xml';
import yaml from 'highlight.js/lib/languages/yaml';

export const MAX_VISIBLE_LINES = 2000;
const MAX_HIGHLIGHT_BYTES = 256 * 1024;
const MAX_HIGHLIGHT_LINES = 10_000;
for (const [name, language] of Object.entries({
  bash,
  c,
  cpp,
  css,
  diff,
  dockerfile,
  go,
  ini,
  java,
  javascript,
  json,
  kotlin,
  makefile,
  markdown,
  php,
  plaintext,
  protobuf,
  python,
  ruby,
  rust,
  scss,
  shell,
  sql,
  typescript,
  xml,
  yaml,
})) {
  hljs.registerLanguage(name, language);
}

// Highlight.js emits only escaped text and nested spans. Reopen active spans in each cell.
export function splitHighlightedLines(html: string): string[] {
  const open: string[] = [];
  return html.split('\n').map((line) => {
    const prefix = open.join('');
    for (const [tag] of line.matchAll(/<span class="[^"]*">|<\/span>/g)) {
      if (tag === '</span>') open.pop();
      else open.push(tag);
    }
    return prefix + line + '</span>'.repeat(open.length);
  });
}

/** Line separators recognized by both rendering and source copy. */
const sourceLineBreak = /\r\n?|\n/g;

/** Normalizes line breaks without adding a source row after a terminal newline. */
function normalizeSource(text: string) {
  return text.replace(sourceLineBreak, '\n').replace(/\n$/, '');
}

/** Counts actual lines using the same boundaries as the source table. */
export function countSourceLines(text: string) {
  return text ? normalizeSource(text).split('\n').length : 0;
}

/** Copies full inclusive source lines, retaining internal separators but omitting the last line's terminator. */
export function sourceExcerpt(text: string, range: { start: number; end: number }) {
  let line = 1;
  let start = 0;
  for (const separator of text.matchAll(sourceLineBreak)) {
    if (line === range.end) return text.slice(start, separator.index);
    line += 1;
    if (line === range.start) start = separator.index + separator[0].length;
  }
  return text.slice(start);
}

/** Escapes and optionally highlights source for rendering one table cell per line. */
export function highlightCodeLines(text: string, language?: string): string[] {
  const source = normalizeSource(text);
  if (
    language &&
    hljs.getLanguage(language) &&
    new TextEncoder().encode(text).length <= MAX_HIGHLIGHT_BYTES &&
    source.split('\n', MAX_HIGHLIGHT_LINES + 1).length <= MAX_HIGHLIGHT_LINES
  ) {
    return splitHighlightedLines(hljs.highlight(source, { language }).value);
  }
  return source
    .replaceAll('&', '&amp;')
    .replaceAll('<', '&lt;')
    .replaceAll('>', '&gt;')
    .split('\n');
}
