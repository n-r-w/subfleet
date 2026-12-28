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
import {
  lazy,
  type ReactNode,
  Suspense,
  useCallback,
  useEffect,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
} from 'react';
import { ApiError, fetchDiff, fetchDiffContents } from '../../api/client';
import type {
  Changes,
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
/** Labels for the file-level display controls. */
const displayLabels = {
  wrap: 'Word wrap',
  wrapOn: 'Word wrap: on (switch to scroll)',
  wrapOff: 'Word wrap: off (switch to wrap)',
  expand: 'Expand all unmodified lines',
  collapse: 'Collapse unmodified lines',
};
/** Distinguishes wrapping from text alignment in the display toolbar. */
const wrapIcon = (
  <svg
    aria-hidden="true"
    width="14"
    height="14"
    viewBox="0 0 16 16"
    fill="none"
    stroke="currentColor"
    strokeWidth="1.45"
    strokeLinecap="round"
    strokeLinejoin="round"
  >
    <path d="M2.5 4h11m-11 4h8.2a2.2 2.2 0 0 1 0 4.4H8.5m-6 0H6m4.1-1.6-1.9 1.6 1.9 1.6" />
  </svg>
);

/** Arrows toggle between revealing and folding unchanged lines. */
function contextIcon(expanded: boolean) {
  return (
    <svg
      aria-hidden="true"
      width="14"
      height="14"
      viewBox="0 0 16 16"
      fill="none"
      stroke="currentColor"
      strokeWidth="1.45"
      strokeLinecap="round"
      strokeLinejoin="round"
    >
      <path
        d={
          expanded
            ? 'M8 6.4v-4m-2.3 1.8L8 6.4l2.3-2.2M8 9.6v4m-2.3-1.8L8 9.6l2.3 2.2M2.5 8h11'
            : 'M8 2.2v4M5.7 4.4 8 2.2l2.3 2.2M8 13.8v-4m-2.3 1.8L8 13.8l2.3-2.2M2.5 8h11'
        }
      />
    </svg>
  );
}

/** Shadow-root styles align the dark canvas and make horizontal scroll affordances persistent. */
const rendererCSS = `
  :host {
    --diffs-dark-bg: var(--sf-bg);
    --diffs-scrollbar-gutter-override: 7px;
    --sf-diff-scroll-thumb: color-mix(in srgb, var(--sf-text-muted) 72%, var(--sf-bg));
    --sf-diff-scroll-track: color-mix(in srgb, var(--sf-text-muted) 15%, var(--sf-bg));
  }
  [data-overflow="scroll"] > [data-code] {
    scrollbar-width: thin;
    scrollbar-color: var(--sf-diff-scroll-thumb) var(--sf-diff-scroll-track);
  }
  @supports selector(::-webkit-scrollbar) {
    [data-overflow="scroll"] > [data-code] { scrollbar-width: auto; scrollbar-color: auto; }
    [data-overflow="scroll"] > [data-code]::-webkit-scrollbar { height: 7px; }
    [data-overflow="scroll"] > [data-code]::-webkit-scrollbar-track { background: var(--sf-diff-scroll-track); }
    [data-overflow="scroll"] > [data-code]::-webkit-scrollbar-thumb {
      background: var(--sf-diff-scroll-thumb);
      border: 0;
      border-radius: 4px;
    }
  }
`;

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
  /** Distinguishes two sections of the same selected file. */ title?: string;
  /** Renderer metadata; unparseable patches remain on the plain-text fallback. */ metadata?: FileDiffMetadata;
  /** Whether the renderer supports full content for this section. */ expandable: boolean;
}

/** Parses a section once while keeping Git type changes on the plain patch fallback. */
function patchSection(
  section: DiffContentSection,
  patch: string,
  typeChange: boolean,
  title?: string,
): PatchSection {
  let metadata: FileDiffMetadata | undefined;
  if (!typeChange && patch.includes('\n@@ ')) {
    try {
      metadata = getSingularPatch(patch);
    } catch {
      // A malformed patch still has a readable plain-text representation.
    }
  }
  return {
    section,
    patch,
    title,
    metadata,
    expandable: metadata?.type === 'change' || metadata?.type === 'rename-changed',
  };
}

/** Maps wire patch sections in their presentation order. */
function patchSections(diff: Diff, layer: DiffSelection['layer']): PatchSection[] {
  const both = layer === 'local' && !!diff.index && !!diff.worktree;
  const parts: PatchSection[] = [];
  if ((layer === 'local' || layer === 'staged') && diff.index) {
    parts.push(
      patchSection(
        'staged',
        diff.index,
        diff.file.index.status === 'T',
        both ? 'Staged' : undefined,
      ),
    );
  }
  if ((layer === 'local' || layer === 'unstaged') && diff.worktree) {
    parts.push(
      patchSection(
        'unstaged',
        diff.worktree,
        diff.file.worktree.status === 'T',
        both ? (diff.file.worktree.status === '?' ? 'Untracked' : 'Unstaged') : undefined,
      ),
    );
  }
  if ((layer === 'committed' || layer === 'commit') && diff.committed) {
    parts.push(patchSection(layer, diff.committed, diff.committed_layer?.status === 'T'));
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
  /** Whether the file-wide toggle requests full context. */ expandAll: boolean;
  /** Revision of the last file-wide collapse, which clears prior separator expansions. */ collapse: number;
  /** Accounts for the start or end of one section's initial hydration. */ onHydrationChange: (
    delta: 1 | -1,
  ) => void;
  /** Clears file-wide expansion when its only eligible section fails. */ onSoleExpansionFailure?: () => void;
}

/** Owns one section's contents read; the renderer alone hydrates its metadata. */
function PatchPart({
  part,
  theme,
  style,
  overflow,
  read,
  path,
  refresh,
  expandAll,
  collapse,
  onHydrationChange,
  onSoleExpansionFailure,
}: PatchOptions & {
  /** Patch section to render. */ part: PatchSection;
}) {
  const { patch, section, metadata, expandable } = part;
  const [collapseKey, setCollapseKey] = useState(collapse);
  useLayoutEffect(() => {
    // Hydrated metadata survives the remount, but the renderer's incremental map does not.
    if (metadata && !metadata.isPartial) setCollapseKey(collapse);
  }, [collapse, metadata]);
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
    read && expandable && !expandError
      ? async (fileDiff: FileDiffMetadata) => {
          const controller = new AbortController();
          inFlight.current = controller;
          const settle = () => {
            if (inFlight.current !== controller) return;
            inFlight.current = null;
            onHydrationChange(-1);
          };
          onHydrationChange(1);
          controller.signal.addEventListener('abort', settle, { once: true });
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
              onSoleExpansionFailure?.();
            }
            throw reason;
          } finally {
            settle();
          }
        }
      : undefined;
  return (
    <section>
      {part.title && <h4>{part.title}</h4>}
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
              expandUnchanged: enabled && expandable && expandAll && !expandError,
              loadDiffFiles,
              unsafeCSS: rendererCSS,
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
  /** Optional standalone control to show or hide its Changes sidebar. */ changesToggle?: ReactNode;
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
  changesToggle,
}: DiffViewProps & { /** Stable selected comparison. */ selection: DiffSelection }) {
  const { root, path, layer, commit, baseDir, uncommitted } = selection;
  // The standalone URL also carries the list base, which is not an input to local patches.
  const base = layer === 'committed' ? selection.base : undefined;
  const identity = diffViewKey(target, selection);
  const client = useQueryClient();
  const { refetch, data, error: checkoutError, isPlaceholderData, dataUpdatedAt } = checkout;
  const confirmed = !isPlaceholderData && data?.root === root && !checkoutError;
  const listedFiles = useCallback(
    (data: Changes) => diffFiles(data, uncommitted, layer, commit),
    [uncommitted, layer, commit],
  );
  const available = confirmed ? listedFiles(data) : [];
  const selectedFile = useCallback(
    (file: (typeof available)[number]) => matchesDiffSelection(selection, root, file.path, file),
    [selection, root],
  );
  const present = available.some(selectedFile);
  const files = search ? available.filter((file) => matchesPath(file.path, search)) : available;
  const index = files.findIndex(selectedFile);
  const [retained, setRetained] = useState<DiffResult>();
  const [contentLoss, setContentLoss] = useState<Error>();
  const [verifiedAt, setVerifiedAt] = useState<number>();
  const [contentStale, setContentStale] = useState(false);
  const [refresh, setRefresh] = useState(0);
  const [binding, setBinding] = useState<'checking' | 'valid' | 'lost'>();
  const [expansion, setExpansion] = useState<{
    version: string;
    expanded: boolean;
    collapse: number;
  }>();
  const [hydrating, setHydrating] = useState(0);
  const changeHydrating = useCallback(
    (delta: 1 | -1) => setHydrating((count) => count + delta),
    [],
  );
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
    (confirmed && data.restricted && !present ? Error(unavailable) : undefined);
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
          (!result.data.restricted || listedFiles(result.data).some(selectedFile))
          ? 'valid'
          : 'lost',
      );
    });
  }, [binding, needsBindingCheck, refetch, root, listedFiles, selectedFile]);
  useEffect(() => {
    if (patch.isSuccess && !contentStale && !checking && binding === 'valid') setBinding(undefined);
  }, [binding, checking, contentStale, patch.isSuccess]);
  const purged = !!lost;
  useEffect(() => {
    if (purged) {
      setRetained(undefined);
      setExpansion(undefined);
      void client.cancelQueries({ queryKey: ['diff', identity] });
    } else if (patch.data && !checking) {
      setRetained((last) =>
        last?.version && last.version === patch.data.version ? last : patch.data,
      );
    }
  }, [checking, client, identity, patch.data, purged]);
  useEffect(() => {
    // Contents denial invalidates even a successful query. Eviction must not refetch it.
    if (contentLoss) client.removeQueries({ queryKey: ['diff', identity] });
  }, [client, contentLoss, identity]);
  useEffect(() => {
    // Wait for the observer to publish the fresh checkout before enabling its patch key.
    if (verifiedAt === undefined || dataUpdatedAt < verifiedAt || checkout.isFetching) return;
    setVerifiedAt(undefined);
    if (confirmed) setContentLoss(undefined);
  }, [checkout.isFetching, confirmed, dataUpdatedAt, verifiedAt]);
  // Keep the existing object and React subtree when only the checkout timestamp changed.
  const result =
    retained?.version && retained.version === patch.data?.version
      ? retained
      : (patch.data ?? retained);
  const parts = useMemo(
    () => (result?.diff.file.preview === 'text' ? patchSections(result.diff, layer) : []),
    [result, layer],
  );
  const expandableParts = parts.filter((part) => part.expandable).length;
  const intent = expansion?.version === result?.version ? expansion : undefined;
  const expandAll = intent?.expanded ?? false;
  const historyError =
    !present && (layer === 'committed' || layer === 'commit') && data?.git_state?.history_error;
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
  const refreshDiff = async () => {
    setContentStale(false);
    setBinding(undefined);
    setRefresh((value) => value + 1);
    const fresh = await refetch();
    if (contentLoss && fresh.isSuccess && !fresh.isPlaceholderData && fresh.data.root === root)
      setVerifiedAt(fresh.dataUpdatedAt);
  };
  const slash = path.lastIndexOf('/') + 1;
  return (
    <section className="sf-diff" aria-label="Diff" tabIndex={-1} ref={focus}>
      <ViewHeader
        className="sf-diff-head"
        onClose={onClose}
        onBack={onBack}
        lifecycle={changesToggle || undefined}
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
            {parts.length > 0 && !lost && (
              <>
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
                <IconButton
                  icon={wrapIcon}
                  label={displayLabels.wrap}
                  title={overflow === 'wrap' ? displayLabels.wrapOn : displayLabels.wrapOff}
                  aria-pressed={overflow === 'wrap'}
                  onClick={() => setOverflow(overflow === 'wrap' ? 'scroll' : 'wrap')}
                />
                {!!read && !!expandableParts && (
                  <IconButton
                    icon={contextIcon(expandAll)}
                    label={expandAll ? displayLabels.collapse : displayLabels.expand}
                    aria-pressed={expandAll}
                    disabled={hydrating > 0}
                    onClick={() => {
                      if (!result?.version) return;
                      setExpansion({
                        version: result.version,
                        expanded: !expandAll,
                        collapse: (intent?.collapse ?? 0) + Number(expandAll),
                      });
                    }}
                  />
                )}
                <span className="sf-view-header-divider" aria-hidden="true" />
              </>
            )}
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
            <IconButton
              icon={<ReloadOutlined />}
              loading={checkout.isFetching || patch.isFetching}
              aria-busy={checkout.isFetching || patch.isFetching}
              label="Refresh diff"
              onClick={() => void refreshDiff()}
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
                {!result.version && <div role="alert">{missingVersion}</div>}
                <ChunkErrorBoundary errorTitle={rendererFailure}>
                  {parts.map((part) => (
                    <PatchPart
                      key={JSON.stringify([part.section, result.version])}
                      part={part}
                      theme={theme}
                      style={narrowPane ? 'unified' : style}
                      overflow={overflow}
                      read={read}
                      path={path}
                      refresh={refresh}
                      expandAll={expandAll}
                      collapse={intent?.collapse ?? 0}
                      onHydrationChange={changeHydrating}
                      onSoleExpansionFailure={
                        expandableParts === 1
                          ? () => setExpansion((value) => value && { ...value, expanded: false })
                          : undefined
                      }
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
