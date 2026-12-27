import type { Chat, Controls } from '../../api/types';
import type { Draft } from '../../state/useWorkbench';

function isWordBoundary(orig: string, pos: number): boolean {
  if (pos === 0) return true;
  const prev = orig[pos - 1] ?? '';
  const cur = orig[pos] ?? '';
  if (prev === ':' || prev === '-' || prev === '_' || prev === '.' || prev === '/' || prev === ' ')
    return true;
  return cur >= 'A' && cur <= 'Z' && !(prev >= 'A' && prev <= 'Z');
}

function wordBoundaryMatch(orig: string, lower: string, q: string): number {
  let offset = 0;
  while (offset <= lower.length - q.length) {
    const idx = lower.indexOf(q, offset);
    if (idx < 0) return -1;
    if (isWordBoundary(orig, idx)) return idx;
    offset = idx + 1;
  }
  return -1;
}

function fuzzyScore(orig: string, lower: string, q: string): number | null {
  if (q.length > lower.length) return null;
  let score = 0;
  let qi = 0;
  let prev = -2;
  let inGap = false;
  for (let i = 0; i < lower.length && qi < q.length; i++) {
    if (lower[i] !== q[qi]) {
      if (prev >= 0) {
        score -= inGap ? 1 : 3;
        inGap = true;
      }
      continue;
    }
    score += 1;
    if (i === 0) score += 10;
    else if (i === prev + 1) score += 6;
    else if (isWordBoundary(orig, i)) score += 8;
    prev = i;
    inGap = false;
    qi++;
  }
  return qi === q.length ? score : null;
}

export function rankCommands<T extends { name: string }>(commands: T[], query: string): T[] {
  const q = query.replace(/^\/+/, '').trim().toLowerCase();
  if (!q) {
    return [...commands].sort((a, b) => a.name.toLowerCase().localeCompare(b.name.toLowerCase()));
  }
  const scored: { cmd: T; tier: number; primary: number; len: number; key: string }[] = [];
  for (const cmd of commands) {
    const orig = cmd.name.replace(/^\/+/, '');
    const lower = orig.toLowerCase();
    let tier = -1;
    let primary = 0;
    if (lower === q) {
      tier = 0;
    } else if (lower.startsWith(q)) {
      tier = 1;
    } else {
      const wb = wordBoundaryMatch(orig, lower, q);
      if (wb >= 0) {
        tier = 2;
        primary = wb;
      } else {
        const sub = lower.indexOf(q);
        if (sub >= 0) {
          tier = 3;
          primary = sub;
        } else if (q.length >= 2) {
          const fuzzy = fuzzyScore(orig, lower, q);
          if (fuzzy !== null) {
            tier = 4;
            primary = -fuzzy;
          }
        }
      }
    }
    if (tier >= 0) {
      scored.push({ cmd, tier, primary, len: lower.length, key: lower });
    }
  }
  scored.sort(
    (a, b) =>
      a.tier - b.tier || a.primary - b.primary || a.len - b.len || a.key.localeCompare(b.key),
  );
  return scored.map((entry) => entry.cmd);
}

// Extracts the slash token at offset 0; leading whitespace or non-slash text yields an empty string.
export function leadingToken(text: string): string {
  if (!text.startsWith('/')) return '';
  return text.split(/\s+/, 1)[0] ?? '';
}

// The reserved Workbench command and its slash-menu entry.
const compactCommand = '/compact';
export const compactCommandOption = {
  name: compactCommand,
  kind: 'standalone',
  source: 'subfleet',
  description: 'Compact conversation context',
} satisfies Controls['commands'][number];

// Reserve compaction even when the editor does not recognize it as a menu command.
export function hasCompactPrefix(text: string): boolean {
  return leadingToken(text.trimStart()).toLowerCase() === compactCommand;
}

// Bind the leading token at offset 0 once. Editing arguments must not adopt a newer advertisement.
export function commandIntent(
  draft: Draft,
  text: string,
  chat: Chat | undefined,
  picked?: boolean,
): Draft['command'] {
  const command = leadingToken(text);
  if (!command) return;
  if (!picked && command === leadingToken(draft.text)) return draft.command;
  const entry = chat?.controls?.commands.find((c) => c.name === command);
  if (!entry || !chat?.controls) return;
  return {
    command,
    epoch: chat.epoch,
    capability_revision: chat.controls.capability_revision,
    ...(entry.kind === 'prompt_bound' ? { kind: entry.kind } : {}),
  };
}

// Preserve the original session guards in the request while the bound token still leads at offset 0.
export function promptBinding({ text, command }: Draft) {
  if (command?.kind !== 'prompt_bound' || leadingToken(text) !== command.command) return;
  return {
    token: command.command,
    kind: command.kind,
    epoch: command.epoch,
    capability_revision: command.capability_revision,
  };
}

// A leading skill invocation must still refer to the originally selected catalog.
export function skillIssue(draft: Draft, chat: Chat) {
  const binding = promptBinding(draft);
  if (!binding) return;
  if (draft.command?.restoring)
    return `This session hasn't confirmed ${binding.token} as a skill. Wait for it to appear or remove it.`;
  if (
    binding.epoch !== chat.epoch ||
    binding.capability_revision !== chat.controls?.capability_revision ||
    !chat.controls.commands.some((c) => c.name === binding.token && c.kind === binding.kind)
  )
    return 'Skill changed or unavailable. Select it again or remove it.';
}
