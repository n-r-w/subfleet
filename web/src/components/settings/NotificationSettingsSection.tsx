import { Switch } from 'antd';
import { type ChangeEvent, type KeyboardEvent, useEffect, useId, useState } from 'react';
import {
  MIN_NOTIFICATION_INTERVAL_SECONDS,
  type NotificationPreferences,
  parsePositiveWholeSeconds,
} from '../../state/useNotifications';
import './NotificationSettingsSection.css';

/** Stable section copy for browser-local tab and sound notification controls. */
const SECTION_TITLE = 'Notifications';
const ENABLE_LABEL = 'Enable notifications';
const ENABLE_NOTE = 'Show alerts in the tab and play a short sound.';
const INTERVAL_LABEL = 'Sound interval';
const INTERVAL_UNIT = 'sec';
const INTERVAL_HINT = 'Minimum 1 second';
const INTERVAL_NOTE = 'Minimum time between sounds across all chats.';

/** Props for the Notifications section inside Settings > General. */
export interface NotificationSettingsSectionProps {
  /** Browser-local notification toggle and sound interval controller. */
  notifications: NotificationPreferences;
}

/** Renders browser-local tab and sound notification controls in Settings > General. */
export default function NotificationSettingsSection({
  notifications,
}: NotificationSettingsSectionProps) {
  const enableId = useId();
  const intervalId = useId();
  const [draft, setDraft] = useState(() => String(notifications.intervalSeconds));

  // Keep the local input draft aligned when another tab updates the saved interval.
  useEffect(() => {
    setDraft(String(notifications.intervalSeconds));
  }, [notifications.intervalSeconds]);

  /** Commits valid positive whole-second edits immediately while letting users clear and retype. */
  function handleIntervalChange(event: ChangeEvent<HTMLInputElement>) {
    const raw = event.target.value;
    setDraft(raw);
    const parsed = parsePositiveWholeSeconds(raw);
    if (parsed !== undefined && parsed !== notifications.intervalSeconds) {
      notifications.setIntervalSeconds(parsed);
    }
  }

  /** Restores or normalizes the displayed input when leaving the field. */
  function commitOrResetDraft() {
    const parsed = parsePositiveWholeSeconds(draft);
    if (parsed !== undefined) {
      if (parsed !== notifications.intervalSeconds) {
        notifications.setIntervalSeconds(parsed);
      }
      setDraft(String(parsed));
      return;
    }
    setDraft(String(notifications.intervalSeconds));
  }

  /** Confirms numeric edits on Enter by blurring once so onBlur normalizes or restores the draft. */
  function handleIntervalKeyDown(event: KeyboardEvent<HTMLInputElement>) {
    if (event.key !== 'Enter') return;
    event.preventDefault();
    event.currentTarget.blur();
  }

  return (
    <section className="sf-notification-settings" aria-label={SECTION_TITLE}>
      <h3 className="sf-notification-settings-title">{SECTION_TITLE}</h3>
      <div className="sf-notification-settings-group">
        <div className="sf-notification-settings-row">
          <label className="sf-notification-settings-label" htmlFor={enableId}>
            {ENABLE_LABEL}
          </label>
          <Switch
            id={enableId}
            size="small"
            checked={notifications.enabled}
            onChange={(checked) => notifications.setEnabled(checked)}
          />
        </div>
        <p className="sf-notification-settings-note">{ENABLE_NOTE}</p>
      </div>
      <div
        className={
          notifications.enabled
            ? 'sf-notification-settings-group'
            : 'sf-notification-settings-group sf-notification-settings-group-disabled'
        }
      >
        <div className="sf-notification-settings-row">
          <label className="sf-notification-settings-label" htmlFor={intervalId}>
            {INTERVAL_LABEL}
          </label>
          <span className="sf-notification-settings-field">
            <input
              id={intervalId}
              className="sf-notification-settings-input"
              type="number"
              inputMode="numeric"
              min={MIN_NOTIFICATION_INTERVAL_SECONDS}
              step={1}
              title={INTERVAL_HINT}
              disabled={!notifications.enabled}
              value={draft}
              onChange={handleIntervalChange}
              onBlur={commitOrResetDraft}
              onKeyDown={handleIntervalKeyDown}
            />
            <span className="sf-notification-settings-unit" aria-hidden="true">
              {INTERVAL_UNIT}
            </span>
          </span>
        </div>
        <p className="sf-notification-settings-note">{INTERVAL_NOTE}</p>
      </div>
    </section>
  );
}
