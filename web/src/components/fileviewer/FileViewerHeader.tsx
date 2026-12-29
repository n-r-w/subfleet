import {
  CloseOutlined,
  CompressOutlined,
  CopyOutlined,
  DownloadOutlined,
  ExpandOutlined,
  ExportOutlined,
  ReloadOutlined,
} from '@ant-design/icons';
import { App as AntApp, Button, Segmented } from 'antd';
import { buildFileContentUrl, buildFileViewerRoute, type WebFileApiError } from '../../api/client';
import type { WebFileResponse } from '../../api/types';
import { OpenInEditorButton } from '../editor/OpenInEditorButton';
import { FileTypeIcon } from '../files/FileTypeIcon';
import { PathCopyMenu } from '../files/PathCopyMenu';
import { useCopyText } from '../ui/useCopyText';
import { focusWidthLabels, IconButton, ViewHeader } from '../ui/ViewHeader';
import type { LineRange } from './CodeViewer';
import { buildFilePreviewUrl } from './HtmlPreview';
import './FileViewerHeader.css';
import { isPlainClick } from './linkText';

// Labels shared by file utilities and lightweight viewer states.
const downloadLabel = 'Download';
const copyContentsLabel = 'Copy file contents';
/** Authoritative source inspection, separate from reloading a stale frame. */
const refreshLabel = 'Refresh';
const copiedContents = 'Copied file contents';
const openLabel = 'Open in new tab';
const openRenderedLabel = 'Open rendered page in new tab';
const previewLabel = 'Preview';
const rawLabel = 'Raw';
const jumpLabel = 'Jump to line';
const clearLineLabel = 'Clear line selection';
const fileTitle = 'File viewer';

// Presentation modes for files with both rendered and raw views.
export type PreviewMode = 'preview' | 'raw';

/** Whether the viewer owns a page or is embedded in the Workbench. */
export type ViewerPresentation = 'standalone' | 'embedded';

// File identity, rendering state, and actions for the viewer toolbar.
interface HeaderProps {
  // Successfully inspected file metadata and source.
  file?: WebFileResponse;
  /** Whether external actions would target a missing file. */
  stale?: boolean;
  /** Keeps the Raw control available when the loaded HTML outlives its source. */
  frameMounted?: boolean;
  // Failed inspection details used to retain the file's context.
  error?: WebFileApiError;
  // Active line selection or incoming locator shown in the header chip.
  lineStart?: number;
  // Inclusive last line of the active range when distinct from lineStart.
  lineEnd?: number;
  // Selected source range appended to copied file paths.
  selectedRange?: LineRange;
  /** Verified source line for external launch, if selected. */
  editorLine?: number;
  /** Shared toast identity for toolbar and selected-line copy actions. */
  copyNotice: string;
  /** Surface owning the toolbar. */
  presentation: ViewerPresentation;
  /** Checkout directory used to enable relative-path copying. */
  registeredBase?: string;
  // Active presentation mode.
  mode: PreviewMode;
  onModeChange: (mode: PreviewMode) => void;
  /** Refreshes source while leaving the running preview in place. */
  onRefresh: () => void;
  onJump: () => void;
  onClearSelection?: () => void;
  onDownloadFailure: () => void;
  onBack?: () => void;
  onClose?: () => void;
  /** Whether the viewer currently fills the workspace width. */
  focusExpanded?: boolean;
  /** Whether the host supports changing the viewer width. */
  canToggleFocus?: boolean;
  /** Requests full width or restoration of the previous layout. */
  onToggleFocus?: () => void;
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

// Renders file actions, the reference menu, the line chip, and navigation.
export function FileViewerHeader({
  file,
  stale,
  frameMounted,
  error,
  lineStart,
  lineEnd,
  selectedRange,
  editorLine,
  copyNotice,
  presentation,
  registeredBase,
  mode,
  onModeChange,
  onRefresh,
  onJump,
  onClearSelection,
  onDownloadFailure,
  onBack,
  onClose,
  focusExpanded,
  canToggleFocus,
  onToggleFocus,
}: HeaderProps) {
  const { message } = AntApp.useApp();
  const { copy, manualDialog } = useCopyText();
  const handleCopyContents = async (value: string) => {
    message.destroy(copyNotice);
    if (await copy(value)) void message.success({ key: copyNotice, content: copiedContents });
  };
  const path = file?.path ?? error?.path;
  const html = file?.preview_kind === 'html';
  const pdf = file?.preview_kind === 'pdf';
  const switchable = file?.preview_kind === 'markdown' || html;
  const copyable = file?.preview_kind === 'text' || switchable;
  const showOpenInNewTab = presentation !== 'standalone' || html || pdf;
  const label = lineStart
    ? `L${lineStart}${lineEnd && lineEnd !== lineStart ? `-${lineEnd}` : ''}`
    : '';
  const name = file?.name ?? path?.split('/').pop() ?? fileTitle;
  const routeLineEnd = lineEnd && lineEnd !== lineStart ? lineEnd : undefined;
  return (
    <>
      {manualDialog}
      <ViewHeader
        className="sf-viewer-header"
        onBack={onBack}
        onClose={onClose}
        heading={
          <>
            {file && <FileTypeIcon kind="file" name={name} size={16} />}
            <strong title={path ?? name} className="sf-viewer-name">
              {name}
            </strong>
            {path && (
              <PathCopyMenu
                absPath={path}
                baseDir={registeredBase}
                lineRange={selectedRange}
                noticeKey={copyNotice}
              />
            )}
            {label && copyable && (
              <span className="sf-line-chip-group">
                <Button
                  className="sf-line-chip"
                  size="small"
                  type="text"
                  title={jumpLabel}
                  onClick={onJump}
                >
                  {label}
                </Button>
                {onClearSelection && (
                  <button
                    type="button"
                    className="sf-line-chip-clear"
                    aria-label={clearLineLabel}
                    title={clearLineLabel}
                    onClick={onClearSelection}
                  >
                    <CloseOutlined />
                  </button>
                )}
              </span>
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
              {!stale && (
                <OpenInEditorButton absPath={file.path} isDir={false} line={editorLine} compact />
              )}
              {switchable || frameMounted ? (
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
              {frameMounted && (
                <IconButton icon={<ReloadOutlined />} label={refreshLabel} onClick={onRefresh} />
              )}
              {copyable ? (
                <IconButton
                  icon={<CopyOutlined />}
                  label={copyContentsLabel}
                  disabled={!file.text}
                  onClick={() => handleCopyContents(file.text ?? '')}
                />
              ) : null}
              {canToggleFocus && onToggleFocus && (
                <IconButton
                  icon={focusExpanded ? <CompressOutlined /> : <ExpandOutlined />}
                  label={focusExpanded ? focusWidthLabels.restore : focusWidthLabels.expand}
                  onClick={onToggleFocus}
                />
              )}
              {!stale && <Download compact token={file.token} onFailure={onDownloadFailure} />}
              {!stale && showOpenInNewTab ? (
                <IconButton
                  icon={<ExportOutlined />}
                  label={html && presentation === 'standalone' ? openRenderedLabel : openLabel}
                  target="_blank"
                  rel="noopener noreferrer"
                  href={
                    pdf
                      ? buildFileContentUrl(file.token, false)
                      : html
                        ? buildFilePreviewUrl(file.token)
                        : buildFileViewerRoute(file.token, lineStart, routeLineEnd, registeredBase)
                  }
                />
              ) : null}
            </>
          )
        }
      />
    </>
  );
}
