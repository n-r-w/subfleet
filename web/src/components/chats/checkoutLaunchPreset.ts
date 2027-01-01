import type { TaskCard } from '../../api/types';
import type { LaunchPreset } from '../../state/useWorkbench';

// Only a registered worktree can be preselected instead of the project folder.
const newChat = 'New chat';
const newWorktreeChat = 'New chat in this worktree';

/** Names the launch target consistently in the chat header and sidebar menu. */
export function checkoutLaunchLabel(preset: LaunchPreset): string {
  return preset.mode === 'existing' ? newWorktreeChat : newChat;
}

/** Availability and registration of a launch destination. */
type CheckoutLaunchTarget = {
  /** Project used by the launch form. */
  projectKey: string;
  /** Directory initially selected for launch. */
  cwd?: string;
  /** Whether the selected checkout is unavailable on disk. */
  missingOnDisk?: boolean;
} & (
  | { /** Launches in main or a plain folder. */ kind: 'main' | 'folder' | 'project' }
  | {
      /** Launches in a registered linked checkout. */ kind: 'linked' /** Immutable worktree identity. */;
      worktreeId: string;
    }
);

/** Builds a preset for an available checkout. */
export function checkoutLaunchPreset(target: CheckoutLaunchTarget): LaunchPreset | undefined {
  if (target.missingOnDisk) return undefined;
  const preset = { projectKey: target.projectKey, cwd: target.cwd };
  if (target.kind === 'linked')
    return { ...preset, mode: 'existing', worktreeId: target.worktreeId };
  return target.kind === 'main' ? { ...preset, mode: 'main' } : preset;
}

/** Targets the chat's current checkout, or just its project for an unregistered linked checkout. */
export function taskCheckoutLaunchPreset(task: TaskCard): LaunchPreset | undefined {
  const checkout = task.worktree;
  if (checkout?.removed) return undefined;
  const projectKey = task.project.key;
  const cwd =
    task.project.path ?? (checkout?.is_linked ? undefined : task.physical_cwd || task.cwd);
  if (checkout?.is_linked && checkout.id)
    return checkoutLaunchPreset({
      kind: 'linked',
      projectKey,
      cwd: checkout.path,
      worktreeId: checkout.id,
    });
  return checkoutLaunchPreset({
    projectKey,
    cwd,
    kind: task.project.is_git && !checkout?.is_linked ? 'main' : 'folder',
  });
}
