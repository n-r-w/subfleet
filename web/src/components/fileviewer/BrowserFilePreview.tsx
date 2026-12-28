import { lazy, Suspense } from 'react';
import { type WorkspaceTarget, workspaceTargetKey } from '../../api/types';
import type { FileTarget } from '../../state/sourceFiles';
import type { BrowserPreviewEntry } from '../../state/useFileBrowser';
import { ChunkErrorBoundary, ChunkLoading } from '../ui/ChunkErrorBoundary';
import { ViewHeader } from '../ui/ViewHeader';

/** Loads inspection and rendering only for an open file. */
export const LazyFileViewer = lazy(() =>
  import('./FileViewer').then(({ FileViewer }) => ({ default: FileViewer })),
);

/** Navigation supplied by the Files browser to either preview surface. */
export interface BrowserPreviewProps {
  /** Owner of browser-opened grants. */
  target: WorkspaceTarget;
  /** Root file followed by any nested Markdown link destinations. */
  stack: BrowserPreviewEntry[];
  /** Saved Markdown scroll positions for the stack. */
  positions: Map<string, number>;
  /** Owner of preview chrome and placement. */
  mode: 'inline' | 'drawer';
  /** Directory for relative-path copy controls. */
  registeredBase?: string;
  /** Reports the absolute file path for row highlighting. */
  onLoadedPath?: (path?: string) => void;
  /** Returns to the preceding file. */
  onBack: () => void;
  /** Closes the whole preview stack. */
  onClose: () => void;
  /** Pushes a nested Markdown destination. */
  onOpenNested: (target: FileTarget) => void;
}

/** Renders the active Files preview with consistent navigation while loading or recovering. */
export function BrowserFilePreview(props: BrowserPreviewProps) {
  const entry = props.stack.at(-1);
  if (!entry) return null;
  const onBack = props.stack.length > 1 ? props.onBack : undefined;
  const navigation = (
    <ViewHeader
      className="sf-viewer-header"
      heading={<strong>{entry.name}</strong>}
      onBack={onBack}
      onClose={props.onClose}
    />
  );
  const source =
    entry.kind === 'browser'
      ? {
          browserRequest: {
            target: props.target,
            scope: entry.scope,
            path: entry.path,
            requestId: entry.requestId,
          },
        }
      : { token: entry.token, lineStart: entry.lineStart, lineEnd: entry.lineEnd };
  return (
    <ChunkErrorBoundary
      key={`${workspaceTargetKey(props.target)}:${entry.requestId}`}
      navigation={navigation}
    >
      <Suspense fallback={<ChunkLoading navigation={navigation} />}>
        <LazyFileViewer
          {...source}
          presentation={props.mode}
          positions={props.positions}
          scrollKey={entry.scrollKey}
          registeredBase={props.registeredBase}
          onLoadedPath={props.onLoadedPath}
          onBack={onBack}
          onClose={props.onClose}
          onNavigateFile={props.onOpenNested}
        />
      </Suspense>
    </ChunkErrorBoundary>
  );
}
