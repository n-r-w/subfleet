import { useQueryClient } from '@tanstack/react-query';
import { useState } from 'react';
import { useLocation, useNavigate, useParams } from 'react-router';
import { buildFileViewerRoute } from '../../api/client';
import type { WebFileResponse } from '../../api/types';
import { useDirtyGuard } from '../../state/DirtyGuardContext';
import { purgeFileGrantQueries } from '../../state/fileQueries';
import { isWorkspaceFileQuery, matchesRemovedWorkspace } from '../../state/useFileBrowser';
import { LiveWorkspaceProvider, useLiveWorkspace } from '../../state/useLiveWorkspace';
import { useWebStream } from '../../state/useWebStream';
import { FileViewer } from './FileViewer';
import { parseFileViewerRoute } from './linkText';

/** Hosts a granted file without relying on Workbench navigation state. */
export function FileViewerPage() {
  const [positions] = useState(() => new Map<string, number>());
  const { token = '' } = useParams();
  const { pathname, search, hash } = useLocation();
  const registeredBase = new URLSearchParams(search).get('base') || undefined;
  const target = parseFileViewerRoute(pathname + hash) ?? { token };
  return (
    <MonitoredFile
      key={pathname}
      target={target}
      positions={positions}
      registeredBase={registeredBase}
    />
  );
}

/** Subscribes only to monitoring for this standalone grant. */
function MonitoredFile({
  target,
  positions,
  registeredBase,
}: {
  /** Original grant and optional line locator. */
  target: NonNullable<ReturnType<typeof parseFileViewerRoute>>;
  /** Saved reading offsets. */
  positions: Map<string, number>;
  /** Optional checkout base for path copying. */
  registeredBase?: string;
}) {
  const navigate = useNavigate();
  const { confirmNavigation } = useDirtyGuard();
  const client = useQueryClient();
  const monitor = useLiveWorkspace();
  const [revoked, setRevoked] = useState<string>();
  useWebStream({
    monitor,
    monitorOnly: true,
    onGrantInvalid: setRevoked,
    onMonitorRemoved: (items) => {
      const key = ['webFile', target.token];
      const file = client.getQueryData<WebFileResponse>(key);
      if (
        file &&
        items.some((item) =>
          isWorkspaceFileQuery(key, (owner) => matchesRemovedWorkspace(owner, item), file.origin),
        )
      ) {
        setRevoked(file.token);
        purgeFileGrantQueries(client, file.token);
      }
    },
  });
  return (
    <LiveWorkspaceProvider.Provider value={monitor}>
      <FileViewer
        presentation="standalone"
        revokedToken={revoked}
        positions={positions}
        registeredBase={registeredBase}
        {...target}
        onNavigateFile={(next) => {
          const dest = buildFileViewerRoute(
            next.token,
            next.lineStart,
            next.lineEnd,
            registeredBase,
          );
          if (next.token === target.token) {
            void navigate(dest);
            return;
          }
          confirmNavigation(() => void navigate(dest));
        }}
      />
    </LiveWorkspaceProvider.Provider>
  );
}
