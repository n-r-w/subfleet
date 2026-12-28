import { ArrowRightOutlined, CheckOutlined, ReloadOutlined } from '@ant-design/icons';
import { Button, Input } from 'antd';
import { useEffect, useRef } from 'react';
import type { Project, Worktree } from '../../api/types';
import { useDelayedValue } from '../../state/useDelayedValue';
import { abbreviateHomePath, detachedCheckoutLabel } from '../../utils/format';
import { WorktreeLabel } from '../ui/EntityIcon';
import { SearchSelect } from '../ui/SearchSelect';
import { IconButton } from '../ui/ViewHeader';
import type { LaunchProvision } from './useLaunchProvision';
import type { LaunchMode, LaunchWorkspaceState } from './useLaunchWorkspace';

// Mode labels, associated picker names and recovery actions.
const workspaceLabel = 'Workspace';
const mainLabel = 'Project folder';
const newLabel = 'New worktree';
const existingLabel = (count: number) =>
  count ? `Existing worktree (${count})` : 'Existing worktree';
const baseLabel = 'Base branch';
const branchNameLabel = 'New branch name';
const branchNamePlaceholder = 'Generated automatically if blank';
const directBranchPlaceholder = (branch?: string) => `Using ${branch ?? 'base branch'} directly`;
const searchRefs = 'Search remote and local branches';
const refreshRefs = 'Refresh remote branches';
const searchWorktrees = 'Search worktrees';
const externalLabel = 'External';
const remoteLabel = 'Remote';
const localLabel = 'Local';
const runSetupLabel = 'Run project setup script';
const directLabel = (branch?: string) => `Check out ${branch ?? 'base branch'} directly`;
const staleWarning = (count: number) =>
  `Local branch is ${count} ${count === 1 ? 'commit' : 'commits'} behind its upstream.`;
const switchUpstream = (name: string) => `Switch to ${name}`;
const useMain = 'Use project folder';
const useExisting = 'Use existing worktree';
const reuseTree = (name: string) => (
  <span className="sf-link-label">
    <span className="sf-link-text">Use the existing worktree for</span>{' '}
    <WorktreeLabel>
      <span className="sf-link-text">“{name}”</span>
    </WorktreeLabel>
  </span>
);
const reuseBranch = (name: string) => `Use the existing local branch “${name}”`;
const reuseMain = (name: string) => `Use the project folder for “${name}”`;
const chooseNewName = 'Branch already exists. Choose another name.';
const newInstead = 'Create new branch instead';
const branchOccupied = 'Branch already checked out in';
const staleOccupancy = 'Branch still registered to a missing checkout';
const lostOperation =
  'Worktree creation status is no longer available. Check Existing worktree for the checkout before trying again.';
const importGuidance = 'To reuse this checkout, import it in Project settings → Worktrees.';
const localExistsGuidance = (name?: string) =>
  `Local branch${name ? ` ${name}` : ''} already exists. Select it under Local or create a new branch instead.`;
const canceledLabel = 'Worktree creation canceled.';
const cancelLabel = 'Cancel';
const retryLabel = 'Retry';
const outputLabel = 'Show full output';
const loadingOutput = 'Loading output…';
const cachedBranches = 'Cached branches are still available.';
const retryRemote = 'Retry remote fetch';
const cancelProvisionLabel = 'Cancel worktree creation';
const checkoutReady = 'Worktree ready';
const loadingCheckouts = 'Loading worktrees…';
const noCheckouts = 'No ready registered worktrees.';
const noMatches = 'No matching worktrees.';
const noBranches = 'No branches available.';
const pickAnotherBranch = 'Choose an available branch.';
const checkoutCounts = (chats: number, running: number) =>
  `${chats} ${chats === 1 ? 'chat' : 'chats'}${running ? ` · ${running} running` : ''}`;

// Activity labels mirror the operator-visible provisioning phases.
const phases = {
  fetching: 'Fetching remote…',
  creating: 'Creating worktree…',
  setup: 'Running setup script…',
  ready: checkoutReady,
  failed: 'Could not create worktree.',
  canceled: canceledLabel,
};

/** Renders a checkout path at lower priority than its branch and counts. */
function CheckoutPath({ path, homePath }: { path: string; homePath?: string }) {
  return (
    <code className="sf-project-ellipsis" title={path}>
      {abbreviateHomePath(path, homePath)}
    </code>
  );
}

/** Lists matching ready worktrees without placing management actions in the launcher. */
function ExistingPicker({
  workspace,
  homePath,
}: {
  workspace: LaunchWorkspaceState;
  homePath?: string;
}) {
  const { worktreeSearch: search, matches } = workspace;
  const selected = useRef<HTMLButtonElement>(null);
  const selectedId = workspace.existing?.id;
  useEffect(() => {
    if (selectedId) selected.current?.scrollIntoView?.({ block: 'nearest' });
  }, [selectedId]);
  const progress = useDelayedValue(
    workspace.counts.isFetching && !workspace.counts.data ? loadingCheckouts : undefined,
  );
  return (
    <div className="sf-launch-existing">
      <Input
        size="small"
        placeholder={searchWorktrees}
        aria-label={searchWorktrees}
        value={search}
        onChange={(event) => workspace.searchWorktrees(event.target.value)}
      />
      <section className="sf-project-list sf-existing-list" aria-label={existingLabel(0)}>
        {progress && <small role="status">{progress}</small>}
        {workspace.counts.error && <small role="alert">{workspace.counts.error.message}</small>}
        {workspace.counts.isSuccess && !matches.length && (
          <small>{search.trim() ? noMatches : noCheckouts}</small>
        )}
        {matches.map(
          ({ id, branch, path, ownership, chat_count, running_count }) =>
            id && (
              <div className="sf-project-worktree-row" key={id}>
                <button
                  type="button"
                  className="sf-project-pick sf-launch-worktree"
                  ref={selectedId === id ? selected : undefined}
                  aria-pressed={selectedId === id}
                  onClick={() => workspace.selectWorktree(id)}
                >
                  <span className="sf-checkout-label">
                    <strong title={branch}>
                      <WorktreeLabel>{branch || detachedCheckoutLabel}</WorktreeLabel>
                    </strong>
                    {ownership === 'external' && <small className="sf-pill">{externalLabel}</small>}
                    <small className="sf-launch-worktree-counts">
                      {checkoutCounts(chat_count, running_count)}
                    </small>
                    {selectedId === id && <CheckOutlined aria-hidden="true" />}
                  </span>
                  <CheckoutPath path={path} homePath={homePath} />
                </button>
              </div>
            ),
        )}
      </section>
    </div>
  );
}

/** Presents the operation's complete diagnostics only after the user expands its output. */
function ProvisionStatus({
  provision,
  homePath,
}: {
  provision: LaunchProvision;
  homePath?: string;
}) {
  const operation = provision.operation;
  if (provision.lost)
    return (
      <div role="alert" className="sf-launch-diagnostic">
        {lostOperation}
      </div>
    );
  if (provision.running)
    return (
      <div className="sf-project-toolbar sf-launch-progress">
        <span role="status">{phases[operation?.phase ?? 'creating']}</span>
        {operation && (
          <Button
            size="small"
            type="text"
            aria-label={cancelProvisionLabel}
            className="sf-stable-loading"
            loading={provision.canceling}
            onClick={provision.cancel}
          >
            {cancelLabel}
          </Button>
        )}
        {(provision.status.error || provision.cancelError) && (
          <small role="alert">{(provision.status.error ?? provision.cancelError)?.message}</small>
        )}
      </div>
    );
  if (operation?.worktree && operation.status === 'succeeded')
    return (
      <div>
        <strong>{checkoutReady}</strong> ·{' '}
        <CheckoutPath path={operation.worktree.path} homePath={homePath} />
      </div>
    );
  if (!operation || operation.status === 'succeeded') return null;
  return (
    <div>
      {operation.status === 'canceled' ? (
        <small role="status">{canceledLabel}</small>
      ) : (
        <div className="sf-launch-diagnostic" role="alert">
          {operation.error || phases.failed}
        </div>
      )}
      {operation.has_output && !provision.showOutput && (
        <Button size="small" type="text" onClick={provision.revealOutput}>
          {outputLabel}
        </Button>
      )}
      {provision.showOutput &&
        (provision.output.isPending ? (
          <small role="status">{loadingOutput}</small>
        ) : provision.output.error ? (
          <div role="alert">
            {provision.output.error.message}{' '}
            <Button size="small" type="text" onClick={() => void provision.output.refetch()}>
              {retryLabel}
            </Button>
          </div>
        ) : (
          <pre className="sf-launch-diagnostic">{provision.output.data}</pre>
        ))}
    </div>
  );
}

/** Bounded workspace selector, including checkout conflicts and provisioning recovery. */
export function LaunchWorkspace({
  project,
  homePath,
  workspace,
  provision,
  disabled,
}: {
  /** Selected host project or folder. */
  project?: Project;
  /** Home directory used for display paths. */
  homePath?: string;
  /** Current choices and live project observations. */
  workspace: LaunchWorkspaceState;
  /** In-flight or terminal worktree provisioning. */
  provision: LaunchProvision;
  /** Prevents changing targets during provisioning or task submission. */
  disabled: boolean;
}) {
  const { nameConflict, branchName } = workspace;
  const typed = branchName.trim();
  const { mode, setMode, ref, selectRef, short, occupied, localExists, upstream, worktrees } =
    workspace;
  const existingId =
    !occupied?.prunable && occupied?.kind === 'registered_worktree'
      ? worktrees.find(({ id }) => id === occupied.worktree_id)?.id
      : undefined;
  const canRetryFetch =
    provision.operation?.error_code === 'git_fetch_failed' && workspace.refs.data?.has_remote;
  const ready: Worktree | undefined = provision.operation?.worktree;
  const modes: [LaunchMode, string][] = [
    ['main', mainLabel],
    ['new_worktree', newLabel],
    ['existing', existingLabel(worktrees.length)],
  ];
  const mainError = mode === 'main' && (workspace.counts.error ?? workspace.refs.error);
  return (
    <>
      {project?.is_git && (
        <fieldset className="sf-launch-modes" aria-label={workspaceLabel}>
          {modes.map(([choice, label]) => (
            <Button
              key={choice}
              data-testid={`launch-mode-${choice}`}
              type="text"
              size="small"
              aria-pressed={mode === choice}
              disabled={disabled || !!ready}
              onClick={() => {
                provision.reset();
                setMode(choice);
              }}
            >
              {label}
            </Button>
          ))}
        </fieldset>
      )}
      <div className="sf-launch-space">
        {project && mode === 'main' && (
          <div className="sf-checkout-label sf-launch-summary">
            {workspace.mainBranch && (
              <strong title={workspace.mainBranch}>{workspace.mainBranch}</strong>
            )}
            <CheckoutPath path={project.root_path} homePath={homePath} />
          </div>
        )}
        {mainError && <div role="alert">{mainError.message}</div>}
        {mode === 'existing' && <ExistingPicker workspace={workspace} homePath={homePath} />}
        {mode === 'new_worktree' &&
          (provision.running || ready ? (
            <ProvisionStatus provision={provision} homePath={homePath} />
          ) : (
            <>
              <div className="sf-project-toolbar">
                <SearchSelect
                  size="small"
                  aria-label={baseLabel}
                  placeholder={baseLabel}
                  listHeight={210}
                  searchPlaceholder={searchRefs}
                  value={ref?.ref}
                  disabled={disabled}
                  options={[
                    ...workspace.remote.map((item) => ({
                      value: item.ref,
                      label: item.name,
                      group: remoteLabel,
                    })),
                    ...workspace.local.map((item) => ({
                      value: item.ref,
                      label: item.name,
                      group: localLabel,
                    })),
                  ]}
                  onChange={(value) => {
                    provision.reset();
                    selectRef(value);
                  }}
                />
                {workspace.refs.data?.has_remote && (
                  <IconButton
                    label={refreshRefs}
                    icon={<ReloadOutlined />}
                    loading={workspace.refresh.isPending}
                    disabled={disabled}
                    onClick={workspace.fetchRefs}
                  />
                )}
              </div>
              {workspace.refs.isSuccess && !ref && (
                <small>
                  {workspace.local.length || workspace.remote.length
                    ? pickAnotherBranch
                    : noBranches}
                </small>
              )}
              {workspace.refs.error && (
                <div role="alert">
                  {workspace.refs.error.message}{' '}
                  <Button size="small" type="text" onClick={() => void workspace.refs.refetch()}>
                    {retryLabel}
                  </Button>
                </div>
              )}
              {workspace.refresh.error && (
                <div className="sf-launch-feedback" role="alert">
                  <div className="sf-launch-diagnostic">{workspace.refresh.error.message}</div>
                  {workspace.useCachedRefs && <small>{cachedBranches}</small>}
                  <Button size="small" type="text" onClick={workspace.fetchRefs}>
                    {retryLabel}
                  </Button>
                </div>
              )}
              <label className="sf-launch-field" htmlFor="sf-launch-branch-name">
                {branchNameLabel}
                <Input
                  id="sf-launch-branch-name"
                  aria-invalid={!!nameConflict}
                  status={nameConflict ? 'error' : undefined}
                  aria-describedby={nameConflict ? 'sf-branch-conflict' : undefined}
                  size="small"
                  disabled={workspace.directly || disabled}
                  placeholder={
                    workspace.directly ? directBranchPlaceholder(short) : branchNamePlaceholder
                  }
                  value={workspace.directly ? '' : workspace.branchName}
                  onChange={(event) => {
                    if (provision.rejection) provision.reset();
                    workspace.setBranchName(event.target.value);
                  }}
                />
              </label>
              {nameConflict && (
                <div id="sf-branch-conflict" role="status">
                  {nameConflict.kind === 'occupied' ? (
                    <small>
                      {nameConflict.holder.prunable ? staleOccupancy : branchOccupied}{' '}
                      {nameConflict.holder.path}{' '}
                      {nameConflict.holder.kind === 'external_worktree' &&
                        !nameConflict.holder.prunable &&
                        importGuidance}
                    </small>
                  ) : nameConflict.kind === 'local' && !nameConflict.ref ? (
                    <small>{chooseNewName}</small>
                  ) : (
                    <Button
                      type="text"
                      size="small"
                      className="sf-inline-action"
                      icon={<ArrowRightOutlined aria-hidden />}
                      iconPlacement="end"
                      disabled={disabled}
                      onClick={() => {
                        provision.reset();
                        if (nameConflict.kind === 'existing')
                          workspace.selectWorktree(nameConflict.id);
                        else if (nameConflict.kind === 'main') setMode('main');
                        else if (nameConflict.ref) {
                          selectRef(nameConflict.ref);
                          workspace.setDirect(true);
                        }
                      }}
                    >
                      {nameConflict.kind === 'existing'
                        ? reuseTree(typed)
                        : nameConflict.kind === 'main'
                          ? reuseMain(typed)
                          : reuseBranch(typed)}
                    </Button>
                  )}
                </div>
              )}
              {upstream && (
                <div className="sf-launch-feedback">
                  <small>{staleWarning(ref?.behind_count ?? 0)}</small>
                  <Button
                    size="small"
                    type="text"
                    className="sf-inline-action"
                    onClick={() => {
                      provision.reset();
                      selectRef(upstream.ref);
                    }}
                  >
                    {switchUpstream(upstream.name)}
                  </Button>
                </div>
              )}
              {(workspace.allowDirect || project?.has_setup_script) && (
                <div className="sf-launch-checks">
                  {project?.has_setup_script && (
                    <label>
                      <input
                        type="checkbox"
                        checked={workspace.runSetup}
                        onChange={(event) => workspace.setRunSetup(event.target.checked)}
                      />{' '}
                      {runSetupLabel}
                    </label>
                  )}
                  {workspace.allowDirect && (
                    <label>
                      <input
                        type="checkbox"
                        checked={workspace.directly}
                        onChange={(event) => {
                          provision.reset();
                          workspace.setDirect(event.target.checked);
                        }}
                      />{' '}
                      {directLabel(short)}
                    </label>
                  )}
                </div>
              )}
              {occupied ? (
                <div className="sf-launch-feedback">
                  <div>
                    {occupied.prunable ? staleOccupancy : branchOccupied}
                    <code className="sf-checkout-path-wrap" title={occupied.path}>
                      {abbreviateHomePath(occupied.path, homePath)}
                    </code>
                  </div>
                  {!occupied.prunable && occupied.kind === 'external_worktree' && (
                    <small>{importGuidance}</small>
                  )}
                  <div className="sf-project-toolbar sf-launch-conflict-actions">
                    {!occupied.prunable && occupied.kind === 'main_checkout' && (
                      <Button
                        size="small"
                        type="text"
                        className="sf-inline-action"
                        onClick={() => {
                          provision.reset();
                          setMode('main');
                        }}
                      >
                        {useMain}
                      </Button>
                    )}
                    {existingId && (
                      <Button
                        size="small"
                        type="text"
                        className="sf-inline-action"
                        onClick={() => {
                          provision.reset();
                          workspace.selectWorktree(existingId);
                        }}
                      >
                        {useExisting}
                      </Button>
                    )}
                    <Button
                      size="small"
                      type="text"
                      className="sf-inline-action"
                      onClick={() => {
                        provision.reset();
                        workspace.setDirect(false);
                      }}
                    >
                      {newInstead}
                    </Button>
                  </div>
                </div>
              ) : (
                localExists && <small>{localExistsGuidance(short)}</small>
              )}
              {provision.rejection && !occupied && !localExists && !nameConflict && (
                <div className="sf-launch-diagnostic" role="alert">
                  {provision.rejection.message}
                </div>
              )}
              <ProvisionStatus provision={provision} homePath={homePath} />
              {canRetryFetch && (
                <Button
                  size="small"
                  type="text"
                  onClick={() => {
                    provision.reset();
                    workspace.fetchRefs();
                  }}
                >
                  {retryRemote}
                </Button>
              )}
            </>
          ))}
      </div>
    </>
  );
}
