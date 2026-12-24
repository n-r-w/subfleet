import { useMutation } from '@tanstack/react-query';
import { Button } from 'antd';
import { useState } from 'react';
import { forgetExternalWorktree, removeManagedWorktree, WorkspaceApiError } from '../../api/client';
import type { Worktree, WorktreeRemoveOptions } from '../../api/types';
import { abbreviateHomePath } from '../../utils/format';
import { ProjectDialog } from './ProjectDialog';
import { checkoutBranchLabel, hasDirtyChanges, uncommittedChanges } from './worktreeLabels';

/** A branch-deletion opt-in binds to the branch and exact reviewed tip. */
interface BranchConsent {
  /** Local branch offered for deletion. */
  branch: string;
  /** Reviewed tip checked again by the daemon. */
  oid: string;
}

/** Removal diagnostics shown when a preview is pending or unavailable. */
const checkingGit = 'Checking Git status…';
const unverifiedRisks =
  'Could not verify local risks, including ignored files and unpushed or unreferenced commits. Check the directory before removing it.';
const retryLabel = 'Retry';

/** Worktree removal succeeded; the branch outcome and Git diagnostic are separate. */
const branchCleanupWarning =
  'The worktree was removed and the local branch was deleted, but its tracking configuration could not be cleaned up.';
const branchDeleteWarning =
  'The worktree was removed, but the local branch was kept because deletion failed.';
const unpushedWarning = (count: number) =>
  count === 1
    ? '1 unpushed commit. Push the branch if you need it remotely.'
    : `${count} unpushed commits. Push the branch if you need them remotely.`;

/** Confirms disk removal or a registry-only external forget without moving settings. */
export function RemoveWorktreeDialog({
  projectKey,
  tree,
  homePath,
  checkingStatus,
  onRetryStatus,
  onClose,
  onChanged,
}: {
  /** Owning project identity. */
  projectKey: string;
  /** Latest visible checkout and status, with a registered identity. */
  tree: Worktree & { id: string };
  /** Home directory for path abbreviation. */
  homePath?: string;
  /** Whether the current Git safety preview is still being fetched. */
  checkingStatus: boolean;
  /** Requests a fresh Git safety preview. */
  onRetryStatus: () => void;
  /** Returns focus to the settings view. */
  onClose: () => void;
  /** Refreshes settings and other workspace consumers after disk or registry changes. */
  onChanged: () => void;
}) {
  const [discard, setDiscard] = useState(false);
  const [branchConsent, setBranchConsent] = useState<BranchConsent>();
  const [dirtyConflict, setDirtyConflict] = useState<WorkspaceApiError['workspace']>();
  const external = tree.ownership === 'external';
  // A stale preview cannot authorize disk removal or branch deletion.
  const inspecting = !external && !tree.missing_on_disk;
  const waitingForStatus = inspecting && checkingStatus;
  const status = inspecting && !checkingStatus ? tree.status : undefined;
  const branch = checkoutBranchLabel(tree.branch);
  const action = external ? 'Forget worktree' : 'Remove worktree';
  const forget = useMutation({
    mutationFn: () => forgetExternalWorktree(projectKey, tree.id),
    onSuccess: () => {
      onChanged();
      onClose();
    },
  });
  const remove = useMutation({
    mutationFn: (options: WorktreeRemoveOptions) =>
      removeManagedWorktree(projectKey, tree.id, options),
    onError: (error) => {
      if (!(error instanceof WorkspaceApiError)) return;
      if (error.code === 'worktree_dirty') {
        setDiscard(false);
        setDirtyConflict(error.workspace);
      }
      if (['worktree_branch_changed', 'branch_not_merged', 'branch_protected'].includes(error.code))
        setBranchConsent(undefined);
    },
    onSuccess: (result) => {
      onChanged();
      if (!result.branch_delete_error) onClose();
    },
  });
  const error = forget.error ?? remove.error;
  const conflict = error instanceof WorkspaceApiError ? error.workspace : undefined;
  const activeConflict = conflict?.code === 'worktree_active_work';
  const active = !external && (tree.running_count > 0 || activeConflict);
  const runningChats = `${tree.running_count} running ${tree.running_count === 1 ? 'chat' : 'chats'}`;
  const dirtyStatus = dirtyConflict
    ? {
        modified_count: dirtyConflict.modified_count ?? 0,
        untracked_count: dirtyConflict.untracked_count ?? 0,
        dirty_submodules: dirtyConflict.dirty_submodules ?? false,
      }
    : status;
  const dirty = uncommittedChanges(dirtyStatus);
  const needsDiscard = !external && (hasDirtyChanges(dirtyStatus) || !!dirtyConflict);
  const oid =
    status?.can_delete_branch && status.head_oid && tree.branch ? status.head_oid : undefined;
  const deleteBranch = !!oid && branchConsent?.branch === branch && branchConsent.oid === oid;
  const busy = remove.isPending || forget.isPending;
  const result = remove.data;
  const branchWarning = result?.removed ? result.branch_delete_error : undefined;

  function confirm() {
    if (external) forget.mutate();
    else
      remove.mutate({
        force_discard_uncommitted: needsDiscard && discard ? true : undefined,
        delete_branch_name: deleteBranch ? branch : undefined,
        expected_branch_oid: deleteBranch ? oid : undefined,
      });
  }

  return (
    <ProjectDialog
      title={`${action}?`}
      onClose={onClose}
      busy={busy}
      footer={
        <div className="sf-project-footer">
          <Button size="small" onClick={onClose} disabled={busy}>
            {branchWarning ? 'Close' : 'Cancel'}
          </Button>
          {!branchWarning && (
            <Button
              size="small"
              type="primary"
              danger={!external}
              loading={busy}
              disabled={active || waitingForStatus || (needsDiscard && !discard)}
              onClick={confirm}
            >
              {action}
            </Button>
          )}
        </div>
      }
    >
      <div className="sf-project-removal-details">
        <strong className="sf-project-ellipsis" title={branch}>
          {branch}
        </strong>
        <small className="sf-checkout-path-wrap" title={tree.path}>
          {abbreviateHomePath(tree.path, homePath)}
        </small>
        {branchWarning ? (
          <div role="status">
            <p>{result?.branch_deleted ? branchCleanupWarning : branchDeleteWarning}</p>
            <p className="sf-project-diagnostic">{branchWarning}</p>
          </div>
        ) : external ? (
          <p>Forget this worktree in Subfleet only. Its files and Git branch stay on disk.</p>
        ) : active ? (
          <>
            <p>
              Stop active work before removing this checkout. {runningChats}
              {conflict?.active_subagents !== undefined
                ? ` · ${conflict.active_subagents} active subagents at last attempt`
                : ''}
              .
            </p>
            {activeConflict && tree.running_count === 0 && (
              <Button size="small" onClick={() => remove.reset()}>
                {retryLabel}
              </Button>
            )}
          </>
        ) : (
          <>
            <p>Remove this directory from disk. Existing chats remain readable.</p>
            {waitingForStatus && <p role="status">{checkingGit}</p>}
            {inspecting && !checkingStatus && !status && (
              <div className="sf-project-removal-warning">
                <p>{unverifiedRisks}</p>
                <Button size="small" onClick={onRetryStatus} disabled={busy}>
                  {retryLabel}
                </Button>
              </div>
            )}
            {status?.locked && <p>This checkout is locked. Unlock it in Git before removing it.</p>}
            {(needsDiscard ||
              status?.detached_unreferenced_commits ||
              !!status?.unpushed_count) && (
              <div className="sf-project-removal-warning">
                {needsDiscard && (
                  <p>Uncommitted changes will be lost{dirty ? `: ${dirty}` : ''}.</p>
                )}
                {!!status?.unpushed_count && <p>{unpushedWarning(status.unpushed_count)}</p>}
                {status?.detached_unreferenced_commits && (
                  <p>Unreferenced commits may be lost. Save them on a branch first if needed.</p>
                )}
              </div>
            )}
            {(dirtyConflict?.ignored_present ?? status?.ignored_present) && (
              <small>Ignored files will also be removed with the directory.</small>
            )}
            {needsDiscard && (
              <label>
                <input
                  type="checkbox"
                  checked={discard}
                  disabled={busy}
                  onChange={(event) => setDiscard(event.target.checked)}
                />{' '}
                Discard uncommitted files
              </label>
            )}
            {oid && (
              <label>
                <input
                  type="checkbox"
                  checked={deleteBranch}
                  disabled={busy}
                  onChange={(event) =>
                    setBranchConsent(event.target.checked ? { branch, oid } : undefined)
                  }
                />{' '}
                Delete local branch {branch}
              </label>
            )}
          </>
        )}
        {error && (
          <div role="alert" className="sf-project-diagnostic">
            {error.message}
          </div>
        )}
      </div>
    </ProjectDialog>
  );
}
