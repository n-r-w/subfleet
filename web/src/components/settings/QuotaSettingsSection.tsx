import { Button, Switch } from 'antd';
import type { QuotaController } from '../../state/useQuota';
import { ReadStatus } from '../ui/ReadIssue';
import './QuotaSettingsSection.css';

/** Stable section copy for per-subscription quota visibility controls. */
const SECTION_TITLE = 'Subscription quota';
const SECTION_NOTE = 'Disabling a subscription stops quota polling and hides it from the top bar.';
const RETRY_LABEL = 'Retry';
const ENABLE_QUOTA_PREFIX = 'Enable ';
const ENABLE_QUOTA_SUFFIX = ' quota';

/** Formats the accessible switch label for a subscription visibility toggle. */
function formatSwitchAriaLabel(name: string): string {
  return `${ENABLE_QUOTA_PREFIX}${name}${ENABLE_QUOTA_SUFFIX}`;
}

/** Props for the Subscription quota section inside Settings > General. */
interface QuotaSettingsSectionProps {
  /** Shared quota state and persistence actions owned by MonitorShell. */
  quota: QuotaController;
}

/** Renders per-subscription quota visibility switches in Settings > General. */
export default function QuotaSettingsSection({ quota }: QuotaSettingsSectionProps) {
  if (!quota.subscriptions.length && !quota.summaryUnavailable && !quota.summaryError) return null;

  return (
    <section className="sf-quota-settings" aria-label={SECTION_TITLE}>
      <h3 className="sf-quota-settings-title">{SECTION_TITLE}</h3>
      {(quota.summaryUnavailable || quota.summaryError) && (
        <div>
          {quota.summaryUnavailable ? (
            <ReadStatus stale={!!quota.subscriptions.length} />
          ) : (
            <span role="alert">{quota.summaryError}</span>
          )}
          <Button size="small" disabled={!quota.live} onClick={quota.retrySummary}>
            {RETRY_LABEL}
          </Button>
        </div>
      )}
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
              aria-label={formatSwitchAriaLabel(sub.name)}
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
