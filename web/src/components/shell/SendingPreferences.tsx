import type { Workbench } from '../../state/useWorkbench';

/** Workbench options for submitting while a reply is active. */
const modes = { queue: 'Queue', steer: 'Steer' } as const;

/** Lets the operator choose how to send while the conversation is working. */
export default function SendingPreferences({
  sending: [mode, update],
}: {
  /** Current sending preference and its setter. */
  sending: Workbench['sending'];
}) {
  return (
    <fieldset className="sf-sending">
      <legend>Sending while working</legend>
      {(['queue', 'steer'] as const).map((value) => (
        <label key={value}>
          <input
            type="radio"
            name="sending"
            checked={mode === value}
            onChange={() => update(value)}
          />
          {modes[value]}
        </label>
      ))}
      <small>Steer guides the current reply when supported. Otherwise, messages queue.</small>
    </fieldset>
  );
}
