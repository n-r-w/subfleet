import type { TaskCard } from '../../api/types';
import type { LaunchPreset } from '../../state/useWorkbench';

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
