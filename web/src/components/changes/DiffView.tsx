import {
  CompressOutlined,
  ExpandOutlined,
  ExportOutlined,
  FolderOpenOutlined,
  LeftOutlined,
  ReloadOutlined,
  RightOutlined,
  WarningOutlined,
} from '@ant-design/icons';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { type MenuProps, Segmented, Spin, Tooltip } from 'antd';
import {
  type ReactNode,
  useCallback,
  useEffect,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
} from 'react';
import { ApiError, fetchDiff, fetchDiffContents } from '../../api/client';
import type { Changes, DiffContentSection, DiffResult, WorkspaceTarget } from '../../api/types';
import { type DiffHostNavigation, type DiffSelection, diffViewKey } from '../../state/diffRoute';
import type { ThemeMode } from '../../state/theme';
import { monitorOwner } from '../../state/useLiveWorkspace';
import { usePreference } from '../../state/usePreference';
import { useRetainedQueryError } from '../../state/useRetainedQueryError';
import { useWorkspaceVisible, workspaceVisible } from '../../state/workspaceVisibility';
import { detachedCheckoutLabel } from '../../utils/format';
import { OpenInEditorButton } from '../editor/OpenInEditorButton';
import { useHeaderEditorMenu } from '../editor/OpenInEditorMenuItem';
import { CoverageNotice } from '../files/CoverageNotice';
import { FileTypeIcon } from '../files/FileTypeIcon';
import { PathCopyMenu } from '../files/PathCopyMenu';
import { ChunkErrorBoundary } from '../ui/ChunkErrorBoundary';
import { WorktreeLabel } from '../ui/EntityIcon';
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
  IconButton,
  menuItemWithReason,
  ViewHeader,
} from '../ui/ViewHeader';
import {
  diffFiles,
  formatRefLabel,
  knownDeletedPaths,
  matchesPath,
  projectFileTarget,
  showInFilesLabels,
} from './changeFiles';
import { PatchPart, patchSections } from './DiffPatchPart';
import {
  checkoutReference,
  Layers,
  matchesDiffSelection,
  Problem,
  previews,
  type useCheckout,
} from './useCheckout';
import './changes.css';

/** Minimum diff body width for legible split columns. */
const splitMinWidth = 760;
/** Fixed layout metrics used to budget inline diff controls and hide narrow directory prefixes. */
const diffHeaderBaseWidth = 24;
const diffHeaderBackWidth = 32;
const diffHeaderIconWidth = 22;
const diffHeaderTitleMinWidth = 110;
const diffHeaderPathCopyWidth = 42;
const diffHeaderLayoutToggleWidth = 116;
const diffHeaderDisplayDividerWidth = 13;
const diffHeaderSteppersCountedWidth = 96;
const diffHeaderSteppersBareWidth = 58;
const diffHeaderChangesToggleWidth = 44;
const diffHeaderDirMinWidth = 460;
/** Failure and recovery labels for the diff surface. */
const unavailable = 'Checkout or file changed. Return to Changes and select again.';
const outOfDate = 'This comparison is out of date.';
const missingVersion =
  'Unmodified lines are unavailable because the patch version was not returned.';
const rendererFailure = 'The diff preview could not be loaded.';
/** Labels for the file-level display controls. */
const displayLabels = {
  wrap: 'Word wrap',
  wrapOn: 'Word wrap: on (switch to scroll)',
  wrapOff: 'Word wrap: off (switch to wrap)',
  disableWrap: 'Disable word wrap',
  enableWrap: 'Enable word wrap',
  expand: 'Expand all unmodified lines',
  collapse: 'Collapse unmodified lines',
  refresh: 'Refresh diff',
  openTab: 'Open in new tab',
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

/** Displays a selected patch and its metadata without coupling to Workbench routing. */
interface DiffViewProps extends DiffHostNavigation {
  /** Checkout owner against which reads are authorized. */ target: WorkspaceTarget;
  /** Live checkout verification and list. */ checkout: ReturnType<typeof useCheckout>;
  /** Color scheme used by the patch renderer. */ theme: ThemeMode;
  /** Changes path filter also applied to paging. */ search?: string;
  /** Checkout is a registered linked worktree. */ linkedRoot?: boolean;
  /** Hidden or covered viewers do not capture keyboard shortcuts. */ exposed?: boolean;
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
  const {
    refetch,
    data,
    error: checkoutError,
    isPlaceholderData,
    dataUpdatedAt,
    automatic,
  } = checkout;
  const owner = monitorOwner(target, true);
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
  const [binding, setBinding] = useState<'checking' | 'valid' | 'lost'>();
  const [presentationVersion, setPresentationVersion] = useState<string>();
  const [expanded, setExpanded] = useState(false);
  const [collapse, setCollapse] = useState(0);
  const [failures, setFailures] = useState<Partial<Record<DiffContentSection, Error>>>({});
  const [hydrating, setHydrating] = useState(0);
  const changeHydrating = useCallback(
    (delta: 1 | -1) => setHydrating((count) => count + delta),
    [],
  );
  const [generation, setGeneration] = useState(dataUpdatedAt);
  const queryKey = ['diff', identity, generation];
  const visible = useWorkspaceVisible();
  const bindingMismatch = !!data && !isPlaceholderData && data.root !== root;
  const authorized =
    exposed &&
    visible &&
    confirmed &&
    present &&
    !contentLoss &&
    !contentStale &&
    binding !== 'checking' &&
    binding !== 'lost';
  useLayoutEffect(() => {
    if (!authorized) void client.cancelQueries({ queryKey: ['diff', identity] });
  }, [authorized, client, identity]);
  const patch = useQuery({
    queryKey,
    queryFn: async ({ signal }) => {
      const scope =
        layer === 'local' && !base && !commit && !automatic
          ? undefined
          : { layer, base, commit, automatic };
      const first = await fetchDiff(target, root, path, scope, signal);
      return first.version || signal.aborted || !workspaceVisible()
        ? first
        : fetchDiff(target, root, path, scope, signal);
    },
    enabled: authorized && generation === dataUpdatedAt,
    staleTime: Infinity,
    gcTime: 0,
    retry: false,
  });
  const directLoss =
    (accessLost(checkoutError) && checkoutError) ||
    (accessLost(patch.error) && patch.error) ||
    contentLoss ||
    (confirmed && data.restricted && !present ? Error(unavailable) : undefined);
  const needsBindingCheck =
    !!(patch.data ?? retained) &&
    !directLoss &&
    (bindingMismatch || contentStale || isStale(patch.error));
  const checking = binding === 'checking' || (needsBindingCheck && !binding);
  const lost = directLoss || (binding === 'lost' ? Error(unavailable) : undefined);
  useEffect(() => {
    if (
      !exposed ||
      !visible ||
      !workspaceVisible() ||
      !needsBindingCheck ||
      binding ||
      checkout.isFetching
    )
      return;
    setBinding('checking');
    // One recheck per ambiguous incident; a repeated stale response must not loop.
    void refetch().then((result) => {
      const valid =
        result.isSuccess &&
        !result.isPlaceholderData &&
        result.data.root === root &&
        (!result.data.restricted || listedFiles(result.data).some(selectedFile));
      setBinding(valid ? 'valid' : 'lost');
      if (valid) setContentStale(false);
    });
  }, [
    visible,
    exposed,
    binding,
    needsBindingCheck,
    refetch,
    root,
    listedFiles,
    selectedFile,
    checkout.isFetching,
  ]);
  useEffect(() => {
    if (
      patch.isSuccess &&
      generation === dataUpdatedAt &&
      !contentStale &&
      !checking &&
      binding === 'valid'
    )
      setBinding(undefined);
  }, [binding, checking, contentStale, dataUpdatedAt, generation, patch.isSuccess]);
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
  useEffect(() => {
    // Let the same selection finish transferring, then reconcile only the newest checkout.
    if (patch.fetchStatus === 'idle' && generation !== dataUpdatedAt) setGeneration(dataUpdatedAt);
  }, [dataUpdatedAt, generation, patch.fetchStatus]);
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
  const version = result?.version;
  // Reset on acceptance, not by masking old intent: a deterministic version can recur after undo.
  const presentation = lost ? undefined : version;
  if (presentation !== presentationVersion) {
    setPresentationVersion(presentation);
    setExpanded(false);
    setCollapse(0);
    setFailures({});
  }
  const hasExpandableParts = parts.some((part) => part.expandable);
  const canExpand = parts.some((part) => part.expandable && !failures[part.section]);
  const expandAll = expanded && canExpand;
  const historyError =
    !present && (layer === 'committed' || layer === 'commit') && data?.git_state?.history_error;
  const vanished = !!retained && confirmed && !present && !historyError;
  const patchError = useRetainedQueryError(identity, patch);
  const live = confirmed && present && !patchError && !lost && !checking;
  const pending =
    checking ||
    (!result &&
      !checkoutError &&
      !patchError &&
      !bindingMismatch &&
      (!data ||
        isPlaceholderData ||
        (present && (patch.isFetching || generation !== dataUpdatedAt))));
  const problem =
    lost ||
    checkoutError ||
    (vanished || pending
      ? undefined
      : (patchError ??
        (historyError ? Error(historyError) : !live ? Error(unavailable) : undefined)));
  const reference =
    confirmed && (present || !!result) && !lost && !checking
      ? checkoutReference(data.root, path, baseDir)
      : undefined;
  const branch = reference && data ? data.branch || detachedCheckoutLabel : undefined;
  const deleted = !!data && knownDeletedPaths(data).has(path);
  const absentUntracked =
    vanished &&
    result?.diff.file.worktree.status === '?' &&
    !result.diff.file.index.status &&
    !data?.files.some((entry) => entry.path === path);
  const editorPath = live && !contentStale && !deleted ? reference?.absPath : undefined;
  const showTarget = onShowInFiles
    ? reference && !absentUntracked
      ? projectFileTarget({ absPath: reference.absPath, baseDir, deleted })
      : {
          disabledReason: showInFilesLabels.unavailable,
          shortReason: showInFilesLabels.unavailableShort,
        }
    : undefined;
  const body = useRef<HTMLDivElement>(null);
  const focus = useRef<HTMLElement>(null);
  const closeOverflow = useRef<(() => void) | null>(null);
  const [paneRef, paneWidth] = useElementWidth<HTMLElement>(focus);
  const narrowPane = isBelowWidth(paneWidth, splitMinWidth);
  const [style, setStyle] = usePreference('subfleet:diff-style', 'split', 'unified');
  const [overflow, setOverflow] = usePreference('subfleet:diff-wrap', 'wrap', 'scroll');
  useLayoutEffect(() => {
    focus.current?.focus({ preventScroll: true });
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
    exposed && visible && live && !contentStale && binding !== 'valid' && version
      ? (section: DiffContentSection, signal: AbortSignal) =>
          fetchDiffContents(target, root, path, { layer, section, base, commit }, version, signal)
      : undefined;
  const failExpansion = (section: DiffContentSection, reason: unknown) => {
    const error = asError(reason);
    if (accessLost(reason)) {
      setContentLoss(error);
      return;
    }
    if (isStale(reason)) {
      setContentStale(true);
      setExpanded(false);
    }
    setFailures((previous) => ({ ...previous, [section]: error }));
  };
  const refreshDiff = async () => {
    // Unlock failed sections without replaying the toggle against the retained patch.
    if (Object.keys(failures).length) {
      setExpanded(false);
      setFailures({});
    }
    setContentStale(false);
    setBinding(undefined);
    const fresh = await refetch();
    if (contentLoss && fresh.isSuccess && !fresh.isPlaceholderData && fresh.data.root === root)
      setVerifiedAt(fresh.dataUpdatedAt);
  };
  const slash = path.lastIndexOf('/') + 1;
  const refreshBusy = checkout.isFetching || patch.isFetching;
  const handleToggleWrap = () => setOverflow(overflow === 'wrap' ? 'scroll' : 'wrap');
  const handleToggleContext = () => {
    setExpanded(!expandAll);
    if (expandAll) setCollapse((previous) => previous + 1);
  };
  const handleRefresh = () => {
    if (checkout.removed || refreshBusy) return;
    void refreshDiff();
  };
  const editorMenu = useHeaderEditorMenu({
    absPath: editorPath,
    isDir: false,
    onAction: () => closeOverflow.current?.(),
  });
  const hasDisplayControls = parts.length > 0 && !lost;
  const showLayoutToggle = hasDisplayControls && !narrowPane;
  const hasContextControl = hasDisplayControls && live && Boolean(version) && hasExpandableParts;
  // Partition diff header actions by priority based on the controls active for this comparison.
  const priorityActions: PriorityAction[] = [];
  if (editorMenu.item) priorityActions.push({ key: 'editor', width: COMPACT_EDITOR_WIDTH });
  if (hasDisplayControls) priorityActions.push({ key: 'wrap', width: ICON_ACTION_WIDTH });
  if (hasContextControl) priorityActions.push({ key: 'context', width: ICON_ACTION_WIDTH });
  priorityActions.push({ key: 'refresh', width: ICON_ACTION_WIDTH });
  if (showTarget) priorityActions.push({ key: 'show-in-files', width: ICON_ACTION_WIDTH });
  if (canToggleFocus && onToggleFocus) {
    priorityActions.push({ key: 'focus', width: ICON_ACTION_WIDTH });
  }
  if (onOpenStandalone && !lost) {
    priorityActions.push({ key: 'standalone', width: ICON_ACTION_WIDTH });
  }
  const reservedHeaderWidth =
    diffHeaderBaseWidth +
    (onBack ? diffHeaderBackWidth : 0) +
    diffHeaderIconWidth +
    diffHeaderTitleMinWidth +
    (reference ? diffHeaderPathCopyWidth : 0) +
    (showLayoutToggle ? diffHeaderLayoutToggleWidth : 0) +
    (hasDisplayControls ? diffHeaderDisplayDividerWidth : 0) +
    (live && index >= 0 ? diffHeaderSteppersCountedWidth : diffHeaderSteppersBareWidth) +
    (changesToggle ? diffHeaderChangesToggleWidth : 0);
  const overflowKeys = selectOverflowActions(paneWidth, reservedHeaderWidth, priorityActions);
  const hideDirectory = overflowKeys.size > 0 || isBelowWidth(paneWidth, diffHeaderDirMinWidth);
  const overflowItems: NonNullable<MenuProps['items']> = [];
  if (overflowKeys.has('editor') && editorMenu.item) overflowItems.push(editorMenu.item);
  if (hasDisplayControls) {
    if (overflowKeys.has('wrap')) {
      overflowItems.push({
        key: 'wrap',
        icon: wrapIcon,
        label: overflow === 'wrap' ? displayLabels.disableWrap : displayLabels.enableWrap,
        onClick: handleToggleWrap,
      });
    }
    if (hasContextControl && overflowKeys.has('context')) {
      overflowItems.push({
        key: 'context',
        icon: contextIcon(expandAll),
        label: expandAll ? displayLabels.collapse : displayLabels.expand,
        disabled: !read || !canExpand || hydrating > 0,
        onClick: handleToggleContext,
      });
    }
  }
  if (showTarget && overflowKeys.has('show-in-files')) {
    const showPath = showTarget.path;
    overflowItems.push(
      showPath
        ? {
            key: 'show-in-files',
            icon: <FolderOpenOutlined aria-hidden />,
            label: showInFilesLabels.action,
            onClick: () => onShowInFiles?.(showPath),
          }
        : {
            key: 'show-in-files',
            icon: <FolderOpenOutlined aria-hidden />,
            disabled: true,
            title: showTarget.disabledReason,
            label: menuItemWithReason(
              showInFilesLabels.action,
              showTarget.shortReason,
              showTarget.disabledReason,
            ),
          },
    );
  }
  if (overflowKeys.has('refresh')) {
    overflowItems.push({
      key: 'refresh',
      icon: <ReloadOutlined spin={refreshBusy} aria-hidden />,
      label: displayLabels.refresh,
      disabled: checkout.removed || refreshBusy,
      onClick: handleRefresh,
    });
  }
  if (canToggleFocus && onToggleFocus && overflowKeys.has('focus')) {
    overflowItems.push({
      key: 'focus',
      icon: focusExpanded ? <CompressOutlined aria-hidden /> : <ExpandOutlined aria-hidden />,
      label: focusExpanded ? focusWidthLabels.restore : focusWidthLabels.expand,
      onClick: onToggleFocus,
    });
  }
  if (onOpenStandalone && !lost && overflowKeys.has('standalone')) {
    overflowItems.push({
      key: 'standalone',
      icon: <ExportOutlined aria-hidden />,
      label: displayLabels.openTab,
      onClick: onOpenStandalone,
    });
  }
  const showInlineWrap = hasDisplayControls && !overflowKeys.has('wrap');
  const showInlineContext = hasContextControl && !overflowKeys.has('context');
  const showDisplayDivider = showLayoutToggle || showInlineWrap || showInlineContext;
  const fileSteppers = (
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
    </>
  );
  return (
    <section className="sf-diff" aria-label="Diff" tabIndex={-1} ref={paneRef}>
      <ViewHeader
        className="sf-diff-head"
        onBack={onBack}
        lifecycle={changesToggle || undefined}
        heading={
          <>
            <FileTypeIcon kind="file" name={path.slice(slash)} size={16} />
            <strong title={reference?.absPath ?? path}>
              {!!slash && !hideDirectory && (
                <span className="sf-diff-directory">{path.slice(0, slash)}</span>
              )}
              <span className="sf-diff-filename">{path.slice(slash)}</span>
            </strong>
            {reference && <PathCopyMenu {...reference} />}
          </>
        }
        tools={
          <>
            {!overflowKeys.has('editor') && (
              <OpenInEditorButton absPath={editorPath} isDir={false} compact />
            )}
            {showDisplayDivider && (
              <>
                {showLayoutToggle && (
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
                {showInlineWrap && (
                  <IconButton
                    icon={wrapIcon}
                    label={displayLabels.wrap}
                    title={overflow === 'wrap' ? displayLabels.wrapOn : displayLabels.wrapOff}
                    aria-pressed={overflow === 'wrap'}
                    onClick={handleToggleWrap}
                  />
                )}
                {showInlineContext && (
                  <IconButton
                    icon={contextIcon(expandAll)}
                    label={expandAll ? displayLabels.collapse : displayLabels.expand}
                    aria-pressed={expandAll}
                    disabled={!read || !canExpand || hydrating > 0}
                    onClick={handleToggleContext}
                  />
                )}
                <span className="sf-view-header-divider" aria-hidden="true" />
              </>
            )}
            {showTarget &&
              !overflowKeys.has('show-in-files') &&
              (showTarget.path ? (
                <IconButton
                  icon={<FolderOpenOutlined />}
                  label={showInFilesLabels.action}
                  onClick={() => {
                    if (showTarget.path) onShowInFiles?.(showTarget.path);
                  }}
                />
              ) : (
                <Tooltip title={showTarget.disabledReason} trigger={['hover', 'focus']}>
                  <IconButton
                    icon={<FolderOpenOutlined />}
                    label={showInFilesLabels.action}
                    title=""
                    aria-disabled="true"
                    onClick={(event) => event.preventDefault()}
                  />
                </Tooltip>
              ))}
            {fileSteppers}
            {!overflowKeys.has('refresh') && (
              <IconButton
                icon={<ReloadOutlined />}
                loading={refreshBusy}
                aria-busy={refreshBusy}
                label={displayLabels.refresh}
                disabled={checkout.removed}
                onClick={handleRefresh}
              />
            )}
            {canToggleFocus && onToggleFocus && !overflowKeys.has('focus') && (
              <IconButton
                icon={focusExpanded ? <CompressOutlined /> : <ExpandOutlined />}
                label={focusExpanded ? focusWidthLabels.restore : focusWidthLabels.expand}
                onClick={onToggleFocus}
              />
            )}
            {onOpenStandalone && !lost && !overflowKeys.has('standalone') && (
              <IconButton
                icon={<ExportOutlined />}
                label={displayLabels.openTab}
                onClick={onOpenStandalone}
              />
            )}
            {overflowItems.length > 0 && (
              <ActionOverflowMenu closeRef={closeOverflow} items={overflowItems} />
            )}
          </>
        }
      />
      {editorMenu.modal}
      <CoverageNotice
        matches={(interest) =>
          interest.kind === 'git' &&
          interest.task_id === owner.task_id &&
          interest.session_id === owner.session_id &&
          interest.project_key === owner.project_key &&
          interest.worktree_id === owner.worktree_id
        }
        refresh={() => void refreshDiff()}
      />
      <div className="sf-scroll sf-diff-body" ref={body}>
        {pending && <Spin />}
        {!pending && problem && <Problem error={problem} />}
        {!lost && result && (
          <div hidden={pending || !!problem}>
            {vanished && (
              <div className="sf-diff-stale" role="alert">
                <WarningOutlined aria-hidden="true" />
                {outOfDate}
              </div>
            )}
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
                      failure={failures[part.section]}
                      expandAll={expandAll}
                      collapse={collapse}
                      onHydrationChange={changeHydrating}
                      onFailure={failExpansion}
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
