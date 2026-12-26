import { useQuery, useQueryClient } from '@tanstack/react-query';
import { type ReactNode, useLayoutEffect, useRef, useState } from 'react';
import { useLocation } from 'react-router';
import { buildFileContentUrl, fetchWebFile, openWebFile, WebFileApiError } from '../../api/client';
import type { WebFileResponse } from '../../api/types';
import type { FileTarget } from '../../state/sourceFiles';
import type { LineRange } from './CodeViewer';
import { FileViewerBody, showsSource } from './FileViewerBody';
import {
  FileViewerHeader,
  type PreviewMode,
  startNativeDownload,
  type ViewerPresentation,
} from './FileViewerHeader';
import { countSourceLines } from './highlight';

/** Identifies a browser open whose POST response is already a complete inspection. */
interface BrowserRequest {
  /** Chat to which the server grants this file. */
  taskId: string;
  /** Path resolution rules. */
  scope: 'project' | 'host';
  /** Navigation path as supplied by the browser. */
  path: string;
  /** Distinct identity for each explicit open. */
  requestId: number;
}

/** An inspection comes from a browser open, a nested token, or an existing token caller. */
type ViewerSource =
  | {
      browserRequest: BrowserRequest;
      target?: never;
      token?: never;
      lineStart?: never;
      lineEnd?: never;
    }
  | {
      target: FileTarget;
      browserRequest?: never;
      token?: never;
      lineStart?: never;
      lineEnd?: never;
    }
  | (FileTarget & { browserRequest?: never; target?: never });

/** Navigation and optional center controls shared by all viewer surfaces. */
type ViewerProps = ViewerSource & {
  /** Saved Markdown reading offsets. */
  positions: Map<string, number>;
  /** Surface owning navigation and reference actions. */
  presentation?: ViewerPresentation;
  /** Independent position identity for this preview stack entry. */
  scrollKey?: string;
  /** Chat directory for shortening the displayed path. */
  registeredBase?: string;
  /** Reports the loaded absolute path for browser row highlighting. */
  onLoadedPath?: (path?: string) => void;
  /** Contextual actions to display below the current inspection. */
  footer?: (
    file: WebFileResponse | undefined,
    selectedRange: LineRange | undefined,
    clearSelection: () => void,
  ) => ReactNode;
  onClose?: () => void;
  onBack?: () => void;
  onNavigateFile: (target: FileTarget) => void;
  recoverGrant?: (signal: AbortSignal) => Promise<string | undefined>;
};

/** Selection and the inspection against which it was made. */
interface SourceSelection {
  /** The current successful inspection, if any. */
  file?: WebFileResponse;
  /** Range chosen for the current document. */
  range?: LineRange;
}

/** Converts an incoming locator to an initial range only for real source lines. */
function initialSourceRange(
  file: WebFileResponse,
  mode: PreviewMode,
  start?: number,
  end?: number,
): LineRange | undefined {
  if (!start || start < 1 || !showsSource(file.preview_kind, mode)) return undefined;
  const count = countSourceLines(file.text ?? '');
  if (start > count) return undefined;
  return { start, end: Math.min(end ?? start, count) };
}

// Coordinates inspection, source navigation, and download recovery for one file reference.
export function FileViewer({
  token: legacyToken,
  positions,
  lineStart: legacyLineStart,
  lineEnd: legacyLineEnd,
  presentation,
  browserRequest,
  target,
  scrollKey,
  registeredBase,
  onLoadedPath,
  footer,
  onClose,
  onBack,
  onNavigateFile,
  recoverGrant,
}: ViewerProps) {
  const token = target?.token ?? legacyToken ?? '';
  const lineStart = target?.lineStart ?? legacyLineStart;
  const lineEnd = target?.lineEnd ?? legacyLineEnd;
  const surface = presentation ?? (onClose ? 'drawer' : 'standalone');
  const [selection, setSelection] = useState<SourceSelection>();
  const [mode, setMode] = useState<PreviewMode>(lineStart ? 'raw' : 'preview');
  const [refreshingPreview, setRefreshingPreview] = useState(false);
  const [scrollNonce, setScrollNonce] = useState(0);
  const queryClient = useQueryClient();
  const queryKey = browserRequest
    ? (['centerFile', browserRequest.taskId, browserRequest.requestId] as const)
    : (['webFile', token] as const);
  // A transient failure of the replacement grant must not restart the entire recovery.
  const triedRecovery = useRef(false);
  const { data, error, refetch } = useQuery({
    queryKey,
    gcTime: 0,
    refetchOnWindowFocus: surface === 'center' ? false : undefined,
    networkMode: 'always',
    retry: (count, error) =>
      count < 1 &&
      !triedRecovery.current &&
      !(error instanceof WebFileApiError && [400, 403, 404, 422].includes(error.status)),
    queryFn: async ({ signal, client, queryKey }) => {
      // Reinspect browser opens through the same POST, including after a failed download probe.
      if (browserRequest)
        return openWebFile(
          {
            task_id: browserRequest.taskId,
            scope: browserRequest.scope,
            path: browserRequest.path,
          },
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
          const refreshed = await recoverGrant(signal);
          if (!refreshed || signal.aborted) throw error;
          inspected = await fetchWebFile(refreshed, signal);
        }
        signal.throwIfAborted();
        resetRecovery();
        return inspected;
      } finally {
        signal.removeEventListener('abort', resetRecovery);
      }
    },
  });
  const location = useLocation();
  const key = scrollKey ?? location.key;
  const inspected = error ? undefined : data;
  let selectedRange = selection?.range;
  if (surface === 'center' && (inspected !== selection?.file || (error && !selection))) {
    // Reconcile before rendering actions: token renewal alone does not change the document.
    const previous = selection?.file;
    if (!selection && inspected) {
      selectedRange = initialSourceRange(inspected, mode, lineStart, lineEnd);
    } else if (
      !inspected ||
      previous?.path !== inspected.path ||
      previous.preview_kind !== inspected.preview_kind ||
      previous.text !== inspected.text
    ) {
      selectedRange = undefined;
    }
    setSelection({ file: inspected, range: selectedRange });
  }
  const setSelectedRange = (range?: LineRange) => setSelection({ file: inspected, range });
  const selectedEnd = selectedRange?.end !== selectedRange?.start ? selectedRange?.end : undefined;
  const loaded = refreshingPreview ? undefined : inspected;
  const loadedPath = loaded?.path;
  useLayoutEffect(() => {
    onLoadedPath?.(loadedPath);
  }, [loadedPath, onLoadedPath]);
  const body = useRef<HTMLDivElement>(null);
  const preview = !error && data?.preview_kind === 'markdown' && mode === 'preview';
  const showFrame =
    !error && !refreshingPreview && data?.preview_kind === 'html' && mode === 'preview';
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
    setSelectedRange(undefined);
    setMode(next);
    if (data?.preview_kind !== 'html') return;

    // Mount a fresh iframe only after inspection reconciles the file and its grant.
    const refreshId = ++previewRefresh.current;
    setRefreshingPreview(true);
    try {
      await refetch({ cancelRefetch: false });
    } finally {
      if (previewRefresh.current === refreshId) setRefreshingPreview(false);
    }
  }

  const jump = () => {
    showRaw();
    setScrollNonce((value) => value + 1);
  };
  return (
    <div ref={viewer} className="sf-viewer">
      <FileViewerHeader
        file={error ? undefined : data}
        onDownloadFailure={recoverDownload}
        error={error instanceof WebFileApiError ? error : undefined}
        lineStart={surface === 'center' ? selectedRange?.start : lineStart}
        lineEnd={surface === 'center' ? selectedEnd : lineEnd}
        presentation={surface}
        registeredBase={registeredBase}
        mode={mode}
        onModeChange={changeMode}
        onJump={jump}
        onClose={onClose}
        onBack={onBack}
      />
      <div
        ref={body}
        className={showFrame ? 'sf-viewer-body sf-viewer-body-frame' : 'sf-viewer-body'}
      >
        <FileViewerBody
          file={data}
          onDownloadFailure={recoverDownload}
          error={error}
          presentation={surface}
          onRetry={() => void refetch()}
          selectedRange={selectedRange}
          onSelectRange={surface === 'center' ? setSelectedRange : undefined}
          mode={mode}
          refreshingPreview={refreshingPreview}
          lineStart={lineStart}
          lineEnd={lineEnd}
          scrollNonce={scrollNonce}
          onNavigateFile={onNavigateFile}
        />
      </div>
      {footer?.(loaded, loaded ? selectedRange : undefined, () => setSelectedRange(undefined))}
    </div>
  );
}
