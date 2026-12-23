import { describe, expect, it } from 'vitest';
import { rankCommands } from './commands';

describe('slash command ranking', () => {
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

  it('ranks names at a driver-defined separator above embedded matches', () => {
    // Arrange two skills whose full tokens both contain the query.
    const options = [
      { name: '/tool:ongoing', kind: 'prompt_bound' },
      { name: '/tool:go-review', kind: 'prompt_bound' },
    ];
    // Act and assert the name boundary wins without assuming a provider prefix.
    expect(rankCommands(options, 'go')).toEqual([options[1], options[0]]);
  });

  it('orders exact match first and sorts alphabetically on empty query', () => {
    // Arrange advertised commands in unsorted order.
    const commands = [
      { name: '/zebra', source: 'ACP' },
      { name: '/alpha', source: 'ACP' },
      { name: '/new', source: 'ACP' },
      { name: '/new-extra', source: 'ACP' },
    ];

    // Act and assert alphabetical order on empty query and exact match first on query.
    expect(rankCommands(commands, '').map((c) => c.name)).toEqual([
      '/alpha',
      '/new',
      '/new-extra',
      '/zebra',
    ]);
    expect(rankCommands(commands, 'new').map((c) => c.name)).toEqual(['/new', '/new-extra']);
  });
});
