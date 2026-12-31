import { Button, Switch } from 'antd';
import type { QuotaController } from '../../state/useQuota';
import './QuotaSettingsSection.css';

/** Stable section copy for per-subscription quota visibility controls. */
const SECTION_TITLE = 'Subscription quota';
const SECTION_NOTE = 'Disabling a subscription stops quota polling and hides it from the top bar.';
const RETRY_LABEL = 'Retry';

/** Props for the Subscription quota section inside Settings > General. */
export interface QuotaSettingsSectionProps {
  /** Shared quota state and persistence actions owned by MonitorShell. */
  quota: QuotaController;
}

/** Renders per-subscription quota visibility switches in Settings > General. */
export default function QuotaSettingsSection({ quota }: QuotaSettingsSectionProps) {
  if (quota.subscriptions.length === 0) {
    if (!quota.summaryError) return null;
    return (
      <section className="sf-quota-settings" aria-label={SECTION_TITLE}>
        <h3 className="sf-quota-settings-title">{SECTION_TITLE}</h3>
        <div className="sf-quota-settings-error sf-quota-settings-inline-error" role="alert">
          <span>{quota.summaryError}</span>
          <Button size="small" disabled={!quota.live} onClick={quota.retrySummary}>
            {RETRY_LABEL}
          </Button>
        </div>
      </section>
    );
  }

  return (
    <section className="sf-quota-settings" aria-label={SECTION_TITLE}>
      <h3 className="sf-quota-settings-title">{SECTION_TITLE}</h3>
      <div className="sf-quota-settings-list">
        {quota.subscriptions.map((sub) => (
          <div key={sub.id} className="sf-quota-settings-row">
            <span className="sf-quota-settings-name">
              <span>{sub.name}</span>
              {sub.plan && <span className="sf-quota-settings-plan">· {sub.plan}</span>}
            </span>
            <Switch
              size="small"
              checked={sub.enabled}
              disabled={!quota.live}
              aria-label={`Enable ${sub.name} quota`}
              onChange={(checked) => quota.setSubscriptionEnabled(sub.id, checked)}
            />
          </div>
        ))}
      </div>
      {quota.saveError && (
        <div className="sf-quota-settings-error" role="alert">
          {quota.saveError}
        </div>
      )}
      <p className="sf-quota-settings-note">{SECTION_NOTE}</p>
    </section>
  );
}
