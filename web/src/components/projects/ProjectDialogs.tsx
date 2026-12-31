import { lazy, type ReactNode, Suspense } from 'react';
import type { Project, TaskCard } from '../../api/types';
import { ChunkErrorBoundary, ChunkLoading } from '../ui/ChunkErrorBoundary';
import { ProjectDialog } from './ProjectDialog';

/** Titles shared by the loading and error surfaces. */
const addTitle = 'Add project';
const settingsTitle = 'Project settings';

/** Project dialogs load on demand and share independent modal recovery. */
const AddProjectModal = lazy(() => import('./AddProjectModal'));
const ProjectSettingsModal = lazy(() => import('./ProjectSettingsModal'));

/** Identifies the open project dialog and the project being edited, if any. */
export type OpenProjectDialog =
  { kind: 'add' } | { kind: 'settings'; project: TaskCard['project'] };

/** Keeps the normal close affordance during loading and chunk failure. */
export function ProjectDialogBoundary({
  title,
  onClose,
  children,
  modalLoading = true,
}: {
  /** Title shared by the fallback and loaded dialog. */
  title: string;
  /** Closes the dialog independently of its import. */
  onClose: () => void;
  /** Lazy workspace dialog. */
  children: ReactNode;
  /** Whether loading should take focus before the real dialog is mounted. */
  modalLoading?: boolean;
}) {
  const wrap = (content: ReactNode) => (
    <ProjectDialog title={title} fixed onClose={onClose}>
      {content}
    </ProjectDialog>
  );
  return (
    <ChunkErrorBoundary errorTitle={`${title} could not be loaded.`} wrapFallback={wrap}>
      <Suspense fallback={modalLoading ? wrap(<ChunkLoading />) : <ChunkLoading />}>
        {children}
      </Suspense>
    </ChunkErrorBoundary>
  );
}

/** Renders only the requested project dialog and keeps its chunk deferred until opened. */
export function ProjectDialogs({
  dialog,
  homePath,
  activeGroupIds,
  onManageGroups,
  onClose,
  onAdded,
  onWorkspaceChanged,
}: {
  /** Currently open project dialog, if any. */
  dialog?: OpenProjectDialog;
  /** Home directory used to abbreviate checkout paths. */
  homePath?: string;
  /** Active non-virtual project group IDs pre-filled when adding a project. */
  activeGroupIds?: readonly string[];
  /** Opens global Settings directly on the Project groups tab. */
  onManageGroups?: () => void;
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
        <AddProjectModal
          initialGroupIds={activeGroupIds}
          onManageGroups={onManageGroups}
          onClose={onClose}
          onAdded={onAdded}
        />
      </ProjectDialogBoundary>
    );
  }
  return (
    <ProjectDialogBoundary
      key={`settings:${dialog.project.key}`}
      title={settingsTitle}
      onClose={onClose}
    >
      <ProjectSettingsModal
        projectKey={dialog.project.key}
        name={dialog.project.name}
        path={dialog.project.path}
        isGit={dialog.project.is_git}
        registered={dialog.project.registered}
        memoryExcluded={dialog.project.memory_excluded}
        homePath={homePath}
        onManageGroups={onManageGroups}
        onClose={onClose}
        onWorkspaceChanged={onWorkspaceChanged}
      />
    </ProjectDialogBoundary>
  );
}
