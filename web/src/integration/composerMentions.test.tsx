import { completionStatus } from '@codemirror/autocomplete';
import { EditorView } from '@codemirror/view';
import { act, fireEvent, screen, waitFor, within } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import type { MentionItem } from '../api/types';
import draftEditorStyles from '../components/composer/DraftEditor.module.css';
import { changed, controls, invoiceMention, mentionResults } from '../test/composer';
import { browse, task } from '../test/shell';
import { connect, managed, peer, ready, typeText } from '../test/workbench';

// A project file and directory shared by workspace search cases.
const app: MentionItem = {
  kind: 'file',
  abs_path: '/actual/src/app.ts',
  name: 'app.ts',
  parent: 'src',
};
const issues: MentionItem = {
  kind: 'dir',
  abs_path: '/actual/docs/specs/issues',
  name: 'issues',
  parent: 'docs/specs',
  nav_path: 'docs/specs/issues/',
};

describe('Managed composer', () => {
  // The attachment menu starts a workspace search whose selection only edits the draft.
  it('inserts a host file at the mention without submitting or invoking slash commands', async () => {
    // Arrange a truncated file result and a peer tracking submissions.
    const sent: string[] = [];
    peer((path, body) => {
      if (path === 'tasks/orch-alpha/mentions?q=src%2Fi')
        return mentionResults([invoiceMention], true);
      if (body.operation_id) sent.push(path);
    });
    browse('/tasks/orch-alpha');
    await connect();
    const field = await screen.findByLabelText('Instruction');
    // Act through the attachment menu and accept the suggested file.
    typeText(field, 'Read ');
    fireEvent.click(screen.getByLabelText('Add'));
    fireEvent.click(await screen.findByText('Mention file'));
    await waitFor(() => expect(field.textContent).toBe('Read @'));
    typeText(field, 'Read @src/i');
    await screen.findByText('src/invoice.ts');
    expect(screen.getByText(/more matches/i)).toBeVisible();
    fireEvent.keyDown(field, { key: 'Enter' });
    // Assert the reference stays in the unsent draft.
    await waitFor(() => expect(field.textContent).toBe('Read src/invoice.ts '));
    expect(sent).toEqual([]);
  });

  // Workspace results display structured parent context and insert directories with a trailing slash.
  it('renders directory and file mention rows with icons, parent paths, highlights, and trailing slash insertion', async () => {
    // Arrange a directory and file with matching names in neighboring folders.
    peer((path) => {
      if (path === 'tasks/orch-alpha/mentions?q=issues')
        return mentionResults(
          [
            issues,
            {
              kind: 'file',
              abs_path: '/actual/docs/specs/issues/issues.md',
              name: 'issues.md',
              parent: 'docs/specs/issues',
            },
          ],
          true,
        );
    });
    browse('/tasks/orch-alpha');
    await connect();
    const field = await screen.findByLabelText('Instruction');
    // Act by searching for the shared basename.
    typeText(field, 'See @issues');

    // Assert structured folder and file options, section hint, and highlight marks appear.
    expect(await screen.findByText('More matches · keep typing')).toBeVisible();
    const folderIcon = document.querySelector(
      `.${draftEditorStyles.mentionIcon}[data-kind="folder"]`,
    );
    const fileIcon = document.querySelector(`.${draftEditorStyles.mentionIcon}[data-kind="file"]`);
    expect(folderIcon).not.toBeNull();
    expect(fileIcon).not.toBeNull();
    expect(
      document.querySelectorAll(`mark.${draftEditorStyles.mentionMatch}`).length,
    ).toBeGreaterThanOrEqual(2);
    expect(screen.getByText('docs/specs')).toBeVisible();

    // Act: accept the top ranked directory match and confirm trailing slash and space are preserved.
    fireEvent.keyDown(field, { key: 'Enter' });
    await waitFor(() => expect(field.textContent).toBe('See docs/specs/issues/ '));
  });

  // Direct path completion passes the original prefix to the daemon and inserts the default path form.
  it.each([
    ['internal/', '/actual/internal/retry.go', 'retry.go', 'internal/', 'internal/retry.go'],
    ['./', '/actual/README.md', 'README.md', './', 'README.md'],
    ['../', '/notes.txt', 'notes.txt', '../', '/notes.txt'],
    [
      '~/notes/re',
      '/home/lee/notes/release.md',
      'release.md',
      '~/notes/',
      '/home/lee/notes/release.md',
    ],
    ['/', '/root.txt', 'root.txt', '/', '/root.txt'],
    [
      'internal/My',
      '/actual/internal/My Notes.md',
      'My Notes.md',
      'internal/',
      '"internal/My Notes.md"',
    ],
  ] as const)(
    'inserts a suggestion for @%s without sending',
    async (query, abs_path, name, parent, expected) => {
      // Arrange a resolved file in the exact requested directory.
      const requests: string[] = [];
      peer((path, body) => {
        if (body.operation_id) requests.push(path);
        if (path === `tasks/orch-alpha/mentions?${new URLSearchParams({ q: query })}`)
          return mentionResults([{ kind: 'file', abs_path, name, parent }]);
      });
      browse('/tasks/orch-alpha');
      await connect();
      const field = await screen.findByLabelText('Instruction');
      // Act through the mounted completion menu and accept by clicking its row.
      typeText(field, `See @${query}`);
      fireEvent.mouseDown(within(await screen.findByRole('listbox')).getByRole('option'));
      // Assert the chosen reference preserves the draft and is not submitted.
      expect(field.textContent).toBe(`See ${expected} `);
      expect(requests).toEqual([]);
    },
  );

  // Both directory drill routes navigate instead of accepting the completion row.
  it.each(['keyboard', 'pointer'] as const)('drills into a host folder by %s', async (route) => {
    // Arrange parent results and the children of one eligible directory.
    const dir: MentionItem = {
      kind: 'dir',
      abs_path: '/home/lee/notes/research',
      name: 'research',
      parent: '~/notes/',
      nav_path: '~/notes/research/',
    };
    peer((path) => {
      if (path === 'tasks/orch-alpha/mentions?q=%7E%2Fnotes%2Fre') return mentionResults([dir]);
      if (path === 'tasks/orch-alpha/mentions?q=%7E%2Fnotes%2Fresearch%2F')
        return mentionResults([
          { kind: 'file', abs_path: '/home/lee/notes/research/results.md', name: 'results.md' },
        ]);
    });
    browse('/tasks/orch-alpha');
    await connect();
    const field = await screen.findByLabelText('Instruction');
    typeText(field, 'See @~/notes/re');
    const row = within(await screen.findByRole('listbox')).getByRole('option');
    // Act on the selected row by ArrowRight or on its trailing button by mousedown.
    if (route === 'keyboard') {
      for (const flags of [{ isComposing: true }, { keyCode: 229 }, { repeat: true }]) {
        fireEvent.keyDown(field, { key: 'ArrowRight', ...flags });
        expect(field.textContent).toBe('See @~/notes/re');
      }
      fireEvent.keyDown(field, { key: 'ArrowRight' });
    } else {
      fireEvent.mouseDown(within(row).getByRole('button', { name: 'Browse into research' }));
    }
    // Assert the trigger remains intact and no trailing space from row acceptance is added.
    expect(field.textContent).toBe('See @~/notes/research/');
    expect(await screen.findByRole('option', { name: /results\.md/ })).toBeVisible();
  });

  // Names containing another @ are still insertable, and explicit empty paths stay empty.
  it('inserts a non-drillable directory and preserves a query with no children', async () => {
    // Arrange a scoped directory suggestion and an explicit empty folder response.
    const queries: string[] = [];
    peer((path) => {
      if (!path.includes('/mentions?')) return;
      const query = new URLSearchParams(path.split('?')[1]).get('q') ?? '';
      queries.push(query);
      if (query === 'scope')
        return mentionResults([
          { kind: 'dir', name: '@scope', abs_path: '/actual/@scope', nav_path: '@scope/' },
        ]);
      if (query === 'empty/') return mentionResults([]);
    });
    browse('/tasks/orch-alpha');
    await connect();
    const field = await screen.findByLabelText('Instruction');
    // Act on the scoped suggestion.
    typeText(field, '@scope');
    const row = within(await screen.findByRole('listbox')).getByRole('option');
    fireEvent.keyDown(field, { key: 'ArrowRight' });
    // Assert it cannot be drilled but can be inserted normally.
    expect(within(row).queryByRole('button')).toBeNull();
    expect(field.textContent).toBe('@scope');
    fireEvent.keyDown(field, { key: 'Enter' });
    expect(field.textContent).toBe('@scope/ ');
    // Act on the explicit empty folder and wait for the lookup to settle.
    const view = EditorView.findFromDOM(field);
    if (!view) throw new Error('Editor view missing');
    field.focus();
    typeText(field, '@empty/');
    await waitFor(() => expect(queries).toContain('empty/'));
    await waitFor(() => expect(completionStatus(view.state)).toBeNull());
    // Assert the result is informational, with no fallback suggestions.
    const notice = await screen.findByRole('status', { name: 'No entries' });
    expect(notice).toBeVisible();
    expect(queries).toEqual(['scope', 'empty/']);
    expect(screen.queryByRole('listbox')).toBeNull();
    // Act on the notice, then dismiss it from the editor.
    fireEvent.click(notice);
    fireEvent.keyDown(field, { key: 'Enter' });
    expect(field.textContent).toBe('@empty/');
    fireEvent.keyDown(field, { key: 'Escape' });
    // Assert dismissal neither accepts a suggestion nor changes the query.
    await waitFor(() => expect(notice).not.toBeInTheDocument());
    expect(field.textContent).toBe('@empty/');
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
    resolveMentions(mentionResults([app]));
    await screen.findByRole('option', { name: /app\.ts/ });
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
      if (path === 'tasks/orch-alpha/mentions?q=src') return mentionResults([app]);
      if (path === 'tasks/orch-alpha/mentions?q=issues') return mentionResults([issues]);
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

    // Act: select a leading standalone command immediately before an existing space and before a newline.
    for (const sample of [
      { input: '/ details', anchor: 1, wantDoc: '/explain details', wantHead: '/explain '.length },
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

  // Verifies leading whitespace before a bound skill clears the binding without error, tokens highlight only at offset 0 across async command loads, and @ ignores embedded email tokens.
  it('handles leading whitespace, offset-0 command highlights, async command updates, and @ word boundaries', async () => {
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
        return mentionResults([app]);
      }
    });
    browse('/tasks/orch-alpha');
    await connect();
    const field = await screen.findByLabelText('Instruction');
    const view = EditorView.findFromDOM(field);
    if (!view) throw Error('Expected composer editor');

    // Act: type a repeated skill before the command catalog arrives, then deliver the catalog asynchronously.
    typeText(field, '/check-instructions /check-instructions');
    expect(field.querySelectorAll(`.${draftEditorStyles.skillToken}`)).toHaveLength(0);
    commandsLoaded = true;
    changed();

    // Assert only the leading offset-0 skill token highlights upon catalog arrival without further editing.
    await waitFor(() =>
      expect(
        Array.from(field.querySelectorAll(`.${draftEditorStyles.skillToken}`)).map(
          (el) => el.textContent,
        ),
      ).toEqual(['/check-instructions']),
    );

    // Act: bind a leading skill and then prepend a leading space, newline, or prose before it.
    typeText(field, '/check-instructions ');
    await waitFor(() =>
      expect(
        Array.from(field.querySelectorAll(`.${draftEditorStyles.skillToken}`)).map(
          (el) => el.textContent,
        ),
      ).toEqual(['/check-instructions']),
    );
    for (const prefix of [' ', '\n', 'Please ']) {
      act(() =>
        view.dispatch({
          changes: { from: 0, to: view.state.doc.length, insert: `${prefix}/check-instructions` },
          selection: { anchor: prefix.length },
          userEvent: 'input.type',
        }),
      );
      // Assert no blocking alert appears, Send remains enabled, and non-leading skill tokens are not highlighted.
      await waitFor(() => expect(view.state.doc.toString()).toBe(`${prefix}/check-instructions`));
      expect(screen.queryByRole('alert')).toBeNull();
      expect(screen.getByRole('button', { name: 'Send ↵' })).toBeEnabled();
      expect(field.querySelectorAll(`.${draftEditorStyles.skillToken}`)).toHaveLength(0);
    }

    // Act: verify standalone commands highlight only at offset 0 and unbind when preceded by whitespace.
    typeText(field, '/explain details');
    await waitFor(() =>
      expect(
        Array.from(field.querySelectorAll(`.${draftEditorStyles.skillToken}`)).map(
          (el) => el.textContent,
        ),
      ).toEqual(['/explain']),
    );
    expect(screen.getByRole('button', { name: 'Run command ↵' })).toBeEnabled();

    typeText(field, ' /explain details');
    await waitFor(() =>
      expect(field.querySelectorAll(`.${draftEditorStyles.skillToken}`)).toHaveLength(0),
    );
    expect(screen.getByRole('button', { name: 'Send ↵' })).toBeEnabled();

    typeText(field, 'Please /explain and https://example.com/check-instructions');
    await waitFor(() =>
      expect(field.querySelectorAll(`.${draftEditorStyles.skillToken}`)).toHaveLength(0),
    );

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
