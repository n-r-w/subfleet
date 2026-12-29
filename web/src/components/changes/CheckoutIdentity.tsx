import { ArrowLeftOutlined, ReloadOutlined } from '@ant-design/icons';
import { Button } from 'antd';
import type { ReactNode } from 'react';
import { ApiError } from '../../api/client';
import { rootCheckoutLabel } from '../../state/useReview';
import { abbreviateHomePath, detachedCheckoutLabel } from '../../utils/format';
import { DisclosureSummary } from '../ui/Disclosure';
import { WorktreeLabel } from '../ui/EntityIcon';
import { IconButton } from '../ui/ViewHeader';
import { restrictedPathsNotice } from './changeFiles';
import { type CheckoutProps, isNotRepository, notRepositoryLabel, Problem } from './useCheckout';

// Review navigation labels for the root and delegated checkouts.
const changesLabel = 'Changes';
const unknownDirectory = 'Unknown directory';
const subagentCheckoutsLabel = 'Subagent checkouts';
const removedCheckoutsLabel = 'Removed subagent checkouts';
const sessionCountLabel = (count: number) => `${count} sessions`;
const returnCheckoutPrefix = 'Back to';

/** Keeps the checkout identity and removed-worktree recovery visible. */
export function CheckoutIdentity({
  homePath,
  checkout,
  target,
  linkedRoot,
  header,
  actions,
  onRefresh,
  children,
  select,
}: {
  /** Home directory used to abbreviate checkout labels. */
  homePath?: string;
  /** Git-specific branch and header actions, when available. */
  header?: ReactNode;
  /** Refreshes checkout and dependent status queries together when provided. */
  onRefresh?: () => void;
  /** Git controls kept with the checkout identity above the file list. */
  actions?: ReactNode;
  /** Scope controls and files for the selected checkout. */
  children?: ReactNode;
  /** Selects a delegated checkout or returns to the chat checkout. */
  select: (session?: string) => void;
} & Pick<CheckoutProps, 'checkout' | 'linkedRoot' | 'target'>) {
  const session = target.kind === 'task' ? target.sessionId : undefined;
  const { error, isFetching } = checkout;
  const data = error ? undefined : checkout.data;
  const detail = error instanceof ApiError ? error.review : undefined;
  const spaces = data?.workspaces ?? detail?.workspaces ?? [];
  const selected = spaces.find((s) => s.session_id === session);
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
  const other = [];
  const removed = [];
  for (const space of spaces) {
    const id = space.session_id;
    if (!id || id === session) continue;
    const path = space.root ?? space.physical_cwd;
    const identity = (
      <span className="sf-checkout-label">
        {space.branch && (
          <strong title={space.branch}>
            <WorktreeLabel>
              <span className="sf-link-text">{space.branch}</span>
            </WorktreeLabel>
          </strong>
        )}
        <code className="sf-link-text" title={path}>
          {path ? abbreviateHomePath(path, homePath) : unknownDirectory}
        </code>
        {(space.session_count ?? 0) > 1 && (
          <small title={sessionCountLabel(space.session_count ?? 0)}>×{space.session_count}</small>
        )}
      </span>
    );
    if (space.problem?.code === 'missing_directory') {
      removed.push(<div key={id}>{identity}</div>);
    } else {
      other.push(
        <button
          type="button"
          key={id}
          title={space.physical_cwd}
          className="sf-changes-checkout"
          onClick={() => select(id)}
        >
          {identity}
          {space.problem &&
            (space.problem.code === 'not_repository' ? (
              <small>{notRepositoryLabel}</small>
            ) : (
              <small data-state="failed">{space.problem.error}</small>
            ))}
        </button>,
      );
    }
  }
  const initial = data?.initial_git_error ?? detail?.initial_git_error;
  const heading = `${activeBranch || (data ? detachedCheckoutLabel : changesLabel)}${data?.unborn ? ' · No commits yet' : ''}`;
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
        <div className="sf-row">
          {header ?? (
            <strong className="sf-changes-branch sf-project-ellipsis" title={heading}>
              {(session || linkedRoot) && (activeBranch || data) ? (
                <WorktreeLabel>{heading}</WorktreeLabel>
              ) : (
                heading
              )}
            </strong>
          )}
          <IconButton
            label="Refresh changes"
            icon={<ReloadOutlined />}
            loading={isFetching}
            onClick={() => (onRefresh ? onRefresh() : void checkout.refetch())}
          />
        </div>
        {activePath && <code title={activePath}>{abbreviateHomePath(activePath, homePath)}</code>}
        {error &&
          (isNotRepository(error) ? (
            <div className="sf-changes-empty">{notRepositoryLabel}</div>
          ) : (
            <Problem error={error} />
          ))}
        {initial && <div role="alert">{initial}</div>}
        {data && (
          <>
            {selected?.shared && <div>Shared worktree · Includes changes by others.</div>}
            {data.restricted && <div>{restrictedPathsNotice}</div>}
          </>
        )}
        {actions}
      </div>
      <div className="sf-scroll">
        {children}
        {other.length > 0 && (
          <>
            <h4>{subagentCheckoutsLabel}</h4>
            {other}
          </>
        )}
        {removed.length > 0 && (
          <details className="sf-removed-worktrees">
            <DisclosureSummary>
              {removedCheckoutsLabel}
              {removed.length > 1 && <span className="sf-count">{removed.length}</span>}
            </DisclosureSummary>
            {removed}
          </details>
        )}
      </div>
    </div>
  );
}
