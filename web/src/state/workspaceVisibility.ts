import { useSyncExternalStore } from 'react';

/** Automatic workspace HTTP reads only run in a visible document. */
export const workspaceVisible = () => document.visibilityState !== 'hidden';

/** Observes the same visibility transition used by demand replacement. */
export function onWorkspaceVisibility(listener: () => void) {
  document.addEventListener('visibilitychange', listener);
  return () => document.removeEventListener('visibilitychange', listener);
}

/** Enables declarative workspace reads without blocking explicit actions. */
export function useWorkspaceVisible() {
  return useSyncExternalStore(onWorkspaceVisibility, workspaceVisible);
}
