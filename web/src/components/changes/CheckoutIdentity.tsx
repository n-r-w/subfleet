import { ArrowLeftOutlined } from '@ant-design/icons';
import { Button } from 'antd';
import { type ReactNode, useState } from 'react';
import { ApiError } from '../../api/client';
import { workspaceTargetKey } from '../../api/types';
import { rootCheckoutLabel } from '../../state/useReview';
import { abbreviateHomePath, detachedCheckoutLabel } from '../../utils/format';
import { WorktreeLabel } from '../ui/EntityIcon';
import { ChangesRefresh } from './ChangesRefresh';
import {
  CheckoutSwitcher,
  RemovedCheckoutsDisclosure,
  type ReviewWorkspace,
} from './CheckoutSwitcher';
import { restrictedPathsNotice } from './changeFiles';
import { GitErrorNotice } from './GitErrorNotice';
import type { useReviewStatus } from './reviewPair';
import { type CheckoutProps, isNotRepository, notRepositoryLabel, Problem } from './useCheckout';
import './checkout-switcher.css';

// Review navigation labels for the root and delegated checkouts.
const changesLabel = 'Changes';
const returnCheckoutPrefix = 'Back to';
const unbornSuffix = ' · No commits yet';
const sharedWorktreeNotice = 'Shared worktree · Includes changes by others.';
const initialGitErrorTitle = 'Git status error';

/** Keeps the checkout identity, header switcher, and removed-worktree recovery visible. */
export function CheckoutIdentity({
  homePath,
  checkout,
  target,
  linkedRoot,
  header,
  actions,
  controls,
  onRefresh,
  hosted,
  children,
  select,
}: {
  /** Home directory used to abbreviate checkout labels. */
  homePath?: string;
  /** Git-specific branch and header actions, when available. */
  header?: ReactNode;
  /** Refreshes checkout and dependent status queries together when provided. */
  onRefresh?: () => void;
  /** Status lookup covered by the same header refresh. */
  hosted?: ReturnType<typeof useReviewStatus>;
  /** Git controls kept with the checkout identity above the file list. */
  actions?: ReactNode;
  /** Review scope and search stay above the scrolling file list. */
  controls?: ReactNode;
  /** Files for the selected checkout. */
  children?: ReactNode;
  /** Selects a delegated checkout or returns to the chat checkout. */
  select: (session?: string) => void;
} & Pick<CheckoutProps, 'checkout' | 'linkedRoot' | 'target'>) {
  const session = target.kind === 'task' ? target.sessionId : undefined;
  const targetKey = workspaceTargetKey(target);
  const { error } = checkout;
  const data = error && !checkout.recoverable ? undefined : checkout.data;
  const detail = error instanceof ApiError ? error.review : undefined;
  const spaces = data?.workspaces ?? detail?.workspaces ?? [];
  const selected = spaces.find((s) => s.session_id === session);
  const rootSpace = spaces.find((s) => !s.session_id);
  const rootBranch = data?.root_branch ?? detail?.root_branch;
  const rootPath = data?.root_path ?? detail?.root_path;
  const activeBranch = session
    ? data
      ? data.branch
      : selected?.branch
    : (rootBranch ?? data?.branch);
  const activePath = session
    ? (data?.root ?? selected?.root ?? selected?.physical_cwd)
    : (rootPath ?? data?.root);
  const chatBranch = rootBranch ?? (!session ? data?.branch : undefined) ?? rootSpace?.branch;
  const chatPath =
    rootPath ?? (!session ? data?.root : undefined) ?? rootSpace?.root ?? rootSpace?.physical_cwd;
  const chatLabel =
    chatBranch ||
    (!session && data ? detachedCheckoutLabel : rootCheckoutLabel(chatBranch, chatPath));

  const activeWorkspaces: ReviewWorkspace[] = [];
  const removedWorkspaces: ReviewWorkspace[] = [];
  for (const space of spaces) {
    if (!space.session_id) continue;
    if (space.problem?.code === 'missing_directory') removedWorkspaces.push(space);
    else activeWorkspaces.push(space);
  }
  const showSwitcher = activeWorkspaces.length > 0;

  const initial = data?.initial_git_error ?? detail?.initial_git_error;
  const [dismissedInitial, setDismissedInitial] = useState<string>();
  if (!initial && dismissedInitial) setDismissedInitial(undefined);
  const heading = `${activeBranch || (data ? detachedCheckoutLabel : changesLabel)}${data?.unborn ? unbornSuffix : ''}`;
  const rootLabel = rootCheckoutLabel(rootBranch, rootPath);
  const backLabel = `${returnCheckoutPrefix} ${rootLabel}`;
  return (
    <div className="sf-changes">
      <div className="sf-scroll sf-changes-header">
        {session && (
          <div className="sf-row">
            <Button
              type="text"
              size="small"
              className="sf-inline-action sf-changes-back"
              icon={<ArrowLeftOutlined aria-hidden />}
              aria-label={backLabel}
              title={backLabel}
              onClick={() => select(undefined)}
            >
              {linkedRoot && (rootBranch || rootPath) ? (
                <span className="sf-link-label">
                  <span className="sf-link-text">{returnCheckoutPrefix}</span>{' '}
                  <WorktreeLabel>
                    <span className="sf-link-text">{rootLabel}</span>
                  </WorktreeLabel>
                </span>
              ) : (
                backLabel
              )}
            </Button>
          </div>
        )}
        <div className="sf-row sf-changes-head-row">
          {header ?? (
            <strong className="sf-changes-branch sf-project-ellipsis" title={heading}>
              {(session || linkedRoot) && (activeBranch || data) ? (
                <WorktreeLabel>{heading}</WorktreeLabel>
              ) : (
                heading
              )}
            </strong>
          )}
          {showSwitcher && (
            <CheckoutSwitcher
              key={targetKey}
              activeWorkspaces={activeWorkspaces}
              removedWorkspaces={removedWorkspaces}
              session={session}
              chatLabel={chatLabel}
              chatPath={chatPath}
              linkedRoot={linkedRoot}
              homePath={homePath}
              select={select}
            />
          )}
          <ChangesRefresh checkout={checkout} hosted={hosted} onRefresh={onRefresh} />
        </div>
        {activePath && <code title={activePath}>{abbreviateHomePath(activePath, homePath)}</code>}
        {isNotRepository(error) && <div className="sf-changes-empty">{notRepositoryLabel}</div>}
        {checkout.removed && error && <Problem error={error} />}
        {initial && dismissedInitial !== initial && (
          <GitErrorNotice
            title={initialGitErrorTitle}
            message={initial}
            onDismiss={() => setDismissedInitial(initial)}
          />
        )}
        {data && (
          <>
            {selected?.shared && <div>{sharedWorktreeNotice}</div>}
            {data.restricted && <div>{restrictedPathsNotice}</div>}
          </>
        )}
        {actions}
      </div>
      {controls}
      <div className="sf-scroll">
        {children}
        {!showSwitcher && removedWorkspaces.length > 0 && (
          <RemovedCheckoutsDisclosure workspaces={removedWorkspaces} homePath={homePath} />
        )}
      </div>
    </div>
  );
}
