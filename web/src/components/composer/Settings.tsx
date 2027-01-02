import { ReloadOutlined } from '@ant-design/icons';
import { useQueryClient } from '@tanstack/react-query';
import { useEffect, useRef } from 'react';
import { refreshTaskModels } from '../../api/client';
import type { Controls } from '../../api/types';
import {
  formatSelection,
  isSelectionSupported,
  modelRefreshTimedOutMessage,
} from '../../state/modelSelection';
import { type ScopedRefreshState, useScopedRefresh } from '../../state/useScopedRefresh';
import type { Workbench } from '../../state/useWorkbench';
import { SearchSelect } from '../ui/SearchSelect';
import { IconButton } from '../ui/ViewHeader';
import composerStyles from './Composer.module.css';

// Stable composer model/thinking labels and recovery guidance copy.
const modelLabel = 'Model';
const filterModelsLabel = 'Filter models';
const thinkingLabel = 'Thinking';
const chooseThinkingLabel = 'Choose thinking';
const defaultModelLabel = 'Default model';
const refreshModelsLabel = 'Refresh models';
const resumeSelectionGuidance = 'Choose a supported setting and press ▶ to resume the queue.';
const resumeImageLimitGuidance = 'Resolve the attachment issue and press ▶ to resume the queue.';
const selectionHoldFallbackReason = 'Queue paused because the previous selection is unavailable.';
const imageLimitHoldFallbackReason =
  'Queue paused because attached images exceed live session limits.';

/** Manages cancellable manual catalog refresh state scoped to one managed chat. */
export function useSettingsRefresh({
  id,
  live,
  status,
  disabled,
}: {
  /** Active managed chat identifier. */
  id: string;
  /** True while the daemon stream is connected. */
  live: boolean;
  /** Current managed chat lifecycle status. */
  status?: string;
  /** Prevents refreshing while settings edits are locked. */
  disabled: boolean;
}): ScopedRefreshState {
  const queryClient = useQueryClient();
  return useScopedRefresh({
    scopeKey: id,
    enabled: !disabled && live && status !== 'working',
    timeoutMessage: modelRefreshTimedOutMessage,
    request: (signal) => refreshTaskModels(id, signal),
    onSuccess: async () => {
      await queryClient.refetchQueries({ queryKey: ['task', id], exact: true });
    },
  });
}

/** Reports whether the chat's desired selection is unavailable against the current controls snapshot. */
function isDesiredSelectionMissing(controls: Controls): boolean {
  const { models, effective, desired, capability_revision } = controls;
  if (!desired) return false;
  if (models.length > 0) {
    return !isSelectionSupported(models, desired);
  }
  const desiredConfirmed = Boolean(
    effective &&
      effective.model === desired.model &&
      (!desired.thinking || effective.thinking === desired.thinking),
  );
  return !controls.provisional && capability_revision > 0 && !desiredConfirmed;
}

/** Builds ordered inline settings and queue-hold alerts for display above the composer toolbar. */
export function buildSettingsAlerts(controls: Controls, refreshError?: string): string[] {
  const { models, effective, desired } = controls;
  const missing = isDesiredSelectionMissing(controls);
  const effectiveRemoved =
    models.length > 0 &&
    !!effective &&
    !models.some((m) => m.model === effective.model) &&
    !(desired && models.some((m) => m.model === desired.model));

  const alerts: string[] = [];
  if (refreshError) alerts.push(refreshError);
  if (missing && desired) {
    const label = formatSelection(desired);
    alerts.push(
      controls.hold?.kind === 'selection'
        ? `${label} is unavailable. ${resumeSelectionGuidance}`
        : `${label} is unavailable. Choose another setting.`,
    );
  }
  if (effectiveRemoved && effective) {
    alerts.push(`${effective.model} is no longer available. Choose another model.`);
  }
  if (controls.hold) {
    if (controls.hold.kind === 'selection' && !missing) {
      const reason = controls.hold.reason || selectionHoldFallbackReason;
      alerts.push(`${reason} ${resumeSelectionGuidance}`);
    } else if (controls.hold.kind === 'image_limit') {
      const reason = controls.hold.reason || imageLimitHoldFallbackReason;
      alerts.push(`${reason} ${resumeImageLimitGuidance}`);
    }
  }
  return alerts;
}

/** Props for the compact alert stack rendered above the composer toolbar. */
export interface SettingsAlertsProps {
  /** Actionable settings and queue-hold alert messages to display. */
  alerts: readonly string[];
}

/** Renders settings and queue-hold alerts in a dedicated block slot above the composer toolbar. */
export function SettingsAlerts({ alerts }: SettingsAlertsProps) {
  if (!alerts.length) return null;
  return (
    <div className={composerStyles.settingsAlerts}>
      {alerts.map((message) => (
        <small key={message} role="alert" className="sf-settings-missing">
          {message}
        </small>
      ))}
    </div>
  );
}

/** Props for the composer model, thinking, and on-demand catalog refresh controls. */
export interface SettingsProps {
  /** Owning managed chat identifier. */
  id: string;
  /** Workbench command and connectivity controller. */
  work: Workbench;
  /** Authoritative chat controls and model inventory. */
  controls: Controls;
  /** Active chat session epoch for settings concurrency guards. */
  epoch: number;
  /** Current managed chat lifecycle status. */
  status: string;
  /** Disables settings mutations when editing is disallowed or locked. */
  disabled: boolean;
  /** Pending model awaiting an explicit thinking tier selection. */
  choosing?: string;
  /** Updates or clears the pending thinking-selection model. */
  setChoosing: (model: string | undefined) => void;
  /** Manual refresh state and trigger owned alongside composer alerts. */
  refresh: ScopedRefreshState;
}

/** Renders model/thinking selectors or a fixed-height static bar with optional catalog refresh. */
export function Settings({
  id,
  work,
  controls,
  epoch,
  status,
  disabled,
  choosing,
  setChoosing,
  refresh,
}: SettingsProps) {
  const { models, effective, desired, pending, settings_revision, capability_revision } = controls;
  const remembered = useRef<{ id: string; byModel: Map<string, string>; last: string }>({
    id,
    byModel: new Map(),
    last: '',
  });
  if (remembered.current.id !== id) {
    remembered.current = { id, byModel: new Map(), last: '' };
  }
  useEffect(() => {
    const store = remembered.current;
    if (effective?.model && effective.thinking) {
      store.byModel.set(effective.model, effective.thinking);
      store.last = effective.thinking;
    }
    if (desired?.model && desired.thinking) {
      store.byModel.set(desired.model, desired.thinking);
      store.last = desired.thinking;
    }
  }, [effective?.model, effective?.thinking, desired?.model, desired?.thinking]);

  const missing = isDesiredSelectionMissing(controls);
  const refreshButton = controls.can_refresh_models ? (
    <IconButton
      label={refreshModelsLabel}
      icon={<ReloadOutlined />}
      loading={refresh.showSpinner}
      disabled={disabled || !work.live || status === 'working' || refresh.refreshing}
      onClick={refresh.refresh}
    />
  ) : null;

  if (!models.length) {
    const saved = desired ?? effective ?? controls.configured_selection;
    const showStatic = !!saved || status === 'starting' || !!controls.can_refresh_models;
    if (!showStatic) return null;
    return (
      <div className={composerStyles.settings}>
        <span className="sf-settings-static">{formatSelection(saved) || defaultModelLabel}</span>
        {refreshButton}
      </div>
    );
  }

  const target =
    pending && !missing && desired ? desired : (effective ?? controls.configured_selection);
  const model = choosing ?? target?.model;
  const levels = models.find((m) => m.model === model)?.thinking ?? [];
  const activeThinking =
    target?.thinking || (effective && effective.model === target?.model ? effective.thinking : '');
  const thinking = choosing ? '' : activeThinking;

  function submit(nextModel: string, nextThinking: string) {
    setChoosing(undefined);
    refresh.clearError();
    void work.run({
      kind: 'settings',
      task: id,
      body: {
        epoch,
        capability_revision,
        revision: settings_revision,
        model: nextModel,
        thinking: nextThinking,
      },
    });
  }

  return (
    <div className={composerStyles.settings}>
      <SearchSelect
        className={composerStyles.modelSelect}
        size="small"
        aria-label={modelLabel}
        searchPlaceholder={filterModelsLabel}
        placement="topLeft"
        popupMatchSelectWidth={false}
        listHeight={240}
        placeholder={modelLabel}
        disabled={disabled}
        value={model || undefined}
        options={models.map(({ model: name }) => ({ label: name, value: name }))}
        onChange={(next: string) => {
          const options = models.find((m) => m.model === next)?.thinking ?? [];
          if (!missing && next === target?.model) {
            setChoosing(undefined);
          } else if (!options.length) {
            submit(next, '');
          } else {
            const candidates = [
              activeThinking,
              effective?.model === next ? effective.thinking : '',
              remembered.current.byModel.get(next) ?? '',
              remembered.current.last,
            ];
            const matched = candidates.find((level) => !!level && options.includes(level));
            if (matched) submit(next, matched);
            else setChoosing(next);
          }
        }}
      />
      {(!!levels.length || !!thinking) && model && (
        <SearchSelect
          className={composerStyles.thinkingSelect}
          size="small"
          aria-label={thinkingLabel}
          searchable={false}
          placement="topLeft"
          popupMatchSelectWidth={false}
          listHeight={220}
          placeholder={chooseThinkingLabel}
          disabled={disabled || !levels.length}
          value={thinking || undefined}
          options={levels.map((value) => ({ value, label: value }))}
          onChange={(value: string) => submit(model, value)}
        />
      )}
      {refreshButton}
    </div>
  );
}
