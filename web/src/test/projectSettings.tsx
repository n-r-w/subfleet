import { ConfigProvider } from 'antd';
import { type ComponentProps, useState } from 'react';
import { useSearchParams } from 'react-router';
import ProjectSettings from '../components/projects/ProjectSettings';
import { useProjectCounts } from '../components/projects/worktreeCounts';
import { useProjectStatus } from '../components/projects/worktreeOverview';
import SettingsModal, { type SettingsTab } from '../components/settings/SettingsModal';
import type { NotificationPreferences } from '../state/useNotifications';
import { NavigationRouter } from './NavigationRouter';

/** No-op browser notification stub for tests mounting SettingsModal. */
const stubNotifications: NotificationPreferences = {
  enabled: true,
  intervalSeconds: 3,
  setEnabled: () => {},
  setIntervalSeconds: () => {},
};

/** Stateful SettingsModal host used by tests exercising global shared save controls. */
function GlobalSettingsHost({
  initialTab,
  onClose,
}: {
  /** Initially selected settings tab. */ initialTab: SettingsTab;
  /** Invoked when SettingsModal confirms dismissal. */ onClose?: () => void;
}) {
  const [tab, setTab] = useState<SettingsTab>(initialTab);
  return (
    <ConfigProvider theme={{ token: { motion: false } }}>
      <SettingsModal
        activeTab={tab}
        onSelectTab={setTab}
        sending={['queue', () => {}]}
        notifications={stubNotifications}
        onClose={onClose ?? (() => {})}
      />
    </ConfigProvider>
  );
}

/** Mount a global settings form inside SettingsModal with its real shared save controls. */
export function globalPreferences(tab: SettingsTab, onClose?: () => void) {
  return <GlobalSettingsHost initialTab={tab} onClose={onClose} />;
}

/** Scope inventory fixtures to tests that actually visit the checkout list. */
export function ProjectSettingsView(props: Omit<ComponentProps<typeof ProjectSettings>, 'roster'>) {
  const [query] = useSearchParams();
  const enabled = query.get('tab') === 'worktrees';
  const counts = useProjectCounts(props.project.key, enabled, props.project.is_git);
  const roster = useProjectStatus(
    props.project.key,
    counts,
    props.project.is_git,
    enabled,
    enabled,
  );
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
