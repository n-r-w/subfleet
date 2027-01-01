import { useQueryClient } from '@tanstack/react-query';
import { useCallback, useEffect, useState } from 'react';
import { useLocation, useNavigate, useParams } from 'react-router';
import { buildFileViewerRoute } from '../../api/client';
import { formatLineHash } from '../../api/lineHash';
import { retireRemovedGrant } from '../../state/fileQueries';
import { useNavigationHistory } from '../../state/NavigationHistoryContext';
import { LiveWorkspaceProvider, useLiveWorkspace } from '../../state/useLiveWorkspace';
import { useWebStream } from '../../state/useWebStream';
import { hasVisibleOverlayPopup } from '../ui/overlayPopup';
import { FileViewer } from './FileViewer';
import { parseFileViewerRoute } from './linkText';

/** Hosts a granted file without relying on Workbench navigation state. */
export function FileViewerPage() {
  const { token = '' } = useParams();
  const { pathname, search, hash } = useLocation();
  const registeredBase = new URLSearchParams(search).get('base') || undefined;
  const target = parseFileViewerRoute(pathname + hash) ?? { token };
  return <MonitoredFile key={pathname} target={target} registeredBase={registeredBase} />;
}

/** Subscribes only to monitoring for this standalone grant. */
function MonitoredFile({
  target,
  registeredBase,
}: {
  /** Original grant and optional line locator. */
  target: NonNullable<ReturnType<typeof parseFileViewerRoute>>;
  /** Optional checkout base for path copying. */
  registeredBase?: string;
}) {
  const navigate = useNavigate();
  const history = useNavigationHistory();
  const { pathname, search } = useLocation();
  const anchors = history.getLiveStandaloneFileAnchors();
  const onBack = useCallback(() => {
    if (history.getLiveStandaloneFileAnchors().canBack) void navigate(-1);
  }, [history, navigate]);
  useEffect(() => {
    if (!anchors.canBack) return;
    function handleEscape(event: KeyboardEvent) {
      if (
        event.key !== 'Escape' ||
        event.defaultPrevented ||
        event.isComposing ||
        hasVisibleOverlayPopup()
      )
        return;
      if (
        event.target instanceof HTMLElement &&
        (event.target.isContentEditable ||
          event.target.closest(
            'input,textarea,select,[contenteditable="true"],[contenteditable=""]',
          ))
      )
        return;
      event.preventDefault();
      onBack();
    }
    window.addEventListener('keydown', handleEscape);
    return () => window.removeEventListener('keydown', handleEscape);
  }, [anchors.canBack, onBack]);
  const client = useQueryClient();
  const monitor = useLiveWorkspace();
  const [revoked, setRevoked] = useState<string>();
  useWebStream({
    monitor,
    monitorOnly: true,
    onGrantInvalid: setRevoked,
    onMonitorRemoved: (items) => retireRemovedGrant(client, target.token, items, setRevoked),
  });
  return (
    <LiveWorkspaceProvider.Provider value={monitor}>
      <FileViewer
        presentation="standalone"
        revokedToken={revoked}
        onBack={anchors.canBack ? onBack : undefined}
        onClose={
          anchors.closePopOffset === null
            ? undefined
            : () => {
                const offset = history.getLiveStandaloneFileAnchors().closePopOffset;
                if (offset !== null) void navigate(-offset);
              }
        }
        onJump={(destination, snapshot) => {
          const same = destination.same_file || destination.token === target.token;
          const dest = same
            ? pathname + search
            : buildFileViewerRoute(destination.token, undefined, undefined, registeredBase);
          const state = history.stageSymbolJump(destination, snapshot);
          void navigate(dest, { state });
        }}
        registeredBase={registeredBase}
        {...target}
        onNavigateFile={(next) => {
          const same = next.sameDocument || next.token === target.token;
          const dest = same
            ? pathname + search + formatLineHash(next)
            : buildFileViewerRoute(next.token, next.lineStart, next.lineEnd, registeredBase);
          const state = history.buildPushState(
            next.lineStart
              ? { kind: 'lines', lineStart: next.lineStart, lineEnd: next.lineEnd }
              : undefined,
          );
          void navigate(dest, { state });
        }}
      />
    </LiveWorkspaceProvider.Provider>
  );
}
