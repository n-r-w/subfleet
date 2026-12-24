import { useQuery, useQueryClient } from '@tanstack/react-query';
import { useLayoutEffect, useRef, useState } from 'react';
import { useLocation } from 'react-router';
import { buildFileContentUrl, fetchWebFile, WebFileApiError } from '../../api/client';
import type { WebFileResponse } from '../../api/types';
import type { FileTarget } from '../../state/sourceFiles';
import { FileViewerBody } from './FileViewerBody';
import { FileViewerHeader, type PreviewMode, startNativeDownload } from './FileViewerHeader';

interface ViewerProps extends FileTarget {
  positions: Map<string, number>;
  onClose?: () => void;
  onBack?: () => void;
  onNavigateFile: (target: FileTarget) => void;
  recoverGrant?: (signal: AbortSignal) => Promise<string | undefined>;
}

// Coordinates inspection, source navigation, and download recovery for one file reference.
export function FileViewer({
  token,
  positions,
  lineStart,
  lineEnd,
  onClose,
  onBack,
  onNavigateFile,
  recoverGrant,
}: ViewerProps) {
  const [mode, setMode] = useState<PreviewMode>(lineStart ? 'raw' : 'preview');
  const [refreshingPreview, setRefreshingPreview] = useState(false);
  const [scrollNonce, setScrollNonce] = useState(0);
  const queryClient = useQueryClient();
  const queryKey = ['webFile', token] as const;
  // A transient failure of the replacement grant must not restart the entire recovery.
  const triedRecovery = useRef(false);
  const { data, error, refetch } = useQuery({
    queryKey,
    gcTime: 0,
    networkMode: 'always',
    retry: (count, error) =>
      count < 1 &&
      !triedRecovery.current &&
      !(error instanceof WebFileApiError && [400, 403, 404, 422].includes(error.status)),
    queryFn: async ({ signal, client, queryKey }) => {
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
  const { key } = useLocation();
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
        lineStart={lineStart}
        lineEnd={lineEnd}
        standalone={!onClose}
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
          standalone={!onClose}
          mode={mode}
          refreshingPreview={refreshingPreview}
          lineStart={lineStart}
          lineEnd={lineEnd}
          scrollNonce={scrollNonce}
          onNavigateFile={onNavigateFile}
        />
      </div>
    </div>
  );
}
