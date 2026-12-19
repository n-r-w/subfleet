import type { Chat } from '../api/types';
import type { Draft } from '../state/useWorkbench';

const local = ['/new', '/workflow', '/stop'];

export function localCommand(text: string) {
  const name = text.trim();
  return local.includes(name) ? name : undefined;
}

export function palette(commands: NonNullable<Chat['controls']>['commands'] = []) {
  return [
    ...local.map((name) => ({ name, source: 'Subfleet' })),
    ...commands.filter((c) => !local.includes(c.name)),
  ];
}

const firstWord = (text: string) => text.trimStart().split(/\s+/, 1)[0];

export function commandIntent(draft: Draft, text: string, chat: Chat, picked?: boolean) {
  const command = firstWord(text);
  // Editing arguments must not adopt a newer advertisement for the same name.
  if (!picked && command === firstWord(draft.text)) return draft.command;
  const controls = chat.controls;
  if (!command || local.includes(command) || !controls?.commands.some((c) => c.name === command))
    return;
  return { command, epoch: chat.epoch, capability_revision: controls.capability_revision };
}
