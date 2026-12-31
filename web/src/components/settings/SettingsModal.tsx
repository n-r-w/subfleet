import { SettingOutlined } from '@ant-design/icons';
import { Button, Modal } from 'antd';
import { useState } from 'react';
import type { NotificationPreferences } from '../../state/useNotifications';
import type { QuotaController } from '../../state/useQuota';
import type { Workbench } from '../../state/useWorkbench';
import MemorySettingsSection from '../memory/MemorySettingsSection';
import { ProjectTabs } from '../projects/ProjectTabs';
import SendingPreferences from '../shell/SendingPreferences';
import { ViewHeader } from '../ui/ViewHeader';
import { ChatTitlesForm } from './ChatTitlesForm';
import { GitWritingForm } from './GitWritingForm';
import NotificationSettingsSection from './NotificationSettingsSection';
import ProjectGroupsSettings from './ProjectGroupsSettings';
import QuotaSettingsSection from './QuotaSettingsSection';
import './git-settings.css';
import './settings-modal.css';
import './settings-tabs-overflow.css';

/** Top-level global Workbench settings tabs. */
export type SettingsTab = 'general' | 'groups' | 'memory' | 'git' | 'titles' | 'suggestions';

/** Fixed tab order matching global Workbench preference groups. */
const tabs = [
  { key: 'general', label: 'General' },
  { key: 'groups', label: 'Project groups' },
  { key: 'memory', label: 'Memory & Search' },
  { key: 'git', label: 'Git writing' },
  { key: 'titles', label: 'Chat titles' },
  { key: 'suggestions', label: 'Prompt suggestions' },
] as const;

/** Tabbed modal for global Workbench preferences and search diagnostics. */
export default function SettingsModal({
  activeTab,
  onSelectTab,
  sending,
  notifications,
  quota,
  onClose,
  afterClose,
}: {
  /** Active settings tab. */ activeTab: SettingsTab;
  /** Switches to another settings tab. */ onSelectTab: (tab: SettingsTab) => void;
  /** Current message-sending preference and setter. */ sending: Workbench['sending'];
  /** Browser-local tab and sound notification preferences. */
  notifications: NotificationPreferences;
  /** Shared subscription quota controller when mounted from the live shell. */
  quota?: QuotaController;
  /** Dismisses the modal. */ onClose: () => void;
  /** Restores trigger focus after AntD modal teardown releases its focus trap. */
  afterClose?: () => void;
}) {
  // Keep form tabs mounted once opened so switching tabs preserves unsaved edits.
  const [gitMounted, setGitMounted] = useState(activeTab === 'git');
  if (activeTab === 'git' && !gitMounted) setGitMounted(true);
  const [suggestionsMounted, setSuggestionsMounted] = useState(activeTab === 'suggestions');
  if (activeTab === 'suggestions' && !suggestionsMounted) setSuggestionsMounted(true);
  const [titlesMounted, setTitlesMounted] = useState(activeTab === 'titles');
  if (activeTab === 'titles' && !titlesMounted) setTitlesMounted(true);
  return (
    <Modal
      open
      title={
        <ViewHeader
          heading={<strong>Settings</strong>}
          icon={<SettingOutlined />}
          onClose={onClose}
        />
      }
      closable={false}
      keyboard
      mask={{ closable: true }}
      onCancel={onClose}
      afterClose={afterClose}
      className="sf-project-dialog sf-settings-dialog"
      footer={null}
      width={680}
    >
      <ProjectTabs
        idPrefix="sf-settings"
        label="Settings sections"
        tabs={tabs}
        active={activeTab}
        onSelect={onSelectTab}
      />
      {activeTab === 'general' && (
        <div
          role="tabpanel"
          id="sf-settings-general-panel"
          aria-labelledby="sf-settings-general-tab"
          className="sf-settings-panel"
        >
          <div className="sf-settings-slot">
            <SendingPreferences sending={sending} />
            <NotificationSettingsSection notifications={notifications} />
            {quota && <QuotaSettingsSection quota={quota} />}
          </div>
          <div className="sf-project-footer">
            <Button size="small" onClick={onClose}>
              Close
            </Button>
          </div>
        </div>
      )}
      {activeTab === 'groups' && (
        <div
          role="tabpanel"
          id="sf-settings-groups-panel"
          aria-labelledby="sf-settings-groups-tab"
          className="sf-settings-panel"
        >
          <div className="sf-settings-slot">
            <ProjectGroupsSettings />
          </div>
          <div className="sf-project-footer">
            <Button size="small" onClick={onClose}>
              Close
            </Button>
          </div>
        </div>
      )}
      {activeTab === 'memory' && (
        <div
          role="tabpanel"
          id="sf-settings-memory-panel"
          aria-labelledby="sf-settings-memory-tab"
          className="sf-settings-panel"
        >
          <div className="sf-settings-slot">
            <MemorySettingsSection />
          </div>
          <div className="sf-project-footer">
            <Button size="small" onClick={onClose}>
              Close
            </Button>
          </div>
        </div>
      )}
      {gitMounted && (
        <div
          role="tabpanel"
          id="sf-settings-git-panel"
          aria-labelledby="sf-settings-git-tab"
          className="sf-settings-panel"
          hidden={activeTab !== 'git'}
        >
          <GitWritingForm onClose={onClose} />
        </div>
      )}
      {titlesMounted && (
        <div
          role="tabpanel"
          id="sf-settings-titles-panel"
          aria-labelledby="sf-settings-titles-tab"
          className="sf-settings-panel"
          hidden={activeTab !== 'titles'}
        >
          <ChatTitlesForm active={activeTab === 'titles'} onClose={onClose} />
        </div>
      )}
      {suggestionsMounted && (
        <div
          role="tabpanel"
          id="sf-settings-suggestions-panel"
          aria-labelledby="sf-settings-suggestions-tab"
          className="sf-settings-panel"
          hidden={activeTab !== 'suggestions'}
        >
          <ChatTitlesForm suggestions active={activeTab === 'suggestions'} onClose={onClose} />
        </div>
      )}
    </Modal>
  );
}
