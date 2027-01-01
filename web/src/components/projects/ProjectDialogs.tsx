import { lazy, type ReactNode, Suspense } from 'react';
import type { Project } from '../../api/types';
import { ChunkErrorBoundary, ChunkLoading } from '../ui/ChunkErrorBoundary';
import { ProjectDialog } from './ProjectDialog';

/** Titles shared by the loading and error surfaces. */
const addTitle = 'Add project';

/** Project dialogs load on demand and share independent modal recovery. */
const AddProjectModal = lazy(() => import('./AddProjectModal'));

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
  open,
  activeGroupIds,
  onManageGroups,
  onClose,
  onAdded,
}: {
  /** Whether the registration dialog is requested. */ open: boolean;

  /** Active non-virtual project group IDs pre-filled when adding a project. */
  activeGroupIds?: readonly string[];
  /** Opens global Settings directly on the Project groups tab. */
  onManageGroups?: () => void;
  /** Dismisses the active project dialog. */
  onClose: () => void;
  /** Reveals a newly registered project. */
  onAdded: (project: Project) => void;
}) {
  if (!open) return null;

  return (
    <ProjectDialogBoundary title={addTitle} onClose={onClose}>
      <AddProjectModal
        initialGroupIds={activeGroupIds}
        onManageGroups={onManageGroups}
        onClose={onClose}
        onAdded={onAdded}
      />
    </ProjectDialogBoundary>
  );
}
