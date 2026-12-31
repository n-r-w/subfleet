/** CSS Custom Highlight API registry names shared across DOM-backed find surfaces. */
const HIGHLIGHT_MATCH = 'sf-find-match';
const HIGHLIGHT_ACTIVE = 'sf-find-active';

/** Default vertical overscan in CSS pixels when bounding Range materialization to a viewport. */
const DEFAULT_OVERSCAN_PX = 300;

/** Minimum matches inside one tall block before binary-searching visible line windows. */
const TALL_BLOCK_MATCH_THRESHOLD = 64;

/** Selector matching excluded UI chrome in conversation transcript views (summary handled dynamically). */
const CONVERSATION_EXCLUDED =
  'time, button, [role="button"], [aria-hidden="true"], .sf-tool-qualifier, .sf-payload-head, [data-tool-detail-state="loading"], [data-tool-detail-state="error"]';

/** Selector for readable thinking preview text inside collapsed conversation disclosures. */
const CONVERSATION_STEP_PREVIEW = '.sf-step-preview';

/** Selector matching excluded UI chrome in rendered Markdown previews (preserving .katex-html). */
const MARKDOWN_EXCLUDED =
  'button, [role="button"], .katex-mathml, .sf-md-diagram-tools, .sf-md-code-tools, script, style, svg, [hidden]';

/** Block elements separating independent prose regions in conversation and Markdown DOMs. */
const BLOCK_SELECTOR =
  'article, section, div, p, li, blockquote, pre, details, summary, h1, h2, h3, h4, h5, h6, td, th, dt, dd, figcaption, hr, br';

/** Canonical argument row or bounded payload hosting key/value pair parts in conversations. */
const CONVERSATION_ARGUMENT = '.sf-arg-row, .sf-payload';

/** Canonical synthetic separator joining argument keys and values in conversation search. */
const ARGUMENT_SEPARATOR = ': ';

/** Tracks the active surface owner of CSS.highlights to prevent stale cleanup races. */
let activeHighlightOwner: string | null = null;

/** One contiguous text fragment mapping projected block text back to a DOM Text node. */
export type TextRun =
  | {
      /** Character-for-character literal mapping to a DOM Text node slice. */
      kind: 'literal';
      /** Backing DOM text node. */
      node: Text;
      /** Start offset inside the projected block string. */
      textStart: number;
      /** Start offset inside the DOM Text node. */
      nodeStart: number;
      /** UTF-16 character length mapped 1:1. */
      length: number;
    }
  | {
      /** Single projected space standing for one or more collapsed HTML whitespace characters. */
      kind: 'space';
      /** Backing DOM text node. */
      node: Text;
      /** Start offset inside the projected block string (always length 1). */
      textStart: number;
      /** Inclusive start offset of the collapsed whitespace inside the DOM Text node. */
      nodeStart: number;
      /** Exclusive end offset of the collapsed whitespace inside the DOM Text node. */
      nodeEnd: number;
    }
  | {
      /** Synthetic separator inserted between paired nodes (for example, canonical key/value ': '). */
      kind: 'separator';
      /** Start offset inside the projected block string. */
      textStart: number;
      /** Length of the synthetic separator string. */
      length: number;
    };

/** Query-independent readable DOM block whose projected text can be searched repeatedly. */
export interface ProjectedBlock {
  /** Enclosing block element used for viewport intersection checks. */
  element: Element;
  /** Projected visible text of the block. */
  text: string;
  /** Ordered runs mapping projected offsets back to live DOM Text nodes. */
  runs: TextRun[];
}

/** One literal match inside a projected DOM block. */
export interface BlockMatch {
  /** Index into the caller's ProjectedBlock array. */
  blockIndex: number;
  /** Inclusive start offset in the block's projected text. */
  start: number;
  /** Exclusive end offset in the block's projected text. */
  end: number;
}

/** Projection mode controlling whitespace normalization and excluded UI chrome. */
export type DomCollectMode = 'markdown' | 'plain' | 'conversation';

/** Scroll clearance options for two-axis DOM range reveal. */
export interface RevealScrollOptions {
  /** Minimum top coordinate in viewport pixels (for example, below a floating find bar). */
  topClearance?: number;
  /** Extra padding in pixels added around the revealed range when scrolling. */
  padding?: number;
}

/** Compiles a case-insensitive literal global Unicode regular expression for the given query. */
export function compileLiteralPattern(query: string): RegExp | null {
  if (!query) return null;
  return new RegExp(query.replace(/[.*+?^${}()|[\]\\]/g, '\\$&'), 'giu');
}

/** Reports whether a conversation summary hosts readable preview text for a collapsed disclosure. */
function isCollapsedThinkingSummary(element: Element): boolean {
  if (element.tagName !== 'SUMMARY') return false;
  const parent = element.parentElement;
  if (parent?.tagName !== 'DETAILS' || (parent as HTMLDetailsElement).open) return false;
  return element.querySelector(CONVERSATION_STEP_PREVIEW) !== null;
}

/** Determines whether an element is excluded under the active DOM collection mode. */
function isExcludedElement(element: Element, mode: DomCollectMode): boolean {
  if (mode === 'conversation') {
    if (element.tagName === 'SUMMARY') return !isCollapsedThinkingSummary(element);
    return element.matches(CONVERSATION_EXCLUDED);
  }
  if (mode === 'markdown') {
    if (element.matches(MARKDOWN_EXCLUDED)) return true;
    // KaTeX marks its visible formula tree aria-hidden="true"; include .katex-html while excluding other hidden icons.
    if (element.getAttribute('aria-hidden') === 'true') {
      return !element.closest('.katex-html');
    }
  }
  return false;
}

/** Projects a sequence of Text nodes into literal or whitespace-collapsed TextRuns. */
function projectTextNodes(
  element: Element,
  nodes: readonly Text[],
  collapseWhitespace: boolean,
): ProjectedBlock | null {
  if (nodes.length === 0) return null;
  const runs: TextRun[] = [];
  let text = '';
  let pendingSpace: { node: Text; nodeStart: number; nodeEnd: number } | null = null;

  for (const node of nodes) {
    const data = node.data;
    if (!data) continue;
    if (!collapseWhitespace) {
      runs.push({
        kind: 'literal',
        node,
        textStart: text.length,
        nodeStart: 0,
        length: data.length,
      });
      text += data;
      continue;
    }

    let cursor = 0;
    while (cursor < data.length) {
      const wsMatch = /[\t\n\f\r ]+/.exec(data.slice(cursor));
      if (!wsMatch) {
        if (pendingSpace && text.length > 0) {
          runs.push({ kind: 'space', textStart: text.length, ...pendingSpace });
          text += ' ';
        }
        pendingSpace = null;
        const slice = data.slice(cursor);
        runs.push({
          kind: 'literal',
          node,
          textStart: text.length,
          nodeStart: cursor,
          length: slice.length,
        });
        text += slice;
        break;
      }

      const wsStart = cursor + wsMatch.index;
      const wsEnd = wsStart + wsMatch[0].length;
      if (wsStart > cursor) {
        if (pendingSpace && text.length > 0) {
          runs.push({ kind: 'space', textStart: text.length, ...pendingSpace });
          text += ' ';
        }
        pendingSpace = null;
        const literalLen = wsStart - cursor;
        runs.push({
          kind: 'literal',
          node,
          textStart: text.length,
          nodeStart: cursor,
          length: literalLen,
        });
        text += data.slice(cursor, wsStart);
      }
      // Record only the first whitespace slice between non-whitespace tokens; trailing spaces drop at flush.
      if (text.length > 0 && !pendingSpace) {
        pendingSpace = { node, nodeStart: wsStart, nodeEnd: wsEnd };
      }
      cursor = wsEnd;
    }
  }

  return text.length > 0 ? { element, text, runs } : null;
}

/** Collects all descendant Text nodes in document order for an annotated pair part. */
function collectAllTextNodes(root: Element): Text[] {
  const walker = document.createTreeWalker(root, NodeFilter.SHOW_TEXT);
  const nodes: Text[] = [];
  while (walker.nextNode()) {
    const node = walker.currentNode as Text;
    if (node.length > 0) nodes.push(node);
  }
  return nodes;
}

/** Builds a combined ProjectedBlock joining canonical conversation key/value parts with ': '. */
function projectArgumentPair(
  container: Element,
  key: Element,
  value: Element,
): ProjectedBlock | null {
  const keyNodes = collectAllTextNodes(key);
  const valueNodes = collectAllTextNodes(value);
  const runs: TextRun[] = [];
  let text = '';

  for (const node of keyNodes) {
    runs.push({
      kind: 'literal',
      node,
      textStart: text.length,
      nodeStart: 0,
      length: node.length,
    });
    text += node.data;
  }
  runs.push({ kind: 'separator', textStart: text.length, length: ARGUMENT_SEPARATOR.length });
  text += ARGUMENT_SEPARATOR;
  for (const node of valueNodes) {
    runs.push({
      kind: 'literal',
      node,
      textStart: text.length,
      nodeStart: 0,
      length: node.length,
    });
    text += node.data;
  }
  return text.length > ARGUMENT_SEPARATOR.length ? { element: container, text, runs } : null;
}

/** Collects query-independent readable DOM blocks under root according to the surface mode. */
export function collectReadableBlocks(root: Element, mode: DomCollectMode): ProjectedBlock[] {
  if (mode === 'plain') {
    const pres = root.matches('pre') ? [root] : Array.from(root.querySelectorAll('pre'));
    const targets = pres.length > 0 ? pres : [root];
    const blocks: ProjectedBlock[] = [];
    for (const target of targets) {
      const projected = projectTextNodes(target, collectAllTextNodes(target), false);
      if (projected) blocks.push(projected);
    }
    return blocks;
  }

  const blocks: ProjectedBlock[] = [];

  function scan(container: Element, inPre: boolean) {
    if (isExcludedElement(container, mode)) return;
    // Respect native disclosure visibility in rendered Markdown: closed <details> only displays its <summary>.
    if (
      mode === 'markdown' &&
      container.tagName === 'DETAILS' &&
      !(container as HTMLDetailsElement).open
    ) {
      const summary = Array.from(container.children).find((child) => child.tagName === 'SUMMARY');
      if (summary) scan(summary, inPre);
      return;
    }
    // Include readable thinking previews inside collapsed conversation disclosures without timestamps or icons.
    if (mode === 'conversation' && container.tagName === 'SUMMARY') {
      for (const preview of container.querySelectorAll(CONVERSATION_STEP_PREVIEW)) {
        if (isExcludedElement(preview, mode)) continue;
        const projected = projectTextNodes(preview, collectAllTextNodes(preview), false);
        if (projected) blocks.push(projected);
      }
      return;
    }
    if (mode === 'conversation' && container.matches(CONVERSATION_ARGUMENT)) {
      const key = container.querySelector('[data-arg-key]');
      const value = container.querySelector('[data-arg-value]');
      if (key && value) {
        const projected = projectArgumentPair(container, key, value);
        if (projected) blocks.push(projected);
        return;
      }
    }

    const nextInPre = inPre || container.tagName === 'PRE';
    const collapse = mode === 'markdown' && !nextInPre;
    let inlineNodes: Text[] = [];

    function flush() {
      if (inlineNodes.length === 0) return;
      const projected = projectTextNodes(container, inlineNodes, collapse);
      if (projected) blocks.push(projected);
      inlineNodes = [];
    }

    function visit(node: Node) {
      if (node instanceof Text) {
        if (node.length > 0) inlineNodes.push(node);
        return;
      }
      if (!(node instanceof Element)) return;
      if (isExcludedElement(node, mode)) {
        // Never allow a single DOM Range to bridge excluded inline text.
        if (node.textContent) flush();
        return;
      }
      if (node.matches(BLOCK_SELECTOR) && !node.closest('.katex-html')) {
        flush();
        scan(node, nextInPre);
        return;
      }
      node.childNodes.forEach(visit);
    }

    container.childNodes.forEach(visit);
    flush();
  }

  scan(root, root.tagName === 'PRE');
  return blocks;
}

/** Finds all literal matches across projected blocks in top-to-bottom document order. */
export function findBlockMatches(blocks: readonly ProjectedBlock[], pattern: RegExp): BlockMatch[] {
  const matches: BlockMatch[] = [];
  for (let blockIndex = 0; blockIndex < blocks.length; blockIndex += 1) {
    const block = blocks[blockIndex];
    if (!block) continue;
    const { text } = block;
    pattern.lastIndex = 0;
    let match = pattern.exec(text);
    while (match !== null) {
      const len = match[0].length;
      if (len === 0) break;
      matches.push({ blockIndex, start: match.index, end: match.index + len });
      match = pattern.exec(text);
    }
  }
  return matches;
}

/** Returns the end offset inside the projected string for a TextRun. */
function runTextEnd(run: TextRun): number {
  return run.textStart + (run.kind === 'space' ? 1 : run.length);
}

/** Finds the first TextRun index whose end offset exceeds start via binary search. */
function findFirstRunIndex(runs: readonly TextRun[], start: number): number {
  let lo = 0;
  let hi = runs.length;
  while (lo < hi) {
    const mid = (lo + hi) >>> 1;
    const run = runs[mid];
    if (run && runTextEnd(run) <= start) {
      lo = mid + 1;
    } else {
      hi = mid;
    }
  }
  return lo;
}

/** Materializes live DOM Range segments for a single block match without mutating the DOM. */
export function materializeBlockMatch(block: ProjectedBlock, start: number, end: number): Range[] {
  const ranges: Range[] = [];
  let rangeStartNode: Text | null = null;
  let rangeStartOffset = 0;
  let rangeEndNode: Text | null = null;
  let rangeEndOffset = 0;

  function commitRange() {
    if (!rangeStartNode || !rangeEndNode) return;
    const range = new Range();
    range.setStart(rangeStartNode, rangeStartOffset);
    range.setEnd(rangeEndNode, rangeEndOffset);
    ranges.push(range);
    rangeStartNode = null;
    rangeEndNode = null;
  }

  for (let i = findFirstRunIndex(block.runs, start); i < block.runs.length; i += 1) {
    const run = block.runs[i];
    if (!run) continue;
    const textEnd = runTextEnd(run);
    if (run.textStart >= end) break;

    if (run.kind === 'separator') {
      commitRange();
      continue;
    }

    const overlapStart = Math.max(start, run.textStart);
    const overlapEnd = Math.min(end, textEnd);
    const domStart =
      run.kind === 'space' ? run.nodeStart : run.nodeStart + (overlapStart - run.textStart);
    const domEnd =
      run.kind === 'space' ? run.nodeEnd : run.nodeStart + (overlapEnd - run.textStart);

    if (!rangeStartNode) {
      rangeStartNode = run.node;
      rangeStartOffset = domStart;
    }
    rangeEndNode = run.node;
    rangeEndOffset = domEnd;
  }

  commitRange();
  return ranges;
}

/** Probes the viewport DOMRect of one match inside a block, or null if layout rects are unmeasured. */
function probeMatchRect(block: ProjectedBlock, hit: BlockMatch): DOMRect | null {
  const first = materializeBlockMatch(block, hit.start, hit.end)[0];
  if (!first) return null;
  const rect = first.getBoundingClientRect();
  if (rect.height === 0 && rect.width === 0 && rect.top === 0 && rect.bottom === 0) return null;
  return rect;
}

/** Binary-searches sorted matches inside one tall block to isolate the vertically visible window. */
function findVisibleMatchWindow(
  block: ProjectedBlock,
  matches: readonly BlockMatch[],
  groupStart: number,
  groupEnd: number,
  minY: number,
  maxY: number,
): [number, number] | null {
  const midHit = matches[(groupStart + groupEnd) >>> 1];
  if (!midHit || !probeMatchRect(block, midHit)) return null;

  // Lower bound: first match whose bottom edge reaches minY.
  let lo = groupStart;
  let hi = groupEnd;
  while (lo < hi) {
    const mid = (lo + hi) >>> 1;
    const hit = matches[mid];
    const rect = hit ? probeMatchRect(block, hit) : null;
    if (rect && rect.bottom < minY) {
      lo = mid + 1;
    } else {
      hi = mid;
    }
  }
  const firstVisible = lo;
  if (firstVisible >= groupEnd) return [groupEnd, groupEnd];

  // Upper bound: first match strictly below maxY.
  lo = firstVisible;
  hi = groupEnd;
  while (lo < hi) {
    const mid = (lo + hi) >>> 1;
    const hit = matches[mid];
    const rect = hit ? probeMatchRect(block, hit) : null;
    if (rect && rect.top <= maxY) {
      lo = mid + 1;
    } else {
      hi = mid;
    }
  }
  return [firstVisible, lo];
}

/** Materializes viewport-bounded non-active and active DOM ranges across projected blocks. */
export function buildBoundedHighlightRanges(
  blocks: readonly ProjectedBlock[],
  matches: readonly BlockMatch[],
  activeIndex: number,
  viewportRect?: DOMRect | null,
  overscanPx = DEFAULT_OVERSCAN_PX,
): { matches: Range[]; active: Range[] } {
  const nonActive: Range[] = [];
  const active: Range[] = [];
  const hasViewport = Boolean(viewportRect && (viewportRect.height > 0 || viewportRect.width > 0));
  const minY = viewportRect ? viewportRect.top - overscanPx : 0;
  const maxY = viewportRect ? viewportRect.bottom + overscanPx : 0;

  function emitMatch(block: ProjectedBlock, hit: BlockMatch, isActive: boolean) {
    const materialized = materializeBlockMatch(block, hit.start, hit.end);
    const target = isActive ? active : nonActive;
    for (const range of materialized) target.push(range);
  }

  let groupStart = 0;
  while (groupStart < matches.length) {
    const firstHit = matches[groupStart];
    if (!firstHit) {
      groupStart += 1;
      continue;
    }
    const blockIndex = firstHit.blockIndex;
    let groupEnd = groupStart + 1;
    while (groupEnd < matches.length && matches[groupEnd]?.blockIndex === blockIndex) {
      groupEnd += 1;
    }

    const block = blocks[blockIndex];
    if (!block) {
      groupStart = groupEnd;
      continue;
    }

    const activeInGroup = activeIndex >= groupStart && activeIndex < groupEnd;
    if (!hasViewport || !viewportRect) {
      for (let i = groupStart; i < groupEnd; i += 1) {
        const hit = matches[i];
        if (hit) emitMatch(block, hit, i === activeIndex);
      }
      groupStart = groupEnd;
      continue;
    }

    const blockRect = block.element.getBoundingClientRect();
    const blockMeasured =
      blockRect.height > 0 || blockRect.width > 0 || blockRect.top !== 0 || blockRect.left !== 0;
    const blockVisible = blockMeasured && blockRect.bottom >= minY && blockRect.top <= maxY;

    if (!blockVisible) {
      if (activeInGroup) {
        const activeHit = matches[activeIndex];
        if (activeHit) emitMatch(block, activeHit, true);
      }
      groupStart = groupEnd;
      continue;
    }

    // Bound dense tall blocks (for example, large rendered code fences) to their visible vertical slice.
    let windowStart = groupStart;
    let windowEnd = groupEnd;
    if (
      groupEnd - groupStart > TALL_BLOCK_MATCH_THRESHOLD &&
      blockRect.height > viewportRect.height + overscanPx * 2
    ) {
      const clipMinY =
        block.element instanceof HTMLElement &&
        block.element.scrollHeight > block.element.clientHeight
          ? Math.max(minY, blockRect.top - overscanPx)
          : minY;
      const clipMaxY =
        block.element instanceof HTMLElement &&
        block.element.scrollHeight > block.element.clientHeight
          ? Math.min(maxY, blockRect.bottom + overscanPx)
          : maxY;
      const bounded = findVisibleMatchWindow(
        block,
        matches,
        groupStart,
        groupEnd,
        clipMinY,
        clipMaxY,
      );
      if (bounded) {
        [windowStart, windowEnd] = bounded;
      }
    }

    let emittedActive = false;
    for (let i = windowStart; i < windowEnd; i += 1) {
      const hit = matches[i];
      if (!hit) continue;
      const isActive = i === activeIndex;
      if (isActive) emittedActive = true;
      emitMatch(block, hit, isActive);
    }
    if (activeInGroup && !emittedActive) {
      const activeHit = matches[activeIndex];
      if (activeHit) emitMatch(block, activeHit, true);
    }

    groupStart = groupEnd;
  }

  return { matches: nonActive, active };
}

/** Populates a Highlight entry iteratively so large match counts never overflow argument stacks. */
function buildHighlight(ranges: readonly Range[]): Highlight | null {
  if (ranges.length === 0 || typeof globalThis.Highlight === 'undefined') return null;
  const highlight = new globalThis.Highlight();
  for (const range of ranges) {
    highlight.add(range);
  }
  return highlight;
}

/** Updates owner-scoped CSS.highlights entries iteratively without spread stack limits. */
export function setFindHighlights(
  ownerId: string,
  ranges: { matches: readonly Range[]; active: readonly Range[] },
): void {
  const registry = globalThis.CSS?.highlights;
  if (!registry) return;
  activeHighlightOwner = ownerId;

  const matchHighlight = buildHighlight(ranges.matches);
  if (matchHighlight) registry.set(HIGHLIGHT_MATCH, matchHighlight);
  else registry.delete(HIGHLIGHT_MATCH);

  const activeHighlight = buildHighlight(ranges.active);
  if (activeHighlight) registry.set(HIGHLIGHT_ACTIVE, activeHighlight);
  else registry.delete(HIGHLIGHT_ACTIVE);
}

/** Clears CSS.highlights entries only if owned by the specified surface owner. */
export function clearOwnedHighlights(ownerId: string): void {
  if (activeHighlightOwner !== ownerId) return;
  activeHighlightOwner = null;
  const registry = globalThis.CSS?.highlights;
  if (!registry) return;
  registry.delete(HIGHLIGHT_MATCH);
  registry.delete(HIGHLIGHT_ACTIVE);
}

/** Adjusts one scrollport along vertical and horizontal axes so a Range rect is visible with clearance. */
export function revealRangeInScroller(
  range: Range,
  scroller: HTMLElement,
  options: RevealScrollOptions = {},
): boolean {
  const rect = range.getBoundingClientRect();
  const scrollerRect = scroller.getBoundingClientRect();
  const pad = options.padding ?? 0;
  let verticalOk = true;

  if (
    rect.height > 0 &&
    scroller.clientHeight > 0 &&
    scroller.scrollHeight > scroller.clientHeight
  ) {
    const insetTop = scrollerRect.top + scroller.clientTop;
    const startY = Math.max(insetTop + pad, options.topClearance ?? 0);
    const endY = insetTop + scroller.clientHeight - pad;
    const beforeTop = scroller.scrollTop;
    const deltaY =
      rect.top < startY || rect.height > endY - startY
        ? rect.top - startY
        : Math.max(0, rect.bottom - endY);
    if (deltaY) scroller.scrollTop += deltaY;
    verticalOk = Math.abs(scroller.scrollTop - beforeTop - deltaY) <= 1;
  }

  if (rect.width > 0 && scroller.clientWidth > 0 && scroller.scrollWidth > scroller.clientWidth) {
    const insetLeft = scrollerRect.left + scroller.clientLeft;
    const startX = insetLeft + pad;
    const endX = insetLeft + scroller.clientWidth - pad;
    const deltaX =
      rect.left < startX || rect.width > endX - startX
        ? rect.left - startX
        : Math.max(0, rect.right - endX);
    if (deltaX) scroller.scrollLeft += deltaX;
  }

  return verticalOk;
}

/** Reports whether an element can scroll along at least one axis. */
function isScrollableElement(element: HTMLElement): boolean {
  const style = window.getComputedStyle(element);
  const canScrollY =
    element.scrollHeight > element.clientHeight &&
    (style.overflowY === 'auto' || style.overflowY === 'scroll' || element.scrollTop > 0);
  const canScrollX =
    element.scrollWidth > element.clientWidth &&
    (style.overflowX === 'auto' || style.overflowX === 'scroll' || element.scrollLeft > 0);
  return canScrollY || canScrollX;
}

/** Reveals a DOM Range through nested scrollports from inner to outer on both axes. */
export function revealRangeInScrollports(
  range: Range,
  stopAt: HTMLElement | null,
  options: RevealScrollOptions = {},
): void {
  let node: HTMLElement | null =
    range.startContainer instanceof HTMLElement
      ? range.startContainer
      : range.startContainer.parentElement;

  while (node) {
    const isStop = node === stopAt;
    if (isStop || isScrollableElement(node)) {
      revealRangeInScroller(range, node, isStop ? options : { padding: options.padding });
    }
    if (isStop) break;
    node = node.parentElement;
  }
}
