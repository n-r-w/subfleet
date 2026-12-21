import { ArrowLeftOutlined } from '@ant-design/icons';
import { Link } from 'react-router';
import type { WebFileResponse } from '../../api/types';
import { taskPath } from '../../state/useReview';

// Standalone viewers always return to the workbench, scoped to the source when known.
const RETURN_LABEL = 'Return to workbench';

// FileViewerReturn keeps the same escape action before and after the viewer loads.
export function FileViewerReturn({ origin }: { origin?: WebFileResponse['origin'] }) {
  const path = !origin
    ? '/'
    : origin.kind === 'task'
      ? taskPath(origin.id)
      : `/sessions/${encodeURIComponent(origin.id)}`;
  return (
    <Link className="sf-viewer-return sf-file-link" to={path} title={RETURN_LABEL}>
      <ArrowLeftOutlined aria-hidden="true" /> <span>{RETURN_LABEL}</span>
    </Link>
  );
}
