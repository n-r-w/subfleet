import { Change, type DiffConfig, diff } from '@codemirror/merge';

/** Shared work limits for initial comparison and line refinement. */
const limits = { scanLimit: 1000, timeout: 1000 };

/** Candidate correspondence supported by unchanged text in the original diff. */
interface Pair {
  /** Baseline line start. */
  a: number;
  /** Working line start. */
  b: number;
  /** Shared non-whitespace characters. */
  score: number;
}

/** At offset zero lastIndexOf would still inspect a leading newline. */
function startOfLine(text: string, pos: number) {
  return pos === 0 ? 0 : text.lastIndexOf('\n', pos - 1) + 1;
}

/** Exclusive line end without the separator. */
function endOfLine(text: string, pos: number) {
  const end = text.indexOf('\n', pos);
  return end < 0 ? text.length : end;
}

/** Split ambiguous matches at line boundaries without comparing every possible pair. */
function lineDiff(a: string, b: string): readonly Change[] {
  const deadline = Date.now() + limits.timeout;
  const changes = diff(a, b, limits);
  const result: Change[] = [];
  let start = 0;
  for (const [index, last] of changes.entries()) {
    // An unchanged newline separates independent groups of edits.
    const next = changes[index + 1];
    if (next && !a.slice(last.toA, next.fromA).includes('\n')) continue;
    const group = changes.slice(start, index + 1);
    const first = group[0] ?? last;
    start = index + 1;
    if (
      // A single edit can bridge two candidate lines only with matches on both ends.
      (first === last &&
        (first.fromA === 0 ||
          a[first.fromA - 1] === '\n' ||
          first.toA === a.length ||
          a[first.toA] === '\n')) ||
      (!a.slice(first.fromA, last.toA).includes('\n') &&
        !b.slice(first.fromB, last.toB).includes('\n')) ||
      Date.now() >= deadline
    ) {
      for (const change of group) result.push(change);
      continue;
    }
    const fromA = startOfLine(a, first.fromA);
    const fromB = startOfLine(b, first.fromB);
    const toA = endOfLine(a, last.toA);
    const toB = endOfLine(b, last.toB);
    const pairs: Pair[] = [];
    const bestA = new Map<number, Pair>();
    const bestB = new Map<number, Pair>();
    let x = fromA,
      y = fromB;
    // Unchanged runs are ordered on both sides, so their line pairs cannot cross.
    for (let j = 0; j <= group.length; j++) {
      const change = group[j];
      const end = change?.fromA ?? toA;
      const score = a.slice(x, end).replace(/\s/g, '').length;
      if (score) {
        const left = startOfLine(a, x);
        const right = startOfLine(b, y);
        let pair = pairs.at(-1);
        if (!pair || pair.a !== left || pair.b !== right) {
          pair = { a: left, b: right, score: 0 };
          pairs.push(pair);
        }
        pair.score += score;
        if (pair.score > (bestA.get(left)?.score ?? 0)) bestA.set(left, pair);
        if (pair.score > (bestB.get(right)?.score ?? 0)) bestB.set(right, pair);
      }
      if (change) {
        x = change.toA;
        y = change.toB;
      }
    }
    // Only mutual best matches get inline detail. Gaps remain whole-line changes.
    x = fromA;
    y = fromB;
    for (const pair of pairs) {
      if (bestA.get(pair.a) !== pair || bestB.get(pair.b) !== pair) continue;
      if (x !== fromA || y !== fromB) {
        x++;
        y++;
      }
      if (x !== pair.a || y !== pair.b) result.push(new Change(x, pair.a, y, pair.b));
      x = endOfLine(a, pair.a);
      y = endOfLine(b, pair.b);
      const timeout = deadline - Date.now();
      if (timeout <= 0) return changes;
      for (const c of diff(a.slice(pair.a, x), b.slice(pair.b, y), { ...limits, timeout })) {
        result.push(new Change(pair.a + c.fromA, pair.a + c.toA, pair.b + c.fromB, pair.b + c.toB));
      }
    }
    if (x !== toA || y !== toB) result.push(new Change(x, toA, y, toB));
  }
  return result;
}

/** Use identical line correspondence in split and unified editors. */
export const DIFF_CONFIG: DiffConfig = { override: lineDiff };
