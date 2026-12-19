import type { Controls } from '../api/types';
import type { Workbench } from '../state/useWorkbench';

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
  return (
    <div className="sf-settings">
      {(controls.can_queue || pending || choosing) && (
        <small>
          {effective && (
            <>
              Now: {effective.model} {effective.thinking} ·{' '}
            </>
          )}
          {pending ? 'Pending · ' : ''}Next turn
        </small>
      )}
      <select
        aria-label="Model"
        title="Model for next turn"
        disabled={disabled}
        value={model ?? ''}
        onChange={(event) => {
          const next = event.target.value;
          const options = models.find((m) => m.model === next)?.thinking ?? [];
          if (next === target?.model) setChoosing(undefined);
          else if (!options.length) submit(next, '');
          else if (target && options.includes(target.thinking)) submit(next, target.thinking);
          else setChoosing(next);
        }}
      >
        {!models.some((m) => m.model === model) && (
          <option disabled value={model ?? ''}>
            {model || 'Model'}
          </option>
        )}
        {models.map((m) => (
          <option key={m.model}>{m.model}</option>
        ))}
      </select>
      {!!levels.length && model && (
        <select
          aria-label="Thinking"
          title="Thinking for next turn"
          disabled={disabled}
          value={thinking ?? ''}
          onChange={(event) => submit(model, event.target.value)}
        >
          {!levels.includes(thinking ?? '') && (
            <option disabled value={thinking ?? ''}>
              {thinking || 'Choose thinking'}
            </option>
          )}
          {levels.map((level) => (
            <option key={level}>{level}</option>
          ))}
        </select>
      )}
    </div>
  );
}
