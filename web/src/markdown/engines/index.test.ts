import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { renderDiagram, renderMath } from './index';

// A rendered diagram is a standalone SVG document, not a fragment for inline mounting.
function parseSVG(svg: string): Element {
  const root = new DOMParser().parseFromString(svg, 'image/svg+xml').documentElement;
  expect(root.localName).toBe('svg');
  expect(root.namespaceURI).toBe('http://www.w3.org/2000/svg');
  return root;
}

describe('renderDiagram', () => {
  beforeEach(() => {
    // jsdom has no canvas renderer; PlantUML only needs text metrics for these fixtures.
    vi.spyOn(HTMLCanvasElement.prototype, 'getContext').mockReturnValue({
      measureText: (text: string) => ({ width: text.length * 8 }),
    } as CanvasRenderingContext2D);
    Object.defineProperty(SVGElement.prototype, 'getBBox', {
      configurable: true,
      value: function (this: SVGElement) {
        return { x: 0, y: 0, width: (this.textContent?.length ?? 0) * 8, height: 16 };
      },
    });
  });
  afterEach(() => {
    Reflect.deleteProperty(SVGElement.prototype, 'getBBox');
    vi.restoreAllMocks();
  });

  // Each locally rendered format preserves its diagram labels in the SVG output.
  it.each([
    ['mermaid', 'flowchart LR\nAlpha --> Bravo'],
    ['plantuml', '@startuml\nAlpha -> Bravo\n@enduml'],
    ['dot', 'digraph { Alpha -> Bravo }'],
    ['d2', 'Alpha -> Bravo'],
    ['nomnoml', '[Alpha] -> [Bravo]'],
  ])(
    'produces a standalone %s SVG',
    async (language, source) => {
      // Act by rendering the diagram.
      const root = parseSVG(await renderDiagram(language, source, false));

      // Assert the standalone image contains the labels.
      expect(root.textContent).toContain('Alpha');
      expect(root.textContent).toContain('Bravo');
    },
    20_000,
  );

  // Simultaneous Mermaid requests do not mix labels or fall back to HTML-dependent labels.
  it('renders concurrent Mermaid diagrams in their requested themes', async () => {
    // Arrange equivalent labelled diagrams for both themes.
    const source = 'flowchart LR\nA["`**Alpha**`"] --> B[Bravo]';

    // Act with both themes in flight.
    const [light, dark] = await Promise.all([
      renderDiagram('mermaid', source, false),
      renderDiagram('mermaid', source, true),
    ]);

    // Assert both variants contain native SVG labels and have distinct colors.
    for (const svg of [light, dark]) {
      const root = parseSVG(svg);
      expect(root.querySelector('foreignObject')).toBeNull();
      expect(root.querySelector('text')?.textContent).toContain('Alpha');
    }
    const colors = (svg: string) => svg.match(/#[\da-f]{6}\b/gi)?.sort();
    expect(colors(light)).not.toEqual(colors(dark));
  });

  // Existing documentation can request ELK and still get self-contained Markdown labels.
  it('uses the requested ELK layout', async () => {
    // Arrange a labelled flowchart with the layout used in the documentation.
    const source = 'flowchart TD\nA["`**Alpha**`"] --> B[Bravo]\nA --> C[Charlie]\nC --> D[Delta]';
    const elkSource = `---\nconfig:\n  layout: elk\n  flowchart:\n    htmlLabels: true\n---\n${source}`;

    // Act by rendering the same graph with default and explicit layout engines.
    const [regular, elk] = await Promise.all([
      renderDiagram('mermaid', source, false),
      renderDiagram('mermaid', elkSource, false),
    ]);

    // Assert ELK lays out the graph differently without depending on HTML labels.
    const routes = (svg: string) =>
      Array.from(parseSVG(svg).querySelectorAll('path[d]'), (path) => path.getAttribute('d'));
    expect(routes(elk)).not.toEqual(routes(regular));
    expect(parseSVG(elk).querySelector('text')?.textContent).toContain('Alpha');
    expect(parseSVG(elk).querySelector('foreignObject')).toBeNull();
  });

  // PlantUML has its own diagnostic SVG for parser failures.
  it('preserves the native PlantUML diagnostic', async () => {
    // Arrange invalid PlantUML with an identifiable source line.
    const source = '@startuml\nthis does not parse\n@enduml';

    // Act by rendering the broken diagram.
    const svg = parseSVG(await renderDiagram('plantuml', source, false));

    // Assert the standalone image shows the offending source line.
    expect(svg.textContent).toContain('this does not parse');
  });

  // An import in agent-provided PlantUML must not initiate network or script loading.
  it('does not load PlantUML resources from diagram source', async () => {
    // Arrange external source and script-backed standard-library references.
    const fetchResource = vi.spyOn(globalThis, 'fetch');
    const appendToHead = vi.spyOn(document.head, 'appendChild');
    const source = '@startuml\n!include https://example.test/diagram.puml\n@enduml';
    const library = '@startuml\n!include <C4/C4_Context>\n@enduml';

    // Act by requesting both diagrams together.
    await Promise.allSettled([
      renderDiagram('plantuml', source, false),
      renderDiagram('plantuml', library, true),
    ]);

    // Assert the adapter did not start an external fetch or script load.
    expect(fetchResource).not.toHaveBeenCalled();
    expect(appendToHead.mock.calls.some(([node]) => node instanceof HTMLScriptElement)).toBe(false);
  });

  // Engines that throw parse errors report them to the caller.
  it.each([
    ['mermaid', 'flowchart LR\nA['],
    ['dot', 'digraph { Alpha -> }'],
    ['d2', 'Alpha -> {'],
    ['nomnoml', '[Alpha'],
  ])('rejects invalid %s source', async (language, source) => {
    // Act and assert the broken diagram rejects.
    await expect(renderDiagram(language, source, false)).rejects.toThrow();
  });
});

describe('renderMath', () => {
  // KaTeX supplies accessible math and rejects unsafe commands without enabling them.
  it('renders accessible math without trusting source HTML or links', async () => {
    // Arrange a valid expression containing an untrusted command.
    const source = String.raw`x^2 + \href{https://example.test/}{y}`;

    // Act by rendering a display equation.
    const html = await renderMath(source, true);

    // Assert the HTML contains accessible display math and no link.
    const document = new DOMParser().parseFromString(html, 'text/html');
    expect(document.querySelector('math')?.getAttribute('display')).toBe('block');
    expect(document.querySelector('a')).toBeNull();
  });

  // Malformed math is reported rather than silently replacing the original expression.
  it('rejects invalid math source', async () => {
    // Act and assert an incomplete fraction rejects.
    await expect(renderMath(String.raw`\frac{`, false)).rejects.toThrow();
  });
});
