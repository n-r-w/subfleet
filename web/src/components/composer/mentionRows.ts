import type { MentionItem } from '../../api/types';
import { fileNameParts } from '../../utils/fileName';
import { matchRanges, mentionHighlightQueries } from '../../utils/mentions';
import draftEditorStyles from './DraftEditor.module.css';

// Daemon suggestion and the query whose matches the popup highlights.
export interface MentionMeta {
  /** Structured target and display data. */
  item: MentionItem;
  /** Search text after the @ trigger. */
  query: string;
}

// Quiet chrome used only for drillable directory options.
const drillGlyph = '›';
const drillTitle = 'Browse into folder (→)';
const drillLabel = (name: string) => `Browse into ${name}`;

/** Renders matching parts of a completion label as highlighted text. */
export function renderHighlighted(
  text: string,
  query: string,
  from = 0,
  to = text.length,
): DocumentFragment {
  const frag = document.createDocumentFragment();
  const ranges = matchRanges(text, query);
  let pos = from;
  for (const [rangeStart, rangeEnd] of ranges) {
    const start = Math.max(from, rangeStart);
    const end = Math.min(to, rangeEnd);
    if (start >= end) continue;
    if (start > pos) frag.append(text.slice(pos, start));
    const mark = document.createElement('mark');
    mark.className = draftEditorStyles.mentionMatch as string;
    mark.textContent = text.slice(start, end);
    frag.append(mark);
    pos = end;
  }
  if (pos < to) frag.append(text.slice(pos, to));
  return frag;
}

/** Renders the leading icon for a file or directory suggestion. */
export function renderMentionIcon(isDir: boolean): HTMLElement {
  const span = document.createElement('span');
  span.className = draftEditorStyles.mentionIcon as string;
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

// Displays the structured name and parent context independently of the insertion format.
export function renderMentionBody({ item, query }: MentionMeta): HTMLElement {
  const { kind, name, parent } = item;
  const fragments = mentionHighlightQueries(query);
  const row = document.createElement('span');
  row.className = draftEditorStyles.mentionItem as string;
  const nameEl = document.createElement('span');
  const displayedName = kind === 'dir' && !name.endsWith('/') ? `${name}/` : name;
  const [head] = fileNameParts(displayedName);
  nameEl.className = `${draftEditorStyles.mentionName} sf-file-name-parts`;
  nameEl.title = displayedName;
  const leading = document.createElement('span');
  leading.className = 'sf-file-name-head';
  leading.append(renderHighlighted(displayedName, fragments.name, 0, head.length));
  const trailing = document.createElement('span');
  trailing.className = 'sf-file-name-tail';
  const ending = document.createElement('bdi');
  ending.append(renderHighlighted(displayedName, fragments.name, head.length));
  trailing.append(ending);
  nameEl.append(leading, trailing);
  row.append(nameEl);
  if (parent) {
    const parentEl = document.createElement('span');
    parentEl.className = draftEditorStyles.mentionParent as string;
    parentEl.title = parent;
    parentEl.append(renderHighlighted(parent, fragments.parent));
    row.append(parentEl);
  }
  return row;
}

/** Renders directory navigation separately from the completion row's acceptance action. */
export function renderMentionDrill(name: string, drill: () => void): HTMLButtonElement {
  const button = document.createElement('button');
  button.type = 'button';
  button.tabIndex = -1; // Tab accepts the editor's selected option; ArrowRight drills into it.
  button.className = draftEditorStyles.mentionDrill as string;
  button.setAttribute('aria-label', drillLabel(name));
  button.title = drillTitle;
  button.textContent = drillGlyph;
  button.addEventListener('mousedown', (event) => {
    event.preventDefault();
    event.stopPropagation();
    if (event.button === 0) drill();
  });
  // An assistive-technology click can arrive without a preceding pointer event.
  button.addEventListener('click', drill);
  return button;
}
