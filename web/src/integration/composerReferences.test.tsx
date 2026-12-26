import { undo } from '@codemirror/commands';
import { EditorView } from '@codemirror/view';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { act, fireEvent, render, screen, waitFor } from '@testing-library/react';
import type { ComponentProps } from 'react';
import { describe, expect, it, vi } from 'vitest';
import type { Chat, TaskSnapshot } from '../api/types';
import { Composer } from '../components/composer/Composer';
import { taskState } from '../state/taskHistory';
import { useWorkbench } from '../state/useWorkbench';
import { managed, peer, ready, typeText } from '../test/workbench';
import { fileTokens } from '../utils/fileTokens';

// Snapshot data for a managed chat backed by the real draft and journal hooks.
const snapshot = taskState({ ...managed, timeline: [] } as TaskSnapshot);

// The composer uses the real draft and journal hooks, with no shell wrapper.
function Harness({
  chat,
  register,
}: {
  chat: Chat;
  register: ComponentProps<typeof Composer>['onRegisterReferenceInserter'];
}) {
  const work = useWorkbench(true, snapshot, () => {});
  return (
    <Composer
      work={work}
      snapshot={snapshot}
      chat={chat}
      current
      onRegisterReferenceInserter={register}
    />
  );
}

// Mounts the main composer so consumers can observe the published action.
function mountComposer(chat: Chat = ready) {
  const client = new QueryClient();
  const register =
    vi.fn<NonNullable<ComponentProps<typeof Composer>['onRegisterReferenceInserter']>>();
  const tree = (chat: Chat) => (
    <QueryClientProvider client={client}>
      <Harness chat={chat} register={register} />
    </QueryClientProvider>
  );
  const { rerender, unmount } = render(tree(chat));
  return { register, update: (chat: Chat) => rerender(tree(chat)), unmount };
}

describe('live composer reference insertion', () => {
  // Insertion reads the current selection, respects boundary punctuation, and is a single undo step.
  it.each([
    ['Compare  with notes.', 8, 8, 'Compare retry.go#L12 with notes.', 'Compare retry.go#L12'],
    ['See this.', 4, 8, 'See retry.go#L12.', 'See retry.go#L12'],
    ['See (this), please', 5, 9, 'See (retry.go#L12), please', 'See (retry.go#L12'],
    ['prefixsuffix', 6, 6, 'prefix retry.go#L12 suffix', 'prefix retry.go#L12'],
  ] as const)(
    'inserts and undoes a reference in %s without sending',
    async (draft, from, to, expected, beforeCaret) => {
      // Arrange a mounted main draft with an actual CodeMirror selection and a peer tracking writes.
      const mutations = vi.fn();
      peer((path, body) => {
        if (!body.operation_id) return undefined;
        mutations(path);
        return Response.json({ task_id: 'orch-alpha', disposition: 'completed' });
      });
      const { register } = mountComposer();
      const field = await screen.findByLabelText('Instruction');
      const view = EditorView.findFromDOM(field);
      if (!view) throw new Error('Editor view missing');
      typeText(field, draft);
      act(() => view.dispatch({ selection: { anchor: from, head: to } }));
      // Act through the published callback, not a copied selection.
      act(() => register.mock.lastCall?.[0]?.('retry.go#L12'));
      // Assert the draft, live caret, focus, and delivery state.
      expect(view.state.doc.toString()).toBe(expected);
      expect(view.state.selection.main.head).toBe(beforeCaret.length);
      expect(field).toHaveFocus();
      expect(mutations).not.toHaveBeenCalled();
      // Act and assert normal undo restores the entire original draft in one step.
      act(() => {
        expect(undo(view)).toBe(true);
      });
      expect(view.state.doc.toString()).toBe(draft);
    },
  );

  // A bracket-delimited insertion round-trips without changing bracketed paths.
  it('inserts a resolvable range between square brackets', async () => {
    // Arrange a live caret between brackets and an existing file link target.
    peer(() => undefined);
    const { register } = mountComposer();
    const field = await screen.findByLabelText('Instruction');
    const view = EditorView.findFromDOM(field);
    if (!view) throw new Error('Editor view missing');
    const target = 'internal/retry.go#L31-L36';
    const link = { token: 'grant', raw_target: target, line_start: 31, line_end: 36 };
    typeText(field, '[]');
    act(() => view.dispatch({ selection: { anchor: 1 } }));
    // Act through the main draft reference inserter.
    act(() => register.mock.lastCall?.[0]?.(target));
    // Assert the closing bracket remains but is not part of the parsed reference.
    const draft = view.state.doc.toString();
    expect(draft).toBe('[ internal/retry.go#L31-L36]');
    expect([...fileTokens(draft, new Map([[target, link]]))]).toEqual([
      { start: 2, length: target.length, link },
    ]);
  });

  // Main draft insertion remains available during a pending send but not in failed read-only state.
  it('publishes the live inserter only while the main draft is mounted and editable', async () => {
    // Arrange a pending send and an initially unready journal.
    let finish!: (response: Response) => void;
    const reply = new Promise<Response>((resolve) => {
      finish = resolve;
    });
    const send = vi.fn(() => reply);
    peer((path) => (path === 'tasks/orch-alpha/messages' ? send() : undefined));
    const { register, update, unmount } = mountComposer();
    expect(register.mock.lastCall?.[0]).toBeUndefined();
    const field = await screen.findByLabelText('Instruction');
    expect(register.mock.lastCall?.[0]).toEqual(expect.any(Function));
    typeText(field, 'Send this');
    // Act by submitting, then use the reference action while the server is still pending.
    const button = screen.getByRole('button', { name: 'Send ↵' });
    fireEvent.click(button);
    await waitFor(() => expect(send).toHaveBeenCalledOnce());
    expect(button).toBeDisabled();
    act(() => register.mock.lastCall?.[0]?.('retry.go'));
    // Assert the reference edits the main draft without starting another send.
    expect(field.textContent).toContain('retry.go');
    expect(send).toHaveBeenCalledOnce();
    await act(async () =>
      finish(Response.json({ task_id: 'orch-alpha', disposition: 'completed' })),
    );
    // Act on a failed read-only chat, recover, and unmount.
    update({ ...ready, status: 'failed', can_send: false });
    expect(screen.getByLabelText('Instruction')).toHaveAttribute('contenteditable', 'false');
    expect(register.mock.lastCall?.[0]).toBeUndefined();
    update(ready);
    expect(register.mock.lastCall?.[0]).toEqual(expect.any(Function));
    unmount();
    // Assert the action is no longer available once the editor is gone.
    expect(register.mock.lastCall?.[0]).toBeUndefined();
  });
});
