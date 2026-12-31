import { LanguageDescription, type LanguageSupport } from '@codemirror/language';
import { languages } from '@codemirror/language-data';

/** Non-identity daemon language hints translated to canonical CodeMirror language-data names. */
const HINT_ALIASES: Readonly<Record<string, string>> = {
  makefile: 'cmake',
};

/** Hints explicitly representing unhighlighted plain text. */
const PLAIN_HINTS = new Set(['plaintext', 'text', 'plain', 'txt']);

/** Resolves a CodeMirror LanguageDescription from an explicit hint and/or filename. */
export function resolveLanguageDescription(
  language?: string,
  filename?: string,
): LanguageDescription | null {
  const normalized = language?.trim().toLowerCase();
  if (normalized && PLAIN_HINTS.has(normalized)) return null;

  // Prefer filename matching when it uniquely distinguishes dialects such as TSX vs TS or HTML vs XML.
  if (filename) {
    const byFile = LanguageDescription.matchFilename(languages, filename);
    if (byFile) return byFile;
  }

  if (normalized) {
    const canonical = HINT_ALIASES[normalized] ?? normalized;
    return LanguageDescription.matchLanguageName(languages, canonical, true);
  }

  return null;
}

/** Dynamically loads CodeMirror LanguageSupport, falling back to plain text on transient failures. */
export function loadLanguageSupport(
  language?: string,
  filename?: string,
): Promise<LanguageSupport | null> {
  const desc = resolveLanguageDescription(language, filename);
  if (!desc) return Promise.resolve(null);
  return desc.load().catch(() => null);
}
