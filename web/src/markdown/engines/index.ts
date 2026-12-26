import { importRenderer } from './importRenderer';
import { renderPlantUML } from './plantuml';
import { getViz } from './viz';

/** Registers ELK's lightweight loaders once; they fetch the engine only when selected. */
let mermaid: Promise<typeof import('mermaid')> | undefined;

/** Keeps one D2 worker for concurrent render requests. */
let d2: Promise<InstanceType<typeof import('@d2lang/d2').D2>> | undefined;

/** Locally rendered diagrams use the requested theme without consulting device preferences. */
const DARK_GRAPHVIZ = {
  graphAttributes: { bgcolor: 'transparent', fontcolor: '#e5e7eb' },
  nodeAttributes: { color: '#aeb8c8', fontcolor: '#e5e7eb' },
  edgeAttributes: { color: '#aeb8c8', fontcolor: '#e5e7eb' },
};

/** Provides sufficient edge and text contrast on the dark workbench surface. */
const DARK_NOMNOML = '#stroke: #e5e7eb\n#fill: #333c4b;#252e3c\n';

/** D2 built-in Dark Mauve theme. */
const DARK_D2_THEME = 200;

/** Renders a canonical diagram language to an SVG for an inert image, never inline markup. */
export async function renderDiagram(
  language: string,
  source: string,
  dark: boolean,
): Promise<string> {
  switch (language) {
    case 'mermaid': {
      mermaid ??= importRenderer(
        Promise.all([import('mermaid'), import('@mermaid-js/layout-elk')]),
      ).then(([engine, { elkLayouts }]) => {
        engine.registerLayoutLoaders(
          elkLayouts.map(({ loader, ...layout }) => ({
            ...layout,
            loader: () => importRenderer(loader()),
          })),
        );
        return engine;
      });
      const { render } = await mermaid;
      // Mermaid 13 uses native SVG labels and does not mount DOM or bind interactions here.
      const { svg } = await render('diagram', source, {
        config: {
          theme: dark ? 'dark' : 'default',
          secure: ['theme'],
          securityLevel: 'stricter',
          imageLabels: false,
        },
      });
      return svg;
    }
    case 'plantuml':
      return renderPlantUML(source, dark);
    case 'dot': {
      const viz = await getViz();
      return viz.renderString(source, { format: 'svg', ...(dark ? DARK_GRAPHVIZ : undefined) });
    }
    case 'd2': {
      d2 ??= importRenderer(import('@d2lang/d2')).then(({ D2 }) => new D2());
      return (await d2).renderSVG(source, {
        themeID: dark ? DARK_D2_THEME : 0,
        darkThemeID: dark ? DARK_D2_THEME : 0,
        noXMLTag: true,
        pad: 24,
      });
    }
    case 'nomnoml': {
      const { renderSvg } = await importRenderer(import('nomnoml'));
      return renderSvg(dark ? DARK_NOMNOML + source : source);
    }
    default:
      throw new Error(`Unsupported diagram language: ${language}`);
  }
}

/** Renders an untrusted TeX expression into KaTeX markup with local styles and fonts. */
export async function renderMath(source: string, display: boolean): Promise<string> {
  const [{ default: katex }] = await importRenderer(
    Promise.all([import('katex'), import('katex/dist/katex.min.css')]),
  );
  return katex.renderToString(source, { displayMode: display, throwOnError: true, trust: false });
}
