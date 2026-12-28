import { SettingOutlined } from '@ant-design/icons';
import { Button, Modal } from 'antd';
import type { Workbench } from '../../state/useWorkbench';
import MemorySettingsSection from '../memory/MemorySettingsSection';
import { ProjectTabs } from '../projects/ProjectTabs';
import SendingPreferences from '../shell/SendingPreferences';
import { ViewHeader } from '../ui/ViewHeader';
import { GitWritingForm } from './GitWritingForm';
import './git-settings.css';
import './settings-modal.css';

/** Top-level global Workbench settings tabs. */
export type SettingsTab = 'general' | 'memory' | 'git';

/** Fixed tab order matching global Workbench preference groups. */
const tabs = [
  { key: 'general', label: 'General' },
  { key: 'memory', label: 'Memory & Search' },
  { key: 'git', label: 'Git writing' },
] as const;

/** Tabbed modal for global Workbench preferences and search diagnostics. */
export default function SettingsModal({
  activeTab,
  onSelectTab,
  sending,
  onClose,
}: {
  /** Active settings tab. */ activeTab: SettingsTab;
  /** Switches to another settings tab. */ onSelectTab: (tab: SettingsTab) => void;
  /** Current message-sending preference and setter. */ sending: Workbench['sending'];
  /** Dismisses the modal. */ onClose: () => void;
}) {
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
      keyboard={false}
      mask={{ closable: true }}
      onCancel={onClose}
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
      {activeTab === 'git' && (
        <div
          role="tabpanel"
          id="sf-settings-git-panel"
          aria-labelledby="sf-settings-git-tab"
          className="sf-settings-panel"
        >
          <GitWritingForm onClose={onClose} />
        </div>
      )}
    </Modal>
  );
}
