import { useQueryClient } from '@tanstack/react-query';
import { Button } from 'antd';
import { useEffect, useState } from 'react';
import type { DiffOptions } from '../../api/client';
import { GitApiError, type GitSchemas, git } from '../../api/git';
import { type Changes, workspaceTargetKey } from '../../api/types';
import { monitorOwner } from '../../state/useLiveWorkspace';
import { workspaceVisible } from '../../state/workspaceVisibility';
import { CoverageNotice } from '../files/CoverageNotice';
import {
  BranchPicker,
  ChangesToolbar,
  type ConfirmationDisplay,
  gitActionLabels,
  ScopeControls,
  type TreeScope,
} from './ChangesToolbar';
import { ChangesTree, type TreeAction } from './ChangesTree';
import { CheckoutIdentity } from './CheckoutIdentity';
import { CommitComposer, type CommitDraft } from './CommitComposer';
import { formatRefLabel } from './changeFiles';
import { type GitAction, gitDecision, hasConfiguredRemoteUpstream } from './gitDecision';
import { type ReviewContext, useReviewStatus } from './reviewPair';
import { type CheckoutProps, isNotRepository } from './useCheckout';
import { useDraftRequest } from './useDraftRequest';
import './changes.css';

/** Transient work tied to its checkout rather than to the currently selected panel. */
export interface CheckoutWork {
  /** Commit editor text and its optional generated snapshot. */ draft: CommitDraft;
  /** Current command label. */ running?: string;
  /** Original operation error, preserved across tab changes. */ error?: string;
  /** A consumed local commit with a failed follow-up push. */ partial?: {
    /** Branch whose push failed. */ branch?: string;
    /** Original outcome, including the successful commit and push failure. */ result: GitSchemas['WebGitCommitResult'];
    /** A later Fetch supersedes the failure as evidence of tracking state. */ fetched?: boolean;
  };
  /** Require a new checkout observation before more mutations. */ stale?: boolean;
}

/** Changes list and Git controls run only when the inspector opens Changes. */
interface PanelProps extends CheckoutProps {
  /** Operator home for display paths. */ homePath?: string;
  /** Current file list scope. */ scope: TreeScope;
  /** Changes the file scope without selecting another checkout. */ setScope: (
    scope: TreeScope,
  ) => void;
  /** React-owned work per physical checkout. */ work: ReadonlyMap<string, CheckoutWork>;
  /** Publishes updates to this checkout even after the inspector has closed. */
  updateWork: (root: string, patch: Partial<CheckoutWork>) => void;
  /** Opens or toggles the chosen file layer. */ open: (
    root: string,
    path: string,
    scope?: DiffOptions,
  ) => void;
  /** Selects a worktree or returns to the chat checkout. */ select: (session?: string) => void;
  /** Opens hosted review without implicit Git mutations. */ openReview: (
    context: ReviewContext,
  ) => void;
  /** Reveals a file in Project Files without opening a preview. */
  onShowInFiles?: (path: string) => void;
}

/** Captures the operation and its branch guard when the confirmation opens. */
interface GitConfirmation extends ConfirmationDisplay {
  /** The checkout branch must still match when confirming. */ branch?: string;
  /** Runs the captured operation once the guard passes. */ execute: () => void;
}

/** Restores only valid, branch-specific manual comparison bases. */
function rememberedBase(key: string) {
  try {
    return localStorage.getItem(key) ?? undefined;
  } catch {
    return undefined;
  }
}

/** Converts a deliberate comparison choice into a short hosted branch name. */
function hostedTarget(ref: string, remotes: string[]) {
  const name = formatRefLabel(ref);
  if (!ref.startsWith('refs/remotes/')) return name;
  const remote = remotes.reduce(
    (match, candidate) =>
      candidate.length > match.length && name.startsWith(`${candidate}/`) ? candidate : match,
    '',
  );
  return remote ? name.slice(remote.length + 1) : name;
}

/** Keeps unavailable checkout recovery and legacy read-only review usable. */
export default function ChangesPanel(props: PanelProps) {
  const data = props.checkout.error ? undefined : props.checkout.data;
  if (!data)
    return (
      <CheckoutIdentity {...props}>
        {(!props.checkout.isPending || !!props.checkout.error) &&
          !props.checkout.removed &&
          !isNotRepository(props.checkout.error) && (
            <Button
              size="small"
              type="primary"
              loading={props.checkout.isFetching}
              onClick={() => props.checkout.refetch()}
            >
              Refresh
            </Button>
          )}
      </CheckoutIdentity>
    );
  const owner = monitorOwner(props.target, true);
  return (
    <>
      <CoverageNotice
        matches={(interest) =>
          interest.kind === 'git' &&
          interest.task_id === owner.task_id &&
          interest.session_id === owner.session_id &&
          interest.project_key === owner.project_key &&
          interest.worktree_id === owner.worktree_id
        }
        refresh={() => void props.checkout.refetch()}
      />
      <CheckoutChanges
        key={JSON.stringify([workspaceTargetKey(props.target), data.root])}
        {...props}
        data={data}
      />
    </>
  );
}

/** Git composition for one live physical checkout. */
function CheckoutChanges({
  data,
  ...props
}: PanelProps & { /** Latest checkout projection. */ data: Changes }) {
  const {
    target,
    work,
    updateWork,
    checkout,
    scope,
    setScope,
    openReview,
    review,
    registeredBase,
    open,
    onShowInFiles,
  } = props;
  const state = data.git_state;
  const root = data.root;
  const search = scope.search ?? '';
  const [branchOpen, setBranchOpen] = useState(false);
  const [confirmation, setConfirmation] = useState<GitConfirmation>();
  const client = useQueryClient();
  const current = work.get(root) ?? { draft: { text: '' } };
  const update = (patch: Partial<CheckoutWork>) => updateWork(root, patch);
  const partial = current.partial?.branch === state?.branch ? current.partial : undefined;
  const synchronized =
    !!state?.upstream && !state.upstream_gone && !state.upstream_unknown && state.ahead === 0;
  useEffect(() => {
    if (partial && synchronized && !current.running && !checkout.isPlaceholderData)
      updateWork(root, { partial: undefined });
  }, [checkout.isPlaceholderData, current.running, partial, root, synchronized, updateWork]);
  const scopedBase = data.committed?.base_ref ?? state?.base_ref ?? state?.default_base_ref;
  const storedBaseKey = `subfleet.git.base:${JSON.stringify([root, state?.branch])}`;
  const savedBase = state?.branch ? rememberedBase(storedBaseKey) : undefined;
  useEffect(() => {
    if (!state || checkout.isPlaceholderData || review.diffBase) return;
    if (scope.base && scope.baseBranch === state.branch) return;
    const base = savedBase && state.compare_refs.includes(savedBase) ? savedBase : undefined;
    if (scope.base !== base) setScope({ ...scope, base, baseBranch: state.branch });
  }, [checkout.isPlaceholderData, scope, review.diffBase, savedBase, setScope, state]);
  const setFileScope = (next: TreeScope, remember?: boolean) => {
    if (remember && next.base) {
      try {
        localStorage.setItem(storedBaseKey, next.base);
      } catch {
        /* Storage is optional. */
      }
    }
    if (review.path) review.closeDiff();
    setScope(remember ? { ...next, baseBranch: state?.branch } : next);
  };
  const request = useDraftRequest(
    JSON.stringify([root, state?.branch, workspaceTargetKey(target)]),
  );
  const staged = data.files.filter((file) => file.index.status).length;
  const unstaged = data.files.filter((file) => file.worktree.status).length;
  const staleDraft = !!current.draft.hash && current.draft.hash !== state?.index_hash;
  const verified = !!state && !checkout.isPlaceholderData && !current.stale;
  const selection = { root };
  const context =
    state?.branch &&
    state.remotes.length &&
    !state.unborn &&
    !state.detached &&
    !checkout.isPlaceholderData
      ? ({
          target,
          state,
          pair: {
            ...selection,
            remote:
              state.upstream_remote && state.upstream_remote !== '.'
                ? state.upstream_remote
                : state.remote,
            source_branch: state.branch,
            target_branch:
              scope.base &&
              scope.baseBranch === state.branch &&
              state.compare_refs.includes(scope.base)
                ? hostedTarget(scope.base, state.remotes)
                : undefined,
          },
        } satisfies ReviewContext)
      : undefined;
  const hosted = useReviewStatus(context);
  const decision = gitDecision({
    state: verified ? state : undefined,
    staged,
    unstaged,
    messageReady: !!current.draft.text.trim() && !staleDraft && !request.busy,
    running: !!current.running,
    partial: synchronized || partial?.fetched ? undefined : partial?.result,
    review: hosted.data,
    checkingReview: !!context && hosted.isFetching,
  });
  const blocked = !!current.running || !verified || !!state?.has_conflicts;
  const refresh = async () => {
    const result = await checkout.refetch();
    if (!result.error) update({ stale: false });
  };
  const execute = async (label: string, action: () => Promise<void>) => {
    if (current.running) return;
    if (request.busy) request.cancel();
    update({ running: label, error: undefined });
    try {
      await action();
    } catch (reason) {
      update({
        error: reason instanceof Error ? reason.message : String(reason),
        stale:
          reason instanceof GitApiError &&
          ['stale_index', 'branch_changed', 'stale'].includes(reason.code ?? ''),
      });
    } finally {
      await refresh();
      void client.invalidateQueries({
        queryKey: ['gitReview', workspaceTargetKey(target)],
        refetchType: workspaceVisible() ? 'active' : 'none',
      });
      void client.invalidateQueries({ queryKey: ['fileDecorations', workspaceTargetKey(target)] });
      update({ running: undefined });
    }
  };
  const runTree = (action: TreeAction, paths?: string[]) => {
    if (blocked) return;
    void execute(
      { stage: 'Stage', unstage: 'Unstage', discard: 'Discard', deleteUntracked: 'Delete' }[action],
      async () => {
        if (action === 'deleteUntracked') {
          if (paths?.length) await git.deleteUntracked(target, { ...selection, paths });
        } else await git[action](target, { ...selection, ...(paths ? { paths } : { all: true }) });
      },
    );
  };
  const runAction = (action: GitAction) => {
    if (action === 'refresh') {
      void refresh();
      void hosted.refetch({ cancelRefetch: true });
      return;
    }
    if (action === 'branch') {
      setBranchOpen(true);
      return;
    }
    if (action === 'review') {
      if (context) openReview({ ...context, status: hosted.data });
      return;
    }
    if (blocked || !state) return;
    if (action === 'stageAll') {
      runTree('stage');
      return;
    }
    const publishing =
      action === 'publish' || (action === 'commitPush' && (!state.upstream || state.upstream_gone));
    const [remote, destination] = publishing
      ? hasConfiguredRemoteUpstream(state)
        ? [state.upstream_remote, state.upstream_branch || state.branch]
        : [state.remote, state.branch]
      : [state.upstream_remote, state.upstream_branch];
    const push =
      remote && destination
        ? { remote, destination_branch: destination, set_upstream: publishing }
        : undefined;
    const run = () =>
      void execute(gitActionLabels[action], async () => {
        if (action === 'commit' || action === 'commitPush') {
          if (action === 'commitPush' && !push) return;
          const result = await git.commit(target, {
            ...selection,
            message: current.draft.text,
            expected_branch: state.branch,
            expected_index_hash: state.index_hash,
            ...(action === 'commitPush' ? { push: true, ...push } : {}),
          });
          if (result.committed)
            update({
              draft: { text: '' },
              ...(result.push_succeeded !== undefined && {
                partial: result.push_succeeded ? undefined : { branch: state.branch, result },
              }),
            });
        } else if (action === 'fetch') {
          await git.fetch(target, {
            ...selection,
            remote:
              state.upstream_remote && state.upstream_remote !== '.'
                ? state.upstream_remote
                : state.remote,
          });
          if (partial) update({ partial: { ...partial, fetched: true } });
        } else if (action === 'pull') await git.pull(target, selection);
        else if (push && (action === 'push' || action === 'publish' || action === 'force')) {
          await git.push(target, {
            ...selection,
            ...push,
            ...(action === 'force'
              ? { force_with_lease: true, expected_upstream_oid: state.upstream_oid }
              : {}),
          });
          update({ partial: undefined });
        }
      });
    if ((publishing || action === 'force') && push) {
      setConfirmation({
        action,
        execute: run,
        branch: state.branch,
        destination: `${state.branch} → ${remote}/${destination}`,
        sending:
          action === 'commitPush'
            ? 'Commit staged changes and publish the resulting branch.'
            : undefined,
      });
    } else run();
  };
  const generate = () => {
    if (!state || blocked) return;
    void request.run(
      (signal) =>
        git.draftCommit(target, { ...selection, expected_index_hash: state.index_hash }, signal),
      (result) => update({ draft: { text: result.message, hash: result.index_hash } }),
    );
  };
  return (
    <CheckoutIdentity
      {...props}
      onRefresh={() => runAction('refresh')}
      header={
        state && (
          <>
            <BranchPicker
              state={state}
              open={branchOpen}
              onOpen={setBranchOpen}
              disabled={blocked}
              checkout={(branch, create) => {
                setBranchOpen(false);
                void execute(create ? 'Create branch' : 'Switch branch', async () => {
                  await git.checkout(target, { ...selection, branch, create });
                  setScope({});
                });
              }}
            />
            <span className="sf-git-tree-spacer" />
          </>
        )
      }
      actions={
        state && (
          <div className="sf-git-actions-zone">
            <div className="sf-git-tracking">
              {state.upstream ? (
                <>
                  {state.upstream}{' '}
                  <span>
                    {state.upstream_gone
                      ? state.upstream_remote && state.upstream_remote !== '.'
                        ? 'deleted on remote'
                        : 'upstream deleted'
                      : state.upstream_unknown
                        ? 'tracking unknown'
                        : `↑${state.ahead} ↓${state.behind}`}
                  </span>
                </>
              ) : (
                'No upstream'
              )}
            </div>
            {staged > 0 && (
              <CommitComposer
                draft={current.draft}
                stale={staleDraft}
                busy={request.busy}
                disabled={!!current.running}
                error={request.error}
                onEdit={(text) => {
                  request.cancel();
                  update({ draft: { ...current.draft, text } });
                }}
                generate={generate}
                stop={request.cancel}
                keep={() => {
                  request.cancel();
                  update({ draft: { ...current.draft, hash: state.index_hash } });
                }}
              />
            )}
            <ChangesToolbar
              {...decision}
              running={current.running}
              checkingReview={!!context && hosted.isFetching}
              status={hosted.data}
              context={hosted.data?.target_branch}
              onAction={runAction}
              confirmation={confirmation}
              cancel={() => setConfirmation(undefined)}
              confirm={() => {
                const action = confirmation?.action;
                const allowed =
                  !!action &&
                  ((action === decision.primary && !decision.disabled) ||
                    decision.alternatives.includes(action));
                if (!blocked && allowed && confirmation?.branch === state.branch)
                  confirmation.execute();
                else if (confirmation)
                  update({ error: 'The checkout changed. Choose the Git action again.' });
                setConfirmation(undefined);
              }}
            >
              {decision.notice && (
                <div role="status" className="sf-git-notice">
                  {decision.notice}
                  {state.has_conflicts && (
                    <ul>
                      {state.conflict_files.map((path) => (
                        <li key={path}>{path}</li>
                      ))}
                    </ul>
                  )}
                </div>
              )}
              {partial && !synchronized && (
                <div role="alert" className="sf-git-error">
                  Committed locally ({partial.result.short_oid}). Push failed:{' '}
                  {partial.result.push_error}
                </div>
              )}
              {current.error && (
                <div role="alert" className="sf-git-error">
                  {current.error}
                </div>
              )}
              {(hosted.error || hosted.data?.lookup_status === 'error') && (
                <div role="alert" className="sf-git-error">
                  {hosted.error?.message ??
                    hosted.data?.lookup_error ??
                    'Hosted review lookup failed.'}
                  {decision.primary !== 'refresh' && (
                    <>
                      {' '}
                      <Button size="small" onClick={() => hosted.refetch({ cancelRefetch: true })}>
                        Recheck review
                      </Button>
                    </>
                  )}
                </div>
              )}
              {state.history_error && (
                <div role="alert" className="sf-git-error">
                  {state.history_error}
                </div>
              )}
            </ChangesToolbar>
          </div>
        )
      }
    >
      {state && (
        <ScopeControls
          scope={{ ...scope, commit: review.diffCommit ?? scope.commit }}
          base={scopedBase}
          refs={state.compare_refs}
          commits={data.recent_commits ?? []}
          change={setFileScope}
          search={search}
          setSearch={(search) => setScope({ ...scope, search })}
        />
      )}
      <ChangesTree
        key={state?.branch ?? ''}
        data={data}
        selected={review.diffSelection}
        search={search}
        uncommitted={!!scope.uncommitted}
        commit={review.diffCommit ?? scope.commit}
        registeredBase={registeredBase}
        open={open}
        onShowInFiles={onShowInFiles}
        mutations={{
          stagePrimary: decision.primary === 'stageAll',
          disabled: blocked,
          run: runTree,
        }}
      />
    </CheckoutIdentity>
  );
}
