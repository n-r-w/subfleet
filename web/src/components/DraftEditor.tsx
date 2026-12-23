import {
  acceptCompletion,
  autocompletion,
  type Completion,
  type CompletionContext,
  closeCompletion,
  completionKeymap,
  completionStatus,
  pickedCompletion,
  startCompletion,
} from '@codemirror/autocomplete';
import { history, historyKeymap, insertNewline } from '@codemirror/commands';
import { EditorState, Prec, Transaction } from '@codemirror/state';
import { Decoration, EditorView, keymap, placeholder, tooltips } from '@codemirror/view';
import { type RefObject, useLayoutEffect, useRef } from 'react';
import { fetchMentions } from '../api/client';
import type { Controls } from '../api/types';
import { matchRanges, splitMentionPath } from '../utils/mentions';
import { rankCommands } from './commands';

interface MentionMeta {
  path: string;
  query: string;
}

interface CommandMeta {
  name: string;
  query: string;
  hint?: string;
}

const mentionMeta = new WeakMap<Completion, MentionMeta>();
const commandMeta = new WeakMap<Completion, CommandMeta>();

function renderHighlighted(text: string, query: string): DocumentFragment {
  const frag = document.createDocumentFragment();
  const ranges = matchRanges(text, query);
  let pos = 0;
  for (const [start, end] of ranges) {
    if (start > pos) frag.append(text.slice(pos, start));
    const mark = document.createElement('mark');
    mark.className = 'sf-mention-match';
    mark.textContent = text.slice(start, end);
    frag.append(mark);
    pos = end;
  }
  if (pos < text.length) frag.append(text.slice(pos));
  return frag;
}

function renderMentionIcon(isDir: boolean): HTMLElement {
  const span = document.createElement('span');
  span.className = 'sf-mention-icon';
  span.dataset.kind = isDir ? 'folder' : 'file';
  span.setAttribute('aria-hidden', 'true');
  const svg = document.createElementNS('http://www.w3.org/2000/svg', 'svg');
  svg.setAttribute('width', '14');
  svg.setAttribute('height', '14');
  svg.setAttribute('viewBox', '0 0 24 24');
  svg.setAttribute('fill', 'none');
  svg.setAttribute('stroke', 'currentColor');
  svg.setAttribute('stroke-width', '2');
  svg.setAttribute('stroke-linecap', 'round');
  svg.setAttribute('stroke-linejoin', 'round');
  const path = document.createElementNS('http://www.w3.org/2000/svg', 'path');
  path.setAttribute(
    'd',
    isDir
      ? 'M3 7a2 2 0 0 1 2-2h4l2 2h8a2 2 0 0 1 2 2v8a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2z'
      : 'M14 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V8z M14 2v6h6',
  );
  svg.append(path);
  span.append(svg);
  return span;
}

function renderMentionBody(meta: MentionMeta): HTMLElement {
  const { isDir, name, parent } = splitMentionPath(meta.path);
  const query = meta.query.trim().replaceAll('\\', '/').replace(/^\.\//, '');
  const row = document.createElement('span');
  row.className = 'sf-mention-item';
  const nameEl = document.createElement('span');
  nameEl.className = 'sf-mention-name';
  const nameQuery = query.includes('/') ? (query.replace(/\/$/, '').split('/').pop() ?? '') : query;
  nameEl.append(renderHighlighted(isDir ? name.slice(0, -1) : name, nameQuery));
  if (isDir) nameEl.append('/');
  row.append(nameEl);
  if (parent) {
    const parentEl = document.createElement('span');
    parentEl.className = 'sf-mention-parent';
    parentEl.append(
      renderHighlighted(parent, query.includes('/') ? query.replace(/\/$/, '') : query),
    );
    row.append(parentEl);
  }
  return row;
}

function renderCommandBody(meta: CommandMeta): HTMLElement {
  const row = document.createElement('span');
  row.className = 'sf-command-item';
  const nameEl = document.createElement('span');
  nameEl.className = 'sf-command-name';
  const clean = meta.name.replace(/^\/+/, '');
  nameEl.append('/');
  nameEl.append(renderHighlighted(clean, meta.query));
  row.append(nameEl);
  if (meta.hint) {
    const hintEl = document.createElement('span');
    hintEl.className = 'sf-command-hint';
    hintEl.textContent = meta.hint;
    row.append(hintEl);
  }
  return row;
}

// Draft editor configuration; completion does not depend on the presence of Cancel.
interface Props {
  disabled?: boolean;
  placeholderText?: string;
  task?: string;
  text: string;
  change: (text: string, pickedCommand?: boolean) => void;
  submit: () => void;
  cancel?: () => void;
  /** Selects which suggestions can handle keyboard input before submit or cancel. */
  completionMode?: 'all' | 'files-only' | 'none';
  commands?: Controls['commands'];
  attach: (files: File[]) => void;
  editor?: RefObject<EditorView | null>;
}

// Inserts an explicit mention or command trigger at the current selection with surrounding spacing when needed.
export function insertTrigger(view: EditorView | null, trigger: '/' | '@') {
  if (!view) return;
  view.focus();
  const { from, to } = view.state.selection.main;
  const before = from > 0 ? view.state.sliceDoc(from - 1, from) : '';
  const after = to < view.state.doc.length ? view.state.sliceDoc(to, to + 1) : '';
  const lead = before && !/\s/.test(before) ? ' ' : '';
  const trail = after && !/\s/.test(after) ? ' ' : '';
  const insert = `${lead}${trigger}${trail}`;
  const anchor = from + lead.length + trigger.length;
  view.dispatch({
    changes: { from, to, insert },
    selection: { anchor },
    userEvent: 'input.type',
  });
  startCompletion(view);
}

// Matches an active mention or slash trigger at pos, requiring whitespace or line boundaries around slash tokens.
function matchTrigger(
  state: EditorState,
  pos: number,
  completionMode: 'all' | 'files-only' | 'none',
  hasCommands: boolean,
): { kind: '@' | '/'; from: number; text: string; after: string } | null {
  if (completionMode === 'none') return null;
  const line = state.doc.lineAt(pos);
  const before = line.text.slice(0, pos - line.from);
  const after = pos < state.doc.length ? state.sliceDoc(pos, pos + 1) : '';
  const mention = /@[^\s@]*$/.exec(before);
  if (mention) {
    return { kind: '@', from: pos - mention[0].length, text: mention[0], after };
  }
  if (completionMode !== 'all' || !hasCommands) return null;
  const slash = /(?:^|\s)(\/[^\s/]*)$/.exec(before);
  if (!slash) return null;
  // Ignore slash tokens glued to following text (for example paths or mid-word edits).
  if (after && !/\s/.test(after)) return null;
  const token = slash[1] ?? '';
  return { kind: '/', from: pos - token.length, text: token, after };
}

// Keeps CodeMirror synchronized with its owning draft without taking over submission.
export function DraftEditor(props: Props) {
  const node = useRef<HTMLDivElement>(null);
  const view = useRef<EditorView | null>(null);
  const latest = useRef(props);
  const disabled = !!props.disabled;
  const placeholderText = props.placeholderText;
  const completionMode = props.completionMode ?? 'all';
  useLayoutEffect(() => {
    const parent = node.current;
    if (!parent) return;
    const { editor, cancel, text } = latest.current;
    // The autocomplete extension can be pending even for ordinary input.
    function handlingCompletion(view: EditorView) {
      if (completionMode === 'none') return false;
      const status = completionStatus(view.state);
      if (status === 'active') return true;
      if (status !== 'pending') return false;
      const { head } = view.state.selection.main;
      return !!matchTrigger(
        view.state,
        head,
        completionMode,
        (latest.current.commands?.length ?? 0) > 0,
      );
    }
    async function suggestions(context: CompletionContext) {
      const match = matchTrigger(
        context.state,
        context.pos,
        completionMode,
        (latest.current.commands?.length ?? 0) > 0,
      );
      if (!match) return null;
      if (match.kind === '@') {
        const task = latest.current.task;
        if (!task) return null;
        const request = new AbortController();
        context.addEventListener('abort', () => request.abort(), { onDocChange: true });
        try {
          const query = match.text.slice(1);
          const result = await fetchMentions(task, query, request.signal);
          if (context.aborted) return null;
          const section = result.truncated
            ? {
                name: 'more-matches',
                header: () => {
                  const el = document.createElement('li');
                  el.className = 'sf-mention-hint';
                  el.textContent = 'More matches · keep typing';
                  return el;
                },
              }
            : undefined;
          return {
            from: match.from,
            filter: false,
            options: result.paths.map((label) => {
              const option: Completion = { label, section };
              mentionMeta.set(option, { path: label, query });
              return option;
            }),
          };
        } catch (error) {
          if (context.aborted) return null;
          return {
            from: match.from,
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
      const query = match.text.slice(1);
      const ranked = rankCommands(latest.current.commands ?? [], query);
      if (!ranked.length) return null;
      return {
        from: match.from,
        filter: false,
        options: ranked.map((c) => {
          const skill = c.kind === 'prompt_bound';
          // Preserve a literal ASCII space for skills; advance past an existing space without duplicating it.
          const option: Completion = {
            label: c.name,
            section: skill ? { name: 'Skills', rank: 0 } : { name: 'Commands', rank: 1 },
            apply: skill
              ? match.after === ' '
                ? (view, completion, from, to) => {
                    view.dispatch({
                      changes: { from, to, insert: c.name },
                      selection: { anchor: from + c.name.length + 1 },
                      annotations: pickedCompletion.of(completion),
                    });
                  }
                : `${c.name} `
              : c.name,
          };
          commandMeta.set(option, { name: c.name, query, hint: c.description });
          return option;
        }),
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
        // Keep the invocation editable while distinguishing it from the task arguments.
        EditorView.decorations.of((view) => {
          const token = view.state.doc.line(1).text.split(/\s+/, 1)[0];
          if (
            !token ||
            !latest.current.commands?.some((c) => c.kind === 'prompt_bound' && c.name === token)
          )
            return Decoration.none;
          return Decoration.set([
            Decoration.mark({ class: 'sf-skill-token' }).range(0, token.length),
          ]);
        }),
        placeholder(
          cancel ? 'Add text or remove this message' : (placeholderText ?? 'Write a message…'),
        ),
        history(),
        keymap.of(historyKeymap),
        completionMode === 'none'
          ? []
          : [
              tooltips({ parent: document.body }),
              // Run the draft's Enter and Escape rules before the standard completion bindings.
              keymap.of(completionKeymap),
              autocompletion({
                defaultKeymap: false,
                override: [suggestions],
                aboveCursor: true,
                activateOnTypingDelay: 0,
                interactionDelay: 0,
                icons: false,
                maxRenderedOptions: 100,
                addToOptions: [
                  {
                    position: 20,
                    render(completion) {
                      const meta = mentionMeta.get(completion);
                      if (!meta) return null;
                      return renderMentionIcon(meta.path.endsWith('/'));
                    },
                  },
                  {
                    position: 45,
                    render(completion) {
                      const mention = mentionMeta.get(completion);
                      if (mention) return renderMentionBody(mention);
                      const cmd = commandMeta.get(completion);
                      if (cmd) return renderCommandBody(cmd);
                      return null;
                    },
                  },
                ],
              }),
            ],
        Prec.highest(
          EditorView.domEventHandlers({
            keydown(event, view) {
              if (disabled) return true;
              if (event.key === 'Tab') {
                return (
                  completionStatus(view.state) === 'active' &&
                  (event.isComposing || event.keyCode === 229 || view.composing || event.repeat)
                );
              }
              if (event.key !== 'Enter' && event.key !== 'Escape') return false;
              return event.isComposing || event.keyCode === 229 || view.composing || event.repeat;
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
                if (handlingCompletion(view)) acceptCompletion(view);
                else latest.current.submit();
                return true;
              },
            },
            {
              key: 'Tab',
              run(view) {
                if (completionStatus(view.state) !== 'active') return false;
                return acceptCompletion(view);
              },
            },
            { key: 'Shift-Enter', run: insertNewline },
            {
              key: 'Escape',
              run(view) {
                if (handlingCompletion(view) && closeCompletion(view)) return true;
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
                tr.state.sliceDoc(0, tr.state.selection.main.head).trim() === option.label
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
  }, [completionMode, disabled, placeholderText]);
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
