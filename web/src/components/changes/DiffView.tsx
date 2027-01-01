import {
  ArrowDownOutlined,
  ArrowUpOutlined,
  CompressOutlined,
  ExpandOutlined,
  ExportOutlined,
  FolderOpenOutlined,
  LeftOutlined,
  ReloadOutlined,
  RightOutlined,
  WarningOutlined,
} from '@ant-design/icons';
import type { Extension } from '@codemirror/state';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { App as AntApp, Button, type MenuProps, Segmented, Spin, Tooltip } from 'antd';
import {
  lazy,
  type ReactNode,
  type Ref,
  Suspense,
  useCallback,
  useEffect,
  useId,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
} from 'react';
import { useLocation } from 'react-router';
import { ApiError, fetchDiff, saveDiffFile, WebFileApiError } from '../../api/client';
import type { Changes, Diff, WebDiffSection, WorkspaceTarget } from '../../api/types';
import { useDirtyGuardRegistration } from '../../state/DirtyGuardContext';
import { type DiffHostNavigation, type DiffSelection, diffViewKey } from '../../state/diffRoute';
import { useNavigationHistory } from '../../state/NavigationHistoryContext';
import { type NavigationReveal, navigationDocumentKey } from '../../state/navigationHistory';
import type { DiffEntryPosition } from '../../state/navigationPositions';
import type { ThemeMode } from '../../state/theme';
import { monitorOwner } from '../../state/useLiveWorkspace';
import { usePreference } from '../../state/usePreference';
import { useRetainedQueryError } from '../../state/useRetainedQueryError';
import { useWorkspaceVisible, workspaceVisible } from '../../state/workspaceVisibility';
import { detachedCheckoutLabel } from '../../utils/format';
import type { CodeDiffHandle, CodeDiffSurfaceProps } from '../codeeditor/CodeDiffSurface';
import {
  createDiscardOverflowItem,
  DIRTY_ACTION_WIDTHS,
  DirtyHeaderActions,
  DirtyIndicatorDot,
} from '../codeeditor/DirtyActions';
import { EditorNotices } from '../codeeditor/EditorNotices';
import type { EditorTarget } from '../codeeditor/lineSelection';
import { parseDiskText } from '../codeeditor/textFormat';
import { useDocumentBuffer } from '../codeeditor/useDocumentBuffer';
import { codeRevision, toCodePosition } from '../codenav/host';
import type { CodeLocation, CodePosition } from '../codenav/types';
import { OpenInEditorButton } from '../editor/OpenInEditorButton';
import { useHeaderEditorMenu } from '../editor/OpenInEditorMenuItem';
import { CoverageNotice } from '../files/CoverageNotice';
import { FilePathTitle } from '../files/FilePathTitle';
import { FileTypeIcon } from '../files/FileTypeIcon';
import { PathCopyMenu } from '../files/PathCopyMenu';
import { useFindSurface } from '../find/FindShortcutContext';
import { FindBarBoundary, FindTriggerButton, useFindFocus } from '../find/FindTrigger';
import '../find/FindViewport.css';
import { ChunkErrorBoundary } from '../ui/ChunkErrorBoundary';
import { WorktreeLabel } from '../ui/EntityIcon';
import { hasVisibleOverlayPopup } from '../ui/overlayPopup';
import { ReadStatus } from '../ui/ReadIssue';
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
import {
  DiffOverviewScrollbar,
  type DiffSectionEntry,
  useDiffOverview,
} from './DiffOverviewScrollbar';
import {
  checkoutReference,
  Layers,
  matchesDiffSelection,
  Problem,
  previews,
  type useCheckout,
} from './useCheckout';
import './changes.css';

/** Loads the CodeMirror merge diff surface lazily and isolates chunk failures in ChunkErrorBoundary. */
const LazyCodeDiffSurface = lazy(() =>
  import('../codeeditor/CodeDiffSurface').then(({ CodeDiffSurface }) => ({
    default: CodeDiffSurface,
  })),
);

/** Loads the deferred diff find adapter strictly when the operator opens find. */
const LazyDiffFindBar = lazy(() => import('./DiffFindBar'));

/** Accessible header trigger label for in-diff find. */
const findDiffLabel = 'Find in diff';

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
const diffHeaderChangeNavWidth = 73;
const diffHeaderSteppersCountedWidth = 96;
const diffHeaderSteppersBareWidth = 58;
const diffHeaderChangesToggleWidth = 32;
const diffHeaderCloseWidth = 39;
const diffHeaderSaveFullMinWidth = 540;
/** Failure and recovery labels for the diff surface. */
const unavailable = 'Checkout or file changed. Return to Changes and select again.';
const outOfDate = 'This comparison is out of date.';
const rendererFailure = 'The diff preview could not be loaded.';
/** Section titles when a combined local comparison renders both Staged and Unstaged sections. */
const sectionLabels: Record<WebDiffSection['section'], string> = {
  staged: 'Staged',
  unstaged: 'Unstaged',
  committed: 'Committed',
  commit: 'Commit',
};
/** Labels for the file-level display and working-tree editing controls. */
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
  reloadDiff: 'Reload diff',
  changedOnDisk: 'Working-tree diff changed on disk.',
  previewUnavailable: 'Preview unavailable.',
  previewUnavailableWithReason: (reason: string) => `Preview unavailable: ${reason}`,
};
/** Accessible names and shortcut tooltips for in-file diff change stepping. */
const changeNavLabels = {
  previous: 'Previous change',
  previousTitle: 'Previous change (Alt+Shift+F5)',
  next: 'Next change',
  nextTitle: 'Next change (Alt+F5)',
  none: 'No changes',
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

/** Displays a selected comparison and optional working-tree editor without coupling to Workbench routing. */
interface DiffViewProps extends DiffHostNavigation {
  /** Visit lifetime independent of comparison identity. */ visitId?: string;
  /** Document identity for stored positions. */ documentKey?: string;
  /** Initial symbol locator on a new visit. */ navigationReveal?: NavigationReveal | CodePosition;
  /** Acknowledge one-shot locators. */ onRevealConsumed?: (visitId: string) => void;
  /** Delegate symbol navigation with the departing viewport. */
  onJump?: (destination: CodeLocation, origin: CodePosition, snapshot: DiffEntryPosition) => void;
  /** Checkout owner against which reads are authorized. */ target: WorkspaceTarget;
  /** Live checkout verification and list. */ checkout: ReturnType<typeof useCheckout>;
  /** Color scheme used by the diff surface. */ theme: ThemeMode;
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

/** Identifies save-side definitive access or checkout loss while keeping write-only permission errors recoverable inline. */
function isSaveAccessLoss(error: unknown): error is ApiError {
  if (!(error instanceof ApiError)) return false;
  if (error instanceof WebFileApiError) {
    if (error.code === 'protected_path' || error.code === 'grant_invalid') return true;
    if (error.code === 'permission_denied' || error.code === 'file_not_found') return false;
  }
  return [403, 404, 422].includes(error.status);
}

/** Distinguishes ambiguous stale responses from ordinary read failures. */
function isStale(error: unknown) {
  return error instanceof ApiError && error.status === 409 && error.review?.code === 'stale';
}

/** Renders a single read-only text diff section with memoized logical LF documents. */
function ReadOnlyTextSection({
  menuOptions,
  onLineTarget,
  section,
  layout,
  lineWrap,
  expandUnchanged,
  revealFirstChange,
  extensions,
  handleRef,
  onSurfaceReady,
  onExpandUnchanged,
  onLayoutChange,
}: {
  /** Historical path actions and active pane reporting. */
  menuOptions: CodeDiffSurfaceProps['menuOptions'];
  /** Clears a previous working selection when this section becomes active. */
  onLineTarget: CodeDiffSurfaceProps['onLineTarget'];
  /** Bounded non-editable text section from WebDiff. */
  section: WebDiffSection;
  /** Active Split or Unified presentation. */
  layout: 'split' | 'unified';
  /** Soft line wrapping toggle. */
  lineWrap: boolean;
  /** Whether unchanged lines are expanded. */
  expandUnchanged: boolean;
  /** Only the leading section controls initial scroll. */
  revealFirstChange: boolean;
  /** Optional deferred CM6 extensions attached while in-diff find is open. */
  extensions?: readonly Extension[];
  /** Imperative handle registration for find and change navigation. */
  handleRef?: Ref<CodeDiffHandle | null>;
  /** Notifies DiffFindBar when CM6 views mount or recreate. */
  onSurfaceReady?: () => void;
  /** Fallback callback expanding unchanged context if targeted uncollapse is unavailable. */
  onExpandUnchanged?: () => void;
  /** Notifies DiffView when chunk geometry or layout updates. */
  onLayoutChange?: () => void;
}) {
  const deletedFile = section.new_content === undefined && section.old_content !== undefined;
  const oldDoc = useMemo(() => parseDiskText(section.old_content ?? '').doc, [section.old_content]);
  const newDoc = useMemo(() => parseDiskText(section.new_content ?? '').doc, [section.new_content]);
  return (
    <LazyCodeDiffSurface
      menuOptions={{
        ...menuOptions,
        editorPath: deletedFile ? undefined : menuOptions?.editorPath,
      }}
      onLineTarget={onLineTarget}
      oldDoc={oldDoc}
      newDoc={newDoc}
      oldName={section.old_name}
      newName={section.new_name}
      editable={false}
      layout={layout}
      deletedFile={deletedFile}
      lineWrap={lineWrap}
      expandUnchanged={expandUnchanged}
      revealFirstChange={revealFirstChange}
      extensions={extensions}
      handleRef={handleRef}
      onSurfaceReady={onSurfaceReady}
      onExpandUnchanged={onExpandUnchanged}
      onLayoutChange={onLayoutChange}
    />
  );
}

/** Generic label until a comparison is selected. */
const diffTitle = 'Diff';

/** Resets all presentation and request state on a new selection or checkout. */
export function DiffView(props: DiffViewProps) {
  const { selection, target } = props;
  return selection ? (
    <SelectedDiff key={diffViewKey(target, selection)} {...props} selection={selection} />
  ) : (
    <>
      <ViewHeader
        heading={<strong>{diffTitle}</strong>}
        onBack={props.onBack}
        onClose={props.onClose}
        lifecycle={props.changesToggle || undefined}
      />
      <Problem error={Error(unavailable)} />
    </>
  );
}

/** Manages one authorized comparison, working-tree editing lifecycle, and live refresh reconciliation. */
function SelectedDiff({
  onJump,
  onClose,
  visitId: requestedVisit,
  documentKey: requestedKey,
  onRevealConsumed,
  navigationReveal: requestedReveal,
  selection,
  checkout,
  target,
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
}: DiffViewProps & {
  /** Stable selected comparison. */ selection: DiffSelection;
}) {
  const history = useNavigationHistory();
  const location = useLocation();
  const visitId = requestedVisit ?? history.visitId;
  const documentKey = requestedKey ?? navigationDocumentKey(location);
  const { positions, registerActiveCapture } = history;
  // Freeze each arrival so pagehide snapshots cannot become new restore requests.
  function arrive() {
    const entry = positions.get(visitId, documentKey);
    const saved = entry?.kind === 'diff' ? entry : undefined;
    const reveal =
      saved || history.consumedReveals.has(visitId)
        ? undefined
        : (requestedReveal ?? history.reveal);
    return { visitId, documentKey, saved, reveal };
  }
  const [arrival, setArrival] = useState(arrive);
  const { saved, reveal } = arrival;
  const navigationReveal =
    reveal && 'kind' in reveal ? (reveal.kind === 'symbol' ? reveal.position : undefined) : reveal;
  const revealFirst = !saved && !reveal;
  const { modal } = AntApp.useApp();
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

  const [retained, setRetained] = useState<Diff>();
  const [binding, setBinding] = useState<'checking' | 'valid' | 'lost'>();
  const [saveLostError, setSaveLostError] = useState<Error>();
  const [reloadError, setReloadError] = useState<string>();
  const [reloadingDiff, setReloadingDiff] = useState(false);
  const reloadingDiffRef = useRef(false);
  const [expanded, setExpanded] = useState(saved?.expanded ?? true);
  if (arrival.visitId !== visitId || arrival.documentKey !== documentKey) {
    const next = arrive();
    setArrival(next);
    if (next.saved) setExpanded(next.saved.expanded);
  }
  const [findOpen, setFindOpen] = useState(false);
  const [findQuery, setFindQuery] = useState('');
  const [findExtensions, setFindExtensions] = useState<readonly Extension[]>();
  const [surfaceVersion, setSurfaceVersion] = useState(0);
  const bumpSurfaceVersion = useCallback(() => setSurfaceVersion((value) => value + 1), []);
  const expandAllUnchanged = useCallback(() => setExpanded(true), []);
  const sectionHandlesRef = useRef<Map<string, CodeDiffHandle>>(new Map());
  const sectionBindersRef = useRef<Map<string, (handle: CodeDiffHandle | null) => void>>(new Map());
  const findFocus = useFindFocus();
  const getSectionBinder = useCallback((sectionKey: string) => {
    let binder = sectionBindersRef.current.get(sectionKey);
    if (!binder) {
      binder = (handle: CodeDiffHandle | null) => {
        if (handle) sectionHandlesRef.current.set(sectionKey, handle);
        else sectionHandlesRef.current.delete(sectionKey);
      };
      sectionBindersRef.current.set(sectionKey, binder);
    }
    return binder;
  }, []);
  const [generation, setGeneration] = useState(dataUpdatedAt);
  const diffQueryKey = useCallback(
    (diffGeneration: number) => ['diff', identity, diffGeneration] as const,
    [identity],
  );
  const queryKey = diffQueryKey(generation);
  const visible = useWorkspaceVisible();
  const bindingMismatch = !!data && !isPlaceholderData && data.root !== root;
  const authorized =
    exposed && visible && confirmed && present && binding !== 'checking' && binding !== 'lost';

  useLayoutEffect(() => {
    if (!authorized) void client.cancelQueries({ queryKey: ['diff', identity] });
  }, [authorized, client, identity]);

  const explicitDiffScope = useMemo(
    () => (layer === 'local' && !base && !commit ? undefined : { layer, base, commit }),
    [layer, base, commit],
  );
  const diffScope = useMemo(
    () => (automatic ? { layer, base, commit, automatic: true } : explicitDiffScope),
    [automatic, explicitDiffScope, layer, base, commit],
  );
  const buildDiffQueryFn = useCallback(
    (scope: typeof diffScope) =>
      ({ signal }: { signal: AbortSignal }) =>
        fetchDiff(target, root, path, scope, signal),
    [target, root, path],
  );
  const diffQueryFn = useMemo(() => buildDiffQueryFn(diffScope), [buildDiffQueryFn, diffScope]);

  const patch = useQuery({
    queryKey,
    queryFn: diffQueryFn,
    enabled: authorized && generation === dataUpdatedAt,
    staleTime: Infinity,
    gcTime: 0,
    ...(!automatic && { retry: false }),
  });

  const directLoss =
    saveLostError ||
    (accessLost(checkoutError) && checkoutError) ||
    (accessLost(patch.error) && patch.error) ||
    (confirmed && data.restricted && !present ? Error(unavailable) : undefined);
  const needsBindingCheck =
    !!(patch.data ?? retained) && !directLoss && (bindingMismatch || isStale(patch.error));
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
    if (patch.isSuccess && generation === dataUpdatedAt && !checking && binding === 'valid')
      setBinding(undefined);
  }, [binding, checking, dataUpdatedAt, generation, patch.isSuccess]);

  const purged = !!lost;
  useEffect(() => {
    if (purged) {
      setRetained(undefined);
      void client.cancelQueries({ queryKey: ['diff', identity] });
    } else if (patch.data && !checking) {
      setRetained(patch.data);
    }
  }, [checking, client, identity, patch.data, purged]);

  useEffect(() => {
    // Let the same selection finish transferring, then reconcile only the newest checkout.
    if (patch.fetchStatus === 'idle' && generation !== dataUpdatedAt) setGeneration(dataUpdatedAt);
  }, [dataUpdatedAt, generation, patch.fetchStatus]);

  const historyError =
    !present && (layer === 'committed' || layer === 'commit') && data?.git_state?.history_error;
  const vanished = !!retained && confirmed && !present && !historyError;

  // Separate retained display data from a verified current-generation response so refreshes never revert edits.
  const result = patch.data ?? retained;
  const authoritativePatch =
    !lost &&
    !checking &&
    !vanished &&
    patch.isSuccess &&
    !patch.isPlaceholderData &&
    patch.dataUpdatedAt > 0 &&
    generation === dataUpdatedAt
      ? patch.data
      : undefined;
  const liveEditableSection = authoritativePatch?.sections.find(
    (s) => s.kind === 'text' && s.editable,
  );
  const [pinnedEditableSection, setPinnedEditableSection] = useState<WebDiffSection>();
  const buffer = useDocumentBuffer();
  const initializedEditableRef = useRef(false);
  const lastEditableUpdateRef = useRef<number>(0);
  const lastVanishedUpdateRef = useRef<number>(0);

  /** Reconciles an incoming editable section against the buffer and updates its pinned baseline when changed. */
  const reconcileEditableSection = useCallback(
    (section: WebDiffSection) => {
      const outcome = buffer.reconcileDiskSnapshot(
        section.new_content ?? '',
        section.content_hash ?? '',
      );
      setPinnedEditableSection((previous) =>
        outcome !== 'dirty-conflict' || section.old_content !== previous?.old_content
          ? section
          : previous,
      );
    },
    [buffer.reconcileDiskSnapshot],
  );

  // Sync working-tree editable buffer strictly from verified current-generation responses while preserving dirty drafts.
  useLayoutEffect(() => {
    if (lost) {
      initializedEditableRef.current = false;
      setPinnedEditableSection(undefined);
      return;
    }
    if (liveEditableSection) {
      const hash = liveEditableSection.content_hash ?? '';
      const raw = liveEditableSection.new_content ?? '';
      if (!initializedEditableRef.current) {
        initializedEditableRef.current = true;
        lastEditableUpdateRef.current = patch.dataUpdatedAt;
        setPinnedEditableSection(liveEditableSection);
        buffer.reloadFromDisk(raw, hash);
        return;
      }
      if (patch.dataUpdatedAt !== lastEditableUpdateRef.current) {
        lastEditableUpdateRef.current = patch.dataUpdatedAt;
        reconcileEditableSection(liveEditableSection);
      }
      return;
    }
    if (authoritativePatch && initializedEditableRef.current) {
      // Current response succeeded with no editable working-tree section (e.g., staged away or became non-text).
      if (buffer.isDirty()) {
        if (patch.dataUpdatedAt !== lastEditableUpdateRef.current) {
          lastEditableUpdateRef.current = patch.dataUpdatedAt;
          buffer.markExternallyChanged();
        }
      } else {
        initializedEditableRef.current = false;
        setPinnedEditableSection(undefined);
      }
      return;
    }
    if (vanished && initializedEditableRef.current) {
      if (buffer.isDirty()) {
        if (dataUpdatedAt !== lastVanishedUpdateRef.current) {
          lastVanishedUpdateRef.current = dataUpdatedAt;
          buffer.markExternallyChanged();
        }
      } else {
        initializedEditableRef.current = false;
        setPinnedEditableSection(undefined);
      }
    }
  }, [
    lost,
    liveEditableSection,
    authoritativePatch,
    vanished,
    dataUpdatedAt,
    patch.dataUpdatedAt,
    buffer.reloadFromDisk,
    reconcileEditableSection,
    buffer.markExternallyChanged,
    buffer.isDirty,
  ]);

  const activeEditableSection = lost
    ? undefined
    : (liveEditableSection ??
      (pinnedEditableSection && (buffer.dirty || (!vanished && !authoritativePatch))
        ? pinnedEditableSection
        : undefined));
  const editableOldDoc = useMemo(
    () => parseDiskText(activeEditableSection?.old_content ?? '').doc,
    [activeEditableSection?.old_content],
  );

  // Build displayed sections with a single stable key for the active working draft, never duplicating keys.
  const displayedSections = useMemo(() => {
    const sections = result ? result.sections : [];
    const entries = sections.map((section, sectionIndex) => {
      const isWorking = Boolean(
        activeEditableSection &&
          section.kind === 'text' &&
          section.editable &&
          section.section === activeEditableSection.section,
      );
      return {
        section,
        isWorking,
        key: isWorking
          ? `${section.section}:working`
          : `${section.section}:${section.kind}:${sectionIndex}`,
      };
    });
    if (activeEditableSection && !entries.some((entry) => entry.isWorking)) {
      entries.push({
        section: activeEditableSection,
        isWorking: true,
        key: `${activeEditableSection.section}:working`,
      });
    }
    return entries;
  }, [result, activeEditableSection]);

  const refreshDiff = useCallback(async () => {
    setBinding(undefined);
    await refetch({ cancelRefetch: false });
  }, [refetch]);

  // When undo or Discard returns to clean after an unresolved conflict/vanished divergence, sync with disk.
  useEffect(() => {
    if (lost || buffer.dirty || !buffer.state.diskDiverged) return;
    void refreshDiff();
  }, [lost, buffer.dirty, buffer.state.diskDiverged, refreshDiff]);

  const handleSave = useCallback(
    async (overrideExpectedHash?: string): Promise<boolean> => {
      if (lost || !activeEditableSection) return false;
      if (!overrideExpectedHash && buffer.state.conflict) return false;
      setReloadError(undefined);
      const ok = await buffer.submitSave(
        async (content, expectedHash) => {
          const saved = await saveDiffFile(target, {
            root,
            path,
            content,
            expected_hash: expectedHash,
          });
          return { contentHash: saved.content_hash };
        },
        {
          overrideExpectedHash,
          onError: (error) => {
            if (isSaveAccessLoss(error)) setSaveLostError(error);
          },
        },
      );
      if (ok) void refetch();
      return ok;
    },
    [
      lost,
      activeEditableSection,
      buffer.state.conflict,
      buffer.submitSave,
      target,
      root,
      path,
      refetch,
    ],
  );

  const handleDiscard = useCallback(() => {
    setReloadError(undefined);
    const hadDivergence = buffer.state.diskDiverged && !buffer.state.pendingDiskSnapshot;
    buffer.discard();
    if (!liveEditableSection && (vanished || authoritativePatch)) {
      initializedEditableRef.current = false;
      setPinnedEditableSection(undefined);
    }
    if (hadDivergence) void refreshDiff();
  }, [
    buffer.discard,
    buffer.state.diskDiverged,
    buffer.state.pendingDiskSnapshot,
    liveEditableSection,
    vanished,
    authoritativePatch,
    refreshDiff,
  ]);

  const handleReloadDiff = useCallback(async () => {
    if (reloadingDiffRef.current || buffer.state.saving) return;
    const docAtStart = buffer.getCurrentDoc();
    reloadingDiffRef.current = true;
    setReloadingDiff(true);
    const priorGeneration = dataUpdatedAt;
    try {
      setBinding(undefined);
      const checkoutResult = await refetch();
      if (!checkoutResult.isSuccess || checkoutResult.isPlaceholderData) {
        setReloadError(
          checkoutResult.error instanceof Error ? checkoutResult.error.message : unavailable,
        );
        return;
      }
      if (
        checkoutResult.data.root !== root ||
        (checkoutResult.data.restricted && !listedFiles(checkoutResult.data).some(selectedFile))
      ) {
        setReloadError(undefined);
        setBinding('lost');
        return;
      }
      const stillPresent = listedFiles(checkoutResult.data).some(selectedFile);
      if (!stillPresent) {
        setReloadError(undefined);
        // Keep edits typed after reload started rather than discarding them when the file disappears from Changes.
        if (!buffer.getCurrentDoc().eq(docAtStart)) {
          lastVanishedUpdateRef.current = checkoutResult.dataUpdatedAt;
          buffer.markExternallyChanged();
          return;
        }
        buffer.discard();
        initializedEditableRef.current = false;
        setPinnedEditableSection(undefined);
        return;
      }
      const freshGeneration = checkoutResult.dataUpdatedAt;
      const freshKey = diffQueryKey(freshGeneration);
      // Share the observed query key/fn so an overlapping refresh joins one GET, reusing cache only for this fresh generation.
      const freshDiff = await client.fetchQuery({
        queryKey: freshKey,
        queryFn: buildDiffQueryFn(explicitDiffScope),
        staleTime: freshGeneration !== priorGeneration ? Infinity : 0,
        retry: false,
      });
      setReloadError(undefined);
      setRetained(freshDiff);
      setGeneration(freshGeneration);
      const nextEditable = freshDiff.sections.find((s) => s.kind === 'text' && s.editable);
      const editedDuringReload = !buffer.getCurrentDoc().eq(docAtStart);
      if (nextEditable) {
        initializedEditableRef.current = true;
        lastEditableUpdateRef.current =
          client.getQueryState(freshKey)?.dataUpdatedAt ?? freshGeneration;
        if (editedDuringReload) {
          reconcileEditableSection(nextEditable);
        } else {
          setPinnedEditableSection(nextEditable);
          buffer.reloadFromDisk(nextEditable.new_content ?? '', nextEditable.content_hash ?? '');
        }
      } else if (editedDuringReload) {
        lastEditableUpdateRef.current =
          client.getQueryState(freshKey)?.dataUpdatedAt ?? freshGeneration;
        buffer.markExternallyChanged();
      } else {
        buffer.discard();
        initializedEditableRef.current = false;
        setPinnedEditableSection(undefined);
      }
    } catch (error) {
      if (isSaveAccessLoss(error)) {
        setReloadError(undefined);
        setSaveLostError(error);
      } else {
        setReloadError(error instanceof Error ? error.message : String(error));
      }
    } finally {
      reloadingDiffRef.current = false;
      setReloadingDiff(false);
    }
  }, [
    buffer.getCurrentDoc,
    buffer.markExternallyChanged,
    reconcileEditableSection,
    buffer.state.saving,
    buffer.discard,
    buffer.reloadFromDisk,
    dataUpdatedAt,
    refetch,
    root,
    listedFiles,
    selectedFile,
    diffQueryKey,
    buildDiffQueryFn,
    explicitDiffScope,
    client,
  ]);

  const slash = path.lastIndexOf('/') + 1;
  const filename = path.slice(slash);
  const guardHandler = useMemo(
    () =>
      !lost && activeEditableSection
        ? {
            isDirty: buffer.isDirty,
            save: () => handleSave(),
            discard: handleDiscard,
            label: filename,
          }
        : null,
    [lost, activeEditableSection, buffer.isDirty, handleSave, handleDiscard, filename],
  );
  useDirtyGuardRegistration(guardHandler, Boolean(!lost && activeEditableSection && buffer.dirty));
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
  // Keep an active dirty working-tree editor and its inline recovery banners visible across transient reload failures.
  const retainedDirtyOnError = Boolean(!lost && activeEditableSection && buffer.dirty);
  const backgroundFailure = automatic && !lost && !!(checkoutError || patchError || historyError);
  const retainedReadError =
    retainedDirtyOnError && !backgroundFailure ? (checkoutError ?? patchError) : undefined;
  const retainedReadErrorMessage =
    retainedReadError instanceof Error
      ? retainedReadError.message
      : retainedReadError
        ? String(retainedReadError)
        : undefined;
  const problem =
    lost ||
    (retainedDirtyOnError ? undefined : checkoutError) ||
    (vanished || pending || retainedDirtyOnError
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
    result?.file.worktree.status === '?' &&
    !result.file.index.status &&
    !data?.files.some((entry) => entry.path === path);
  const editorPath = live && !deleted ? reference?.absPath : undefined;
  const showTarget = onShowInFiles
    ? reference && !absentUntracked
      ? projectFileTarget({ absPath: reference.absPath, baseDir, deleted })
      : {
          disabledReason: showInFilesLabels.unavailable,
          shortReason: showInFilesLabels.unavailableShort,
        }
    : undefined;

  const focus = useRef<HTMLElement>(null);
  const closeOverflow = useRef<(() => void) | null>(null);
  const sectionElementsRef = useRef(new Map<string, HTMLElement>());
  const sectionsId = useId();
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

  const refreshBusy = checkout.isFetching || patch.isFetching;
  const handleToggleWrap = () => setOverflow(overflow === 'wrap' ? 'scroll' : 'wrap');
  const handleToggleContext = () => setExpanded((previous) => !previous);
  const handleRefresh = () => {
    if (checkout.removed || refreshBusy) return;
    void refreshDiff();
  };
  const [lineTarget, setLineTarget] = useState<EditorTarget>();
  // Only layout switches transfer the working selection; staging away the pane ends it.
  if (!activeEditableSection && lineTarget) setLineTarget(undefined);
  // A reload can clamp the selection after header blur without activating an inactive pane.
  function updateLineTarget(target: EditorTarget | undefined, passive = false) {
    setLineTarget((current) => (passive && !current ? current : target));
  }
  const workingTarget = activeEditableSection && !deleted ? lineTarget : undefined;
  const editorLine = workingTarget?.start;
  const menuOptions = { ...reference, editorPath };
  const editorMenu = useHeaderEditorMenu({
    line: editorLine,
    absPath: editorPath,
    isDir: false,
    onAction: () => closeOverflow.current?.(),
  });

  const dirty = Boolean(!lost && activeEditableSection && buffer.dirty);
  const hasTextSections = displayedSections.some((entry) => entry.section.kind === 'text');
  const searchableSections = useMemo(
    () =>
      displayedSections
        .filter(
          (
            entry,
          ): entry is typeof entry & { section: WebDiffSection & { kind: 'text' | 'metadata' } } =>
            entry.section.kind === 'text' || entry.section.kind === 'metadata',
        )
        .map((entry) => ({ key: entry.key, kind: entry.section.kind })),
    [displayedSections],
  );
  const canFind = Boolean(
    !lost && !pending && (!problem || backgroundFailure) && result && searchableSections.length > 0,
  );

  // Trigger a DiffFindBar rescan whenever a refresh replaces diff data or working-tree snapshots.
  useEffect(() => {
    void result;
    void buffer.state.externalSyncVersion;
    if (findOpen) setSurfaceVersion((value) => value + 1);
  }, [result, buffer.state.externalSyncVersion, findOpen]);

  const closeFind = useCallback(
    (restore = true) => {
      setFindOpen(false);
      setFindExtensions(undefined);
      if (restore) {
        findFocus.restoreFocus(() => focus.current?.focus({ preventScroll: true }));
      }
    },
    [findFocus],
  );

  const openOrFocusFind = useCallback(
    (invoker: HTMLElement | null) => {
      if (!canFind) return;
      if (findOpen) {
        findFocus.focusAndSelect();
        return;
      }
      findFocus.rememberInvoker(invoker);
      setFindOpen(true);
    },
    [canFind, findOpen, findFocus],
  );

  useLayoutEffect(() => {
    if (findOpen && !canFind) {
      setFindOpen(false);
      setFindExtensions(undefined);
    }
  }, [findOpen, canFind]);

  const { ownerId: findOwnerId, isForegroundOwner } = useFindSurface({
    active: exposed,
    searchable: canFind,
    open: findOpen,
    containerRef: focus,
    onOpenOrFocus: openOrFocusFind,
    onClose: () => closeFind(true),
  });

  const hasCollapsibleText = displayedSections.some(
    ({ section }) =>
      section.kind === 'text' &&
      !(section.new_content === undefined && section.old_content !== undefined),
  );
  const hasDisplayControls = hasTextSections && !lost;
  const showLayoutToggle = hasDisplayControls && !narrowPane;
  const hasContextControl = hasDisplayControls && hasCollapsibleText;

  const textSections = useMemo<DiffSectionEntry[]>(() => {
    const showSectionTitle = displayedSections.length > 1;
    return displayedSections
      .filter((entry) => entry.section.kind === 'text')
      .map((entry) => ({
        key: entry.key,
        title: showSectionTitle ? sectionLabels[entry.section.section] : undefined,
      }));
  }, [displayedSections]);

  const overview = useDiffOverview({
    sections: textSections,
    sectionHandlesRef,
    sectionElementsRef,
    enabled: hasDisplayControls,
  });

  const restored = useRef<typeof arrival | undefined>(undefined);
  const { scrollerRef } = overview;
  const snapshot = useCallback((): DiffEntryPosition | undefined => {
    const pane = scrollerRef.current;
    if (!pane || !displayedSections.length || (saved && restored.current !== arrival)) return;
    const position: DiffEntryPosition = {
      kind: 'diff',
      documentKey,
      scrollTop: pane.scrollTop,
      expanded,
      editorScrollLeft: 0,
    };
    for (const { section, key, isWorking } of displayedSections) {
      if (section.kind !== 'text') continue;
      const state = sectionHandlesRef.current.get(key)?.capturePosition();
      if (!state) return;
      if (state.uncollapsedBlocks.length) {
        position.uncollapsedBlocks ??= {};
        position.uncollapsedBlocks[key] = state.uncollapsedBlocks;
      }
      if (isWorking) {
        position.editorScrollLeft = state.editorScrollLeft;
        position.selection = state.selection;
      }
    }
    return position;
  }, [arrival, displayedSections, documentKey, expanded, saved, scrollerRef]);
  // Layout cleanup precedes child editor destruction and the provider's staged-origin commit.
  const currentSnapshot = useRef(snapshot);
  useLayoutEffect(() => {
    currentSnapshot.current = snapshot;
  }, [snapshot]);
  useLayoutEffect(() => {
    const capture = () => {
      const position = currentSnapshot.current();
      if (position?.documentKey === documentKey) positions.set(visitId, position);
    };
    const unregister = registerActiveCapture(capture);
    return () => {
      capture();
      unregister();
    };
  }, [positions, registerActiveCapture, visitId, documentKey]);

  // Child effects configure folding before restoration. Plain patches settle without a ready signal.
  useEffect(() => {
    void surfaceVersion;
    const pane = scrollerRef.current;
    if (!saved || restored.current === arrival || !pane || !displayedSections.length) return;
    const editors = displayedSections.filter(({ section }) => section.kind === 'text');
    if (
      editors.some(
        ({ key, isWorking }) =>
          !sectionHandlesRef.current.has(key) || (isWorking && !buffer.state.savedHash),
      )
    )
      return;
    restored.current = arrival;
    for (const { key, isWorking } of editors) {
      sectionHandlesRef.current
        .get(key)
        ?.restorePosition(saved.uncollapsedBlocks?.[key] ?? [], isWorking ? saved : undefined);
    }
    pane.scrollTop = saved.scrollTop;
  }, [arrival, saved, displayedSections, scrollerRef, surfaceVersion, buffer.state.savedHash]);

  // Alt+F5 / Alt+Shift+F5 steps between diff changes even while focus stays inside CodeMirror.
  useEffect(() => {
    if (!exposed || !hasDisplayControls || !overview.hasChanges) return;
    const onKeyDown = (event: KeyboardEvent) => {
      if (
        event.key !== 'F5' ||
        !event.altKey ||
        event.ctrlKey ||
        event.metaKey ||
        event.defaultPrevented ||
        event.isComposing ||
        hasVisibleOverlayPopup()
      ) {
        return;
      }
      if (
        event
          .composedPath()
          .some(
            (part) =>
              part instanceof Element &&
              part.closest(
                '.sf-terminal-viewport, [role="menu"], [role="dialog"], [aria-modal="true"]',
              ),
          )
      ) {
        return;
      }
      event.preventDefault();
      overview.stepChange(event.shiftKey ? -1 : 1);
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [exposed, hasDisplayControls, overview.hasChanges, overview.stepChange]);

  // Partition diff header actions by priority based on the controls active for this comparison.
  const priorityActions: PriorityAction[] = [];
  if (dirty) priorityActions.push({ key: 'discard', width: ICON_ACTION_WIDTH });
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
  const compactSave = dirty && isBelowWidth(paneWidth, diffHeaderSaveFullMinWidth);
  const saveReserveWidth = dirty
    ? compactSave
      ? DIRTY_ACTION_WIDTHS.saveCompact
      : DIRTY_ACTION_WIDTHS.save
    : 0;
  const reservedHeaderWidth =
    diffHeaderBaseWidth +
    (onBack ? diffHeaderBackWidth : 0) +
    diffHeaderIconWidth +
    (dirty ? DIRTY_ACTION_WIDTHS.dot : 0) +
    diffHeaderTitleMinWidth +
    (reference ? diffHeaderPathCopyWidth : 0) +
    saveReserveWidth +
    (dirty ? DIRTY_ACTION_WIDTHS.divider : 0) +
    (canFind ? ICON_ACTION_WIDTH : 0) +
    (showLayoutToggle ? diffHeaderLayoutToggleWidth : 0) +
    (hasDisplayControls ? diffHeaderDisplayDividerWidth + diffHeaderChangeNavWidth : 0) +
    (live && index >= 0 ? diffHeaderSteppersCountedWidth : diffHeaderSteppersBareWidth) +
    (onClose ? diffHeaderCloseWidth : 0) +
    (changesToggle ? diffHeaderChangesToggleWidth : 0);
  let overflowKeys = selectOverflowActions(paneWidth, reservedHeaderWidth, priorityActions);
  const effectiveCompactSave = compactSave || (dirty && overflowKeys.size > 0);
  // Reclaim the Save label before moving lower-priority utilities into the menu.
  if (effectiveCompactSave && !compactSave) {
    overflowKeys = selectOverflowActions(
      paneWidth,
      reservedHeaderWidth - saveReserveWidth + DIRTY_ACTION_WIDTHS.saveCompact,
      priorityActions,
    );
  }
  const extraDiscardLabelWidth = DIRTY_ACTION_WIDTHS.discardFull - ICON_ACTION_WIDTH;
  const showFullDiscard =
    dirty &&
    !effectiveCompactSave &&
    !overflowKeys.has('discard') &&
    (paneWidth === 0 ||
      selectOverflowActions(
        paneWidth,
        reservedHeaderWidth + extraDiscardLabelWidth,
        priorityActions,
      ).size === 0);
  const overflowItems: NonNullable<MenuProps['items']> = [];
  if (dirty && overflowKeys.has('discard')) {
    overflowItems.push(
      createDiscardOverflowItem({
        saving: buffer.state.saving,
        onDiscard: handleDiscard,
        confirm: modal.confirm,
      }),
    );
  }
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
        icon: contextIcon(expanded),
        label: expanded ? displayLabels.collapse : displayLabels.expand,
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
            label: showInFilesLabels.openAction,
            onClick: () => onShowInFiles?.(showPath),
          }
        : {
            key: 'show-in-files',
            icon: <FolderOpenOutlined aria-hidden />,
            disabled: true,
            title: showTarget.disabledReason,
            label: menuItemWithReason(
              showInFilesLabels.openAction,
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
  const showInlineDisplayControls = showLayoutToggle || showInlineWrap || showInlineContext;
  const activeLayout: 'split' | 'unified' = narrowPane ? 'unified' : style;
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
    <section
      className="sf-diff"
      aria-label={diffTitle}
      tabIndex={-1}
      ref={paneRef}
      inert={!exposed || undefined}
    >
      <ViewHeader
        className="sf-diff-head"
        onBack={onBack}
        onClose={onClose}
        lifecycle={changesToggle || undefined}
        heading={
          <>
            <FileTypeIcon kind="file" name={filename} size={16} />
            <FilePathTitle
              path={path}
              absPath={reference?.absPath}
              width={paneWidth}
              overflowing={overflowKeys.size > 0}
            />
            {dirty && <DirtyIndicatorDot />}
            {reference && (
              <PathCopyMenu
                {...reference}
                lineRange={workingTarget?.selected ? workingTarget : undefined}
              />
            )}
          </>
        }
        tools={
          <>
            {dirty && (
              <DirtyHeaderActions
                saving={buffer.state.saving}
                saveDisabled={Boolean(buffer.state.conflict)}
                compactSave={effectiveCompactSave}
                showInlineDiscard={!overflowKeys.has('discard')}
                showFullDiscard={showFullDiscard}
                onSave={() => void handleSave()}
                onDiscard={handleDiscard}
              />
            )}
            {dirty && <span className="sf-view-header-divider" aria-hidden="true" />}
            {canFind && (
              <FindTriggerButton
                ref={findFocus.triggerRef}
                label={findDiffLabel}
                pressed={findOpen}
                onClick={(event) => openOrFocusFind(event.currentTarget)}
              />
            )}
            {!overflowKeys.has('editor') && (
              <OpenInEditorButton line={editorLine} absPath={editorPath} isDir={false} compact />
            )}
            {showInlineDisplayControls && (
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
                    icon={contextIcon(expanded)}
                    label={expanded ? displayLabels.collapse : displayLabels.expand}
                    aria-pressed={expanded}
                    onClick={handleToggleContext}
                  />
                )}
                <span className="sf-view-header-divider" aria-hidden="true" />
              </>
            )}
            {hasDisplayControls && (
              <>
                <span className="sf-diff-change-nav">
                  <Tooltip title={overview.hasChanges ? undefined : changeNavLabels.none}>
                    <span className="sf-diff-change-nav-slot">
                      <IconButton
                        icon={<ArrowUpOutlined />}
                        label={changeNavLabels.previous}
                        title={overview.hasChanges ? changeNavLabels.previousTitle : ''}
                        disabled={!overview.hasChanges}
                        onClick={() => overview.stepChange(-1)}
                      />
                    </span>
                  </Tooltip>
                  <Tooltip title={overview.hasChanges ? undefined : changeNavLabels.none}>
                    <span className="sf-diff-change-nav-slot">
                      <IconButton
                        icon={<ArrowDownOutlined />}
                        label={changeNavLabels.next}
                        title={overview.hasChanges ? changeNavLabels.nextTitle : ''}
                        disabled={!overview.hasChanges}
                        onClick={() => overview.stepChange(1)}
                      />
                    </span>
                  </Tooltip>
                </span>
                <span className="sf-view-header-divider" aria-hidden="true" />
              </>
            )}
            {showTarget &&
              !overflowKeys.has('show-in-files') &&
              (showTarget.path ? (
                <IconButton
                  icon={<FolderOpenOutlined />}
                  label={showInFilesLabels.openAction}
                  onClick={() => {
                    if (showTarget.path) onShowInFiles?.(showTarget.path);
                  }}
                />
              ) : (
                <Tooltip title={showTarget.disabledReason} trigger={['hover', 'focus']}>
                  <IconButton
                    icon={<FolderOpenOutlined />}
                    label={showInFilesLabels.openAction}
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
        refresh={handleRefresh}
      />
      <div className={findOpen ? 'sf-find-viewport sf-has-find' : 'sf-find-viewport'}>
        <div className="sf-diff-body">
          {pending && <Spin />}
          {!pending && backgroundFailure && <ReadStatus stale={!!result} />}
          {!pending && !backgroundFailure && problem && <Problem error={problem} />}
          {!lost && result && (
            <div className="sf-diff-result" hidden={pending || (!!problem && !backgroundFailure)}>
              {vanished && !dirty && (
                <div className="sf-diff-stale" role="alert">
                  <WarningOutlined aria-hidden="true" />
                  {outOfDate}
                </div>
              )}
              <EditorNotices
                conflict={buffer.state.conflict}
                saveError={buffer.state.saveError}
                externalNotice={buffer.state.externalNotice}
                dirty={dirty}
                saving={buffer.state.saving}
                format={buffer.state.format}
                reloadLabel={displayLabels.reloadDiff}
                changedOnDiskMessage={displayLabels.changedOnDisk}
                reloading={reloadingDiff}
                onSave={(overrideHash) => void handleSave(overrideHash)}
                onReload={() => void handleReloadDiff()}
                onDismissExternalNotice={buffer.dismissExternalNotice}
              />
              {!buffer.state.saveError && reloadError && (
                <div className="sf-editor-banner" data-tone="error" role="alert">
                  <div className="sf-editor-banner-main">
                    <WarningOutlined aria-hidden />
                    <span>{reloadError}</span>
                  </div>
                  <div className="sf-editor-banner-actions">
                    <Button
                      size="small"
                      className="sf-stable-loading"
                      disabled={buffer.state.saving || reloadingDiff}
                      loading={reloadingDiff}
                      onClick={() => void handleReloadDiff()}
                    >
                      {displayLabels.reloadDiff}
                    </Button>
                  </div>
                </div>
              )}
              {!reloadError && retainedReadErrorMessage && (
                <div className="sf-editor-banner" data-tone="error" role="alert">
                  <div className="sf-editor-banner-main">
                    <WarningOutlined aria-hidden />
                    <span>{retainedReadErrorMessage}</span>
                  </div>
                </div>
              )}
              <div className="sf-diff-meta-bar">
                {heading && <h4 title={resolvedBase}>{heading}</h4>}
                {result.file.original && <span>From {result.file.original}</span>}
                <Layers file={result.file} layer={layer} committed={result.committed_layer} />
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
              {result.file.diagnostic && <div role="alert">{result.file.diagnostic}</div>}
              <div className="sf-diff-viewport">
                <div
                  id={sectionsId}
                  className="sf-diff-sections"
                  ref={overview.setScrollerRef}
                  data-has-ruler={overview.hasRuler ? 'true' : undefined}
                >
                  <ChunkErrorBoundary errorTitle={rendererFailure}>
                    <Suspense fallback={<Spin />}>
                      {displayedSections.map(({ section, isWorking, key }, sectionIndex) => {
                        const showSectionTitle = displayedSections.length > 1;
                        const registerSectionEl = (node: HTMLElement | null) => {
                          if (node) sectionElementsRef.current.set(key, node);
                          else sectionElementsRef.current.delete(key);
                        };
                        return (
                          <section
                            key={key}
                            ref={registerSectionEl}
                            className="sf-diff-section"
                            data-section={section.section}
                          >
                            {showSectionTitle && (
                              <h5 className="sf-diff-section-title">
                                {sectionLabels[section.section]}
                              </h5>
                            )}
                            {section.metadata_note && (
                              <div className="sf-diff-meta-note">{section.metadata_note}</div>
                            )}
                            {section.kind === 'text' ? (
                              isWorking ? (
                                <LazyCodeDiffSurface
                                  menuOptions={menuOptions}
                                  onLineTarget={updateLineTarget}
                                  navigation={
                                    onJump && exposed && !deleted && buffer.state.savedHash
                                      ? {
                                          source: { target, root, path },
                                          path,
                                          revision: codeRevision(buffer),
                                          onJump: (destination, origin) => {
                                            const position = snapshot();
                                            const originRange = toCodePosition(origin);
                                            if (position)
                                              onJump(destination, originRange, {
                                                ...position,
                                                originRange,
                                              });
                                          },
                                        }
                                      : undefined
                                  }
                                  visitId={visitId}
                                  onRevealApplied={onRevealConsumed ?? history.acknowledgeReveal}
                                  navigationReveal={
                                    buffer.state.savedHash ? navigationReveal : undefined
                                  }
                                  revealFirstChange={revealFirst && sectionIndex === 0}
                                  oldDoc={editableOldDoc}
                                  newDoc={buffer.state.currentDoc}
                                  externalSyncVersion={buffer.state.externalSyncVersion}
                                  oldName={section.old_name ?? path}
                                  newName={section.new_name ?? path}
                                  editable
                                  layout={activeLayout}
                                  lineWrap={overflow === 'wrap'}
                                  expandUnchanged={expanded}
                                  extensions={findExtensions}
                                  onLayoutChange={overview.scheduleMeasure}
                                  handleRef={getSectionBinder(key)}
                                  onSurfaceReady={bumpSurfaceVersion}
                                  onExpandUnchanged={expandAllUnchanged}
                                  onDocChange={buffer.applyDocChange}
                                  onSave={() => void handleSave()}
                                />
                              ) : (
                                <ReadOnlyTextSection
                                  menuOptions={menuOptions}
                                  onLineTarget={updateLineTarget}
                                  revealFirstChange={revealFirst && sectionIndex === 0}
                                  section={section}
                                  layout={activeLayout}
                                  lineWrap={overflow === 'wrap'}
                                  expandUnchanged={expanded}
                                  extensions={findExtensions}
                                  onLayoutChange={overview.scheduleMeasure}
                                  handleRef={getSectionBinder(key)}
                                  onSurfaceReady={bumpSurfaceVersion}
                                  onExpandUnchanged={expandAllUnchanged}
                                />
                              )
                            ) : section.kind === 'metadata' ? (
                              <pre className="sf-diff-plain-patch" data-diff-plain-key={key}>
                                {section.plain_patch ?? ''}
                              </pre>
                            ) : (
                              <p className="sf-diff-unavailable">
                                {section.diagnostic ??
                                  (result.file.preview !== 'text'
                                    ? displayLabels.previewUnavailableWithReason(
                                        previews[result.file.preview].toLowerCase(),
                                      )
                                    : displayLabels.previewUnavailable)}
                              </p>
                            )}
                          </section>
                        );
                      })}
                    </Suspense>
                  </ChunkErrorBoundary>
                </div>
                {hasDisplayControls && (
                  <DiffOverviewScrollbar
                    store={overview.store}
                    scrollerRef={overview.scrollerRef}
                    controlsId={sectionsId}
                    onSelectMarker={overview.selectMarker}
                  />
                )}
              </div>
            </div>
          )}
        </div>
        <FindBarBoundary open={findOpen} onClose={() => closeFind(true)}>
          <LazyDiffFindBar
            fieldRef={findFocus.fieldRef}
            ownerId={findOwnerId}
            isForegroundOwner={isForegroundOwner}
            query={findQuery}
            sections={searchableSections}
            layout={activeLayout}
            lineWrap={overflow === 'wrap'}
            surfaceVersion={surfaceVersion}
            sectionHandlesRef={sectionHandlesRef}
            sectionsContainerRef={overview.scrollerRef}
            onCodeFindExtensions={setFindExtensions}
            onQueryChange={setFindQuery}
            onClose={() => closeFind(true)}
          />
        </FindBarBoundary>
      </div>
    </section>
  );
}
