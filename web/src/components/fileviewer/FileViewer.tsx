import { CopyOutlined } from '@ant-design/icons';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { useId, useLayoutEffect, useRef, useState } from 'react';
import { useLocation } from 'react-router';
import {
  buildFileContentUrl,
  fetchWebFile,
  openBrowserFile,
  WebFileApiError,
} from '../../api/client';
import { type WebFileResponse, type WorkspaceTarget, workspaceTargetKey } from '../../api/types';
import type { FileTarget } from '../../state/sourceFiles';
import { useReferenceActions } from '../files/ReferenceActions';
import type { LineRange } from './CodeViewer';
import { FileViewerBody, showsSource } from './FileViewerBody';
import {
  FileViewerHeader,
  type PreviewMode,
  startNativeDownload,
  type ViewerPresentation,
} from './FileViewerHeader';
import { countSourceLines, sourceExcerpt } from './highlight';

/** Menu copy and confirmation labels for complete selected lines. */
const lineCopyLabels = {
  action: 'Copy contents',
  single: 'Copied selected line',
  multiple: 'Copied selected lines',
} as const;

/** Identifies a browser open whose POST response is already a complete inspection. */
export interface BrowserRequest {
  /** Owner to which the server grants this file. */
  target: WorkspaceTarget;
  /** Path resolution rules. */
  scope: 'project' | 'host';
  /** Navigation path as supplied by the browser. */
  path: string;
  /** Distinct identity for each explicit open. */
  requestId: number;
}

/** An inspection comes from a browser open or a granted token. */
type ViewerSource =
  | {
      browserRequest: BrowserRequest;
      token?: never;
      lineStart?: never;
      lineEnd?: never;
    }
  | (FileTarget & { browserRequest?: never });

/** Navigation and path-copy context shared across viewer surfaces. */
type ViewerProps = ViewerSource & {
  /** Saved Markdown reading offsets. */
  positions: Map<string, number>;
  /** Distinguishes a viewer page from a preview embedded in the Workbench. */
  presentation: ViewerPresentation;
  /** Independent position identity for this preview stack entry. */
  scrollKey?: string;
  /** Checkout directory enabling relative-path copy controls. */
  registeredBase?: string;
  /** Reports the loaded absolute path for Files row highlighting. */
  onLoadedPath?: (path?: string) => void;
  /** Dismisses a nested inspection stack. */
  onClose?: () => void;
  /** Returns to the preceding file or parent view. */
  onBack?: () => void;
  /** Whether the center stage occupies the full workspace. */
  focusExpanded?: boolean;
  /** Whether the host offers full-width inspection. */
  canToggleFocus?: boolean;
  /** Changes the center-stage width. */
  onToggleFocus?: () => void;
  onNavigateFile: (target: FileTarget) => void;
  recoverGrant?: (signal: AbortSignal) => Promise<string | undefined>;
};

/** Selection and locator dismissal state bound to the currently inspected document. */
interface SourceSelection {
  /** The current successful inspection, if any. */
  file?: WebFileResponse;
  /** Range chosen for the current document. */
  range?: LineRange;
  /** True after the operator explicitly cleared the active range or incoming locator. */
  dismissed?: boolean;
}

/** Converts an incoming locator to an initial range only for real source lines. */
function initialSourceRange(
  file: WebFileResponse,
  mode: PreviewMode,
  start?: number,
  end?: number,
): LineRange | undefined {
  if (!start || start < 1 || !showsSource(file.preview_kind, mode)) return undefined;
  const count = countSourceLines(file.text ?? '');
  if (start > count) return undefined;
  return { start, end: Math.min(end ?? start, count) };
}

// Coordinates inspection, source selection, and download recovery for one file reference.
export function FileViewer({
  token = '',
  positions,
  lineStart,
  lineEnd,
  presentation,
  browserRequest,
  scrollKey,
  registeredBase,
  onLoadedPath,
  onClose,
  onBack,
  focusExpanded,
  canToggleFocus,
  onToggleFocus,
  onNavigateFile,
  recoverGrant,
}: ViewerProps) {
  const [selection, setSelection] = useState<SourceSelection>();
  const [mode, setMode] = useState<PreviewMode>(lineStart ? 'raw' : 'preview');
  const [refreshingPreview, setRefreshingPreview] = useState(false);
  const [scrollNonce, setScrollNonce] = useState(0);
  const queryClient = useQueryClient();
  const isBrowserOpen = !!browserRequest;
  const queryKey = browserRequest
    ? ([
        'browserFile',
        workspaceTargetKey(browserRequest.target),
        browserRequest.requestId,
      ] as const)
    : (['webFile', token] as const);
  // A transient failure of the replacement grant must not restart the entire recovery.
  const triedRecovery = useRef(false);
  const { data, error, refetch } = useQuery({
    queryKey,
    gcTime: 0,
    refetchOnWindowFocus: isBrowserOpen ? false : undefined,
    networkMode: 'always',
    retry: (count, error) =>
      count < 1 &&
      !triedRecovery.current &&
      !(error instanceof WebFileApiError && [400, 403, 404, 422].includes(error.status)),
    queryFn: async ({ signal, client, queryKey }) => {
      // Reinspect browser opens through the same POST, including after a failed download probe.
      if (browserRequest)
        return openBrowserFile(
          browserRequest.target,
          { scope: browserRequest.scope, path: browserRequest.path },
          signal,
        );
      const resetRecovery = () => {
        triedRecovery.current = false;
      };
      try {
        let inspected: WebFileResponse;
        try {
          // After Drawer recovery the displayed file may use a replacement grant.
          const current = client.getQueryData<WebFileResponse>(queryKey);
          inspected = await fetchWebFile(current?.token ?? token, signal);
        } catch (error) {
          if (
            signal.aborted ||
            !recoverGrant ||
            triedRecovery.current ||
            !(error instanceof WebFileApiError) ||
            error.code !== 'grant_invalid'
          )
            throw error;
          // Keep the query pending across the renewal: never publish the first invalid grant.
          triedRecovery.current = true;
          // Cancellation must restore the attempt before a new inspection can start.
          signal.addEventListener('abort', resetRecovery, { once: true });
          const refreshed = await recoverGrant(signal);
          if (!refreshed || signal.aborted) throw error;
          inspected = await fetchWebFile(refreshed, signal);
        }
        signal.throwIfAborted();
        resetRecovery();
        return inspected;
      } finally {
        signal.removeEventListener('abort', resetRecovery);
      }
    },
  });
  const location = useLocation();
  const key = scrollKey ?? location.key;
  const inspected = error ? undefined : data;
  let selectedRange = selection?.range;
  let locatorDismissed = selection?.dismissed ?? false;
  if (inspected !== selection?.file || (error && !selection)) {
    // Reconcile before rendering actions: token renewal alone does not change the document.
    const previous = selection?.file;
    if (!selection && inspected) {
      selectedRange = initialSourceRange(inspected, mode, lineStart, lineEnd);
      locatorDismissed = false;
    } else if (
      !inspected ||
      previous?.path !== inspected.path ||
      previous.preview_kind !== inspected.preview_kind ||
      previous.text !== inspected.text
    ) {
      selectedRange = undefined;
      if (!inspected || previous?.path !== inspected.path) locatorDismissed = false;
    }
    setSelection({ file: inspected, range: selectedRange, dismissed: locatorDismissed });
  }
  const setSelectedRange = (range?: LineRange) =>
    setSelection({ file: inspected, range, dismissed: range === undefined });
  const clearSelection = () => setSelection({ file: inspected, range: undefined, dismissed: true });

  const loaded = refreshingPreview ? undefined : inspected;
  const loadedPath = loaded?.path;
  const copyNotice = useId();
  const lineRange = loaded && showsSource(loaded.preview_kind, mode) ? selectedRange : undefined;
  const { items, copyValue, manualDialog } = useReferenceActions(
    { absPath: lineRange ? loadedPath : undefined, baseDir: registeredBase, lineRange },
    copyNotice,
  );
  const source = loaded?.text;
  if (lineRange && source) {
    items.push(
      { type: 'divider' },
      {
        key: 'copy-contents',
        icon: <CopyOutlined aria-hidden />,
        label: lineCopyLabels.action,
        onClick: ({ domEvent }) => {
          domEvent.stopPropagation();
          const notice =
            lineRange.start === lineRange.end ? lineCopyLabels.single : lineCopyLabels.multiple;
          void copyValue(sourceExcerpt(source, lineRange), notice);
        },
      },
    );
  }
  useLayoutEffect(() => {
    onLoadedPath?.(loadedPath);
  }, [loadedPath, onLoadedPath]);
  const body = useRef<HTMLDivElement>(null);
  const preview = !error && data?.preview_kind === 'markdown' && mode === 'preview';
  const showFrame =
    !error && !refreshingPreview && data?.preview_kind === 'html' && mode === 'preview';
  useLayoutEffect(() => {
    const element = body.current;
    if (!element || !preview) return;
    element.scrollTop = positions.get(key) ?? 0;
    return () => {
      positions.set(key, element.scrollTop);
    };
  }, [key, positions, preview]);

  const viewer = useRef<HTMLDivElement>(null);
  const pendingDownload = useRef(false);
  const previewRefresh = useRef(0);
  async function recoverDownload() {
    if (!viewer.current || pendingDownload.current) return;
    pendingDownload.current = true;
    try {
      // A failed refetch can retain stale data. Only resume a successful inspection.
      const result = await refetch({ cancelRefetch: false });
      if (viewer.current && result.isSuccess)
        startNativeDownload(buildFileContentUrl(result.data.token, true));
    } finally {
      pendingDownload.current = false;
    }
  }

  function showRaw() {
    previewRefresh.current += 1;
    setMode('raw');
    setRefreshingPreview(false);
    // Cancelling would revert the shared inspection to an expired token during download recovery.
    if (refreshingPreview && !pendingDownload.current)
      void queryClient.cancelQueries({ queryKey, exact: true });
  }

  async function changeMode(next: PreviewMode) {
    if (next === 'raw') {
      showRaw();
      return;
    }
    // Clear interactive selection when switching to rendered Preview, while retaining an undismissed link jump locator.
    setSelection((old) => ({ file: inspected, range: undefined, dismissed: old?.dismissed }));
    setMode(next);
    if (data?.preview_kind !== 'html') return;

    // Mount a fresh iframe only after inspection reconciles the file and its grant.
    const refreshId = ++previewRefresh.current;
    setRefreshingPreview(true);
    try {
      await refetch({ cancelRefetch: false });
    } finally {
      if (previewRefresh.current === refreshId) setRefreshingPreview(false);
    }
  }

  const jump = () => {
    showRaw();
    if (!selectedRange && inspected && lineStart && !locatorDismissed) {
      const restored = initialSourceRange(inspected, 'raw', lineStart, lineEnd);
      if (restored) setSelection({ file: inspected, range: restored, dismissed: false });
    }
    setScrollNonce((value) => value + 1);
  };

  // Expose active selection when present, or the incoming link locator until dismissed.
  const activeStart = selectedRange?.start ?? (!locatorDismissed ? lineStart : undefined);
  const activeEnd = selectedRange
    ? selectedRange.end !== selectedRange.start
      ? selectedRange.end
      : undefined
    : !locatorDismissed
      ? lineEnd
      : undefined;
  const targetStart = selectedRange?.start ?? (!locatorDismissed ? lineStart : undefined);
  const targetEnd = selectedRange?.end ?? (!locatorDismissed ? lineEnd : undefined);

  return (
    <div ref={viewer} className="sf-viewer">
      {manualDialog}
      <FileViewerHeader
        copyNotice={copyNotice}
        file={inspected}
        onDownloadFailure={recoverDownload}
        error={error instanceof WebFileApiError ? error : undefined}
        lineStart={activeStart}
        lineEnd={activeEnd}
        selectedRange={lineRange}
        presentation={presentation}
        registeredBase={registeredBase}
        mode={mode}
        onModeChange={changeMode}
        onJump={jump}
        onClearSelection={activeStart ? clearSelection : undefined}
        onClose={onClose}
        onBack={onBack}
        focusExpanded={focusExpanded}
        canToggleFocus={canToggleFocus}
        onToggleFocus={onToggleFocus}
      />
      <div
        ref={body}
        className={showFrame ? 'sf-viewer-body sf-viewer-body-frame' : 'sf-viewer-body'}
      >
        <FileViewerBody
          file={data}
          registeredBase={registeredBase}
          onDownloadFailure={recoverDownload}
          error={error}
          isBrowserOpen={isBrowserOpen}
          onRetry={() => void refetch()}
          selectedRange={lineRange}
          lineActions={items.length ? items : undefined}
          highlightLocator={!locatorDismissed && !lineRange}
          onSelectRange={setSelectedRange}
          mode={mode}
          refreshingPreview={refreshingPreview}
          lineStart={targetStart}
          lineEnd={targetEnd}
          scrollNonce={scrollNonce}
          onNavigateFile={onNavigateFile}
        />
      </div>
    </div>
  );
}
