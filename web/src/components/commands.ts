import type { Chat } from '../api/types';
import type { Draft } from '../state/useWorkbench';

const local = ['/new', '/workflow', '/stop'];

export function localCommand(text: string) {
  const name = text.trim();
  return local.includes(name) ? name : undefined;
}

export function palette(commands: NonNullable<Chat['controls']>['commands'] = []) {
  return [
    ...local.filter((name) => name !== '/stop').map((name) => ({ name, source: 'Subfleet' })),
    ...commands.filter((c) => !local.includes(c.name)),
  ];
}

export function commandIntent(draft: Draft, text: string, chat: Chat) {
  const command = text.trim().split(/\s+/)[0];
  if (command === draft.command?.command) return draft.command;
  const controls = chat.controls;
  if (!command || local.includes(command) || !controls?.commands.some((c) => c.name === command))
    return;
  return { command, epoch: chat.epoch, capability_revision: controls.capability_revision };
}
