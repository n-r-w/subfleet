import { importRenderer } from './importRenderer';

/** Reuses the local Graphviz WebAssembly instance for DOT and PlantUML layout. */
let viz: ReturnType<typeof import('@viz-js/viz').instance> | undefined;

/** Loads Graphviz when first needed, allowing retries after initialization fails. */
export function getViz() {
  viz ??= importRenderer(import('@viz-js/viz'))
    .then(({ instance }) => instance())
    .catch((error: unknown) => {
      viz = undefined;
      throw error;
    });
  return viz;
}
