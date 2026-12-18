import { useQuery } from '@tanstack/react-query';
import { useRef, useState } from 'react';
import { fetchWebFile, WebFileApiError } from '../../api/client';
import type { WebFileResponse } from '../../api/types';
import { FileViewerBody } from './FileViewerBody';
import { FileViewerHeader, type MarkdownMode } from './FileViewerHeader';
import type { FileTarget } from './linkText';

interface ViewerProps extends FileTarget {
  onClose?: () => void;
  recoverGrant?: () => Promise<string | undefined>;
}

export function FileViewer({ token, lineStart, lineEnd, onClose, recoverGrant }: ViewerProps) {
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
        const refreshed = await recoverGrant();
        if (!refreshed || signal.aborted) throw error;
        return fetchWebFile(refreshed, signal);
      }
    },
  });
  const jump = () => {
    setMode('raw');
    setScrollNonce((value) => value + 1);
  };
  return (
    <div className="sf-viewer">
      <FileViewerHeader
        file={error ? undefined : data}
        onDownloadFailure={refetch}
        error={error instanceof WebFileApiError ? error : undefined}
        lineStart={lineStart}
        lineEnd={lineEnd}
        mode={mode}
        onModeChange={setMode}
        onJump={jump}
        onClose={onClose}
      />
      <div className="sf-viewer-body">
        <FileViewerBody
          file={data}
          onDownloadFailure={refetch}
          error={error}
          standalone={!onClose}
          mode={mode}
          lineStart={lineStart}
          lineEnd={lineEnd}
          scrollNonce={scrollNonce}
        />
      </div>
    </div>
  );
}
