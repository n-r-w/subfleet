import { CopyOutlined, DownloadOutlined, ExportOutlined } from '@ant-design/icons';
import { App as AntApp, Button, Segmented } from 'antd';
import { useId } from 'react';
import { buildFileContentUrl, buildFileViewerRoute, type WebFileApiError } from '../../api/client';
import type { WebFileResponse } from '../../api/types';
import { abbreviateHomePath } from '../../utils/format';
import { IconButton, ViewHeader } from '../ui/ViewHeader';
import { useCopyText } from '../useCopyText';
import { FileViewerReturn } from './FileViewerReturn';
import { isPlainClick } from './linkText';

// Labels shared by file utilities and lightweight viewer states.
const downloadLabel = 'Download';
const copyLabel = 'Copy';
const openLabel = 'Open in new tab';
const jumpLabel = 'Jump to line';
const fileTitle = 'File viewer';

export type MarkdownMode = 'preview' | 'raw';
interface HeaderProps {
  file?: WebFileResponse;
  error?: WebFileApiError;
  lineStart?: number;
  lineEnd?: number;
  mode: MarkdownMode;
  onModeChange: (mode: MarkdownMode) => void;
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
  const handleCopy = async (value: string) => {
    message.destroy(copyNotice);
    if (await copy(value)) void message.success({ key: copyNotice, content: COPY_SUCCESS });
  };
  const path = file?.path ?? error?.path;
  const origin = file?.origin ?? error?.origin;
  const markdown = file?.preview_kind === 'markdown';
  const copyable = file?.preview_kind === 'text' || markdown;
  const label = lineStart ? `L${lineStart}${lineEnd ? `-${lineEnd}` : ''}` : '';
  const name = file?.name ?? path?.split('/').pop() ?? fileTitle;
  return (
    <>
      {manualDialog}
      <ViewHeader
        className="sf-viewer-header"
        onBack={onBack}
        onClose={onClose}
        heading={
          <>
            <strong title={name} className="sf-viewer-name">
              {name}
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
              {markdown ? (
                <Segmented<MarkdownMode>
                  className="sf-viewer-mode"
                  size="small"
                  value={mode}
                  onChange={onModeChange}
                  options={[
                    { label: 'Preview', value: 'preview' },
                    { label: 'Raw', value: 'raw' },
                  ]}
                />
              ) : null}
              {file && copyable ? (
                <IconButton
                  icon={<CopyOutlined />}
                  label={copyLabel}
                  disabled={!file.text}
                  onClick={() => handleCopy(file.text ?? '')}
                />
              ) : null}
              {file ? (
                <>
                  <Download compact token={file.token} onFailure={onDownloadFailure} />
                  <IconButton
                    icon={<ExportOutlined />}
                    label={openLabel}
                    target="_blank"
                    rel="noopener noreferrer"
                    href={
                      file.preview_kind === 'pdf'
                        ? buildFileContentUrl(file.token, false)
                        : buildFileViewerRoute(file.token, lineStart, lineEnd)
                    }
                  />
                </>
              ) : null}
            </>
          )
        }
        lifecycle={!onBack && !onClose ? <FileViewerReturn origin={origin} /> : undefined}
        metadata={
          path ? (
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
