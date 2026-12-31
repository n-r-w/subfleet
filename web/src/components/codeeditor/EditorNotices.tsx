import { InfoCircleOutlined, WarningOutlined } from '@ant-design/icons';
import { Button } from 'antd';
import type { TextFormat } from './textFormat';
import type { ExternalDiskNotice, SaveConflict } from './useDocumentBuffer';
import './codeEditor.css';

/** Shared notice copy and recovery action labels used across file and diff editors. */
const COMMON_NOTICE_LABELS = {
  overwrite: 'Overwrite with my changes',
  retrySave: 'Retry save',
  keepEdits: 'Keep my edits',
  conflictChanged:
    'File changed on disk since you opened it. Reload to discard your edits, or overwrite the disk version.',
  changedOnDisk: 'File changed on disk.',
  mixedEol: (eol: '\n' | '\r\n') =>
    `This file has mixed line endings. Saving will normalize line endings to ${eol === '\r\n' ? 'CRLF' : 'LF'}.`,
} as const;

/** Props for shared inline editing notices (conflict, save error, external change, mixed EOL). */
export interface EditorNoticesProps {
  /** Structured 409 conflict requiring Reload or confirmed Overwrite. */
  conflict?: SaveConflict;
  /** Recoverable non-conflict save failure diagnostic. */
  saveError?: string;
  /** External disk modification notice raised while dirty. */
  externalNotice?: ExternalDiskNotice;
  /** Whether the local draft currently differs from the saved snapshot. */
  dirty: boolean;
  /** Whether a conditional save request is currently in flight. */
  saving: boolean;
  /** Current document disk encoding metadata for mixed-EOL normalization notices. */
  format: TextFormat;
  /** Host-specific label for the Reload recovery button (for example, Reload from disk or Reload diff). */
  reloadLabel: string;
  /** Optional host-specific copy for the non-blocking changed-on-disk banner. */
  changedOnDiskMessage?: string;
  /** Whether an explicit authoritative reload is currently in flight. */
  reloading?: boolean;
  /** Invoked for Retry save (without hash) or confirmed Overwrite (with conflict.currentHash). */
  onSave: (overrideExpectedHash?: string) => void;
  /** Invoked when the user chooses to reload authoritative disk content. */
  onReload: () => void;
  /** Invoked when the user dismisses the non-blocking changed-on-disk banner. */
  onDismissExternalNotice: () => void;
}

/** Renders the shared conflict, save-error retry, changed-on-disk, and mixed-EOL editor banners. */
export function EditorNotices({
  conflict,
  saveError,
  externalNotice,
  dirty,
  saving,
  format,
  reloadLabel,
  changedOnDiskMessage = COMMON_NOTICE_LABELS.changedOnDisk,
  reloading = false,
  onSave,
  onReload,
  onDismissExternalNotice,
}: EditorNoticesProps) {
  return (
    <>
      {conflict && (
        <div className="sf-editor-banner" data-tone="warning" role="alert">
          <div className="sf-editor-banner-main">
            <WarningOutlined aria-hidden />
            <span>{COMMON_NOTICE_LABELS.conflictChanged}</span>
          </div>
          <div className="sf-editor-banner-actions">
            <Button
              size="small"
              className="sf-stable-loading"
              disabled={saving || reloading}
              loading={reloading}
              onClick={onReload}
            >
              {reloadLabel}
            </Button>
            <Button
              size="small"
              type="primary"
              danger
              className="sf-stable-loading"
              disabled={reloading || saving}
              loading={saving}
              onClick={() => onSave(conflict.currentHash)}
            >
              {COMMON_NOTICE_LABELS.overwrite}
            </Button>
          </div>
        </div>
      )}
      {saveError && (
        <div className="sf-editor-banner" data-tone="error" role="alert">
          <div className="sf-editor-banner-main">
            <WarningOutlined aria-hidden />
            <span>{saveError}</span>
          </div>
          {!conflict && (
            <div className="sf-editor-banner-actions">
              <Button
                size="small"
                className="sf-stable-loading"
                disabled={saving || reloading}
                loading={saving}
                onClick={() => onSave()}
              >
                {COMMON_NOTICE_LABELS.retrySave}
              </Button>
            </div>
          )}
        </div>
      )}
      {externalNotice === 'changed' && !conflict && (
        <div className="sf-editor-banner" data-tone="warning" role="status">
          <div className="sf-editor-banner-main">
            <WarningOutlined aria-hidden />
            <span>{changedOnDiskMessage}</span>
          </div>
          <div className="sf-editor-banner-actions">
            <Button
              size="small"
              className="sf-stable-loading"
              disabled={saving || reloading}
              loading={reloading}
              onClick={onReload}
            >
              {reloadLabel}
            </Button>
            <Button size="small" disabled={saving || reloading} onClick={onDismissExternalNotice}>
              {COMMON_NOTICE_LABELS.keepEdits}
            </Button>
          </div>
        </div>
      )}
      {dirty && format.mixedEol && (
        <div className="sf-editor-banner" data-tone="warning" role="status">
          <div className="sf-editor-banner-main">
            <InfoCircleOutlined aria-hidden />
            <span>{COMMON_NOTICE_LABELS.mixedEol(format.eol)}</span>
          </div>
        </div>
      )}
    </>
  );
}
