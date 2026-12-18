import { Drawer } from 'antd';
import { buildFileViewerRoute } from '../../api/client';
import type { SessionDetailCache } from '../../api/types';
import { FileViewer } from './FileViewer';
import type { FileRequest, FileTarget } from './linkText';

interface DrawerProps {
  request?: FileRequest | FileTarget;
  onNavigateFile: (target: FileTarget) => void;
  onBack?: () => void;
  isNarrow: boolean;
  onClose: () => void;
  refetch: () => Promise<{ data?: SessionDetailCache; isError: boolean }>;
}

export function FileViewerDrawer({
  request,
  isNarrow,
  onClose,
  refetch,
  onNavigateFile,
  onBack,
}: DrawerProps) {
  async function recoverGrant() {
    if (!request || !('sourceRef' in request)) return;
    const { entryIndex, toolArgIndex, rawTarget } = request.sourceRef;
    const { data, isError } = await refetch();
    if (isError) return;
    const entry = data?.entriesByIndex[entryIndex];
    const links =
      toolArgIndex === undefined ? entry?.file_links : entry?.tool_args?.[toolArgIndex]?.file_links;
    return links?.find((link) => link.raw_target === rawTarget)?.token;
  }

  return (
    <Drawer
      open={!!request}
      placement="right"
      size={isNarrow ? '100%' : 'min(760px, 65vw)'}
      closable={false}
      onClose={onClose}
      destroyOnHidden
      styles={{ body: { padding: 0, overflow: 'hidden' } }}
    >
      {request ? (
        <FileViewer
          key={buildFileViewerRoute(request.token, request.lineStart, request.lineEnd)}
          {...request}
          onClose={onClose}
          onNavigateFile={onNavigateFile}
          onBack={onBack}
          recoverGrant={'sourceRef' in request ? recoverGrant : undefined}
        />
      ) : null}
    </Drawer>
  );
}
