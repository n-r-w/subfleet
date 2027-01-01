import { CheckOutlined, DownOutlined } from '@ant-design/icons';
import { Popover } from 'antd';
import { useEffect, useId, useRef, useState } from 'react';
import type { TaskCheckouts } from '../../api/types';
import type { TaskSelection } from '../../state/useReview';
import { abbreviateHomePath, detachedCheckoutLabel, formatCount } from '../../utils/format';
import { DisclosureSummary } from '../ui/Disclosure';
import { EntityIcon } from '../ui/EntityIcon';
import { availablePopupHeight, pickerAlign } from '../ui/popupAlign';
import { usePopconfirmEscape } from '../ui/usePopconfirmEscape';

/** Minimum active subagent checkout count that enables inline popover filtering. */
const FILTER_THRESHOLD = 5;
/** Stable UI labels and accessible text for the checkout switcher and removed disclosure. */
const SWITCH_CHECKOUT_LABEL = 'Switch checkout';
const CHAT_CHECKOUT_LABEL = 'Chat checkout';
const SUBAGENT_CHECKOUTS_LABEL = 'Subagent checkouts';
const REMOVED_CHECKOUTS_LABEL = 'Removed subagent checkouts';
const FILTER_CHECKOUTS_LABEL = 'Filter checkouts';
const FILTER_CHECKOUTS_PLACEHOLDER = 'Filter by branch or path…';
const NO_MATCHING_CHECKOUTS_LABEL = 'No matching checkouts.';
const UNKNOWN_DIRECTORY_LABEL = 'Unknown directory';
const SESSION_SINGULAR = 'session';
const SESSION_PLURAL = 'sessions';
const OTHER_LABEL = 'Other worktrees';
/** Checks whether a case-insensitive substring query matches any provided field. */
function matchesQuery(query: string, ...fields: (string | undefined)[]) {
  return !query || fields.some((field) => field?.toLowerCase().includes(query));
}

/** Derives shared display fields for one subagent workspace row and its filter matcher. */
function workspaceDisplay(space: ReviewWorkspace, homePath?: string) {
  const path = space.root ?? space.physical_cwd;
  const abbreviatedPath = path ? abbreviateHomePath(path, homePath) : UNKNOWN_DIRECTORY_LABEL;
  const primaryBranch = space.branch ?? (space.problem ? undefined : detachedCheckoutLabel);
  return { path, abbreviatedPath, primaryBranch };
}
/** Single checkout identity shared by roster consumers. */
export type ReviewWorkspace = TaskCheckouts['workspaces'][number];
/** Props for the Changes header subagent checkout switcher trigger and popover. */
export interface CheckoutSwitcherProps {
  /** Deduplicated active subagent checkouts available to switch into. */
  activeWorkspaces: readonly ReviewWorkspace[];
  /** Historical subagent checkouts removed from disk. */
  removedWorkspaces: readonly ReviewWorkspace[];
  /** Currently selected subagent session ID, or undefined when viewing the chat checkout. */
  session?: string;
  /** Alternate selected by path. */ worktreePath?: string;
  /** Current transcript member for grouped choices. */ detailSession?: string;
  /** Chat checkout. */ root?: ReviewWorkspace;
  /** Reload the roster on open. */ refresh: () => void;
  /** Whether the chat itself runs in a linked worktree rather than the main checkout. */
  linkedRoot?: boolean;
  /** Operator home directory used to abbreviate displayed paths. */
  homePath?: string;
  /** Commit a checkout switch. */ select: (next: TaskSelection) => void;
}
/** Props for the collapsed disclosure listing removed subagent checkouts. */
export interface RemovedCheckoutsDisclosureProps {
  /** Removed subagent checkouts to list inside the disclosure. */
  workspaces: readonly ReviewWorkspace[];
  /** Operator home directory used to abbreviate displayed paths. */
  homePath?: string;
}

/** Collapsed muted disclosure listing subagent worktrees that were removed from disk. */
export function RemovedCheckoutsDisclosure({
  workspaces,
  homePath,
}: RemovedCheckoutsDisclosureProps) {
  if (workspaces.length === 0) return null;
  return (
    <details className="sf-removed-worktrees">
      <DisclosureSummary>
        {REMOVED_CHECKOUTS_LABEL}
        {workspaces.length > 1 && <span className="sf-count">{workspaces.length}</span>}
      </DisclosureSummary>
      {workspaces.map((space, index) => {
        const path = space.root ?? space.physical_cwd;
        const abbreviatedPath = path ? abbreviateHomePath(path, homePath) : UNKNOWN_DIRECTORY_LABEL;
        const count = space.session_ids?.length ?? 0;
        return (
          <div key={space.session_ids?.[0] ?? path ?? index} className="sf-removed-worktrees-row">
            <EntityIcon kind="worktree" size={12} className="sf-removed-worktrees-icon" />
            <code className="sf-removed-worktrees-path" title={path}>
              {abbreviatedPath}
            </code>
            {count > 1 && (
              <span
                className="sf-checkout-switcher-sessions"
                title={formatCount(count, SESSION_SINGULAR, SESSION_PLURAL)}
              >
                ×{count}
              </span>
            )}
          </div>
        );
      })}
    </details>
  );
}
/** Grouped live choices with a fixed filter above the scrolling list. */
export function CheckoutSwitcher({
  root,
  activeWorkspaces,
  removedWorkspaces,
  session,
  worktreePath,
  detailSession,
  homePath,
  linkedRoot,
  select,
  refresh,
}: CheckoutSwitcherProps) {
  const [open, setOpen] = useState(false);
  const [maxHeight, setMaxHeight] = useState<number>();
  const triggerRef = useRef<HTMLButtonElement>(null);
  const dialogId = useId();

  // Measure available height on open and keep it synced while the viewport resizes.
  useEffect(() => {
    if (!open) return;
    const measure = () => setMaxHeight(availablePopupHeight(triggerRef.current));
    measure();
    window.addEventListener('resize', measure);
    return () => window.removeEventListener('resize', measure);
  }, [open]);

  function closePopover(restoreFocus: boolean) {
    setOpen(false);
    if (restoreFocus) triggerRef.current?.focus();
  }

  usePopconfirmEscape(open, () => closePopover(true));
  const [filter, setFilter] = useState('');
  const alternate = !!(session || worktreePath);
  const activeCount = activeWorkspaces.length;
  const searchable = activeCount >= FILTER_THRESHOLD;
  const query = searchable ? filter.trim().toLowerCase() : '';
  function matches(row: ReviewWorkspace) {
    return matchesQuery(
      query,
      row.branch,
      row.root,
      row.physical_cwd,
      row.worktree_path,
      workspaceDisplay(row, homePath).abbreviatedPath,
    );
  }
  function row(space: ReviewWorkspace) {
    const { path, primaryBranch, abbreviatedPath } = workspaceDisplay(space, homePath);
    const ids = space.session_ids ?? [];
    const chat = space === root;
    const selected = chat
      ? !alternate
      : !!(
          (session && ids.includes(session)) ||
          (worktreePath && space.worktree_path === worktreePath)
        );
    function choose() {
      closePopover(selected);
      if (selected) return;
      if (chat) select({ kind: 'root' });
      else if (space.worktree_path) select({ kind: 'path', worktreePath: space.worktree_path });
      else if (ids[0])
        select({
          kind: 'session',
          sessionId: detailSession && ids.includes(detailSession) ? detailSession : ids[0],
        });
    }
    return (
      <button
        type="button"
        className="sf-checkout-switcher-item"
        key={path}
        aria-current={selected}
        onClick={choose}
      >
        <span className="sf-checkout-switcher-check">{selected && <CheckOutlined />}</span>
        <span className="sf-checkout-switcher-body">
          <span className="sf-checkout-switcher-top">
            <EntityIcon
              kind={(space.is_main ?? (chat && !linkedRoot)) ? 'project' : 'worktree'}
              size={14}
            />
            <span className="sf-checkout-switcher-name" title={primaryBranch}>
              {primaryBranch ?? abbreviatedPath}
            </span>
            {ids.length > 1 && <span className="sf-checkout-switcher-sessions">×{ids.length}</span>}
          </span>
          {primaryBranch && (
            <span className="sf-checkout-switcher-sub" title={path}>
              {abbreviatedPath}
            </span>
          )}
          {space.problem && <span className="sf-checkout-switcher-err">{space.problem.error}</span>}
        </span>
      </button>
    );
  }
  const live = activeWorkspaces.filter(matches),
    removed = removedWorkspaces.filter(matches);
  const groups: [string, readonly ReviewWorkspace[]][] = [
    [CHAT_CHECKOUT_LABEL, root && matches(root) ? [root] : []],
    [SUBAGENT_CHECKOUTS_LABEL, live.filter((x) => x.session_ids?.length)],
    [OTHER_LABEL, live.filter((x) => x.worktree_path)],
  ];
  const triggerAriaLabel = `${SWITCH_CHECKOUT_LABEL} (${activeCount})`;
  return (
    <Popover
      trigger="click"
      placement="bottomRight"
      align={pickerAlign}
      arrow={false}
      open={open}
      onOpenChange={(next) => {
        if (next) {
          setFilter('');
          refresh();
        }
        setOpen(next);
      }}
      destroyOnHidden
      classNames={{
        container: 'sf-checkout-switcher-popover-container',
      }}
      content={
        <div
          className="sf-checkout-switcher-popover"
          style={{ maxHeight }}
          role="dialog"
          aria-label={SWITCH_CHECKOUT_LABEL}
          id={dialogId}
        >
          {searchable && (
            <input
              type="search"
              className="sf-checkout-switcher-search"
              placeholder={FILTER_CHECKOUTS_PLACEHOLDER}
              aria-label={FILTER_CHECKOUTS_LABEL}
              value={filter}
              onChange={(event) => setFilter(event.target.value)}
            />
          )}
          <div className="sf-checkout-switcher-scroll">
            {groups.map(
              ([label, rows]) =>
                rows.length > 0 && (
                  <div key={label}>
                    <div className="sf-checkout-switcher-section">{label}</div>
                    {rows.map(row)}
                  </div>
                ),
            )}
            {removed.length > 0 && (
              <div className="sf-checkout-switcher-removed">
                <RemovedCheckoutsDisclosure workspaces={removed} homePath={homePath} />
              </div>
            )}
            {!removed.length && groups.every(([, rows]) => !rows.length) && (
              <div className="sf-checkout-switcher-empty">{NO_MATCHING_CHECKOUTS_LABEL}</div>
            )}
          </div>
        </div>
      }
    >
      <button
        ref={triggerRef}
        type="button"
        className="sf-checkout-switcher-trigger"
        data-active-worktree={alternate ? 'true' : undefined}
        aria-haspopup="dialog"
        aria-expanded={open}
        aria-controls={open ? dialogId : undefined}
        aria-label={triggerAriaLabel}
        title={triggerAriaLabel}
      >
        <EntityIcon kind="worktree" size={14} />
        <span>{activeCount}</span>
        <DownOutlined className="sf-checkout-switcher-caret" aria-hidden />
      </button>
    </Popover>
  );
}
