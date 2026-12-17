import { useLocation, useParams } from 'react-router';
import { FileViewer } from './FileViewer';
import { parseFileViewerRoute } from './linkText';

export function FileViewerPage() {
  const { token = '' } = useParams();
  const { pathname, hash } = useLocation();
  const target = parseFileViewerRoute(pathname + hash) ?? { token };
  return <FileViewer key={pathname + hash} {...target} />;
}
