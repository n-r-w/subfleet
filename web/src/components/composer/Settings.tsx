import { useEffect, useRef } from 'react';
import type { Controls } from '../../api/types';
import type { Workbench } from '../../state/useWorkbench';
import { SearchSelect } from '../ui/SearchSelect';

export function Settings({
  id,
  work,
  controls,
  epoch,
  disabled,
  choosing,
  setChoosing,
}: {
  id: string;
  work: Workbench;
  controls: Controls;
  epoch: number;
  disabled: boolean;
  choosing?: string;
  setChoosing: (model: string | undefined) => void;
}) {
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
  const missing =
    models.length > 0 &&
    pending &&
    desired &&
    !models.some(
      (m) =>
        m.model === desired.model && (!desired.thinking || m.thinking.includes(desired.thinking)),
    );
  if (!models.length) {
    const saved = desired ?? effective;
    if (!saved) return null;
    return (
      <span className="sf-settings-static">
        {[saved.model, saved.thinking].filter(Boolean).join(' · ')}
      </span>
    );
  }
  const target = pending && !missing && desired ? desired : effective;
  const model = choosing ?? target?.model;
  const levels = models.find((m) => m.model === model)?.thinking ?? [];
  const activeThinking =
    target?.thinking || (effective && effective.model === target?.model ? effective.thinking : '');
  const thinking = choosing ? '' : activeThinking;
  function submit(model: string, thinking: string) {
    setChoosing(undefined);
    void work.run({
      kind: 'settings',
      task: id,
      body: { epoch, capability_revision, revision: settings_revision, model, thinking },
    });
  }
  return (
    <>
      {missing && (
        <small role="alert" className="sf-settings-missing">
          {desired.model} {desired.thinking} is unavailable. Choose another setting.
        </small>
      )}
      <div className="sf-settings">
        <SearchSelect
          className="sf-model-select"
          size="small"
          aria-label="Model"
          searchPlaceholder="Filter models"
          placement="topLeft"
          popupMatchSelectWidth={false}
          listHeight={240}
          placeholder="Model"
          disabled={disabled}
          value={model || undefined}
          options={models.map(({ model }) => ({ label: model, value: model }))}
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
            className="sf-thinking-select"
            size="small"
            aria-label="Thinking"
            searchable={false}
            placement="topLeft"
            popupMatchSelectWidth={false}
            listHeight={220}
            placeholder="Choose thinking"
            disabled={disabled || !levels.length}
            value={thinking || undefined}
            options={levels.map((value) => ({ value, label: value }))}
            onChange={(value: string) => submit(model, value)}
          />
        )}
      </div>
    </>
  );
}
