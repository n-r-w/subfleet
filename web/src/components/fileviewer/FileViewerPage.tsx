import { useLocation, useNavigate, useParams } from 'react-router';
import { buildFileViewerRoute } from '../../api/client';
import { FileViewer } from './FileViewer';
import { parseFileViewerRoute } from './linkText';

export function FileViewerPage() {
  const navigate = useNavigate();
  const { token = '' } = useParams();
  const { pathname, hash } = useLocation();
  const target = parseFileViewerRoute(pathname + hash) ?? { token };
  return (
    <FileViewer
      key={pathname + hash}
      {...target}
      onNavigateFile={(next) =>
        navigate(buildFileViewerRoute(next.token, next.lineStart, next.lineEnd))
      }
    />
  );
}
