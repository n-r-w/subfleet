import { useState } from 'react';
import { ProjectDialog } from './ProjectDialog';
import { ProjectSetupScript } from './ProjectSetupScript';
import { ProjectWorktreesPanel } from './ProjectWorktreesPanel';

/** Tabs that callers can open directly. */
export type ProjectSettingsTab = 'worktrees' | 'setup';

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
  initialTab = 'worktrees',
  onClose,
  onWorkspaceChanged,
}: {
  /** Canonical project identity. */
  projectKey: string;
  /** Project name available at the opening surface. */
  name?: string;
  /** Home directory for path abbreviation. */
  homePath?: string;
  /** Tab selected when settings open. */
  initialTab?: ProjectSettingsTab;
  /** Refreshes other workspace consumers after a mutation. */
  onWorkspaceChanged?: () => void;
  /** Dismisses settings. */
  onClose: () => void;
}) {
  const [view, setView] = useState<ProjectSettingsTab | 'import'>(initialTab);
  const tab = view === 'import' ? 'worktrees' : view;
  return (
    <ProjectDialog
      title={name ? `Project settings · ${name}` : 'Project settings'}
      fixed
      onClose={onClose}
    >
      <div role="tablist" aria-label="Project settings" className="sf-project-tabs">
        {TABS.map(({ key, label }) => (
          <button
            key={key}
            type="button"
            role="tab"
            id={`sf-project-${key}-tab`}
            aria-controls={`sf-project-${key}-panel`}
            aria-selected={tab === key}
            tabIndex={tab === key ? 0 : -1}
            onClick={() => setView(key)}
            onKeyDown={(event) => {
              if (!['ArrowLeft', 'ArrowRight', 'Home', 'End'].includes(event.key)) return;
              event.preventDefault();
              const next =
                event.key === 'Home'
                  ? 'worktrees'
                  : event.key === 'End'
                    ? 'setup'
                    : key === 'setup'
                      ? 'worktrees'
                      : 'setup';
              setView(next);
              document.getElementById(`sf-project-${next}-tab`)?.focus();
            }}
          >
            {label}
          </button>
        ))}
      </div>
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
