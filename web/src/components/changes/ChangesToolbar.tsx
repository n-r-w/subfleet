import { BranchesOutlined, DownOutlined, ExportOutlined, SearchOutlined } from '@ant-design/icons';
import { Button, Dropdown, Input, type MenuProps, Popconfirm, Popover, Space } from 'antd';
import { type ReactNode, useState } from 'react';
import type { GitSchemas } from '../../api/git';
import { detachedCheckoutLabel } from '../../utils/format';
import { EntityIcon } from '../ui/EntityIcon';
import { pickerAlign } from '../ui/popupAlign';
import { IconButton } from '../ui/ViewHeader';
import { formatRefLabel } from './changeFiles';
import type { GitAction } from './gitDecision';
import { reviewLabel } from './reviewPair';

/** Stable labels of explicit Git commands. */
export const gitActionLabels: Record<GitAction, string> = {
  refresh: 'Refresh',
  commit: 'Commit',
  commitPush: 'Commit & Push',
  push: 'Push',
  publish: 'Publish Branch',
  pull: 'Pull',
  fetch: 'Fetch',
  force: 'Force Push with Lease',
  stageAll: 'Stage All',
  branch: 'Create branch',
  review: 'Review',
  current: 'Up to date',
};

/** Keep Git popovers inside the panel's sizing context but outside its scrollports. */
function gitPopupContainer(trigger: HTMLElement) {
  return trigger.closest<HTMLElement>('.sf-changes') ?? document.body;
}

/** Branch picker never switches or creates implicitly. */
export function BranchPicker({
  state,
  open,
  onOpen,
  checkout,
  disabled,
  worktree,
}: {
  /** Verified branch list. */ state: GitSchemas['WebGitCheckoutState'];
  /** Whether the selector is open. */ open: boolean;
  /** Toggles the selector. */ onOpen: (open: boolean) => void;
  /** Switches to the selected or newly named branch. */ checkout: (
    branch: string,
    create: boolean,
  ) => void;
  /** Whether branch switching is currently allowed. */ disabled: boolean;
  /** Whether the active checkout is a linked or subagent worktree. */ worktree?: boolean;
}) {
  const [name, setName] = useState('');
  const [filter, setFilter] = useState('');
  const branchLabel = state.branch ?? detachedCheckoutLabel;
  return (
    <Popover
      trigger="click"
      open={open}
      onOpenChange={onOpen}
      placement="bottomLeft"
      arrow={false}
      align={pickerAlign}
      getPopupContainer={gitPopupContainer}
      classNames={{ root: 'sf-git-popover' }}
      content={
        <div className="sf-git-popup">
          <Input
            aria-label="New branch name"
            placeholder="New branch name"
            value={name}
            onChange={(event) => setName(event.target.value)}
            onPressEnter={() => {
              if (!disabled && name.trim()) checkout(name.trim(), true);
            }}
          />
          <Button
            className="sf-git-branch-create"
            size="small"
            disabled={disabled || !name.trim()}
            onClick={() => checkout(name.trim(), true)}
          >
            Create and switch
          </Button>
          <hr />
          <Input
            aria-label="Filter branches"
            placeholder="Filter branches"
            value={filter}
            onChange={(event) => setFilter(event.target.value)}
          />
          <div className="sf-git-popup-list">
            {state.local_branches
              .filter((branch) => branch.toLowerCase().includes(filter.toLowerCase()))
              .map((branch) => (
                <Button
                  key={branch}
                  title={branch}
                  type="text"
                  size="small"
                  aria-current={branch === state.branch}
                  disabled={disabled || branch === state.branch}
                  onClick={() => checkout(branch, false)}
                >
                  {branch}
                </Button>
              ))}
          </div>
        </div>
      }
    >
      <Button
        size="small"
        className="sf-branch-picker-btn"
        aria-label="Branches"
        aria-expanded={open}
        icon={worktree ? <EntityIcon kind="worktree" size={14} /> : <BranchesOutlined />}
        disabled={disabled}
        title={branchLabel}
      >
        <span className="sf-branch-picker-label">{branchLabel}</span>
        <DownOutlined className="sf-branch-picker-caret" aria-hidden />
      </Button>
    </Popover>
  );
}

/** Scope of the independent file list, not the selected checkout. */
export interface TreeScope {
  /** Hide committed branch changes when no commit is selected. */ uncommitted?: boolean;
  /** Manual comparison base. */ base?: string;
  /** Branch that owns the manually selected base. */ baseBranch?: string;
  /** Selected historical commit. */ commit?: string;
  /** Path filter shared by the tree and diff paging. */ search?: string;
}

/** Keeps alternative commands beside the recommendation, including hosted review. */
function GitActionMenu({
  actions,
  onAction,
  primary,
}: {
  /** Nonprimary Git alternatives. */ actions: GitAction[];
  /** Dispatches the explicit choice. */ onAction: (action: GitAction) => void;
  /** Match the filled primary split button when the main command is enabled. */
  primary: boolean;
}) {
  const items: NonNullable<MenuProps['items']> = actions.flatMap((action) => {
    const item = {
      key: action,
      label: gitActionLabels[action],
      danger: action === 'force',
      title: action === 'pull' ? 'Pull (fast-forward only)' : undefined,
    };
    return action === 'force' ? [{ type: 'divider' as const }, item] : [item];
  });
  return (
    <Dropdown
      menu={{ items, onClick: ({ key }) => onAction(key as GitAction) }}
      trigger={['click']}
    >
      <Button
        size="small"
        type={primary ? 'primary' : 'default'}
        className="sf-git-split-trigger"
        icon={<DownOutlined />}
        aria-label="Other Git actions"
        title="Other Git actions"
        aria-haspopup="menu"
      />
    </Dropdown>
  );
}

/** Frozen facts presented before confirming a Git action. */
export interface ConfirmationDisplay {
  /** Action being confirmed. */ action: GitAction;
  /** Captured branch and remote destination shown together. */ destination: string;
  /** Additional changes the confirmed action will send, if any. */ sending?: string;
}

/** Progress label while determining which Git actions are available. */
const checkingStatus = 'Checking status…';

/** One Git recommendation and the separate hosted review shortcut. */
export function ChangesToolbar({
  primary,
  disabled,
  running,
  checkingReview,
  refreshFailed,
  alternatives,
  status,
  context,
  shortcut,
  onAction,
  confirmation,
  cancel,
  confirm,
  children,
}: {
  /** Live recommendation. */ primary: GitAction;
  /** Current recommendation is not permitted. */ disabled: boolean;
  /** The command whose response is pending. */ running?: string;
  /** Hosted review eligibility check is still in flight on a clean synced branch. */
  checkingReview?: boolean;
  /** The header already provides recovery for the failed read. */ refreshFailed?: boolean;
  /** Applicable alternative Git commands. */ alternatives: GitAction[];
  /** Observed hosted review state. */ status?: GitSchemas['WebGitReviewStatus'];
  /** Base shown beside the dedicated shortcut. */ context?: string;
  /** Show the review shortcut under the primary Git command. */ shortcut: boolean;
  /** Handles primary, shortcut and alternate actions. */ onAction: (action: GitAction) => void;
  /** Confirmation captured when the action was chosen. */ confirmation?: ConfirmationDisplay;
  /** Dismisses confirmation. */ cancel: () => void;
  /** Confirms the frozen destination and operation. */ confirm: () => void;
  /** Notices shown directly below commands. */ children?: ReactNode;
}) {
  const checking = !running && primary === 'current' && disabled && !!checkingReview;
  const existing = primary === 'review' ? status?.existing : undefined;
  const merged = existing?.state === 'merged';
  const label = checking
    ? checkingStatus
    : primary === 'review'
      ? reviewLabel(status)
      : gitActionLabels[primary];
  const reviewLink = status?.existing;
  // Recovery belongs to the header. Keep any independent Git actions accessible.
  const headerOnly = refreshFailed && primary === 'refresh' && !running && !confirmation;

  return (
    <div className="sf-changes-toolbar">
      {headerOnly ? (
        alternatives.length > 0 && (
          <div className="sf-git-inline">
            <GitActionMenu actions={alternatives} onAction={onAction} primary={false} />
          </div>
        )
      ) : (
        <div className="sf-git-inline sf-git-command-row">
          <Space.Compact size="small">
            <Popconfirm
              placement="bottomLeft"
              open={!!confirmation}
              onOpenChange={(open) => {
                if (!open) cancel();
              }}
              title={
                confirmation?.action === 'force' ? 'Force push with lease?' : 'Publish this branch?'
              }
              description={
                confirmation && (
                  <>
                    <div>{confirmation.destination}</div>
                    <div>{confirmation.sending}</div>
                    {confirmation.action === 'force' && (
                      <div>
                        Rewrites remote history only if the remote still matches the reviewed lease.
                      </div>
                    )}
                  </>
                )
              }
              okText={confirmation ? gitActionLabels[confirmation.action] : undefined}
              okButtonProps={{ danger: confirmation?.action === 'force' }}
              onCancel={cancel}
              onConfirm={confirm}
            >
              <Button
                size="small"
                type={merged ? 'default' : 'primary'}
                className={merged ? 'sf-git-command sf-git-merged-link' : 'sf-git-command'}
                icon={merged ? <ExportOutlined aria-hidden /> : undefined}
                iconPlacement={merged ? 'end' : undefined}
                loading={checking}
                disabled={disabled}
                title={
                  primary === 'pull'
                    ? 'Pull (fast-forward only)'
                    : existing?.title
                      ? `${existing.title}${merged ? ' (Merged)' : ''}`
                      : (running ?? label)
                }
                href={existing?.url}
                target={existing ? '_blank' : undefined}
                rel={existing ? 'noopener noreferrer' : undefined}
                onClick={existing ? undefined : () => onAction(primary)}
              >
                {merged ? (
                  <span className="sf-link-text">{running ?? label}</span>
                ) : (
                  (running ?? label)
                )}
              </Button>
            </Popconfirm>
            {/* Compact assigns corner radii from its direct children, even if a child renders null. */}
            {alternatives.length > 0 && (
              <GitActionMenu
                actions={alternatives}
                onAction={onAction}
                primary={!disabled && !merged}
              />
            )}
          </Space.Compact>
        </div>
      )}
      {shortcut && (
        <div className="sf-git-review-shortcut">
          <Button
            className="sf-inline-action"
            type="text"
            size="small"
            href={reviewLink?.url}
            target={reviewLink ? '_blank' : undefined}
            rel={reviewLink ? 'noopener noreferrer' : undefined}
            onClick={reviewLink ? undefined : () => onAction('review')}
          >
            <span className="sf-link-text">{reviewLabel(status)}</span>
          </Button>
          {context && (
            <span className="sf-git-review-target" title={context}>
              → {context}
            </span>
          )}
        </div>
      )}
      {children}
    </div>
  );
}

/** Scope and search affordances change only the file inspection view. */
export function ScopeControls({
  scope,
  base,
  refs,
  commits,
  change,
  search,
  setSearch,
}: {
  /** Active file scope. */ scope: TreeScope;
  /** Resolved base shown even in the default scope. */ base?: string;
  /** Candidate local and tracking comparison refs. */ refs: string[];
  /** Recent history returned by the checkout. */ commits: GitSchemas['WebGitCommitSummary'][];
  /** Applies a scope change. */ change: (scope: TreeScope, remember?: boolean) => void;
  /** Path filter. */ search: string;
  /** Updates only the visible subset of the tree. */ setSearch: (text: string) => void;
}) {
  const [open, setOpen] = useState(false);
  const [compare, setCompare] = useState(false);
  const [searchOpen, setSearchOpen] = useState(!!search);
  const [commitFilter, setCommitFilter] = useState('');
  const [baseFilter, setBaseFilter] = useState('');
  const choose = (next: TreeScope, remember?: boolean) => {
    change(next, remember);
    setOpen(false);
    setCompare(false);
  };
  const label = scope.commit
    ? (commits.find(({ oid }) => oid === scope.commit)?.subject ?? 'Recent commit')
    : scope.uncommitted
      ? 'Uncommitted'
      : 'All changes';
  return (
    <div className="sf-git-scope">
      <div className="sf-git-inline">
        <Popover
          trigger="click"
          placement="bottomLeft"
          arrow={false}
          align={pickerAlign}
          getPopupContainer={gitPopupContainer}
          classNames={{ root: 'sf-git-popover' }}
          open={open}
          onOpenChange={(open) => {
            setOpen(open);
            if (!open) setCompare(false);
          }}
          content={
            <div className="sf-git-popup">
              {compare ? (
                <>
                  <Button type="text" size="small" onClick={() => setCompare(false)}>
                    ← Review changes
                  </Button>
                  <Input
                    aria-label="Filter comparison branches"
                    placeholder="Filter branches"
                    value={baseFilter}
                    onChange={(event) => setBaseFilter(event.target.value)}
                  />
                  <div className="sf-git-popup-list">
                    {refs
                      .filter((ref) => ref.toLowerCase().includes(baseFilter.toLowerCase()))
                      .map((ref) => (
                        <Button
                          key={ref}
                          type="text"
                          size="small"
                          title={ref}
                          aria-current={ref === base}
                          onClick={() => choose({ ...scope, base: ref }, true)}
                        >
                          {formatRefLabel(ref)}
                        </Button>
                      ))}
                  </div>
                </>
              ) : (
                <>
                  {!!refs.length && (
                    <Button type="text" size="small" title={base} onClick={() => setCompare(true)}>
                      Compare to {base ? formatRefLabel(base) : 'branch'} ›
                    </Button>
                  )}
                  <Button
                    type="text"
                    size="small"
                    aria-current={!scope.commit && !scope.uncommitted}
                    onClick={() => choose({ ...scope, uncommitted: undefined, commit: undefined })}
                  >
                    All changes
                  </Button>
                  <Button
                    type="text"
                    size="small"
                    aria-current={!scope.commit && !!scope.uncommitted}
                    onClick={() => choose({ ...scope, uncommitted: true, commit: undefined })}
                  >
                    Uncommitted
                  </Button>
                  <hr />
                  <strong>Recent commits</strong>
                  <Input
                    aria-label="Filter commits"
                    placeholder="Filter commits"
                    value={commitFilter}
                    onChange={(event) => setCommitFilter(event.target.value)}
                  />
                  <div className="sf-git-popup-list">
                    {commits
                      .filter(({ subject }) =>
                        subject.toLowerCase().includes(commitFilter.toLowerCase()),
                      )
                      .map(({ oid, subject }) => (
                        <Button
                          key={oid}
                          type="text"
                          size="small"
                          title={subject}
                          aria-current={scope.commit === oid}
                          onClick={() => choose({ ...scope, commit: oid })}
                        >
                          {subject}
                        </Button>
                      ))}
                  </div>
                </>
              )}
            </div>
          }
        >
          <Button
            size="small"
            className="sf-git-scope-button"
            aria-label="Review scope"
            aria-expanded={open}
            title={!scope.commit && !scope.uncommitted ? (base ?? label) : label}
          >
            <span className="sf-git-scope-label">
              {label}
              {base && !scope.commit && !scope.uncommitted ? ` · ${formatRefLabel(base)}` : ''}
            </span>
            <DownOutlined />
          </Button>
        </Popover>
        <IconButton
          icon={<SearchOutlined />}
          label="Search files"
          aria-expanded={searchOpen}
          onClick={() => {
            setSearchOpen(!searchOpen);
            setSearch('');
          }}
        />
      </div>
      {searchOpen && (
        <Input
          autoFocus
          aria-label="Search file paths"
          placeholder="Search file paths"
          value={search}
          onChange={(event) => setSearch(event.target.value)}
        />
      )}
    </div>
  );
}
