import { lazy, Suspense, useState } from 'react';
import { ProjectMemoryTab } from '../memory/ProjectMemoryTab';
import { ChunkErrorBoundary, ChunkLoading } from '../ui/ChunkErrorBoundary';
import { ProjectDialog } from './ProjectDialog';
import { ProjectGeneral } from './ProjectGeneral';
import { ProjectSetupScript } from './ProjectSetupScript';
import { ProjectTabs } from './ProjectTabs';
import { ProjectWorktreesPanel } from './ProjectWorktreesPanel';
import './project-settings-modal.css';
import '../settings/settings-tabs-overflow.css';

/** Top-level views in project settings. */
type ProjectSettingsTab =
  'general' | 'worktrees' | 'setup' | 'memory' | 'git' | 'titles' | 'suggestions';

/** Defer Git and chat generation settings until their project tabs open. */
const ProjectGitSettingsTab = lazy(() => import('../settings/ProjectGitSettingsTab'));
const ProjectChatTitleSettingsTab = lazy(() => import('../settings/ProjectChatTitleSettingsTab'));

/** Settings shared by Git projects and plain directories. */
const GENERAL_TAB = { key: 'general', label: 'General' } as const;
const MEMORY_TAB = { key: 'memory', label: 'Memory' } as const;
/** Per-project chat title instructions override tab available on all registered projects. */
const TITLES_TAB = { key: 'titles', label: 'Chat titles' } as const;
/** Prompt overrides are available for registered projects only. */
const SUGGESTIONS_TAB = { key: 'suggestions', label: 'Prompt suggestions' } as const;
const SUGGESTIONS_LOAD_ERROR = 'Prompt suggestion settings could not be loaded.';

/** Fixed tab order and visible labels for Git repositories. */
const TABS = [
  GENERAL_TAB,
  { key: 'worktrees', label: 'Worktrees' },
  { key: 'setup', label: 'Setup script' },
  MEMORY_TAB,
  { key: 'git', label: 'Git writing' },
] as const;

/** Dialog class enabling horizontal scrolling across project settings tabs on narrow screens. */
const PROJECT_SETTINGS_DIALOG_CLASS = 'sf-project-settings-dialog';
/** Chunk error title when the lazy project chat titles tab fails to load. */
const CHAT_TITLES_LOAD_ERROR = 'Chat titles settings could not be loaded.';

/** A project management surface separate from chat launch. */
export default function ProjectSettingsModal({
  projectKey,
  name,
  path,
  homePath,
  isGit,
  registered,
  memoryExcluded,
  onClose,
  onWorkspaceChanged,
  onManageGroups,
}: {
  /** Canonical project identity. */
  projectKey: string;
  /** Project name available at the opening surface. */
  name?: string;
  /** Canonical folder shown alongside the editable label. */
  path?: string;
  /** Whether Git-only settings are available. */
  isGit: boolean;
  /** Whether the project is registered (enabling project-scoped chat title overrides). */
  registered: boolean;
  /** Whether memory is excluded according to the opening project row. */
  memoryExcluded: boolean;
  /** Home directory for path abbreviation. */
  homePath?: string;
  /** Refreshes other workspace consumers after a mutation. */
  onWorkspaceChanged?: () => void;
  /** Opens global Settings directly on the Project groups tab. */
  onManageGroups?: () => void;
  /** Dismisses settings. */
  onClose: () => void;
}) {
  const [view, setView] = useState<ProjectSettingsTab | 'import'>('general');
  const tab = view === 'import' ? 'worktrees' : view;
  // Keep generation forms mounted so in-flight saves, drafts, and errors survive tab switches.
  const [titlesMounted, setTitlesMounted] = useState(false);
  if (registered && tab === 'titles' && !titlesMounted) {
    setTitlesMounted(true);
  }
  const [suggestionsMounted, setSuggestionsMounted] = useState(false);
  if (registered && tab === 'suggestions' && !suggestionsMounted) setSuggestionsMounted(true);
  const visibleTabs = [
    ...(isGit ? TABS : [GENERAL_TAB, MEMORY_TAB]),
    ...(registered ? [TITLES_TAB, SUGGESTIONS_TAB] : []),
  ];
  return (
    <ProjectDialog
      title={name ? `Project settings · ${name}` : 'Project settings'}
      fixed
      width={800}
      className={PROJECT_SETTINGS_DIALOG_CLASS}
      onClose={onClose}
    >
      <ProjectTabs label="Project settings" tabs={visibleTabs} active={tab} onSelect={setView} />
      <ProjectGeneral
        projectKey={projectKey}
        name={name ?? ''}
        path={path}
        homePath={homePath}
        active={tab === 'general'}
        onManageGroups={
          onManageGroups
            ? () => {
                onClose();
                onManageGroups();
              }
            : undefined
        }
        onSaved={onWorkspaceChanged}
        onClose={onClose}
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
      {isGit && tab === 'git' && (
        <ChunkErrorBoundary errorTitle="Git writing settings could not be loaded.">
          <Suspense fallback={<ChunkLoading />}>
            <ProjectGitSettingsTab projectKey={projectKey} onClose={onClose} />
          </Suspense>
        </ChunkErrorBoundary>
      )}
      {registered && titlesMounted && (
        <div
          role="tabpanel"
          id="sf-project-titles-panel"
          aria-labelledby="sf-project-titles-tab"
          className="sf-project-settings-panel"
          hidden={tab !== 'titles'}
        >
          <ChunkErrorBoundary errorTitle={CHAT_TITLES_LOAD_ERROR}>
            <Suspense fallback={<ChunkLoading />}>
              <ProjectChatTitleSettingsTab
                projectKey={projectKey}
                projectName={name}
                onClose={onClose}
              />
            </Suspense>
          </ChunkErrorBoundary>
        </div>
      )}
      {registered && suggestionsMounted && (
        <div
          role="tabpanel"
          id="sf-project-suggestions-panel"
          aria-labelledby="sf-project-suggestions-tab"
          className="sf-project-settings-panel"
          hidden={tab !== 'suggestions'}
        >
          <ChunkErrorBoundary errorTitle={SUGGESTIONS_LOAD_ERROR}>
            <Suspense fallback={<ChunkLoading />}>
              <ProjectChatTitleSettingsTab
                suggestions
                projectKey={projectKey}
                projectName={name}
                onClose={onClose}
              />
            </Suspense>
          </ChunkErrorBoundary>
        </div>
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
