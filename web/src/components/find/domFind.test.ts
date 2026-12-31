import { describe, expect, it, vi } from 'vitest';
import {
  buildBoundedHighlightRanges,
  clearOwnedHighlights,
  collectReadableBlocks,
  compileLiteralPattern,
  findBlockMatches,
  materializeBlockMatch,
  revealRangeInScrollports,
  setFindHighlights,
} from './domFind';

describe('domFind', () => {
  // Escapes regex metacharacters cleanly and performs case-insensitive Unicode matching.
  it('compiles escaped literal patterns case-insensitively', () => {
    // Arrange a query with regex metacharacters.
    const pattern = compileLiteralPattern('foo.bar[0]+(a)');
    expect(pattern).not.toBeNull();
    if (!pattern) return;

    // Act & Assert matching literal uppercase text while rejecting regex wildcard matches.
    expect('prefix FOO.BAR[0]+(A) suffix'.match(pattern)).toEqual(['FOO.BAR[0]+(A)']);
    expect('prefix FOOXBAR0 suffix'.match(pattern)).toBeNull();
    expect(compileLiteralPattern('')).toBeNull();
  });

  // Projects Markdown prose with collapsed HTML whitespace while keeping <pre> literal and excluding .katex-mathml / buttons.
  it('projects Markdown blocks with collapsed prose whitespace, literal pre, KaTeX HTML inclusion, and chrome exclusion', () => {
    // Arrange rendered Markdown DOM containing prose, inline code, pre block, KaTeX, and copy button chrome.
    const root = document.createElement('div');
    root.innerHTML = `
      <p>  Alpha   \n  <code>beta</code>   gamma </p>
      <pre><code>alpha  beta</code></pre>
      <span class="katex">
        <span class="katex-mathml">formula-hidden</span>
        <span class="katex-html" aria-hidden="true">formula-visible</span>
      </span>
      <div class="sf-md-diagram-tools"><button type="button">Alpha</button></div>
    `;

    // Act by collecting readable Markdown blocks and searching prose across collapsed whitespace.
    const blocks = collectReadableBlocks(root, 'markdown');
    const prosePattern = compileLiteralPattern('alpha beta');
    const doubleSpacePattern = compileLiteralPattern('alpha  beta');
    const mathVisiblePattern = compileLiteralPattern('formula-visible');
    const mathHiddenPattern = compileLiteralPattern('formula-hidden');
    if (!prosePattern || !doubleSpacePattern || !mathVisiblePattern || !mathHiddenPattern) {
      throw new Error('Expected compiled patterns');
    }

    const proseMatches = findBlockMatches(blocks, prosePattern);
    const literalMatches = findBlockMatches(blocks, doubleSpacePattern);
    const visibleMathMatches = findBlockMatches(blocks, mathVisiblePattern);
    const hiddenMathMatches = findBlockMatches(blocks, mathHiddenPattern);

    // Assert prose matched collapsed spaces, pre matched literal double spaces, KaTeX HTML matched, and mathml/buttons were excluded.
    expect(proseMatches).toHaveLength(1);
    const firstProse = proseMatches[0];
    const proseBlock = firstProse ? blocks[firstProse.blockIndex] : undefined;
    if (!firstProse || !proseBlock) throw new Error('Expected matched prose block');
    const proseRanges = materializeBlockMatch(proseBlock, firstProse.start, firstProse.end);
    expect(proseRanges).toHaveLength(1);
    expect(proseRanges[0]?.toString().replace(/\s+/g, ' ')).toBe('Alpha beta');

    expect(literalMatches).toHaveLength(1);
    expect(visibleMathMatches).toHaveLength(1);
    expect(hiddenMathMatches).toHaveLength(0);
  });

  // Bounds Range materialization to visible blocks plus active match and enforces owner-scoped CSS.highlights cleanup.
  it('bounds highlight materialization to the viewport and protects active owner highlights on stale cleanup', () => {
    // Arrange three blocks where only block 0 is visible and block 2 holds the active match.
    const root = document.createElement('div');
    root.innerHTML = '<pre>hit one</pre><pre>hit two</pre><pre>hit three</pre>';
    const [pre0, pre1, pre2] = Array.from(root.querySelectorAll('pre'));
    if (!pre0 || !pre1 || !pre2) throw new Error('Expected 3 pre blocks');
    vi.spyOn(pre0, 'getBoundingClientRect').mockReturnValue(new DOMRect(0, 50, 400, 20));
    vi.spyOn(pre1, 'getBoundingClientRect').mockReturnValue(new DOMRect(0, 1500, 400, 20));
    vi.spyOn(pre2, 'getBoundingClientRect').mockReturnValue(new DOMRect(0, 3000, 400, 20));

    const highlights = new Map<string, Set<Range>>();
    vi.stubGlobal('CSS', { ...globalThis.CSS, highlights });
    vi.stubGlobal('Highlight', Set);

    try {
      const blocks = collectReadableBlocks(root, 'plain');
      const pattern = compileLiteralPattern('hit');
      if (!pattern) throw new Error('Expected pattern');
      const matches = findBlockMatches(blocks, pattern);

      // Act by building viewport-bounded ranges with activeIndex=2 (off-screen).
      const { matches: nonActive, active } = buildBoundedHighlightRanges(
        blocks,
        matches,
        2,
        new DOMRect(0, 0, 800, 400),
        100,
      );

      // Assert visible block 0 is in nonActive, far off-screen block 1 is skipped, and off-screen active block 2 is materialized.
      expect(nonActive).toHaveLength(1);
      expect(active).toHaveLength(1);

      // Act by painting owner B over owner A, then clearing stale owner A.
      setFindHighlights('owner-a', { matches: nonActive, active });
      setFindHighlights('owner-b', { matches: [], active });
      clearOwnedHighlights('owner-a');

      // Assert stale owner A cleanup did not erase owner B's highlights, while owner B cleanup does.
      expect(highlights.get('sf-find-active')?.size).toBe(1);
      clearOwnedHighlights('owner-b');
      expect(highlights.has('sf-find-active')).toBe(false);
    } finally {
      vi.restoreAllMocks();
      vi.unstubAllGlobals();
    }
  });

  // Reveals a range across inner horizontal and outer vertical scrollports with top clearance.
  it('reveals ranges on both axes from inner to outer scrollports honoring top clearance', () => {
    // Arrange an outer vertical scroller containing an inner horizontal scroller and target text.
    const outer = document.createElement('div');
    const inner = document.createElement('pre');
    inner.style.overflowX = 'auto';
    outer.style.overflowY = 'auto';
    const textNode = document.createTextNode('long horizontal match');
    inner.appendChild(textNode);
    outer.appendChild(inner);
    document.body.appendChild(outer);

    const range = new Range();
    range.setStart(textNode, 16);
    range.setEnd(textNode, 21);

    vi.spyOn(inner, 'clientWidth', 'get').mockReturnValue(200);
    vi.spyOn(inner, 'scrollWidth', 'get').mockReturnValue(800);
    vi.spyOn(inner, 'clientHeight', 'get').mockReturnValue(40);
    vi.spyOn(inner, 'scrollHeight', 'get').mockReturnValue(40);
    vi.spyOn(outer, 'clientHeight', 'get').mockReturnValue(300);
    vi.spyOn(outer, 'scrollHeight', 'get').mockReturnValue(1000);
    vi.spyOn(outer, 'clientWidth', 'get').mockReturnValue(400);
    vi.spyOn(outer, 'scrollWidth', 'get').mockReturnValue(400);

    vi.spyOn(inner, 'getBoundingClientRect').mockReturnValue(new DOMRect(0, 100, 200, 40));
    vi.spyOn(outer, 'getBoundingClientRect').mockReturnValue(new DOMRect(0, 0, 400, 300));
    vi.spyOn(range, 'getBoundingClientRect').mockImplementation(
      () => new DOMRect(500 - inner.scrollLeft, 10 - outer.scrollTop, 60, 16),
    );
    outer.scrollTop = 100;

    try {
      // Act by revealing the range with 42px top clearance.
      revealRangeInScrollports(range, outer, { topClearance: 42 });

      // Assert inner scrolled horizontally to bring x=500..560 into [0..200] and outer scrolled up for 42px clearance.
      expect(inner.scrollLeft).toBeGreaterThanOrEqual(360);
      expect(outer.scrollTop).toBeLessThan(100);
    } finally {
      outer.remove();
      vi.restoreAllMocks();
    }
  });

  // Closed Markdown <details> elements expose only their visible <summary> and hide body/nested disclosures until opened.
  it('excludes closed Markdown disclosure bodies while preserving summary text and nested disclosure visibility', () => {
    // Arrange nested <details> disclosures in rendered Markdown.
    const root = document.createElement('div');
    root.innerHTML = `
      <details id="outer">
        <summary>Visible summary token</summary>
        <p>Hidden outer token</p>
        <details id="inner">
          <summary>Nested summary token</summary>
          <p>Nested body token</p>
        </details>
      </details>
    `;
    const outer = root.querySelector<HTMLDetailsElement>('#outer');
    const inner = root.querySelector<HTMLDetailsElement>('#inner');
    const pattern = compileLiteralPattern('token');
    if (!outer || !inner || !pattern) throw new Error('Expected disclosures and pattern');

    // Act & Assert 1: closed outer disclosure exposes only its own summary.
    expect(findBlockMatches(collectReadableBlocks(root, 'markdown'), pattern)).toHaveLength(1);

    // Act & Assert 2: opening outer reveals outer body and nested summary, still hiding nested body.
    outer.open = true;
    expect(findBlockMatches(collectReadableBlocks(root, 'markdown'), pattern)).toHaveLength(3);

    // Act & Assert 3: opening inner reveals all four occurrences.
    inner.open = true;
    expect(findBlockMatches(collectReadableBlocks(root, 'markdown'), pattern)).toHaveLength(4);
  });

  // Conversation projection includes readable thinking previews for collapsed steps and excludes expanded summaries.
  it('includes collapsed conversation thinking preview text without timestamps and excludes expanded summaries', () => {
    // Arrange one collapsed thinking step and one expanded thinking step with full body.
    const root = document.createElement('div');
    root.innerHTML = `
      <details class="sf-step" id="collapsed">
        <summary class="sf-row">
          <span class="sf-step-preview">Trace thinking preview</span>
          <time>12:00</time>
        </summary>
      </details>
      <details class="sf-step" id="expanded" open>
        <summary class="sf-row">
          <span class="sf-step-preview">Trace thinking preview</span>
          <time>12:01</time>
        </summary>
        <div class="sf-step-body">Trace expanded body</div>
      </details>
    `;
    const pattern = compileLiteralPattern('Trace');
    const timePattern = compileLiteralPattern('12:00');
    if (!pattern || !timePattern) throw new Error('Expected patterns');

    // Act by collecting conversation blocks.
    const blocks = collectReadableBlocks(root, 'conversation');
    const traceMatches = findBlockMatches(blocks, pattern);

    // Assert collapsed preview matched once, expanded matched only its body (not duplicate summary), and timestamp excluded.
    expect(traceMatches).toHaveLength(2);
    expect(blocks.map((b) => b.text.trim()).filter(Boolean)).toEqual([
      'Trace thinking preview',
      'Trace expanded body',
    ]);
    expect(findBlockMatches(blocks, timePattern)).toHaveLength(0);
  });

  // Tall single code blocks binary-search visible lines instead of materializing every offscreen match.
  it('bounds materialized ranges inside a single tall dense pre block to the visible vertical window', () => {
    // Arrange one tall <pre> containing 200 lines of matches and mocked per-range vertical coordinates.
    const root = document.createElement('div');
    const pre = document.createElement('pre');
    pre.textContent = Array.from({ length: 200 }, (_, i) => `row-${i} needle`).join('\n');
    root.appendChild(pre);
    vi.spyOn(pre, 'getBoundingClientRect').mockReturnValue(new DOMRect(0, 0, 600, 4000));
    const rangeRectSpy = vi
      .spyOn(Range.prototype, 'getBoundingClientRect')
      .mockImplementation(function (this: Range) {
        const textBefore = pre.textContent?.slice(0, this.startOffset) ?? '';
        const line = textBefore.split('\n').length - 1;
        return new DOMRect(0, line * 20, 60, 18);
      });

    try {
      const blocks = collectReadableBlocks(root, 'plain');
      const pattern = compileLiteralPattern('needle');
      if (!pattern) throw new Error('Expected pattern');
      const matches = findBlockMatches(blocks, pattern);
      expect(matches).toHaveLength(200);

      // Act with a 300px viewport centered around y=1000..1300 and a distant active match at index 195.
      const { matches: nonActive, active } = buildBoundedHighlightRanges(
        blocks,
        matches,
        195,
        new DOMRect(0, 1000, 600, 300),
        100,
      );

      // Assert only the ~25 visible lines (y=900..1400) were materialized plus the distant active match.
      expect(nonActive.length).toBeGreaterThan(10);
      expect(nonActive.length).toBeLessThan(40);
      expect(active).toHaveLength(1);
    } finally {
      rangeRectSpy.mockRestore();
      vi.restoreAllMocks();
    }
  });
});
