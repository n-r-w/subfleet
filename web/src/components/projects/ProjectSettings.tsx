import { App, Button } from 'antd';
import { lazy, Suspense, useRef, useState } from 'react';
import { useLocation, useSearchParams } from 'react-router';
import type { TaskCard } from '../../api/types';
import { useNavigationHistory } from '../../state/NavigationHistoryContext';
import type { useProjectRoster } from '../../state/useProjectWorkspace';
import type { LaunchPreset } from '../../state/useWorkbench';
import { ProjectMemoryTab } from '../memory/ProjectMemoryTab';
import { ChunkErrorBoundary, ChunkLoading } from '../ui/ChunkErrorBoundary';
import { ProjectGeneral } from './ProjectGeneral';
import { ProjectSetupScript } from './ProjectSetupScript';
import { ProjectTabs } from './ProjectTabs';
import { ProjectWorktreesPanel } from './ProjectWorktreesPanel';
import { ProjectDrafts, useProjectDrafts } from './projectDrafts';
import './project-settings.css';
import '../settings/settings-tabs-overflow.css';

/** Load generation preferences on first visit. */
const GitSettings = lazy(() => import('../settings/ProjectGitSettingsTab'));
const ChatSettings = lazy(() => import('../settings/ProjectChatTitleSettingsTab'));
/** Ordered project navigation and availability. */
const tabs = [
  { key: 'worktrees', label: 'Worktrees', git: true },
  { key: 'general', label: 'General' },
  { key: 'setup', label: 'Setup script', git: true },
  { key: 'memory', label: 'Memory' },
  { key: 'git', label: 'Git writing', git: true },
  { key: 'titles', label: 'Chat titles' },
  { key: 'suggestions', label: 'Prompt suggestions' },
] as const;
/** Labels shared by navigation and draft actions. */
const labels = {
  settings: 'Project settings',
  save: 'Save',
  discard: 'Discard',
  loadError: 'Settings could not be loaded.',
};
/** Tab identifiers carried alongside checkout and Inspector state. */
type Tab = (typeof tabs)[number]['key'];
/** Keeps edited forms mounted while tabs or inline previews obscure them. */
export default function ProjectSettings({
  project,
  homePath,
  checkout,
  count,
  preview,
  roster,
  onSelectCheckout,
  onLaunch,
  onWorkspaceChanged,
  onManageGroups,
}: {
  /** Registered project shown in the center. */ project: TaskCard['project'];
  /** Home prefix for display paths. */ homePath?: string;
  /** Selected linked checkout, absent on main. */ checkout?: string;
  /** Checkout observations shared with the header. */ roster: ReturnType<typeof useProjectRoster>;
  /** Inline inspection currently conceals the settings forms. */ preview?: boolean;
  /** Number of available checkouts. */ count: number;
  /** Switches Inspector scope. */ onSelectCheckout: (id?: string) => void;
  /** Opens a scoped launch dialog while connected. */ onLaunch?: (preset: LaunchPreset) => void;
  /** Refreshes other workspace consumers after mutations. */ onWorkspaceChanged?: () => void;
  /** Opens global group management. */ onManageGroups?: () => void;
}) {
  const { message } = App.useApp();
  const history = useNavigationHistory(),
    location = useLocation();
  const directSave = useRef(false);
  const [params, setParams] = useSearchParams();
  const visible = tabs.filter((item) => project.is_git || !('git' in item));
  const tab =
    visible.find((item) => item.key === params.get('tab'))?.key ??
    (project.is_git ? 'worktrees' : 'general');
  const [visited, setVisited] = useState<Tab[]>([]);
  if (!visited.includes(tab)) setVisited([...visited, tab]);
  const [importing, setImporting] = useState(false);
  function select(next: Tab) {
    setImporting(false);
    setParams(
      (current) => {
        current.set('tab', next);
        return current;
      },
      { replace: true, state: history.buildPreferenceReplaceState(location) },
    );
  }
  const { register, dirtyTabs, save, discard, saving } = useProjectDrafts((failed) => {
    if (preview)
      void message.error(
        `Could not save ${tabs.find((item) => item.key === failed)?.label}. Close the preview to review your edits.`,
      );
    if (!preview && directSave.current && tab !== failed) select(failed);
  });
  async function saveForm() {
    directSave.current = true;
    try {
      await save();
    } finally {
      directSave.current = false;
    }
  }
  const dirty = dirtyTabs.size > 0;
  return (
    <ProjectDrafts.Provider value={register}>
      <div
        className="sf-project-settings"
        onSubmit={(event) => {
          event.preventDefault();
          void saveForm();
        }}
      >
        <ProjectTabs
          label={labels.settings}
          tabs={visible}
          active={tab}
          onSelect={select}
          dirty={dirtyTabs}
          checkoutCount={count}
        />
        {(dirty || (tab !== 'worktrees' && tab !== 'memory')) && (
          <div className="sf-project-save">
            {dirty && (
              <Button size="small" disabled={saving} onClick={discard}>
                {labels.discard}
              </Button>
            )}
            <Button
              size="small"
              type={dirty ? 'primary' : 'default'}
              disabled={!dirty}
              loading={saving}
              onClick={() => void saveForm()}
            >
              {dirtyTabs.size > 1 ? `${labels.save} (${dirtyTabs.size})` : labels.save}
            </Button>
          </div>
        )}
        <div className="sf-project-content">
          <ProjectGeneral
            projectKey={project.key}
            name={project.name}
            path={project.path}
            homePath={homePath}
            active={tab === 'general'}
            onManageGroups={onManageGroups}
            onSaved={onWorkspaceChanged}
          />
          {project.is_git && (
            <>
              <ProjectWorktreesPanel
                roster={roster}
                projectKey={project.key}
                checkout={checkout}
                onSelectCheckout={onSelectCheckout}
                onLaunch={onLaunch}
                homePath={homePath}
                active={tab === 'worktrees'}
                importing={importing}
                onImportChange={setImporting}
                onChanged={onWorkspaceChanged}
              />
              <ProjectSetupScript
                projectKey={project.key}
                active={tab === 'setup'}
                onSaved={onWorkspaceChanged}
              />
            </>
          )}
          {tab === 'memory' && (
            <ProjectMemoryTab
              projectKey={project.key}
              memoryExcluded={project.memory_excluded}
              onChanged={onWorkspaceChanged}
            />
          )}
          {visited.map((key) =>
            key === 'git' || key === 'titles' || key === 'suggestions' ? (
              <div
                key={key}
                hidden={tab !== key}
                role="tabpanel"
                id={`sf-project-${key}-panel`}
                aria-labelledby={`sf-project-${key}-tab`}
              >
                <ChunkErrorBoundary errorTitle={labels.loadError}>
                  <Suspense fallback={<ChunkLoading />}>
                    {key === 'git' ? (
                      <GitSettings projectKey={project.key} />
                    ) : (
                      <ChatSettings
                        projectKey={project.key}
                        projectName={project.name}
                        suggestions={key === 'suggestions'}
                      />
                    )}
                  </Suspense>
                </ChunkErrorBoundary>
              </div>
            ) : null,
          )}
        </div>
      </div>
    </ProjectDrafts.Provider>
  );
}
