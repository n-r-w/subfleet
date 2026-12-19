import type { TranscriptFileLink } from '../api/types';

// Mirror the daemon's token boundaries; only the daemon decides which paths are eligible.
export function* fileTokens(text: string, targets: Map<string, TranscriptFileLink>) {
  for (const match of text.matchAll(/[^\s\u0085<>'"`]+/g)) {
    const field = match[0];
    const uri = /(?<![A-Za-z0-9+.-])file:\/\//i.exec(field);
    const offset = uri?.index ?? field.match(/^\(+/)?.[0].length ?? 0;
    let token = field.slice(offset).replace(/[.,;!?:]+$/, '');
    if (token.endsWith(')')) {
      let extra = (token.match(/\)/g)?.length ?? 0) - (token.match(/\(/g)?.length ?? 0);
      while (extra > 0 && token.endsWith(')')) {
        token = token.slice(0, -1).replace(/[.,;!?:]+$/, '');
        extra--;
      }
    }
    if (uri && field[offset - 1] === '[') token = token.replace(/\]$/, '');
    const link =
      targets.get(token) ?? targets.get(token.replace(/((?::\d+|#L\d+))[–—](?=L?\d+$)/, '$1-'));
    if (link) yield { link, start: match.index + offset, length: token.length };
  }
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
