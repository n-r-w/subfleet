import type { TranscriptFileLink } from '../api/types';

// Closing delimiters are stripped only when they have no matching opener in the token.
const openingByClose: Readonly<Record<string, string>> = { ')': '(', ']': '[', '}': '{' };
const sentencePunctuation = /[.,;!?:]+$/;

// Grants prefer the literal spelling before normalizing a range separator.
function findTarget(token: string, targets: Map<string, TranscriptFileLink>) {
  return (
    targets.get(token) ??
    targets.get(token.replace(/((?::\d+|#L\d+(?:C\d+)?))[–—](?=L?\d+(?:C\d+)?$)/i, '$1-'))
  );
}

// Mirrors the daemon's trailing sentence and unmatched closing delimiter rules.
function trimEnd(field: string): string {
  let token = field.replace(sentencePunctuation, '');
  const extra = new Map<string, number>();
  while (token) {
    const close = token.at(-1) ?? '';
    const open = openingByClose[close];
    if (!open) break;
    const count = extra.get(close) ?? token.split(close).length - token.split(open).length;
    if (count <= 0) break;
    extra.set(close, count - 1);
    token = token.slice(0, -1).replace(sentencePunctuation, '');
  }
  return token;
}

// Scans a bare region while retaining offsets relative to the original text.
function* bareTokens(text: string, targets: Map<string, TranscriptFileLink>, start: number) {
  for (const match of text.matchAll(/[^\s\u0085<>'"`]+/g)) {
    const field = match[0];
    const uri = /(?<![A-Za-z0-9+.-])file:\/\//i.exec(field);
    const offset = uri?.index ?? field.match(/^[({]+/)?.[0].length ?? 0;
    const token = trimEnd(field.slice(offset));
    const link = findTarget(token, targets);
    if (link) yield { link, start: start + match.index + offset, length: token.length };
  }
}

// Prefers whole quoted paths but still looks for granted arguments inside ungranted commands.
export function* fileTokens(text: string, targets: Map<string, TranscriptFileLink>) {
  let cursor = 0;
  for (const span of text.matchAll(/"[^"\r\n]*"|`[^`\r\n]*`/g)) {
    yield* bareTokens(text.slice(cursor, span.index), targets, cursor);
    const inner = span[0].slice(1, -1);
    const start = span.index + 1;
    const link = findTarget(inner, targets);
    if (link) yield { link, start, length: inner.length };
    else yield* bareTokens(inner, targets, start);
    cursor = span.index + span[0].length;
  }
  yield* bareTokens(text.slice(cursor), targets, cursor);
}

// A grant for prose must not also turn a repeated path in a prompt example into a link.
export function* promptFileTokens(text: string, targets: Map<string, TranscriptFileLink>) {
  let fence = '';
  for (const line of text.matchAll(/[^\n]+/g)) {
    const value = line[0];
    const trimmed = value.trim();
    if (fence) {
      if (trimmed.startsWith(fence) && /^(`+|~+)$/.test(trimmed)) fence = '';
      continue;
    }
    if (/^( {4}|\t)/.test(value)) continue;
    fence = trimmed.match(/^`{3,}|^~{3,}/)?.[0] ?? '';
    if (fence) continue;
    for (const { link, start, length } of fileTokens(value, targets)) {
      yield { link, start: line.index + start, length };
    }
  }
}
