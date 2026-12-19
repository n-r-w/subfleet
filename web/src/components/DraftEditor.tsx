import {
  acceptCompletion,
  autocompletion,
  type CompletionContext,
  closeCompletion,
  completionStatus,
  pickedCompletion,
  startCompletion,
} from '@codemirror/autocomplete';
import { history, historyKeymap, insertNewline } from '@codemirror/commands';
import { EditorState, Prec, Transaction } from '@codemirror/state';
import { EditorView, keymap, placeholder, tooltips } from '@codemirror/view';
import { type RefObject, useLayoutEffect, useRef } from 'react';
import { fetchMentions } from '../api/client';
import type { Controls } from '../api/types';

interface Props {
  disabled?: boolean;
  placeholderText?: string;
  task?: string;
  text: string;
  change: (text: string, pickedCommand?: boolean) => void;
  submit: () => void;
  cancel?: () => void;
  commands?: Controls['commands'];
  attach: (files: File[]) => void;
  editor?: RefObject<EditorView | null>;
}

export function insertTrigger(view: EditorView | null, trigger: '/' | '@') {
  if (!view) return;
  view.focus();
  view.dispatch(view.state.replaceSelection(trigger), { userEvent: 'input.type' });
  startCompletion(view);
}

export function DraftEditor(props: Props) {
  const node = useRef<HTMLDivElement>(null);
  const view = useRef<EditorView | null>(null);
  const latest = useRef(props);
  const disabled = !!props.disabled;
  const placeholderText = props.placeholderText;
  useLayoutEffect(() => {
    const parent = node.current;
    if (!parent) return;
    const { editor, cancel, text } = latest.current;
    const trigger = /(?:@[^\s@]*|\/[^\s/]*)$/;
    async function suggestions(context: CompletionContext) {
      const word = context.matchBefore(trigger);
      if (!word) return null;
      if (word.text.startsWith('@')) {
        const task = latest.current.task;
        if (!task) return null;
        const request = new AbortController();
        context.addEventListener('abort', () => request.abort(), { onDocChange: true });
        try {
          const result = await fetchMentions(task, word.text.slice(1), request.signal);
          if (context.aborted) return null;
          return {
            from: word.from,
            filter: false,
            options: result.paths.map((label, i) => ({
              label,
              detail: !i && result.truncated ? 'More matches · keep typing' : undefined,
            })),
          };
        } catch (error) {
          if (context.aborted) return null;
          return {
            from: word.from,
            filter: false,
            options: [
              {
                label: `File lookup failed: ${(error as Error).message}. Retry typing.`,
                apply: () => {},
              },
            ],
          };
        }
      }
      return {
        from: word.from,
        options: latest.current.commands?.map((c) => ({ label: c.name, detail: c.source })) ?? [],
      };
    }
    const cm = new EditorView({
      parent,
      doc: text,
      extensions: [
        EditorView.editable.of(!disabled),
        EditorState.readOnly.of(disabled),
        EditorView.contentAttributes.of({
          'aria-disabled': String(disabled),
          'aria-label': cancel ? 'Queued message' : 'Instruction',
          'aria-multiline': 'true',
        }),
        EditorView.lineWrapping,
        placeholder(
          cancel ? 'Add text or remove this message' : (placeholderText ?? 'Write a message…'),
        ),
        history(),
        keymap.of(historyKeymap),
        cancel
          ? []
          : [
              tooltips({ parent: document.body }),
              autocompletion({
                override: [suggestions],
                aboveCursor: true,
                activateOnTypingDelay: 0,
                interactionDelay: 0,
              }),
            ],
        Prec.highest(
          EditorView.domEventHandlers({
            keydown(event, view) {
              if (disabled) return true;
              if (event.key !== 'Enter') return false;
              if (event.isComposing || event.keyCode === 229 || view.composing || event.repeat)
                return true;
              return false;
            },
            paste(event) {
              if (disabled) return true;
              const files = Array.from(event.clipboardData?.files ?? []);
              if (!files.length) return false;
              latest.current.attach(files);
              return true;
            },
          }),
        ),
        Prec.highest(
          keymap.of([
            {
              key: 'Enter',
              run(view) {
                const status = completionStatus(view.state);
                // CodeMirror also starts a pending query on ordinary typing.
                const { head } = view.state.selection.main;
                if (
                  status === 'active' ||
                  (status === 'pending' &&
                    trigger.test(view.state.sliceDoc(view.state.doc.lineAt(head).from, head)))
                )
                  acceptCompletion(view);
                else latest.current.submit();
                return true;
              },
            },
            { key: 'Shift-Enter', run: insertNewline },
            {
              key: 'Escape',
              run(view) {
                if (closeCompletion(view)) return true;
                latest.current.cancel?.();
                return !!latest.current.cancel;
              },
            },
          ]),
        ),
        EditorView.updateListener.of((update) => {
          if (update.docChanged) {
            const text = update.state.doc.toString();
            const picked = update.transactions.some((tr) => {
              const option = tr.annotation(pickedCompletion);
              return (
                option?.label.startsWith('/') &&
                tr.state.sliceDoc(0, tr.state.selection.main.head).trimStart() === option.label
              );
            });
            if (picked || text !== latest.current.text) latest.current.change(text, picked);
          }
        }),
      ],
    });
    view.current = cm;
    if (editor) editor.current = cm;
    if (cancel) cm.focus();
    return () => {
      if (editor) editor.current = null;
      view.current = null;
      cm.destroy();
    };
  }, [disabled, placeholderText]);
  useLayoutEffect(() => {
    const cm = view.current;
    const old = latest.current;
    latest.current = props;
    if (!cm) return;
    if (cm.state.doc.toString() !== props.text) {
      cm.dispatch({
        changes: { from: 0, to: cm.state.doc.length, insert: props.text },
        annotations: Transaction.addToHistory.of(false),
      });
    }
    if ((old.task !== props.task || old.commands !== props.commands) && completionStatus(cm.state))
      closeCompletion(cm);
  });
  return <div ref={node} className="sf-draft" />;
}
