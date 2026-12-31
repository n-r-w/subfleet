import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { fetchQuota, triggerQuotaRefresh } from '../api/quota';
import {
  patchSettings,
  readStringListSetting,
  readStringSetting,
  stringListSettingValue,
  stringSettingValue,
} from '../api/settings';
import { ApiError } from '../api/transport';
import type { QuotaDisplayMode, WebQuotaResponse, WebQuotaSubscription } from '../api/types';
import type { StreamConnectionState } from './useWebStream';

/** Shared TanStack Query prefix invalidated by quota SSE and reconnect reconciliation. */
const QUOTA_QUERY_KEY = ['quota'] as const;
const QUOTA_SUMMARY_KEY = ['quota', 'summary'] as const;
const QUOTA_DETAIL_KEY = ['quota', 'detail'] as const;

/** Shared settings namespace and keys persisting daemon-wide quota preferences. */
const QUOTA_SETTINGS_NAMESPACE = 'quota';
const DISPLAY_MODE_KEY = 'display_mode';
const DISABLED_SUBSCRIPTIONS_KEY = 'disabled_subscriptions';

/** TanStack Query mutation scope serializing consecutive preference writes. */
const QUOTA_PREFERENCES_SCOPE = { id: 'quota-preferences' } as const;

/** Pending local preference write queued through the serialized mutation scope. */
type PreferenceIntent =
  | {
      /** Orientation switch between Remaining and Used. */
      kind: 'mode';
      /** Target display orientation. */
      mode: QuotaDisplayMode;
      /** Monotonic local sequence used to guard rollback and settlement cleanup. */
      seq: number;
    }
  | {
      /** Per-subscription enable or disable switch in Settings. */
      kind: 'toggle';
      /** Canonical subscription identifier. */
      id: string;
      /** Target enabled state. */
      enabled: boolean;
      /** Monotonic local sequence used to guard rollback and settlement cleanup. */
      seq: number;
    };

/** Shared quota state and actions owned once above TopBar and SettingsModal. */
export interface QuotaController {
  /** Whether the Workbench live stream is currently connected. */
  live: boolean;
  /** Effective display orientation with optimistic local edits applied. */
  displayMode: QuotaDisplayMode;
  /** Latest successful snapshot timestamp across enabled subscriptions. */
  updatedAt?: string;
  /** Whether a daemon quota probe or refresh request is currently active. */
  refreshing: boolean;
  /** All discovered subscriptions with optimistic enabled state applied. */
  subscriptions: WebQuotaSubscription[];
  /** Enabled subscriptions that have cached data or an error to render. */
  visibleSubscriptions: WebQuotaSubscription[];
  /** Whether the TopBar breakdown popover is open. */
  popoverOpen: boolean;
  /** Opens or closes the TopBar breakdown popover. */
  setPopoverOpen: (open: boolean) => void;
  /** Whether initial full detail is still loading after opening the popover. */
  detailLoading: boolean;
  /** Error message when fetching full detail fails while the popover is open. */
  detailError: string | null;
  /** Retries fetching full detail for the open popover. */
  retryDetail: () => void;
  /** Error message when persisting quota preferences fails. */
  saveError: string | null;
  /** Error message when scheduling a manual refresh fails. */
  refreshError: string | null;
  /** Persists the quota display orientation via shared settings. */
  setDisplayMode: (mode: QuotaDisplayMode) => void;
  /** Persists one subscription's enabled flag via shared settings. */
  setSubscriptionEnabled: (id: string, enabled: boolean) => void;
  /** Triggers an asynchronous quota refresh on the daemon. */
  refresh: () => void;
}

/** Reports whether a subscription has cached quota data or an error to display. */
export function hasQuotaDisplayState(sub: WebQuotaSubscription): boolean {
  return (
    sub.has_error ||
    sub.updated_at !== undefined ||
    sub.summary_windows.length > 0 ||
    (sub.groups !== undefined && sub.groups.length > 0) ||
    sub.credits !== undefined
  );
}

/** Extracts the complete original error text from API or runtime failures. */
function formatQuotaError(err: unknown): string {
  if (err instanceof ApiError) return err.detail;
  if (err instanceof Error && err.message) return err.message;
  return 'Request failed';
}

/** Projects a detail payload down to bounded summary fields so closing never reverts to stale data. */
function toSummarySnapshot(data: WebQuotaResponse): WebQuotaResponse {
  return {
    display_mode: data.display_mode,
    updated_at: data.updated_at,
    refreshing: data.refreshing,
    disabled_subscriptions: Array.isArray(data.disabled_subscriptions)
      ? [...data.disabled_subscriptions]
      : [],
    subscriptions: Array.isArray(data.subscriptions)
      ? data.subscriptions.map(
          ({ credits: _credits, error: _error, groups: _groups, ...summary }) => summary,
        )
      : [],
  };
}

/** Applies a confirmed display mode update to cached quota snapshots. */
function applyConfirmedDisplayMode(
  prev: WebQuotaResponse | undefined,
  mode: QuotaDisplayMode,
): WebQuotaResponse | undefined {
  if (!prev) return prev;
  return { ...prev, display_mode: mode };
}

/** Applies a confirmed disabled-subscriptions list to cached quota snapshots. */
function applyConfirmedDisabled(
  prev: WebQuotaResponse | undefined,
  disabled: string[],
): WebQuotaResponse | undefined {
  if (!prev) return prev;
  const disabledSet = new Set(disabled);
  return {
    ...prev,
    disabled_subscriptions: [...disabled],
    subscriptions: prev.subscriptions.map((sub) => ({
      ...sub,
      enabled: !disabledSet.has(sub.id),
    })),
  };
}

/** Owns quota queries, popover depth switching, serialized preference writes, and manual refresh. */
export function useQuota(connectionState: StreamConnectionState): QuotaController {
  const queryClient = useQueryClient();
  const live = connectionState === 'live';

  const [popoverOpen, setPopoverOpenState] = useState(false);
  const [pendingMode, setPendingMode] = useState<{ mode: QuotaDisplayMode; seq: number } | null>(
    null,
  );
  const [pendingToggles, setPendingToggles] = useState<
    ReadonlyMap<string, { enabled: boolean; seq: number }>
  >(() => new Map());
  const [saveError, setSaveError] = useState<string | null>(null);
  const [refreshError, setRefreshError] = useState<string | null>(null);

  const lastConfirmedDisabledRef = useRef<string[]>([]);
  const syncedResponseRef = useRef<WebQuotaResponse | undefined>(undefined);
  const inFlightPreferenceCountRef = useRef(0);
  const intentSeqRef = useRef(0);
  const refreshInFlightRef = useRef(false);

  const summaryQuery = useQuery({
    queryKey: QUOTA_SUMMARY_KEY,
    queryFn: ({ signal }) => fetchQuota(false, signal),
    enabled: live && !popoverOpen,
    staleTime: Number.POSITIVE_INFINITY,
  });

  const detailQuery = useQuery({
    queryKey: QUOTA_DETAIL_KEY,
    queryFn: async ({ signal }) => {
      const data = await fetchQuota(true, signal);
      // Keep summary cache synchronized so closing the popover never reverts to older pre-open data.
      queryClient.setQueryData(QUOTA_SUMMARY_KEY, toSummarySnapshot(data));
      return data;
    },
    enabled: live && popoverOpen,
    staleTime: Number.POSITIVE_INFINITY,
  });

  const activeData = popoverOpen
    ? detailQuery.data &&
      (!summaryQuery.data || detailQuery.dataUpdatedAt >= summaryQuery.dataUpdatedAt)
      ? detailQuery.data
      : (summaryQuery.data ?? detailQuery.data)
    : (summaryQuery.data ?? detailQuery.data);

  // Sync the confirmed disabled list from fresh reads whenever no preference write is in flight.
  useEffect(() => {
    if (
      activeData &&
      activeData !== syncedResponseRef.current &&
      inFlightPreferenceCountRef.current === 0
    ) {
      syncedResponseRef.current = activeData;
      lastConfirmedDisabledRef.current = Array.isArray(activeData.disabled_subscriptions)
        ? [...activeData.disabled_subscriptions]
        : [];
    }
  }, [activeData]);

  const preferenceMutation = useMutation({
    scope: QUOTA_PREFERENCES_SCOPE,
    mutationFn: async (intent: PreferenceIntent) => {
      if (intent.kind === 'mode') {
        const resolved = await patchSettings(QUOTA_SETTINGS_NAMESPACE, {
          values: { [DISPLAY_MODE_KEY]: stringSettingValue(intent.mode) },
        });
        const confirmedDisabled = readStringListSetting(resolved, DISABLED_SUBSCRIPTIONS_KEY);
        if (confirmedDisabled) {
          lastConfirmedDisabledRef.current = confirmedDisabled;
        }
        const confirmedMode =
          (readStringSetting(resolved, DISPLAY_MODE_KEY) as QuotaDisplayMode | undefined) ??
          intent.mode;
        return { kind: 'mode' as const, intent, confirmedMode };
      }

      // Compute the replacement list at execution time from the latest confirmed state so rapid
      // toggles compose cleanly and preserve unrelated absent subscription IDs.
      const base = lastConfirmedDisabledRef.current;
      const nextDisabled = intent.enabled
        ? base.filter((id) => id !== intent.id)
        : base.includes(intent.id)
          ? [...base]
          : [...base, intent.id];
      const resolved = await patchSettings(QUOTA_SETTINGS_NAMESPACE, {
        values: { [DISABLED_SUBSCRIPTIONS_KEY]: stringListSettingValue(nextDisabled) },
      });
      const confirmedDisabled =
        readStringListSetting(resolved, DISABLED_SUBSCRIPTIONS_KEY) ?? nextDisabled;
      lastConfirmedDisabledRef.current = confirmedDisabled;
      return { kind: 'toggle' as const, intent, confirmedDisabled };
    },
    onSuccess: (result) => {
      if (result.kind === 'mode') {
        queryClient.setQueriesData<WebQuotaResponse>({ queryKey: QUOTA_QUERY_KEY }, (prev) =>
          applyConfirmedDisplayMode(prev, result.confirmedMode),
        );
        setPendingMode((current) => (current?.seq === result.intent.seq ? null : current));
      } else {
        queryClient.setQueriesData<WebQuotaResponse>({ queryKey: QUOTA_QUERY_KEY }, (prev) =>
          applyConfirmedDisabled(prev, result.confirmedDisabled),
        );
        setPendingToggles((prev) => {
          const entry = prev.get(result.intent.id);
          if (!entry || entry.seq !== result.intent.seq) return prev;
          const next = new Map(prev);
          next.delete(result.intent.id);
          return next;
        });
      }
      void queryClient.invalidateQueries({ queryKey: QUOTA_QUERY_KEY }, { cancelRefetch: false });
    },
    onError: (err, intent) => {
      if (intent.kind === 'mode') {
        setPendingMode((current) => (current?.seq === intent.seq ? null : current));
      } else {
        setPendingToggles((prev) => {
          const entry = prev.get(intent.id);
          if (!entry || entry.seq !== intent.seq) return prev;
          const next = new Map(prev);
          next.delete(intent.id);
          return next;
        });
      }
      setSaveError(formatQuotaError(err));
    },
    onSettled: () => {
      inFlightPreferenceCountRef.current = Math.max(0, inFlightPreferenceCountRef.current - 1);
    },
  });

  const refreshMutation = useMutation({
    mutationFn: triggerQuotaRefresh,
    onError: (err) => {
      setRefreshError(formatQuotaError(err));
    },
    onSettled: () => {
      refreshInFlightRef.current = false;
    },
  });

  const displayMode: QuotaDisplayMode =
    pendingMode?.mode ?? activeData?.display_mode ?? 'remaining';

  const subscriptions = useMemo<WebQuotaSubscription[]>(() => {
    const source = Array.isArray(activeData?.subscriptions) ? activeData.subscriptions : [];
    if (pendingToggles.size === 0) return source;
    return source.map((sub) => {
      const pending = pendingToggles.get(sub.id);
      return pending === undefined ? sub : { ...sub, enabled: pending.enabled };
    });
  }, [activeData?.subscriptions, pendingToggles]);

  const visibleSubscriptions = useMemo(
    () => subscriptions.filter((sub) => sub.enabled && hasQuotaDisplayState(sub)),
    [subscriptions],
  );

  // Close the popover whenever connectivity drops or zero enabled subscriptions have displayable state.
  useEffect(() => {
    if (!live || visibleSubscriptions.length === 0) {
      setPopoverOpenState(false);
    }
  }, [live, visibleSubscriptions.length]);

  const effectivePopoverOpen = live && popoverOpen && visibleSubscriptions.length > 0;
  const serverRefreshing = Boolean(activeData?.refreshing);
  const refreshing = serverRefreshing || refreshMutation.isPending;

  const setPopoverOpen = useCallback(
    (open: boolean) => {
      if (!open) {
        setPopoverOpenState(false);
        setRefreshError(null);
        return;
      }
      if (!live) return;
      setRefreshError(null);
      setPopoverOpenState(true);
    },
    [live],
  );

  const preferenceMutate = preferenceMutation.mutate;
  const setDisplayMode = useCallback(
    (mode: QuotaDisplayMode) => {
      if (!live) return;
      const seq = ++intentSeqRef.current;
      setSaveError(null);
      setPendingMode({ mode, seq });
      inFlightPreferenceCountRef.current += 1;
      preferenceMutate({ kind: 'mode', mode, seq });
    },
    [live, preferenceMutate],
  );

  const setSubscriptionEnabled = useCallback(
    (id: string, enabled: boolean) => {
      if (!live) return;
      if (
        activeData &&
        activeData !== syncedResponseRef.current &&
        inFlightPreferenceCountRef.current === 0
      ) {
        syncedResponseRef.current = activeData;
        lastConfirmedDisabledRef.current = Array.isArray(activeData.disabled_subscriptions)
          ? [...activeData.disabled_subscriptions]
          : [];
      }
      const seq = ++intentSeqRef.current;
      setSaveError(null);
      setPendingToggles((prev) => {
        const next = new Map(prev);
        next.set(id, { enabled, seq });
        return next;
      });
      inFlightPreferenceCountRef.current += 1;
      preferenceMutate({ kind: 'toggle', id, enabled, seq });
    },
    [activeData, live, preferenceMutate],
  );

  const refreshMutate = refreshMutation.mutate;
  const refreshPending = refreshMutation.isPending;
  const refresh = useCallback(() => {
    if (!live || refreshInFlightRef.current || refreshPending || serverRefreshing) return;
    refreshInFlightRef.current = true;
    setRefreshError(null);
    refreshMutate();
  }, [live, refreshMutate, refreshPending, serverRefreshing]);

  const refetchDetail = detailQuery.refetch;
  const retryDetail = useCallback(() => {
    void refetchDetail();
  }, [refetchDetail]);

  const detailLoading = effectivePopoverOpen && detailQuery.isFetching && !detailQuery.data;
  const detailError =
    effectivePopoverOpen && detailQuery.isError ? formatQuotaError(detailQuery.error) : null;
  const updatedAt = activeData?.updated_at;

  return useMemo<QuotaController>(
    () => ({
      live,
      displayMode,
      updatedAt,
      refreshing,
      subscriptions,
      visibleSubscriptions,
      popoverOpen: effectivePopoverOpen,
      setPopoverOpen,
      detailLoading,
      detailError,
      retryDetail,
      saveError,
      refreshError,
      setDisplayMode,
      setSubscriptionEnabled,
      refresh,
    }),
    [
      live,
      displayMode,
      updatedAt,
      refreshing,
      subscriptions,
      visibleSubscriptions,
      effectivePopoverOpen,
      setPopoverOpen,
      detailLoading,
      detailError,
      retryDetail,
      saveError,
      refreshError,
      setDisplayMode,
      setSubscriptionEnabled,
      refresh,
    ],
  );
}
