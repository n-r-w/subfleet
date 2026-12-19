import { useQuery } from '@tanstack/react-query';
import { useLayoutEffect, useRef, useState } from 'react';
import { useLocation } from 'react-router';
import { buildFileContentUrl, fetchWebFile, WebFileApiError } from '../../api/client';
import type { WebFileResponse } from '../../api/types';
import { FileViewerBody } from './FileViewerBody';
import { FileViewerHeader, type MarkdownMode, startNativeDownload } from './FileViewerHeader';
import type { FileTarget } from './linkText';

interface ViewerProps extends FileTarget {
  positions: Map<string, number>;
  onClose?: () => void;
  onBack?: () => void;
  onNavigateFile: (target: FileTarget) => void;
  recoverGrant?: (signal: AbortSignal) => Promise<string | undefined>;
}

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
  const [mode, setMode] = useState<MarkdownMode>(lineStart ? 'raw' : 'preview');
  const [scrollNonce, setScrollNonce] = useState(0);
  // A transient failure of the replacement grant must not restart the entire recovery.
  const triedRecovery = useRef(false);
  const { data, error, refetch } = useQuery({
    queryKey: ['webFile', token],
    gcTime: 0,
    networkMode: 'always',
    retry: (count, error) =>
      count < 1 &&
      !triedRecovery.current &&
      !(error instanceof WebFileApiError && [400, 403, 404, 422].includes(error.status)),
    queryFn: async ({ signal, client, queryKey }) => {
      try {
        // After Drawer recovery the displayed file may use a replacement grant.
        const current = client.getQueryData<WebFileResponse>(queryKey);
        return await fetchWebFile(current?.token ?? token, signal);
      } catch (error) {
        if (
          !recoverGrant ||
          triedRecovery.current ||
          !(error instanceof WebFileApiError) ||
          error.code !== 'grant_invalid'
        )
          throw error;
        // Keep the query pending across the refresh: never publish the first invalid grant.
        triedRecovery.current = true;
        const refreshed = await recoverGrant(signal);
        if (!refreshed || signal.aborted) throw error;
        return fetchWebFile(refreshed, signal);
      }
    },
  });
  const { key } = useLocation();
  const body = useRef<HTMLDivElement>(null);
  const preview = !error && data?.preview_kind === 'markdown' && mode === 'preview';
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
  async function recoverDownload() {
    if (!viewer.current || pendingDownload.current) return;
    pendingDownload.current = true;
    try {
      // A failed refetch can retain stale data. Only resume a successful inspection.
      const result = await refetch();
      if (viewer.current && result.isSuccess)
        startNativeDownload(buildFileContentUrl(result.data.token, true));
    } finally {
      pendingDownload.current = false;
    }
  }

  const jump = () => {
    setMode('raw');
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
        mode={mode}
        onModeChange={setMode}
        onJump={jump}
        onClose={onClose}
        onBack={onBack}
      />
      <div ref={body} className="sf-viewer-body">
        <FileViewerBody
          file={data}
          onDownloadFailure={recoverDownload}
          error={error}
          standalone={!onClose}
          mode={mode}
          lineStart={lineStart}
          lineEnd={lineEnd}
          scrollNonce={scrollNonce}
          onNavigateFile={onNavigateFile}
        />
      </div>
    </div>
  );
}
