import {
  DeleteOutlined,
  DisconnectOutlined,
  PlusOutlined,
  ReloadOutlined,
} from '@ant-design/icons';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { Button, Input } from 'antd';
import { useState } from 'react';
import { getProjectGitRefs } from '../../api/client';
import type { Worktree } from '../../api/types';
import { importExternalWorktree } from '../../api/workspace';
import { useManualRead } from '../../state/readFeedback';
import { useDelayedValue } from '../../state/useDelayedValue';
import type { ProjectSelection } from '../../state/useReview';
import type { LaunchPreset } from '../../state/useWorkbench';
import { useWorkspaceVisible } from '../../state/workspaceVisibility';
import { abbreviateHomePath } from '../../utils/format';
import { checkoutLaunchPreset } from '../chats/checkoutLaunchPreset';
import { CoverageNotice } from '../files/CoverageNotice';
import { CopyButton } from '../ui/CopyButton';
import { EntityIcon } from '../ui/EntityIcon';
import { ReadStatus } from '../ui/ReadIssue';
import { IconButton } from '../ui/ViewHeader';
import projectStyles from './ProjectDialogs.module.css';
import { RemoveWorktreeDialog } from './RemoveWorktreeDialog';
import removalStyles from './WorktreeRemoval.module.css';
import { type Unregistered, worktreeCountsQuery } from './worktreeCounts';
import { checkoutBranchLabel, newChatIn, uncommittedChanges } from './worktreeLabels';
import type { useProjectStatus } from './worktreeOverview';

/** Unavailable automatic checkout preview. */
const gitUnavailable = 'Git status unavailable';

/** Inline membership actions and failure feedback. */
const labels = {
  section: 'Unregistered worktrees',
  import: 'Import',
  retry: 'Retry',
  stale: 'Out of date',
  search: 'Search worktrees',
  placeholder: 'Search branch or path',
  refresh: 'Refresh worktrees',
  list: 'Project worktrees',
  empty: 'No matching worktrees',
  unpushed: 'Unpushed commits',
  missing: 'Missing on disk',
  checking: 'Checking Git status…',
  cleanup: 'Cleanup failed',
  clean: 'Clean',
  main: 'Main',
  external: 'External',
  history: 'In base history',
  sameAs: (ref: string) => `Same as ${ref}`,
  copyPath: (branch: string) => `Copy path for ${branch}`,
  removeAction: (external: boolean, branch: string) =>
    `${external ? 'Forget' : 'Remove'} ${branch}`,
  activeChats: (count: number) => `${count} active ${count === 1 ? 'chat' : 'chats'}`,
  running: (count: number) => `${count} running`,
  forget: 'Forget worktree (keeps files on disk)',
  remove: 'Remove worktree from disk',
};
/** Selection and launch share the same checkout identity as the Inspector. */
interface CheckoutActions {
  /** Project that owns this checkout. */ projectKey: string;
  /** Selected linked checkout, absent on main. */ checkout?: ProjectSelection;
  /** Switches Inspector scope. */ onSelectCheckout: (next: ProjectSelection) => void;
  /** Opens a new chat for the given checkout. */ onLaunch?: (preset: LaunchPreset) => void;
}
/** Keeps checkout actions aligned even when the main checkout cannot be removed. */
function CheckoutRow({
  tree,
  homePath,
  sameAs,
  onRemove,
  onImport,
  importing,
  projectKey,
  checkout,
  onSelectCheckout,
  onLaunch,
}: CheckoutActions & {
  /** Checkout status and live chat counts. */
  tree: Worktree | Unregistered;
  /** Registers this named branch. */ onImport?: () => void;
  /** Prevents competing registrations. */ importing?: boolean;
  /** Home directory for path abbreviation. */
  homePath?: string;

  /** A comparison branch pointing to the exact same commit. */
  sameAs?: string;
  /** Opens a separate disk removal or external forget confirmation. */
  onRemove?: () => void;
}) {
  const branch = checkoutBranchLabel(tree.branch);
  const outside = 'importable' in tree;
  const main = !outside && !tree.id;
  const selected = checkout?.worktreePath
    ? tree.path === checkout.worktreePath
    : !outside && tree.id === checkout?.worktreeId;
  const missing = !outside && tree.missing_on_disk;
  const diagnostic = !outside && tree.cleanup_diagnostic;
  const launch = outside
    ? undefined
    : checkoutLaunchPreset({
        projectKey,
        cwd: tree.path,
        missingOnDisk: missing,
        ...(tree.id ? { kind: 'linked', worktreeId: tree.id } : { kind: 'main' }),
      });
  const external = !outside && tree.ownership === 'external';
  const status = tree.status;
  const changes = uncommittedChanges(status);
  const relation = sameAs ? labels.sameAs(sameAs) : status?.merged ? labels.history : undefined;
  const role = main ? labels.main : external ? labels.external : undefined;
  const counts = labels.activeChats(tree.active_chat_count);
  const path = abbreviateHomePath(tree.path, homePath);
  return (
    <div
      className={`${projectStyles.worktreeRow} ${projectStyles.checkoutRow}`}
      data-selected={selected}
    >
      <button
        type="button"
        className={projectStyles.checkoutSelect}
        aria-current={selected}
        disabled={!!diagnostic}
        onClick={() =>
          onSelectCheckout(outside ? { worktreePath: tree.path } : { worktreeId: tree.id })
        }
      >
        <EntityIcon kind={main ? 'project' : 'worktree'} />
        <span className={projectStyles.checkoutInfo}>
          <span className={projectStyles.checkoutLine}>
            <strong className="sf-project-ellipsis" title={branch}>
              {branch}
            </strong>
            {role && <span className="sf-pill">{role}</span>}
            {!!status?.unpushed_count && (
              <span className="sf-pill" title={labels.unpushed}>
                ↑{status.unpushed_count}
              </span>
            )}
            {missing ? (
              <small>{labels.missing}</small>
            ) : (
              status && <small>{changes || labels.clean}</small>
            )}
            {relation && <small>{relation}</small>}
          </span>
          <small className={projectStyles.checkoutLine}>
            <span>{counts}</span>
            {tree.running_count > 0 && (
              <span className="sf-running-group" data-state="active">
                <span className="sf-spin-ring" aria-hidden="true" />
                {labels.running(tree.running_count)}
              </span>
            )}
            <span className={`sf-project-ellipsis ${projectStyles.checkoutPath}`} title={tree.path}>
              {main ? path : `…/${path.split('/').pop()}`}
            </span>
          </small>
        </span>
      </button>
      <div className={projectStyles.checkoutActions}>
        {outside ? (
          onImport && (
            <Button
              size="small"
              type="text"
              className="sf-inline-action"
              aria-label={`${labels.import} ${branch}`}
              disabled={importing}
              onClick={onImport}
            >
              {labels.import}
            </Button>
          )
        ) : (
          <IconButton
            icon={<PlusOutlined />}
            label={newChatIn(branch)}
            disabled={!launch || !onLaunch || !!diagnostic}
            onClick={() => launch && onLaunch?.(launch)}
          />
        )}
        <CopyButton text={tree.path} payload actionLabel={labels.copyPath(branch)} />
        {onRemove ? (
          <IconButton
            title={external ? labels.forget : labels.remove}
            label={labels.removeAction(external, branch)}
            icon={external ? <DisconnectOutlined /> : <DeleteOutlined />}
            tone={external ? undefined : 'quiet-danger'}
            onClick={onRemove}
          />
        ) : (
          <span className={projectStyles.checkoutActionSpacer} aria-hidden />
        )}
      </div>
      {diagnostic && (
        <details>
          <summary>{labels.cleanup}</summary>
          <p className={removalStyles.diagnostic}>{diagnostic}</p>
        </details>
      )}
    </div>
  );
}

/** Registered checkouts have real IDs and can be mutation targets. */
type RegisteredWorktree = Worktree & { id: string };

/** Manages the project roster and confirmation in a fixed settings area. */
export function ProjectWorktreesPanel({
  roster: { counts, status: preview, inventory: listing },
  projectKey,
  active,
  homePath,

  onChanged,
  onImported,
  checkout,
  onSelectCheckout,
  onLaunch,
}: CheckoutActions & {
  /** Live membership and Git observations shared with the header. */ roster: ReturnType<
    typeof useProjectStatus
  >;
  /** Watches worktree data when the tab is visible. */
  active: boolean;
  /** Home directory for path abbreviation. */
  homePath?: string;

  /** Refreshes other workspace consumers after mutations. */
  onChanged?: () => void;
  /** Promotes a clean selected path after cache reconciliation. */ onImported?: (
    tree: Worktree,
  ) => void;
}) {
  const visible = useWorkspaceVisible();
  const client = useQueryClient();
  const registration = useMutation({
    mutationFn: (path: string) => importExternalWorktree(projectKey, path),
    onSuccess: async (created) => {
      const filters = { queryKey: ['worktreeCounts', created.project_key] };
      await client.cancelQueries(filters);
      // Patch both existing rosters before the ID route can observe a missing selection.
      for (const scope of ['all', 'registered'] as const) {
        client.setQueryData(
          worktreeCountsQuery(created.project_key, scope).queryKey,
          (old) =>
            old && {
              ...old,
              worktrees: [
                ...old.worktrees.filter(
                  (tree) => tree.id !== created.id && tree.path !== created.path,
                ),
                created,
              ],
              unregistered_worktrees: old.unregistered_worktrees?.filter(
                (tree) => tree.path !== created.path,
              ),
            },
        );
      }
      void client.invalidateQueries(filters);
      onImported?.(created);
    },
  });
  const [search, setSearch] = useState('');
  const [target, setTarget] = useState<RegisteredWorktree>();

  const compareTips = !!listing?.worktrees.length;
  const refs = useQuery({
    queryKey: ['gitRefs', projectKey],
    queryFn: ({ signal }) => getProjectGitRefs(projectKey, signal),
    enabled: visible && active && compareTips,

    refetchOnWindowFocus: false,
  });

  const statusLoading = useDelayedValue(active && preview.isFetching ? labels.checking : undefined);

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
  function matches(tree: Worktree | Unregistered) {
    return (
      !term ||
      checkoutBranchLabel(tree.branch).toLowerCase().includes(term) ||
      tree.path.toLowerCase().includes(term)
    );
  }
  const filtered = (main ? [main, ...trees] : trees).filter(matches);
  const outside = listing?.unregistered_worktrees?.filter(matches) ?? [];
  const liveTarget = target && trees.find((tree) => tree.id === target.id);
  const previewRead = useManualRead(preview.refetch);
  const countsRead = useManualRead(counts.refetch);
  const refsRead = useManualRead(refs.refetch);
  const error = preview.error ?? counts.error ?? (compareTips ? refs.error : null);
  const background =
    !!error && ![previewRead.failure, countsRead.failure, refsRead.failure].includes(error);
  const loading = statusLoading;
  function refresh() {
    if (compareTips) void refsRead.refresh();
    void previewRead.refresh();
    void countsRead.refresh();
  }
  return (
    <div
      role="tabpanel"
      id="sf-project-worktrees-panel"
      aria-labelledby="sf-project-worktrees-tab"
      hidden={!active}
    >
      {!target && (
        <div className={`${projectStyles.slot} ${projectStyles.worktrees}`}>
          <div className="sf-project-toolbar">
            <Input
              rootClassName={projectStyles.worktreeSearch}
              size="small"
              aria-label={labels.search}
              placeholder={labels.placeholder}
              value={search}
              allowClear
              onChange={(event) => setSearch(event.target.value)}
            />

            <IconButton
              label={labels.refresh}
              icon={<ReloadOutlined />}
              onClick={refresh}
              disabled={preview.isFetching || counts.isFetching}
            />
          </div>
          {active && (
            <CoverageNotice
              matches={(interest) => interest.kind === 'row' && interest.project_key === projectKey}
              refresh={refresh}
            />
          )}
          <section className={projectStyles.list} aria-label={labels.list}>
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
            {(outside.length > 0 || listing?.unregistered_error || registration.error) && (
              <section aria-label={labels.section}>
                <div className={projectStyles.unregisteredHeading}>
                  <strong>{labels.section}</strong>
                  <span>{outside.length}</span>
                </div>
                {listing?.unregistered_error && (
                  <div role="alert">
                    {!!listing.unregistered_worktrees?.length && <strong>{labels.stale} · </strong>}
                    {listing.unregistered_error}
                    <Button size="small" type="text" onClick={refresh}>
                      {labels.retry}
                    </Button>
                  </div>
                )}
                {registration.error && <div role="alert">{registration.error.message}</div>}
                {outside.map((tree) => (
                  <CheckoutRow
                    key={tree.path}
                    tree={tree}
                    projectKey={projectKey}
                    checkout={checkout}
                    onSelectCheckout={onSelectCheckout}
                    homePath={homePath}
                    importing={registration.isPending}
                    onImport={tree.importable ? () => registration.mutate(tree.path) : undefined}
                  />
                ))}
              </section>
            )}
            {listing && term && !filtered.length && !outside.length && (
              <small>{labels.empty}</small>
            )}
          </section>
          <div className={projectStyles.message}>
            {error ? (
              <div
                role={background ? undefined : 'alert'}
                className={background ? undefined : projectStyles.statusError}
              >
                {background ? (
                  <ReadStatus
                    label={preview.error ? gitUnavailable : undefined}
                    stale={!!(counts.error ? counts.data : refs.data)}
                  />
                ) : (
                  <span>
                    {preview.error && <strong>{gitUnavailable}. </strong>}
                    <span>{error.message}</span>
                  </span>
                )}
                <Button size="small" type="text" onClick={refresh}>
                  {labels.retry}
                </Button>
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
