import { createWorktree } from '../../api/client';
import type { CreateWorktreeRequest } from '../../api/types';
import { useProvision } from '../../state/useProvision';

/** Retain checkout creation results for chat admission retries. */
export function useLaunchProvision() {
  return useProvision<Omit<CreateWorktreeRequest, 'operation_id'>>(createWorktree);
}

/** Checkout provisioning state shared by the launch form and its fixed workspace slot. */
export type LaunchProvision = ReturnType<typeof useLaunchProvision>;
