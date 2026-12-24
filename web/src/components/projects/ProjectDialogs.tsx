import { lazy, type ReactNode, Suspense } from 'react';
import type { Project } from '../../api/types';
import { ChunkErrorBoundary, ChunkLoading } from '../ui/ChunkErrorBoundary';
import { ProjectDialog } from './ProjectDialog';
import type { ProjectSettingsTab } from './ProjectSettingsModal';

/** Titles shared by the loading and error surfaces. */
const addTitle = 'Add project';
const settingsTitle = 'Project settings';

/** Project dialogs load on demand and share independent modal recovery. */
const AddProjectModal = lazy(() => import('./AddProjectModal'));
const ProjectSettingsModal = lazy(() => import('./ProjectSettingsModal'));

/** One project dialog at a time; the settings tab can be supplied by its opening surface. */
export type OpenProjectDialog =
  { kind: 'add' } | { kind: 'settings'; projectKey: string; initialTab?: ProjectSettingsTab };

/** Keeps the normal close affordance during loading and chunk failure. */
function ProjectDialogBoundary({
  title,
  onClose,
  children,
}: {
  /** Title shared by the fallback and loaded dialog. */
  title: string;
  /** Closes this project dialog independently of its import. */
  onClose: () => void;
  /** Lazy project dialog. */
  children: ReactNode;
}) {
  const wrap = (content: ReactNode) => (
    <ProjectDialog title={title} fixed onClose={onClose}>
      {content}
    </ProjectDialog>
  );
  return (
    <ChunkErrorBoundary errorTitle={`${title} could not be loaded.`} wrapFallback={wrap}>
      <Suspense fallback={wrap(<ChunkLoading />)}>{children}</Suspense>
    </ChunkErrorBoundary>
  );
}

/** Renders only the requested project dialog and keeps its chunk deferred until opened. */
export function ProjectDialogs({
  dialog,
  projectName,
  homePath,
  onClose,
  onAdded,
  onWorkspaceChanged,
}: {
  /** Currently open project dialog, if any. */
  dialog?: OpenProjectDialog;
  /** Cached project name available before settings load. */
  projectName?: string;
  /** Home directory used to abbreviate checkout paths. */
  homePath?: string;
  /** Dismisses the active project dialog. */
  onClose: () => void;
  /** Reveals a newly registered project. */
  onAdded: (project: Project) => void;
  /** Refreshes checkout data used elsewhere in the workbench. */
  onWorkspaceChanged: () => void;
}) {
  if (!dialog) return null;
  if (dialog.kind === 'add') {
    return (
      <ProjectDialogBoundary key={dialog.kind} title={addTitle} onClose={onClose}>
        <AddProjectModal onClose={onClose} onAdded={onAdded} />
      </ProjectDialogBoundary>
    );
  }
  return (
    <ProjectDialogBoundary
      key={`settings:${dialog.projectKey}`}
      title={settingsTitle}
      onClose={onClose}
    >
      <ProjectSettingsModal
        projectKey={dialog.projectKey}
        initialTab={dialog.initialTab}
        name={projectName}
        homePath={homePath}
        onClose={onClose}
        onWorkspaceChanged={onWorkspaceChanged}
      />
    </ProjectDialogBoundary>
  );
}
