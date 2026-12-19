import { Select } from 'antd';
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
  if (!models.length) return null;
  const target = pending ? desired : effective;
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
  const current = effective ? `${effective.model} ${effective.thinking}`.trim() : '';
  return (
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
          if (next === target?.model) setChoosing(undefined);
          else if (!options.length) submit(next, '');
          else if (target && options.includes(target.thinking)) submit(next, target.thinking);
          else setChoosing(next);
        }}
      />
      {!!levels.length && model && (
        <Select
          className="sf-thinking-select"
          size="small"
          aria-label="Thinking"
          placement="topLeft"
          popupMatchSelectWidth={false}
          listHeight={220}
          placeholder="Choose thinking"
          disabled={disabled}
          value={thinking || undefined}
          options={levels.map((value) => ({ value, label: value }))}
          onChange={(value: string) => submit(model, value)}
        />
      )}
      {(pending || choosing) && (
        <span className="sf-pill" title={current ? `Current turn: ${current}` : undefined}>
          Next turn
        </span>
      )}
    </div>
  );
}
