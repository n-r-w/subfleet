import { useState } from 'react';
import { ProjectDialog } from './ProjectDialog';
import { ProjectSetupScript } from './ProjectSetupScript';
import { ProjectTabs } from './ProjectTabs';
import { ProjectWorktreesPanel } from './ProjectWorktreesPanel';

/** Top-level views in project settings. */
type ProjectSettingsTab = 'worktrees' | 'setup';

/** Fixed tab order and visible labels. */
const TABS = [
  { key: 'worktrees', label: 'Worktrees' },
  { key: 'setup', label: 'Setup script' },
] as const;

/** A project management surface separate from chat launch. */
export default function ProjectSettingsModal({
  projectKey,
  name,
  homePath,
  onClose,
  onWorkspaceChanged,
}: {
  /** Canonical project identity. */
  projectKey: string;
  /** Project name available at the opening surface. */
  name?: string;
  /** Home directory for path abbreviation. */
  homePath?: string;
  /** Refreshes other workspace consumers after a mutation. */
  onWorkspaceChanged?: () => void;
  /** Dismisses settings. */
  onClose: () => void;
}) {
  const [view, setView] = useState<ProjectSettingsTab | 'import'>('worktrees');
  const tab = view === 'import' ? 'worktrees' : view;
  return (
    <ProjectDialog
      title={name ? `Project settings · ${name}` : 'Project settings'}
      fixed
      width={800}
      onClose={onClose}
    >
      <ProjectTabs label="Project settings" tabs={TABS} active={tab} onSelect={setView} />
      <ProjectWorktreesPanel
        projectKey={projectKey}
        homePath={homePath}
        active={tab === 'worktrees'}
        importing={view === 'import'}
        onImportChange={(open) => setView(open ? 'import' : 'worktrees')}
        onChanged={onWorkspaceChanged}
        onClose={onClose}
      />
      <ProjectSetupScript
        projectKey={projectKey}
        active={tab === 'setup'}
        onSaved={onWorkspaceChanged}
        onClose={onClose}
      />
    </ProjectDialog>
  );
}
