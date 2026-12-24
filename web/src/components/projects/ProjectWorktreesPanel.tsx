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
  getProjectWorktrees,
  importExternalWorktree,
} from '../../api/client';
import type { ExternalWorktrees, Worktree } from '../../api/types';
import { useDelayedValue } from '../../state/useDelayedValue';
import { abbreviateHomePath } from '../../utils/format';
import { EntityIcon } from '../ui/EntityIcon';
import { IconButton } from '../ui/ViewHeader';
import { RemoveWorktreeDialog } from './RemoveWorktreeDialog';
import { checkoutBranchLabel, uncommittedChanges } from './worktreeLabels';

/** A worktree row only offers actions for registered checkouts. */
function CheckoutRow({
  tree,
  homePath,
  main,
  onRemove,
}: {
  /** Checkout status and live chat counts. */
  tree: Worktree;
  /** Home directory for path abbreviation. */
  homePath?: string;
  /** Pins and labels the project's non-removable primary checkout. */
  main?: boolean;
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
  return (
    <div className="sf-project-worktree-row">
      <EntityIcon kind="project" />
      <div className="sf-project-worktree-main">
        <div className="sf-project-worktree-heading">
          <strong className="sf-project-ellipsis" title={branch}>
            {branch}
          </strong>
          {main && <span className="sf-pill">Main checkout</span>}
          {external && <span className="sf-pill">External</span>}
          {tree.missing_on_disk && <span className="sf-project-notice">Missing on disk</span>}
          {status?.merged && <span className="sf-project-merged">Merged</span>}
          {tree.running_count > 0 && (
            <span className="sf-pill sf-running-group" data-state="active">
              <span className="sf-spin-ring" aria-hidden="true" />
              {tree.running_count} running
            </span>
          )}
        </div>
        <small className="sf-project-ellipsis" title={tree.path}>
          {abbreviateHomePath(tree.path, homePath)}
        </small>
        <small>
          {tree.chat_count} {tree.chat_count === 1 ? 'chat' : 'chats'}
          {status && ` · ${cleanliness || 'Clean'}`}
        </small>
        {tree.cleanup_diagnostic && (
          <details>
            <summary>Cleanup failed</summary>
            <p className="sf-project-diagnostic">{tree.cleanup_diagnostic}</p>
          </details>
        )}
      </div>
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
  const [search, setSearch] = useState('');
  const [target, setTarget] = useState<RegisteredWorktree>();
  const discoveryKey = ['worktrees', projectKey, 'discovery'];
  const preview = useQuery({
    queryKey: ['worktrees', projectKey, 'status'],
    queryFn: ({ signal }) => getProjectWorktrees(projectKey, true, signal),
    enabled: active,
    staleTime: Infinity,
    refetchOnMount: 'always',
    refetchOnWindowFocus: false,
    refetchOnReconnect: false,
    retry: false,
  });
  const counts = useQuery({
    queryKey: ['worktreeCounts', projectKey],
    queryFn: ({ signal }) => getProjectWorktrees(projectKey, false, signal),
    enabled: active,
    retry: false,
  });
  const discovery = useQuery({
    queryKey: discoveryKey,
    queryFn: ({ signal }) => discoverExternalWorktrees(projectKey, signal),
    enabled: active && importing,
    retry: false,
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
  // On status failure, retain registry rows and actions without presenting stale Git safety information.
  const listing = (preview.isError ? undefined : preview.data) ?? counts.data;
  const latest = new Map(counts.data?.worktrees.map((tree) => [tree.id, tree]));
  const trees =
    listing?.worktrees.map((tree) => {
      const live = latest.get(tree.id);
      return live
        ? {
            ...tree,
            chat_count: live.chat_count,
            running_count: live.running_count,
            missing_on_disk:
              counts.dataUpdatedAt >= preview.dataUpdatedAt
                ? live.missing_on_disk
                : tree.missing_on_disk,
          }
        : tree;
    }) ?? [];
  const main = listing?.main_checkout;
  const liveMain = counts.data?.main_checkout;
  const term = search.trim().toLowerCase();
  const filtered = trees.filter(
    (tree) =>
      !term || tree.branch?.toLowerCase().includes(term) || tree.path.toLowerCase().includes(term),
  );
  const liveTarget = target && trees.find((tree) => tree.id === target.id);
  const error = importing ? (add.error ?? discovery.error) : (preview.error ?? counts.error);
  const loading = importing ? importLoading : statusLoading;

  function refresh() {
    if (importing) void discovery.refetch();
    else {
      void preview.refetch();
      void counts.refetch();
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
        <section
          className="sf-project-list"
          aria-label={importing ? 'External worktree candidates' : 'Project worktrees'}
        >
          {importing ? (
            <>
              {discovery.data?.candidates.map((candidate) => (
                <div className="sf-project-worktree-row" key={candidate.path}>
                  <EntityIcon kind="project" />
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
              {main && (
                <CheckoutRow
                  main
                  homePath={homePath}
                  tree={{
                    ...main,
                    chat_count: liveMain?.chat_count ?? main.chat_count,
                    running_count: liveMain?.running_count ?? main.running_count,
                  }}
                />
              )}
              {filtered.map((tree) => {
                const { id } = tree;
                return (
                  <CheckoutRow
                    key={id ?? tree.path}
                    tree={tree}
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
            <div role="alert" className="sf-project-status-error">
              <span>
                {!importing && preview.error && <strong>Git status unavailable. </strong>}
                <span>{error.message}</span>
              </span>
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
          onRetryStatus={() => void preview.refetch()}
          onClose={() => setTarget(undefined)}
          onChanged={() => onChanged?.()}
        />
      )}
    </div>
  );
}
