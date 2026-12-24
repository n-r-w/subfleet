import { EditorView } from '@codemirror/view';
import { act, fireEvent, screen, waitFor } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import { changed, controls } from '../test/composer';
import { browse, task } from '../test/shell';
import { connect, managed, peer, ready, typeText } from '../test/workbench';

describe('Managed composer', () => {
  it('inserts a host file at the mention without submitting or invoking slash commands', async () => {
    const sent: string[] = [];
    peer((path, body) => {
      if (path === 'tasks/orch-alpha/mentions?q=src%2Fi')
        return Response.json({ paths: ['src/invoice.ts'], truncated: true });
      if (body.operation_id) sent.push(path);
    });
    browse('/tasks/orch-alpha');
    await connect();
    const field = await screen.findByLabelText('Instruction');
    typeText(field, 'Read ');
    fireEvent.click(screen.getByLabelText('Add'));
    fireEvent.click(await screen.findByText('Mention file'));
    await waitFor(() => expect(field.textContent).toBe('Read @'));
    typeText(field, 'Read @src/i');
    await screen.findByText('src/invoice.ts');
    expect(screen.getByText(/more matches/i)).toBeVisible();
    fireEvent.keyDown(field, { key: 'Enter' });
    await waitFor(() => expect(field.textContent).toBe('Read src/invoice.ts '));
    expect(sent).toEqual([]);
  });

  it('renders directory and file mention rows with icons, parent paths, highlights, and trailing slash insertion', async () => {
    peer((path) => {
      if (path === 'tasks/orch-alpha/mentions?q=issues')
        return Response.json({
          paths: ['docs/specs/issues/', 'docs/specs/issues/issues.md'],
          truncated: true,
        });
    });
    browse('/tasks/orch-alpha');
    await connect();
    const field = await screen.findByLabelText('Instruction');
    typeText(field, 'See @issues');

    // Assert structured folder and file options, section hint, and highlight marks appear.
    expect(await screen.findByText('More matches · keep typing')).toBeVisible();
    const folderIcon = document.querySelector('.sf-mention-icon[data-kind="folder"]');
    const fileIcon = document.querySelector('.sf-mention-icon[data-kind="file"]');
    expect(folderIcon).not.toBeNull();
    expect(fileIcon).not.toBeNull();
    expect(document.querySelectorAll('mark.sf-mention-match').length).toBeGreaterThanOrEqual(2);
    expect(screen.getByText('docs/specs')).toBeVisible();

    // Act: accept the top ranked directory match and confirm trailing slash and space are preserved.
    fireEvent.keyDown(field, { key: 'Enter' });
    await waitFor(() => expect(field.textContent).toBe('See docs/specs/issues/ '));
  });

  // Verifies Tab ignores pending file lookups without a popup and accepts active @ file mentions.
  it('accepts @ file mentions with Tab and leaves Tab alone when completion is closed or pending', async () => {
    // Arrange a controllable mention response so pending state can be verified before the popup opens.
    let resolveMentions!: (response: Response) => void;
    peer((path) => {
      if (path === 'tasks/orch-alpha/mentions?q=src')
        return new Promise<Response>((resolve) => {
          resolveMentions = resolve;
        });
    });
    browse('/tasks/orch-alpha');
    await connect();
    const field = await screen.findByLabelText('Instruction');

    // Act: press Tab when no completion popup is active.
    const closedTab = new KeyboardEvent('keydown', { key: 'Tab', bubbles: true, cancelable: true });
    fireEvent(field, closedTab);
    // Assert default focus traversal is not blocked.
    expect(closedTab.defaultPrevented).toBe(false);

    // Act: trigger @ mention and press Tab while the lookup is still pending.
    typeText(field, 'Inspect @src');
    await waitFor(() => expect(resolveMentions).toBeDefined());
    const pendingTab = new KeyboardEvent('keydown', {
      key: 'Tab',
      bubbles: true,
      cancelable: true,
    });
    fireEvent(field, pendingTab);
    // Assert Tab is not swallowed before a completion menu is actually visible.
    expect(pendingTab.defaultPrevented).toBe(false);

    // Act: resolve the mention list and accept with Tab.
    resolveMentions(Response.json({ paths: ['src/app.ts'], truncated: false }));
    await screen.findByText('app.ts');
    const openTab = new KeyboardEvent('keydown', { key: 'Tab', bubbles: true, cancelable: true });
    fireEvent(field, openTab);

    // Assert Tab inserts the selected path with a trailing space and prevents focus jump.
    expect(openTab.defaultPrevented).toBe(true);
    await waitFor(() => expect(field.textContent).toBe('Inspect src/app.ts '));
  });

  // Verifies standalone commands and @ mentions append one trailing space or advance past an existing space without duplicating it.
  it('appends or advances past a trailing space for standalone commands and @ mentions', async () => {
    // Arrange an idle managed chat with a standalone command and workspace file/directory mentions.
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
              queue: [],
              commands: [
                {
                  name: '/explain',
                  kind: 'standalone',
                  description: 'Explain output',
                  source: 'peer',
                },
              ],
            },
          },
        });
      if (path === 'tasks/orch-alpha/mentions?q=src')
        return Response.json({ paths: ['src/app.ts'], truncated: false });
      if (path === 'tasks/orch-alpha/mentions?q=issues')
        return Response.json({ paths: ['docs/specs/issues/'], truncated: false });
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
    const view = EditorView.findFromDOM(field);
    if (!view) throw Error('Expected composer editor');

    // Act: select a standalone command at the end of the draft, append arguments at the caret, and submit.
    typeText(field, '/ex');
    await screen.findByText('Explain output');
    fireEvent.keyDown(field, { key: 'Enter' });
    await waitFor(() => expect(view.state.doc.toString()).toBe('/explain '));
    expect(view.state.selection.main.head).toBe('/explain '.length);
    act(() =>
      view.dispatch({
        changes: { from: view.state.selection.main.head, insert: 'details' },
        selection: { anchor: view.state.selection.main.head + 'details'.length },
        userEvent: 'input.type',
      }),
    );
    fireEvent.keyDown(field, { key: 'Enter' });

    // Assert continued typing stays separated from the command and submits with arguments intact.
    await waitFor(() =>
      expect(sent[0]).toMatchObject({
        text: '/explain details',
        command: '/explain',
        epoch: 1,
        capability_revision: 4,
      }),
    );

    // Act: select a standalone command immediately before an existing space (leading and mid-sentence) and before a newline.
    for (const sample of [
      { input: '/ details', anchor: 1, wantDoc: '/explain details', wantHead: '/explain '.length },
      {
        input: 'Please / now',
        anchor: 8,
        wantDoc: 'Please /explain now',
        wantHead: 'Please /explain '.length,
      },
      { input: '/\ncheck', anchor: 1, wantDoc: '/explain \ncheck', wantHead: '/explain '.length },
    ]) {
      act(() =>
        view.dispatch({
          changes: { from: 0, to: view.state.doc.length, insert: sample.input },
          selection: { anchor: sample.anchor },
          userEvent: 'input.type',
        }),
      );
      await screen.findByText('Explain output');
      fireEvent.keyDown(field, { key: 'Enter' });

      // Assert the existing space is reused without duplication while newlines still get a literal space.
      await waitFor(() => expect(view.state.doc.toString()).toBe(sample.wantDoc));
      expect(view.state.selection.main.head).toBe(sample.wantHead);
    }

    // Act: accept file and directory @ mentions when an existing space already follows the trigger.
    for (const sample of [
      {
        input: 'Check @src now',
        anchor: 10,
        option: 'src/app.ts',
        wantDoc: 'Check src/app.ts now',
        wantHead: 'Check src/app.ts '.length,
      },
      {
        input: 'Check @issues now',
        anchor: 13,
        option: 'docs/specs/issues/',
        wantDoc: 'Check docs/specs/issues/ now',
        wantHead: 'Check docs/specs/issues/ '.length,
      },
    ]) {
      act(() =>
        view.dispatch({
          changes: { from: 0, to: view.state.doc.length, insert: sample.input },
          selection: { anchor: sample.anchor },
          userEvent: 'input.type',
        }),
      );
      await screen.findByText(sample.option);
      fireEvent.keyDown(field, { key: 'Enter' });

      // Assert the caret advances past the existing space without inserting a duplicate space.
      await waitFor(() => expect(view.state.doc.toString()).toBe(sample.wantDoc));
      expect(view.state.selection.main.head).toBe(sample.wantHead);
    }
  });

  // Verifies leading whitespace before a bound skill clears the binding without error, tokens highlight consistently across the draft and async command loads, and @ ignores embedded email tokens.
  it('handles leading whitespace, multi-token highlights, async command updates, and @ word boundaries', async () => {
    // Arrange a chat whose command catalog starts empty and then loads one skill and one standalone command.
    let commandsLoaded = false;
    let mentionQueries: string[] = [];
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
              commands: commandsLoaded
                ? [
                    {
                      name: '/check-instructions',
                      kind: 'prompt_bound',
                      description: 'Check instructions',
                      source: 'acp',
                    },
                    {
                      name: '/explain',
                      kind: 'standalone',
                      description: 'Explain output',
                      source: 'peer',
                    },
                  ]
                : [],
            },
          },
        });
      if (path.startsWith('tasks/orch-alpha/mentions?')) {
        mentionQueries.push(path);
        return Response.json({ paths: ['src/app.ts'], truncated: false });
      }
    });
    browse('/tasks/orch-alpha');
    await connect();
    const field = await screen.findByLabelText('Instruction');
    const view = EditorView.findFromDOM(field);
    if (!view) throw Error('Expected composer editor');

    // Act: type a repeated skill before the command catalog arrives, then deliver the catalog asynchronously.
    typeText(field, '/check-instructions /check-instructions');
    expect(field.querySelectorAll('.sf-skill-token')).toHaveLength(0);
    commandsLoaded = true;
    changed();

    // Assert both repeated skill tokens highlight immediately upon catalog arrival without further editing.
    await waitFor(() =>
      expect(
        Array.from(field.querySelectorAll('.sf-skill-token')).map((el) => el.textContent),
      ).toEqual(['/check-instructions', '/check-instructions']),
    );

    // Act: bind a leading skill and then prepend a leading space and a newline before it.
    typeText(field, '/check-instructions ');
    await waitFor(() =>
      expect(
        Array.from(field.querySelectorAll('.sf-skill-token')).map((el) => el.textContent),
      ).toEqual(['/check-instructions']),
    );
    for (const prefix of [' ', '\n']) {
      act(() =>
        view.dispatch({
          changes: { from: 0, to: view.state.doc.length, insert: `${prefix}/check-instructions` },
          selection: { anchor: prefix.length },
          userEvent: 'input.type',
        }),
      );
      // Assert no blocking alert appears, Send remains enabled, and the skill stays highlighted.
      await waitFor(() => expect(view.state.doc.toString()).toBe(`${prefix}/check-instructions`));
      expect(screen.queryByRole('alert')).toBeNull();
      expect(screen.getByRole('button', { name: 'Send ↵' })).toBeEnabled();
      expect(
        Array.from(field.querySelectorAll('.sf-skill-token')).map((el) => el.textContent),
      ).toEqual(['/check-instructions']);
    }

    // Act: verify standalone commands highlight only at offset 0 and unbind when preceded by whitespace.
    typeText(field, '/explain details');
    await waitFor(() =>
      expect(
        Array.from(field.querySelectorAll('.sf-skill-token')).map((el) => el.textContent),
      ).toEqual(['/explain']),
    );
    expect(screen.getByRole('button', { name: 'Run command ↵' })).toBeEnabled();

    typeText(field, ' /explain details');
    await waitFor(() => expect(field.querySelectorAll('.sf-skill-token')).toHaveLength(0));
    expect(screen.getByRole('button', { name: 'Send ↵' })).toBeEnabled();

    typeText(field, 'Please /explain and https://example.com/check-instructions');
    await waitFor(() => expect(field.querySelectorAll('.sf-skill-token')).toHaveLength(0));

    // Act: type an email address and a mid-word @ token.
    mentionQueries = [];
    for (const sample of [
      { text: 'user@example.com', anchor: 16 },
      { text: 'Check @src/app.ts', anchor: 10 },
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
      // Assert embedded @ tokens do not trigger file mention lookups or popups.
      expect(document.querySelector('.cm-tooltip-autocomplete')).toBeNull();
      expect(mentionQueries).toEqual([]);
    }
  });
});
