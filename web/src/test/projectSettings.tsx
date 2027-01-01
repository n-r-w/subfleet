import type { ComponentProps } from 'react';
import { useSearchParams } from 'react-router';
import ProjectSettings from '../components/projects/ProjectSettings';
import { useProjectRoster } from '../state/useProjectWorkspace';
import { NavigationRouter } from './NavigationRouter';

/** Scope inventory fixtures to tests that actually visit the checkout list. */
export function ProjectSettingsView(props: Omit<ComponentProps<typeof ProjectSettings>, 'roster'>) {
  const [query] = useSearchParams();
  const enabled = query.get('tab') === 'worktrees';
  const roster = useProjectRoster(props.project.key, enabled, props.project.is_git, enabled);
  return <ProjectSettings {...props} roster={roster} />;
}

/** Mount a project form with its real shared save controls. */
export function projectPreferences(key: string, tab: string) {
  return (
    <NavigationRouter initialEntries={[`/projects/${encodeURIComponent(key)}?tab=${tab}`]}>
      <ProjectSettingsView
        project={{
          key,
          name: 'Alpha',
          path: '/repo',
          is_git: true,
          registered: true,
          memory_excluded: false,
        }}
        count={1}
        onSelectCheckout={() => {}}
      />
    </NavigationRouter>
  );
}
