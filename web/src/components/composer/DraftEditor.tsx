import {
  acceptCompletion,
  autocompletion,
  type Completion,
  type CompletionContext,
  closeCompletion,
  completionKeymap,
  completionStatus,
  currentCompletions,
  pickedCompletion,
  selectedCompletion,
  startCompletion,
} from '@codemirror/autocomplete';
import { history, historyKeymap, insertNewline, isolateHistory } from '@codemirror/commands';
import {
  EditorState,
  Prec,
  type Range,
  StateEffect,
  StateField,
  Transaction,
} from '@codemirror/state';
import {
  Decoration,
  type DecorationSet,
  EditorView,
  keymap,
  placeholder,
  showTooltip,
  type Tooltip,
  tooltips,
} from '@codemirror/view';
import { type Ref, type RefObject, useImperativeHandle, useLayoutEffect, useRef } from 'react';
import { fetchMentions } from '../../api/client';
import type { Controls } from '../../api/types';
import { buildFileReference, canDrillMentionPath } from '../../utils/fileReferences';
import { rankCommands } from './commands';
import {
  type MentionMeta,
  renderHighlighted,
  renderMentionBody,
  renderMentionDrill,
  renderMentionIcon,
} from './mentionRows';

// Header and footer guidance for bounded mention results.
const moreMentionsHint = 'More matches · keep typing';
const noMentionEntries = 'No entries';
const completionTooltipClass = 'sf-completion-tooltip';
const drillTooltipClass = 'sf-mention-hint';

// An informational result is deliberately not a selectable CodeMirror completion.
const showEmptyMention = StateEffect.define<Tooltip | null>();
const emptyMention = StateField.define<Tooltip | null>({
  create: () => null,
  update(current, transaction) {
    for (const effect of transaction.effects) {
      if (effect.is(showEmptyMention)) return effect.value;
    }
    return transaction.docChanged || transaction.selection ? null : current;
  },
  provide: (field) => showTooltip.from(field),
});

// Anchors directory feedback in the same position as populated completion results.
function emptyMentionTooltip(pos: number): Tooltip {
  return {
    pos,
    above: true,
    create() {
      const dom = document.createElement('div');
      dom.className = 'cm-tooltip-autocomplete sf-mention-empty';
      dom.setAttribute('role', 'status');
      dom.setAttribute('aria-label', noMentionEntries);
      dom.textContent = noMentionEntries;
      dom.addEventListener('mousedown', (event) => event.preventDefault());
      return { dom };
    },
  };
}

interface CommandMeta {
  name: string;
  query: string;
  hint?: string;
}

// Metadata for rendering and navigating a completion without parsing its insertion text.
const mentionMeta = new WeakMap<Completion, MentionMeta>();
const commandMeta = new WeakMap<Completion, CommandMeta>();

// The same eligibility rule governs the footer, keyboard action, and pointer control.
function mentionDrillPath(completion: Completion): string | undefined {
  const item = mentionMeta.get(completion)?.item;
  return item?.kind === 'dir' && canDrillMentionPath(item.nav_path) ? item.nav_path : undefined;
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

/** Live actions owned by the mounted draft editor. */
export interface DraftEditorHandle {
  /** Inserts a literal reference at the current selection without submitting. */
  insertReference: (reference: string) => void;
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
  /** Optional imperative actions for the mounted editor. */
  ref?: Ref<DraftEditorHandle>;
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

// Inserts completion.label with a trailing ASCII space, or advances past an existing space without duplicating it.
function applyWithTrailingSpace(
  view: EditorView,
  completion: Completion,
  from: number,
  to: number,
) {
  const value = completion.label;
  const hasSpace = view.state.sliceDoc(to, to + 1) === ' ';
  view.dispatch({
    changes: { from, to, insert: hasSpace ? value : `${value} ` },
    selection: { anchor: from + value.length + 1 },
    scrollIntoView: true,
    userEvent: 'input.complete',
    annotations: pickedCompletion.of(completion),
  });
}

// Updates the active command catalog inside CodeMirror so token highlights refresh without document edits.
const setCommands = StateEffect.define<Controls['commands']>();

// Highlights prompt-bound skills at whitespace boundaries and standalone commands only at offset 0.
function buildCommandDecorations(text: string, commands: Controls['commands']): DecorationSet {
  if (!commands.length || !text) return Decoration.none;
  const skills = new Set<string>();
  const standalone = new Set<string>();
  for (const cmd of commands) {
    if (cmd.kind === 'prompt_bound') skills.add(cmd.name);
    else standalone.add(cmd.name);
  }
  const mark = Decoration.mark({ class: 'sf-skill-token' });
  const ranges: Range<Decoration>[] = [];
  for (const match of text.matchAll(/\S+/g)) {
    const token = match[0];
    const start = match.index;
    if (skills.has(token) || (start === 0 && standalone.has(token))) {
      ranges.push(mark.range(start, start + token.length));
    }
  }
  return ranges.length ? Decoration.set(ranges) : Decoration.none;
}

// Keeps command token highlights synchronized with both document edits and catalog refreshes.
const commandDecorations = StateField.define<{
  commands: Controls['commands'];
  decorations: DecorationSet;
}>({
  create() {
    return { commands: [], decorations: Decoration.none };
  },
  update(value, tr) {
    let commands = value.commands;
    let commandsChanged = false;
    for (const effect of tr.effects) {
      if (effect.is(setCommands)) {
        commands = effect.value;
        commandsChanged = true;
      }
    }
    if (!tr.docChanged && !commandsChanged) return value;
    return {
      commands,
      decorations: buildCommandDecorations(tr.state.doc.toString(), commands),
    };
  },
  provide: (field) => EditorView.decorations.from(field, (value) => value.decorations),
});

// Matches an active mention or slash trigger at pos, requiring whitespace or line boundaries around both triggers.
function matchTrigger(
  state: EditorState,
  pos: number,
  completionMode: 'all' | 'files-only' | 'none',
  hasCommands: boolean,
): { kind: '@' | '/'; from: number; text: string } | null {
  if (completionMode === 'none') return null;
  const line = state.doc.lineAt(pos);
  const before = line.text.slice(0, pos - line.from);
  const after = pos < state.doc.length ? state.sliceDoc(pos, pos + 1) : '';
  // Ignore triggers glued to following text (for example emails, paths, or mid-word edits).
  if (after && !/\s/.test(after)) return null;
  const mention = /(?:^|\s)(@[^\s@]*)$/.exec(before);
  if (mention) {
    const token = mention[1] ?? '';
    return { kind: '@', from: pos - token.length, text: token };
  }
  if (completionMode !== 'all' || !hasCommands) return null;
  const slash = /(?:^|\s)(\/[^\s/]*)$/.exec(before);
  if (!slash) return null;
  const token = slash[1] ?? '';
  return { kind: '/', from: pos - token.length, text: token };
}

// Navigates from an active mention by replacing only its token, not inserting a file reference.
function drillMention(view: EditorView, completion: Completion): boolean {
  if (view.state.readOnly || completionStatus(view.state) !== 'active') return false;
  const navPath = mentionDrillPath(completion);
  const { head } = view.state.selection.main;
  const match = matchTrigger(view.state, head, 'files-only', false);
  if (!navPath || !match || !currentCompletions(view.state).includes(completion)) return false;
  const token = `@${navPath}`;
  closeCompletion(view);
  view.dispatch({
    changes: { from: match.from, to: head, insert: token },
    selection: { anchor: match.from + token.length },
    userEvent: 'input.complete',
  });
  return startCompletion(view);
}

// Inserts one independently undoable edit at the live selection and focuses the draft.
function insertReference(view: EditorView, reference: string) {
  if (view.state.readOnly || !reference) return;
  const { from, to } = view.state.selection.main;
  const before = from > 0 ? view.state.sliceDoc(from - 1, from) : '';
  const after = view.state.sliceDoc(to, to + 1);
  // Square brackets can be literal filename characters, unlike the other opening delimiters.
  const lead = before && !/[\s({]/.test(before) ? ' ' : '';
  const trail = after && !/[\s.,;:!?)\]}]/.test(after) ? ' ' : '';
  view.dispatch({
    changes: { from, to, insert: `${lead}${reference}${trail}` },
    selection: { anchor: from + lead.length + reference.length },
    annotations: isolateHistory.of('full'),
    scrollIntoView: true,
    userEvent: 'input',
  });
  view.focus();
}

// Keeps CodeMirror synchronized with its owning draft without taking over submission.
export function DraftEditor(props: Props) {
  const node = useRef<HTMLDivElement>(null);
  const view = useRef<EditorView | null>(null);
  const latest = useRef(props);
  const disabled = !!props.disabled;
  const placeholderText = props.placeholderText;
  const completionMode = props.completionMode ?? 'all';
  useImperativeHandle(
    props.ref,
    () => ({
      insertReference(reference) {
        if (view.current) insertReference(view.current, reference);
      },
    }),
    [],
  );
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
          if (query.endsWith('/') && result.items.length === 0) {
            if (context.view?.hasFocus)
              context.view.dispatch({
                effects: showEmptyMention.of(emptyMentionTooltip(match.from)),
              });
            return null;
          }
          const section = result.truncated
            ? {
                name: 'more-matches',
                header: () => {
                  const el = document.createElement('li');
                  el.className = 'sf-mention-hint';
                  el.textContent = moreMentionsHint;
                  return el;
                },
              }
            : undefined;
          return {
            from: match.from,
            filter: false,
            options: result.items.map((item) => {
              const { text: label } = buildFileReference({
                absPath: item.abs_path,
                baseDir: result.base_path || undefined,
                isDir: item.kind === 'dir',
              });
              const option: Completion = { label, section, apply: applyWithTrailingSpace };
              mentionMeta.set(option, { item, query });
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
          const option: Completion = {
            label: c.name,
            section: skill ? { name: 'Skills', rank: 0 } : { name: 'Commands', rank: 1 },
            apply: applyWithTrailingSpace,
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
        // Keep recognized invocations editable while distinguishing them from surrounding text.
        commandDecorations.init((state) => {
          const initialCommands = latest.current.commands ?? [];
          return {
            commands: initialCommands,
            decorations: buildCommandDecorations(state.doc.toString(), initialCommands),
          };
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
              emptyMention,
              EditorView.domEventHandlers({
                blur(_event, view) {
                  if (view.state.field(emptyMention))
                    view.dispatch({ effects: showEmptyMention.of(null) });
                },
              }),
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
                tooltipClass: (state) =>
                  currentCompletions(state).some(mentionDrillPath)
                    ? `${completionTooltipClass} ${drillTooltipClass}`
                    : completionTooltipClass,
                addToOptions: [
                  {
                    position: 20,
                    render(completion) {
                      const meta = mentionMeta.get(completion);
                      if (!meta) return null;
                      return renderMentionIcon(meta.item.kind === 'dir');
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
                  {
                    position: 100,
                    render(completion, _state, view) {
                      const item = mentionMeta.get(completion)?.item;
                      return item && mentionDrillPath(completion)
                        ? renderMentionDrill(item.name, () => drillMention(view, completion))
                        : null;
                    },
                  },
                ],
              }),
            ],
        Prec.highest(
          EditorView.domEventHandlers({
            keydown(event, view) {
              if (disabled) return true;
              if (
                event.key === 'ArrowRight' &&
                !event.altKey &&
                !event.ctrlKey &&
                !event.metaKey &&
                !event.shiftKey
              ) {
                if (event.isComposing || event.keyCode === 229 || view.composing || event.repeat)
                  return false;
                const option = selectedCompletion(view.state);
                return !!option && drillMention(view, option);
              }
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
                if (view.state.field(emptyMention, false)) return true;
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
                if (view.state.field(emptyMention, false)) {
                  view.dispatch({ effects: showEmptyMention.of(null) });
                  return true;
                }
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
                !!option &&
                commandMeta.has(option) &&
                option.label.startsWith('/') &&
                tr.state.sliceDoc(0, tr.state.selection.main.head).trimEnd() === option.label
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
    const docChanged = cm.state.doc.toString() !== props.text;
    const commandsChanged = old.commands !== props.commands;
    if (docChanged || commandsChanged) {
      cm.dispatch({
        ...(docChanged
          ? { changes: { from: 0, to: cm.state.doc.length, insert: props.text } }
          : {}),
        ...(commandsChanged ? { effects: setCommands.of(props.commands ?? []) } : {}),
        annotations: Transaction.addToHistory.of(false),
      });
    }
    if ((old.task !== props.task || commandsChanged) && completionStatus(cm.state))
      closeCompletion(cm);
  });
  return <div ref={node} className="sf-draft" />;
}
