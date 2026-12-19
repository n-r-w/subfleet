import type { Controls } from '../api/types';
import type { Workbench } from '../state/useWorkbench';
import { SearchSelect } from './SearchSelect';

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
  const missing =
    pending &&
    desired &&
    !models.some(
      (m) =>
        m.model === desired.model && (!desired.thinking || m.thinking.includes(desired.thinking)),
    );
  const target = pending && !missing && desired ? desired : effective;
  if (!models.length && !target && !missing) return null;
  const model = choosing ?? target?.model;
  const levels = models.find((m) => m.model === model)?.thinking ?? [];
  const thinking = choosing ? '' : target?.thinking;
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
      {missing ? (
        <small role="alert">
          {desired.model} {desired.thinking} is unavailable. Choose another setting.
        </small>
      ) : pending && desired ? (
        <small>
          Next message
          {effective &&
            ` · Current: ${[effective.model, effective.thinking].filter(Boolean).join(' · ')}`}
        </small>
      ) : (
        controls.can_queue && <small>For next message</small>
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
          disabled={disabled || !models.length}
          value={model || undefined}
          options={models.map(({ model }) => ({ label: model, value: model }))}
          onChange={(next: string) => {
            const options = models.find((m) => m.model === next)?.thinking ?? [];
            if (!missing && next === target?.model) setChoosing(undefined);
            else if (!options.length) submit(next, '');
            else if (target && options.includes(target.thinking)) submit(next, target.thinking);
            else setChoosing(next);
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
