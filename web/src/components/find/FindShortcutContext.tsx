import {
  createContext,
  type PropsWithChildren,
  type RefObject,
  useCallback,
  useContext,
  useEffect,
  useEffectEvent,
  useId,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
} from 'react';
import { hasVisibleOverlayPopup } from '../ui/overlayPopup';

/** Registration contract describing one surface participating in in-view find arbitration. */
export interface FindSurfaceConfig {
  /** True only while this surface is uncovered and currently in the foreground. */
  active: boolean;
  /** True when the surface currently supports opening in-view find. */
  searchable: boolean;
  /** True while this surface's floating find bar is open. */
  open: boolean;
  /** Optional root container used to scope keyboard events inside embedded editors. */
  containerRef?: RefObject<HTMLElement | null>;
  /** Opens find when closed or refocuses and selects the input when already open. */
  onOpenOrFocus: (invoker: HTMLElement | null) => void;
  /** Closes this surface's find bar and restores focus safely. */
  onClose: () => void;
}

/** Foreground identity and paint ownership returned to a registered find surface. */
export interface FindSurfaceHandle {
  /** Unique surface owner identifier for highlight ownership cleanup. */
  ownerId: string;
  /** True while this surface owns active highlight painting. */
  isForegroundOwner: boolean;
}

/** Context API shared between FindShortcutProvider and registered reading/editing surfaces. */
interface FindShortcutContextValue {
  /** Registers a surface and returns its cleanup function. */
  register: (id: string, configRef: RefObject<FindSurfaceConfig>) => () => void;
  /** Recomputes foreground ownership whenever a surface's active flag changes. */
  sync: () => void;
  /** Attempts to close the currently active foreground find bar on Escape. */
  tryCloseForegroundFind: (event?: KeyboardEvent) => boolean;
  /** Owner identifier of the current foreground surface, or null when none is active. */
  foregroundOwnerId: string | null;
}

/** Checks whether an element is visibly rendered across real browsers and jsdom. */
function isElementVisible(element: Element): boolean {
  if (element.closest('[inert], [hidden]')) return false;
  if (typeof element.checkVisibility === 'function') {
    return element.checkVisibility({ visibilityProperty: true });
  }
  for (let node: Element | null = element; node; node = node.parentElement) {
    if (node instanceof HTMLElement && node.style.display === 'none') return false;
  }
  return true;
}

/** Reports whether a visible modal dialog currently obscures the underlying workspace. */
export function hasVisibleModal(): boolean {
  return Array.from(document.querySelectorAll('[aria-modal="true"]')).some(isElementVisible);
}

/** Checks whether Escape from this event target should dismiss an open foreground find bar. */
function canEscapeCloseFind(target: EventTarget | null, surface: FindSurfaceConfig): boolean {
  if (!(target instanceof Element)) return true;
  if (target.closest('.sf-terminal-viewport')) return false;
  const isEditable =
    target.matches('input, textarea, select') ||
    (target instanceof HTMLElement && target.isContentEditable) ||
    Boolean(
      target.closest('input, textarea, select, [contenteditable]:not([contenteditable="false"])'),
    );
  if (!isEditable) return true;
  // Always allow Escape from the find bar itself or from a CM6 editor belonging to this surface.
  if (target.closest('.sf-findbar')) return true;
  const container = surface.containerRef?.current;
  return Boolean(container?.contains(target) && target.closest('.cm-editor'));
}

/** Shared context for tree-scoped find shortcut and highlight ownership arbitration. */
const FindShortcutContext = createContext<FindShortcutContextValue | null>(null);

/** Tree-scoped keyboard shortcut, Escape, and highlight paint arbitrator. */
export function FindShortcutProvider({ children }: PropsWithChildren) {
  const surfacesRef = useRef<Map<string, RefObject<FindSurfaceConfig>>>(new Map());
  const [foregroundOwnerId, setForegroundOwnerId] = useState<string | null>(null);

  const resolveForeground = useCallback((): { id: string; config: FindSurfaceConfig } | null => {
    let winner: { id: string; config: FindSurfaceConfig } | null = null;
    for (const [id, configRef] of surfacesRef.current) {
      if (configRef.current.active) {
        winner = { id, config: configRef.current };
      }
    }
    return winner;
  }, []);

  const sync = useCallback(() => {
    const next = resolveForeground()?.id ?? null;
    setForegroundOwnerId((previous) => (previous === next ? previous : next));
  }, [resolveForeground]);

  const register = useCallback(
    (id: string, configRef: RefObject<FindSurfaceConfig>) => {
      surfacesRef.current.set(id, configRef);
      sync();
      return () => {
        surfacesRef.current.delete(id);
        sync();
      };
    },
    [sync],
  );

  const tryCloseForegroundFind = useCallback(
    (event?: KeyboardEvent): boolean => {
      if (event?.defaultPrevented || event?.isComposing) return false;
      if (hasVisibleOverlayPopup() || hasVisibleModal()) return false;
      const foreground = resolveForeground();
      if (!foreground?.config.open) return false;
      if (event && !canEscapeCloseFind(event.target, foreground.config)) return false;
      event?.preventDefault();
      foreground.config.onClose();
      return true;
    },
    [resolveForeground],
  );

  const onWindowKeyDown = useEffectEvent((event: KeyboardEvent) => {
    if (event.defaultPrevented || event.isComposing) return;
    if (event.key === 'Escape') {
      tryCloseForegroundFind(event);
      return;
    }
    if (
      event.altKey ||
      event.shiftKey ||
      !(event.ctrlKey || event.metaKey) ||
      event.key.toLowerCase() !== 'f'
    ) {
      return;
    }
    if (hasVisibleModal()) return;
    if (event.target instanceof Element && event.target.closest('.sf-terminal-viewport')) return;
    const foreground = resolveForeground();
    if (!foreground?.config.searchable) return;
    event.preventDefault();
    const invoker = document.activeElement instanceof HTMLElement ? document.activeElement : null;
    foreground.config.onOpenOrFocus(invoker);
  });

  useEffect(() => {
    const listener = (event: KeyboardEvent) => onWindowKeyDown(event);
    window.addEventListener('keydown', listener);
    return () => window.removeEventListener('keydown', listener);
  }, []);

  const value = useMemo<FindShortcutContextValue>(
    () => ({ register, sync, tryCloseForegroundFind, foregroundOwnerId }),
    [register, sync, tryCloseForegroundFind, foregroundOwnerId],
  );

  return <FindShortcutContext.Provider value={value}>{children}</FindShortcutContext.Provider>;
}

/** Registers a reading or editing surface with the enclosing FindShortcutProvider. */
export function useFindSurface(config: FindSurfaceConfig): FindSurfaceHandle {
  const ctx = useContext(FindShortcutContext);
  const register = ctx?.register;
  const sync = ctx?.sync;
  const ownerId = useId();
  const configRef = useRef(config);
  configRef.current = config;

  useLayoutEffect(() => {
    if (!register) return;
    return register(ownerId, configRef);
  }, [register, ownerId]);

  useLayoutEffect(() => {
    void config.active;
    sync?.();
  }, [sync, config.active]);

  return {
    ownerId,
    isForegroundOwner: ctx ? ctx.foregroundOwnerId === ownerId : config.active,
  };
}

/** Returns an explicit foreground Escape closer for shell and standalone hosts. */
export function useTryCloseForegroundFind(): (event?: KeyboardEvent) => boolean {
  const ctx = useContext(FindShortcutContext);
  return useCallback((event?: KeyboardEvent) => ctx?.tryCloseForegroundFind(event) ?? false, [ctx]);
}
