import { describe, expect, it } from 'vitest';
import { commandHint, rankCommands } from './commands';

describe('slash command ranking and hints', () => {
  it('ranks exact, prefix, word-boundary, and contiguous substring matches ahead of fuzzy hits', () => {
    const commands = [
      { name: '/llm-instructions', source: 'ACP' },
      { name: '/agy-customizations', source: 'ACP' },
      { name: '/antigravity-guide', source: 'ACP' },
      { name: '/squirrel', source: 'ACP' },
      { name: '/ui-ux', source: 'ACP' },
      { name: '/readme', source: 'ACP' },
    ];

    expect(rankCommands(commands, 'ui').map((c) => c.name)).toEqual([
      '/ui-ux',
      '/squirrel',
      '/antigravity-guide',
      '/llm-instructions',
      '/agy-customizations',
    ]);
  });

  it('orders exact match first and keeps built-in commands first on empty query', () => {
    const commands = [
      { name: '/zebra', source: 'ACP' },
      { name: '/workflow', source: 'Subfleet' },
      { name: '/new', source: 'Subfleet' },
      { name: '/alpha', source: 'ACP' },
      { name: '/stop', source: 'Subfleet' },
      { name: '/new-extra', source: 'ACP' },
    ];

    expect(rankCommands(commands, '').map((c) => c.name)).toEqual([
      '/new',
      '/workflow',
      '/stop',
      '/alpha',
      '/new-extra',
      '/zebra',
    ]);
    expect(rankCommands(commands, 'new').map((c) => c.name)).toEqual(['/new', '/new-extra']);
    expect(commandHint('/new')).toBe('New chat');
    expect(commandHint('/workflow')).toBe('Choose workflow');
    expect(commandHint('/stop')).toBe('Stop');
    expect(commandHint('/alpha')).toBeUndefined();
  });
});
