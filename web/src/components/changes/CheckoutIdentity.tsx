import { type ReactNode, useState } from 'react';
import { ApiError } from '../../api/client';
import { abbreviateHomePath, detachedCheckoutLabel } from '../../utils/format';
import { ChangesRefresh } from './ChangesRefresh';
import { RemovedCheckoutsDisclosure, type ReviewWorkspace } from './CheckoutSwitcher';
import { restrictedPathsNotice } from './changeFiles';
import { isNotRepository, notRepositoryLabel, Problem } from './checkoutView';
import { GitErrorNotice } from './GitErrorNotice';
import type { useReviewStatus } from './reviewPair';
import type { CheckoutProps } from './useCheckout';
import './checkout-switcher.css';

// Review navigation labels for the root and delegated checkouts.
const changesLabel = 'Changes';

const unbornSuffix = ' · No commits yet';

const initialGitErrorTitle = 'Git status error';

/** Keeps Git controls and removed-only recovery available independently of roster loading. */
export function CheckoutIdentity({
  homePath,
  checkout,
  header,
  actions,
  controls,
  onRefresh,
  hosted,
  children,
  hasCheckoutBar,
  removedWorkspaces = [],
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
  /** Shared identity is already visible. */ hasCheckoutBar?: boolean;
  /** Historical checkouts without a live switcher. */ removedWorkspaces?: readonly ReviewWorkspace[];
} & Pick<CheckoutProps, 'checkout' | 'target' | 'linkedRoot'>) {
  const { error } = checkout;
  const data = error && !checkout.recoverable ? undefined : checkout.data;
  const detail = error instanceof ApiError ? error.review : undefined;
  const activePath = data?.root;
  const initial = data?.initial_git_error ?? detail?.initial_git_error;
  const [dismissedInitial, setDismissedInitial] = useState<string>();
  if (!initial && dismissedInitial) setDismissedInitial(undefined);
  const heading = data
    ? (data.branch || detachedCheckoutLabel) + (data.unborn ? unbornSuffix : '')
    : changesLabel;
  return (
    <div className="sf-changes">
      <div className="sf-scroll sf-changes-header">
        <div className="sf-row sf-changes-head-row">
          {header ??
            (!hasCheckoutBar && (
              <strong className="sf-changes-branch sf-project-ellipsis" title={heading}>
                {heading}
              </strong>
            ))}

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
        {data?.restricted && <div>{restrictedPathsNotice}</div>}
        {actions}
      </div>
      {controls}
      <div className="sf-scroll">
        {children}
        {removedWorkspaces.length > 0 && (
          <RemovedCheckoutsDisclosure workspaces={removedWorkspaces} homePath={homePath} />
        )}
      </div>
    </div>
  );
}
