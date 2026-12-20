import {
  ArrowLeftOutlined,
  CloseOutlined,
  CopyOutlined,
  DownloadOutlined,
  ExportOutlined,
} from '@ant-design/icons';
import { App as AntApp, Button, Segmented } from 'antd';
import { useId } from 'react';
import { Link } from 'react-router';
import { buildFileContentUrl, buildFileViewerRoute, type WebFileApiError } from '../../api/client';
import type { WebFileResponse } from '../../api/types';
import { taskPath } from '../../state/useReview';
import { abbreviateHomePath } from '../../utils/format';
import { useCopyText } from '../useCopyText';
import { isPlainClick } from './linkText';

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
  return (
    <Button
      className="sf-download"
      icon={<DownloadOutlined />}
      size={compact ? 'small' : 'middle'}
      href={url}
      onClick={(event) => {
        if (!isPlainClick(event.nativeEvent)) return;
        event.preventDefault();
        void download();
      }}
      download
      aria-label="Download"
      title="Download"
    >
      <span className={compact ? 'sf-download-label' : undefined}>Download</span>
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
  const returnPath = !origin
    ? '/'
    : origin.kind === 'task'
      ? taskPath(origin.id)
      : `/sessions/${encodeURIComponent(origin.id)}`;
  const returnLabel = !origin
    ? 'Return to workbench'
    : origin.kind === 'task'
      ? 'Return to chat'
      : 'Return to session';
  const markdown = file?.preview_kind === 'markdown';
  const copyable = file?.preview_kind === 'text' || markdown;
  const label = lineStart ? `L${lineStart}${lineEnd ? `-${lineEnd}` : ''}` : '';
  const name = file?.name ?? path?.split('/').pop() ?? 'File viewer';
  return (
    <header className="sf-viewer-header">
      {manualDialog}
      <div className="sf-viewer-row">
        {onBack ? (
          <Button
            size="small"
            icon={<ArrowLeftOutlined />}
            aria-label="Back"
            title="Back"
            onClick={onBack}
          />
        ) : null}
        <strong title={name} className="sf-viewer-name">
          {name}
        </strong>
        {label && copyable ? (
          <Button className="sf-line-chip" size="small" title="Jump to line" onClick={onJump}>
            {label}
          </Button>
        ) : null}
        {file ? (
          <span className="sf-viewer-size" title={`${file.size} bytes`}>
            {formatSize(file.size)}
          </span>
        ) : null}
        <div className="sf-viewer-actions">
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
            <Button
              size="small"
              icon={<CopyOutlined />}
              aria-label="Copy"
              title="Copy"
              disabled={!file.text}
              onClick={() => handleCopy(file.text ?? '')}
            />
          ) : null}
          {file ? (
            <>
              <Download compact token={file.token} onFailure={onDownloadFailure} />
              <Button
                size="small"
                icon={<ExportOutlined />}
                aria-label="Open in new tab"
                title="Open in new tab"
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
          {onBack ? null : onClose ? (
            <Button
              size="small"
              type="text"
              icon={<CloseOutlined />}
              title="Close"
              aria-label="Close"
              onClick={onClose}
            />
          ) : (
            <Link className="sf-viewer-return" to={returnPath} title={returnLabel}>
              <ArrowLeftOutlined aria-hidden="true" /> <span>{returnLabel}</span>
            </Link>
          )}
        </div>
      </div>
      {path ? (
        <button
          type="button"
          className="sf-viewer-path"
          title={path}
          aria-label={`Copy path: ${path}`}
          onClick={() => handleCopy(path)}
        >
          {abbreviateHomePath(path, file?.home_path)}
        </button>
      ) : null}
    </header>
  );
}
