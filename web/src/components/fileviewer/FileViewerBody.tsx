import { Button, Spin } from 'antd';
import { useEffect, useMemo, useRef, useState } from 'react';
import { buildFileContentUrl, WebFileApiError } from '../../api/client';
import type { WebFileBlameResponse, WebFileErrorCode, WebFileResponse } from '../../api/types';
import { Markdown } from '../../markdown/Markdown';
import type { FileTarget } from '../../state/sourceFiles';
import { useAvailableFiles } from '../../state/useAvailableFiles';
import { BlameErrorBar } from './BlamePopover';
import { CodeViewer, type LineRange } from './CodeViewer';
import { Download, formatSize } from './FileViewerHeader';
import { HtmlPreviewFrame } from './HtmlPreview';
import { isPlainClick, parseFileViewerRoute } from './linkText';
import { type PreviewMode, showsSource } from './sourceMode';

// Shared viewer failure and recovery labels.
const openFailureTitle = 'Unable to open file';
const retryLabel = 'Retry';
/** Labels retained file content separately from a cold open failure. */
const staleLabel = 'File is out of date';
/** Explicit stale inspection recovery. */
const refreshLabel = 'Refresh';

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
  /** Whether the last successful file is no longer available. */
  stale?: boolean;
  /** An interactive document survives source changes even when the new source is no longer HTML. */
  frameMounted: boolean;
  /** Attribution for the exact displayed source snapshot. */
  blame?: WebFileBlameResponse;
  /** Complete diagnostic for an attribution-only failure. */
  blameDiagnostic?: string;
  /** Retries the attribution without re-opening source. */
  onRetryBlame: () => void;
  /** Last dirty generation for preview reload pairing. */
  generation: number;
  /** Successful inspection revision for uncached media loads. */
  mediaRevision?: number;
  /** Reads the current source for HTML pairing. */
  inspectFrame: () => Promise<WebFileResponse | undefined>;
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
function ImagePreview({
  file,
  isBrowserOpen,
  mediaRevision,
}: Pick<BodyProps, 'isBrowserOpen' | 'mediaRevision'> & { file: WebFileResponse }) {
  const [failed, setFailed] = useState(false);
  return (
    <div className="sf-image-canvas">
      {failed ? (
        <div role="alert">{isBrowserOpen ? imageUnavailable.browser : imageUnavailable.link}</div>
      ) : (
        <img
          src={`${buildFileContentUrl(file.token, false)}${mediaRevision === undefined ? '' : `?v=${mediaRevision}`}`}
          alt={file.name}
          onError={() => setFailed(true)}
        />
      )}
    </div>
  );
}

// Displays the applicable preview, raw source, or inspection fallback.
export function FileViewerBody(props: BodyProps) {
  const { file, error, stale, isBrowserOpen, onRetry } = props;
  if (!error || (stale && file))
    return (
      <>
        {stale && (
          <div
            className="sf-html-preview-actions"
            role="alert"
            data-code={error instanceof WebFileApiError ? error.code : undefined}
          >
            <span>
              {staleLabel}: {error?.message}
            </span>
            {!props.frameMounted ? (
              <Button size="small" onClick={onRetry}>
                {refreshLabel}
              </Button>
            ) : null}
          </div>
        )}
        <FileContent {...props} />
      </>
    );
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

/** Renders the last authorized file snapshot. */
function FileContent({
  file,
  blame,
  blameDiagnostic,
  onRetryBlame,
  generation,
  mediaRevision,
  inspectFrame,
  frameMounted,
  stale,
  isBrowserOpen,
  selectedRange,
  copyNotice,
  highlightLocator,
  onSelectRange,
  mode,
  refreshingPreview,
  lineStart,
  lineEnd,
  scrollNonce,
  onDownloadFailure,
  onNavigateFile,
  registeredBase,
}: BodyProps) {
  if (!file)
    return (
      <div className="sf-empty-pad">
        <Spin delay={isBrowserOpen ? previewSpinnerDelay : 0} />
      </div>
    );
  const kind = file.preview_kind;
  if ((frameMounted || kind === 'html') && mode === 'preview') {
    // Do not fetch a frame using the old grant while inspection is pending.
    return refreshingPreview ? (
      <div className="sf-empty-pad">
        <Spin delay={previewSpinnerDelay} />
      </div>
    ) : (
      <HtmlPreviewFrame
        file={file}
        generation={generation}
        stale={!!stale}
        inspect={inspectFrame}
      />
    );
  }
  if (kind === 'markdown' && mode === 'preview') {
    return (
      <MarkdownPreview
        file={file}
        onNavigateFile={onNavigateFile}
        registeredBase={registeredBase}
      />
    );
  }
  if (showsSource(kind, mode)) {
    return (
      <>
        {blameDiagnostic !== undefined && (
          <BlameErrorBar diagnostic={blameDiagnostic} onRetry={onRetryBlame} />
        )}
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
          blame={blame}
        />
      </>
    );
  }
  if (kind === 'image')
    return (
      <ImagePreview
        key={`${file.token}:${mediaRevision}`}
        file={file}
        isBrowserOpen={isBrowserOpen}
        mediaRevision={mediaRevision}
      />
    );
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
      {kind === 'pdf' && !stale ? (
        <Button
          href={buildFileContentUrl(file.token, false)}
          target="_blank"
          rel="noopener noreferrer"
        >
          Open PDF in new tab
        </Button>
      ) : null}
      {!stale && <Download token={file.token} onFailure={onDownloadFailure} />}
    </section>
  );
}
