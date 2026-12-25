import type { TaskCard } from '../../api/types';
import type { LaunchPreset } from '../../state/useWorkbench';

// Only a registered worktree can be preselected instead of the project folder.
const newChat = 'New chat';
const newWorktreeChat = 'New chat in this worktree';

/** Names the launch target consistently in the chat header and sidebar menu. */
export function checkoutLaunchLabel(preset: LaunchPreset): string {
  return preset.mode === 'existing' ? newWorktreeChat : newChat;
}

/** Targets the chat's current checkout, or just its project for an unregistered linked checkout. */
export function checkoutLaunchPreset(task: TaskCard): LaunchPreset | undefined {
  const checkout = task.worktree;
  if (checkout?.removed) return undefined;
  const projectKey = task.project.key;
  const cwd =
    task.project.path ?? (checkout?.is_linked ? undefined : task.physical_cwd || task.cwd);
  if (!checkout?.is_linked)
    return task.project.is_git ? { projectKey, cwd, mode: 'main' } : { projectKey, cwd };
  return checkout.id
    ? { projectKey, cwd: checkout.path, mode: 'existing', worktreeId: checkout.id }
    : { projectKey, cwd };
}
