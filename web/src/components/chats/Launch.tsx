import { lazy, useLayoutEffect, useRef } from 'react';
import { Link, useLocation, useNavigate } from 'react-router';
import { useNavigationHistory } from '../../state/NavigationHistoryContext';
import { taskDestination } from '../../state/useReview';
import type { LaunchPreset, Workbench } from '../../state/useWorkbench';
import { ProjectDialogBoundary } from '../projects/ProjectDialogs';

/** Labels for the launch dialog and pending or recovered creation. */
const title = 'New chat';
const openCreated = 'Open new chat';
const launchPending = 'Launch pending';

/** Loads checkout and orchestrator form controls when the operator opens the launcher. */
const LaunchDialog = lazy(() => import('./LaunchDialog'));

/** Shared launch dialog for project and checkout presets, with receipt recovery. */
export function Launch({
  homePath,
  work,
  preset,
  dismiss,
  showNotice,
  projectSearch,
}: {
  /** Home directory used for display paths. */
  homePath?: string;
  work: Workbench;
  /** Selected launch target; absence keeps the dialog closed. */
  preset?: LaunchPreset;
  /** Dismisses any overlay after navigation. */
  dismiss: () => void;
  /** Keep the active sidebar informed of a pending or recovered creation. */
  showNotice: boolean;
  /** Query of the current Project View, if any. */
  projectSearch?: string;
}) {
  const destination = (id: string) => taskDestination(id, projectSearch ?? '');
  function close() {
    work.report('create');
    work.setLaunchPreset(undefined);
  }
  const history = useNavigationHistory();
  const location = useLocation();
  const navigate = useNavigate();
  const latest = useRef(work);
  useLayoutEffect(() => {
    latest.current = work;
  }, [work]);
  function openCreatedTask(id: string) {
    const dest = destination(id);
    const run = () => {
      if (latest.current.local.created === id) latest.current.acknowledgeCreation();
      close();
      dismiss();
    };
    if (dest === location.pathname + location.search) return run();
    const state = history.buildPushState();
    history.stageCommand({ targetVisitId: state.nav.visitId, run });
    void navigate(dest, { state });
  }
  const recovered = work.local.created && (
    <Link
      to={destination(work.local.created)}
      onClick={(event) => {
        if (event.button || event.ctrlKey || event.metaKey || event.shiftKey || event.altKey)
          return;
        event.preventDefault();
        if (work.local.created) openCreatedTask(work.local.created);
      }}
    >
      {openCreated}
    </Link>
  );
  return (
    <>
      {showNotice && !preset && (work.pending('create') || recovered) && (
        <div className="sf-launch-notice">
          {work.pending('create') && <small>{launchPending}</small>}
          {recovered}
        </div>
      )}
      {preset && (
        <ProjectDialogBoundary title={title} onClose={close} modalLoading={false}>
          <LaunchDialog
            work={work}
            title={title}
            homePath={homePath}
            preset={preset}
            close={close}
            openCreatedTask={openCreatedTask}
            recovered={recovered || undefined}
          />
        </ProjectDialogBoundary>
      )}
    </>
  );
}
