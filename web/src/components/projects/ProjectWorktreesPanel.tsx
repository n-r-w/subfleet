import {
  ArrowLeftOutlined,
  DeleteOutlined,
  DisconnectOutlined,
  PlusOutlined,
  ReloadOutlined,
} from '@ant-design/icons';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { Button, Input } from 'antd';
import { useState } from 'react';
import {
  discoverExternalWorktrees,
  getProjectGitRefs,
  importExternalWorktree,
} from '../../api/client';
import type { ExternalWorktrees, Worktree } from '../../api/types';
import { useManualRead } from '../../state/readFeedback';
import { useDelayedValue } from '../../state/useDelayedValue';
import type { useProjectRoster } from '../../state/useProjectWorkspace';
import type { LaunchPreset } from '../../state/useWorkbench';
import { useWorkspaceVisible } from '../../state/workspaceVisibility';
import { abbreviateHomePath } from '../../utils/format';
import { checkoutLaunchPreset } from '../chats/checkoutLaunchPreset';
import { CoverageNotice } from '../files/CoverageNotice';
import { CopyButton } from '../ui/CopyButton';
import { EntityIcon } from '../ui/EntityIcon';
import { ReadStatus } from '../ui/ReadIssue';
import { IconButton } from '../ui/ViewHeader';
import { RemoveWorktreeDialog } from './RemoveWorktreeDialog';
import { checkoutBranchLabel, uncommittedChanges } from './worktreeLabels';

/** Unavailable automatic checkout preview. */
const gitUnavailable = 'Git status unavailable';

/** Selection and launch share the same checkout identity as the Inspector. */
interface CheckoutActions {
  /** Project that owns this checkout. */ projectKey: string;
  /** Selected linked checkout, absent on main. */ checkout?: string;
  /** Switches Inspector scope. */ onSelectCheckout: (id?: string) => void;
  /** Opens a new chat for the given checkout. */ onLaunch?: (preset: LaunchPreset) => void;
}
/** Keeps checkout actions aligned even when the main checkout cannot be removed. */
function CheckoutRow({
  tree,
  homePath,
  sameAs,
  onRemove,
  projectKey,
  checkout,
  onSelectCheckout,
  onLaunch,
}: CheckoutActions & {
  /** Checkout status and live chat counts. */
  tree: Worktree;
  /** Home directory for path abbreviation. */
  homePath?: string;

  /** A comparison branch pointing to the exact same commit. */
  sameAs?: string;
  /** Opens a separate disk removal or external forget confirmation. */
  onRemove?: () => void;
}) {
  const branch = checkoutBranchLabel(tree.branch);
  const main = !tree.id;
  const launch = checkoutLaunchPreset({
    projectKey,
    cwd: tree.path,
    missingOnDisk: tree.missing_on_disk,
    ...(tree.id ? { kind: 'linked', worktreeId: tree.id } : { kind: 'main' }),
  });
  const external = tree.ownership === 'external';
  const status = tree.status;
  const changes = uncommittedChanges(status);
  const relation = sameAs ? `Same as ${sameAs}` : status?.merged ? 'In base history' : undefined;
  const role = main ? 'Main' : external ? 'External' : undefined;
  const counts = `${tree.active_chat_count} active ${tree.active_chat_count === 1 ? 'chat' : 'chats'}`;
  const path = abbreviateHomePath(tree.path, homePath);
  return (
    <div className="sf-project-worktree-row sf-checkout-row" data-selected={tree.id === checkout}>
      <button
        type="button"
        className="sf-checkout-select"
        aria-current={tree.id === checkout}
        disabled={!!tree.cleanup_diagnostic}
        onClick={() => onSelectCheckout(tree.id)}
      >
        <EntityIcon kind={main ? 'project' : 'worktree'} />
        <span className="sf-checkout-info">
          <span className="sf-checkout-line">
            <strong className="sf-project-ellipsis" title={branch}>
              {branch}
            </strong>
            {role && <span className="sf-pill">{role}</span>}
            {!!status?.unpushed_count && (
              <span className="sf-pill" title="Unpushed commits">
                ↑{status.unpushed_count}
              </span>
            )}
            {tree.missing_on_disk ? (
              <small>Missing on disk</small>
            ) : (
              status && <small>{changes || 'Clean'}</small>
            )}
            {relation && <small>{relation}</small>}
          </span>
          <small className="sf-checkout-line">
            <span>{counts}</span>
            {tree.running_count > 0 && (
              <span className="sf-running-group" data-state="active">
                <span className="sf-spin-ring" aria-hidden="true" />
                {tree.running_count} running
              </span>
            )}
            <span className="sf-project-ellipsis sf-checkout-path" title={tree.path}>
              {main ? path : `…/${path.split('/').pop()}`}
            </span>
          </small>
        </span>
      </button>
      <div className="sf-checkout-actions">
        <IconButton
          icon={<PlusOutlined />}
          label={`New chat in ${branch}`}
          disabled={!launch || !onLaunch || !!tree.cleanup_diagnostic}
          onClick={() => launch && onLaunch?.(launch)}
        />
        <CopyButton text={tree.path} payload actionLabel={`Copy path for ${branch}`} />
        {onRemove && (
          <IconButton
            title={external ? 'Forget worktree (keeps files on disk)' : 'Remove worktree from disk'}
            label={`${external ? 'Forget' : 'Remove'} ${branch}`}
            icon={external ? <DisconnectOutlined /> : <DeleteOutlined />}
            tone={external ? undefined : 'quiet-danger'}
            onClick={onRemove}
          />
        )}
      </div>
      {tree.cleanup_diagnostic && (
        <details>
          <summary>Cleanup failed</summary>
          <p className="sf-project-diagnostic">{tree.cleanup_diagnostic}</p>
        </details>
      )}
    </div>
  );
}

/** Registered checkouts have real IDs and can be mutation targets. */
type RegisteredWorktree = Worktree & { id: string };

/** Manages the list, on-demand import and confirmation within a fixed settings area. */
export function ProjectWorktreesPanel({
  roster: { counts, status: preview, inventory: listing },
  projectKey,
  active,
  homePath,
  importing,
  onImportChange,
  onChanged,
  checkout,
  onSelectCheckout,
  onLaunch,
}: CheckoutActions & {
  /** Live membership and Git observations shared with the header. */ roster: ReturnType<
    typeof useProjectRoster
  >;
  /** Watches worktree data when the tab is visible. */
  active: boolean;
  /** Home directory for path abbreviation. */
  homePath?: string;
  /** Shows inline discovery instead of the worktree list. */
  importing: boolean;
  /** Enters or leaves discovery without changing modal geometry. */
  onImportChange: (open: boolean) => void;
  /** Refreshes other workspace consumers after mutations. */
  onChanged?: () => void;
}) {
  const client = useQueryClient();
  const visible = useWorkspaceVisible();
  const [search, setSearch] = useState('');
  const [target, setTarget] = useState<RegisteredWorktree>();
  const discoveryKey = ['worktrees', projectKey, 'discovery'];

  const compareTips = !!listing?.worktrees.length;
  const refs = useQuery({
    queryKey: ['gitRefs', projectKey],
    queryFn: ({ signal }) => getProjectGitRefs(projectKey, signal),
    enabled: visible && active && compareTips,

    refetchOnWindowFocus: false,
  });

  const discovery = useQuery({
    queryKey: discoveryKey,
    queryFn: ({ signal }) => discoverExternalWorktrees(projectKey, signal),
    enabled: visible && active && importing,
  });
  const add = useMutation({
    mutationFn: (path: string) => importExternalWorktree(projectKey, path),
    onSuccess: (_entry, path) => {
      client.setQueryData<ExternalWorktrees>(
        discoveryKey,
        (data) =>
          data && { candidates: data.candidates.filter((candidate) => candidate.path !== path) },
      );
      onChanged?.();
    },
  });
  const statusLoading = useDelayedValue(
    active && preview.isFetching ? 'Checking Git status…' : undefined,
  );
  const importLoading = useDelayedValue(
    importing && discovery.isFetching ? 'Looking for external worktrees…' : undefined,
  );

  const trees = listing?.worktrees ?? [];
  const main = listing?.main_checkout;
  // Prefer the familiar checkout name when local and remote refs point at the same commit.
  const branches = compareTips && refs.isSuccess ? refs.data : undefined;
  const mainRef = branches?.local_branches.find((ref) => ref.name === main?.branch);
  const tips = new Map(
    [...(branches?.local_branches ?? []), ...(branches?.remote_branches ?? [])].map((ref) => [
      ref.ref,
      ref,
    ]),
  );
  function matchingTip(tree: Worktree) {
    const oid = tree.status?.head_oid;
    if (!oid || tree.missing_on_disk) return;
    if (mainRef?.oid === oid && mainRef.name !== tree.branch) return mainRef.name;
    const current = `refs/heads/${tree.branch}`;
    const base = tree.base_ref && tips.get(tree.base_ref);
    const target = base && base.ref !== current ? base : tips.get(branches?.default_ref ?? '');
    if (target?.oid === oid && target.ref !== current) return target.name;
  }
  const term = search.trim().toLowerCase();
  const filtered = (main ? [main, ...trees] : trees).filter(
    (tree) =>
      !term || tree.branch?.toLowerCase().includes(term) || tree.path.toLowerCase().includes(term),
  );
  const liveTarget = target && trees.find((tree) => tree.id === target.id);
  const previewRead = useManualRead(preview.refetch);
  const countsRead = useManualRead(counts.refetch);
  const refsRead = useManualRead(refs.refetch);
  const error = importing
    ? (add.error ?? discovery.error)
    : (preview.error ?? counts.error ?? (compareTips ? refs.error : null));
  const background =
    !!error &&
    !importing &&
    ![previewRead.failure, countsRead.failure, refsRead.failure].includes(error);
  const loading = importing ? importLoading : statusLoading;

  function refresh() {
    if (importing) void discovery.refetch();
    else {
      if (compareTips) void refsRead.refresh();
      void previewRead.refresh();
      void countsRead.refresh();
    }
  }
  function goBack() {
    onImportChange(false);
    add.reset();
  }
  return (
    <div
      role="tabpanel"
      id="sf-project-worktrees-panel"
      aria-labelledby="sf-project-worktrees-tab"
      hidden={!active}
    >
      {!target && (
        <div className="sf-project-slot sf-project-worktrees">
          <div className="sf-project-toolbar">
            {importing ? (
              <>
                <IconButton
                  label="Back to worktrees"
                  icon={<ArrowLeftOutlined />}
                  onClick={goBack}
                  disabled={add.isPending}
                />
                <strong>Import external worktree</strong>
              </>
            ) : (
              <>
                {(trees.length > 0 || search) && (
                  <Input
                    size="small"
                    aria-label="Search worktrees"
                    placeholder="Search branch or path"
                    value={search}
                    allowClear
                    onChange={(event) => setSearch(event.target.value)}
                  />
                )}
                <Button
                  size="small"
                  type="text"
                  className="sf-inline-action"
                  onClick={() => {
                    add.reset();
                    onImportChange(true);
                  }}
                >
                  Import external worktree
                </Button>
                <IconButton
                  label="Refresh worktrees"
                  icon={<ReloadOutlined />}
                  onClick={refresh}
                  disabled={preview.isFetching || counts.isFetching}
                />
              </>
            )}
          </div>
          {active && !importing && (
            <CoverageNotice
              matches={(interest) => interest.kind === 'row' && interest.project_key === projectKey}
              refresh={refresh}
            />
          )}
          <section
            className="sf-project-list"
            aria-label={importing ? 'External worktree candidates' : 'Project worktrees'}
          >
            {importing ? (
              <>
                {discovery.data?.candidates.map((candidate) => (
                  <div className="sf-project-worktree-row" key={candidate.path}>
                    <EntityIcon kind="worktree" />
                    <div className="sf-project-worktree-main">
                      <strong className="sf-project-ellipsis" title={candidate.branch}>
                        {candidate.branch}
                      </strong>
                      <small className="sf-project-ellipsis" title={candidate.path}>
                        {abbreviateHomePath(candidate.path, homePath)}
                      </small>
                    </div>
                    <Button
                      size="small"
                      onClick={() => add.mutate(candidate.path)}
                      disabled={add.isPending}
                    >
                      Import
                    </Button>
                  </div>
                ))}
                {discovery.data?.candidates.length === 0 && (
                  <small>No unimported external worktrees found.</small>
                )}
              </>
            ) : (
              <>
                {filtered.map((tree) => {
                  const { id } = tree;
                  return (
                    <CheckoutRow
                      key={id ?? tree.path}
                      tree={tree}
                      projectKey={projectKey}
                      checkout={checkout}
                      onSelectCheckout={onSelectCheckout}
                      onLaunch={onLaunch}
                      sameAs={id ? matchingTip(tree) : undefined}
                      homePath={homePath}
                      onRemove={id ? () => setTarget({ ...tree, id }) : undefined}
                    />
                  );
                })}
                {listing && term && !filtered.length && <small>No matching worktrees</small>}
              </>
            )}
          </section>
          <div className="sf-project-message">
            {error ? (
              <div
                role={background ? undefined : 'alert'}
                className={background ? undefined : 'sf-project-status-error'}
              >
                {background ? (
                  <ReadStatus
                    label={preview.error ? gitUnavailable : undefined}
                    stale={!!(counts.error ? counts.data : refs.data)}
                  />
                ) : (
                  <span>
                    {!importing && preview.error && <strong>{gitUnavailable}. </strong>}
                    <span>{error.message}</span>
                  </span>
                )}
                {(!importing || !add.error) && (
                  <Button size="small" type="text" onClick={refresh}>
                    Retry
                  </Button>
                )}
              </div>
            ) : (
              loading && <small role="status">{loading}</small>
            )}
          </div>
        </div>
      )}
      {target && (
        <RemoveWorktreeDialog
          projectKey={projectKey}
          homePath={homePath}
          tree={liveTarget ? { ...liveTarget, id: target.id } : { ...target, status: undefined }}
          checkingStatus={preview.isFetching}
          onRetryStatus={() => void previewRead.refresh()}
          onClose={() => setTarget(undefined)}
          onChanged={() => onChanged?.()}
        />
      )}
    </div>
  );
}
