import { Button } from 'antd';
import type { Chat, TaskCard } from '../../api/types';
import type { LaunchPreset } from '../../state/useWorkbench';
import { ArchivedBarMetrics } from '../metrics/SubagentContextUsage';

// Read-only context distinguishes a linked checkout from an ordinary working directory.
const worktreeRemoved = 'Worktree removed from disk';
const directoryRemoved = 'Working directory removed from disk';
const readOnly = 'read-only';
const newChatOn = (branch: string) => `New chat on ${branch}`;

/** Describes the reason a checkout's history is read-only. */
export function removedCheckoutContext(task: TaskCard) {
  return task.worktree?.is_linked ? worktreeRemoved : directoryRemoved;
}

/** Replaces the composer for a removed checkout without losing the chat history. */
export function RemovedWorktreeBar({
  task,
  chat,
  onLaunch,
}: {
  /** Historical chat whose checkout is gone. */
  task: TaskCard;
  /** Historical managed chat snapshot carrying optional metrics. */
  chat?: Chat;
  /** Opens a fresh launch rather than recreating the historical directory. */
  onLaunch?: (preset: LaunchPreset) => void;
}) {
  const checkout = task.worktree;
  const branch = checkout?.branch_exists ? checkout.branch : undefined;
  return (
    <div className="sf-archived-bar sf-removed-checkout">
      <span>
        {removedCheckoutContext(task)} · {readOnly}
      </span>
      {branch && (
        <Button
          type="text"
          className="sf-inline-action"
          size="small"
          disabled={!onLaunch}
          onClick={() =>
            onLaunch?.({
              projectKey: task.project.key,
              mode: 'new_worktree',
              baseRef: `refs/heads/${branch}`,
              checkoutDirectly: !checkout?.branch_occupied,
            })
          }
        >
          <span className="sf-removed-checkout-label">{newChatOn(branch)}</span>
        </Button>
      )}
      <ArchivedBarMetrics chat={chat} />
    </div>
  );
}
