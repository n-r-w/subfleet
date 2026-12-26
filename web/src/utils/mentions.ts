import type { MentionItem } from '../api/types';

/** Selects the query fragments for a structured suggestion's name and parent. */
export function mentionHighlightQueries({ parent }: Pick<MentionItem, 'parent'>, query: string) {
  const slash = query.lastIndexOf('/');
  if (slash < 0) return { name: query, parent: query };
  const directory = query.slice(0, slash);
  return {
    name: query.slice(slash + 1),
    // Host paths display their navigation prefix; project search may omit a leading './'.
    parent:
      slash === 0
        ? '/'
        : parent?.startsWith('./')
          ? directory
          : directory.replace(/^\.(?:\/|$)/, ''),
  };
}

/** Finds a contiguous query match or merges adjacent characters of a subsequence match. */
export function matchRanges(text: string, query: string): [number, number][] {
  const q = query.trim().toLowerCase();
  if (!q || !text) return [];
  const lower = text.toLowerCase();
  const idx = lower.indexOf(q);
  if (idx >= 0) return [[idx, idx + q.length]];
  const ranges: [number, number][] = [];
  let qi = 0;
  for (let i = 0; i < lower.length && qi < q.length; i++) {
    if (lower[i] !== q[qi]) continue;
    const prev = ranges.at(-1);
    if (prev && prev[1] === i) prev[1] = i + 1;
    else ranges.push([i, i + 1]);
    qi++;
  }
  return qi === q.length ? ranges : [];
}
