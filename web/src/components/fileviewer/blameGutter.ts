import { type Extension, StateEffect, StateField } from '@codemirror/state';
import { type EditorView, GutterMarker, gutter } from '@codemirror/view';
import type { WebFileBlameCommit, WebFileBlameResponse } from '../../api/types';
import { formatCalendarDate } from '../../utils/time';
import { blameAgeBucket } from './blame';
import './BlameGutter.css';

/** Attribution label for lines modified in the working tree. */
const UNCOMMITTED_LABEL = 'Uncommitted';

/** Accessible label describing one blame gutter line button. */
const blameLineLabel = (line: number) => `Git blame for line ${line}`;

/** Resolved attribution entry for one 1-based source line. */
export interface BlameLineEntry {
  /** 1-based source line number. */
  line: number;
  /** Zero-based index of the contiguous attribution block. */
  blockIndex: number;
  /** True for the first line of a contiguous block (renders author + date). */
  isBlockStart: boolean;
  /** Commit metadata when committed; undefined for uncommitted lines. */
  commit?: WebFileBlameCommit;
  /** True when the line is attributed to uncommitted working-tree changes. */
  uncommitted: boolean;
  /** Relative recency band for committed attribution. */
  age?: 'recent' | 'mid' | 'old';
}

/** Indexed lookup structure mapping 1-based source lines to blame metadata. */
export interface BlameIndex {
  /** Returns attribution metadata for a 1-based line number, or undefined if out of range. */
  lineAt: (line: number) => BlameLineEntry | undefined;
}

/** Builds a fast O(log B) lookup index from a WebFileBlameResponse. */
export function indexFileBlame(blame: WebFileBlameResponse, nowMs = Date.now()): BlameIndex {
  const commits = new Map(blame.commits.map((commit) => [commit.oid, commit]));
  const ages = new Map<string, 'recent' | 'mid' | 'old'>();
  for (const commit of blame.commits) {
    ages.set(commit.oid, blameAgeBucket(commit.authored_at, nowMs));
  }
  const blocks = blame.blocks;

  return {
    lineAt(line: number): BlameLineEntry | undefined {
      if (line < 1 || line > blame.line_count || blocks.length === 0) return undefined;
      let lo = 0;
      let hi = blocks.length - 1;
      while (lo <= hi) {
        const mid = (lo + hi) >> 1;
        const block = blocks[mid];
        if (!block) break;
        if (line < block.start_line) hi = mid - 1;
        else if (line > block.end_line) lo = mid + 1;
        else {
          const commit = block.commit_oid ? commits.get(block.commit_oid) : undefined;
          return {
            line,
            blockIndex: mid,
            isBlockStart: line === block.start_line,
            commit,
            uncommitted: !block.commit_oid,
            age: block.commit_oid ? ages.get(block.commit_oid) : undefined,
          };
        }
      }
      return undefined;
    },
  };
}

/** State effect updating the hovered attribution block index for group highlighting. */
const setHoveredBlockEffect = StateEffect.define<number | null>();

/** State field tracking the currently hovered attribution block index. */
const hoveredBlockField = StateField.define<number | null>({
  create: () => null,
  update(value, tr) {
    for (const effect of tr.effects) {
      if (effect.is(setHoveredBlockEffect)) return effect.value;
    }
    return value;
  },
});

/** CodeMirror GutterMarker rendering one aligned attribution cell left of line numbers. */
class BlameGutterMarker extends GutterMarker {
  /** Resolved line attribution entry. */
  readonly entry: BlameLineEntry;
  /** Whether this line's block is hovered. */
  readonly hovered: boolean;
  /** Whether this line's block owns the open Commit Details popover. */
  readonly active: boolean;

  /** Captures the line attribution entry and highlight flags for this gutter cell. */
  constructor(entry: BlameLineEntry, hovered: boolean, active: boolean) {
    super();
    this.entry = entry;
    this.hovered = hovered;
    this.active = active;
  }

  /** Reuses existing gutter DOM nodes when attribution metadata and hover/active states match. */
  override eq(other: GutterMarker): boolean {
    if (!(other instanceof BlameGutterMarker)) return false;
    return (
      this.entry.line === other.entry.line &&
      this.entry.blockIndex === other.entry.blockIndex &&
      this.entry.isBlockStart === other.entry.isBlockStart &&
      this.entry.uncommitted === other.entry.uncommitted &&
      this.entry.commit?.oid === other.entry.commit?.oid &&
      this.entry.age === other.entry.age &&
      this.hovered === other.hovered &&
      this.active === other.active
    );
  }

  /** Builds the pointer-clickable blame gutter cell excluded from sequential Tab order. */
  override toDOM(): HTMLElement {
    const { entry } = this;
    const cell = document.createElement('div');
    const classes = ['sf-cm-blame-cell'];
    if (entry.isBlockStart) classes.push('block-start');
    if (entry.uncommitted) classes.push('is-uncommitted');
    if (this.hovered) classes.push('group-hover');
    if (this.active) classes.push('group-active');
    cell.className = classes.join(' ');
    cell.dataset.line = String(entry.line);
    cell.dataset.block = String(entry.blockIndex);
    if (entry.age) cell.dataset.age = entry.age;

    const btn = document.createElement('button');
    btn.type = 'button';
    btn.tabIndex = -1;
    btn.className = 'sf-blame-btn';
    btn.setAttribute('aria-label', blameLineLabel(entry.line));

    if (entry.isBlockStart) {
      const author = document.createElement('span');
      author.className = 'sf-blame-author';
      if (entry.uncommitted) {
        author.textContent = UNCOMMITTED_LABEL;
        author.title = UNCOMMITTED_LABEL;
        btn.append(author);
      } else if (entry.commit) {
        author.textContent = entry.commit.author;
        author.title = entry.commit.author;
        const date = document.createElement('span');
        date.className = 'sf-blame-date';
        date.textContent = formatCalendarDate(entry.commit.authored_at);
        btn.append(author, date);
      }
    }
    cell.append(btn);
    return cell;
  }
}

/** Configuration for mounting the native CodeMirror 6 Git blame gutter extension. */
export interface BlameGutterOptions {
  /** Verified attribution index for the current clean source snapshot. */
  index: BlameIndex;
  /** Currently active attribution block index whose popover is open, if any. */
  activeBlock: number | null;
  /** Invoked when the user clicks a gutter cell to inspect commit or working-tree details. */
  onSelectLine: (entry: BlameLineEntry, target: HTMLElement) => void;
}

/** Creates a native CodeMirror 6 gutter extension positioned immediately before lineNumbers(). */
export function createBlameGutterExtension({
  index,
  activeBlock,
  onSelectLine,
}: BlameGutterOptions): Extension {
  const resolveCell = (event: Event) => {
    const target = event.target instanceof Element ? event.target : null;
    return target?.closest<HTMLElement>('.sf-cm-blame-cell') ?? null;
  };

  return [
    hoveredBlockField,
    gutter({
      class: 'sf-cm-blame-gutter',
      lineMarker(view, line) {
        const number = view.state.doc.lineAt(line.from).number;
        const entry = index.lineAt(number);
        if (!entry) return null;
        const hovered = view.state.field(hoveredBlockField) === entry.blockIndex;
        const active = activeBlock !== null && activeBlock === entry.blockIndex;
        return new BlameGutterMarker(entry, hovered, active);
      },
      lineMarkerChange(update) {
        return update.transactions.some((tr) =>
          tr.effects.some((effect) => effect.is(setHoveredBlockEffect)),
        );
      },
      domEventHandlers: {
        click(_view: EditorView, _line, event: Event) {
          const cell = resolveCell(event);
          if (!cell) return false;
          const lineNumber = Number(cell.dataset.line);
          const entry = index.lineAt(lineNumber);
          if (!entry) return false;
          const button = cell.querySelector<HTMLElement>('.sf-blame-btn') ?? cell;
          onSelectLine(entry, button);
          return true;
        },
        mouseover(view: EditorView, _line, event: Event) {
          const cell = resolveCell(event);
          const block = cell ? Number(cell.dataset.block) : null;
          const next = block !== null && Number.isInteger(block) ? block : null;
          if (view.state.field(hoveredBlockField) !== next) {
            view.dispatch({ effects: setHoveredBlockEffect.of(next) });
          }
          return false;
        },
        mouseleave(view: EditorView) {
          if (view.state.field(hoveredBlockField) !== null) {
            view.dispatch({ effects: setHoveredBlockEffect.of(null) });
          }
          return false;
        },
      },
    }),
  ];
}
