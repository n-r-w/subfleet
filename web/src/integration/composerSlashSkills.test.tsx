import { EditorView } from '@codemirror/view';
import { act, fireEvent, screen, waitFor } from '@testing-library/react';
import { set } from 'idb-keyval';
import { describe, expect, it, vi } from 'vitest';
import { changed, controls, image, working } from '../test/composer';
import { browse, task } from '../test/shell';
import { chooseOption, connect, managed, peer, ready, typeText } from '../test/workbench';

describe('Managed composer', () => {
  it('filters commands at the caret and selects before executing, even for a colliding name', async () => {
    const sent: string[] = [];
    peer((path, body) => {
      if (path === 'tasks/orch-alpha') return Response.json({ ...managed, chat: working });
      if (body.operation_id) sent.push(path);
    });
    browse('/tasks/orch-alpha');
    await connect();
    const field = await screen.findByLabelText('Instruction');
    fireEvent.click(screen.getByLabelText('Add'));
    fireEvent.click(await screen.findByText('Commands'));
    await waitFor(() => expect(field.textContent).toBe('/'));
    expect(field).toHaveFocus();
    await waitFor(() =>
      expect(
        Array.from(document.querySelectorAll('.cm-tooltip-autocomplete .sf-command-name')).map(
          (el) => el.textContent?.trim(),
        ),
      ).toContain('/explain'),
    );
    const popup = document.querySelector('.cm-tooltip-autocomplete') as HTMLElement;
    expect(popup.textContent).not.toContain('reviewer');
    expect(popup.textContent).not.toContain('Subfleet');
    typeText(field, '/ne');
    await waitFor(() =>
      expect(
        Array.from(document.querySelectorAll('.cm-tooltip-autocomplete .sf-command-name')).map(
          (el) => el.textContent?.trim(),
        ),
      ).not.toContain('/explain'),
    );
    expect(document.querySelector('.cm-tooltip-autocomplete')?.textContent ?? '').not.toContain(
      'bad',
    );
    fireEvent.keyDown(field, { key: 'Enter' });
    await waitFor(() => expect(field.textContent).toBe('/new '));
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(sent).toHaveLength(0);
  });

  it('ranks slash commands by relevance and hides internal ACP source labels', async () => {
    peer((path) => {
      if (path === 'tasks/orch-alpha')
        return Response.json({
          ...managed,
          chat: {
            ...ready,
            controls: {
              ...controls,
              commands: [
                { name: '/llm-instructions', source: 'ACP' },
                { name: '/antigravity-guide', source: 'ACP' },
                { name: '/squirrel', source: 'ACP' },
                { name: '/ui-ux', source: 'ACP' },
              ],
            },
          },
        });
    });
    browse('/tasks/orch-alpha');
    await connect();
    const field = await screen.findByLabelText('Instruction');
    typeText(field, '/ui');

    await waitFor(() => {
      const names = Array.from(document.querySelectorAll('.sf-command-name')).map((el) =>
        el.textContent?.trim(),
      );
      expect(names).toEqual(['/ui-ux', '/squirrel', '/antigravity-guide', '/llm-instructions']);
    });
    const tooltip = document.querySelector('.cm-tooltip-autocomplete') as HTMLElement;
    expect(tooltip.textContent).not.toContain('ACP');
    expect(tooltip.textContent).not.toContain('Subfleet');
  });

  it.each([false, true])(
    'inserts a prompt skill with images and blocks removal: %s',
    async (removed) => {
      // Arrange a driver-defined token with a purpose.
      vi.stubGlobal(
        'URL',
        class extends URL {
          static createObjectURL() {
            return 'blob:skill';
          }
          static revokeObjectURL = vi.fn();
        },
      );
      let available = true;
      const sent: unknown[] = [];
      const skill = {
        name: '/review',
        kind: 'prompt_bound',
        description: 'Review changes',
        source: 'peer',
      };
      peer((path, body) => {
        if (path === 'tasks/orch-alpha')
          return Response.json({
            ...managed,
            chat: {
              ...ready,
              controls: {
                ...controls,
                can_queue: false,
                queue: [],
                commands: available ? [skill, ...controls.commands] : [],
              },
            },
          });
        if (body.operation_id) {
          sent.push(body);
          return Response.json({
            task_id: task.id,
            disposition: 'completed',
            operation_id: body.operation_id,
          });
        }
      });
      browse('/tasks/orch-alpha');
      await connect();
      const field = await screen.findByLabelText('Instruction');
      // Act through the unified palette and append a task and screenshot.
      typeText(field, '/');
      await screen.findByText('Review changes');
      expect(screen.getByText('Skills')).toBeVisible();
      expect(screen.getAllByText('Commands').length).toBeGreaterThan(0);
      fireEvent.keyDown(field, { key: 'Enter' });
      await waitFor(() => expect(field.textContent).toBe('/review '));
      expect(field.querySelector('.sf-skill-token')?.textContent).toBe('/review');
      typeText(field, '/review check');
      const file = new File([Uint8Array.of(137, 80, 78, 71, 13, 10, 26, 10)], 'a.png', {
        type: 'image/png',
      });
      fireEvent.paste(field, { clipboardData: { files: [file] } });
      const preview = await screen.findByRole('img', { name: 'Attachment 1' });
      Object.defineProperties(preview, {
        naturalWidth: { value: 10 },
        naturalHeight: { value: 10 },
      });
      fireEvent.load(preview);
      await waitFor(() => expect(screen.getByRole('button', { name: /Send ↵/ })).toBeEnabled());
      // Assert a removed entry cannot silently fall back to ordinary text.
      if (removed) {
        available = false;
        changed();
        await waitFor(() => expect(screen.getByRole('button', { name: /Send ↵/ })).toBeDisabled());
        expect(screen.getByRole('alert')).toHaveTextContent(/skill/i);
        fireEvent.keyDown(field, { key: 'Enter' });
        expect(sent).toHaveLength(0);
      } else {
        fireEvent.keyDown(field, { key: 'Enter' });
        await waitFor(() =>
          expect(sent[0]).toMatchObject({
            text: '/review check',
            binding: { kind: 'prompt_bound', token: '/review', epoch: 1, capability_revision: 4 },
          }),
        );
      }
    },
  );

  it.each(['ordinary', 'edited', 'stale command'])(
    'requires explicit selection of the same command text (draft: %s)',
    async (initial) => {
      // Arrange a draft written before the current command advertisement.
      let revision = 4;
      const sent: unknown[] = [];
      peer((path, body) => {
        if (path === 'tasks/orch-alpha')
          return Response.json({
            ...managed,
            chat: {
              ...ready,
              controls: {
                ...controls,
                can_queue: false,
                capability_revision: revision,
                commands: initial !== 'stale command' && revision === 4 ? [] : controls.commands,
                models: [{ model: `Model ${revision}`, thinking: [] }],
              },
            },
          });
        if (body.operation_id) {
          sent.push([path, body]);
          return Response.json({
            task_id: task.id,
            disposition: 'completed',
            operation_id: body.operation_id,
          });
        }
      });
      browse('/tasks/orch-alpha');
      await connect();
      const field = await screen.findByLabelText('Instruction');
      typeText(field, '/explain');
      if (initial === 'stale command') {
        await waitFor(() =>
          expect(
            document.querySelector('.cm-tooltip-autocomplete .sf-command-name')?.textContent,
          ).toBe('/explain'),
        );
        fireEvent.keyDown(field, { key: 'Escape' });
        await waitFor(() => expect(document.querySelector('.cm-tooltip-autocomplete')).toBeNull());
      }

      // Act: replace the advertisement without retyping the name.
      revision++;
      changed();
      const model = screen.getByRole('combobox', { name: 'Model' });
      fireEvent.mouseDown(model);
      await screen.findByRole('option', { name: 'Model 5' });
      fireEvent.keyDown(model, { key: 'Escape', keyCode: 27 });

      // Assert arrival alone cannot grant new command intent, even on an argument edit.
      if (initial === 'edited') {
        typeText(field, '/explain details');
        typeText(field, '/explain');
      }
      if (initial === 'stale command')
        expect(screen.getByRole('button', { name: /Run command/ })).toBeDisabled();
      else expect(screen.getByRole('button', { name: /Send/ })).toBeEnabled();

      // Act: explicitly pick the same text from the current palette.
      fireEvent.keyDown(field, { key: ' ', code: 'Space', ctrlKey: true });
      await waitFor(() =>
        expect(
          document.querySelector('.cm-tooltip-autocomplete .sf-command-name')?.textContent,
        ).toBe('/explain'),
      );
      fireEvent.keyDown(field, { key: 'Enter' });

      // Assert selection inserts a trailing space while binding the command; immediate submission trims it.
      expect(field.textContent).toBe('/explain ');
      expect(screen.getByRole('button', { name: /Run command/ })).toBeEnabled();
      expect(sent).toEqual([]);
      fireEvent.keyDown(field, { key: 'Enter' });
      await waitFor(() =>
        expect(sent).toEqual([
          [
            'tasks/orch-alpha/messages',
            expect.objectContaining({
              text: '/explain',
              command: '/explain',
              epoch: 1,
              capability_revision: 5,
            }),
          ],
        ]),
      );
    },
  );

  it.each(['ordinary', 'stale revision', 'different attachment'])(
    'recovers same-text command intent after an interrupted save (%s)',
    async (saved) => {
      // Arrange a pending selection handed off before its IndexedDB write committed.
      const sent: unknown[] = [];
      peer((path, body) => {
        if (path === 'tasks/orch-alpha')
          return Response.json({
            ...managed,
            chat: { ...ready, controls: { ...controls, can_queue: false, queue: [] } },
          });
        if (body.operation_id) {
          sent.push(body);
          return Response.json({
            task_id: task.id,
            operation_id: body.operation_id,
            disposition: 'completed',
          });
        }
      });
      const text = '/explain';
      const command = {
        command: text,
        epoch: ready.epoch,
        capability_revision: controls.capability_revision,
      };
      const previous =
        saved === 'stale revision' ? { ...command, capability_revision: 3 } : undefined;
      const images = saved === 'different attachment' ? [image] : [];
      const key = `workbench:${saved}`;
      sessionStorage.setItem('subfleet:tab', saved);
      await set(key, {
        drafts: { [task.id]: { text, command: previous, images } },
        pending: {},
        edits: {},
      });
      const parts = images.length ? ['other'] : [];
      sessionStorage.setItem(key, JSON.stringify([{ id: task.id, text, command, parts }]));

      // Act by reloading the same tab.
      browse('/tasks/orch-alpha');
      const field = await screen.findByLabelText('Instruction');
      await connect();

      // Assert recovery never executes the command or binds it to different attachments.
      expect(field.textContent).toBe(text);
      expect(sessionStorage.getItem(key)).toBeNull();
      expect(sent).toEqual([]);
      if (parts.length) {
        expect(screen.getByRole('button', { name: /Send/ })).toBeEnabled();
        return;
      }
      const run = screen.getByRole('button', { name: /Run command/ });
      expect(run).toBeEnabled();

      // Act on explicit submission and assert the selected capability is used.
      fireEvent.click(run);
      await waitFor(() => expect(sent).toEqual([expect.objectContaining({ text, ...command })]));
    },
  );

  // Verifies slash completion works only at document offset 0, omits local commands, and prepends from the Add menu.
  it('triggers slash skills only at offset 0, ignores mid-text/paths, and prepends via Add menu', async () => {
    // Arrange a chat with a prompt-bound skill and a standalone backend command.
    const skill = {
      name: '/review',
      kind: 'prompt_bound' as const,
      description: 'Review changes',
      source: 'peer',
    };
    const backendCmd = {
      name: '/explain',
      kind: 'standalone' as const,
      description: 'Explain output',
      source: 'peer',
    };
    peer((path) => {
      if (path === 'tasks/orch-alpha')
        return Response.json({
          ...managed,
          chat: {
            ...ready,
            controls: {
              ...controls,
              can_queue: false,
              queue: [],
              commands: [skill, backendCmd],
            },
          },
        });
    });
    browse('/tasks/orch-alpha');
    await connect();
    const field = await screen.findByLabelText('Instruction');
    const view = EditorView.findFromDOM(field);
    if (!view) throw Error('Expected composer editor');

    // Act: type paths, URLs, glued slashes, mid-sentence slashes, leading-whitespace slashes, and second slashes.
    for (const sample of [
      { text: 'docs/arch.md', anchor: 12 },
      { text: 'https://example.com', anchor: 8 },
      { text: '/word', anchor: 1 },
      { text: 'Please / now', anchor: 8 },
      { text: ' /', anchor: 2 },
      { text: '\n/', anchor: 2 },
      { text: '/review /', anchor: 9 },
      { text: '/usr/local', anchor: 10 },
    ]) {
      act(() =>
        view.dispatch({
          changes: { from: 0, to: view.state.doc.length, insert: sample.text },
          selection: { anchor: sample.anchor },
          userEvent: 'input.type',
        }),
      );
      await act(async () => {
        await new Promise((resolve) => setTimeout(resolve, 25));
      });
      // Assert no slash completion popup appears outside offset 0 or for paths, URLs, and glued tokens.
      expect(document.querySelector('.cm-tooltip-autocomplete')).toBeNull();
    }

    // Act: type a leading slash at offset 0 before existing text.
    act(() =>
      view.dispatch({
        changes: { from: 0, to: view.state.doc.length, insert: '/ now' },
        selection: { anchor: 1 },
        userEvent: 'input.type',
      }),
    );

    // Assert skills and backend commands appear without built-in /new, /workflow, or /stop.
    await screen.findByText('Review changes');
    const names = Array.from(
      document.querySelectorAll('.cm-tooltip-autocomplete .sf-command-name'),
    ).map((el) => el.textContent?.trim());
    expect(names).toEqual(['/review', '/explain']);
    expect(names).not.toContain('/new');
    expect(names).not.toContain('/workflow');
    expect(names).not.toContain('/stop');

    // Act: accept the highlighted skill using Tab before the existing space.
    const tabEvent = new KeyboardEvent('keydown', { key: 'Tab', bubbles: true, cancelable: true });
    fireEvent(field, tabEvent);

    // Assert Tab accepted the skill cleanly at offset 0 and advanced the caret past the existing space.
    expect(tabEvent.defaultPrevented).toBe(true);
    await waitFor(() => expect(field.textContent).toBe('/review now'));
    expect(view.state.selection.main.head).toBe('/review '.length);
    expect(field.querySelectorAll('.sf-skill-token')).toHaveLength(1);
    expect(screen.getByRole('button', { name: 'Send ↵' })).toBeEnabled();

    // Act: trigger Commands from the Add menu while ordinary text is already in the draft.
    typeText(field, 'Please check');
    fireEvent.click(screen.getByLabelText('Add'));
    fireEvent.click(await screen.findByText('Commands'));
    await screen.findByText('Review changes');
    fireEvent(field, new KeyboardEvent('keydown', { key: 'Tab', bubbles: true, cancelable: true }));

    // Assert Add -> Commands prepends the skill at offset 0 without duplicating spaces or dropping existing text.
    await waitFor(() => expect(view.state.doc.toString()).toBe('/review Please check'));
    expect(
      Array.from(field.querySelectorAll('.sf-skill-token')).map((el) => el.textContent),
    ).toEqual(['/review']);

    // Act: trigger Commands again while a leading slash token already exists at offset 0.
    act(() =>
      view.dispatch({
        changes: { from: 0, to: view.state.doc.length, insert: '/rev check' },
        selection: { anchor: 10 },
        userEvent: 'input.type',
      }),
    );
    fireEvent.click(screen.getByLabelText('Add'));
    fireEvent.click(await screen.findByText('Commands'));

    // Assert Add -> Commands reopens completion on the existing offset-0 token without inserting another slash.
    await screen.findByText('Review changes');
    expect(view.state.doc.toString()).toBe('/rev check');
    expect(view.state.selection.main.head).toBe(4);

    // Act: accept a leading skill on an empty line immediately before a newline.
    act(() =>
      view.dispatch({
        changes: { from: 0, to: view.state.doc.length, insert: '/\ncheck' },
        selection: { anchor: 1 },
        userEvent: 'input.type',
      }),
    );
    await screen.findByText('Review changes');
    fireEvent(field, new KeyboardEvent('keydown', { key: 'Tab', bubbles: true, cancelable: true }));

    // Assert a literal ASCII space separator is preserved before the newline.
    await waitFor(() => expect(view.state.doc.toString()).toBe('/review \ncheck'));
  });

  // Verifies Queue editing offers prompt-bound skills only at offset 0 and prepends via its Add menu while omitting standalone commands.
  it('accepts prompt-bound skills with Tab inside queued message editing', async () => {
    // Arrange a working chat with a queued message, one skill, and one standalone command.
    const skill = {
      name: '/review',
      kind: 'prompt_bound' as const,
      description: 'Review changes',
      source: 'peer',
    };
    const standalone = {
      name: '/explain',
      kind: 'standalone' as const,
      description: 'Explain output',
      source: 'peer',
    };
    let paused = false;
    peer((path, body) => {
      if (path === 'tasks/orch-alpha')
        return Response.json({
          ...managed,
          chat: {
            ...working,
            controls: {
              ...controls,
              paused,
              editing: paused,
              commands: [skill, standalone],
            },
          },
        });
      if (path.endsWith('/queue/pause')) {
        paused = true;
        return Response.json({
          task_id: task.id,
          disposition: 'completed',
          kind: 'pause',
          operation_id: body.operation_id,
        });
      }
    });
    browse('/tasks/orch-alpha');
    await connect();

    // Act: open the first queued message once recovery is ready, then type a mid-text slash.
    await waitFor(() => expect(screen.getAllByRole('button', { name: 'Edit' })[0]).toBeEnabled());
    fireEvent.click(screen.getAllByRole('button', { name: 'Edit' })[0] as HTMLElement);
    const edit = await screen.findByLabelText('Queued message');
    typeText(edit, 'Please /');
    await act(async () => {
      await new Promise((resolve) => setTimeout(resolve, 25));
    });
    expect(document.querySelector('.cm-tooltip-autocomplete')).toBeNull();

    // Act: trigger slash completion via the Add -> Skills menu on existing text.
    typeText(edit, 'Please');
    fireEvent.click(screen.getByRole('button', { name: 'Add to queued message' }));
    fireEvent.click(await screen.findByRole('menuitem', { name: 'Skills' }));

    // Assert only prompt-bound skills appear and Tab prepends the skill at offset 0 inside the queue editor.
    await screen.findByText('Review changes');
    const names = Array.from(
      document.querySelectorAll('.cm-tooltip-autocomplete .sf-command-name'),
    ).map((el) => el.textContent?.trim());
    expect(names).toEqual(['/review']);
    const tabEvent = new KeyboardEvent('keydown', { key: 'Tab', bubbles: true, cancelable: true });
    fireEvent(edit, tabEvent);
    expect(tabEvent.defaultPrevented).toBe(true);
    await waitFor(() => expect(edit.textContent).toBe('/review Please'));
    expect(
      Array.from(edit.querySelectorAll('.sf-skill-token')).map((el) => el.textContent),
    ).toEqual(['/review']);
  });

  // Verifies changing thinking level on an idle chat does not invalidate an already-bound leading skill.
  it('keeps a bound skill sendable after changing thinking level bumps capability_revision', async () => {
    // Arrange a ready chat advertising /deliver as a prompt-bound skill and selectable thinking levels.
    let current = {
      ...controls,
      can_queue: false,
      queue: [],
      capability_revision: 4,
      settings_revision: 1,
      effective: { model: 'gemini-4-neon', thinking: 'medium' },
      desired: undefined as { model: string; thinking: string } | undefined,
      pending: false,
      models: [{ model: 'gemini-4-neon', thinking: ['low', 'medium', 'high'], images: true }],
      commands: [
        {
          name: '/deliver',
          kind: 'prompt_bound' as const,
          description: 'Deliver issue',
          source: 'acp',
        },
      ],
    };
    const sent: Array<[string, Record<string, unknown>]> = [];
    peer((path, body) => {
      if (path === 'tasks/orch-alpha') {
        return Response.json({ ...managed, chat: { ...ready, controls: current } });
      }
      if (path === 'tasks/orch-alpha/settings' && body.operation_id) {
        sent.push([path, body]);
        current = {
          ...current,
          capability_revision: current.capability_revision + 1,
          settings_revision: current.settings_revision + 1,
          effective: { model: String(body.model), thinking: String(body.thinking) },
          desired: { model: String(body.model), thinking: String(body.thinking) },
          pending: false,
        };
        return Response.json({
          task_id: task.id,
          disposition: 'completed',
          operation_id: body.operation_id,
        });
      }
      if (path === 'tasks/orch-alpha/messages' && body.operation_id) {
        sent.push([path, body]);
        return Response.json({
          task_id: task.id,
          disposition: 'completed',
          operation_id: body.operation_id,
        });
      }
    });
    browse('/tasks/orch-alpha');
    await connect();
    const field = await screen.findByLabelText('Instruction');

    // Act: type a skill invocation, then change the thinking level so capability_revision increments.
    typeText(field, '/deliver HREDF-6412');
    await waitFor(() => expect(screen.getByRole('button', { name: 'Send ↵' })).toBeEnabled());
    await chooseOption('Thinking', 'high');
    await waitFor(() => expect(sent).toHaveLength(1));
    expect(sent[0]).toEqual([
      'tasks/orch-alpha/settings',
      expect.objectContaining({ model: 'gemini-4-neon', thinking: 'high' }),
    ]);
    changed();
    await waitFor(() =>
      expect(screen.getByText('high', { selector: '.ant-select-content' })).toBeVisible(),
    );

    // Assert: no stale-skill alert appears and sending the message succeeds with its skill binding.
    expect(screen.queryByRole('alert')).toBeNull();
    const sendButton = screen.getByRole('button', { name: 'Send ↵' });
    expect(sendButton).toBeEnabled();
    fireEvent.click(sendButton);
    await waitFor(() => expect(sent).toHaveLength(2));
    expect(sent[1]).toEqual([
      'tasks/orch-alpha/messages',
      expect.objectContaining({
        text: '/deliver HREDF-6412',
        binding: expect.objectContaining({
          token: '/deliver',
          kind: 'prompt_bound',
        }),
      }),
    ]);
  });

  // Verifies editing a queued skill after capability_revision advances does not show a false stale-skill error.
  it('allows editing a queued skill message after capability_revision advances', async () => {
    // Arrange a working chat whose queued skill was bound at revision 4 while current capabilities are at revision 5.
    const skill = {
      name: '/deliver',
      kind: 'prompt_bound' as const,
      description: 'Deliver issue',
      source: 'acp',
    };
    let paused = false;
    peer((path, body) => {
      if (path === 'tasks/orch-alpha') {
        return Response.json({
          ...managed,
          chat: {
            ...working,
            controls: {
              ...controls,
              capability_revision: 5,
              paused,
              editing: paused,
              commands: [skill],
              queue: [
                {
                  id: 1,
                  revision: 1,
                  text: '/deliver HREDF-6412',
                  images: [],
                  binding: {
                    token: '/deliver',
                    kind: 'prompt_bound',
                    epoch: 1,
                    capability_revision: 4,
                  },
                },
              ],
            },
          },
        });
      }
      if (path.endsWith('/queue/pause')) {
        paused = true;
        return Response.json({
          task_id: task.id,
          disposition: 'completed',
          kind: 'pause',
          operation_id: body.operation_id,
        });
      }
    });
    browse('/tasks/orch-alpha');
    await connect();

    // Act: open the queued skill message once the recovery journal enables queue actions.
    const edit = screen.getByRole('button', { name: 'Edit' });
    await waitFor(() => expect(edit).toBeEnabled());
    fireEvent.click(edit);
    await screen.findByLabelText('Queued message');

    // Assert: no stale-skill alert appears and Save remains enabled.
    expect(screen.queryByRole('alert')).toBeNull();
    expect(screen.getByRole('button', { name: 'Save ↵' })).toBeEnabled();
  });
});
