import { importRenderer } from './importRenderer';
import { getViz } from './viz';

/** PlantUML's documented global hooks for layout and resource loading. */
interface PlantUMLHost {
  /** Supplies the bundled Graphviz instance without injecting a script. */
  PLANTUML_VIZ: { instance: typeof getViz };
  /** Handles script resource requests before PlantUML can inject a script. */
  PLANTUML_STDLIB_LOADER: (
    name: string,
    success: () => void,
    failure: (message: string) => void,
  ) => void;
  /** Handles source-file requests without permitting any URL or file reads. */
  PLANTUML_FILE_LOADER: (
    name: string,
    from: string,
    success: unknown,
    failure: (message: string) => void,
  ) => void;
}

/** PlantUML adds a plain xmlns attribute that XMLSerializer can duplicate. */
const DUPLICATE_SVG_NAMESPACE =
  /^(<svg xmlns="http:\/\/www\.w3\.org\/2000\/svg") xmlns="http:\/\/www\.w3\.org\/2000\/svg"/;

/** Loads PlantUML with local layout and no script or source-file fetching. */
export async function renderPlantUML(source: string, dark: boolean): Promise<string> {
  const { renderToString } = await importRenderer(import('@plantuml/core'));
  const host = globalThis as typeof globalThis & PlantUMLHost;
  host.PLANTUML_VIZ = { instance: getViz };
  host.PLANTUML_STDLIB_LOADER = (name, _success, failure) => {
    failure(`Cannot load PlantUML library ${name} in a Markdown preview`);
  };
  host.PLANTUML_FILE_LOADER = (name, _from, _success, failure) => {
    failure(`Cannot load PlantUML source ${name} in a Markdown preview`);
  };

  return new Promise((resolve, reject) => {
    renderToString(
      source.split(/\r?\n/),
      (svg) => resolve(svg.replace(DUPLICATE_SVG_NAMESPACE, '$1')),
      (message) => reject(new Error(message)),
      { dark },
    );
  });
}
