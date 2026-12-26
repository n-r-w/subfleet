import { useState } from 'react';
import { useLocation, useNavigate, useParams } from 'react-router';
import { buildFileViewerRoute } from '../../api/client';
import { FileViewer } from './FileViewer';
import { parseFileViewerRoute } from './linkText';

export function FileViewerPage() {
  const [positions] = useState(() => new Map<string, number>());
  const navigate = useNavigate();
  const { token = '' } = useParams();
  const { pathname, hash } = useLocation();
  const target = parseFileViewerRoute(pathname + hash) ?? { token };
  return (
    <FileViewer
      presentation="standalone"
      key={pathname + hash}
      positions={positions}
      {...target}
      onNavigateFile={(next) =>
        navigate(buildFileViewerRoute(next.token, next.lineStart, next.lineEnd))
      }
    />
  );
}
