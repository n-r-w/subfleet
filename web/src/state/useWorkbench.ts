import { useQueryClient } from '@tanstack/react-query';
import { useCallback, useLayoutEffect, useMemo, useRef, useState } from 'react';
import type { TaskState } from './taskHistory';
import { usePreference } from './usePreference';
import { useReceiptPolling } from './useReceiptPolling';
import { useWorkbenchReconciliation } from './useWorkbenchReconciliation';
import { useWorkbenchRecovery } from './useWorkbenchRecovery';
import { useWorkbenchSubmission } from './useWorkbenchSubmission';
import { blocking, blocksOpen, matchesTaskKey } from './workbenchJournal';
import { useWorkbenchJournal } from './workbenchJournalStore';

export {
  type Attachment,
  type Draft,
  type Edit,
  type Operation,
  queueEdit,
  randomId,
  stopKey,
} from './workbenchJournal';

/** Initial project, checkout and branch choices for New chat. */
export interface LaunchPreset {
  /** Project identity. */
  projectKey?: string;
  /** Initial folder when no project entry is available. */
  cwd?: string;
  /** Initial workspace mode. */
  mode?: 'main' | 'new_worktree' | 'existing';
  /** Registered checkout to reuse. */
  worktreeId?: string;
  /** Fully qualified Git base ref from the originating checkout, when known. */
  baseRef?: string;
  /** Prefer checking out that branch without creating another branch. */
  checkoutDirectly?: boolean;
}

// Tab-local recovery state and managed mutations used by Workbench views.
export type Workbench = ReturnType<typeof useWorkbench>;

// Connects tab-local recovery and managed operations to the shell.
export function useWorkbench(
  live: boolean,
  snapshot: TaskState | undefined,
  onDeleted: (ids: string[]) => void,
  setLaunchPreset: (preset?: LaunchPreset) => void,
) {
  const client = useQueryClient();
  const { store, local, ready, storageError } = useWorkbenchJournal();
  const { tracksTask, consume, restoreDraft, acknowledgeCreation } = useWorkbenchRecovery(
    store,
    snapshot?.task.id,
  );
  const [errors, setErrors] = useState<Record<string, Error | undefined>>({});
  const [sendingMode, setSendingMode] = usePreference('subfleet:sending', 'queue', 'steer');
  const sendingModeSetter = useRef(setSendingMode);
  useLayoutEffect(() => {
    sendingModeSetter.current = setSendingMode;
  }, [setSendingMode]);
  const sendingPreference = useMemo(
    () => [sendingMode, (next: typeof sendingMode) => sendingModeSetter.current(next)] as const,
    [sendingMode],
  );

  // Clear a confirmed deletion synchronously so late receipts cannot settle it.
  function purgeTasks(taskIds: string[]) {
    const ids = new Set(taskIds);
    for (const [key, stop] of Object.entries(store.getLocal().stops ?? {})) {
      if (matchesTaskKey(key, ids)) client.removeQueries({ queryKey: ['stopReceipt', stop.id] });
    }
    setErrors((previous) =>
      Object.fromEntries(Object.entries(previous).filter(([key]) => !matchesTaskKey(key, ids))),
    );
    store.purge(ids);
  }

  const report = useCallback((key: string, error?: Error) => {
    setErrors((old) => ({ ...old, [key]: error }));
  }, []);

  const reconcile = useWorkbenchReconciliation(store, local.pending, snapshot, report);
  const { run, sending } = useWorkbenchSubmission(store, live, report, reconcile);
  const receiptIssue = useReceiptPolling({
    live,
    pending: local.pending,
    task: snapshot?.task.id,
    attemptSnapshot: snapshot?.chat,
    store,
    sending,
    reconcile,
    onDeleted,
  });

  const enabled = ready && live && !storageError;
  return {
    store,
    local,
    pending: (id: string) => blocking(local, id),
    blocksOpen: (id: string) => blocksOpen(blocking(local, id)),
    consume,
    restoreDraft,
    ready,
    enabled,
    live,
    storageError,
    errors,
    receiptIssue,
    draft: store.draft,
    edit: store.edit,
    setLaunchPreset,
    sending: sendingPreference,
    run,
    acknowledgeCreation,
    purgeTasks,
    tracksTask,
    report,
  };
}
