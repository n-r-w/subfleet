import { Button, Spin } from 'antd';
import { useEffect, useMemo, useRef, useState } from 'react';
import { buildFileContentUrl, WebFileApiError } from '../../api/client';
import type { WebFileErrorCode, WebFileResponse } from '../../api/types';
import { Markdown } from '../../markdown/Markdown';
import type { FileTarget } from '../../state/sourceFiles';
import { useAvailableFiles } from '../../state/useAvailableFiles';
import { CodeViewer, type LineRange } from './CodeViewer';
import { Download, formatSize, type PreviewMode } from './FileViewerHeader';
import { HtmlPreviewFrame } from './HtmlPreview';
import { isPlainClick, parseFileViewerRoute } from './linkText';

// Shared viewer failure and recovery labels.
const openFailureTitle = 'Unable to open file';
const retryLabel = 'Retry';

// Titles for the inspection and browser-open failure categories.
const errorTitles: Record<WebFileErrorCode | 'unreachable', string> = {
  grant_invalid: 'Expired or invalid file link',
  file_not_found: 'File not found on the host',
  permission_denied: 'Permission denied on the host',
  non_regular_file: 'Not a regular file',
  internal_error: openFailureTitle,
  unknown_task: 'Chat not found',
  unknown_project: 'Project not found',
  unknown_worktree: 'Worktree not found',
  no_working_directory: 'No working directory',
  missing_directory: 'Working directory not found',
  stale_checkout: 'Checkout changed',
  unreachable: 'Daemon unreachable',
};

// Avoid flashing a spinner on quick browser opens and HTML preview refreshes.
const previewSpinnerDelay = 150;

// Inspection state and navigation inputs for the viewer body.
interface BodyProps {
  // Previously or currently inspected file.
  file?: WebFileResponse;
  // Current inspection failure, which takes precedence over stale data.
  error: Error | null;
  /** Whether the document was opened directly from the Files browser rather than a transcript grant. */
  isBrowserOpen?: boolean;
  /** Interactive selection, separate from a file locator. */
  selectedRange?: LineRange;
  /** Shared key for replacing the viewer's copy feedback. */
  copyNotice?: string;
  /** Whether the incoming locator highlights rows before the user selects or clears lines. */
  highlightLocator?: boolean;
  onSelectRange?: (range?: LineRange) => void;
  onRetry: () => void;
  // Active presentation mode.
  mode: PreviewMode;
  // Whether switching to HTML Preview is waiting for fresh inspection.
  refreshingPreview: boolean;
  // First line of the optional source locator.
  lineStart?: number;
  // Inclusive last line of the optional source range.
  lineEnd?: number;
  // Changes when the user explicitly jumps to the referenced lines.
  scrollNonce: number;
  onDownloadFailure: () => void;
  /** Display hint carried by native links to other granted documents. */
  registeredBase?: string;
  onNavigateFile: (target: FileTarget) => void;
}

// Renders the file's Markdown with navigation limited to its currently available grants.
function MarkdownPreview({
  file,
  onNavigateFile,
  registeredBase,
}: { /** Document whose granted links can be followed. */ file: WebFileResponse } & Pick<
  BodyProps,
  'onNavigateFile' | 'registeredBase'
>) {
  const available = useAvailableFiles(file.file_links);
  const ref = useRef<HTMLDivElement>(null);
  const links = useMemo(
    () => file.file_links?.filter((link) => available.has(link.token)),
    [file.file_links, available],
  );
  useEffect(() => {
    const root = ref.current;
    if (!root) return;
    function handleClick(event: MouseEvent) {
      if (!isPlainClick(event) || !(event.target instanceof Element)) return;
      const anchor = event.target.closest<HTMLAnchorElement>('a[href^="/files/"]');
      // The display query is not part of the grant or line locator.
      const target = anchor && parseFileViewerRoute(anchor.pathname + anchor.hash);
      if (!target) return;
      event.preventDefault();
      const link = file.file_links?.find(
        (l) =>
          l.token === target.token &&
          l.line_start === target.lineStart &&
          l.line_end === target.lineEnd,
      );
      if (link) onNavigateFile({ ...target, rawTarget: link.raw_target });
    }
    root.addEventListener('click', handleClick);
    return () => root.removeEventListener('click', handleClick);
  }, [onNavigateFile, file.file_links]);
  return (
    <Markdown
      text={file.text ?? ''}
      className="sf-file-markdown"
      fileLinks={links}
      registeredBase={registeredBase}
      allowAppRoutes={false}
      rootRef={ref}
    />
  );
}

/** Recovery copy follows the surface that owns the open action. */
const imageUnavailable = {
  link: 'Image preview unavailable. Reopen the link or download the file.',
  browser: 'Image preview unavailable. Open the file again from Files or download it.',
};

/** Displays the inline image and a recoverable fallback if its content request fails. */
function ImagePreview({ file, isBrowserOpen }: { file: WebFileResponse; isBrowserOpen?: boolean }) {
  const [failed, setFailed] = useState(false);
  return (
    <div className="sf-image-canvas">
      {failed ? (
        <div role="alert">{isBrowserOpen ? imageUnavailable.browser : imageUnavailable.link}</div>
      ) : (
        <img
          src={buildFileContentUrl(file.token, false)}
          alt={file.name}
          onError={() => setFailed(true)}
        />
      )}
    </div>
  );
}

/** Reports whether the given file and mode use the source table. */
export function showsSource(kind: WebFileResponse['preview_kind'], mode: PreviewMode) {
  return kind === 'text' || (mode === 'raw' && (kind === 'markdown' || kind === 'html'));
}

// Displays the applicable preview, raw source, or inspection fallback.
export function FileViewerBody({
  file,
  error,
  isBrowserOpen,
  selectedRange,
  copyNotice,
  highlightLocator,
  onSelectRange,
  onRetry,
  mode,
  refreshingPreview,
  lineStart,
  lineEnd,
  scrollNonce,
  onDownloadFailure,
  onNavigateFile,
  registeredBase,
}: BodyProps) {
  if (error) {
    const code =
      error instanceof WebFileApiError
        ? error.status === 0
          ? 'unreachable'
          : (error.code ?? 'internal_error')
        : 'internal_error';
    return (
      <section className="sf-file-card" role="alert" data-code={code}>
        <h3>{isBrowserOpen && code === 'grant_invalid' ? openFailureTitle : errorTitles[code]}</h3>
        <p>{error.message}</p>
        {isBrowserOpen ? (
          <Button size="small" onClick={onRetry}>
            {retryLabel}
          </Button>
        ) : code === 'grant_invalid' ? (
          <p>Return to the original conversation and reopen the file link.</p>
        ) : null}
      </section>
    );
  }
  if (!file)
    return (
      <div className="sf-empty-pad">
        <Spin delay={isBrowserOpen ? previewSpinnerDelay : 0} />
      </div>
    );
  const kind = file.preview_kind;
  if (kind === 'markdown' && mode === 'preview') {
    return (
      <MarkdownPreview
        file={file}
        onNavigateFile={onNavigateFile}
        registeredBase={registeredBase}
      />
    );
  }
  if (kind === 'html' && mode === 'preview') {
    // Do not fetch a frame using the old grant while inspection is pending.
    return refreshingPreview ? (
      <div className="sf-empty-pad">
        <Spin delay={previewSpinnerDelay} />
      </div>
    ) : (
      <HtmlPreviewFrame token={file.token} name={file.name} />
    );
  }
  if (showsSource(kind, mode)) {
    return (
      <CodeViewer
        text={file.text ?? ''}
        language={kind === 'markdown' ? 'markdown' : file.language}
        lineStart={lineStart}
        lineEnd={lineEnd}
        scrollNonce={scrollNonce}
        highlightLocator={highlightLocator}
        selectedRange={selectedRange}
        reference={{ absPath: file.path, baseDir: registeredBase }}
        copyNotice={copyNotice}
        onSelectRange={file.text ? onSelectRange : undefined}
      />
    );
  }
  if (kind === 'image')
    return <ImagePreview key={file.token} file={file} isBrowserOpen={isBrowserOpen} />;
  return (
    <section className="sf-file-card">
      <h3>{file.name}</h3>
      <p>{file.path}</p>
      <p>{formatSize(file.size)}</p>
      {kind === 'oversized' ? (
        <p>
          {file.preview_limit_bytes && `Preview limit: ${formatSize(file.preview_limit_bytes)}.`}{' '}
          Download to read the full file.
        </p>
      ) : null}
      {kind === 'binary' ? (
        <>
          <p>{file.media_type}</p>
          <p>No preview is available for this format.</p>
        </>
      ) : null}
      {kind === 'pdf' ? (
        <Button
          href={buildFileContentUrl(file.token, false)}
          target="_blank"
          rel="noopener noreferrer"
        >
          Open PDF in new tab
        </Button>
      ) : null}
      <Download token={file.token} onFailure={onDownloadFailure} />
    </section>
  );
}
