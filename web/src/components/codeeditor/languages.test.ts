import { describe, expect, it, vi } from 'vitest';
import { loadLanguageSupport, resolveLanguageDescription } from './languages';

describe('languages', () => {
  // Transient grammar load failures fall back to plain text without permanently poisoning later attempts.
  it('retries language loading after a transient failure instead of caching null forever', async () => {
    // Arrange a resolved LanguageDescription whose load rejects once and then resolves.
    const desc = resolveLanguageDescription('typescript', 'retry.ts');
    if (!desc) throw new Error('Expected TypeScript LanguageDescription');
    const fakeSupport = {} as Awaited<ReturnType<typeof desc.load>>;
    const loadSpy = vi
      .spyOn(desc, 'load')
      .mockRejectedValueOnce(new Error('network blip'))
      .mockResolvedValueOnce(fakeSupport);

    // Act: first attempt fails gracefully to null; second attempt retries and succeeds.
    const first = await loadLanguageSupport('typescript', 'retry.ts');
    const second = await loadLanguageSupport('typescript', 'retry.ts');

    // Assert both attempts invoked desc.load() and the second recovered.
    expect(first).toBeNull();
    expect(second).toBe(fakeSupport);
    expect(loadSpy).toHaveBeenCalledTimes(2);
    loadSpy.mockRestore();
  });

  // Resolution prioritizes filename dialect, translates daemon hints for extensionless files, and keeps plain hints unhighlighted.
  it('resolves filename dialects, extensionless daemon hints, and plain-text opt-outs', () => {
    // Act & Assert: filename distinguishes TSX over generic typescript hint.
    expect(resolveLanguageDescription('typescript', 'App.tsx')?.name).toBe('TSX');
    // Extensionless files fall back to daemon hints, including non-identity translations.
    expect(resolveLanguageDescription('makefile', 'Makefile')?.name).toBe('CMake');
    expect(resolveLanguageDescription('go', 'go.mod')?.name).toBe('Go');
    // Explicit plain-text hints never fuzzy-match another grammar (such as LaTeX).
    expect(resolveLanguageDescription('plaintext', 'notes.txt')).toBeNull();
  });
});
