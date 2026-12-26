import type { FileTarget } from '../../state/sourceFiles';
import type { CenterPreviewEntry } from '../../state/useFileBrowser';
import { FileViewer } from '../fileviewer/FileViewer';
import { ReferenceBar } from './ReferenceBar';

/** Lazy center surface owns the document query and renders actions only for the loaded file. */
export default function CenterFilePreview({
  entry,
  taskId,
  positions,
  registeredBase,
  onBack,
  onOpenNestedFile,
  onInsertReference,
  onLoadedPath,
}: {
  /** Current navigation descriptor. */
  entry: CenterPreviewEntry;
  /** Chat receiving the file grant. */
  taskId: string;
  /** Saved Markdown reading offsets. */
  positions: Map<string, number>;
  /** Registered chat directory used for relative references. */
  registeredBase?: string;
  onBack?: () => void;
  onOpenNestedFile: (target: FileTarget) => void;
  onInsertReference?: (reference: string) => void;
  onLoadedPath: (path?: string) => void;
}) {
  const source =
    entry.kind === 'browser'
      ? {
          browserRequest: {
            taskId,
            scope: entry.scope,
            path: entry.path,
            requestId: entry.requestId,
          },
        }
      : { token: entry.token, lineStart: entry.lineStart, lineEnd: entry.lineEnd };
  return (
    <FileViewer
      {...source}
      key={entry.requestId}
      presentation="center"
      positions={positions}
      registeredBase={registeredBase}
      scrollKey={entry.scrollKey}
      onLoadedPath={onLoadedPath}
      onBack={onBack}
      onNavigateFile={onOpenNestedFile}
      footer={(file, selectedRange, clearSelection) => (
        <ReferenceBar
          absPath={file?.path}
          lineRange={selectedRange}
          clearSelection={clearSelection}
          registeredBase={registeredBase}
          onInsertReference={onInsertReference}
        />
      )}
    />
  );
}
