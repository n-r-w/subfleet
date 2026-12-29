import { describe, expect, it } from 'vitest';
import type { Chat } from '../../api/types';
import type { Draft } from '../../state/useWorkbench';
import { commandIntent, promptBinding, rankCommands, skillIssue } from './commands';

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

describe('command binding and skill validation', () => {
  const chat = {
    epoch: 2,
    controls: {
      capability_revision: 7,
      commands: [
        { name: '/check-instructions', kind: 'prompt_bound', source: 'acp', description: '' },
        { name: '/explain', kind: 'standalone', source: 'pi', description: '' },
      ],
    },
  } as unknown as Chat;

  // Verifies inserting leading whitespace before an already-bound skill drops the binding with no blocking error.
  it('clears skill binding without error when leading space or newline is added before it', () => {
    // Arrange a draft with a bound prompt-bound skill at offset 0.
    const initial: Draft = {
      text: '/check-instructions ',
      images: [],
      command: {
        command: '/check-instructions',
        kind: 'prompt_bound',
        epoch: 2,
        capability_revision: 7,
      },
    };

    // Act: prepend a space or newline before the leading skill.
    for (const nextText of [' /check-instructions ', '\n/check-instructions ']) {
      const nextCommand = commandIntent(initial, nextText, chat);
      const nextDraft: Draft = { ...initial, text: nextText, command: nextCommand };

      // Assert the offset-0 binding clears and no blocking skill issue is raised.
      expect(nextCommand).toBeUndefined();
      expect(promptBinding(nextDraft)).toBeUndefined();
      expect(skillIssue(nextDraft, chat)).toBeUndefined();
    }
  });

  // Verifies a persisted draft whose stored binding no longer sits at offset 0 never blocks submission.
  it('ignores stale offset-0 binding metadata when restored text has leading whitespace', () => {
    // Arrange a restored draft carrying a leading space alongside legacy binding metadata.
    const restored: Draft = {
      text: ' /check-instructions',
      images: [],
      command: {
        command: '/check-instructions',
        kind: 'prompt_bound',
        epoch: 2,
        capability_revision: 7,
      },
    };

    // Act and assert binding helpers treat it as unbound prose with no alert.
    expect(promptBinding(restored)).toBeUndefined();
    expect(skillIssue(restored, chat)).toBeUndefined();
  });

  // Verifies standalone commands bind only at offset 0 so leading whitespace stays ordinary prose.
  it('binds standalone commands only at offset 0', () => {
    // Arrange an empty draft and a draft already bound to a standalone command.
    const empty: Draft = { text: '', images: [] };
    const bound: Draft = {
      text: '/explain ',
      images: [],
      command: { command: '/explain', epoch: 2, capability_revision: 7 },
    };

    // Act and assert offset 0 binds while leading whitespace stays unbound or clears the binding.
    expect(commandIntent(empty, '/explain', chat)).toEqual({
      command: '/explain',
      epoch: 2,
      capability_revision: 7,
    });
    expect(commandIntent(empty, ' /explain', chat)).toBeUndefined();
    expect(commandIntent(bound, ' /explain ', chat)).toBeUndefined();
    expect(commandIntent(bound, '\n/explain ', chat)).toBeUndefined();
  });

  // Verifies rotating capability_revision or epoch without removing the skill keeps the draft sendable.
  it('keeps skill binding valid across capability revision and epoch updates when skill remains available', () => {
    // Arrange a draft bound to an earlier capability revision and epoch.
    const draft: Draft = {
      text: '/check-instructions HREDF-6412',
      images: [],
      command: {
        command: '/check-instructions',
        kind: 'prompt_bound',
        epoch: 2,
        capability_revision: 7,
      },
    };
    const afterSettings = {
      ...chat,
      controls: { ...chat.controls, capability_revision: 8 },
    } as unknown as Chat;
    const afterReopen = {
      ...chat,
      epoch: 3,
      controls: { ...chat.controls, capability_revision: 1 },
    } as unknown as Chat;

    // Act and assert unchanged prompt-bound skills remain valid across non-catalog updates.
    expect(skillIssue(draft, afterSettings)).toBeUndefined();
    expect(skillIssue(draft, afterReopen)).toBeUndefined();
  });

  // Verifies removing a bound skill or changing its kind still blocks submission.
  it('reports an issue when a bound skill disappears or changes kind', () => {
    // Arrange a draft with a bound prompt-bound skill.
    const draft: Draft = {
      text: '/check-instructions HREDF-6412',
      images: [],
      command: {
        command: '/check-instructions',
        kind: 'prompt_bound',
        epoch: 2,
        capability_revision: 7,
      },
    };
    const removed = {
      ...chat,
      controls: { ...chat.controls, commands: [] },
    } as unknown as Chat;
    const standalone = {
      ...chat,
      controls: {
        ...chat.controls,
        commands: [
          { name: '/check-instructions', kind: 'standalone', source: 'acp', description: '' },
        ],
      },
    } as unknown as Chat;
    const withoutControls = { epoch: 2 } as unknown as Chat;

    // Act and assert missing or re-typed skills remain blocked.
    expect(skillIssue(draft, removed)).toBeTruthy();
    expect(skillIssue(draft, standalone)).toBeTruthy();
    expect(skillIssue(draft, withoutControls)).toBeTruthy();
  });
});
