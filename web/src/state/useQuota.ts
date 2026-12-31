import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { fetchQuota, triggerQuotaRefresh } from '../api/quota';
import {
  fetchSettings,
  patchSettings,
  readStringListSetting,
  readStringSetting,
  stringListSettingValue,
  stringSettingValue,
} from '../api/settings';
import { ApiError } from '../api/transport';
import type { QuotaDisplayMode, WebQuotaResponse, WebQuotaSubscription } from '../api/types';
import { useManualRead } from './readFeedback';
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

/** Active quota query depth controlled by connectivity and popover visibility. */
type QuotaDepth = 'none' | 'summary' | 'detail';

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
  /** Automatic reads failed without confirming the current quota. */
  summaryUnavailable?: boolean;
  /** A previously loaded breakdown could not be refreshed. */
  detailStale?: boolean;
  /** Diagnostic for an explicit summary retry. */
  summaryError: string | null;
  /** Retries fetching the quota summary snapshot. */
  retrySummary: () => void;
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
function hasQuotaDisplayState(sub: WebQuotaSubscription): boolean {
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

/** Reports whether a failed preference PATCH was definitely rejected by the server before commit. */
function isDefiniteClientRejection(err: unknown): boolean {
  return err instanceof ApiError && err.status >= 400 && err.status < 500;
}

/** Constructs an AbortError used to fence responses from canceled or retired query depths. */
function makeAbortError(): Error {
  return new DOMException('Quota query canceled', 'AbortError');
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
  const disabledBaseUncertainRef = useRef(false);
  const syncedResponseRef = useRef<WebQuotaResponse | undefined>(undefined);
  const inFlightPreferenceCountRef = useRef(0);
  const intentSeqRef = useRef(0);
  const refreshInFlightRef = useRef(false);

  const activeDepth: QuotaDepth = !live ? 'none' : popoverOpen ? 'detail' : 'summary';
  const activeDepthRef = useRef<QuotaDepth>(activeDepth);
  const fetchEpochRef = useRef(0);
  const lastAcceptedDepthRef = useRef<'summary' | 'detail' | null>(null);

  // Cancel departing depth reads and offline reads before useQuery observers start the next depth,
  // preventing late responses from overwriting newer state or corrupting the preference base.
  useEffect(() => {
    if (activeDepthRef.current === activeDepth) return;
    activeDepthRef.current = activeDepth;
    fetchEpochRef.current += 1;
    if (activeDepth === 'none') {
      void queryClient.cancelQueries({ queryKey: QUOTA_QUERY_KEY });
    } else if (activeDepth === 'detail') {
      void queryClient.cancelQueries({ queryKey: QUOTA_SUMMARY_KEY, exact: true });
    } else {
      void queryClient.cancelQueries({ queryKey: QUOTA_DETAIL_KEY, exact: true });
    }
  }, [activeDepth, queryClient]);

  const summaryQuery = useQuery({
    queryKey: QUOTA_SUMMARY_KEY,
    queryFn: async ({ signal }) => {
      const epoch = fetchEpochRef.current;
      const data = await fetchQuota(false, signal);
      if (
        signal.aborted ||
        epoch !== fetchEpochRef.current ||
        activeDepthRef.current !== 'summary'
      ) {
        throw makeAbortError();
      }
      lastAcceptedDepthRef.current = 'summary';
      return data;
    },
    enabled: live && !popoverOpen,
    staleTime: Number.POSITIVE_INFINITY,
  });

  const detailQuery = useQuery({
    queryKey: QUOTA_DETAIL_KEY,
    queryFn: async ({ signal }) => {
      const epoch = fetchEpochRef.current;
      const data = await fetchQuota(true, signal);
      if (
        signal.aborted ||
        epoch !== fetchEpochRef.current ||
        activeDepthRef.current !== 'detail'
      ) {
        throw makeAbortError();
      }
      lastAcceptedDepthRef.current = 'detail';
      // Keep summary cache synchronized so closing the popover never reverts to older pre-open data.
      queryClient.setQueryData(QUOTA_SUMMARY_KEY, toSummarySnapshot(data));
      return data;
    },
    enabled: live && popoverOpen,
    staleTime: Number.POSITIVE_INFINITY,
  });

  const detailIsAtLeastAsFresh =
    lastAcceptedDepthRef.current !== null
      ? lastAcceptedDepthRef.current === 'detail'
      : detailQuery.dataUpdatedAt >= summaryQuery.dataUpdatedAt;
  const activeData = popoverOpen
    ? detailQuery.data && (!summaryQuery.data || detailIsAtLeastAsFresh)
      ? detailQuery.data
      : (summaryQuery.data ?? detailQuery.data)
    : (summaryQuery.data ?? detailQuery.data);

  // Adopts a fresh quota snapshot's disabled list when no preference write or ambiguity is active.
  const adoptConfirmedResponse = useCallback((response: WebQuotaResponse | undefined) => {
    if (
      response &&
      response !== syncedResponseRef.current &&
      inFlightPreferenceCountRef.current === 0 &&
      !disabledBaseUncertainRef.current
    ) {
      syncedResponseRef.current = response;
      lastConfirmedDisabledRef.current = Array.isArray(response.disabled_subscriptions)
        ? [...response.disabled_subscriptions]
        : [];
    }
  }, []);

  // Sync the confirmed disabled list from fresh reads whenever no preference write is in flight
  // and no prior ambiguous PATCH still requires explicit reconciliation.
  useEffect(() => {
    adoptConfirmedResponse(activeData);
  }, [activeData, adoptConfirmedResponse]);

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
          disabledBaseUncertainRef.current = false;
        }
        const confirmedMode =
          (readStringSetting(resolved, DISPLAY_MODE_KEY) as QuotaDisplayMode | undefined) ??
          intent.mode;
        return { kind: 'mode' as const, confirmedMode, confirmedDisabled };
      }

      // After an ambiguous PATCH failure, reconcile directly from authoritative shared quota settings
      // inside the serialized mutation queue so SQLite read failures propagate and open detail stays intact.
      if (disabledBaseUncertainRef.current) {
        const list = await fetchSettings(undefined, undefined, QUOTA_SETTINGS_NAMESPACE);
        const quotaNamespace = list.namespaces.find(
          (ns) => ns.namespace === QUOTA_SETTINGS_NAMESPACE,
        );
        const reconciledDisabled = quotaNamespace
          ? readStringListSetting(quotaNamespace, DISABLED_SUBSCRIPTIONS_KEY)
          : undefined;
        if (!reconciledDisabled) {
          throw new Error('Could not verify saved subscription quota preferences.');
        }
        lastConfirmedDisabledRef.current = [...reconciledDisabled];
        disabledBaseUncertainRef.current = false;
      }

      // Compute the replacement list at execution time from the latest confirmed state so rapid
      // toggles compose cleanly and preserve unrelated absent subscription IDs.
      const base = lastConfirmedDisabledRef.current;
      const nextDisabled = intent.enabled
        ? base.filter((id) => id !== intent.id)
        : base.includes(intent.id)
          ? [...base]
          : [...base, intent.id];
      try {
        const resolved = await patchSettings(QUOTA_SETTINGS_NAMESPACE, {
          values: { [DISABLED_SUBSCRIPTIONS_KEY]: stringListSettingValue(nextDisabled) },
        });
        const confirmedDisabled =
          readStringListSetting(resolved, DISABLED_SUBSCRIPTIONS_KEY) ?? nextDisabled;
        lastConfirmedDisabledRef.current = confirmedDisabled;
        disabledBaseUncertainRef.current = false;
        return { kind: 'toggle' as const, confirmedDisabled };
      } catch (err) {
        if (!isDefiniteClientRejection(err)) {
          disabledBaseUncertainRef.current = true;
        }
        throw err;
      }
    },
    onSuccess: (result) => {
      // Fence and cancel any pre-write quota read before writing confirmed preferences to cache.
      fetchEpochRef.current += 1;
      void queryClient.cancelQueries({ queryKey: QUOTA_QUERY_KEY });
      if (result.kind === 'mode') {
        queryClient.setQueriesData<WebQuotaResponse>({ queryKey: QUOTA_QUERY_KEY }, (prev) => {
          const withMode = applyConfirmedDisplayMode(prev, result.confirmedMode);
          return result.confirmedDisabled
            ? applyConfirmedDisabled(withMode, result.confirmedDisabled)
            : withMode;
        });
      } else {
        queryClient.setQueriesData<WebQuotaResponse>({ queryKey: QUOTA_QUERY_KEY }, (prev) =>
          applyConfirmedDisabled(prev, result.confirmedDisabled),
        );
      }
      void queryClient.invalidateQueries({ queryKey: QUOTA_QUERY_KEY });
    },
    onError: (err) => {
      setSaveError(formatQuotaError(err));
    },
    onSettled: (_data, _error, intent) => {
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
      adoptConfirmedResponse(activeData);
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
    [activeData, adoptConfirmedResponse, live, preferenceMutate],
  );

  const refreshMutate = refreshMutation.mutate;
  const refreshPending = refreshMutation.isPending;
  const refresh = useCallback(() => {
    if (!live || refreshInFlightRef.current || refreshPending || serverRefreshing) return;
    refreshInFlightRef.current = true;
    setRefreshError(null);
    refreshMutate();
  }, [live, refreshMutate, refreshPending, serverRefreshing]);

  const { refresh: refetchSummary, failure: summaryFailure } = useManualRead(summaryQuery.refetch);
  const retrySummary = useCallback(() => {
    if (!live) return;
    void refetchSummary();
  }, [live, refetchSummary]);

  const { refresh: refetchDetail, failure: detailFailure } = useManualRead(detailQuery.refetch);
  const retryDetail = useCallback(() => {
    void refetchDetail();
  }, [refetchDetail]);

  const summaryUnavailable = summaryQuery.isError && summaryQuery.error !== summaryFailure;
  const summaryError =
    summaryQuery.error && !summaryUnavailable ? formatQuotaError(summaryQuery.error) : null;
  const detailStale =
    effectivePopoverOpen && detailQuery.isRefetchError && detailQuery.error !== detailFailure;
  const detailLoading = effectivePopoverOpen && detailQuery.isFetching && !detailQuery.data;
  const detailError =
    effectivePopoverOpen && detailQuery.isError && !detailStale
      ? formatQuotaError(detailQuery.error)
      : null;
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
      summaryUnavailable,
      detailStale,
      summaryError,
      retrySummary,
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
      summaryUnavailable,
      detailStale,
      summaryError,
      retrySummary,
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
