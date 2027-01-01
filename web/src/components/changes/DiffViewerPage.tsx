import { CloseOutlined, MenuOutlined } from '@ant-design/icons';
import { useQueryClient } from '@tanstack/react-query';
import { Input } from 'antd';
import {
  type ComponentProps,
  lazy,
  Suspense,
  useCallback,
  useContext,
  useEffect,
  useLayoutEffect,
  useRef,
  useState,
} from 'react';
import { useLocation, useNavigate, useParams, useSearchParams } from 'react-router';
import type { DiffOptions } from '../../api/client';
import type { WebFileResponse } from '../../api/types';
import { type WorkspaceTarget, workspaceTargetKey } from '../../api/types';
import {
  buildDiffRoute,
  type DiffSelection,
  diffGrantHash,
  diffViewKey,
  parseDiffSelection,
  parseStandaloneDiffGrant,
} from '../../state/diffRoute';
import { purgeFileGrantQueries } from '../../state/fileQueries';
import { useNavigationHistory } from '../../state/NavigationHistoryContext';
import { navigationDocumentKey } from '../../state/navigationHistory';
import type { EntryPosition } from '../../state/navigationPositions';
import { ThemeModeContext } from '../../state/theme';
import { ExternalEditorProvider } from '../../state/useExternalEditor';
import { isWorkspaceFileQuery, matchesRemovedWorkspace } from '../../state/useFileBrowser';
import { LiveWorkspaceProvider, useLiveWorkspace } from '../../state/useLiveWorkspace';
import { useWebStream } from '../../state/useWebStream';
import { toCodePosition } from '../codenav/host';
import type { CodeLocation, CodePosition } from '../codenav/types';
import { ChunkErrorBoundary, ChunkLoading } from '../ui/ChunkErrorBoundary';
import { hasVisibleOverlayPopup } from '../ui/overlayPopup';
import { IconButton, ViewHeader } from '../ui/ViewHeader';
import { ChangesTree } from './ChangesTree';
import { restrictedPathsNotice } from './changeFiles';
import { DiffView } from './DiffView';
import { Problem, useCheckout } from './useCheckout';

/** Only granted destinations need the standalone file viewer. */
const LazyInspection = lazy(() =>
  import('../fileviewer/FileViewer').then(({ FileInspection }) => ({ default: FileInspection })),
);
/** Heading while the granted file viewer loads. */
const navigationFileTitle = 'File viewer';

/** Below this viewport width Changes opens as an overlay rather than a dock. */
const narrowWidth = 920;
/** Standalone sidebar action and accessible control names. */
const changesLabels = {
  hide: 'Hide Changes',
  show: 'Show Changes',
  dismiss: 'Dismiss Changes',
  filter: 'Filter paths',
};

/** A direct route has no authority until its checkout can be verified by the daemon. */
export function DiffViewerPage() {
  const { taskId, projectKey } = useParams();
  const [params] = useSearchParams();
  const { hash } = useLocation();
  const grant = parseStandaloneDiffGrant(params, hash);
  const selection = parseDiffSelection(params);
  const target: WorkspaceTarget | undefined = taskId
    ? { kind: 'task', taskId, sessionId: params.get('worktree') || undefined }
    : projectKey
      ? { kind: 'project', projectKey, worktreeId: params.get('checkout') || undefined }
      : undefined;
  if (!selection || !target)
    return (
      <main className="sf-diff-route-error">
        <Problem error={Error('Invalid diff link. Open the comparison again from Changes.')} />
      </main>
    );
  return (
    <MonitoredDiff
      grant={grant}
      key={workspaceTargetKey(target)}
      selection={selection}
      target={target}
    />
  );
}

/** Subscribes only to monitoring for this standalone comparison. */
function MonitoredDiff(props: ComponentProps<typeof StandaloneDiff>) {
  const monitor = useLiveWorkspace();
  const client = useQueryClient();
  const [revoked, setRevoked] = useState<string>();
  useWebStream({
    monitor,
    monitorOnly: true,
    onGrantInvalid: setRevoked,
    onMonitorRemoved: (items) => {
      if (!props.grant) return;
      const key = ['webFile', props.grant.token];
      const file = client.getQueryData<WebFileResponse>(key);
      if (
        file &&
        items.some((item) =>
          isWorkspaceFileQuery(key, (owner) => matchesRemovedWorkspace(owner, item), file.origin),
        )
      ) {
        setRevoked(file.token);
        purgeFileGrantQueries(client, file.token);
      }
    },
  });
  return (
    <LiveWorkspaceProvider.Provider value={monitor}>
      <StandaloneDiff {...props} revokedToken={revoked} />
    </LiveWorkspaceProvider.Provider>
  );
}

/** Hosts the patch alongside a read-only list of changes for the same checkout. */
function StandaloneDiff({
  selection,
  target,
  grant,
  revokedToken,
}: {
  /** Active drill destination. */ grant?: ReturnType<typeof parseStandaloneDiffGrant>;
  /** Stream-confirmed grant loss. */ revokedToken?: string;
  /** Comparison from the standalone locator. */ selection: DiffSelection;
  /** Task or project checkout to revalidate. */ target: WorkspaceTarget;
}) {
  const theme = useContext(ThemeModeContext);
  const navigate = useNavigate();
  const history = useNavigationHistory();
  const location = useLocation();
  const anchors = history.getLiveStandaloneDiffAnchors();
  const back = useCallback(() => {
    const live = history.getLiveStandaloneDiffAnchors();
    if (live.coldGrantStrip)
      void navigate(buildDiffRoute(target, selection), {
        replace: true,
        state: history.buildSemanticReplaceState(),
      });
    else if (live.canBack) void navigate(-1);
  }, [history, navigate, target, selection]);
  const onBack = anchors.canBack ? back : undefined;
  const onClose =
    anchors.closePopOffset !== null || anchors.coldGrantClose
      ? () => {
          const live = history.getLiveStandaloneDiffAnchors();
          if (live.closePopOffset !== null) void navigate(-live.closePopOffset);
          else if (live.coldGrantClose)
            void navigate(buildDiffRoute(target, selection), { state: history.buildPushState() });
        }
      : undefined;
  const onJump = (destination: CodeLocation, _origin: CodePosition, snapshot: EntryPosition) => {
    const same = destination.same_file || destination.token === grant?.token;
    const dest = same
      ? location.pathname + location.search
      : buildDiffRoute(target, selection, { token: destination.token });
    const state = history.buildPushState({ kind: 'symbol', position: toCodePosition(destination) });
    history.stageJumpOrigin({
      fromVisitId: history.visitId,
      toVisitId: state.nav.visitId,
      snapshot,
    });
    void navigate(dest, { state });
  };
  const { base, commit, root, uncommitted, baseDir } = selection;
  const checkout = useCheckout(target, undefined, true, 0, { base, commit });
  const [search, setSearch] = useState('');
  const [narrow, setNarrow] = useState(() => window.innerWidth < narrowWidth);
  const [collapsed, setCollapsed] = useState(narrow);
  const previousVisit = useRef(history.visitId);
  useLayoutEffect(() => {
    if (narrow && previousVisit.current !== history.visitId) setCollapsed(true);
    previousVisit.current = history.visitId;
  }, [history.visitId, narrow]);
  const toggle = useRef<HTMLButtonElement>(null);
  const drawerRef = useRef<HTMLElement>(null);
  const overlayInvokerRef = useRef<HTMLElement | null>(null);
  const wasOverlayRef = useRef(false);
  useEffect(() => {
    const resize = () => {
      const next = window.innerWidth < narrowWidth;
      if (next && !narrow) setCollapsed(true);
      setNarrow(next);
    };
    window.addEventListener('resize', resize);
    return () => window.removeEventListener('resize', resize);
  }, [narrow]);
  const overlay = narrow && !collapsed && !checkout.isError;
  const dismiss = useCallback(() => {
    setCollapsed(true);
  }, []);
  // Move keyboard focus into the narrow Changes drawer on open and restore it once the diff leaves inert.
  useLayoutEffect(() => {
    const wasOverlay = wasOverlayRef.current;
    wasOverlayRef.current = overlay;
    if (!wasOverlay && overlay) {
      const filterInput = drawerRef.current?.querySelector<HTMLInputElement>('input');
      (filterInput ?? drawerRef.current)?.focus({ preventScroll: true });
      return;
    }
    if (wasOverlay && !overlay) {
      const invoker = overlayInvokerRef.current;
      overlayInvokerRef.current = null;
      const target = invoker?.isConnected ? invoker : toggle.current;
      target?.focus({ preventScroll: true });
    }
  }, [overlay]);
  useEffect(() => {
    if (!overlay && !onBack) return;
    const dismissOnEscape = (event: KeyboardEvent) => {
      if (
        event.key !== 'Escape' ||
        event.defaultPrevented ||
        event.isComposing ||
        hasVisibleOverlayPopup()
      ) {
        return;
      }
      if (
        !overlay &&
        event.target instanceof HTMLElement &&
        (event.target.isContentEditable ||
          event.target.closest(
            'input,textarea,select,[contenteditable="true"],[contenteditable=""]',
          ))
      )
        return;
      event.preventDefault();
      if (overlay) dismiss();
      else onBack?.();
    };
    window.addEventListener('keydown', dismissOnEscape);
    return () => window.removeEventListener('keydown', dismissOnEscape);
  }, [overlay, dismiss, onBack]);
  const changes =
    checkout.isSuccess && !checkout.isPlaceholderData && checkout.data?.root === root
      ? checkout.data
      : undefined;
  const open = (nextRoot: string, path: string, scope?: DiffOptions) => {
    const layer = scope?.layer ?? 'local';
    const next = {
      root: nextRoot,
      path,
      layer,
      base: layer === 'committed' ? scope?.base : base,
      commit: scope?.commit,
      uncommitted,
      baseDir,
    };
    if (!grant && diffViewKey(target, next) === diffViewKey(target, selection)) {
      if (narrow) setCollapsed(true);
      return;
    }
    void navigate(buildDiffRoute(target, next), { state: history.buildPushState() });
  };
  const changesToggle = !checkout.isError && (
    <IconButton
      ref={toggle}
      icon={<MenuOutlined />}
      label={collapsed ? changesLabels.show : changesLabels.hide}
      aria-expanded={!collapsed}
      aria-controls="standalone-diff-changes"
      onClick={() => {
        if (collapsed && narrow) {
          overlayInvokerRef.current =
            document.activeElement instanceof HTMLElement ? document.activeElement : toggle.current;
        }
        setCollapsed(!collapsed);
      }}
    />
  );
  const host = { onBack, onClose, onJump, changesToggle, exposed: !overlay };
  const navigation = (
    <ViewHeader
      heading={<strong>{navigationFileTitle}</strong>}
      onBack={onBack}
      onClose={onClose}
      lifecycle={changesToggle || undefined}
    />
  );
  return (
    <ExternalEditorProvider hostUser={changes?.host_user}>
      <main className="sf-standalone-diff">
        {grant ? (
          <div className="sf-diff-source" inert={overlay || undefined}>
            <ChunkErrorBoundary key={navigationDocumentKey(location)} navigation={navigation}>
              <Suspense fallback={<ChunkLoading navigation={navigation} />}>
                <LazyInspection
                  {...host}
                  {...grant}
                  revokedToken={checkout.removed ? grant.token : revokedToken}
                  registeredBase={baseDir}
                  presentation="standalone"
                  onNavigateFile={(next) => {
                    const same = next.sameDocument || next.token === grant.token;
                    const dest = same
                      ? location.pathname + location.search + diffGrantHash(next)
                      : buildDiffRoute(target, selection, next);
                    const state = history.buildPushState(
                      next.lineStart
                        ? { kind: 'lines', lineStart: next.lineStart, lineEnd: next.lineEnd }
                        : undefined,
                    );
                    void navigate(dest, { state });
                  }}
                />
              </Suspense>
            </ChunkErrorBoundary>
          </div>
        ) : (
          <DiffView
            {...host}
            selection={selection}
            selectDiff={open}
            target={target}
            checkout={checkout}
            theme={theme}
            search={search}
          />
        )}
        {overlay && (
          <button
            className="sf-standalone-changes-backdrop"
            type="button"
            tabIndex={-1}
            aria-hidden="true"
            onClick={dismiss}
          />
        )}
        {!checkout.isError && (
          <aside
            ref={drawerRef}
            className="sf-standalone-changes"
            id="standalone-diff-changes"
            aria-label="Changes"
            tabIndex={-1}
            hidden={collapsed}
          >
            <div className="sf-standalone-changes-head">
              <div className="sf-standalone-changes-title">
                <strong>Changes</strong>
                {overlay && (
                  <IconButton
                    icon={<CloseOutlined />}
                    label={changesLabels.dismiss}
                    onClick={dismiss}
                  />
                )}
              </div>
              <Input
                size="small"
                placeholder={changesLabels.filter}
                aria-label={changesLabels.filter}
                value={search}
                onChange={(event) => setSearch(event.target.value)}
                allowClear
              />
            </div>
            <div className="sf-scroll sf-standalone-changes-body">
              {changes?.restricted && <div>{restrictedPathsNotice}</div>}
              {changes && (
                <ChangesTree
                  data={changes}
                  selected={selection}
                  search={search}
                  registeredBase={baseDir}
                  uncommitted={!!uncommitted}
                  commit={commit}
                  open={open}
                />
              )}
            </div>
          </aside>
        )}
      </main>
    </ExternalEditorProvider>
  );
}
