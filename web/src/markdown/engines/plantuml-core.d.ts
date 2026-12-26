/** Runtime exports provided by PlantUML's untyped TeaVM build. */
declare module '@plantuml/core' {
  /** Returns a standalone SVG through callbacks; the engine queues overlapping requests. */
  export function renderToString(
    lines: string[],
    onSuccess: (svg: string) => void,
    onError: (message: string) => void,
    options: { dark: boolean },
  ): void;
}
