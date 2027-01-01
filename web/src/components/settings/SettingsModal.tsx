import { SettingOutlined } from '@ant-design/icons';
import { Button, Modal } from 'antd';
import { type FormEvent, useCallback, useEffect, useEffectEvent, useRef, useState } from 'react';
import type { NotificationPreferences } from '../../state/useNotifications';
import type { QuotaController } from '../../state/useQuota';
import type { Workbench } from '../../state/useWorkbench';
import MemorySettingsSection from '../memory/MemorySettingsSection';
import { ProjectTabs } from '../projects/ProjectTabs';
import { ProjectDrafts, useProjectDrafts } from '../projects/projectDrafts';
import SendingPreferences from '../shell/SendingPreferences';
import { DraftActions, joinDirtyScopeLabels, SaveButton } from '../ui/DraftActions';
import { hasVisibleOverlayPopup } from '../ui/overlayPopup';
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

/** Fixed tab order and persistence mode for global Workbench preference groups. */
const tabs = [
  { key: 'general', label: 'General', mode: 'instant' },
  { key: 'groups', label: 'Project groups', mode: 'instant' },
  { key: 'memory', label: 'Memory & Search', mode: 'readonly' },
  { key: 'git', label: 'Git writing', mode: 'form' },
  { key: 'titles', label: 'Chat titles', mode: 'form' },
  { key: 'suggestions', label: 'Prompt suggestions', mode: 'form' },
] as const;

/** Stable UI copy shared by the global Settings modal and its unsaved-changes guard. */
const COPY = {
  title: 'Settings',
  sectionsLabel: 'Settings sections',
  close: 'Close',
  instantApplyNote: 'Changes apply immediately',
  unsavedTitle: 'Unsaved changes',
  unsavedPrefix: 'You have unsaved changes in ',
  unsavedSuffix: '. Save them before closing?',
  unsavedFallback: 'You have unsaved changes in Settings. Save them before closing?',
  keepEditing: 'Keep editing',
  discard: 'Discard',
} as const;

/** Width of the global Settings modal providing room for all six tabs without horizontal scrolling on desktop. */
const SETTINGS_MODAL_WIDTH = 720;

/** Width of the nested unsaved-changes confirmation modal. */
const GUARD_MODAL_WIDTH = 400;

/** Selector excluding SettingsModal and its nested guard when checking for foreign Escape-owning overlays. */
const SETTINGS_OVERLAY_HOST = '.sf-settings-dialog, .sf-settings-guard';

/** Formats the confirmation message listing tabs with unsaved changes. */
function formatUnsavedMessage(dirtyNames: string): string {
  return dirtyNames
    ? `${COPY.unsavedPrefix}${dirtyNames}${COPY.unsavedSuffix}`
    : COPY.unsavedFallback;
}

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

  const [confirmClose, setConfirmClose] = useState(false);
  const activeTabRef = useRef(activeTab);
  activeTabRef.current = activeTab;
  const guardOutcomeRef = useRef<'cancel' | 'failed' | 'closing'>('cancel');
  const localGuardSavingRef = useRef(false);
  const blockedEscapeRef = useRef<KeyboardEvent | null>(null);

  const { register, dirtyTabs, isDirty, save, discard, saving } = useProjectDrafts((failed) => {
    if (failed === 'git' || failed === 'titles' || failed === 'suggestions') {
      onSelectTab(failed);
    }
  }, COPY.title);

  const dirty = dirtyTabs.size > 0;
  // Retire a stale local confirmation if an external guard (such as router Discard or Save) cleared all drafts.
  useEffect(() => {
    if (confirmClose && !dirty && !saving && !localGuardSavingRef.current) {
      guardOutcomeRef.current = 'cancel';
      setConfirmClose(false);
    }
  }, [confirmClose, dirty, saving]);
  const tabMode = tabs.find((item) => item.key === activeTab)?.mode ?? 'readonly';
  const isFormTab = tabMode === 'form';
  const isInstantTab = tabMode === 'instant';
  const dirtyNames = joinDirtyScopeLabels(tabs, dirtyTabs);

  const cancelGuard = () => {
    if (saving) return;
    guardOutcomeRef.current = 'cancel';
    setConfirmClose(false);
  };

  const requestClose = useCallback(() => {
    if (saving) return;
    if (isDirty()) {
      guardOutcomeRef.current = 'cancel';
      setConfirmClose(true);
      return;
    }
    onClose();
  }, [saving, isDirty, onClose]);

  // Capture foreign popups before target/AntD bubble handlers close them, then arbitrate Settings Escape on bubble.
  const onEscapeCapture = useEffectEvent((event: KeyboardEvent) => {
    if (event.key !== 'Escape') return;
    blockedEscapeRef.current = hasVisibleOverlayPopup(SETTINGS_OVERLAY_HOST) ? event : null;
  });
  const onEscapeBubble = useEffectEvent((event: KeyboardEvent) => {
    if (event.key !== 'Escape') return;
    if (blockedEscapeRef.current === event) {
      blockedEscapeRef.current = null;
      return;
    }
    if (event.defaultPrevented || event.isComposing) return;
    event.preventDefault();
    if (saving) return;
    if (confirmClose) {
      cancelGuard();
      return;
    }
    requestClose();
  });

  useEffect(() => {
    window.addEventListener('keydown', onEscapeCapture, true);
    window.addEventListener('keydown', onEscapeBubble);
    return () => {
      window.removeEventListener('keydown', onEscapeCapture, true);
      window.removeEventListener('keydown', onEscapeBubble);
    };
  }, []);

  const handleFormSubmit = (event: FormEvent) => {
    event.preventDefault();
    void save();
  };

  const restoreFocusAfterGuard = () => {
    const outcome = guardOutcomeRef.current;
    guardOutcomeRef.current = 'cancel';
    if (outcome === 'closing') return;
    // Focus the active tab when a failed save switched tabs or a backdrop click blurred the modal.
    if (outcome === 'failed' || !document.activeElement?.closest('.sf-settings-dialog')) {
      document.getElementById(`sf-settings-${activeTabRef.current}-tab`)?.focus();
    }
  };

  return (
    <ProjectDrafts.Provider value={register}>
      <Modal
        open
        title={
          <ViewHeader
            heading={<strong>{COPY.title}</strong>}
            icon={<SettingOutlined />}
            onClose={saving ? undefined : requestClose}
          />
        }
        closable={false}
        keyboard={false}
        mask={{ closable: !saving }}
        onCancel={requestClose}
        afterClose={afterClose}
        className="sf-project-dialog sf-settings-dialog"
        footer={null}
        width={SETTINGS_MODAL_WIDTH}
      >
        <ProjectTabs
          idPrefix="sf-settings"
          label={COPY.sectionsLabel}
          tabs={tabs}
          active={activeTab}
          onSelect={onSelectTab}
          dirty={dirtyTabs}
        />
        {activeTab === 'general' && (
          <div
            role="tabpanel"
            id="sf-settings-general-panel"
            aria-labelledby="sf-settings-general-tab"
            className="sf-settings-panel sf-settings-slot"
          >
            <SendingPreferences sending={sending} />
            <NotificationSettingsSection notifications={notifications} />
            {quota && <QuotaSettingsSection quota={quota} />}
          </div>
        )}
        {activeTab === 'groups' && (
          <div
            role="tabpanel"
            id="sf-settings-groups-panel"
            aria-labelledby="sf-settings-groups-tab"
            className="sf-settings-panel sf-settings-slot"
          >
            <ProjectGroupsSettings deferPrimary={dirty || saving} />
          </div>
        )}
        {activeTab === 'memory' && (
          <div
            role="tabpanel"
            id="sf-settings-memory-panel"
            aria-labelledby="sf-settings-memory-tab"
            className="sf-settings-panel sf-settings-slot"
          >
            <MemorySettingsSection />
          </div>
        )}
        {gitMounted && (
          <div
            role="tabpanel"
            id="sf-settings-git-panel"
            aria-labelledby="sf-settings-git-tab"
            className="sf-settings-panel sf-settings-slot"
            hidden={activeTab !== 'git'}
            onSubmit={handleFormSubmit}
          >
            <GitWritingForm />
          </div>
        )}
        {titlesMounted && (
          <div
            role="tabpanel"
            id="sf-settings-titles-panel"
            aria-labelledby="sf-settings-titles-tab"
            className="sf-settings-panel sf-settings-slot"
            hidden={activeTab !== 'titles'}
            onSubmit={handleFormSubmit}
          >
            <ChatTitlesForm active={activeTab === 'titles'} />
          </div>
        )}
        {suggestionsMounted && (
          <div
            role="tabpanel"
            id="sf-settings-suggestions-panel"
            aria-labelledby="sf-settings-suggestions-tab"
            className="sf-settings-panel sf-settings-slot"
            hidden={activeTab !== 'suggestions'}
            onSubmit={handleFormSubmit}
          >
            <ChatTitlesForm suggestions active={activeTab === 'suggestions'} />
          </div>
        )}
        <div className="sf-project-footer sf-settings-footer">
          <div className="sf-settings-footer-left">
            <Button size="small" disabled={saving} onClick={requestClose}>
              {COPY.close}
            </Button>
          </div>
          {!dirty && !saving && isInstantTab && (
            <span className="sf-settings-footer-note">{COPY.instantApplyNote}</span>
          )}
          <DraftActions
            dirty={dirty}
            saving={saving}
            showSave={dirty || saving || isFormTab}
            dirtyNames={dirtyNames}
            onSave={() => void save()}
            onDiscard={discard}
          />
        </div>
      </Modal>
      <Modal
        open={confirmClose}
        title={
          <ViewHeader
            heading={<strong>{COPY.unsavedTitle}</strong>}
            onClose={saving ? undefined : cancelGuard}
          />
        }
        closable={false}
        keyboard={false}
        mask={{ closable: false }}
        afterClose={restoreFocusAfterGuard}
        className="sf-project-dialog sf-settings-guard"
        footer={null}
        width={GUARD_MODAL_WIDTH}
      >
        <p className="sf-settings-guard-body">{formatUnsavedMessage(dirtyNames)}</p>
        <div className="sf-project-footer">
          <Button size="small" disabled={saving} onClick={cancelGuard}>
            {COPY.keepEditing}
          </Button>
          <Button
            size="small"
            danger
            disabled={saving}
            onClick={() => {
              guardOutcomeRef.current = 'closing';
              discard();
              setConfirmClose(false);
              onClose();
            }}
          >
            {COPY.discard}
          </Button>
          <SaveButton
            dirty
            saving={saving}
            onClick={() => {
              localGuardSavingRef.current = true;
              void save().then((ok) => {
                localGuardSavingRef.current = false;
                guardOutcomeRef.current = ok ? 'closing' : 'failed';
                setConfirmClose(false);
                if (ok) onClose();
              });
            }}
          />
        </div>
      </Modal>
    </ProjectDrafts.Provider>
  );
}
