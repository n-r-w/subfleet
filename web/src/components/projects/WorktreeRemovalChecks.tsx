import { Button } from 'antd';
import type { WorkspaceError, WorktreeGitStatus } from '../../api/types';
import removalStyles from './WorktreeRemoval.module.css';
import { checkoutBranchLabel, hasDirtyChanges, uncommittedChanges } from './worktreeLabels';

/** A branch-deletion opt-in binds to the branch and exact reviewed tip. */
export interface BranchConsent {
  /** Local branch offered for deletion. */
  branch: string;
  /** Reviewed tip checked again by the daemon. */
  oid: string;
}

/** Removal diagnostics shared between Project settings and chat-delete dialogs. */
export const checkingGitMessage = 'Checking Git status…';
export const unverifiedRisksMessage =
  'Could not verify local risks, including ignored files and unpushed or unreferenced commits. Check the directory before removing it.';
export const retryStatusLabel = 'Retry';
export const lockedCheckoutMessage =
  'This checkout is locked. Unlock it in Git before removing it.';
export const discardUncommittedLabel = 'Discard uncommitted files';

/** Worktree removal succeeded; the branch outcome and Git diagnostic are separate. */
export const branchCleanupWarning =
  'The worktree was removed and the local branch was deleted, but its tracking configuration could not be cleaned up.';
export const branchDeleteWarning =
  'The worktree was removed, but the local branch was kept because deletion failed.';

/** Formats the unpushed-commits advisory for a worktree removal confirmation. */
export function unpushedWarning(count: number) {
  return count === 1
    ? '1 unpushed commit. Push the branch if you need it remotely.'
    : `${count} unpushed commits. Push the branch if you need them remotely.`;
}

/** Computed Git safety state for confirming a managed worktree removal. */
export interface WorktreeRemovalPlan {
  /** Display label for the checked-out branch (or detached fallback). */
  branch: string;
  /** Human-readable uncommitted change breakdown, when dirty. */
  dirty: string;
  /** Whether removing the checkout requires explicit discard consent. */
  needsDiscard: boolean;
  /** Reviewed commit OID eligible for merged local branch deletion. */
  deleteBranchOid?: string;
  /** Whether the user has consented to delete the reviewed merged branch. */
  deleteBranch: boolean;
  /** Whether Git reported ignored files inside the checkout directory. */
  ignoredPresent: boolean;
  /** Whether the checkout is locked in Git. */
  locked: boolean;
}

/** Derives discard, lock, and merged-branch flags from live status or a dirty conflict. */
export function worktreeRemovalPlan({
  rawBranch,
  status,
  dirtyConflict,
  branchConsent,
}: {
  rawBranch?: string;
  status?: WorktreeGitStatus;
  dirtyConflict?: WorkspaceError;
  branchConsent?: BranchConsent;
}): WorktreeRemovalPlan {
  const branch = checkoutBranchLabel(rawBranch);
  const dirtyStatus = dirtyConflict
    ? {
        modified_count: dirtyConflict.modified_count ?? 0,
        untracked_count: dirtyConflict.untracked_count ?? 0,
        dirty_submodules: dirtyConflict.dirty_submodules ?? false,
      }
    : status;
  const dirty = uncommittedChanges(dirtyStatus);
  const needsDiscard = hasDirtyChanges(dirtyStatus) || !!dirtyConflict;
  const deleteBranchOid =
    status?.can_delete_branch && status.head_oid && rawBranch ? status.head_oid : undefined;
  const deleteBranch =
    !!deleteBranchOid && branchConsent?.branch === branch && branchConsent.oid === deleteBranchOid;
  return {
    branch,
    dirty,
    needsDiscard,
    deleteBranchOid,
    deleteBranch,
    ignoredPresent: !!(dirtyConflict?.ignored_present ?? status?.ignored_present),
    locked: !!status?.locked,
  };
}

/** Renders Git safety warnings and explicit consent controls for managed worktree removal. */
export function WorktreeRemovalChecks({
  inspecting,
  checkingStatus,
  status,
  plan,
  busy,
  discard,
  onDiscardChange,
  onBranchConsentChange,
  onRetryStatus,
  lockedHint,
}: {
  /** Whether Git status inspection applies (false when already missing on disk). */
  inspecting: boolean;
  /** Whether Git status is currently loading. */
  checkingStatus: boolean;
  /** Observed Git status when loaded cleanly. */
  status?: WorktreeGitStatus;
  /** Computed safety flags from worktreeRemovalPlan. */
  plan: WorktreeRemovalPlan;
  /** Disables interactive controls while a mutation is in flight. */
  busy: boolean;
  /** Current discard-uncommitted consent state. */
  discard: boolean;
  /** Updates discard-uncommitted consent. */
  onDiscardChange: (checked: boolean) => void;
  /** Updates merged-branch deletion consent. */
  onBranchConsentChange: (consent: BranchConsent | undefined) => void;
  /** Retries failed Git status inspection. */
  onRetryStatus: () => void;
  /** Optional guidance rendered beneath the locked-checkout notice. */
  lockedHint?: string;
}) {
  const waitingForStatus = inspecting && checkingStatus;
  return (
    <>
      {waitingForStatus && <p role="status">{checkingGitMessage}</p>}
      {inspecting && !checkingStatus && !status && (
        <div className={removalStyles.removalWarning}>
          <p>{unverifiedRisksMessage}</p>
          <Button size="small" onClick={onRetryStatus} disabled={busy}>
            {retryStatusLabel}
          </Button>
        </div>
      )}
      {plan.locked && (
        <div className={removalStyles.removalWarning} role="status">
          <p>{lockedCheckoutMessage}</p>
          {lockedHint && <small className={removalStyles.deleteHint}>{lockedHint}</small>}
        </div>
      )}
      {(plan.needsDiscard || status?.detached_unreferenced_commits || !!status?.unpushed_count) && (
        <div className={removalStyles.removalWarning}>
          {plan.needsDiscard && (
            <p>Uncommitted changes will be lost{plan.dirty ? `: ${plan.dirty}` : ''}.</p>
          )}
          {!!status?.unpushed_count && <p>{unpushedWarning(status.unpushed_count)}</p>}
          {status?.detached_unreferenced_commits && (
            <p>Unreferenced commits may be lost. Save them on a branch first if needed.</p>
          )}
        </div>
      )}
      {plan.ignoredPresent && (
        <small className={removalStyles.deleteHint}>
          Ignored files will also be removed with the directory.
        </small>
      )}
      {plan.needsDiscard && (
        <label className={removalStyles.checkRow}>
          <input
            type="checkbox"
            checked={discard}
            disabled={busy}
            onChange={(event) => onDiscardChange(event.target.checked)}
          />{' '}
          <span>{discardUncommittedLabel}</span>
        </label>
      )}
      {plan.deleteBranchOid && (
        <label className={removalStyles.checkRow}>
          <input
            type="checkbox"
            checked={plan.deleteBranch}
            disabled={busy}
            onChange={(event) =>
              onBranchConsentChange(
                event.target.checked
                  ? { branch: plan.branch, oid: plan.deleteBranchOid as string }
                  : undefined,
              )
            }
          />{' '}
          <span>
            Delete local branch <code className={removalStyles.branchCode}>{plan.branch}</code>
          </span>
        </label>
      )}
    </>
  );
}
