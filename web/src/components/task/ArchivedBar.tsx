import type { Chat, TaskCard } from '../../api/types';
import { ArchivedBarMetrics } from '../metrics/SubagentContextUsage';
import { removedCheckoutContext } from './RemovedWorktreeBar';

// Read-only notices distinguish the two archived item types.
const archivedChat = 'Archived chat · read-only';
const archivedSession = 'Archived session · read-only';

// Replaces the archived composer's input with a quiet notice and any saved session metrics.
export function ArchivedBar({ task, chat }: { task: TaskCard; chat?: Chat }) {
  return (
    <div className="sf-archived-bar">
      <span>
        <span>{task.kind === 'managed' ? archivedChat : archivedSession}</span>
        {task.worktree?.removed && <span> · {removedCheckoutContext(task)}</span>}
      </span>
      <ArchivedBarMetrics chat={chat} />
    </div>
  );
}
