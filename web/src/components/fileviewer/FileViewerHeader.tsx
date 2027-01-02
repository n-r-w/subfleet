import {
  BranchesOutlined,
  CompressOutlined,
  CopyOutlined,
  DownloadOutlined,
  ExpandOutlined,
  ExportOutlined,
  HistoryOutlined,
  LoadingOutlined,
  LockOutlined,
  ReloadOutlined,
} from '@ant-design/icons';
import { App as AntApp, Button, type MenuProps, Segmented, Tooltip } from 'antd';
import { type MouseEvent, type ReactNode, type Ref, useRef } from 'react';
import { buildFileContentUrl, buildFileViewerRoute, type WebFileApiError } from '../../api/client';
import type { WebFileResponse } from '../../api/types';
import { useDelayedValue } from '../../state/useDelayedValue';
import { isStrictChildPath, relativeFilePath } from '../../utils/fileReferences';
import {
  createDiscardOverflowItem,
  DIRTY_ACTION_WIDTHS,
  DirtyHeaderActions,
  DirtyIndicatorDot,
} from '../codeeditor/DirtyActions';
import type { LineRange } from '../codeeditor/textFormat';
import { createWordWrapOverflowItem, WordWrapButton } from '../codeeditor/WordWrapAction';
import type { TouchReferences } from '../codenav/types';
import { OpenInEditorButton } from '../editor/OpenInEditorButton';
import { useHeaderEditorMenu } from '../editor/OpenInEditorMenuItem';
import { FilePathTitle } from '../files/FilePathTitle';
import { FileTypeIcon } from '../files/FileTypeIcon';
import { PathCopyMenu } from '../files/PathCopyMenu';
import { FindTriggerButton } from '../find/FindTrigger';
import { useCopyText } from '../ui/useCopyText';
import {
  COMPACT_EDITOR_WIDTH,
  ICON_ACTION_WIDTH,
  isBelowWidth,
  type PriorityAction,
  selectOverflowActions,
  useElementWidth,
} from '../ui/useElementWidth';
import {
  ActionOverflowMenu,
  focusWidthLabels,
  HISTORY_BUTTONS_WIDTH,
  IconButton,
  menuItemWithReason,
  ViewHeader,
} from '../ui/ViewHeader';
import type { BlameButtonState } from './blame';
import viewerStyles from './FileViewer.module.css';
import { buildFilePreviewUrl } from './HtmlPreview';
import './FileViewerHeader.css';
import { isPlainClick } from './linkText';
import type { PreviewMode } from './sourceMode';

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
const referencesLabel = 'Find References';
/** Reserve the full touch target in the overflow calculation. */
const referenceWidth = 44;
const findFileLabel = 'Find in file';
const fileTitle = 'File viewer';
/** Explains the locked source indicator. */
const readOnlyLabel = 'Read only';
/** Fixed layout metrics used to budget inline file tools and Tier 2 header badges. */
const FILE_HEADER_BASE_WIDTH = 24;
const FILE_HEADER_HISTORY_WIDTH = HISTORY_BUTTONS_WIDTH + 8;
const FILE_HEADER_ICON_WIDTH = 22;
const FILE_HEADER_TITLE_MIN_WIDTH = 120;
const FILE_HEADER_PATH_COPY_WIDTH = 42;
const FILE_HEADER_SIZE_BADGE_WIDTH = 52;
const FILE_HEADER_MODE_TOGGLE_WIDTH = 116;
const FILE_HEADER_CLOSE_WIDTH = 44;
/** Additional lifecycle icon and its group gap. */
const FILE_HEADER_EXTRA_WIDTH = 26 + 6;
/** Thresholds for the size badge and compact Save. */
const FILE_HEADER_SIZE_BADGE_MIN_WIDTH = 481;
const FILE_HEADER_SAVE_FULL_MIN_WIDTH = 520;

/** Blame toggle labels and delayed loading affordance. */
const blameLabels = { toggle: 'Git blame', show: 'Show Git blame', hide: 'Hide Git blame' };
const blameSpinnerDelayMs = 150;

/** Whether the viewer owns a page or is embedded in the Workbench. */
export type ViewerPresentation = 'standalone' | 'embedded';

// File identity, rendering state, and actions for the viewer toolbar.
interface HeaderProps {
  /** Touch-only reference search supplied by the active editor. */
  touchReferences?: TouchReferences;
  // Successfully inspected file metadata and source.
  file?: WebFileResponse;
  /** Whether external actions would target a missing file. */
  stale?: boolean;
  /** Visibility or disabled explanation for the blame toggle. */
  blameButton: BlameButtonState;
  /** Whether attribution was requested for this file. */
  blameEnabled: boolean;
  /** Whether the viewer is still waiting for its initial attribution. */
  blameLoading: boolean;
  /** Enables or disables attribution for this file. */
  onToggleBlame: () => void;
  /** Keeps the Raw control available when the loaded HTML outlives its source. */
  frameMounted?: boolean;
  // Failed inspection details used to retain the file's context.
  error?: WebFileApiError;
  /** Non-empty source selection for references and new-tab navigation. */
  lineRange?: LineRange;
  /** Active caret or first selected line for external launch. */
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
  onDownloadFailure: () => void;
  /** History controls in standalone headers. */
  historyButtons?: ReactNode;
  onClose?: () => void;
  /** Sidebar control retained in standalone comparison tabs. */
  changesToggle?: ReactNode;
  /** Whether the viewer currently has unsaved source edits. */
  dirty?: boolean;
  /** Whether a save request is currently in flight. */
  saving?: boolean;
  /** Disables header Save while an unresolved conflict or unsupported-file replacement requires banner action. */
  saveDisabled?: boolean;
  /** Triggers conditional atomic save of the current source buffer. */
  onSave?: () => void;
  /** Discards unsaved local edits back to the saved snapshot. */
  onDiscard?: () => void;
  /** Constant-time flag indicating whether whole-file Copy has non-empty content without serializing during render. */
  hasCopyContent?: boolean;
  /** Returns the current file text (live draft when dirty) on Copy click. */
  getCopyText?: () => string;
  /** Whether the viewer currently fills the workspace width. */
  focusExpanded?: boolean;
  /** Whether the host supports changing the viewer width. */
  canToggleFocus?: boolean;
  /** Requests full width or restoration of the previous layout. */
  onToggleFocus?: () => void;
  /** Availability of the pinned in-file find button ('disabled' keeps layout static in HTML Preview). */
  findButton?: 'hidden' | 'enabled' | 'disabled';
  /** Tooltip shown when findButton is 'disabled'. */
  findDisabledReason?: string;
  /** Pressed state of the header find button while the find bar is open. */
  findOpen?: boolean;
  /** Ref attached to the header find trigger for safe focus restoration. */
  findTriggerRef?: Ref<HTMLButtonElement>;
  /** Opens or refocuses the in-file find bar. */
  onFindClick?: (event: MouseEvent<HTMLButtonElement>) => void;
  /** Whether soft line wrapping is currently enabled in source view. */
  lineWrap?: boolean;
  /** Toggles soft line wrapping; omitted outside source view to hide the control. */
  onToggleWrap?: () => void;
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

/** Probes download availability before starting the native browser download. */
async function runFileDownload(token: string, onFailure: () => void) {
  const url = buildFileContentUrl(token, true);
  // Let inspection report structured errors and recover an expired Drawer grant.
  const response = await fetch(url, { method: 'HEAD' }).catch(() => null);
  if (!response?.ok) {
    onFailure();
    return;
  }
  startNativeDownload(url);
}

export function Download({ token, compact = false, onFailure }: DownloadProps) {
  const url = buildFileContentUrl(token, true);
  const props = {
    icon: <DownloadOutlined />,
    href: url,
    onClick: (event: React.MouseEvent) => {
      if (!isPlainClick(event.nativeEvent)) return;
      event.preventDefault();
      void runFileDownload(token, onFailure);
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

// Renders file actions, the reference menu, and navigation.
export function FileViewerHeader({
  touchReferences,
  file,
  stale,
  blameButton,
  blameEnabled,
  blameLoading,
  onToggleBlame,
  frameMounted,
  error,
  lineRange,
  editorLine,
  copyNotice,
  presentation,
  registeredBase,
  mode,
  onModeChange,
  onRefresh,
  onDownloadFailure,
  historyButtons,
  onClose,
  changesToggle,
  dirty = false,
  saving = false,
  saveDisabled = false,
  onSave,
  onDiscard,
  hasCopyContent,
  getCopyText,
  focusExpanded,
  canToggleFocus,
  onToggleFocus,
  findButton = 'hidden',
  findDisabledReason,
  findOpen = false,
  findTriggerRef,
  onFindClick,
  lineWrap = true,
  onToggleWrap,
}: HeaderProps) {
  const { message, modal } = AntApp.useApp();
  const closeOverflow = useRef<(() => void) | null>(null);
  const [headerRef, headerWidth] = useElementWidth<HTMLElement>();
  const blameSpinner = useDelayedValue(blameLoading ? true : undefined, {
    delayInitial: true,
    showDelayMs: blameSpinnerDelayMs,
    resetKey: file?.path,
    immediateHide: !blameEnabled || blameButton === 'hidden' || blameButton.kind === 'disabled',
  });
  const { copy, manualDialog } = useCopyText();
  const handleCopyContents = async (value: string) => {
    message.destroy(copyNotice);
    if (await copy(value)) void message.success({ key: copyNotice, content: copiedContents });
  };
  const path = file?.path ?? error?.path;
  const html = file?.preview_kind === 'html';
  const pdf = file?.preview_kind === 'pdf';
  const switchable = file?.preview_kind === 'markdown' || html;
  const hasModeToggle = Boolean(switchable || frameMounted);
  const copyable = file?.preview_kind === 'text' || switchable;
  const showOpenInNewTab = presentation !== 'standalone' || html || pdf;
  const name = file?.name ?? path?.split('/').pop() ?? fileTitle;
  let displayPath = name;
  if (path && registeredBase) {
    displayPath = isStrictChildPath(path, registeredBase)
      ? relativeFilePath(path, registeredBase)
      : path;
  }
  const { start: lineStart, end: lineEnd } = lineRange ?? {};
  const routeLineEnd = lineEnd !== lineStart ? lineEnd : undefined;
  const newTabHref = file
    ? pdf
      ? buildFileContentUrl(file.token, false)
      : html
        ? buildFilePreviewUrl(file.token)
        : buildFileViewerRoute(file.token, lineStart, routeLineEnd, registeredBase)
    : '';
  const editorMenu = useHeaderEditorMenu({
    absPath: file && !stale ? file.path : undefined,
    isDir: false,
    line: editorLine,
    onAction: () => closeOverflow.current?.(),
  });
  const showWrap = Boolean(file && onToggleWrap);
  // Partition file tools by priority, dropping the size badge (Tier 2) before overflowing actions.
  const priorityActions: PriorityAction[] = [];
  if (file) {
    if (dirty && onDiscard) priorityActions.push({ key: 'discard', width: ICON_ACTION_WIDTH });
    if (editorMenu.item) priorityActions.push({ key: 'editor', width: COMPACT_EDITOR_WIDTH });
    if (showWrap) priorityActions.push({ key: 'wrap', width: ICON_ACTION_WIDTH });
    if (copyable) priorityActions.push({ key: 'copy', width: ICON_ACTION_WIDTH });
    if (blameButton !== 'hidden') priorityActions.push({ key: 'blame', width: ICON_ACTION_WIDTH });
    if (frameMounted) priorityActions.push({ key: 'refresh', width: ICON_ACTION_WIDTH });
    if (canToggleFocus && onToggleFocus) {
      priorityActions.push({ key: 'focus', width: ICON_ACTION_WIDTH });
    }
    if (!stale) priorityActions.push({ key: 'download', width: ICON_ACTION_WIDTH });
    if (!stale && showOpenInNewTab) {
      priorityActions.push({ key: 'open-tab', width: ICON_ACTION_WIDTH });
    }
  }
  const compactSave =
    dirty && Boolean(onSave) && isBelowWidth(headerWidth, FILE_HEADER_SAVE_FULL_MIN_WIDTH);
  const saveReserveWidth =
    dirty && onSave
      ? compactSave
        ? DIRTY_ACTION_WIDTHS.saveCompact
        : DIRTY_ACTION_WIDTHS.save
      : 0;
  const hasDirtyGroup = Boolean(file && dirty && (onSave || onDiscard));
  const hasOtherTools = Boolean(
    file &&
      (findButton !== 'hidden' ||
        editorMenu.item ||
        showWrap ||
        copyable ||
        blameButton !== 'hidden' ||
        hasModeToggle ||
        frameMounted ||
        (canToggleFocus && onToggleFocus) ||
        !stale),
  );
  const showDirtyDivider = hasDirtyGroup && hasOtherTools;
  const reservedWithoutSize =
    FILE_HEADER_BASE_WIDTH +
    (historyButtons ? FILE_HEADER_HISTORY_WIDTH : 0) +
    (file ? FILE_HEADER_ICON_WIDTH : 0) +
    (file?.read_only ? FILE_HEADER_ICON_WIDTH : 0) +
    (dirty ? DIRTY_ACTION_WIDTHS.dot : 0) +
    FILE_HEADER_TITLE_MIN_WIDTH +
    (path ? FILE_HEADER_PATH_COPY_WIDTH : 0) +
    saveReserveWidth +
    (showDirtyDivider ? DIRTY_ACTION_WIDTHS.divider : 0) +
    (file && findButton !== 'hidden' ? ICON_ACTION_WIDTH : 0) +
    (touchReferences ? referenceWidth : 0) +
    (hasModeToggle ? FILE_HEADER_MODE_TOGGLE_WIDTH : 0) +
    (onClose || changesToggle ? FILE_HEADER_CLOSE_WIDTH : 0) +
    (onClose && changesToggle ? FILE_HEADER_EXTRA_WIDTH : 0);
  const hideSizeBadge =
    Boolean(file) &&
    (isBelowWidth(headerWidth, FILE_HEADER_SIZE_BADGE_MIN_WIDTH) ||
      selectOverflowActions(
        headerWidth,
        reservedWithoutSize + FILE_HEADER_SIZE_BADGE_WIDTH,
        priorityActions,
      ).size > 0);
  const overflowKeys = selectOverflowActions(
    headerWidth,
    reservedWithoutSize + (hideSizeBadge ? 0 : FILE_HEADER_SIZE_BADGE_WIDTH),
    priorityActions,
  );
  const effectiveCompactSave = compactSave || (dirty && Boolean(onSave) && overflowKeys.size > 0);
  const extraDiscardLabelWidth = DIRTY_ACTION_WIDTHS.discardFull - ICON_ACTION_WIDTH;
  const showFullDiscard =
    Boolean(file && dirty && onDiscard) &&
    !effectiveCompactSave &&
    !overflowKeys.has('discard') &&
    (headerWidth === 0 ||
      selectOverflowActions(
        headerWidth,
        reservedWithoutSize +
          (hideSizeBadge ? 0 : FILE_HEADER_SIZE_BADGE_WIDTH) +
          extraDiscardLabelWidth,
        priorityActions,
      ).size === 0);
  const copyDisabled = hasCopyContent !== undefined ? !hasCopyContent : !file?.text;
  const overflowItems: NonNullable<MenuProps['items']> = [];
  if (file) {
    if (dirty && onDiscard && overflowKeys.has('discard')) {
      overflowItems.push(createDiscardOverflowItem({ saving, onDiscard, confirm: modal.confirm }));
    }
    if (overflowKeys.has('editor') && editorMenu.item) overflowItems.push(editorMenu.item);
    if (showWrap && onToggleWrap && overflowKeys.has('wrap')) {
      overflowItems.push(createWordWrapOverflowItem({ wrapped: lineWrap, onToggle: onToggleWrap }));
    }
    if (overflowKeys.has('blame') && blameButton !== 'hidden') {
      overflowItems.push(
        blameButton.kind === 'disabled'
          ? {
              key: 'blame',
              disabled: true,
              icon: <HistoryOutlined aria-hidden />,
              title: blameButton.reason,
              label: menuItemWithReason(blameLabels.toggle, blameButton.reason),
            }
          : {
              key: 'blame',
              icon: blameSpinner ? <LoadingOutlined spin /> : <HistoryOutlined aria-hidden />,
              label: blameEnabled ? blameLabels.hide : blameLabels.show,
              onClick: onToggleBlame,
            },
      );
    }
    if (overflowKeys.has('refresh') && frameMounted) {
      overflowItems.push({
        key: 'refresh',
        icon: <ReloadOutlined aria-hidden />,
        label: refreshLabel,
        onClick: onRefresh,
      });
    }
    if (overflowKeys.has('copy') && copyable) {
      overflowItems.push({
        key: 'copy',
        icon: <CopyOutlined aria-hidden />,
        label: copyContentsLabel,
        disabled: copyDisabled,
        onClick: () => void handleCopyContents(getCopyText ? getCopyText() : (file.text ?? '')),
      });
    }
    if (overflowKeys.has('focus') && canToggleFocus && onToggleFocus) {
      overflowItems.push({
        key: 'focus',
        icon: focusExpanded ? <CompressOutlined aria-hidden /> : <ExpandOutlined aria-hidden />,
        label: focusExpanded ? focusWidthLabels.restore : focusWidthLabels.expand,
        onClick: onToggleFocus,
      });
    }
    if (overflowKeys.has('download') && !stale) {
      overflowItems.push({
        key: 'download',
        icon: <DownloadOutlined aria-hidden />,
        label: downloadLabel,
        onClick: () => void runFileDownload(file.token, onDownloadFailure),
      });
    }
    if (overflowKeys.has('open-tab') && !stale && showOpenInNewTab) {
      const openTabText = html && presentation === 'standalone' ? openRenderedLabel : openLabel;
      overflowItems.push({
        key: 'open-tab',
        icon: <ExportOutlined aria-hidden />,
        label: (
          <a href={newTabHref} target="_blank" rel="noopener noreferrer">
            {openTabText}
          </a>
        ),
      });
    }
  }
  const modeToggle = hasModeToggle ? (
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
  ) : null;
  return (
    <>
      {manualDialog}
      <ViewHeader
        headerRef={headerRef}
        className="sf-viewer-header"
        leading={historyButtons}
        onClose={onClose}
        lifecycle={changesToggle}
        heading={
          <>
            {file && <FileTypeIcon kind="file" name={name} size={16} />}
            <FilePathTitle
              path={displayPath}
              absPath={path}
              width={headerWidth}
              overflowing={overflowKeys.size > 0}
            />
            {file?.read_only && (
              <Tooltip title={readOnlyLabel}>
                <LockOutlined aria-label={readOnlyLabel} />
              </Tooltip>
            )}
            {dirty && <DirtyIndicatorDot />}
            {path && (
              <PathCopyMenu
                absPath={path}
                baseDir={registeredBase}
                lineRange={lineRange}
                noticeKey={copyNotice}
              />
            )}
            {file && !hideSizeBadge && (
              <span className={viewerStyles.size} title={`${file.size} bytes`}>
                {formatSize(file.size)}
              </span>
            )}
          </>
        }
        tools={
          file && (
            <>
              {dirty && (
                <DirtyHeaderActions
                  saving={saving}
                  saveDisabled={saveDisabled}
                  compactSave={effectiveCompactSave}
                  showInlineDiscard={!overflowKeys.has('discard')}
                  showFullDiscard={showFullDiscard}
                  onSave={onSave}
                  onDiscard={onDiscard}
                />
              )}
              {showDirtyDivider && <span className="sf-view-header-divider" aria-hidden="true" />}
              {frameMounted && !overflowKeys.has('refresh') && (
                <IconButton icon={<ReloadOutlined />} label={refreshLabel} onClick={onRefresh} />
              )}
              {findButton !== 'hidden' && onFindClick && (
                <FindTriggerButton
                  ref={findTriggerRef}
                  label={findFileLabel}
                  pressed={findOpen}
                  disabledReason={findButton === 'disabled' ? findDisabledReason : undefined}
                  onClick={onFindClick}
                />
              )}
              {touchReferences && (
                <IconButton
                  label={referencesLabel}
                  className="sf-touch-references"
                  icon={<BranchesOutlined />}
                  disabled={!touchReferences.open}
                  onClick={touchReferences.open}
                />
              )}
              {!stale && !overflowKeys.has('editor') && (
                <OpenInEditorButton absPath={file.path} isDir={false} line={editorLine} compact />
              )}
              {showWrap && onToggleWrap && !overflowKeys.has('wrap') && (
                <WordWrapButton
                  wrapped={lineWrap}
                  className="sf-wrap-toggle"
                  onToggle={onToggleWrap}
                />
              )}
              {blameButton !== 'hidden' &&
                !overflowKeys.has('blame') &&
                (blameButton.kind === 'disabled' ? (
                  <Tooltip title={blameButton.reason} trigger={['hover', 'focus']}>
                    <IconButton
                      label={blameLabels.toggle}
                      title=""
                      aria-disabled="true"
                      icon={<HistoryOutlined />}
                    />
                  </Tooltip>
                ) : (
                  <IconButton
                    label={blameLabels.toggle}
                    title={blameEnabled ? blameLabels.hide : blameLabels.show}
                    aria-pressed={blameEnabled}
                    aria-busy={blameSpinner || undefined}
                    className="sf-blame-toggle"
                    icon={blameSpinner ? <LoadingOutlined spin /> : <HistoryOutlined />}
                    onClick={onToggleBlame}
                  />
                ))}
              {modeToggle}
              {copyable && !overflowKeys.has('copy') ? (
                <IconButton
                  icon={<CopyOutlined />}
                  label={copyContentsLabel}
                  disabled={copyDisabled}
                  onClick={() =>
                    handleCopyContents(getCopyText ? getCopyText() : (file.text ?? ''))
                  }
                />
              ) : null}
              {canToggleFocus && onToggleFocus && !overflowKeys.has('focus') && (
                <IconButton
                  icon={focusExpanded ? <CompressOutlined /> : <ExpandOutlined />}
                  label={focusExpanded ? focusWidthLabels.restore : focusWidthLabels.expand}
                  onClick={onToggleFocus}
                />
              )}
              {!stale && !overflowKeys.has('download') && (
                <Download compact token={file.token} onFailure={onDownloadFailure} />
              )}
              {!stale && showOpenInNewTab && !overflowKeys.has('open-tab') ? (
                <IconButton
                  icon={<ExportOutlined />}
                  label={html && presentation === 'standalone' ? openRenderedLabel : openLabel}
                  target="_blank"
                  rel="noopener noreferrer"
                  href={newTabHref}
                />
              ) : null}
              {overflowItems.length > 0 && (
                <ActionOverflowMenu closeRef={closeOverflow} items={overflowItems} />
              )}
            </>
          )
        }
      />
      {editorMenu.modal}
    </>
  );
}
