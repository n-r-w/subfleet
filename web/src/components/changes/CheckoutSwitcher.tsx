import { CheckOutlined, DownOutlined } from '@ant-design/icons';
import { Popover } from 'antd';
import { useEffect, useId, useRef, useState } from 'react';
import type { Changes } from '../../api/types';
import { abbreviateHomePath, detachedCheckoutLabel, formatCount } from '../../utils/format';
import { DisclosureSummary } from '../ui/Disclosure';
import { EntityIcon } from '../ui/EntityIcon';
import { usePopconfirmEscape } from '../ui/usePopconfirmEscape';
import { notRepositoryLabel } from './useCheckout';

/** Minimum active subagent checkout count that enables inline popover filtering. */
const FILTER_THRESHOLD = 5;

/** Popover height bounds used to fit short viewports without page scrolling. */
const MAX_POPOVER_HEIGHT_PX = 390;
const MIN_POPOVER_HEIGHT_PX = 160;
const VIEWPORT_MARGIN_PX = 16;

/** Stable UI labels and accessible text for the checkout switcher and removed disclosure. */
const SWITCH_CHECKOUT_LABEL = 'Switch checkout';
const CHAT_CHECKOUT_LABEL = 'Chat checkout';
const SUBAGENT_CHECKOUTS_LABEL = 'Subagent checkouts';
const REMOVED_CHECKOUTS_LABEL = 'Removed subagent checkouts';
const FILTER_CHECKOUTS_LABEL = 'Filter checkouts';
const FILTER_CHECKOUTS_PLACEHOLDER = 'Filter by branch or path…';
const NO_MATCHING_CHECKOUTS_LABEL = 'No matching checkouts.';
const UNKNOWN_DIRECTORY_LABEL = 'Unknown directory';
const SUBAGENT_CHECKOUT_SINGULAR = 'subagent checkout';
const SUBAGENT_CHECKOUT_PLURAL = 'subagent checkouts';
const SESSION_SINGULAR = 'session';
const SESSION_PLURAL = 'sessions';

/** Formats the accessible label for the header switcher button. */
function formatTriggerAriaLabel(count: number) {
  return `${SUBAGENT_CHECKOUTS_LABEL} (${count})`;
}

/** Formats the tooltip title for the header switcher button. */
function formatTriggerTitle(count: number, viewingSubagent: boolean) {
  if (!viewingSubagent) return formatTriggerAriaLabel(count);
  return `${SWITCH_CHECKOUT_LABEL} (${formatCount(count, SUBAGENT_CHECKOUT_SINGULAR, SUBAGENT_CHECKOUT_PLURAL)})`;
}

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

/** Computes a bounded popover height that fits inside the current viewport around the trigger. */
function availablePopoverHeight(trigger: HTMLElement | null) {
  if (!trigger || typeof window === 'undefined' || window.innerHeight <= 0) return undefined;
  const rect = trigger.getBoundingClientRect();
  if (rect.height <= 0) return undefined;
  const below = window.innerHeight - rect.bottom - VIEWPORT_MARGIN_PX;
  const above = rect.top - VIEWPORT_MARGIN_PX;
  const room = Math.max(below, above);
  return Math.max(MIN_POPOVER_HEIGHT_PX, Math.min(MAX_POPOVER_HEIGHT_PX, Math.floor(room)));
}

/** Workspace entry projected from daemon review responses. */
export type ReviewWorkspace = Changes['workspaces'][number];

/** Props for the Changes header subagent checkout switcher trigger and popover. */
export interface CheckoutSwitcherProps {
  /** Deduplicated active subagent checkouts available to switch into. */
  activeWorkspaces: readonly ReviewWorkspace[];
  /** Historical subagent checkouts removed from disk. */
  removedWorkspaces: readonly ReviewWorkspace[];
  /** Currently selected subagent session ID, or undefined when viewing the chat checkout. */
  session?: string;
  /** Display label of the chat's own checkout. */
  chatLabel: string;
  /** Full path of the chat's own checkout, when known. */
  chatPath?: string;
  /** Whether the chat itself runs in a linked worktree rather than the main checkout. */
  linkedRoot?: boolean;
  /** Operator home directory used to abbreviate displayed paths. */
  homePath?: string;
  /** Switches Changes to the chosen subagent session ID or back to the chat checkout. */
  select: (session?: string) => void;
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
        const count = space.session_count ?? 0;
        return (
          <div key={space.session_id ?? path ?? index} className="sf-removed-worktrees-row">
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

/** Props for the lazily mounted popover body inside CheckoutSwitcher. */
interface CheckoutSwitcherBodyProps extends Omit<CheckoutSwitcherProps, 'select'> {
  /** Accessible dialog ID referenced by aria-controls on the trigger. */
  dialogId: string;
  /** Whether the popover is currently open, used to manage focus and query reset. */
  open: boolean;
  /** Viewport-aware max-height cap when measured in a real browser. */
  maxHeight?: number;
  /** Handles selecting the chat checkout or a subagent session ID. */
  onSelect: (session?: string) => void;
}

/** Lazily mounted popover dialog body owning checkout filtering and row rendering. */
function CheckoutSwitcherBody({
  activeWorkspaces,
  removedWorkspaces,
  session,
  chatLabel,
  chatPath,
  linkedRoot,
  homePath,
  dialogId,
  open,
  maxHeight,
  onSelect,
}: CheckoutSwitcherBodyProps) {
  const [query, setQuery] = useState('');
  const dialogRef = useRef<HTMLDivElement>(null);
  const searchRef = useRef<HTMLInputElement>(null);
  const showFilter = activeWorkspaces.length >= FILTER_THRESHOLD;

  // Focus the filter box when available, otherwise move keyboard focus into the dialog container.
  useEffect(() => {
    if (!open) {
      setQuery('');
      return;
    }
    const frame = requestAnimationFrame(() => {
      if (showFilter && searchRef.current) {
        searchRef.current.focus({ preventScroll: true });
        return;
      }
      const dialog = dialogRef.current;
      if (dialog && !dialog.contains(document.activeElement)) {
        dialog.focus({ preventScroll: true });
      }
    });
    return () => cancelAnimationFrame(frame);
  }, [open, showFilter]);

  const normalizedQuery = showFilter ? query.trim().toLowerCase() : '';
  const abbreviatedChatPath = chatPath ? abbreviateHomePath(chatPath, homePath) : undefined;
  const rootMatches = matchesQuery(normalizedQuery, chatLabel, chatPath, abbreviatedChatPath);
  const filteredActive = activeWorkspaces.flatMap((space) => {
    const id = space.session_id;
    if (!id) return [];
    const display = workspaceDisplay(space, homePath);
    if (
      !matchesQuery(normalizedQuery, display.primaryBranch, display.path, display.abbreviatedPath)
    )
      return [];
    return [{ id, space, ...display }];
  });
  const noMatches = Boolean(normalizedQuery) && !rootMatches && filteredActive.length === 0;
  const showRemovedInPopover = removedWorkspaces.length > 0 && !normalizedQuery;

  return (
    <div
      ref={dialogRef}
      id={dialogId}
      tabIndex={-1}
      className="sf-checkout-switcher-popover"
      style={maxHeight ? { maxHeight } : undefined}
      role="dialog"
      aria-label={SWITCH_CHECKOUT_LABEL}
    >
      {showFilter && (
        <input
          ref={searchRef}
          type="search"
          className="sf-checkout-switcher-search"
          aria-label={FILTER_CHECKOUTS_LABEL}
          placeholder={FILTER_CHECKOUTS_PLACEHOLDER}
          value={query}
          onChange={(event) => setQuery(event.target.value)}
        />
      )}
      <div className="sf-checkout-switcher-scroll">
        {noMatches ? (
          <div className="sf-checkout-switcher-empty">{NO_MATCHING_CHECKOUTS_LABEL}</div>
        ) : (
          <>
            {rootMatches && (
              <>
                <div className="sf-checkout-switcher-section">{CHAT_CHECKOUT_LABEL}</div>
                <button
                  type="button"
                  className="sf-checkout-switcher-item"
                  aria-current={!session ? 'true' : undefined}
                  onClick={() => onSelect(undefined)}
                >
                  <span className="sf-checkout-switcher-check" aria-hidden="true">
                    {!session && <CheckOutlined />}
                  </span>
                  <span className="sf-checkout-switcher-body">
                    <span className="sf-checkout-switcher-top">
                      <EntityIcon kind={linkedRoot ? 'worktree' : 'project'} />
                      <span className="sf-checkout-switcher-name" title={chatLabel}>
                        {chatLabel}
                      </span>
                    </span>
                    {abbreviatedChatPath && (
                      <span className="sf-checkout-switcher-sub" title={chatPath}>
                        {abbreviatedChatPath}
                      </span>
                    )}
                  </span>
                </button>
              </>
            )}
            {rootMatches && filteredActive.length > 0 && (
              <div className="sf-checkout-switcher-divider" />
            )}
            {filteredActive.length > 0 && (
              <>
                <div className="sf-checkout-switcher-section">{SUBAGENT_CHECKOUTS_LABEL}</div>
                {filteredActive.map(({ id, space, path, abbreviatedPath, primaryBranch }) => {
                  const current = id === session;
                  const sessionCount = space.session_count ?? 0;
                  return (
                    <button
                      key={id}
                      type="button"
                      className="sf-checkout-switcher-item"
                      aria-current={current ? 'true' : undefined}
                      onClick={() => onSelect(id)}
                    >
                      <span className="sf-checkout-switcher-check" aria-hidden="true">
                        {current && <CheckOutlined />}
                      </span>
                      <span className="sf-checkout-switcher-body">
                        <span className="sf-checkout-switcher-top">
                          <EntityIcon kind="worktree" />
                          <span
                            className={
                              primaryBranch
                                ? 'sf-checkout-switcher-name'
                                : 'sf-checkout-switcher-name sf-checkout-switcher-name-path'
                            }
                            title={primaryBranch ?? path}
                          >
                            {primaryBranch ?? abbreviatedPath}
                          </span>
                          {sessionCount > 1 && (
                            <span
                              className="sf-checkout-switcher-sessions"
                              title={formatCount(sessionCount, SESSION_SINGULAR, SESSION_PLURAL)}
                            >
                              ×{sessionCount}
                            </span>
                          )}
                        </span>
                        {primaryBranch && (
                          <span className="sf-checkout-switcher-sub" title={path}>
                            {abbreviatedPath}
                          </span>
                        )}
                        {space.problem &&
                          (space.problem.code === 'not_repository' ? (
                            <span className="sf-checkout-switcher-note">{notRepositoryLabel}</span>
                          ) : (
                            <span className="sf-checkout-switcher-err" data-state="failed">
                              {space.problem.error}
                            </span>
                          ))}
                      </span>
                    </button>
                  );
                })}
              </>
            )}
            {showRemovedInPopover && (
              <>
                <div className="sf-checkout-switcher-divider" />
                <div className="sf-checkout-switcher-removed">
                  <RemovedCheckoutsDisclosure workspaces={removedWorkspaces} homePath={homePath} />
                </div>
              </>
            )}
          </>
        )}
      </div>
    </div>
  );
}

/** Header trigger and in-place popover for switching between chat and subagent checkouts. */
export function CheckoutSwitcher({
  activeWorkspaces,
  removedWorkspaces,
  session,
  chatLabel,
  chatPath,
  linkedRoot,
  homePath,
  select,
}: CheckoutSwitcherProps) {
  const [open, setOpen] = useState(false);
  const [maxHeight, setMaxHeight] = useState<number>();
  const triggerRef = useRef<HTMLButtonElement>(null);
  const dialogId = useId();

  // Measure available height on open and keep it synced while the viewport resizes.
  useEffect(() => {
    if (!open) return;
    const measure = () => setMaxHeight(availablePopoverHeight(triggerRef.current));
    measure();
    window.addEventListener('resize', measure);
    return () => window.removeEventListener('resize', measure);
  }, [open]);

  function closePopover(restoreFocus: boolean) {
    setOpen(false);
    if (restoreFocus) triggerRef.current?.focus();
  }

  usePopconfirmEscape(open, () => closePopover(true));

  function handleSelect(nextSession?: string) {
    const unchanged = nextSession === session;
    closePopover(unchanged);
    if (!unchanged) select(nextSession);
  }

  const activeCount = activeWorkspaces.length;
  const triggerAriaLabel = formatTriggerAriaLabel(activeCount);
  const triggerTitle = formatTriggerTitle(activeCount, Boolean(session));

  return (
    <Popover
      trigger="click"
      placement="bottomRight"
      align={{ overflow: { adjustX: true, shiftX: true, adjustY: true, shiftY: true } }}
      arrow={false}
      open={open}
      onOpenChange={setOpen}
      destroyOnHidden
      classNames={{
        container: 'sf-checkout-switcher-popover-container',
      }}
      content={
        <CheckoutSwitcherBody
          activeWorkspaces={activeWorkspaces}
          removedWorkspaces={removedWorkspaces}
          session={session}
          chatLabel={chatLabel}
          chatPath={chatPath}
          linkedRoot={linkedRoot}
          homePath={homePath}
          dialogId={dialogId}
          open={open}
          maxHeight={maxHeight}
          onSelect={handleSelect}
        />
      }
    >
      <button
        ref={triggerRef}
        type="button"
        className="sf-checkout-switcher-trigger"
        data-active-worktree={session ? 'true' : undefined}
        aria-haspopup="dialog"
        aria-expanded={open}
        aria-controls={open ? dialogId : undefined}
        aria-label={triggerAriaLabel}
        title={triggerTitle}
      >
        <EntityIcon kind="worktree" size={14} />
        <span>{activeCount}</span>
        <DownOutlined className="sf-checkout-switcher-caret" aria-hidden />
      </button>
    </Popover>
  );
}
