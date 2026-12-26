import { CopyOutlined, DownloadOutlined, ExpandOutlined, ExportOutlined } from '@ant-design/icons';
import { App as AntApp, Button, Segmented } from 'antd';
import { useId } from 'react';
import { buildFileContentUrl, buildFileViewerRoute, type WebFileApiError } from '../../api/client';
import type { WebFileResponse } from '../../api/types';
import { isInsideDirectory, relativeFilePath } from '../../utils/fileReferences';
import { abbreviateHomePath } from '../../utils/format';
import { useCopyText } from '../ui/useCopyText';
import { IconButton, ViewHeader } from '../ui/ViewHeader';
import type { LineRange } from './CodeViewer';
import { FileViewerReturn } from './FileViewerReturn';
import { buildFilePreviewUrl } from './HtmlPreview';
import './FileViewerHeader.css';
import { isPlainClick } from './linkText';

// Labels shared by file utilities and lightweight viewer states.
const downloadLabel = 'Download';
const copyLabel = 'Copy';
const copyContentsLabel = 'Copy file contents';
const copiedContents = 'Copied file contents';
const openLabel = 'Open in new tab';
const openRenderedLabel = 'Open rendered page in new tab';
const previewLabel = 'Preview';
const rawLabel = 'Raw';
const jumpLabel = 'Jump to line';
const fileTitle = 'File viewer';

// Presentation modes for files with both rendered and raw views.
export type PreviewMode = 'preview' | 'raw';

/** Surface that owns the viewer toolbar and navigation. */
export type ViewerPresentation = 'standalone' | 'drawer' | 'center';

// File identity, rendering state, and actions for the viewer toolbar.
interface HeaderProps {
  // Successfully inspected file metadata and source.
  file?: WebFileResponse;
  // Failed inspection details used to retain the file's context.
  error?: WebFileApiError;
  // First line of the optional source locator.
  lineStart?: number;
  // Inclusive last line of the optional source range.
  lineEnd?: number;
  /** Surface owning the toolbar. */
  presentation: ViewerPresentation;
  /** Chat directory used to abbreviate paths within the checkout. */
  registeredBase?: string;
  /** User-selected location for opening in another tab. */
  selectedRange?: LineRange;
  // Active presentation mode.
  mode: PreviewMode;
  onModeChange: (mode: PreviewMode) => void;
  onJump: () => void;
  onDownloadFailure: () => void;
  onBack?: () => void;
  onClose?: () => void;
}

export function formatSize(bytes: number) {
  const unit = Math.min(Math.floor(Math.log(Math.max(bytes, 1)) / Math.log(1024)), 4);
  return `${Number((bytes / 1024 ** unit).toFixed(1))} ${['B', 'KiB', 'MiB', 'GiB', 'TiB'][unit]}`;
}

interface DownloadProps {
  token: string;
  compact?: boolean;
  onFailure: () => void;
}

export function startNativeDownload(url: string) {
  const anchor = document.createElement('a');
  anchor.href = url;
  anchor.download = '';
  anchor.click();
}

export function Download({ token, compact = false, onFailure }: DownloadProps) {
  const url = buildFileContentUrl(token, true);
  async function download() {
    // Let inspection report structured errors and recover an expired Drawer grant.
    const response = await fetch(url, { method: 'HEAD' }).catch(() => null);
    if (!response?.ok) {
      onFailure();
      return;
    }
    startNativeDownload(url);
  }
  const props = {
    icon: <DownloadOutlined />,
    href: url,
    onClick: (event: React.MouseEvent) => {
      if (!isPlainClick(event.nativeEvent)) return;
      event.preventDefault();
      void download();
    },
    download: true,
  };
  return compact ? (
    <IconButton {...props} label={downloadLabel} />
  ) : (
    <Button {...props} aria-label={downloadLabel} title={downloadLabel}>
      {downloadLabel}
    </Button>
  );
}

// Confirmation shown when the viewer copies text without manual recovery.
const COPY_SUCCESS = 'Copied';

// Renders file actions and navigation for standalone and drawer previews.
export function FileViewerHeader({
  file,
  error,
  lineStart,
  lineEnd,
  presentation,
  registeredBase,
  selectedRange,
  mode,
  onModeChange,
  onJump,
  onDownloadFailure,
  onBack,
  onClose,
}: HeaderProps) {
  const { message } = AntApp.useApp();
  const copyNotice = useId();
  const { copy, manualDialog } = useCopyText();
  const center = presentation === 'center';
  const handleCopy = async (value: string) => {
    message.destroy(copyNotice);
    if (await copy(value))
      void message.success({ key: copyNotice, content: center ? copiedContents : COPY_SUCCESS });
  };
  const path = file?.path ?? error?.path;
  const origin = file?.origin ?? error?.origin;
  const html = file?.preview_kind === 'html';
  const switchable = file?.preview_kind === 'markdown' || html;
  const copyable = file?.preview_kind === 'text' || switchable;
  const openRendered = html && (presentation === 'standalone' || (center && mode === 'preview'));
  const displayPath =
    path &&
    (registeredBase && isInsideDirectory(path, registeredBase)
      ? relativeFilePath(path, registeredBase)
      : abbreviateHomePath(path, file?.home_path));
  const label = lineStart ? `L${lineStart}${lineEnd ? `-${lineEnd}` : ''}` : '';
  const name = file?.name ?? path?.split('/').pop() ?? fileTitle;
  return (
    <>
      {manualDialog}
      <ViewHeader
        className={center ? 'sf-viewer-header sf-viewer-header-center' : 'sf-viewer-header'}
        onBack={onBack}
        onClose={center ? undefined : onClose}
        heading={
          <>
            <strong title={center ? path : name} className="sf-viewer-name">
              {center ? (displayPath ?? name) : name}
            </strong>
            {label && copyable && (
              <Button
                className="sf-line-chip"
                size="small"
                type="text"
                title={jumpLabel}
                onClick={onJump}
              >
                {label}
              </Button>
            )}
            {file && (
              <span className="sf-viewer-size" title={`${file.size} bytes`}>
                {formatSize(file.size)}
              </span>
            )}
          </>
        }
        tools={
          file && (
            <>
              {switchable ? (
                <Segmented<PreviewMode>
                  className="sf-viewer-mode"
                  size="small"
                  value={mode}
                  onChange={onModeChange}
                  options={[
                    { label: previewLabel, value: 'preview' },
                    { label: rawLabel, value: 'raw' },
                  ]}
                />
              ) : null}
              {file && copyable ? (
                <IconButton
                  icon={<CopyOutlined />}
                  label={center ? copyContentsLabel : copyLabel}
                  disabled={!file.text}
                  onClick={() => handleCopy(file.text ?? '')}
                />
              ) : null}
              {file ? (
                <>
                  <Download compact token={file.token} onFailure={onDownloadFailure} />
                  <IconButton
                    icon={openRendered ? <ExpandOutlined /> : <ExportOutlined />}
                    label={openRendered && !center ? openRenderedLabel : openLabel}
                    target="_blank"
                    rel="noopener noreferrer"
                    href={
                      file.preview_kind === 'pdf'
                        ? buildFileContentUrl(file.token, false)
                        : openRendered
                          ? buildFilePreviewUrl(file.token)
                          : buildFileViewerRoute(
                              file.token,
                              selectedRange?.start ?? lineStart,
                              selectedRange
                                ? selectedRange.end === selectedRange.start
                                  ? undefined
                                  : selectedRange.end
                                : lineEnd,
                            )
                    }
                  />
                </>
              ) : null}
            </>
          )
        }
        lifecycle={
          presentation === 'standalone' && !onBack && !onClose ? (
            <FileViewerReturn origin={origin} />
          ) : undefined
        }
        metadata={
          path && !center ? (
            <button
              type="button"
              className="sf-viewer-path"
              title={path}
              aria-label={`Copy path: ${path}`}
              onClick={() => handleCopy(path)}
            >
              {abbreviateHomePath(path, file?.home_path)}
            </button>
          ) : null
        }
      />
    </>
  );
}
