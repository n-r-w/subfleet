import { CloseOutlined, MenuOutlined } from '@ant-design/icons';
import { Input } from 'antd';
import {
  type ComponentProps,
  useCallback,
  useContext,
  useEffect,
  useLayoutEffect,
  useRef,
  useState,
} from 'react';
import { useNavigate, useParams, useSearchParams } from 'react-router';
import type { DiffOptions } from '../../api/client';
import { type WorkspaceTarget, workspaceTargetKey } from '../../api/types';
import { useDirtyGuard } from '../../state/DirtyGuardContext';
import {
  buildDiffRoute,
  type DiffSelection,
  diffViewKey,
  parseDiffSelection,
} from '../../state/diffRoute';
import { ThemeModeContext } from '../../state/theme';
import { ExternalEditorProvider } from '../../state/useExternalEditor';
import { LiveWorkspaceProvider, useLiveWorkspace } from '../../state/useLiveWorkspace';
import { useWebStream } from '../../state/useWebStream';
import { hasVisibleOverlayPopup } from '../ui/overlayPopup';
import { IconButton } from '../ui/ViewHeader';
import { ChangesTree } from './ChangesTree';
import { restrictedPathsNotice } from './changeFiles';
import { DiffView } from './DiffView';
import { Problem, useCheckout } from './useCheckout';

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
  return <MonitoredDiff key={workspaceTargetKey(target)} selection={selection} target={target} />;
}

/** Subscribes only to monitoring for this standalone comparison. */
function MonitoredDiff(props: ComponentProps<typeof StandaloneDiff>) {
  const monitor = useLiveWorkspace();
  useWebStream({ monitor, monitorOnly: true });
  return (
    <LiveWorkspaceProvider.Provider value={monitor}>
      <StandaloneDiff {...props} />
    </LiveWorkspaceProvider.Provider>
  );
}

/** Hosts the patch alongside a read-only list of changes for the same checkout. */
function StandaloneDiff({
  selection,
  target,
}: {
  /** Comparison from the standalone locator. */ selection: DiffSelection;
  /** Task or project checkout to revalidate. */ target: WorkspaceTarget;
}) {
  const theme = useContext(ThemeModeContext);
  const navigate = useNavigate();
  const { confirmNavigation } = useDirtyGuard();
  const { base, commit, root, uncommitted, baseDir } = selection;
  const checkout = useCheckout(target, undefined, true, 0, { base, commit });
  const [search, setSearch] = useState('');
  const [narrow, setNarrow] = useState(() => window.innerWidth < narrowWidth);
  const [collapsed, setCollapsed] = useState(narrow);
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
    if (!overlay) return;
    const dismissOnEscape = (event: KeyboardEvent) => {
      if (
        event.key !== 'Escape' ||
        event.defaultPrevented ||
        event.isComposing ||
        hasVisibleOverlayPopup()
      ) {
        return;
      }
      event.preventDefault();
      dismiss();
    };
    window.addEventListener('keydown', dismissOnEscape);
    return () => window.removeEventListener('keydown', dismissOnEscape);
  }, [overlay, dismiss]);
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
    if (diffViewKey(target, next) === diffViewKey(target, selection)) {
      if (narrow) setCollapsed(true);
      return;
    }
    confirmNavigation(() => {
      if (narrow) setCollapsed(true);
      void navigate(buildDiffRoute(target, next));
    });
  };
  return (
    <ExternalEditorProvider hostUser={changes?.host_user}>
      <main className="sf-standalone-diff">
        <DiffView
          selection={selection}
          selectDiff={open}
          target={target}
          checkout={checkout}
          theme={theme}
          search={search}
          exposed={!overlay}
          changesToggle={
            !checkout.isError && (
              <IconButton
                ref={toggle}
                icon={<MenuOutlined />}
                label={collapsed ? changesLabels.show : changesLabels.hide}
                aria-expanded={!collapsed}
                aria-controls="standalone-diff-changes"
                onClick={() => {
                  if (collapsed && narrow) {
                    overlayInvokerRef.current =
                      document.activeElement instanceof HTMLElement
                        ? document.activeElement
                        : toggle.current;
                  }
                  setCollapsed(!collapsed);
                }}
              />
            )
          }
        />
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
