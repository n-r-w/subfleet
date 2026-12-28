import {
  CompressOutlined,
  ExpandOutlined,
  ExportOutlined,
  FolderOpenOutlined,
  LeftOutlined,
  ReloadOutlined,
  RightOutlined,
} from '@ant-design/icons';
import { type FileDiffMetadata, getSingularPatch, splitWithNewlines } from '@pierre/diffs';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { Segmented, Spin } from 'antd';
import { lazy, Suspense, useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react';
import { ApiError, fetchDiff, fetchDiffContents } from '../../api/client';
import type {
  Diff,
  DiffContentSection,
  DiffContents,
  DiffResult,
  WorkspaceTarget,
} from '../../api/types';
import { type DiffHostNavigation, type DiffSelection, diffViewKey } from '../../state/diffRoute';
import type { ThemeMode } from '../../state/theme';
import { usePreference } from '../../state/usePreference';
import { detachedCheckoutLabel } from '../../utils/format';
import { FileTypeIcon } from '../files/FileTypeIcon';
import { PathCopyMenu } from '../files/PathCopyMenu';
import { ChunkErrorBoundary } from '../ui/ChunkErrorBoundary';
import { WorktreeLabel } from '../ui/EntityIcon';
import { IconButton, ViewHeader } from '../ui/ViewHeader';
import { diffFiles, formatRefLabel, matchesPath } from './changeFiles';
import {
  checkoutReference,
  Layers,
  matchesDiffSelection,
  Problem,
  previews,
  type useCheckout,
} from './useCheckout';
import './changes.css';

/** Loads the interactive renderer independently so its failure leaves navigation usable. */
const FileDiff = lazy(() =>
  import('@pierre/diffs/react').then((module) => ({ default: module.FileDiff })),
);

/** Minimum diff body width for legible split columns. */
const splitMinWidth = 760;
/** Failure and recovery labels for the diff surface. */
const unavailable = 'Checkout or file changed. Return to Changes and select again.';
const outOfDate = 'This comparison is out of date.';
const missingVersion =
  'Unmodified lines are unavailable because the patch version was not returned.';
const mismatchedContent = 'File contents no longer match the patch. Refresh the diff to try again.';
const rendererFailure = 'The diff preview could not be loaded.';
/** Shadow-root styles keep horizontal split scrollbars visible and unobtrusive. */
const scrollbarCSS =
  'pre[data-overflow="scroll"] [data-code] { scrollbar-width: thin; scrollbar-color: #66738180 transparent; }';

/** A parsed patch must not reveal gaps that differ or consume the wrong rows. */
function compatibleContents(metadata: FileDiffMetadata, oldContent: string, newContent: string) {
  // The library's hydration wrapper only special-cases empty text before splitting.
  const oldLines = oldContent ? splitWithNewlines(oldContent) : [];
  const newLines = newContent ? splitWithNewlines(newContent) : [];
  let oldEnd = 0;
  let newEnd = 0;
  // Matching gap lengths do not prove hidden text is unchanged (for example, Git ident filters).
  const gapMatches = (oldStart: number, newStart: number) => {
    const count = oldStart - oldEnd;
    if (count < 0 || count !== newStart - newEnd) return false;
    for (let offset = 0; offset < count; offset++) {
      if (oldLines[oldEnd + offset] !== newLines[newEnd + offset]) return false;
    }
    return true;
  };
  for (const hunk of metadata.hunks) {
    // Zero-length hunk sides identify the boundary *after* the numbered line.
    const oldStart = hunk.deletionStart - (hunk.deletionCount ? 1 : 0);
    const newStart = hunk.additionStart - (hunk.additionCount ? 1 : 0);
    if (!gapMatches(oldStart, newStart)) return false;
    oldEnd = oldStart + hunk.deletionCount;
    newEnd = newStart + hunk.additionCount;
    if (oldEnd > oldLines.length || newEnd > newLines.length) return false;
    for (let i = 0; i < hunk.deletionCount; i++) {
      if (metadata.deletionLines[hunk.deletionLineIndex + i] !== oldLines[oldStart + i])
        return false;
    }
    for (let i = 0; i < hunk.additionCount; i++) {
      if (metadata.additionLines[hunk.additionLineIndex + i] !== newLines[newStart + i])
        return false;
    }
  }
  return gapMatches(oldLines.length, newLines.length);
}

/** A visible section and the layer used to retrieve its full contents. */
interface PatchSection {
  /** Concrete transport section. */ section: DiffContentSection;
  /** Unified patch text. */ patch: string;
  /** Git type changes remain on the plain patch fallback. */ typeChange: boolean;
  /** Distinguishes two sections of the same selected file. */ title?: string;
}

/** Maps wire patch sections in their presentation order. */
function patchSections(diff: Diff, layer: DiffSelection['layer']): PatchSection[] {
  const both = layer === 'local' && !!diff.index && !!diff.worktree;
  const parts: PatchSection[] = [];
  if ((layer === 'local' || layer === 'staged') && diff.index) {
    parts.push({
      section: 'staged',
      patch: diff.index,
      typeChange: diff.file.index.status === 'T',
      title: both ? 'Staged' : undefined,
    });
  }
  if ((layer === 'local' || layer === 'unstaged') && diff.worktree) {
    parts.push({
      section: 'unstaged',
      patch: diff.worktree,
      typeChange: diff.file.worktree.status === 'T',
      title: both ? (diff.file.worktree.status === '?' ? 'Untracked' : 'Unstaged') : undefined,
    });
  }
  if ((layer === 'committed' || layer === 'commit') && diff.committed) {
    parts.push({
      section: layer,
      patch: diff.committed,
      typeChange: diff.committed_layer?.status === 'T',
    });
  }
  return parts;
}

/** Renderer options shared by sections of one patch. */
interface PatchOptions {
  /** Workbench theme. */ theme: ThemeMode;
  /** Effective layout, including automatic narrow fallback. */ style: 'split' | 'unified';
  /** Preference for long lines. */ overflow: 'wrap' | 'scroll';
  /** Lets the renderer fetch before/after text only on demand. */ read?: (
    section: DiffContentSection,
    signal: AbortSignal,
  ) => Promise<DiffContents>;
  /** Provides the file name fallback for missing content labels. */ path: string;
  /** Changes on manual refresh to clear retryable errors. */ refresh: number;
}

/** Owns one section's expansion state; the renderer alone hydrates its metadata. */
function PatchPart({
  part,
  theme,
  style,
  overflow,
  read,
  path,
  refresh,
}: PatchOptions & {
  /** Patch section to render. */ part: PatchSection;
}) {
  const { patch, section, typeChange } = part;
  const metadata = useMemo(() => {
    if (typeChange || !patch.includes('\n@@ ')) return undefined;
    try {
      return getSingularPatch(patch);
    } catch {
      return undefined;
    }
  }, [patch, typeChange]);
  const canExpand = metadata?.type === 'change' || metadata?.type === 'rename-changed';
  const [expandAll, setExpandAll] = useState(false);
  const [collapseKey, setCollapseKey] = useState(0);
  const [failure, setFailure] = useState<{ error: Error; refresh: number }>();
  const inFlight = useRef<AbortController | null>(null);
  const latest = useRef(read);
  useLayoutEffect(() => {
    latest.current = read;
  }, [read]);
  const expandError = failure?.refresh === refresh ? failure.error : undefined;
  const enabled = !!read;
  useLayoutEffect(() => {
    if (!enabled) inFlight.current?.abort();
    return () => inFlight.current?.abort();
  }, [enabled]);
  const loadDiffFiles =
    read && canExpand && !expandError
      ? async (fileDiff: FileDiffMetadata) => {
          const controller = new AbortController();
          inFlight.current = controller;
          try {
            const contents = await read(section, controller.signal);
            if (controller.signal.aborted || !latest.current)
              throw new DOMException('Diff changed', 'AbortError');
            if (
              contents.preview !== 'text' ||
              contents.old_content === undefined ||
              contents.new_content === undefined
            )
              throw Error(contents.diagnostic || 'Full file contents are unavailable.');
            if (!compatibleContents(fileDiff, contents.old_content, contents.new_content))
              throw Error(mismatchedContent);
            return {
              oldFile: { name: contents.old_name ?? path, contents: contents.old_content },
              newFile: { name: contents.new_name ?? path, contents: contents.new_content },
            };
          } catch (reason) {
            if (!controller.signal.aborted) {
              setFailure({ error: asError(reason), refresh });
              setExpandAll(false);
            }
            throw reason;
          } finally {
            if (inFlight.current === controller) inFlight.current = null;
          }
        }
      : undefined;
  return (
    <section>
      {part.title && <h4>{part.title}</h4>}
      {canExpand && read && (
        <button
          type="button"
          className="sf-diff-expand"
          disabled={!!expandError}
          onClick={() => {
            if (expandAll && !metadata.isPartial && !inFlight.current)
              setCollapseKey(collapseKey + 1);
            setExpandAll(!expandAll);
          }}
        >
          {expandAll ? 'Collapse unmodified lines' : 'Expand all unmodified lines'}
        </button>
      )}
      {expandError && <Problem error={expandError} />}
      {metadata ? (
        <Suspense fallback={<Spin />}>
          <FileDiff
            key={collapseKey}
            fileDiff={metadata}
            options={{
              themeType: theme,
              diffStyle: style,
              overflow,
              preferredHighlighter: 'shiki-js',
              disableFileHeader: true,
              expandUnchanged: enabled && expandAll,
              loadDiffFiles,
              unsafeCSS: scrollbarCSS,
            }}
          />
        </Suspense>
      ) : (
        <pre className="sf-plain-text">{patch}</pre>
      )}
    </section>
  );
}

/** Displays a selected patch and its metadata without coupling to Workbench routing. */
export interface DiffViewProps extends DiffHostNavigation {
  /** Checkout owner against which reads are authorized. */ target: WorkspaceTarget;
  /** Live checkout verification and list. */ checkout: ReturnType<typeof useCheckout>;
  /** Color scheme used by the patch renderer. */ theme: ThemeMode;
  /** Changes path filter also applied to paging. */ search?: string;
  /** Checkout is a registered linked worktree. */ linkedRoot?: boolean;
  /** Hidden or covered viewers do not capture keyboard shortcuts. */ exposed?: boolean;
  /** Dismisses a host that offers Close. */ onClose?: () => void;
  /** Indicates that the inspection is already at full width. */ focusExpanded?: boolean;
  /** Whether the host supports changing the inspection width. */ canToggleFocus?: boolean;
  /** Changes the inspection width. */ onToggleFocus?: () => void;
}

/** Identifies explicit access and binding loss responses. */
function accessLost(error: unknown) {
  return error instanceof ApiError && [403, 404, 422].includes(error.status);
}

/** Distinguishes ambiguous stale responses from ordinary read failures. */
function isStale(error: unknown) {
  return error instanceof ApiError && error.status === 409 && error.review?.code === 'stale';
}

/** Normalizes unexpected rejections for the error view. */
function asError(reason: unknown) {
  return reason instanceof Error ? reason : Error(String(reason));
}

/** Resets all presentation and request state on a new selection or checkout. */
export function DiffView(props: DiffViewProps) {
  const { selection, target } = props;
  return selection ? (
    <SelectedDiff key={diffViewKey(target, selection)} {...props} selection={selection} />
  ) : (
    <Problem error={Error(unavailable)} />
  );
}

/** Manages one authorized comparison, retaining its renderer across same-version refreshes. */
function SelectedDiff({
  selection,
  checkout,
  target,
  theme,
  search,
  linkedRoot,
  exposed = true,
  selectDiff,
  onClose,
  onBack,
  onOpenStandalone,
  onShowInFiles,
  focusExpanded,
  canToggleFocus,
  onToggleFocus,
}: DiffViewProps & { /** Stable selected comparison. */ selection: DiffSelection }) {
  const { root, path, layer, base, commit, baseDir, uncommitted } = selection;
  const identity = diffViewKey(target, selection);
  const client = useQueryClient();
  const { refetch, data, error: checkoutError, isPlaceholderData, dataUpdatedAt } = checkout;
  const confirmed = !isPlaceholderData && data?.root === root && !data.restricted && !checkoutError;
  const available = confirmed ? diffFiles(data, uncommitted, layer, commit) : [];
  const selectedFile = (file: (typeof available)[number]) =>
    matchesDiffSelection(selection, root, file.path, file);
  const present = available.some(selectedFile);
  const files = search ? available.filter((file) => matchesPath(file.path, search)) : available;
  const index = files.findIndex(selectedFile);
  const [retained, setRetained] = useState<DiffResult>();
  const [contentLoss, setContentLoss] = useState<Error>();
  const [contentStale, setContentStale] = useState(false);
  const [refresh, setRefresh] = useState(0);
  const [binding, setBinding] = useState<'checking' | 'valid' | 'lost'>();
  const queryKey = ['diff', identity, dataUpdatedAt];
  const bindingMismatch = !!data && !isPlaceholderData && data.root !== root;
  const patch = useQuery({
    queryKey,
    queryFn: async ({ signal }) => {
      const scope = layer === 'local' && !base && !commit ? undefined : { layer, base, commit };
      const first = await fetchDiff(target, root, path, scope, signal);
      return first.version ? first : fetchDiff(target, root, path, scope, signal);
    },
    enabled: confirmed && present && !contentLoss && !contentStale && binding !== 'checking',
    gcTime: 0,
    retry: false,
  });
  const directLoss =
    (accessLost(checkoutError) && checkoutError) ||
    (accessLost(patch.error) && patch.error) ||
    contentLoss ||
    (data?.restricted ? Error(unavailable) : undefined);
  const needsBindingCheck =
    !!retained && !directLoss && (bindingMismatch || contentStale || isStale(patch.error));
  const checking = binding === 'checking' || (needsBindingCheck && !binding);
  const lost = directLoss || (binding === 'lost' ? Error(unavailable) : undefined);
  useEffect(() => {
    if (!needsBindingCheck || binding) return;
    setBinding('checking');
    // One recheck per ambiguous incident; a repeated stale response must not loop.
    void refetch().then((result) => {
      setBinding(
        result.isSuccess &&
          !result.isPlaceholderData &&
          result.data.root === root &&
          !result.data.restricted
          ? 'valid'
          : 'lost',
      );
    });
  }, [binding, needsBindingCheck, refetch, root]);
  useEffect(() => {
    if (patch.isSuccess && !contentStale && !checking && binding === 'valid') setBinding(undefined);
  }, [binding, checking, contentStale, patch.isSuccess]);
  const purged = !!lost;
  useEffect(() => {
    if (purged) {
      setRetained(undefined);
      void client.cancelQueries({ queryKey: ['diff', identity] });
    } else if (patch.data && !checking) {
      setRetained((last) =>
        last?.version && last.version === patch.data.version ? last : patch.data,
      );
    }
  }, [checking, client, identity, patch.data, purged]);
  // Keep the existing object and React subtree when only the checkout timestamp changed.
  const result =
    retained?.version && retained.version === patch.data?.version
      ? retained
      : (patch.data ?? retained);
  const historyError =
    (layer === 'committed' || layer === 'commit') && data?.git_state?.history_error;
  const vanished = !!retained && confirmed && !present && !historyError;
  const live = confirmed && present && !patch.error && !lost && !checking;
  const pending =
    checking ||
    (!result &&
      !checkoutError &&
      !patch.error &&
      !bindingMismatch &&
      (!data || isPlaceholderData || (present && patch.isFetching)));
  const problem =
    lost ||
    checkoutError ||
    (vanished || pending
      ? undefined
      : (patch.error ??
        (historyError ? Error(historyError) : !live ? Error(unavailable) : undefined)));
  const reference =
    confirmed && (present || !!result) && !lost && !checking
      ? checkoutReference(data.root, path, baseDir)
      : undefined;
  const branch = reference && data ? data.branch || detachedCheckoutLabel : undefined;
  const body = useRef<HTMLDivElement>(null);
  const focus = useRef<HTMLElement>(null);
  const [narrowPane, setNarrowPane] = useState(false);
  const [style, setStyle] = usePreference('subfleet:diff-style', 'split', 'unified');
  const [overflow, setOverflow] = usePreference('subfleet:diff-wrap', 'wrap', 'scroll');
  useLayoutEffect(() => {
    focus.current?.focus({ preventScroll: true });
    if (!body.current || typeof ResizeObserver === 'undefined') return;
    const observer = new ResizeObserver(([entry]) => {
      const width = entry?.contentRect.width ?? 0;
      setNarrowPane(width > 0 && width < splitMinWidth);
    });
    observer.observe(body.current);
    return () => observer.disconnect();
  }, []);
  const stepping = exposed && live && index >= 0;
  const page = (offset: number) => {
    const file = files[index + offset];
    if (stepping && file) selectDiff(root, file.path, file);
  };
  useEffect(() => {
    if (!stepping) return;
    const onKeyDown = (event: KeyboardEvent) => {
      if (
        (event.key !== '[' && event.key !== ']') ||
        event.defaultPrevented ||
        event.metaKey ||
        event.ctrlKey ||
        event.altKey ||
        event.shiftKey
      )
        return;
      if (
        event
          .composedPath()
          .some(
            (part) =>
              part instanceof Element &&
              part.closest(
                'input, textarea, select, [contenteditable]:not([contenteditable="false"]), .sf-terminal-viewport, [role="menu"], [role="dialog"]',
              ),
          )
      )
        return;
      const file = files[index + (event.key === '[' ? -1 : 1)];
      if (!file) return;
      event.preventDefault();
      selectDiff(root, file.path, file);
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [stepping, files, index, root, selectDiff]);
  const resolvedBase = data?.committed?.base_ref;
  const heading =
    layer === 'staged'
      ? 'Staged'
      : layer === 'unstaged'
        ? 'Unstaged'
        : layer === 'committed'
          ? resolvedBase
            ? `Committed (${formatRefLabel(resolvedBase)})`
            : 'Committed'
          : layer === 'commit' && data?.selected_commit
            ? `${data.selected_commit.short_oid} ${data.selected_commit.subject}`
            : undefined;
  const read =
    live && !contentStale && result?.version
      ? async (section: DiffContentSection, signal: AbortSignal) => {
          try {
            return await fetchDiffContents(
              target,
              root,
              path,
              { layer, section, base, commit },
              result.version,
              signal,
            );
          } catch (reason) {
            if (!signal.aborted) {
              if (accessLost(reason)) setContentLoss(asError(reason));
              else if (isStale(reason)) setContentStale(true);
            }
            throw reason;
          }
        }
      : undefined;
  const slash = path.lastIndexOf('/') + 1;
  return (
    <section className="sf-diff" aria-label="Diff" tabIndex={-1} ref={focus}>
      <ViewHeader
        className="sf-diff-head"
        onClose={onClose}
        onBack={onBack}
        heading={
          <>
            <FileTypeIcon kind="file" name={path.slice(slash)} size={16} />
            <strong title={reference?.absPath ?? path}>
              {!!slash && <span className="sf-diff-directory">{path.slice(0, slash)}</span>}
              <span className="sf-diff-filename">{path.slice(slash)}</span>
            </strong>
            {reference && <PathCopyMenu {...reference} />}
          </>
        }
        tools={
          <>
            <IconButton
              disabled={!stepping || index === 0}
              label="Previous file"
              icon={<LeftOutlined />}
              onClick={() => page(-1)}
            />
            {live && index >= 0 && (
              <span className="sf-diff-count">
                {index + 1}/{files.length}
              </span>
            )}
            <IconButton
              disabled={!stepping || index === files.length - 1}
              label="Next file"
              icon={<RightOutlined />}
              onClick={() => page(1)}
            />
            {canToggleFocus && onToggleFocus && (
              <IconButton
                icon={focusExpanded ? <CompressOutlined /> : <ExpandOutlined />}
                label={focusExpanded ? 'Restore width' : 'Expand to full width'}
                onClick={onToggleFocus}
              />
            )}
            {onOpenStandalone && (
              <IconButton
                icon={<ExportOutlined />}
                label="Open in new tab"
                onClick={onOpenStandalone}
              />
            )}
            {onShowInFiles && reference && (
              <IconButton
                icon={<FolderOpenOutlined />}
                label="Show in Files"
                onClick={() => onShowInFiles(path)}
              />
            )}
            <IconButton
              icon={<ReloadOutlined />}
              loading={checkout.isFetching || patch.isFetching}
              aria-busy={checkout.isFetching || patch.isFetching}
              label="Refresh diff"
              onClick={() => {
                setContentLoss(undefined);
                setContentStale(false);
                setBinding(undefined);
                setRefresh((value) => value + 1);
                void refetch();
              }}
            />
          </>
        }
      />
      <div className="sf-scroll sf-diff-body" ref={body}>
        {pending && <Spin />}
        {!pending && problem && <Problem error={problem} />}
        {!lost && result && (
          <div hidden={pending || !!problem}>
            {vanished && <div role="alert">{outOfDate}</div>}
            <div className="sf-diff-meta-bar">
              {heading && <h4 title={resolvedBase}>{heading}</h4>}
              {result.diff.file.original && <span>From {result.diff.file.original}</span>}
              <Layers
                file={result.diff.file}
                layer={layer}
                committed={result.diff.committed_layer}
              />
              {branch && (
                <span className="sf-pill sf-diff-checkout" title={branch}>
                  {linkedRoot || (target.kind === 'task' && target.sessionId) ? (
                    <WorktreeLabel>{branch}</WorktreeLabel>
                  ) : (
                    branch
                  )}
                </span>
              )}
            </div>
            {result.diff.file.diagnostic && <div role="alert">{result.diff.file.diagnostic}</div>}
            {result.diff.file.preview !== 'text' ? (
              <p>Preview unavailable: {previews[result.diff.file.preview].toLowerCase()}</p>
            ) : (
              <>
                <div className="sf-diff-options">
                  {!narrowPane && (
                    <Segmented
                      size="small"
                      aria-label="Diff layout"
                      value={style}
                      onChange={setStyle}
                      options={[
                        { label: 'Split', value: 'split' },
                        { label: 'Unified', value: 'unified' },
                      ]}
                    />
                  )}
                  <button
                    type="button"
                    aria-pressed={overflow === 'wrap'}
                    onClick={() => setOverflow(overflow === 'wrap' ? 'scroll' : 'wrap')}
                  >
                    Word wrap
                  </button>
                </div>
                {!result.version && <div role="alert">{missingVersion}</div>}
                <ChunkErrorBoundary errorTitle={rendererFailure}>
                  {patchSections(result.diff, layer).map((part) => (
                    <PatchPart
                      key={JSON.stringify([part.section, result.version])}
                      part={part}
                      theme={theme}
                      style={narrowPane ? 'unified' : style}
                      overflow={overflow}
                      read={read}
                      path={path}
                      refresh={refresh}
                    />
                  ))}
                </ChunkErrorBoundary>
              </>
            )}
          </div>
        )}
      </div>
    </section>
  );
}
