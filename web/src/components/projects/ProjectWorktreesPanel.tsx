import {
  ArrowLeftOutlined,
  DeleteOutlined,
  DisconnectOutlined,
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
import { useWorkspaceVisible } from '../../state/workspaceVisibility';
import { abbreviateHomePath } from '../../utils/format';
import { CoverageNotice } from '../files/CoverageNotice';
import { CopyButton } from '../ui/CopyButton';
import { EntityIcon } from '../ui/EntityIcon';
import { ReadStatus } from '../ui/ReadIssue';
import { IconButton } from '../ui/ViewHeader';
import { RemoveWorktreeDialog } from './RemoveWorktreeDialog';
import { checkoutBranchLabel, uncommittedChanges } from './worktreeLabels';
import { useWorktreeOverview, worktreeCountsQuery, worktreeStatusQuery } from './worktreeOverview';

/** Unavailable automatic checkout preview. */
const gitUnavailable = 'Git status unavailable';

/** Keeps checkout actions aligned even when the main checkout cannot be removed. */
function CheckoutRow({
  tree,
  homePath,
  main,
  sameAs,
  onRemove,
}: {
  /** Checkout status and live chat counts. */
  tree: Worktree;
  /** Home directory for path abbreviation. */
  homePath?: string;
  /** Pins and labels the project's non-removable primary checkout. */
  main?: boolean;
  /** A comparison branch pointing to the exact same commit. */
  sameAs?: string;
  /** Opens a separate disk removal or external forget confirmation. */
  onRemove?: () => void;
}) {
  const branch = checkoutBranchLabel(tree.branch);
  const external = tree.ownership === 'external';
  const status = tree.status;
  const cleanliness =
    status &&
    [
      uncommittedChanges(status),
      status.unpushed_count ? `${status.unpushed_count} unpushed` : undefined,
    ]
      .filter(Boolean)
      .join(' · ');
  const relation = sameAs ? `Same as ${sameAs}` : status?.merged ? 'In base history' : undefined;
  const labels = [
    main && 'Main checkout',
    external && 'External',
    tree.missing_on_disk && 'Missing on disk',
    relation,
  ]
    .filter(Boolean)
    .join(' · ');
  const counts = `${tree.chat_count} ${tree.chat_count === 1 ? 'chat' : 'chats'}`;
  const summary = status ? `${counts} · ${cleanliness || 'Clean'}` : counts;
  const path = abbreviateHomePath(tree.path, homePath);
  return (
    <div className="sf-project-worktree-row sf-checkout-row">
      <EntityIcon kind={main ? 'project' : 'worktree'} />
      <strong className="sf-project-ellipsis" title={branch}>
        {branch}
      </strong>
      <small className="sf-project-ellipsis" title={labels}>
        {labels}
      </small>
      <small className="sf-project-ellipsis sf-checkout-path" title={tree.path}>
        {main ? path : `…/${path.split('/').pop()}`}
      </small>
      <small className="sf-project-ellipsis" title={summary}>
        {tree.running_count > 0 && (
          <span className="sf-running-group" data-state="active">
            <span className="sf-spin-ring" aria-hidden="true" />
            {tree.running_count} running
          </span>
        )}
        {tree.running_count > 0 && ' · '}
        {summary}
      </small>
      <div className="sf-checkout-actions">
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
  projectKey,
  active,
  homePath,
  importing,
  onImportChange,
  onChanged,
  onClose,
}: {
  /** Selected project identity. */
  projectKey: string;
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
  /** Closes project settings. */
  onClose: () => void;
}) {
  const client = useQueryClient();
  const visible = useWorkspaceVisible();
  const [search, setSearch] = useState('');
  const [target, setTarget] = useState<RegisteredWorktree>();
  const discoveryKey = ['worktrees', projectKey, 'discovery'];
  const preview = useQuery({
    ...worktreeStatusQuery(projectKey),
    enabled: visible && active,
  });
  const refs = useQuery({
    queryKey: ['gitRefs', projectKey],
    queryFn: ({ signal }) => getProjectGitRefs(projectKey, signal),
    enabled: visible && active,

    refetchOnWindowFocus: false,
  });
  const counts = useQuery({
    ...worktreeCountsQuery(projectKey),
    enabled: visible && active,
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
  // On status failure, retain registry rows without presenting stale Git safety information.
  const listing = useWorktreeOverview(
    projectKey,
    active && !importing,
    preview.isError ? undefined : preview.data,
    counts.data,
  );
  const trees = listing?.worktrees ?? [];
  const main = listing?.main_checkout;
  // Prefer the familiar checkout name when local and remote refs point at the same commit.
  const branches = refs.isSuccess ? refs.data : undefined;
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
  const filtered = trees.filter(
    (tree) =>
      !term || tree.branch?.toLowerCase().includes(term) || tree.path.toLowerCase().includes(term),
  );
  const liveTarget = target && trees.find((tree) => tree.id === target.id);
  const previewRead = useManualRead(preview.refetch);
  const countsRead = useManualRead(counts.refetch);
  const refsRead = useManualRead(refs.refetch);
  const error = importing
    ? (add.error ?? discovery.error)
    : (preview.error ?? counts.error ?? refs.error);
  const background =
    !!error &&
    !importing &&
    ![previewRead.failure, countsRead.failure, refsRead.failure].includes(error);
  const loading = importing ? importLoading : statusLoading;

  function refresh() {
    if (importing) void discovery.refetch();
    else {
      void refsRead.refresh();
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
              <Input
                size="small"
                aria-label="Search worktrees"
                placeholder="Search branch or path"
                value={search}
                allowClear
                onChange={(event) => setSearch(event.target.value)}
              />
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
              {main && <CheckoutRow main homePath={homePath} tree={main} />}
              {filtered.map((tree) => {
                const { id } = tree;
                return (
                  <CheckoutRow
                    key={id ?? tree.path}
                    tree={tree}
                    sameAs={matchingTip(tree)}
                    homePath={homePath}
                    onRemove={id ? () => setTarget({ ...tree, id }) : undefined}
                  />
                );
              })}
              {listing && !filtered.length && (
                <small>{term ? 'No matching worktrees' : 'No registered linked worktrees'}</small>
              )}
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
      <div className="sf-project-footer" data-spread="true">
        {!importing && (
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
        )}
        <Button size="small" onClick={onClose}>
          Close
        </Button>
      </div>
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
