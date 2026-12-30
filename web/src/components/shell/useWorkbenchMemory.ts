import { useQuery, useQueryClient } from '@tanstack/react-query';
import { useCallback, useEffect, useEffectEvent, useMemo, useRef, useState } from 'react';
import { useLocation } from 'react-router';
import { fetchMemoryAvailability } from '../../api/client';
import { type MemoryJump, staleMemoryEntry } from '../../state/memoryJump';
import { memoryKey, memoryStatusOptions } from '../../state/memoryQueries';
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

/** Current transcript navigation, whether opened directly or by a search hit. */
interface MemoryView {
  /** Whether the selected conversation participates in local history search. */
  managed: boolean;
  /** Whether the normal transcript has loaded and navigation is possible. */
  ready: boolean;
  /** Whether a workbench overlay is currently covering the transcript. */
  covered: boolean;
  /** Checks the exact target in the current window before requesting it. */
  contains: (jump: MemoryJump) => boolean;
  /** Fetches the target's centered window. */
  around: (cursor: number, signal?: AbortSignal) => Promise<boolean | number | undefined>;
  /** Restores the standard live/latest window after an unrenderable target. */
  latest: () => Promise<boolean | undefined>;
}

/** Owns keyboard gestures, transient route intents, and the accepted transcript landing. */
export function useWorkbenchMemory(view: MemoryView) {
  const location = useLocation();
  const client = useQueryClient();
  const [settings, setSettings] = useState<SettingsTab | null>(null);
  const [search, setSearch] = useState<{
    /** Explicit project selected when Search was launched from a project menu. */
    project?: SearchProjectTarget;
  } | null>(null);
  const [findRoute, setFindRoute] = useState<string>();
  const [findRequest, setFindRequest] = useState<MemoryJump>();
  const [missing, setMissing] = useState<number>();
  const [expired, setExpired] = useState<number>();
  const searchInvoker = useRef<HTMLElement | null>(null);
  const findInvoker = useRef<HTMLElement | null>(null);
  const findOpen = findRoute === location.key && view.managed;
  const routeRequest: MemoryJump | undefined = location.state?.memoryJump;
  const jump = findOpen ? findRequest : routeRequest;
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
  const openFind = (source: HTMLElement | null) => {
    findInvoker.current = source;
    if (routeRequest) setExpired(routeRequest.token);
    setFindRequest(undefined);
    setFindRoute(location.key);
  };
  const closeSearch = (restore = true) => {
    setSearch(null);
    if (restore) requestAnimationFrame(() => searchInvoker.current?.focus({ preventScroll: true }));
  };
  const closeFind = () => {
    setFindRequest(undefined);
    setFindRoute(undefined);
    findInvoker.current?.focus({ preventScroll: true });
  };
  const shortcuts = useEffectEvent((event: KeyboardEvent) => {
    if (
      event.defaultPrevented ||
      event.isComposing ||
      event.altKey ||
      event.shiftKey ||
      !(event.ctrlKey || event.metaKey)
    )
      return;
    const modal =
      search !== null || settings !== null || document.querySelector('[aria-modal="true"]');
    const source = document.activeElement instanceof HTMLElement ? document.activeElement : null;
    if (event.key.toLowerCase() === 'k' && enabled && !modal) {
      event.preventDefault();
      openSearch(source);
    } else if (
      event.key.toLowerCase() === 'f' &&
      view.managed &&
      !findOpen &&
      !modal &&
      !view.covered
    ) {
      event.preventDefault();
      openFind(source);
    }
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
      if (tab === 'memory')
        void client.invalidateQueries({ queryKey: memoryStatusOptions().queryKey, exact: true });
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
    findOpen,
    openFind: view.managed ? openFind : undefined,
    closeFind,
    selectMatch: setFindRequest,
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
