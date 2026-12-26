import { useQuery } from '@tanstack/react-query';
import { Button, Modal } from 'antd';
import { useState } from 'react';
import { getProjectWorktrees, WorkspaceApiError } from '../../api/client';
import type { TaskCard, WorktreeRemoveOptions } from '../../api/types';
import { abbreviateHomePath } from '../../utils/format';
import {
  type BranchConsent,
  branchCleanupWarning,
  branchDeleteWarning,
  discardUncommittedLabel,
  WorktreeRemovalChecks,
  worktreeRemovalPlan,
} from '../projects/WorktreeRemovalChecks';
import { checkoutBranchLabel } from '../projects/worktreeLabels';
import type { LifecycleConfirmation, RemovableWorktree, TaskLifecycle } from './useTaskLifecycle';

/** Stable UI labels and notices for combined chat and managed-worktree deletion. */
const alsoRemoveWorktreeLabel = 'Also remove worktree from disk';
const deleteChatAndWorktreeLabel = 'Delete chat & worktree';
const stopAndDeleteLabel = 'Stop & Delete';
const stopAndDeleteWithWorktreeLabel = 'Stop & Delete with worktree';
const deletePermanentlyLabel = 'Delete permanently';
const removeWorktreeLabel = 'Remove worktree';
const worktreeNotRemovedTitle = 'Worktree was not removed';
const worktreeRemovedTitle = 'Worktree removed';
const uncheckToDeleteChatOnlyHint =
  'Uncheck “Also remove worktree from disk” to delete only the chat.';
const sharedWorktreeChangedNotice = 'Another chat is using this worktree.';
const missingWorktreeNotice = 'This worktree was already removed.';
const settingsFallbackHint =
  'You can also remove this worktree later from Project settings → Worktrees.';
const repositoryUnchangedAssurance =
  'Subfleet history will be removed permanently. Repository files and local changes on disk will not be affected.';

/** Compact branch icon shown beside the worktree branch name. */
function BranchIcon() {
  return (
    <svg
      width="12"
      height="12"
      viewBox="0 0 16 16"
      fill="none"
      stroke="currentColor"
      strokeWidth="1.5"
      strokeLinecap="round"
      strokeLinejoin="round"
      className="sf-wt-branch-icon"
      aria-hidden="true"
    >
      <circle cx="4.5" cy="3.5" r="1.7" />
      <circle cx="4.5" cy="12.5" r="1.7" />
      <circle cx="11.5" cy="5.5" r="1.7" />
      <path d="M4.5 5.2v5.6M11.5 7.2c0 2.8-2.5 3.6-7 3.6" />
    </svg>
  );
}

/** Renders the branch name and abbreviated checkout path for a managed worktree. */
function WorktreeSummary({
  branch,
  path,
  homePath,
}: {
  branch?: string;
  path: string;
  homePath?: string;
}) {
  const label = checkoutBranchLabel(branch);
  return (
    <div className="sf-wt-delete-meta">
      <div className="sf-wt-branch-line">
        <BranchIcon />
        <strong className="sf-project-ellipsis" title={label}>
          {label}
        </strong>
      </div>
      <small className="sf-checkout-path-wrap" title={path}>
        {abbreviateHomePath(path, homePath)}
      </small>
    </div>
  );
}

/** Confirms deleting the last chat on a managed worktree with opt-in disk removal. */
function DeleteTaskWithWorktreeDialog({
  task,
  worktree,
  stopping,
  stopMessage,
  externalCount,
  busy,
  homePath,
  onCancel,
  onConfirm,
}: {
  task: TaskCard;
  worktree: RemovableWorktree;
  stopping: boolean;
  stopMessage: string;
  externalCount: number;
  busy: boolean;
  homePath?: string;
  onCancel: () => void;
  onConfirm: (worktreeOptions?: WorktreeRemoveOptions) => void;
}) {
  const [removeWorktree, setRemoveWorktree] = useState(false);
  const [discard, setDiscard] = useState(false);
  const [branchConsent, setBranchConsent] = useState<BranchConsent>();

  // Inspect live Git status only once the user opts into removing the checkout from disk.
  const statusQuery = useQuery({
    queryKey: ['worktreeDeletePreview', task.project.key, worktree.id],
    queryFn: ({ signal }) => getProjectWorktrees(task.project.key, true, signal),
    enabled: removeWorktree,
    staleTime: 0,
    gcTime: 0,
    retry: false,
  });

  const liveTree = statusQuery.data?.worktrees.find((item) => item.id === worktree.id);
  const loaded = statusQuery.isSuccess;
  const checkingStatus = statusQuery.isPending || statusQuery.isFetching;
  const alreadyRemoved = loaded && !liveTree;
  const sharedNow = loaded && !!liveTree && liveTree.chat_count > 1;
  const inspecting = !alreadyRemoved && !sharedNow && !liveTree?.missing_on_disk;
  const status = inspecting && !checkingStatus && loaded ? liveTree?.status : undefined;
  const rawBranch = liveTree?.branch ?? worktree.branch;
  const plan = worktreeRemovalPlan({ rawBranch, status, branchConsent });

  const blocked =
    removeWorktree &&
    (checkingStatus ||
      alreadyRemoved ||
      sharedNow ||
      plan.locked ||
      (plan.needsDiscard && !discard));

  const okText = stopping
    ? removeWorktree
      ? stopAndDeleteWithWorktreeLabel
      : stopAndDeleteLabel
    : removeWorktree
      ? deleteChatAndWorktreeLabel
      : deletePermanentlyLabel;

  function handleConfirm() {
    if (!removeWorktree) {
      onConfirm(undefined);
      return;
    }
    onConfirm({
      force_discard_uncommitted: plan.needsDiscard && discard ? true : undefined,
      delete_branch_name: plan.deleteBranch ? plan.branch : undefined,
      expected_branch_oid: plan.deleteBranch ? plan.deleteBranchOid : undefined,
    });
  }

  return (
    <Modal
      open
      title={`Delete “${task.title}” permanently?`}
      classNames={{ body: 'sf-lifecycle-confirmation' }}
      okText={okText}
      okButtonProps={{ danger: true, disabled: blocked }}
      confirmLoading={busy}
      cancelButtonProps={{ disabled: busy }}
      keyboard={!busy}
      mask={{ closable: !busy }}
      onCancel={onCancel}
      onOk={handleConfirm}
    >
      {stopping && <p>{stopMessage}</p>}
      {externalCount > 0 && <p>External CLI processes will not be closed by Subfleet.</p>}

      <div className="sf-wt-delete-section" data-checked={removeWorktree || undefined}>
        <label className="sf-wt-check-row sf-wt-check-primary">
          <input
            type="checkbox"
            checked={removeWorktree}
            disabled={busy}
            onChange={(event) => {
              const checked = event.target.checked;
              setRemoveWorktree(checked);
              if (!checked) {
                setDiscard(false);
                setBranchConsent(undefined);
              }
            }}
          />{' '}
          <span>{alsoRemoveWorktreeLabel}</span>
        </label>

        <div className="sf-wt-delete-indent">
          <WorktreeSummary branch={rawBranch} path={worktree.path} homePath={homePath} />

          {removeWorktree && (
            <div className="sf-wt-delete-details">
              {alreadyRemoved ? (
                <div className="sf-project-removal-warning" role="status">
                  <p>{missingWorktreeNotice}</p>
                  <small className="sf-wt-delete-hint">{uncheckToDeleteChatOnlyHint}</small>
                </div>
              ) : sharedNow ? (
                <div className="sf-project-removal-warning" role="status">
                  <p>{sharedWorktreeChangedNotice}</p>
                  <small className="sf-wt-delete-hint">{uncheckToDeleteChatOnlyHint}</small>
                </div>
              ) : (
                <WorktreeRemovalChecks
                  inspecting={inspecting}
                  checkingStatus={checkingStatus}
                  status={status}
                  plan={plan}
                  busy={busy}
                  discard={discard}
                  onDiscardChange={setDiscard}
                  onBranchConsentChange={setBranchConsent}
                  onRetryStatus={() => void statusQuery.refetch()}
                  lockedHint={uncheckToDeleteChatOnlyHint}
                />
              )}
            </div>
          )}
        </div>
      </div>

      {!removeWorktree ? (
        <p className="sf-wt-delete-hint">{repositoryUnchangedAssurance}</p>
      ) : plan.deleteBranch ? (
        <p className="sf-wt-delete-hint">
          Subfleet history, this worktree directory, and local branch{' '}
          <code className="sf-branch-code">{plan.branch}</code> will be removed permanently.
        </p>
      ) : (
        <p className="sf-wt-delete-hint">
          Subfleet history and this worktree directory will be removed permanently.
        </p>
      )}
    </Modal>
  );
}

/** Recovers from a failed worktree removal after the owning chat was already deleted. */
function WorktreeRemovalRecoveryDialog({
  action,
  busy,
  homePath,
  onClose,
  onRetry,
}: {
  action: Extract<LifecycleConfirmation, { kind: 'worktreeRemovalFailed' }>;
  busy: boolean;
  homePath?: string;
  onClose: () => void;
  onRetry: (options: WorktreeRemoveOptions) => void;
}) {
  const [discard, setDiscard] = useState(false);
  const workspaceErr = action.error instanceof WorkspaceApiError ? action.error : undefined;
  const dirtyConflict =
    workspaceErr?.code === 'worktree_dirty' ? workspaceErr.workspace : undefined;
  const staleBranch =
    !!workspaceErr &&
    ['worktree_branch_changed', 'branch_not_merged', 'branch_protected'].includes(
      workspaceErr.code,
    );
  const plan = worktreeRemovalPlan({
    rawBranch: action.worktree.branch,
    dirtyConflict,
  });
  const needsDiscard = !!dirtyConflict;
  const locked = workspaceErr?.code === 'worktree_locked';

  function handleRetry() {
    const next: WorktreeRemoveOptions = {
      ...action.options,
      force_discard_uncommitted:
        needsDiscard && discard ? true : action.options.force_discard_uncommitted,
    };
    if (staleBranch) {
      delete next.delete_branch_name;
      delete next.expected_branch_oid;
    }
    onRetry(next);
  }

  return (
    <Modal
      open
      title={worktreeNotRemovedTitle}
      classNames={{ body: 'sf-lifecycle-confirmation' }}
      okText={removeWorktreeLabel}
      okButtonProps={{ danger: true, disabled: locked || (needsDiscard && !discard) }}
      cancelText="Close"
      confirmLoading={busy}
      cancelButtonProps={{ disabled: busy }}
      keyboard={!busy}
      mask={{ closable: !busy }}
      onCancel={onClose}
      onOk={handleRetry}
    >
      <p>Chat “{action.task.title}” was deleted, but its managed worktree is still on disk.</p>
      <div className="sf-wt-delete-section" data-checked="true">
        <WorktreeSummary
          branch={action.worktree.branch}
          path={action.worktree.path}
          homePath={homePath}
        />
        <div role="alert" className="sf-project-diagnostic sf-wt-delete-error">
          {action.error instanceof Error ? action.error.message : String(action.error)}
          {plan.dirty ? ` (${plan.dirty})` : ''}
        </div>
        {plan.ignoredPresent && (
          <small className="sf-wt-delete-hint">
            Ignored files will also be removed with the directory.
          </small>
        )}
        {needsDiscard && (
          <label className="sf-wt-check-row">
            <input
              type="checkbox"
              checked={discard}
              disabled={busy}
              onChange={(event) => setDiscard(event.target.checked)}
            />{' '}
            <span>{discardUncommittedLabel}</span>
          </label>
        )}
        <small className="sf-wt-delete-hint">{settingsFallbackHint}</small>
      </div>
    </Modal>
  );
}

/** Displays a non-fatal branch cleanup diagnostic after both chat and worktree were removed. */
function WorktreeBranchWarningDialog({
  action,
  homePath,
  onClose,
}: {
  action: Extract<LifecycleConfirmation, { kind: 'worktreeBranchWarning' }>;
  homePath?: string;
  onClose: () => void;
}) {
  return (
    <Modal
      open
      title={worktreeRemovedTitle}
      classNames={{ body: 'sf-lifecycle-confirmation' }}
      footer={
        <Button size="small" onClick={onClose}>
          Close
        </Button>
      }
      onCancel={onClose}
    >
      <WorktreeSummary
        branch={action.worktree.branch}
        path={action.worktree.path}
        homePath={homePath}
      />
      <div role="status">
        <p>{action.branchDeleted ? branchCleanupWarning : branchDeleteWarning}</p>
        <p className="sf-project-diagnostic">{action.error}</p>
      </div>
    </Modal>
  );
}

/** Routes worktree-aware chat deletion and post-delete recovery confirmations. */
export function DeleteTaskWorktreeModal({
  lifecycle,
  worktree,
  stopping,
  stopMessage,
  externalCount,
  homePath,
}: {
  lifecycle: TaskLifecycle;
  worktree?: RemovableWorktree;
  stopping: boolean;
  stopMessage: string;
  externalCount: number;
  homePath?: string;
}) {
  const { confirmation, busy, cancel, confirm, retryWorktreeRemoval } = lifecycle;
  if (!confirmation) return null;
  if (confirmation.kind === 'worktreeRemovalFailed') {
    return (
      <WorktreeRemovalRecoveryDialog
        key={`${confirmation.task.id}-${confirmation.attempt}`}
        action={confirmation}
        busy={busy}
        homePath={homePath}
        onClose={cancel}
        onRetry={retryWorktreeRemoval}
      />
    );
  }
  if (confirmation.kind === 'worktreeBranchWarning') {
    return (
      <WorktreeBranchWarningDialog action={confirmation} homePath={homePath} onClose={cancel} />
    );
  }
  if (confirmation.kind === 'deleteTask' && worktree) {
    return (
      <DeleteTaskWithWorktreeDialog
        key={confirmation.task.id}
        task={confirmation.task}
        worktree={worktree}
        stopping={stopping}
        stopMessage={stopMessage}
        externalCount={externalCount}
        busy={busy}
        homePath={homePath}
        onCancel={cancel}
        onConfirm={confirm}
      />
    );
  }
  return null;
}
