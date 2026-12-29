import { lazy } from 'react';
import { Link } from 'react-router';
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
  const recovered = work.local.created && (
    <Link
      to={destination(work.local.created)}
      onClick={() => {
        close();
        work.acknowledgeCreation();
        dismiss();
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
            dismiss={dismiss}
            destination={destination}
            recovered={recovered || undefined}
          />
        </ProjectDialogBoundary>
      )}
    </>
  );
}
