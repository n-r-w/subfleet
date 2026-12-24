import type { TaskCard } from '../../api/types';

// Read-only notices distinguish the two archived item types.
const archivedChat = 'Archived chat · read-only';
const archivedSession = 'Archived session · read-only';

// Replaces the archived composer's input with a quiet notice.
export function ArchivedBar({ task }: { task: TaskCard }) {
  return (
    <div className="sf-archived-bar">
      {task.kind === 'managed' ? archivedChat : archivedSession}
    </div>
  );
}
