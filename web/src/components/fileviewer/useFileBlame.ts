import { useQuery, useQueryClient } from '@tanstack/react-query';
import { useEffect, useEffectEvent, useLayoutEffect, useMemo, useRef, useState } from 'react';
import { fetchWebFileBlame, fetchWebFileBlameStatus, WebFileBlameApiError } from '../../api/client';
import type { WebFileResponse, WorkspaceTarget } from '../../api/types';
import { fileBlameKey, fileBlameStatusKey } from '../../state/fileQueries';
import { retryRead } from '../../state/readFeedback';
import { monitorOwner, useMonitorInterest } from '../../state/useLiveWorkspace';
import { useMonitorRead } from '../../state/useMonitorRead';
import { countSourceLines } from '../codeeditor/textFormat';
import { belongsToFilesCheckout, blameButtonState } from './blame';
import { deniesSnapshot } from './snapshotAccess';
import { type PreviewMode, showsSource } from './sourceMode';

/** Snapshot mismatch diagnostics and the maximum automatic inspection retries. */
const changedSource = 'The file changed while Git blame was loading.';
const incompatibleRows = 'Git blame and the displayed source have different line counts.';
const maxReconciliations = 2;

/** Viewer context and inspection actions used by the attribution lifecycle. */
interface FileBlameOptions {
  /** Currently granted snapshot, omitted when denied. */
  file?: WebFileResponse;
  /** Grant used to address both blame routes. */
  token: string;
  /** Preview or Raw rendering mode. */
  mode: PreviewMode;
  /** Last inspected bytes are no longer available on disk. */
  stale: boolean;
  /** Viewer is visible and exposed. */
  active: boolean;
  /** Grant explicitly retired by monitoring. */
  revokedToken?: string;
  /** Git-capable Files checkout to observe. */
  gitFilesTarget?: WorkspaceTarget;
  /** Whether the owning file inspection is still reading. */
  inspecting: boolean;
  /** True while the local source buffer has unsaved edits; pauses active blame until clean. */
  dirty?: boolean;
  /** Path resolution rules for a browser open. */
  browserScope?: 'project' | 'host';
  /** Known checkout directory for other granted paths. */
  registeredBase?: string;
  /** Reopens the file through the viewer's existing inspection path. */
  reinspect: (cancelRefetch: boolean) => Promise<WebFileResponse | undefined>;
  /** Immediately suppresses a snapshot whose access has been denied. */
  deny: (token: string) => void;
}

/** Manages opt-in attribution, checkout dirty hints, and source snapshot alignment. */
export function useFileBlame({
  file,
  token,
  mode,
  stale,
  active,
  revokedToken,
  gitFilesTarget,
  inspecting,
  dirty = false,
  browserScope,
  registeredBase,
  reinspect,
  deny,
}: FileBlameOptions) {
  const client = useQueryClient();
  const [toggle, setToggle] = useState<{ path: string; enabled: boolean; rechecking?: boolean }>();
  if (file && toggle && file.path !== toggle.path) setToggle(undefined);
  const enabled = !!file && !!toggle?.enabled && toggle.path === file.path;
  const canProbe =
    active &&
    !!file &&
    showsSource(file.preview_kind, mode) &&
    !!file.text &&
    !stale &&
    revokedToken !== token;
  const statusKey = fileBlameStatusKey(token);
  const hash = file?.content_hash;
  const blameKey = useMemo(() => [...fileBlameKey(token), hash ?? ''] as const, [token, hash]);
  const snapshotKey = JSON.stringify(blameKey);
  const [blockedDenial, setBlockedDenial] = useState<{
    key: string;
    status?: boolean;
    blameError?: string;
  }>();
  const sameBlocked = blockedDenial?.key === snapshotKey ? blockedDenial : undefined;
  const statusBlocked = !!sameBlocked?.status;
  const blameBlocked = sameBlocked?.blameError !== undefined;

  function handleReadError(route: 'status' | 'blame', error: unknown, signal: AbortSignal) {
    if (signal.aborted) return;
    const recovery = fileLevelRecovery(error);
    if (recovery === 'deny') {
      // Bound automatic recovery per snapshot so a persistent blame-only denial cannot loop with a readable inspection.
      if ((route === 'status' && statusBlocked) || (route === 'blame' && blameBlocked)) return;
      const message = error instanceof Error ? error.message : String(error);
      setBlockedDenial((prior) => ({
        key: snapshotKey,
        status: (prior?.key === snapshotKey && prior.status) || route === 'status',
        blameError:
          route === 'blame' ? message : prior?.key === snapshotKey ? prior.blameError : undefined,
      }));
      deny(token);
    }
    if (recovery) void reinspect(true);
  }
  const status = useQuery({
    queryKey: statusKey,
    enabled: canProbe && !statusBlocked,
    retry: retryRead,

    networkMode: 'always',
    gcTime: 0,
    refetchOnWindowFocus: false,
    refetchOnReconnect: false,
    queryFn: async ({ signal }) => {
      try {
        return await fetchWebFileBlameStatus(token, signal);
      } catch (error) {
        handleReadError('status', error, signal);
        throw error;
      }
    },
  });
  const button = blameButtonState({
    file,
    mode,
    stale,
    status: status.isError ? undefined : status.data?.status,
  });
  const waitingForStatus = (status.isPending && !statusBlocked) || toggle?.rechecking;
  const paused = enabled && dirty && canProbe;
  const canBlame =
    canProbe &&
    enabled &&
    !dirty &&
    !waitingForStatus &&
    button !== 'hidden' &&
    button.kind === 'enabled';
  const query = useQuery({
    queryKey: blameKey,
    enabled: canBlame && !blameBlocked,
    retry: retryRead,
    staleTime: Infinity,
    gcTime: 0,

    networkMode: 'always',
    queryFn: async ({ signal }) => {
      try {
        return await fetchWebFileBlame(token, signal);
      } catch (error) {
        handleReadError('blame', error, signal);
        if (!signal.aborted && error instanceof WebFileBlameApiError) {
          switch (error.code) {
            case 'not_in_repository':
            case 'untracked':
            case 'no_commits':
            case 'git_unavailable':
              client.setQueryData(statusKey, { status: error.code });
              break;
          }
        }
        throw error;
      }
    },
  });

  const gitInterest =
    canProbe &&
    gitFilesTarget &&
    belongsToFilesCheckout({
      filesTarget: gitFilesTarget,
      browserScope,
      filePath: file?.path,
      registeredBase,
    })
      ? { ...monitorOwner(gitFilesTarget), kind: 'git' as const }
      : undefined;
  const { tick } = useMonitorInterest(gitInterest);
  useMonitorRead(
    token,
    tick,
    status.fetchStatus,
    () => void status.refetch({ cancelRefetch: false }),
    !!gitInterest,
  );

  // Keep the last confirmed HEAD across transient probe failures and only refresh a previously requested snapshot.
  const lastHeadOIDRef = useRef<{ token: string; hash?: string; oid?: string }>(undefined);
  const automaticBlame = useRef(false);
  const [headRefresh, setHeadRefresh] = useState<{ key: string; generation: number }>();
  const confirmed = status.isSuccess ? status.data : undefined;
  const head = confirmed?.head_oid;
  const availability = confirmed?.status;
  const hasBlame = !!query.data || query.isFetching;
  useEffect(() => {
    if (!availability) return;
    const previous = lastHeadOIDRef.current;
    lastHeadOIDRef.current = { token, hash, oid: head };
    const headChanged =
      Boolean(head) &&
      previous?.token === token &&
      previous.hash === hash &&
      previous.oid !== head &&
      Boolean(previous.oid || query.data);
    if (!headChanged) return;
    if (canBlame && hasBlame) {
      setHeadRefresh((prior) => ({ key: snapshotKey, generation: (prior?.generation ?? 0) + 1 }));
    } else if (!canBlame && enabled) {
      // Evict stale cached attribution while paused so undo or discard fetches fresh blame for the new HEAD.
      client.removeQueries({ queryKey: blameKey, exact: true });
    }
  }, [
    availability,
    blameKey,
    canBlame,
    client,
    enabled,
    hasBlame,
    head,
    hash,
    query.data,
    snapshotKey,
    token,
  ]);
  useMonitorRead(
    snapshotKey,
    headRefresh?.key === snapshotKey ? headRefresh.generation : 0,
    query.fetchStatus,
    () => {
      automaticBlame.current = true;
      void query.refetch({ cancelRefetch: false });
    },
    canBlame,
  );

  useLayoutEffect(() => {
    if (!canProbe || !enabled) {
      const current = client.getQueryState(blameKey);
      void client.cancelQueries({ queryKey: fileBlameKey(token) });
      // Cancellation restores the previous success. A suspended refresh must read again on resume.
      if (!canProbe && enabled && current?.fetchStatus === 'fetching' && current.data) {
        void client.invalidateQueries({ queryKey: blameKey, exact: true, refetchType: 'none' });
      }
    }
    if (!canProbe) void client.cancelQueries({ queryKey: fileBlameStatusKey(token) });
  }, [blameKey, canProbe, client, enabled, token]);

  function toggleBlame() {
    if (!file) return;
    if (enabled) {
      const filters = { queryKey: fileBlameKey(token) };
      void client.cancelQueries(filters);
      client.removeQueries(filters);
      setReconciliationFailure(undefined);
      reconciliation.current = undefined;
      setToggle({ path: file.path, enabled: false });
    } else if (toggle?.path === file.path) {
      // A manual re-toggle waits for fresh availability, even outside monitor coverage.
      setBlockedDenial(undefined);
      const next = { path: file.path, enabled: true, rechecking: true };
      setToggle(next);
      void status.refetch({ cancelRefetch: false }).finally(() => {
        setToggle((current) => (current === next ? { path: next.path, enabled: true } : current));
      });
    } else {
      setBlockedDenial(undefined);
      setToggle({ path: file.path, enabled: true });
    }
  }

  const data = canBlame && !query.error ? query.data : undefined;
  const source = data && file?.text;
  const count = useMemo(
    () => (source === undefined ? undefined : countSourceLines(source)),
    [source],
  );
  const mismatchedHash = data !== undefined && data.content_hash !== hash;
  const reconciliation = useRef<{ key: string; attempts: number }>(undefined);
  const [reconciliationFailure, setReconciliationFailure] = useState<string>();
  const recheckInspection = useEffectEvent(reinspect);
  const exhausted = mismatchedHash && reconciliationFailure === snapshotKey;
  useEffect(() => {
    if (data && !mismatchedHash) {
      reconciliation.current = undefined;
      setReconciliationFailure(undefined);
    }
    if (!mismatchedHash || exhausted || query.isFetching) return;
    const current =
      reconciliation.current?.key === snapshotKey
        ? reconciliation.current
        : { key: snapshotKey, attempts: 0 };
    reconciliation.current = current;
    let stopped = false;
    // A changed source hash naturally starts a different blame query.
    async function reconcile() {
      while (current.attempts < maxReconciliations) {
        current.attempts++;
        const inspected = await recheckInspection(false);
        if (stopped || (inspected && inspected.content_hash !== hash)) return;
        if (!inspected) break;
      }
      if (!stopped) setReconciliationFailure(snapshotKey);
    }
    void reconcile();
    return () => {
      stopped = true;
    };
  }, [data, exhausted, hash, mismatchedHash, query.isFetching, snapshotKey]);

  const wrongRows = data && !mismatchedHash && data.line_count !== count;
  const blame = !mismatchedHash && !wrongRows ? data : undefined;
  const diagnostic = !canBlame
    ? undefined
    : exhausted
      ? changedSource
      : wrongRows
        ? incompatibleRows
        : query.error && !(inspecting && fileLevelRecovery(query.error))
          ? query.error.message
          : !inspecting
            ? sameBlocked?.blameError
            : undefined;
  function retryBlame() {
    automaticBlame.current = false;
    reconciliation.current = undefined;
    setReconciliationFailure(undefined);
    setBlockedDenial((prior) =>
      prior?.key === snapshotKey ? { ...prior, blameError: undefined } : undefined,
    );
    void query.refetch({ cancelRefetch: false });
  }

  return {
    button,
    enabled,
    paused,
    loading:
      canProbe &&
      enabled &&
      !dirty &&
      !blame &&
      !diagnostic &&
      (!!waitingForStatus || query.isFetching || mismatchedHash),
    blame: dirty ? undefined : blame,
    diagnostic: dirty ? undefined : diagnostic,
    backgroundFailure: automaticBlame.current && !!query.error,
    retryBlame,
    toggleBlame,
  };
}

/** Identifies failures that require reopening the file, with immediate gating for denial. */
function fileLevelRecovery(error: unknown) {
  if (!(error instanceof WebFileBlameApiError)) return;
  if (deniesSnapshot(error)) return 'deny';
  switch (error.code) {
    case 'file_not_found':
    case 'unsupported_file':
      return 'reinspect';
  }
}
