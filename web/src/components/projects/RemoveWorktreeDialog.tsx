import { useMutation } from '@tanstack/react-query';
import { Button } from 'antd';
import { useState } from 'react';
import { forgetExternalWorktree, removeManagedWorktree, WorkspaceApiError } from '../../api/client';
import type { Worktree, WorktreeRemoveOptions } from '../../api/types';
import { abbreviateHomePath } from '../../utils/format';
import { WorktreeLabel } from '../ui/EntityIcon';
import projectStyles from './ProjectDialogs.module.css';
import removalStyles from './WorktreeRemoval.module.css';

import {
  type BranchConsent,
  branchCleanupWarning,
  branchDeleteWarning,
  retryStatusLabel,
  WorktreeRemovalChecks,
  worktreeRemovalPlan,
} from './WorktreeRemovalChecks';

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
  const plan = worktreeRemovalPlan({
    rawBranch: tree.branch,
    status,
    dirtyConflict,
    branchConsent,
  });
  const needsDiscard = !external && plan.needsDiscard;
  const busy = remove.isPending || forget.isPending;
  const result = remove.data;
  const branchWarning = result?.removed ? result.branch_delete_error : undefined;

  function confirm() {
    if (external) forget.mutate();
    else
      remove.mutate({
        force_discard_uncommitted: needsDiscard && discard ? true : undefined,
        delete_branch_name: plan.deleteBranch ? plan.branch : undefined,
        expected_branch_oid: plan.deleteBranch ? plan.deleteBranchOid : undefined,
      });
  }

  return (
    <section role="dialog" aria-label={`${action}?`} className={projectStyles.confirm}>
      <strong>{action}?</strong>
      <small>
        {tree.chat_count} total chats · {tree.active_chat_count} active
      </small>
      <div className={projectStyles.removalDetails}>
        <strong className="sf-project-ellipsis" title={plan.branch}>
          <WorktreeLabel>{plan.branch}</WorktreeLabel>
        </strong>
        <small className="sf-checkout-path-wrap" title={tree.path}>
          {abbreviateHomePath(tree.path, homePath)}
        </small>
        {branchWarning ? (
          <div role="status">
            <p>{result?.branch_deleted ? branchCleanupWarning : branchDeleteWarning}</p>
            <p className={removalStyles.diagnostic}>{branchWarning}</p>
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
                {retryStatusLabel}
              </Button>
            )}
          </>
        ) : (
          <>
            <p>Remove this directory from disk. Existing chats remain readable.</p>
            <WorktreeRemovalChecks
              inspecting={inspecting}
              checkingStatus={checkingStatus}
              status={status}
              plan={plan}
              busy={busy}
              discard={discard}
              onDiscardChange={setDiscard}
              onBranchConsentChange={setBranchConsent}
              onRetryStatus={onRetryStatus}
            />
          </>
        )}
        {error && (
          <div role="alert" className={removalStyles.diagnostic}>
            {error.message}
          </div>
        )}
      </div>
      <div className="sf-project-footer">
        <Button size="small" onClick={onClose} disabled={busy}>
          {branchWarning ? 'Close' : 'Cancel'}
        </Button>
        {!branchWarning && (
          <Button
            size="small"
            type="primary"
            danger={!external}
            className="sf-stable-loading"
            loading={busy}
            disabled={active || waitingForStatus || (needsDiscard && !discard)}
            onClick={confirm}
          >
            {action}
          </Button>
        )}
      </div>
    </section>
  );
}
