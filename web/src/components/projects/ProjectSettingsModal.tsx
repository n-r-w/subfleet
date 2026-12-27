import { useState } from 'react';
import { ProjectMemoryTab } from '../memory/ProjectMemoryTab';
import { ProjectDialog } from './ProjectDialog';
import { ProjectSetupScript } from './ProjectSetupScript';
import { ProjectTabs } from './ProjectTabs';
import { ProjectWorktreesPanel } from './ProjectWorktreesPanel';

/** Top-level views in project settings. */
type ProjectSettingsTab = 'worktrees' | 'setup' | 'memory';

/** The one settings panel available for any directory. */
const MEMORY_TAB = { key: 'memory', label: 'Memory' } as const;

/** Fixed tab order and visible labels. */
const TABS = [
  { key: 'worktrees', label: 'Worktrees' },
  { key: 'setup', label: 'Setup script' },
  MEMORY_TAB,
] as const;

/** A project management surface separate from chat launch. */
export default function ProjectSettingsModal({
  projectKey,
  name,
  homePath,
  isGit,
  memoryExcluded,
  onClose,
  onWorkspaceChanged,
}: {
  /** Canonical project identity. */
  projectKey: string;
  /** Project name available at the opening surface. */
  name?: string;
  /** Whether Git-only settings are available. */
  isGit: boolean;
  /** Whether memory is excluded according to the opening project row. */
  memoryExcluded: boolean;
  /** Home directory for path abbreviation. */
  homePath?: string;
  /** Refreshes other workspace consumers after a mutation. */
  onWorkspaceChanged?: () => void;
  /** Dismisses settings. */
  onClose: () => void;
}) {
  const [view, setView] = useState<ProjectSettingsTab | 'import'>(isGit ? 'worktrees' : 'memory');
  const tab = view === 'import' ? 'worktrees' : view;
  return (
    <ProjectDialog
      title={name ? `Project settings · ${name}` : 'Project settings'}
      fixed
      width={800}
      onClose={onClose}
    >
      <ProjectTabs
        label="Project settings"
        tabs={isGit ? TABS : [MEMORY_TAB]}
        active={tab}
        onSelect={setView}
      />
      {isGit && (
        <>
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
        </>
      )}
      {tab === 'memory' && (
        <ProjectMemoryTab
          projectKey={projectKey}
          memoryExcluded={memoryExcluded}
          onChanged={onWorkspaceChanged}
          onClose={onClose}
        />
      )}
    </ProjectDialog>
  );
}
