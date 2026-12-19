export interface MentionParts {
  isDir: boolean;
  name: string;
  parent: string;
}

export function splitMentionPath(path: string): MentionParts {
  const isDir = path.endsWith('/');
  const trimmed = isDir ? path.slice(0, -1) : path;
  const slash = trimmed.lastIndexOf('/');
  if (slash < 0) {
    return { isDir, name: path, parent: '' };
  }
  return {
    isDir,
    name: `${trimmed.slice(slash + 1)}${isDir ? '/' : ''}`,
    parent: trimmed.slice(0, slash),
  };
}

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
