/** Identifies an import rejection separately from errors thrown while rendering source. */
export class RendererImportError extends Error {
  constructor(cause: unknown) {
    super(cause instanceof Error ? cause.message : String(cause), { cause });
  }
}

/** Marks failures at the renderer import boundary without matching browser-specific error strings. */
export async function importRenderer<T>(module: Promise<T>): Promise<T> {
  try {
    return await module;
  } catch (error) {
    throw new RendererImportError(error);
  }
}
