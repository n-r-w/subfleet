// Path inputs and presentation choices for a file reference.
interface ReferenceOptions {
  /** Absolute path reported by the host. */
  absPath: string;
  /** Registered working directory, if available. */
  baseDir?: string;
  /** Whether the reference is for a directory. */
  isDir?: boolean;
  /** Requested path form. */
  mode?: 'default' | 'relative' | 'absolute';
  /** Inclusive source lines for a file reference. */
  lineRange?: { start: number; end: number };
}

// Keep the bare filename grammar aligned with internal/pkg/fileref. Quoting is safe for unfamiliar extensions.
const knownNames = new Set(['Makefile', 'Dockerfile', 'go.mod', 'go.sum']);
const knownExtensions = new Set(
  `md markdown go ts tsx js jsx mjs cjs mts cts py rs c h cpp hpp cc hh java kt kts rb php
   sh bash zsh fish ps1 bat swift scala lua sql json jsonc yaml yml toml ini conf cfg env lock
   diff patch txt log csv tsv tsp proto graphql html htm xml xhtml css scss less sass vue svelte
   ico pdf docx xlsx pptx zip tar gz bz2 xz 7z rar wasm db sqlite sqlite3 mod sum rst adoc tex
   mk cmake nix tf hcl png jpg jpeg gif webp avif svg`.split(/\s+/),
);
// Unquoted references cannot contain the daemon's token separators.
const tokenSeparator = /[\s\u0085'"`<>]/u;
// Locator forms recognized by the daemon for literal references.
const fragmentLocator = /#L\d+(?:C\d+)?(?:[-–—]L?\d+(?:C\d+)?)?$/i;
const colonLocator = /:\d+(?::\d+|[-–—]\d+)?$/;
// These relative spellings otherwise look like home paths or URI schemes.
const reservedRelativePrefix = /^(?:~(?:\/|$)|[A-Za-z][A-Za-z0-9+.-]*:)/;
// The daemon measures its 4096-byte literal candidate limit in UTF-8.
const maxReferenceBytes = 4096;

/** Collapses repeated separators and removes a trailing separator except at root. */
export function normalizePosixPath(path: string): string {
  const normalized = path.replace(/\/{2,}/g, '/');
  return normalized === '/' ? normalized : normalized.replace(/\/$/, '');
}

/** Tests POSIX directory containment, including the base directory itself. */
export function isInsideDirectory(absPath: string, baseDir: string): boolean {
  const path = normalizePosixPath(absPath);
  const base = normalizePosixPath(baseDir);
  return !!base && (path === base || path.startsWith(base === '/' ? base : `${base}/`));
}

/** Reports whether absPath is a strict descendant of baseDir rather than the directory itself. */
export function isStrictChildPath(absPath: string, baseDir: string): boolean {
  const path = normalizePosixPath(absPath);
  const base = normalizePosixPath(baseDir);
  return !!base && path !== base && path.startsWith(base === '/' ? base : `${base}/`);
}

/** Computes the POSIX relative path, including a directory slash when requested. */
export function relativeFilePath(absPath: string, baseDir: string, isDir = false): string {
  const parts = normalizePosixPath(absPath).split('/').filter(Boolean);
  const base = normalizePosixPath(baseDir).split('/').filter(Boolean);
  let common = 0;
  while (common < parts.length && parts[common] === base[common]) common++;
  const relative = [...base.slice(common).map(() => '..'), ...parts.slice(common)].join('/') || '.';
  return isDir ? `${relative}/` : relative;
}

/** Formats an inclusive 1-based line range in ascending order. */
export function formatLineLocator(range?: ReferenceOptions['lineRange']): string {
  if (!range) return '';
  const start = Math.min(range.start, range.end);
  const end = Math.max(range.start, range.end);
  return start === end ? `#L${start}` : `#L${start}-L${end}`;
}

/** Reports whether the daemon recognizes a literal file reference without delimiters. */
function isBareLiteralFileRef(ref: string): boolean {
  if (
    !ref ||
    ref.startsWith('#') ||
    tokenSeparator.test(ref) ||
    ref.includes('\0') ||
    /[*?{}]|\.\.\.|^\/\/|:\/\/|^(?:mailto|javascript|data|tel|about):/i.test(ref) ||
    new TextEncoder().encode(ref).length > maxReferenceBytes
  )
    return false;
  const locator = fragmentLocator.exec(ref) ?? colonLocator.exec(ref);
  const path = locator ? ref.slice(0, locator.index) : ref;
  const base = path.slice(path.lastIndexOf('/') + 1);
  if (!base || base === '.' || base === '..') return false;
  const first = path.split('/', 1)[0] ?? '';
  if (/\.(?:com|org|net|io|dev|edu|gov)$/i.test(first)) return false;
  if (locator && path.indexOf('/', path.startsWith('/') ? 1 : 0) >= 0) return true;
  const dot = base.lastIndexOf('.');
  return (
    knownNames.has(base) || (dot > 0 && knownExtensions.has(base.slice(dot + 1).toLowerCase()))
  );
}

/** Quotes literal references that cannot be represented as one bare token. */
function quoteFileReference(ref: string, isDir = ref.endsWith('/')): string {
  // The plain-text scanner strips leading parentheses before checking the bare grammar.
  const bare = isDir
    ? !tokenSeparator.test(ref)
    : !ref.startsWith('(') && isBareLiteralFileRef(ref);
  if (bare) return ref;
  const quote = ref.includes('"') ? '`' : '"';
  return `${quote}${ref}${quote}`;
}

/** Formats a literal reference and reports the path form used. */
export function buildFileReference({
  absPath,
  baseDir,
  isDir,
  mode = 'default',
  lineRange,
}: ReferenceOptions) {
  const isInsideBase = !!baseDir && isInsideDirectory(absPath, baseDir);
  const relative = baseDir && (mode === 'relative' || (mode === 'default' && isInsideBase));
  const absolute = normalizePosixPath(absPath);
  const path = relative
    ? relativeFilePath(absolute, baseDir, isDir)
    : isDir && absolute !== '/'
      ? `${absolute}/`
      : absolute;
  const rawPath = relative && reservedRelativePrefix.test(path) ? `./${path}` : path;
  const locator = isDir ? '' : formatLineLocator(lineRange);
  const text = quoteFileReference(rawPath + locator, isDir);
  return {
    text,
    rawPath,
    resolvedMode: relative ? ('relative' as const) : ('absolute' as const),
    isInsideBase,
  };
}

/** Reports whether a directory prefix fits in one active mention token. */
export function canDrillMentionPath(navPath?: string): navPath is string {
  return !!navPath && !/[\s@]/.test(navPath);
}
