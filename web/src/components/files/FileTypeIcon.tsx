import { useSyncExternalStore } from 'react';
import type { SymbolIconArgs } from './symbolsIcons';

/** Cached dynamic import state keeping @react-symbols/icons out of the cold startup entry. */
type SymbolsRenderer = (
  args: SymbolIconArgs,
) => ReturnType<typeof import('./symbolsIcons').renderSymbolIcon>;

let loadedRenderer: SymbolsRenderer | undefined;
let loadStarted = false;
const listeners = new Set<() => void>();

/** Triggers a single background load of the Symbols icon chunk and notifies mounted icons. */
function ensureLoaded() {
  if (loadedRenderer || loadStarted) return;
  loadStarted = true;
  void import('./symbolsIcons')
    .then(({ renderSymbolIcon }) => {
      loadedRenderer = renderSymbolIcon;
      for (const listener of listeners) listener();
    })
    .catch(() => {
      // Allow a later render to retry if a transient network failure aborted the chunk.
      loadStarted = false;
    });
}

function subscribe(listener: () => void) {
  listeners.add(listener);
  ensureLoaded();
  return () => {
    listeners.delete(listener);
  };
}

function getSnapshot() {
  return loadedRenderer;
}

/** Inputs for rendering a consistent file or folder icon across Files, Changes, and viewers. */
export interface FileTypeIconProps {
  /** Entry kind distinguishing files from directories. */
  kind: 'file' | 'dir';
  /** File or folder basename used to pick the semantic icon. */
  name: string;
  /** Whether a directory icon reflects an expanded folder. */
  open?: boolean;
  /** Square icon size in CSS pixels; defaults to 16. */
  size?: number;
  /** Optional extra CSS class names. */
  className?: string;
}

/** Neutral fixed-size fallback rendered briefly until the lazy Symbols chunk resolves. */
function FallbackIcon({
  kind,
  size,
  className,
}: {
  /** Entry kind for selecting a neutral folder or file outline. */
  kind: 'file' | 'dir';
  /** Square icon size in CSS pixels. */
  size: number;
  /** Combined CSS classes. */
  className: string;
}) {
  return (
    <svg
      className={className}
      width={size}
      height={size}
      viewBox="0 0 16 16"
      fill="none"
      stroke="currentColor"
      strokeWidth="1.3"
      strokeLinecap="round"
      strokeLinejoin="round"
      aria-hidden="true"
    >
      {kind === 'dir' ? (
        <path d="M2 4.5a1 1 0 0 1 1-1h3l1.3 1.3H13a1 1 0 0 1 1 1v6.2a1 1 0 0 1-1 1H3a1 1 0 0 1-1-1z" />
      ) : (
        <path d="M4 2.5h5.2L12.5 5.8v7.7a1 1 0 0 1-1 1H4a1 1 0 0 1-1-1v-10a1 1 0 0 1 1-1z" />
      )}
    </svg>
  );
}

/** Displays a shared Symbols file or open/closed folder icon without bloating cold startup. */
export function FileTypeIcon({ kind, name, open, size = 16, className }: FileTypeIconProps) {
  const renderIcon = useSyncExternalStore(subscribe, getSnapshot, getSnapshot);
  const combinedClass = className ? `sf-file-type-icon ${className}` : 'sf-file-type-icon';
  if (!renderIcon) return <FallbackIcon kind={kind} size={size} className={combinedClass} />;
  return renderIcon({ kind, name, open, size, className: combinedClass });
}
