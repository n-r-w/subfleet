import { useQuery, useQueryClient } from '@tanstack/react-query';
import {
  useCallback,
  useEffect,
  useEffectEvent,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
} from 'react';
import { useLocation } from 'react-router';
import { fetchMemoryAvailability } from '../../api/client';
import { type MemoryJump, staleMemoryEntry } from '../../state/memoryJump';
import { memoryKey, memoryStatusOptions } from '../../state/memoryQueries';
import { hasVisibleModal, useFindSurface } from '../find/FindShortcutContext';
import { useFindFocus } from '../find/FindTrigger';
import type { SettingsTab } from '../settings/SettingsModal';

/** Project identity passed when launching Search for a chosen project or listing choices. */
export interface SearchProjectTarget {
  /** Canonical project key sent to project-scoped memory search. */
  key: string;
  /** Visible project name shown in the project picker. */
  name: string;
  /** Optional host directory path used to distinguish duplicate names. */
  path?: string;
  /** Whether the project is currently excluded from session memory. */
  memoryExcluded?: boolean;
}

/** Per-conversation in-view find state preserved across center-stage inspections. */
export interface ConversationFindState {
  /** Identity of the managed chat or subagent session owning this find session. */
  conversationKey: string;
  /** Whether the conversation find bar is open. */
  open: boolean;
  /** Current search query typed by the operator. */
  query: string;
  /** Selected server match index (undefined defaults to newest match total - 1). */
  selected?: number;
  /** Active server landing request for the currently stepped match. */
  request?: MemoryJump;
}

/** Current transcript navigation, whether opened directly or by a search hit. */
interface MemoryView {
  /** Whether returning to this conversation restores a reading position. */ hasSavedPosition?: () => boolean;
  /** Stable managed conversation identity ('task:<id>' or 'session:<id>'), or undefined when unmanaged. */
  conversationKey?: string;
  /** Whether the normal transcript has loaded and navigation is possible. */
  ready: boolean;
  /** Whether a workbench overlay or center inspection is currently covering the transcript. */
  covered: boolean;
  /** Checks the exact target in the current window before requesting it. */
  contains: (jump: MemoryJump) => boolean;
  /** Fetches the target's centered window. */
  around: (cursor: number, signal?: AbortSignal) => Promise<boolean | number | undefined>;
  /** Restores the standard live/latest window after an unrenderable target. */
  latest: () => Promise<boolean | undefined>;
}

/** Owns global search gestures, per-conversation find lifetime, and accepted transcript landings. */
export function useWorkbenchMemory(view: MemoryView) {
  const location = useLocation();
  const client = useQueryClient();
  const [settings, setSettings] = useState<SettingsTab | null>(null);
  const [search, setSearch] = useState<{
    /** Explicit project selected when Search was launched from a project menu. */
    project?: SearchProjectTarget;
  } | null>(null);
  const [findState, setFindState] = useState<ConversationFindState>();
  const [missing, setMissing] = useState<number>();
  const [expired, setExpired] = useState<number>();
  const searchInvoker = useRef<HTMLElement | null>(null);
  const findFocus = useFindFocus();

  const routeRequest: MemoryJump | undefined = location.state?.memoryJump;
  const seenRouteJumpTokensRef = useRef<Set<number>>(
    new Set(routeRequest?.token !== undefined ? [routeRequest.token] : []),
  );

  // Taking a genuinely new global history search jump resets open conversation find; restoring an already-seen route entry preserves it.
  useLayoutEffect(() => {
    const token = routeRequest?.token;
    if (token === undefined || seenRouteJumpTokensRef.current.has(token)) return;
    seenRouteJumpTokensRef.current.add(token);
    setFindState(undefined);
  }, [routeRequest?.token]);

  // Clear conversation find state when switching away from the owning conversation.
  const conversationKey = view.conversationKey;
  const activeFind =
    conversationKey && findState?.conversationKey === conversationKey ? findState : undefined;
  const findOpen = Boolean(activeFind?.open);

  useLayoutEffect(() => {
    if (findState && findState.conversationKey !== conversationKey) {
      setFindState(undefined);
    }
  }, [findState, conversationKey]);

  const appliedTokensRef = useRef(new Set<number>());
  // Decide once per arrival; recording a successful seek must not cancel its own reveal.
  const [landing, setLanding] = useState(routeRequest);
  const lastToken = useRef(routeRequest?.token);
  useLayoutEffect(() => {
    if (lastToken.current === routeRequest?.token) return;
    lastToken.current = routeRequest?.token;
    setLanding(
      routeRequest && appliedTokensRef.current.has(routeRequest.token) && view.hasSavedPosition?.()
        ? undefined
        : routeRequest,
    );
  }, [routeRequest, view.hasSavedPosition]);
  const jump = findOpen
    ? activeFind?.request
    : landing?.token === routeRequest?.token
      ? landing
      : undefined;

  // Keep the intent pending until the normal archived chat or subagent window exists.
  const arrival = useQuery({
    queryKey: ['memoryLanding', jump?.token],
    queryFn: async ({ signal }) => {
      if (!jump) return null;
      const { runMemoryJump } = await import('../../state/runMemoryJump');
      return (await runMemoryJump(jump, view.contains, view.around, signal)) ?? null;
    },
    enabled: view.ready && !!jump && jump.token !== expired,
    gcTime: 0,
    staleTime: Infinity,
    retry: false,
  });
  const notice =
    jump &&
    (missing === jump.token ? staleMemoryEntry : (arrival.data?.message ?? arrival.error?.message));
  const accepted = useMemo(
    () =>
      arrival.data && !notice && jump && jump.token !== expired
        ? { ...jump, resolvedAnchorCursor: arrival.data.resolvedAnchorCursor }
        : undefined,
    [arrival.data, notice, jump, expired],
  );
  useLayoutEffect(() => {
    if (accepted && !findOpen) appliedTokensRef.current.add(accepted.token);
  }, [accepted, findOpen]);
  const availability = useQuery({
    queryKey: [...memoryKey, 'summary'],
    queryFn: ({ signal }) => fetchMemoryAvailability(signal),
    retry: false,
  });
  const enabled = availability.data?.enabled === true;

  const openSearch = useCallback((source: HTMLElement | null, project?: SearchProjectTarget) => {
    searchInvoker.current = source;
    setSettings(null);
    setSearch({ project });
  }, []);

  const closeSearch = useCallback((restore = true) => {
    setSearch(null);
    if (restore) requestAnimationFrame(() => searchInvoker.current?.focus({ preventScroll: true }));
  }, []);

  const openOrFocusFind = useCallback(
    (source: HTMLElement | null) => {
      if (!conversationKey) return;
      if (findOpen) {
        findFocus.focusAndSelect();
        return;
      }
      findFocus.rememberInvoker(source);
      if (routeRequest) setExpired(routeRequest.token);
      setFindState({
        conversationKey,
        open: true,
        query: '',
        selected: undefined,
        request: undefined,
      });
    },
    [conversationKey, findOpen, findFocus, routeRequest],
  );

  const closeFind = useCallback(() => {
    setFindState(undefined);
    findFocus.restoreFocus();
  }, [findFocus]);

  const updateFind = useCallback(
    (patch: Partial<Pick<ConversationFindState, 'query' | 'selected' | 'request'>>) => {
      if (!conversationKey) return;
      setFindState((current) =>
        current && current.conversationKey === conversationKey ? { ...current, ...patch } : current,
      );
    },
    [conversationKey],
  );

  const setFindQuery = useCallback((query: string) => updateFind({ query }), [updateFind]);

  const setFindSelected = useCallback(
    (selected: number | undefined) => updateFind({ selected }),
    [updateFind],
  );

  const selectMatch = useCallback((request?: MemoryJump) => updateFind({ request }), [updateFind]);

  // Register managed chat / subagent session with the tree-scoped find shortcut and paint arbitrator.
  const { ownerId: findOwnerId, isForegroundOwner: findForegroundOwner } = useFindSurface({
    active: Boolean(conversationKey) && !view.covered && search === null && settings === null,
    searchable: Boolean(conversationKey),
    open: findOpen,
    onOpenOrFocus: openOrFocusFind,
    onClose: closeFind,
  });

  // Global history search shortcut (Cmd/Ctrl+K) remains independent of in-view find arbitration.
  const shortcuts = useEffectEvent((event: KeyboardEvent) => {
    if (
      event.defaultPrevented ||
      event.isComposing ||
      event.altKey ||
      event.shiftKey ||
      !(event.ctrlKey || event.metaKey)
    ) {
      return;
    }
    if (event.key.toLowerCase() !== 'k' || !enabled) return;
    if (search !== null || settings !== null || hasVisibleModal()) return;
    event.preventDefault();
    const source = document.activeElement instanceof HTMLElement ? document.activeElement : null;
    openSearch(source);
  });

  useEffect(() => {
    const listener = (event: KeyboardEvent) => shortcuts(event);
    window.addEventListener('keydown', listener);
    return () => window.removeEventListener('keydown', listener);
  }, []);

  useEffect(() => {
    if (!enabled) setSearch(null);
  }, [enabled]);

  // Both the toolbar and Search diagnostics open the same fresh status view.
  const changeSettings = useCallback(
    (tab: SettingsTab | null) => {
      if (tab === 'memory') {
        void client.invalidateQueries({ queryKey: memoryStatusOptions().queryKey, exact: true });
      }
      setSettings(tab);
    },
    [client],
  );

  const settingsControl = useMemo<[SettingsTab | null, typeof changeSettings]>(
    () => [settings, changeSettings],
    [settings, changeSettings],
  );

  return {
    settings: settingsControl,
    openSearch: enabled ? openSearch : undefined,
    searchOpen: enabled && search !== null,
    searchProject: search?.project,
    closeSearch,
    diagnostics: () => {
      closeSearch(false);
      changeSettings('memory');
    },
    conversationKey,
    findOpen,
    findQuery: activeFind?.query ?? '',
    findSelected: activeFind?.selected,
    setFindQuery,
    setFindSelected,
    findOwnerId,
    findForegroundOwner,
    findFocus,
    openFind: conversationKey ? openOrFocusFind : undefined,
    closeFind,
    selectMatch,
    landing: {
      jump: accepted,
      onMissing: () => {
        if (!accepted) return;
        setMissing(accepted.token);
        if (arrival.data?.centered) void view.latest();
      },
    },
    notice,
  };
}
