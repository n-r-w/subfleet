import { InfoCircleOutlined, WarningOutlined } from '@ant-design/icons';
import type { Extension, Text } from '@codemirror/state';
import { App as AntApp, Button, Spin } from 'antd';
import {
  type RefObject,
  useCallback,
  useEffect,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
} from 'react';
import { buildFileContentUrl, WebFileApiError } from '../../api/client';
import type { WebFileBlameResponse, WebFileErrorCode, WebFileResponse } from '../../api/types';
import { Markdown } from '../../markdown/Markdown';
import type { FileTarget } from '../../state/sourceFiles';
import { useAvailableFiles } from '../../state/useAvailableFiles';
import {
  type CodeSourceHandle,
  CodeSourceSurface,
  type CodeSourceSurfaceProps,
} from '../codeeditor/CodeSourceSurface';
import { EditorNotices } from '../codeeditor/EditorNotices';
import type { EditorTarget } from '../codeeditor/lineSelection';
import type { TextFormat } from '../codeeditor/textFormat';
import type { ExternalDiskNotice, SaveConflict } from '../codeeditor/useDocumentBuffer';
import type { CodeNavigation, CodePosition } from '../codenav/types';
import { ReadStatus } from '../ui/ReadIssue';
import { useCopyText } from '../ui/useCopyText';
import { BlameErrorBar, BlamePopover } from './BlamePopover';
import { type BlameLineEntry, createBlameGutterExtension, indexFileBlame } from './blameGutter';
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

/** File-viewer-specific inline notice labels (removal, unsupported replacement, blame pause, HTML preview). */
const fileNoticeLabels = {
  reloadFromDisk: 'Reload from disk',
  copyContents: 'Copy contents',
  copiedContents: 'Copied file contents',
  discard: 'Discard',
  removedOnDisk: 'File was removed on disk.',
  unsupportedOnDisk:
    'File on disk changed to a non-text or oversized file and can no longer be saved here.',
  blamePaused: 'Git blame paused while editing. Save or discard changes to refresh.',
  blamePausedConflict: 'Git blame paused until conflict is resolved.',
  htmlPreviewUnsaved: 'Preview shows the last saved HTML. Save changes to update preview.',
  blameDetailsButton: (line: number) => `Git blame details (Line ${line})`,
};

// Titles for the inspection and browser-open failure categories.
const errorTitles: Record<WebFileErrorCode | 'conflict' | 'unreachable', string> = {
  grant_invalid: 'Expired or invalid file link',
  file_not_found: 'File not found on the host',
  permission_denied: 'Permission denied on the host',
  protected_path: 'Protected path on the host',
  non_regular_file: 'Not a regular file',
  payload_too_large: 'File exceeds size limit',
  internal_error: openFailureTitle,
  unknown_task: 'Chat not found',
  unknown_project: 'Project not found',
  unknown_worktree: 'Worktree not found',
  no_working_directory: 'No working directory',
  missing_directory: 'Working directory not found',
  stale_checkout: 'Checkout changed',
  conflict: 'File changed on disk',
  unreachable: 'Daemon unreachable',
};

// Avoid flashing a spinner on quick browser opens and HTML preview refreshes.
const previewSpinnerDelay = 150;

/** Link identity is relative to the live grant, which may have been refreshed. */
export type FileLinkTarget = FileTarget & {
  /** Reuses the displayed grant. */
  sameDocument?: boolean;
};

// Inspection state and navigation inputs for the viewer body.
interface BodyProps
  extends Pick<
    CodeSourceSurfaceProps,
    'visitId' | 'savedPosition' | 'onDeparture' | 'onRevealApplied'
  > {
  /** Retain the editor while previews are visible. */
  sourceMounted: boolean;
  /** Capture the preview before removing its scrollable content. */
  onPreviewDeparture?: (viewport: HTMLElement) => void;
  /** Source identity and revision for symbol requests. */
  navigation?: CodeNavigation;
  /** Range to select in the live editor. */
  navigationReveal?: CodePosition;
  // Previously or currently inspected file.
  file?: WebFileResponse;
  /** Live logical LF CodeMirror Text snapshot owned by FileViewer's document buffer. */
  sourceDoc: Text;
  /** Disk encoding metadata preserved for saving and copying. */
  sourceFormat: TextFormat;
  /** Monotonic counter forcing non-undoable external sync in the mounted CM6 editor. */
  externalSyncVersion: number;
  /** Whether the local source buffer differs from the last loaded/saved snapshot. */
  dirty: boolean;
  /** Whether a save request is currently in flight. */
  saving: boolean;
  /** Whether an explicit reload-from-disk request is currently in flight. */
  reloading?: boolean;
  /** Recoverable non-conflict save failure diagnostic. */
  saveError?: string;
  /** 409 save conflict requiring Reload or confirmed Overwrite. */
  conflict?: SaveConflict;
  /** External disk change or removal notice raised while dirty. */
  externalNotice?: ExternalDiskNotice;
  /** Optional serialized draft text passed to Markdown Preview while dirty. */
  markdownDraftText?: string;
  /** Called with updated CM6 Text when the user edits source in place. */
  onDocChange: (doc: Text) => void;
  /** Triggers conditional atomic save (optionally overriding expected_hash on confirmed overwrite). */
  onSave: (overrideExpectedHash?: string) => void;
  /** Discards local unsaved edits back to the saved snapshot. */
  onDiscard: () => void;
  /** Reloads authoritative disk contents, replacing the local buffer. */
  onReloadFromDisk: () => void;
  /** Dismisses the external-change notice when keeping local edits. */
  onDismissExternalNotice: () => void;
  /** Serializes current live draft text for clipboard copy when removed on disk. */
  getCopyText: () => string;
  /** Whether the last successful file is no longer available. */
  stale?: boolean;
  /** An interactive document survives source changes even when the new source is no longer HTML. */
  frameMounted: boolean;
  /** Attribution for the exact displayed clean source snapshot. */
  blame?: WebFileBlameResponse;
  /** True while active Git blame is paused due to unsaved local edits. */
  blamePaused?: boolean;
  /** Automatically refreshed attribution is unavailable. */
  backgroundBlameFailure?: boolean;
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
  /** A monitor update, rather than a user action, failed. */
  backgroundFailure?: boolean;
  /** Whether the document was opened directly from the Files browser rather than a transcript grant. */
  isBrowserOpen?: boolean;
  /** Shared key for replacing the viewer's copy feedback. */
  copyNotice?: string;
  /** Publishes the live source target for header actions. */
  onTargetChange: (target?: EditorTarget) => void;
  /** Whether a user-triggered stale Refresh or browser Retry fetch is currently in flight. */
  retrying?: boolean;
  onRetry: () => void;
  // Active presentation mode.
  mode: PreviewMode;
  // Whether switching to HTML Preview is waiting for fresh inspection.
  refreshingPreview: boolean;
  // First line of the optional source locator.
  lineStart?: number;
  // Inclusive last line of the optional source range.
  lineEnd?: number;
  onDownloadFailure: () => void;
  /** Display hint carried by native links to other granted documents. */
  registeredBase?: string;
  /** Omitted when the host cannot open nested file links. */
  onNavigateFile?: (target: FileLinkTarget) => void;
  /** Optional deferred CM6 extensions attached while in-file find is open. */
  findExtensions?: readonly Extension[];
  /** Imperative CodeSourceSurface handle shared with FileFindBar. */
  sourceHandleRef: RefObject<CodeSourceHandle | null>;
}

// Renders the file's Markdown with navigation limited to its currently available grants.
function MarkdownPreview({
  file,
  draftText,
  onNavigateFile,
  onPreviewDeparture,
  registeredBase,
}: {
  /** Document whose granted links can be followed. */
  file: WebFileResponse;
  /** Live draft text when viewing Preview with unsaved edits. */
  draftText?: string;
} & Pick<BodyProps, 'onNavigateFile' | 'registeredBase' | 'onPreviewDeparture'>) {
  const available = useAvailableFiles(file.file_links);
  const ref = useRef<HTMLDivElement>(null);
  useLayoutEffect(() => {
    // Removing the Markdown can collapse the viewport before the host's layout cleanup.
    const viewport = ref.current?.parentElement;
    if (viewport) return () => onPreviewDeparture?.(viewport);
  }, [onPreviewDeparture]);
  const links = useMemo(
    () => file.file_links?.filter((link) => available.has(link.token)),
    [file.file_links, available],
  );
  useEffect(() => {
    const root = ref.current;
    if (!root) return;
    function handleClick(event: MouseEvent) {
      if (!onNavigateFile || !isPlainClick(event) || !(event.target instanceof Element)) return;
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
      if (link)
        onNavigateFile({
          ...target,
          rawTarget: link.raw_target,
          sameDocument: target.token === file.token,
        });
    }
    root.addEventListener('click', handleClick);
    return () => root.removeEventListener('click', handleClick);
  }, [onNavigateFile, file.file_links, file.token]);
  return (
    <Markdown
      text={draftText ?? file.text ?? ''}
      className="sf-file-markdown"
      fileLinks={links}
      registeredBase={registeredBase}
      allowAppRoutes={false}
      rootRef={ref}
      onLineFragment={(lineStart, lineEnd) =>
        onNavigateFile?.({ token: file.token, lineStart, lineEnd, sameDocument: true })
      }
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

/** Renders shared editor banners plus file-only notices across Raw, Markdown Preview, and HTML Preview. */
function FileEditorNotices({
  conflict,
  saveError,
  externalNotice,
  dirty,
  saving,
  reloading,
  sourceFormat,
  showBlamePaused,
  showHtmlUnsaved,
  onSave,
  onDiscard,
  onReloadFromDisk,
  onDismissExternalNotice,
  getCopyText,
  copyNotice,
}: Pick<
  BodyProps,
  | 'conflict'
  | 'saveError'
  | 'externalNotice'
  | 'dirty'
  | 'saving'
  | 'reloading'
  | 'sourceFormat'
  | 'onSave'
  | 'onDiscard'
  | 'onReloadFromDisk'
  | 'onDismissExternalNotice'
  | 'getCopyText'
  | 'copyNotice'
> & {
  /** True while active Git blame is paused during editing in source mode. */
  showBlamePaused?: boolean;
  /** True while HTML Preview is displayed with unsaved edits in the buffer. */
  showHtmlUnsaved?: boolean;
}) {
  const { message } = AntApp.useApp();
  const { copy, manualDialog } = useCopyText();

  async function handleCopyDraft() {
    if (await copy(getCopyText())) {
      void message.success({ key: copyNotice, content: fileNoticeLabels.copiedContents });
    }
  }

  return (
    <>
      {manualDialog}
      <EditorNotices
        conflict={conflict}
        saveError={saveError}
        externalNotice={externalNotice}
        dirty={dirty}
        saving={saving}
        reloading={reloading}
        format={sourceFormat}
        reloadLabel={fileNoticeLabels.reloadFromDisk}
        onSave={onSave}
        onReload={onReloadFromDisk}
        onDismissExternalNotice={onDismissExternalNotice}
      />
      {(externalNotice === 'removed' || externalNotice === 'unsupported') && (
        <div className="sf-editor-banner" data-tone="warning" role="alert">
          <div className="sf-editor-banner-main">
            <WarningOutlined aria-hidden />
            <span>
              {externalNotice === 'unsupported'
                ? fileNoticeLabels.unsupportedOnDisk
                : fileNoticeLabels.removedOnDisk}
            </span>
          </div>
          <div className="sf-editor-banner-actions">
            <Button size="small" onClick={() => void handleCopyDraft()}>
              {fileNoticeLabels.copyContents}
            </Button>
            <Button size="small" danger onClick={onDiscard}>
              {fileNoticeLabels.discard}
            </Button>
          </div>
        </div>
      )}
      {showBlamePaused && (
        <div className="sf-editor-banner" role="status">
          <div className="sf-editor-banner-main">
            <InfoCircleOutlined aria-hidden />
            <span>
              {conflict ? fileNoticeLabels.blamePausedConflict : fileNoticeLabels.blamePaused}
            </span>
          </div>
        </div>
      )}
      {showHtmlUnsaved && (
        <div className="sf-editor-banner" data-tone="warning" role="status">
          <div className="sf-editor-banner-main">
            <InfoCircleOutlined aria-hidden />
            <span>{fileNoticeLabels.htmlPreviewUnsaved}</span>
          </div>
        </div>
      )}
    </>
  );
}

/** Coordinates native CM6 Git blame gutter, accessible current-line trigger, and BlamePopover. */
function SourceEditorWithBlame(props: BodyProps & { file: WebFileResponse }) {
  const {
    file,
    sourceDoc,
    externalSyncVersion,
    stale,
    blame,
    blameDiagnostic,
    onRetryBlame,
    copyNotice,
    onTargetChange,
    lineStart,
    lineEnd,
    registeredBase,
    onDocChange,
    onSave,
    findExtensions,
    sourceHandleRef,
  } = props;
  const a11yTriggerRef = useRef<HTMLButtonElement>(null);
  const [activeLine, setActiveLine] = useState(lineStart ?? 1);
  const [blamePopup, setBlamePopup] = useState<{
    entry: BlameLineEntry;
    origin: HTMLElement;
    point?: { left: number; top: number };
    blameRef: WebFileBlameResponse;
  } | null>(null);

  const blameIndex = useMemo(() => (blame ? indexFileBlame(blame) : undefined), [blame]);
  const openPopup = blame && blamePopup?.blameRef === blame ? blamePopup : null;
  if (blamePopup && !openPopup) setBlamePopup(null);

  const handleSelectBlameLine = useCallback(
    (entry: BlameLineEntry, target: HTMLElement) => {
      if (!blame) return;
      const rect = target.getBoundingClientRect();
      setBlamePopup((current) =>
        current && current.blameRef === blame && current.entry.line === entry.line
          ? null
          : {
              entry,
              origin: target,
              point: rect.width || rect.height ? { left: rect.right, top: rect.bottom } : undefined,
              blameRef: blame,
            },
      );
    },
    [blame],
  );

  const editorExtensions = useMemo(() => {
    const list: Extension[] = [];
    if (blameIndex) {
      list.push(
        createBlameGutterExtension({
          index: blameIndex,
          activeBlock: openPopup ? openPopup.entry.blockIndex : null,
          onSelectLine: handleSelectBlameLine,
        }),
      );
    }
    if (findExtensions?.length) {
      list.push(...findExtensions);
    }
    return list.length > 0 ? list : undefined;
  }, [blameIndex, openPopup, handleSelectBlameLine, findExtensions]);

  const currentLineEntry = blameIndex?.lineAt(activeLine);

  return (
    <>
      {blameDiagnostic !== undefined && (
        <BlameErrorBar
          background={props.backgroundBlameFailure}
          diagnostic={blameDiagnostic}
          onRetry={onRetryBlame}
        />
      )}
      {currentLineEntry && (
        <div className="sf-blame-a11y-bar">
          <button
            ref={a11yTriggerRef}
            type="button"
            className="sf-blame-a11y-trigger"
            onClick={(event) => handleSelectBlameLine(currentLineEntry, event.currentTarget)}
          >
            {fileNoticeLabels.blameDetailsButton(currentLineEntry.line)}
          </button>
        </div>
      )}
      <CodeSourceSurface
        doc={sourceDoc}
        externalSyncVersion={externalSyncVersion}
        language={file.preview_kind === 'markdown' ? 'markdown' : file.language}
        filename={file.name}
        editable={!stale && !file.read_only}
        visitId={props.visitId}
        savedPosition={props.savedPosition}
        onDeparture={props.onDeparture}
        onRevealApplied={props.onRevealApplied}
        navigation={props.navigation}
        navigationReveal={props.navigationReveal}
        lineStart={lineStart}
        lineEnd={lineEnd}
        reference={{
          absPath: file.path,
          baseDir: registeredBase,
          editorPath: stale ? undefined : file.path,
        }}
        extensions={editorExtensions}
        className={blameIndex ? 'sf-cm-has-blame' : undefined}
        onDocChange={onDocChange}
        onSave={file.read_only ? undefined : () => onSave()}
        onTargetChange={onTargetChange}
        onActiveLineChange={setActiveLine}
        handleRef={sourceHandleRef}
      />
      {openPopup && (
        <BlamePopover
          commit={openPopup.entry.commit}
          line={openPopup.entry.line}
          origin={openPopup.origin}
          point={openPopup.point}
          fallbackFocus={() => {
            if (a11yTriggerRef.current?.isConnected) {
              a11yTriggerRef.current.focus({ preventScroll: true });
            } else {
              sourceHandleRef.current?.focus();
            }
          }}
          copyNotice={copyNotice}
          onClose={() => setBlamePopup(null)}
        />
      )}
    </>
  );
}

// Displays the applicable preview, raw source, or inspection fallback.
export function FileViewerBody(props: BodyProps) {
  const { file, error, stale, isBrowserOpen, onRetry } = props;
  if (!error || (stale && file))
    return (
      <>
        {stale && !props.externalNotice && (
          <div
            className="sf-html-preview-actions"
            role={props.backgroundFailure ? undefined : 'alert'}
            data-code={error instanceof WebFileApiError ? error.code : undefined}
          >
            {props.backgroundFailure ? (
              <ReadStatus stale label={staleLabel} />
            ) : (
              <span>
                {staleLabel}: {error?.message}
              </span>
            )}
            {!props.frameMounted ? (
              <Button
                size="small"
                className="sf-stable-loading"
                loading={props.retrying}
                disabled={props.retrying}
                onClick={onRetry}
              >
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
    <section
      className="sf-file-card"
      role={props.backgroundFailure ? 'status' : 'alert'}
      data-code={code}
    >
      <h3>{isBrowserOpen && code === 'grant_invalid' ? openFailureTitle : errorTitles[code]}</h3>
      {!props.backgroundFailure && <p>{error.message}</p>}
      {isBrowserOpen ? (
        <Button
          size="small"
          className="sf-stable-loading"
          loading={props.retrying}
          disabled={props.retrying}
          onClick={onRetry}
        >
          {retryLabel}
        </Button>
      ) : code === 'grant_invalid' ? (
        <p>Return to the original conversation and reopen the file link.</p>
      ) : null}
    </section>
  );
}

/** Renders the last authorized file snapshot. */
function FileContent(props: BodyProps) {
  const {
    file,
    generation,
    mediaRevision,
    inspectFrame,
    frameMounted,
    stale,
    isBrowserOpen,
    mode,
    refreshingPreview,
    onDownloadFailure,
    onNavigateFile,
    registeredBase,
    dirty,
    markdownDraftText,
  } = props;
  if (!file)
    return (
      <div className="sf-empty-pad">
        <Spin delay={isBrowserOpen ? previewSpinnerDelay : 0} />
      </div>
    );
  const kind = file.preview_kind;
  const isHtmlPreview = (frameMounted || kind === 'html') && mode === 'preview';

  const isMarkdownPreview = !isHtmlPreview && kind === 'markdown' && mode === 'preview';
  const isSource = !isHtmlPreview && !isMarkdownPreview && showsSource(kind, mode);
  if (isHtmlPreview || isMarkdownPreview || isSource) {
    return (
      <>
        <FileEditorNotices
          {...props}
          showBlamePaused={isSource && props.blamePaused}
          showHtmlUnsaved={isHtmlPreview && dirty}
        />
        {isHtmlPreview && refreshingPreview ? (
          <div className="sf-empty-pad">
            <Spin delay={previewSpinnerDelay} />
          </div>
        ) : isHtmlPreview ? (
          <HtmlPreviewFrame
            file={file}
            generation={generation}
            stale={!!stale}
            inspect={inspectFrame}
          />
        ) : isMarkdownPreview ? (
          <MarkdownPreview
            file={file}
            onPreviewDeparture={props.onPreviewDeparture}
            draftText={dirty ? markdownDraftText : undefined}
            onNavigateFile={onNavigateFile}
            registeredBase={registeredBase}
          />
        ) : null}
        {(isSource || props.sourceMounted) && (
          <div
            className="sf-viewer-hidden-source"
            hidden={!isSource}
            inert={!isSource}
            style={isSource ? { display: 'contents' } : undefined}
          >
            <SourceEditorWithBlame {...props} file={file} />
          </div>
        )}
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
