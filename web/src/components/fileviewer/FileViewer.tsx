import type { Extension } from '@codemirror/state';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import {
  lazy,
  useCallback,
  useEffect,
  useId,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
} from 'react';
import { useLocation } from 'react-router';
import {
  buildFileContentUrl,
  fetchWebFile,
  openBrowserFile,
  saveWebFile,
  WebFileApiError,
} from '../../api/client';
import { type WebFileResponse, type WorkspaceTarget, workspaceTargetKey } from '../../api/types';
import { useDirtyGuardRegistration } from '../../state/DirtyGuardContext';
import type { FileTarget } from '../../state/sourceFiles';
import { ExternalEditorProvider } from '../../state/useExternalEditor';
import {
  monitorOwner,
  useMonitorConnected,
  useMonitorInterest,
} from '../../state/useLiveWorkspace';
import { useMonitorRead } from '../../state/useMonitorRead';
import { useRetainedQueryError } from '../../state/useRetainedQueryError';
import { useWorkspaceVisible, workspaceVisible } from '../../state/workspaceVisibility';
import type { CodeSourceHandle } from '../codeeditor/CodeSourceSurface';
import { countSourceLines, type LineRange } from '../codeeditor/textFormat';
import { useDocumentBuffer } from '../codeeditor/useDocumentBuffer';
import { CoverageNotice } from '../files/CoverageNotice';
import { useFindSurface } from '../find/FindShortcutContext';
import { FindBarBoundary, useFindFocus } from '../find/FindTrigger';
import '../find/FindViewport.css';
import { FileViewerBody } from './FileViewerBody';
import { FileViewerHeader, startNativeDownload, type ViewerPresentation } from './FileViewerHeader';
import { deniesSnapshot } from './snapshotAccess';
import { type PreviewMode, showsSource } from './sourceMode';
import { useFileBlame } from './useFileBlame';

/** Identifies a browser open whose POST response is already a complete inspection. */
export interface BrowserRequest {
  /** Owner to which the server grants this file. */
  target: WorkspaceTarget;
  /** Path resolution rules. */
  scope: 'project' | 'host';
  /** Navigation path as supplied by the browser. */
  path: string;
  /** Distinct identity for each explicit open. */
  requestId: number;
}

/** An inspection comes from a browser open or a granted token. */
type ViewerSource =
  | {
      browserRequest: BrowserRequest;
      token?: never;
      lineStart?: never;
      lineEnd?: never;
    }
  | (FileTarget & { browserRequest?: never });

/** Navigation and path-copy context shared across viewer surfaces. */
type ViewerProps = ViewerSource & {
  /** Saved Markdown reading offsets. */
  positions: Map<string, number>;
  /** Distinguishes a viewer page from a preview embedded in the Workbench. */
  presentation: ViewerPresentation;
  /** Independent position identity for this preview stack entry. */
  scrollKey?: string;
  /** Git-capable Files checkout, independent of the Changes selection. */
  gitFilesTarget?: WorkspaceTarget;
  /** Checkout directory enabling relative-path copy controls. */
  registeredBase?: string;
  /** Reports the loaded absolute path for Files row highlighting. */
  onLoadedPath?: (path?: string) => void;
  /** Dismisses a nested inspection stack. */
  onClose?: () => void;
  /** Returns to the preceding file or parent view. */
  onBack?: () => void;
  /** Whether the center stage occupies the full workspace. */
  focusExpanded?: boolean;
  /** Whether the host offers full-width inspection. */
  canToggleFocus?: boolean;
  /** Changes the center-stage width. */
  onToggleFocus?: () => void;
  /** Opens a nested document link. */
  onNavigateFile: (target: FileTarget) => void;
  /** Recovers a dead conversation grant using its original access path. */
  recoverGrant?: (signal: AbortSignal) => Promise<string | undefined>;
  /** Covered viewers do not issue background reads. */
  exposed?: boolean;
  /** Grant retired by the standalone monitor. */
  revokedToken?: string;
};

/** Selection and locator dismissal state bound to the currently inspected document. */
interface SourceSelection {
  /** The current successful inspection, if any. */
  file?: WebFileResponse;
  /** Range chosen for the current document. */
  range?: LineRange;
  /** True after the operator explicitly cleared the active range or incoming locator. */
  dismissed?: boolean;
}

/** Deferred in-file find adapter loaded only when the operator opens find. */
const LazyFileFindBar = lazy(() => import('./FileFindBar'));

/** Tooltip shown on the disabled header find button while viewing sandboxed HTML Preview. */
const htmlPreviewFindReason = 'Switch to Raw to find in source';

/** Message shown once a file grant is revoked. */
const revokedLinkMessage = 'The file link is no longer available.';

/** Converts an incoming locator to an initial range only for real source lines. */
function initialSourceRange(
  file: WebFileResponse,
  mode: PreviewMode,
  start?: number,
  end?: number,
  lineCount?: number,
): LineRange | undefined {
  if (!start || !Number.isInteger(start) || start < 1 || !showsSource(file.preview_kind, mode))
    return undefined;
  const count = lineCount ?? countSourceLines(file.text ?? '');
  if (start > count) return undefined;
  return { start, end: Math.min(end ?? start, count) };
}

// Coordinates inspection, in-place editing, live reconciliation, and download recovery for one file.
export function FileViewer({
  token = '',
  positions,
  lineStart,
  lineEnd,
  presentation,
  browserRequest,
  scrollKey,
  gitFilesTarget,
  registeredBase,
  onLoadedPath,
  onClose,
  onBack,
  focusExpanded,
  canToggleFocus,
  onToggleFocus,
  onNavigateFile,
  recoverGrant,
  exposed = true,
  revokedToken,
}: ViewerProps) {
  const [selection, setSelection] = useState<SourceSelection>();
  const [deniedSnapshot, setDeniedSnapshot] = useState<WebFileResponse>();
  const [saveDenial, setSaveDenial] = useState<WebFileApiError>();
  const [admittedSourceFile, setAdmittedSourceFile] = useState<WebFileResponse>();
  const [mode, setMode] = useState<PreviewMode>(lineStart ? 'raw' : 'preview');
  const [refreshingPreview, setRefreshingPreview] = useState(false);
  const [scrollNonce, setScrollNonce] = useState(0);
  const [findOpen, setFindOpen] = useState(false);
  const [findQuery, setFindQuery] = useState('');
  const [findExtensions, setFindExtensions] = useState<readonly Extension[]>();
  const sourceHandleRef = useRef<CodeSourceHandle | null>(null);
  const findFocus = useFindFocus();
  const queryClient = useQueryClient();
  const isBrowserOpen = !!browserRequest;
  const queryKey = browserRequest
    ? ([
        'browserFile',
        workspaceTargetKey(browserRequest.target),
        browserRequest.requestId,
      ] as const)
    : (['webFile', token] as const);
  const identity = JSON.stringify(queryKey);
  // A transient failure of the replacement grant must not restart the entire recovery.
  const triedRecovery = useRef(false);
  const visible = useWorkspaceVisible();
  const {
    data,
    error: inspectionError,
    refetch,
    fetchStatus,
    dataUpdatedAt,
  } = useQuery({
    queryKey,
    enabled: exposed && visible && (!revokedToken || revokedToken !== token),
    gcTime: 0,
    staleTime: Infinity,
    refetchOnWindowFocus: false,
    refetchOnReconnect: false,
    networkMode: 'always',
    retry: (count, error) =>
      count < 1 &&
      !triedRecovery.current &&
      exposed &&
      workspaceVisible() &&
      !(error instanceof WebFileApiError && [400, 403, 404, 422].includes(error.status)),
    queryFn: async ({ signal, client, queryKey }) => {
      // Reinspect browser opens through the same POST, including after a failed download probe.
      if (browserRequest)
        return openBrowserFile(
          browserRequest.target,
          { scope: browserRequest.scope, path: browserRequest.path },
          signal,
        );
      const resetRecovery = () => {
        triedRecovery.current = false;
      };
      try {
        let inspected: WebFileResponse;
        try {
          // After Drawer recovery the displayed file may use a replacement grant.
          const current = client.getQueryData<WebFileResponse>(queryKey);
          inspected = await fetchWebFile(current?.token ?? token, signal);
        } catch (error) {
          if (
            signal.aborted ||
            !recoverGrant ||
            triedRecovery.current ||
            !(error instanceof WebFileApiError) ||
            error.code !== 'grant_invalid'
          )
            throw error;
          // Keep the query pending across the renewal: never publish the first invalid grant.
          triedRecovery.current = true;
          // Cancellation must restore the attempt before a new inspection can start.
          signal.addEventListener('abort', resetRecovery, { once: true });
          try {
            const refreshed = await recoverGrant(signal);
            if (!refreshed || signal.aborted) throw error;
            inspected = await fetchWebFile(refreshed, signal);
          } catch (recoveryError) {
            setDeniedSnapshot(client.getQueryData<WebFileResponse>(queryKey));
            throw recoveryError;
          }
        }
        signal.throwIfAborted();
        resetRecovery();
        return inspected;
      } finally {
        signal.removeEventListener('abort', resetRecovery);
      }
    },
  });
  const buffer = useDocumentBuffer();
  const loadedFileKeyRef = useRef<string | undefined>(undefined);
  const lastAppliedUpdateRef = useRef<number>(0);

  const [monitorError, setMonitorError] = useState<Error | null>(null);
  const revokedError =
    revokedToken &&
    (revokedToken === token ||
      revokedToken === data?.token ||
      revokedToken === admittedSourceFile?.token)
      ? new WebFileApiError(404, {
          code: 'grant_invalid',
          error: revokedLinkMessage,
        })
      : undefined;
  const retainedInspectionError = useRetainedQueryError(identity, {
    data,
    error: inspectionError,
    fetchStatus,
  });
  const error = revokedError ?? saveDenial ?? retainedInspectionError;
  const backgroundFailure = !!error && error === monitorError;
  const isDefinitiveDenial = error instanceof WebFileApiError && deniesSnapshot(error);
  if (isDefinitiveDenial && (data !== deniedSnapshot || admittedSourceFile)) {
    if (data !== deniedSnapshot) setDeniedSnapshot(data);
    if (admittedSourceFile) setAdmittedSourceFile(undefined);
  }
  useLayoutEffect(() => {
    // Only a new successful inspection can release a denial, even if its bytes are unchanged.
    if (dataUpdatedAt) {
      setDeniedSnapshot(undefined);
      setSaveDenial(undefined);
    }
  }, [dataUpdatedAt]);
  const retainedDirtyOnError =
    !!error &&
    !isDefinitiveDenial &&
    buffer.dirty &&
    !!admittedSourceFile &&
    !triedRecovery.current;
  const stale =
    !!error &&
    !!data &&
    data !== deniedSnapshot &&
    !triedRecovery.current &&
    !isDefinitiveDenial &&
    (backgroundFailure ||
      (error instanceof WebFileApiError &&
        (error.code === 'file_not_found' ||
          (data.preview_kind === 'html' && (error.status === 0 || error.status >= 500)) ||
          retainedDirtyOnError)));
  const [firstRead, setFirstRead] = useState(0);
  if (!firstRead && dataUpdatedAt) setFirstRead(dataUpdatedAt);
  const rawInspected = (error && !stale) || data === deniedSnapshot ? undefined : data;
  // Keep an active dirty source session mounted across recoverable refresh errors or binary/oversized disk replacements.
  const replacedByNonSource = Boolean(
    !isDefinitiveDenial &&
      buffer.dirty &&
      admittedSourceFile &&
      rawInspected &&
      (!showsSource(rawInspected.preview_kind, 'raw') ||
        rawInspected.path !== admittedSourceFile.path),
  );
  const inspected = isDefinitiveDenial
    ? undefined
    : replacedByNonSource || (retainedDirtyOnError && !rawInspected)
      ? admittedSourceFile
      : rawInspected;

  // Manage logical LF document state, save snapshots, and live-refresh reconciliation.
  const sourceCapable = Boolean(inspected && showsSource(inspected.preview_kind, 'raw'));
  const fileLineCount = sourceCapable ? countSourceLines(buffer.state.currentDoc) : undefined;

  useLayoutEffect(() => {
    if (isDefinitiveDenial) return;
    if (rawInspected && showsSource(rawInspected.preview_kind, 'raw')) {
      const fileKey = `${rawInspected.path}:${rawInspected.preview_kind}`;
      const hash = rawInspected.content_hash ?? '';
      const text = rawInspected.text ?? '';
      if (loadedFileKeyRef.current !== fileKey) {
        if (loadedFileKeyRef.current && buffer.isDirty()) {
          // Never silently overwrite an unsaved draft when disk target identity changes.
          if (dataUpdatedAt !== lastAppliedUpdateRef.current) {
            lastAppliedUpdateRef.current = dataUpdatedAt;
            buffer.markUnsupportedOnDisk();
          }
          return;
        }
        loadedFileKeyRef.current = fileKey;
        lastAppliedUpdateRef.current = dataUpdatedAt;
        setAdmittedSourceFile(rawInspected);
        buffer.reloadFromDisk(text, hash);
        return;
      }
      setAdmittedSourceFile(rawInspected);
      if (dataUpdatedAt !== lastAppliedUpdateRef.current) {
        lastAppliedUpdateRef.current = dataUpdatedAt;
        buffer.reconcileDiskSnapshot(text, hash);
      }
      return;
    }
    if (rawInspected && !showsSource(rawInspected.preview_kind, 'raw')) {
      if (buffer.isDirty() && admittedSourceFile) {
        if (dataUpdatedAt !== lastAppliedUpdateRef.current) {
          lastAppliedUpdateRef.current = dataUpdatedAt;
          buffer.markUnsupportedOnDisk();
        }
      } else if (admittedSourceFile) {
        loadedFileKeyRef.current = undefined;
        setAdmittedSourceFile(undefined);
      }
    }
  }, [
    isDefinitiveDenial,
    rawInspected,
    admittedSourceFile,
    dataUpdatedAt,
    buffer.reloadFromDisk,
    buffer.reconcileDiskSnapshot,
    buffer.isDirty,
    buffer.markUnsupportedOnDisk,
  ]);

  useEffect(() => {
    if (stale && error instanceof WebFileApiError && error.code === 'file_not_found') {
      buffer.markRemovedOnDisk();
    }
  }, [stale, error, buffer.markRemovedOnDisk]);

  // When undo or Discard returns to clean after an unresolved conflict/removal/replacement, sync with disk.
  useEffect(() => {
    if (buffer.dirty || !buffer.state.diskDiverged) return;
    if (rawInspected && !showsSource(rawInspected.preview_kind, 'raw')) {
      loadedFileKeyRef.current = undefined;
      setAdmittedSourceFile(undefined);
      return;
    }
    void refetch({ cancelRefetch: false });
  }, [buffer.dirty, buffer.state.diskDiverged, rawInspected, refetch]);

  // React to same-token hash locator changes without remounting the viewer or losing unsaved edits.
  const prevLocatorRef = useRef({ lineStart, lineEnd });
  useLayoutEffect(() => {
    const previous = prevLocatorRef.current;
    if (previous.lineStart === lineStart && previous.lineEnd === lineEnd) return;
    prevLocatorRef.current = { lineStart, lineEnd };
    if (lineStart) {
      setMode('raw');
      if (inspected) {
        const nextRange = initialSourceRange(inspected, 'raw', lineStart, lineEnd, fileLineCount);
        setSelection({ file: inspected, range: nextRange, dismissed: false });
      }
      setScrollNonce((value) => value + 1);
    } else if (!buffer.isDirty()) {
      setMode('preview');
      setSelection({ file: inspected, range: undefined, dismissed: false });
    }
  }, [lineStart, lineEnd, inspected, fileLineCount, buffer.isDirty]);

  const saveBlocked = Boolean(
    buffer.state.conflict ||
      replacedByNonSource ||
      buffer.state.externalNotice === 'unsupported' ||
      buffer.state.externalNotice === 'removed' ||
      (stale && error instanceof WebFileApiError && error.code === 'file_not_found'),
  );

  const handleSave = useCallback(
    async (overrideExpectedHash?: string): Promise<boolean> => {
      if (!inspected || !showsSource(inspected.preview_kind, 'raw')) return false;
      if (!overrideExpectedHash && saveBlocked) return false;
      const activeToken = inspected.token;
      return buffer.submitSave(
        async (content, expectedHash) => {
          const saved = await saveWebFile(activeToken, {
            content,
            expected_hash: expectedHash,
          });
          queryClient.setQueryData<WebFileResponse>(queryKey, saved);
          return { contentHash: saved.content_hash ?? '' };
        },
        {
          overrideExpectedHash,
          onError: (saveErr) => {
            if (
              saveErr instanceof WebFileApiError &&
              (saveErr.code === 'grant_invalid' || saveErr.code === 'protected_path')
            ) {
              setSaveDenial(saveErr);
              setAdmittedSourceFile(undefined);
              setDeniedSnapshot(queryClient.getQueryData<WebFileResponse>(queryKey));
            }
          },
        },
      );
    },
    [buffer.submitSave, inspected, queryClient, queryKey, saveBlocked],
  );

  const handleDiscard = useCallback(() => {
    const hadDivergence = buffer.state.diskDiverged && !buffer.state.pendingDiskSnapshot;
    const isNowNonSource = Boolean(rawInspected && !showsSource(rawInspected.preview_kind, 'raw'));
    buffer.discard();
    if (isNowNonSource) {
      loadedFileKeyRef.current = undefined;
      setAdmittedSourceFile(undefined);
    } else if (hadDivergence) {
      void refetch({ cancelRefetch: false });
    }
  }, [
    buffer.discard,
    buffer.state.diskDiverged,
    buffer.state.pendingDiskSnapshot,
    rawInspected,
    refetch,
  ]);

  const [reloading, setReloading] = useState(false);
  const reloadingRef = useRef(false);
  const handleReloadFromDisk = useCallback(async () => {
    if (reloadingRef.current || buffer.state.saving) return;
    const docAtStart = buffer.getCurrentDoc();
    reloadingRef.current = true;
    setReloading(true);
    try {
      const result = await refetch({ cancelRefetch: false });
      if (result.isSuccess && showsSource(result.data.preview_kind, 'raw')) {
        const fileKey = `${result.data.path}:${result.data.preview_kind}`;
        const nextText = result.data.text ?? '';
        const nextHash = result.data.content_hash ?? '';
        lastAppliedUpdateRef.current = result.dataUpdatedAt;
        // Preserve edits typed after initiating reload by reconciling through normal dirty handling instead of clobbering.
        if (!buffer.getCurrentDoc().eq(docAtStart)) {
          if (loadedFileKeyRef.current && loadedFileKeyRef.current !== fileKey) {
            buffer.markUnsupportedOnDisk();
          } else {
            setAdmittedSourceFile(result.data);
            loadedFileKeyRef.current = fileKey;
            buffer.reconcileDiskSnapshot(nextText, nextHash);
          }
          return;
        }
        setAdmittedSourceFile(result.data);
        loadedFileKeyRef.current = fileKey;
        buffer.reloadFromDisk(nextText, nextHash);
      }
    } finally {
      reloadingRef.current = false;
      setReloading(false);
    }
  }, [
    buffer.getCurrentDoc,
    buffer.markUnsupportedOnDisk,
    buffer.reconcileDiskSnapshot,
    buffer.reloadFromDisk,
    buffer.state.saving,
    refetch,
  ]);

  const guardHandler = useMemo(
    () =>
      sourceCapable && inspected
        ? {
            isDirty: buffer.isDirty,
            save: () => handleSave(),
            discard: handleDiscard,
            label: inspected.name,
          }
        : null,
    [sourceCapable, inspected, buffer.isDirty, handleSave, handleDiscard],
  );
  useDirtyGuardRegistration(guardHandler, sourceCapable && buffer.dirty);

  // Keep grant retirement subscribed separately from a browser selector's file changes.
  const grant = useMonitorInterest(
    exposed && (inspected?.token || token)
      ? { kind: 'file', token: inspected?.token ?? token }
      : undefined,
  );
  const selector = browserRequest && {
    ...monitorOwner(browserRequest.target),
    kind: 'file' as const,
    ...(browserRequest.scope === 'host' ? { worktree_id: undefined } : {}),
    scope: browserRequest.scope,
    path: browserRequest.path,
  };
  const browserCoverage = useMonitorInterest(exposed ? selector : undefined);
  const { tick, reason } = browserRequest ? browserCoverage : grant;
  const active = exposed && visible;
  const blame = useFileBlame({
    file: inspected,
    token: data?.token ?? token,
    mode,
    stale,
    active,
    revokedToken,
    gitFilesTarget,
    inspecting: fetchStatus !== 'idle',
    dirty: sourceCapable && buffer.dirty,
    registeredBase,
    browserScope: browserRequest?.scope,
    deny: (deniedToken) => {
      const current = queryClient.getQueryData<WebFileResponse>(queryKey);
      if (current?.token === deniedToken) setDeniedSnapshot(current);
    },
    reinspect: async (cancelRefetch) => {
      const result = await refetch({ cancelRefetch });
      return result.isSuccess ? result.data : undefined;
    },
  });
  const connected = useMonitorConnected() && reason !== 'interest_limit';
  const [observed, setObserved] = useState({ tick, active, reconcile: false, generation: 0 });
  const dirtyTick = tick > 0 && tick !== observed.tick;
  const reveal = active && !observed.active && !!data;
  const localRead = active && (reveal || observed.reconcile) && !connected && !!data;
  const reconcile = !dirtyTick && !localRead && (reveal || observed.reconcile);
  if (tick !== observed.tick || active !== observed.active || reconcile !== observed.reconcile) {
    // Connected views use the post-admission hint rather than preempting it with an extra read.
    setObserved({
      tick,
      active,
      reconcile,
      generation: observed.generation + Number(dirtyTick || localRead),
    });
  }
  useLayoutEffect(() => {
    if (!active) void queryClient.cancelQueries({ queryKey: JSON.parse(identity), exact: true });
  }, [active, identity, queryClient]);
  useMonitorRead(
    identity,
    observed.generation,
    fetchStatus,
    () => {
      if (inspected || !revokedToken) {
        void refetch({ cancelRefetch: false }).then((result) => setMonitorError(result.error));
      }
    },
    active,
  );
  const location = useLocation();
  const key = scrollKey ?? location.key;
  let selectedRange = selection?.range;
  let locatorDismissed = selection?.dismissed ?? false;
  if (inspected !== selection?.file || (error && !selection)) {
    // Reconcile before rendering actions: token renewal alone does not change the document.
    const previous = selection?.file;
    if (!selection && inspected) {
      selectedRange = initialSourceRange(inspected, mode, lineStart, lineEnd);
      locatorDismissed = false;
    } else if (
      !inspected ||
      previous?.path !== inspected.path ||
      previous.preview_kind !== inspected.preview_kind
    ) {
      selectedRange = undefined;
      if (!inspected || previous?.path !== inspected.path) locatorDismissed = false;
    } else if (selectedRange) {
      selectedRange = initialSourceRange(inspected, mode, selectedRange.start, selectedRange.end);
      if (!selectedRange) locatorDismissed = true;
    }
    setSelection({ file: inspected, range: selectedRange, dismissed: locatorDismissed });
  }
  const setSelectedRange = (range?: LineRange) =>
    setSelection({ file: inspected, range, dismissed: range === undefined });
  const clearSelection = () => setSelection({ file: inspected, range: undefined, dismissed: true });

  const loaded = refreshingPreview ? undefined : inspected;
  const loadedPath = loaded?.path;
  const copyNotice = useId();
  const lineRange = loaded && showsSource(loaded.preview_kind, mode) ? selectedRange : undefined;
  useLayoutEffect(() => {
    onLoadedPath?.(loadedPath);
  }, [loadedPath, onLoadedPath]);
  const body = useRef<HTMLDivElement>(null);
  const preview = !error && data?.preview_kind === 'markdown' && mode === 'preview';
  const [frameMounted, setFrameMounted] = useState(false);
  const showFrame =
    !refreshingPreview &&
    !!inspected &&
    mode === 'preview' &&
    (frameMounted || inspected.preview_kind === 'html');
  if (frameMounted !== showFrame) setFrameMounted(showFrame);
  const [retrying, setRetrying] = useState(false);
  const retryingRef = useRef(false);
  const handleRetry = useCallback(async () => {
    if (retryingRef.current) return;
    retryingRef.current = true;
    setRetrying(true);
    try {
      await refetch({ cancelRefetch: false });
    } finally {
      retryingRef.current = false;
      setRetrying(false);
    }
  }, [refetch]);
  const refresh = () => {
    void refetch({ cancelRefetch: false });
  };
  async function inspectFrame() {
    if (!active || !workspaceVisible()) return undefined;
    const result = await refetch();
    return result.isSuccess ? result.data : undefined;
  }
  useLayoutEffect(() => {
    const element = body.current;
    if (!element || !preview) return;
    element.scrollTop = positions.get(key) ?? 0;
    return () => {
      positions.set(key, element.scrollTop);
    };
  }, [key, positions, preview]);

  const viewer = useRef<HTMLDivElement>(null);
  const pendingDownload = useRef(false);
  const previewRefresh = useRef(0);

  const findButtonState: 'hidden' | 'enabled' | 'disabled' =
    !inspected || (error && !stale)
      ? 'hidden'
      : (showFrame || inspected.preview_kind === 'html') && mode === 'preview'
        ? 'disabled'
        : inspected.preview_kind === 'text' ||
            inspected.preview_kind === 'markdown' ||
            (inspected.preview_kind === 'html' && mode === 'raw')
          ? 'enabled'
          : 'hidden';
  const findSurfaceMode: 'source' | 'markdown' =
    inspected?.preview_kind === 'markdown' && mode === 'preview' ? 'markdown' : 'source';

  const closeFind = useCallback(
    (restore = true) => {
      setFindOpen(false);
      setFindExtensions(undefined);
      if (restore) {
        findFocus.restoreFocus(() => {
          if (findSurfaceMode === 'source') sourceHandleRef.current?.focus();
        });
      }
    },
    [findFocus, findSurfaceMode],
  );

  const openOrFocusFind = useCallback(
    (invoker: HTMLElement | null) => {
      if (findButtonState !== 'enabled') return;
      if (findOpen) {
        findFocus.focusAndSelect();
        return;
      }
      findFocus.rememberInvoker(invoker);
      setFindOpen(true);
    },
    [findButtonState, findOpen, findFocus],
  );

  // Reset find state when navigating to a different file or entering an unsearchable state; preserve on same-path refresh.
  const fileSearchIdentity = inspected ? `${inspected.path}:${inspected.preview_kind}` : undefined;
  const lastSearchIdentityRef = useRef<string | undefined>(fileSearchIdentity);
  useLayoutEffect(() => {
    const previous = lastSearchIdentityRef.current;
    lastSearchIdentityRef.current = fileSearchIdentity;
    if (previous !== undefined && previous !== fileSearchIdentity) {
      setFindOpen(false);
      setFindQuery('');
      setFindExtensions(undefined);
    } else if (findOpen && findButtonState !== 'enabled') {
      setFindOpen(false);
      setFindExtensions(undefined);
    }
  }, [fileSearchIdentity, findOpen, findButtonState]);

  const { ownerId: findOwnerId, isForegroundOwner } = useFindSurface({
    active: exposed,
    searchable: findButtonState === 'enabled',
    open: findOpen,
    containerRef: viewer,
    onOpenOrFocus: openOrFocusFind,
    onClose: () => closeFind(true),
  });
  async function recoverDownload() {
    if (!viewer.current || pendingDownload.current) return;
    pendingDownload.current = true;
    try {
      // A failed refetch can retain stale data. Only resume a successful inspection.
      const result = await refetch({ cancelRefetch: false });
      if (viewer.current && result.isSuccess)
        startNativeDownload(buildFileContentUrl(result.data.token, true));
    } finally {
      pendingDownload.current = false;
    }
  }

  function showRaw() {
    previewRefresh.current += 1;
    setMode('raw');
    setRefreshingPreview(false);
    // Cancelling would revert the shared inspection to an expired token during download recovery.
    if (refreshingPreview && !pendingDownload.current)
      void queryClient.cancelQueries({ queryKey, exact: true });
  }

  async function changeMode(next: PreviewMode) {
    if (next === 'raw') {
      showRaw();
      return;
    }
    // Switching HTML Raw -> Preview closes find without stealing focus from Preview | Raw.
    if (
      (data?.preview_kind === 'html' || inspected?.preview_kind === 'html' || showFrame) &&
      findOpen
    ) {
      closeFind(false);
    }
    // Clear interactive selection when switching to rendered Preview, while retaining an undismissed link jump locator.
    setSelection((old) => ({ file: inspected, range: undefined, dismissed: old?.dismissed }));
    setMode(next);
    if (data?.preview_kind !== 'html') return;
    // Mount a fresh iframe only after inspection reconciles the file and its grant.
    const refreshId = ++previewRefresh.current;
    setRefreshingPreview(true);
    try {
      const result = await refetch({ cancelRefetch: false });
      if (
        previewRefresh.current === refreshId &&
        result.isError &&
        result.error instanceof WebFileApiError &&
        result.error.code !== 'grant_invalid'
      )
        setMode('raw');
    } finally {
      if (previewRefresh.current === refreshId) setRefreshingPreview(false);
    }
  }

  const jump = () => {
    showRaw();
    if (!selectedRange && inspected && lineStart && !locatorDismissed) {
      const restored = initialSourceRange(inspected, 'raw', lineStart, lineEnd);
      if (restored) setSelection({ file: inspected, range: restored, dismissed: false });
    }
    setScrollNonce((value) => value + 1);
  };

  // Expose active selection when present, or the incoming link locator until dismissed.
  const activeStart = selectedRange?.start ?? (!locatorDismissed ? lineStart : undefined);
  const activeEnd = selectedRange
    ? selectedRange.end !== selectedRange.start
      ? selectedRange.end
      : undefined
    : !locatorDismissed
      ? lineEnd
      : undefined;
  const targetStart = selectedRange?.start ?? (!locatorDismissed ? lineStart : undefined);
  const targetEnd = selectedRange?.end ?? (!locatorDismissed ? lineEnd : undefined);

  const editorLine =
    selectedRange?.start ??
    (loaded && !locatorDismissed && lineStart
      ? initialSourceRange(loaded, 'raw', lineStart, lineEnd, fileLineCount)?.start
      : undefined);

  const hasCopyContent = sourceCapable
    ? buffer.state.currentDoc.length > 0 || buffer.state.format.hasBom
    : Boolean(inspected?.text);

  const getCopyText = useCallback(() => {
    if (sourceCapable && buffer.dirty) return buffer.serializeCurrent();
    return inspected?.text ?? '';
  }, [sourceCapable, buffer.dirty, buffer.serializeCurrent, inspected?.text]);

  const markdownDraftText =
    inspected?.preview_kind === 'markdown' && mode === 'preview' && buffer.dirty
      ? buffer.serializeCurrent()
      : undefined;

  return (
    <ExternalEditorProvider hostUser={inspected?.host_user}>
      <div ref={viewer} className="sf-viewer">
        <FileViewerHeader
          copyNotice={copyNotice}
          file={inspected}
          stale={stale}
          dirty={sourceCapable && buffer.dirty}
          saving={buffer.state.saving}
          saveDisabled={saveBlocked}
          onSave={
            sourceCapable && (!stale || retainedDirtyOnError) ? () => void handleSave() : undefined
          }
          onDiscard={sourceCapable ? handleDiscard : undefined}
          hasCopyContent={hasCopyContent}
          getCopyText={getCopyText}
          blameButton={blame.button}
          blameEnabled={blame.enabled}
          blameLoading={blame.loading}
          onToggleBlame={blame.toggleBlame}
          frameMounted={showFrame}
          onDownloadFailure={recoverDownload}
          error={error instanceof WebFileApiError ? error : undefined}
          lineStart={activeStart}
          lineEnd={activeEnd}
          selectedRange={lineRange}
          editorLine={editorLine}
          presentation={presentation}
          registeredBase={registeredBase}
          mode={mode}
          onModeChange={changeMode}
          onRefresh={refresh}
          onJump={jump}
          onClearSelection={activeStart ? clearSelection : undefined}
          onClose={onClose}
          onBack={onBack}
          focusExpanded={focusExpanded}
          canToggleFocus={canToggleFocus}
          onToggleFocus={onToggleFocus}
          findButton={findButtonState}
          findDisabledReason={htmlPreviewFindReason}
          findOpen={findOpen}
          findTriggerRef={findFocus.triggerRef}
          onFindClick={(event) => openOrFocusFind(event.currentTarget)}
        />
        <CoverageNotice
          matches={(interest) =>
            interest.kind === 'file' &&
            (selector
              ? interest.scope === selector.scope &&
                interest.path === selector.path &&
                interest.project_key === selector.project_key &&
                interest.worktree_id === selector.worktree_id &&
                interest.task_id === selector.task_id
              : interest.token === (inspected?.token ?? token))
          }
          refresh={refresh}
        />
        <div className={findOpen ? 'sf-find-viewport sf-has-find' : 'sf-find-viewport'}>
          <div
            ref={body}
            className={
              showFrame
                ? 'sf-viewer-body sf-viewer-body-frame'
                : !refreshingPreview && inspected && showsSource(inspected.preview_kind, mode)
                  ? 'sf-viewer-body sf-viewer-body-code'
                  : 'sf-viewer-body'
            }
          >
            <FileViewerBody
              file={inspected}
              sourceDoc={buffer.state.currentDoc}
              sourceFormat={buffer.state.format}
              externalSyncVersion={buffer.state.externalSyncVersion}
              dirty={sourceCapable && buffer.dirty}
              saving={buffer.state.saving}
              reloading={reloading}
              saveError={buffer.state.saveError}
              conflict={buffer.state.conflict}
              externalNotice={buffer.state.externalNotice}
              markdownDraftText={markdownDraftText}
              onDocChange={buffer.applyDocChange}
              onSave={(overrideHash) => void handleSave(overrideHash)}
              onDiscard={handleDiscard}
              onReloadFromDisk={() => void handleReloadFromDisk()}
              onDismissExternalNotice={buffer.dismissExternalNotice}
              getCopyText={getCopyText}
              frameMounted={showFrame}
              stale={stale}
              blame={blame.blame}
              blamePaused={blame.paused}
              blameDiagnostic={blame.diagnostic}
              backgroundBlameFailure={blame.backgroundFailure}
              onRetryBlame={blame.retryBlame}
              generation={observed.generation}
              mediaRevision={dataUpdatedAt === firstRead ? undefined : dataUpdatedAt}
              inspectFrame={inspectFrame}
              registeredBase={registeredBase}
              onDownloadFailure={recoverDownload}
              error={error}
              backgroundFailure={backgroundFailure}
              isBrowserOpen={isBrowserOpen}
              retrying={retrying}
              onRetry={() => void handleRetry()}
              selectedRange={lineRange}
              copyNotice={copyNotice}
              highlightLocator={!locatorDismissed && !lineRange}
              onSelectRange={setSelectedRange}
              mode={mode}
              refreshingPreview={refreshingPreview}
              lineStart={targetStart}
              lineEnd={targetEnd}
              scrollNonce={scrollNonce}
              onNavigateFile={onNavigateFile}
              findExtensions={findExtensions}
              sourceHandleRef={sourceHandleRef}
            />
          </div>
          <FindBarBoundary open={findOpen} onClose={() => closeFind(true)}>
            <LazyFileFindBar
              fieldRef={findFocus.fieldRef}
              ownerId={findOwnerId}
              isForegroundOwner={isForegroundOwner}
              surfaceMode={findSurfaceMode}
              query={findQuery}
              sourceDoc={buffer.state.currentDoc}
              markdownText={markdownDraftText ?? inspected?.text}
              sourceHandleRef={sourceHandleRef}
              bodyRef={body}
              onCodeFindExtensions={setFindExtensions}
              onQueryChange={setFindQuery}
              onClose={() => closeFind(true)}
            />
          </FindBarBoundary>
        </div>
      </div>
    </ExternalEditorProvider>
  );
}
