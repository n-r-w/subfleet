import { Fragment, type ReactNode } from 'react';

/** Escapes special regular-expression syntax characters in a literal search term. */
function escapeRegExp(value: string) {
  return value.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
}

/** Props for highlighting case-insensitive substring matches inside plain text. */
export interface HighlightMatchProps {
  /** Source text rendered as escaped React text nodes. */
  text: string;
  /** Optional search query to highlight case-insensitively. */
  query?: string;
}

/** Highlights every non-overlapping case-insensitive occurrence of query inside text. */
export function HighlightMatch({ text, query }: HighlightMatchProps): ReactNode {
  const needle = query?.trim();
  if (!needle || !text) return text;
  const matcher = new RegExp(escapeRegExp(needle), 'gi');
  const parts: ReactNode[] = [];
  let cursor = 0;
  for (const match of text.matchAll(matcher)) {
    const start = match.index;
    const hit = match[0];
    if (start === undefined || !hit) continue;
    if (start > cursor)
      parts.push(<Fragment key={`t:${cursor}`}>{text.slice(cursor, start)}</Fragment>);
    parts.push(
      <mark key={`m:${start}`} className="sf-match-mark">
        {hit}
      </mark>,
    );
    cursor = start + hit.length;
  }
  if (parts.length === 0) return text;
  if (cursor < text.length)
    parts.push(<Fragment key={`t:${cursor}`}>{text.slice(cursor)}</Fragment>);
  return parts;
}
