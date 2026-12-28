import { useState } from 'react';
import { useLocation, useNavigate, useParams } from 'react-router';
import { buildFileViewerRoute } from '../../api/client';
import { FileViewer } from './FileViewer';
import { parseFileViewerRoute } from './linkText';

/** Hosts a granted file without relying on Workbench navigation state. */
export function FileViewerPage() {
  const [positions] = useState(() => new Map<string, number>());
  const navigate = useNavigate();
  const { token = '' } = useParams();
  const { pathname, search, hash } = useLocation();
  const registeredBase = new URLSearchParams(search).get('base') || undefined;
  const target = parseFileViewerRoute(pathname + hash) ?? { token };
  return (
    <FileViewer
      presentation="standalone"
      key={pathname + hash}
      positions={positions}
      registeredBase={registeredBase}
      {...target}
      onNavigateFile={(next) =>
        navigate(buildFileViewerRoute(next.token, next.lineStart, next.lineEnd, registeredBase))
      }
    />
  );
}
