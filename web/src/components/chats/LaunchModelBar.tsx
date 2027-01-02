import { ReloadOutlined } from '@ant-design/icons';
import { useEffect, useRef, useState } from 'react';
import { refreshOrchestratorModels } from '../../api/client';
import type { LaunchOrchestrator, ModelChoice, Selection } from '../../api/types';
import {
  formatSelection,
  isSelectionSupported,
  modelRefreshTimedOutMessage,
} from '../../state/modelSelection';
import { useScopedRefresh } from '../../state/useScopedRefresh';
import { SearchSelect } from '../ui/SearchSelect';
import { IconButton } from '../ui/ViewHeader';
import launchStyles from './LaunchDialog.module.css';

// Stable labels and recovery guidance for the launch model/thinking bar.
const modelLabel = 'Model';
const filterModelsLabel = 'Filter models';
const thinkingLabel = 'Thinking';
const chooseThinkingLabel = 'Choose thinking';
const defaultModelLabel = 'Default model';
const refreshModelsLabel = 'Refresh models';
const chooseThinkingHint = 'Choose a thinking level before starting.';

/** Local per-orchestrator launch model and thinking selection while New chat is open. */
export interface OrchestratorPick {
  /** Selected model identifier, or empty for assistant native default. */
  model: string;
  /** Selected thinking tier, or empty when omitted or unsupported. */
  thinking: string;
  /** True after switching to a model whose thinking tiers do not match any known preference. */
  choosing?: boolean;
  /** True while displaying an untouched partial static model preset without sending an override. */
  implicit?: boolean;
  /** True after a previously selected model disappeared without a valid fallback. */
  required?: boolean;
}

/** Result of reconciling a refreshed orchestrator catalog against the latest operator pick. */
export interface ReconciledPickResult {
  /** Next per-orchestrator pick compatible with the refreshed catalog. */
  pick: OrchestratorPick;
  /** Inline alert explaining any removed model or thinking tier adjustment. */
  notice?: string;
}

/** Reports whether a partial model-only static preset names a known model without a thinking tier. */
function isPartialStaticPreset(models: readonly ModelChoice[], selection?: Selection): boolean {
  return Boolean(
    selection?.model &&
      !selection.thinking &&
      models.some((item) => item.model === selection.model),
  );
}

/** Reports whether launching without an explicit override would reuse an unsupported static preset. */
export function isStaticPresetUnavailable(orchestrator?: LaunchOrchestrator): boolean {
  if (!orchestrator?.models.length) return false;
  const configured = orchestrator.configured_selection;
  if (!configured?.model) return false;
  return (
    !isSelectionSupported(orchestrator.models, configured) &&
    !isPartialStaticPreset(orchestrator.models, configured)
  );
}

/** Resolves the initial pre-selected launch pick for an orchestrator with a cached catalog. */
export function initialOrchestratorPick(orchestrator?: LaunchOrchestrator): OrchestratorPick {
  if (!orchestrator?.models.length) return { model: '', thinking: '' };
  const preferred = orchestrator.default_selection ?? orchestrator.configured_selection;
  if (!preferred?.model) return { model: '', thinking: '' };
  if (isSelectionSupported(orchestrator.models, preferred)) {
    return { model: preferred.model, thinking: preferred.thinking ?? '' };
  }
  // Keep an untouched partial static preset implicit so static config applies natively.
  if (
    !preferred.thinking &&
    orchestrator.configured_selection?.model === preferred.model &&
    !orchestrator.configured_selection.thinking &&
    isPartialStaticPreset(orchestrator.models, preferred)
  ) {
    return { model: preferred.model, thinking: '', implicit: true };
  }
  // Keep a surviving model selected when only its configured thinking tier disappeared.
  const matched = orchestrator.models.find((item) => item.model === preferred.model);
  if (matched) {
    if (!matched.thinking.length) {
      return { model: matched.model, thinking: '' };
    }
    return { model: matched.model, thinking: '', choosing: true };
  }
  return { model: '', thinking: '' };
}

/** Finds a supported fallback thinking tier for model from the refreshed orchestrator defaults. */
function findFallbackTier(
  updated: LaunchOrchestrator,
  model: string,
  levels: readonly string[],
): string | undefined {
  const candidates = [
    updated.default_selection?.model === model ? updated.default_selection.thinking : '',
    updated.configured_selection?.model === model ? updated.configured_selection.thinking : '',
  ];
  return candidates.find((level) => Boolean(level) && levels.includes(level));
}

/** Reconciles a refreshed orchestrator catalog against the latest operator pick for that orchestrator. */
export function reconcileRefreshedPick(
  updated: LaunchOrchestrator,
  previous: OrchestratorPick,
  previousOrch?: LaunchOrchestrator,
): ReconciledPickResult {
  if (!updated.models.length) {
    return { pick: { model: '', thinking: '' } };
  }

  const nextFallback = initialOrchestratorPick(updated);
  const coldFallback =
    updated.default_selection ??
    updated.configured_selection ??
    previousOrch?.default_selection ??
    previousOrch?.configured_selection;

  if (!previous.model) {
    if (nextFallback.model) {
      if (nextFallback.choosing && coldFallback?.model) {
        return {
          pick: nextFallback,
          notice: `${formatSelection(coldFallback)} is unavailable. Choose another thinking level.`,
        };
      }
      return { pick: nextFallback };
    }
    if (
      coldFallback?.model &&
      !isSelectionSupported(updated.models, coldFallback) &&
      !isPartialStaticPreset(updated.models, coldFallback)
    ) {
      return {
        pick: {
          model: '',
          thinking: '',
          required: isStaticPresetUnavailable(updated) || undefined,
        },
        notice: `${formatSelection(coldFallback)} is unavailable. Choose another setting.`,
      };
    }
    return { pick: nextFallback };
  }

  const matched = updated.models.find((item) => item.model === previous.model);
  if (!matched) {
    if (nextFallback.model && !nextFallback.choosing) {
      return {
        pick: nextFallback,
        notice: `${formatSelection(previous)} is unavailable. Switched to ${formatSelection(nextFallback)}.`,
      };
    }
    return {
      pick: { model: '', thinking: '', required: true },
      notice: `${formatSelection(previous)} is unavailable. Choose another setting.`,
    };
  }

  // Clear thinking and choosing when the refreshed model no longer advertises any thinking tiers.
  if (!matched.thinking.length) {
    if (previous.thinking) {
      return {
        pick: { model: previous.model, thinking: '' },
        notice: `${formatSelection(previous)} is unavailable. Switched to ${previous.model}.`,
      };
    }
    return { pick: { model: previous.model, thinking: '' } };
  }

  if (previous.thinking) {
    if (matched.thinking.includes(previous.thinking)) {
      return { pick: { model: previous.model, thinking: previous.thinking } };
    }
    const fallbackTier = findFallbackTier(updated, previous.model, matched.thinking);
    if (fallbackTier) {
      return {
        pick: { model: previous.model, thinking: fallbackTier },
        notice: `${formatSelection(previous)} is unavailable. Switched to ${previous.model} · ${fallbackTier}.`,
      };
    }
    return {
      pick: { model: previous.model, thinking: '', choosing: true },
      notice: `${formatSelection(previous)} is unavailable. Choose another thinking level.`,
    };
  }

  if (previous.choosing) {
    return { pick: { model: previous.model, thinking: '', choosing: true } };
  }
  if (previous.implicit) {
    if (matched.model_only) {
      return { pick: { model: previous.model, thinking: '' } };
    }
    if (
      updated.configured_selection?.model === previous.model &&
      !updated.configured_selection.thinking
    ) {
      return { pick: { model: previous.model, thinking: '', implicit: true } };
    }
    return { pick: { model: previous.model, thinking: '', choosing: true } };
  }
  if (matched.model_only) {
    return { pick: { model: previous.model, thinking: '' } };
  }
  const fallbackTier = findFallbackTier(updated, previous.model, matched.thinking);
  if (fallbackTier) {
    return { pick: { model: previous.model, thinking: fallbackTier } };
  }
  return {
    pick: { model: previous.model, thinking: '', choosing: true },
    notice: `${previous.model} requires a thinking level. Choose a thinking level.`,
  };
}

/** Props for the fixed-height orchestrator model, thinking, and manual refresh bar inside New chat. */
export interface LaunchModelBarProps {
  /** Monotonic modal-open counter scoping in-flight refreshes. */
  openSeq: number;
  /** Frozen catalog revision used to validate manual orchestrator refresh requests. */
  revision: string;
  /** Selected orchestrator launch metadata from the frozen snapshot. */
  orchestrator?: LaunchOrchestrator;
  /** Current pick for the selected orchestrator. */
  pick: OrchestratorPick;
  /** True while the live daemon connection is active. */
  live: boolean;
  /** Disables changes while chat creation or checkout provisioning is in progress. */
  busy: boolean;
  /** Updates the selected orchestrator's local pick. */
  onPickChange: (name: string, next: OrchestratorPick) => void;
  /** Applies a manual Refresh response against the latest orchestrator state and returns any notice. */
  onOrchestratorRefreshed: (updated: LaunchOrchestrator) => string | undefined;
}

/** Renders the fixed-height 28px model/thinking bar and cancellable manual Refresh under Orchestrator. */
export function LaunchModelBar({
  openSeq,
  revision,
  orchestrator,
  pick,
  live,
  busy,
  onPickChange,
  onOrchestratorRefreshed,
}: LaunchModelBarProps) {
  const name = orchestrator?.name ?? '';
  const rememberedRef = useRef<Map<string, { byModel: Map<string, string>; last: string }>>(
    new Map(),
  );
  const scopeKey = `${openSeq}:${name}:${revision}`;
  const [noticeState, setNoticeState] = useState<{ scope: string; text?: string }>({ scope: '' });
  const refreshNotice = noticeState.scope === scopeKey ? noticeState.text : undefined;

  // Clear any displayed refresh notice when switching orchestrators or closing the dialog.
  useEffect(() => {
    void scopeKey;
    return () => {
      setNoticeState((prev) => (prev.scope === scopeKey && prev.text ? { scope: scopeKey } : prev));
    };
  }, [scopeKey]);

  const refresh = useScopedRefresh({
    scopeKey,
    enabled: !busy && live && Boolean(orchestrator?.can_refresh_models),
    timeoutMessage: modelRefreshTimedOutMessage,
    request: (signal) => {
      setNoticeState((prev) => (prev.scope === scopeKey && prev.text ? { scope: scopeKey } : prev));
      return refreshOrchestratorModels(name, revision, signal);
    },
    onSuccess: (updated) => {
      const notice = onOrchestratorRefreshed(updated);
      setNoticeState({ scope: scopeKey, text: notice });
    },
  });

  if (!orchestrator) return null;

  function rememberThinking(orchName: string, model: string, thinking: string) {
    if (!model || !thinking) return;
    let entry = rememberedRef.current.get(orchName);
    if (!entry) {
      entry = { byModel: new Map(), last: '' };
      rememberedRef.current.set(orchName, entry);
    }
    entry.byModel.set(model, thinking);
    entry.last = thinking;
  }

  function clearFeedback() {
    refresh.clearError();
    setNoticeState((prev) => (prev.scope === scopeKey && prev.text ? { scope: scopeKey } : prev));
  }

  const refreshButton = orchestrator.can_refresh_models ? (
    <IconButton
      label={refreshModelsLabel}
      icon={<ReloadOutlined />}
      loading={refresh.showSpinner}
      disabled={busy || !live || refresh.refreshing}
      onClick={refresh.refresh}
    />
  ) : null;

  const { models } = orchestrator;
  if (!models.length) {
    const fallback = orchestrator.default_selection ?? orchestrator.configured_selection;
    const fallbackLabel = formatSelection(fallback);
    if (!fallbackLabel && !orchestrator.can_refresh_models) return null;
    return (
      <>
        <div className={launchStyles.modelBar}>
          <span className="sf-settings-static">{fallbackLabel || defaultModelLabel}</span>
          {refreshButton}
        </div>
        {refresh.error && (
          <small role="alert" className={launchStyles.modelAlert}>
            {refresh.error}
          </small>
        )}
        {refreshNotice && (
          <small role="alert" className={launchStyles.modelAlert}>
            {refreshNotice}
          </small>
        )}
      </>
    );
  }

  const levels = models.find((item) => item.model === pick.model)?.thinking ?? [];
  const activeThinking = pick.choosing ? '' : pick.thinking;
  const pickValid = isSelectionSupported(models, pick);
  const staticAlert =
    !refreshNotice &&
    isStaticPresetUnavailable(orchestrator) &&
    !pickValid &&
    orchestrator.configured_selection &&
    (!pick.choosing || pick.model === orchestrator.configured_selection.model)
      ? pick.choosing
        ? `${formatSelection(orchestrator.configured_selection)} is unavailable. Choose another thinking level.`
        : `${formatSelection(orchestrator.configured_selection)} is unavailable. Choose another setting.`
      : undefined;

  return (
    <>
      <div className={launchStyles.modelBar}>
        <SearchSelect
          className={launchStyles.modelSelect}
          size="small"
          aria-label={modelLabel}
          searchPlaceholder={filterModelsLabel}
          popupMatchSelectWidth={false}
          listHeight={240}
          placeholder={modelLabel}
          disabled={busy}
          value={pick.model || undefined}
          options={models.map(({ model }) => ({ label: model, value: model }))}
          onChange={(nextModel: string) => {
            if (pick.model && pick.thinking) rememberThinking(name, pick.model, pick.thinking);
            clearFeedback();
            const nextLevels = models.find((item) => item.model === nextModel)?.thinking ?? [];
            if (!nextLevels.length) {
              onPickChange(name, { model: nextModel, thinking: '' });
              return;
            }
            const store = rememberedRef.current.get(name);
            const candidates = [
              activeThinking,
              store?.byModel.get(nextModel) ?? '',
              orchestrator.default_selection?.model === nextModel
                ? (orchestrator.default_selection.thinking ?? '')
                : '',
              orchestrator.configured_selection?.model === nextModel
                ? (orchestrator.configured_selection.thinking ?? '')
                : '',
              store?.last ?? '',
            ];
            const matched = candidates.find((level) => !!level && nextLevels.includes(level));
            if (matched) {
              rememberThinking(name, nextModel, matched);
              onPickChange(name, { model: nextModel, thinking: matched });
            } else {
              onPickChange(name, { model: nextModel, thinking: '', choosing: true });
            }
          }}
        />
        {(!!levels.length || !!activeThinking) && !!pick.model && (
          <SearchSelect
            className={launchStyles.thinkingSelect}
            size="small"
            aria-label={thinkingLabel}
            searchable={false}
            popupMatchSelectWidth={false}
            listHeight={220}
            placeholder={chooseThinkingLabel}
            disabled={busy || !levels.length}
            value={activeThinking || undefined}
            options={levels.map((level) => ({ value: level, label: level }))}
            onChange={(nextThinking: string) => {
              rememberThinking(name, pick.model, nextThinking);
              clearFeedback();
              onPickChange(name, { model: pick.model, thinking: nextThinking });
            }}
          />
        )}
        {refreshButton}
      </div>
      {pick.choosing && !refreshNotice && !staticAlert && (
        <small role="status" className={launchStyles.modelHint}>
          {chooseThinkingHint}
        </small>
      )}
      {refresh.error && (
        <small role="alert" className={launchStyles.modelAlert}>
          {refresh.error}
        </small>
      )}
      {refreshNotice ? (
        <small role="alert" className={launchStyles.modelAlert}>
          {refreshNotice}
        </small>
      ) : (
        staticAlert && (
          <small role="alert" className={launchStyles.modelAlert}>
            {staticAlert}
          </small>
        )
      )}
    </>
  );
}
