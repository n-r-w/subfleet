import { CopyOutlined, StopOutlined } from '@ant-design/icons';
import { Button, Checkbox, Input, Select, Spin } from 'antd';
import { useId, useState } from 'react';
import { type GitSchemas, git } from '../../api/git';
import { copyText } from '../../utils/clipboard';
import { IconButton, ViewHeader } from '../ui/ViewHeader';
import {
  type ReviewContext,
  type ReviewDraft,
  reviewKind,
  reviewLabel,
  useReviewStatus,
} from './reviewPair';
import { useDraftRequest } from './useDraftRequest';
import { WritingIcon } from './WritingIcon';
import './git-review.css';

/** An empty, unsaved review for a new pair. */
const empty: ReviewDraft = { title: '', description: '', draft: false };

/** Hosted review form for committed source-to-target changes. */
export default function GitReviewDrawer({
  context,
  drafts,
  close,
}: {
  /** Initial checkout and branch pair. */ context: ReviewContext;
  /** Drafts survive closing the drawer and switching checkouts. */ drafts: Map<
    string,
    ReviewDraft
  >;
  /** Dismisses the hosted drawer. */ close: () => void;
}) {
  const sourceId = useId();
  const targetId = useId();
  const [pair, setPair] = useState(context.pair);
  const query = useReviewStatus(context, pair);
  const status = query.data;
  const identity = JSON.stringify([
    pair.root,
    status?.repo ?? context.status?.repo,
    status?.provider ?? context.status?.provider,
    pair.source_branch,
    pair.target_branch,
  ]);
  const request = useDraftRequest(identity);
  const [edit, setEdit] = useState<{ key: string; draft: ReviewDraft }>();
  const [copied, setCopied] = useState<string>();
  const [submission, setSubmission] = useState<{
    key: string;
    busy?: boolean;
    created?: GitSchemas['WebGitHostedReview'];
  }>();
  const current = submission?.key === identity ? submission : undefined;
  const draft = edit?.key === identity ? edit.draft : (drafts.get(identity) ?? empty);
  const save = (next: ReviewDraft) => {
    drafts.set(identity, next);
    setEdit({ key: identity, draft: next });
  };
  const modify = (next: Partial<ReviewDraft>) => {
    request.cancel();
    save({ ...draft, ...next });
  };
  const kind = reviewKind(status?.provider ?? context.status?.provider);
  const existing = current?.created ?? status?.existing;
  const cliReady = status?.cli_status === 'ready';
  const submitReady =
    cliReady &&
    status.lookup_status === 'not_found' &&
    status.source_published &&
    !status.source_ahead &&
    !status.source_behind &&
    status.commit_count > 0;
  const initial = context.status;
  const sources = [
    ...new Set([
      pair.source_branch,
      ...(status?.source_branches ?? initial?.source_branches ?? []),
    ]),
  ];
  const targets = [
    ...new Set([
      pair.target_branch,
      ...(status?.target_branches ?? initial?.target_branches ?? []),
    ]),
  ];
  const select = (next: typeof pair) => {
    request.cancel();
    setCopied(undefined);
    setPair(next);
  };
  const submit = async () => {
    setSubmission({ key: identity, busy: true });
    try {
      const result = await git.createReview(context.task, {
        ...pair,
        title: draft.title,
        description: draft.description,
        draft: draft.draft,
      });
      setSubmission({ key: identity, created: result.review });
      void query.refetch();
    } catch (reason) {
      setSubmission(undefined);
      save({ ...draft, blockedReason: reason instanceof Error ? reason.message : String(reason) });
    }
  };
  const copy = async (field: 'title' | 'description') => {
    try {
      await copyText(draft[field]);
      setCopied(`${field}: Copied`);
    } catch (reason) {
      setCopied(reason instanceof Error ? reason.message : String(reason));
    }
  };
  const diagnostic =
    status?.cli_reason ?? (status?.lookup_status === 'error' ? status.lookup_error : undefined);
  const generateLabel = request.busy ? 'Stop generation' : 'Generate title and description';
  const createLabel = `Create ${draft.draft ? 'draft ' : ''}${kind}`;
  const canGenerate =
    !!status?.commit_count &&
    (!status.source_published || (!status.source_ahead && !status.source_behind));
  return (
    <section className="sf-git-review-drawer" aria-label="Hosted review">
      <ViewHeader
        className="sf-viewer-header"
        heading={
          <>
            <strong>
              {reviewLabel({
                ...(status ?? initial),
                existing: undefined,
              })}
            </strong>
            <span className="sf-pill">{pair.source_branch}</span>
          </>
        }
        onClose={() => {
          request.cancel();
          close();
        }}
      />
      <div className="sf-scroll sf-git-review-body">
        <div className="sf-git-review-branches">
          <label htmlFor={sourceId}>
            Source branch
            <Select
              id={sourceId}
              aria-label="Source branch"
              value={pair.source_branch}
              showSearch
              disabled={current?.busy}
              options={sources.map((value) => ({ value, label: value }))}
              onChange={(value) => select({ ...pair, source_branch: value })}
            />
          </label>
          <span aria-hidden="true">→</span>
          <label htmlFor={targetId}>
            Target branch
            <Select
              id={targetId}
              aria-label="Target branch"
              value={pair.target_branch}
              showSearch
              disabled={current?.busy}
              options={targets.map((value) => ({ value, label: value }))}
              onChange={(value) => select({ ...pair, target_branch: value })}
            />
          </label>
        </div>
        {query.error && (
          <div role="alert">
            {query.error.message}{' '}
            <Button size="small" onClick={() => query.refetch()}>
              Recheck open {kind}
            </Button>
          </div>
        )}
        {!status && !query.error && <Spin />}
        {existing ? (
          <>
            <p>
              {current?.created
                ? `${kind} created.`
                : `An open ${kind} already exists for these branches.`}
            </p>
            <Button
              type="primary"
              href={existing.url}
              target="_blank"
              rel="noopener noreferrer"
              title="Open in browser"
            >
              {reviewLabel({
                ...(status ?? initial),
                existing,
              })}
            </Button>
          </>
        ) : status?.same_branch ? (
          <p>Choose a different target.</p>
        ) : (
          (status || query.error) && (
            <>
              <p>Published changes only. Local edits are excluded.</p>
              <Button
                aria-label={generateLabel}
                icon={request.busy ? <StopOutlined aria-hidden /> : <WritingIcon />}
                disabled={!!current?.busy || (!request.busy && !canGenerate)}
                onClick={() =>
                  request.busy
                    ? request.cancel()
                    : request.run(
                        (signal) => git.draftReview(context.task, pair, signal),
                        ({ title, description }) => save({ ...draft, title, description }),
                      )
                }
              >
                {generateLabel}
              </Button>
              <div className="sf-git-review-field">
                <span>Title</span>
                <IconButton
                  label="Copy title"
                  icon={<CopyOutlined />}
                  onClick={() => copy('title')}
                />
              </div>
              <Input.TextArea
                aria-label="Title"
                autoSize={{ minRows: 2, maxRows: 5 }}
                disabled={current?.busy}
                value={draft.title}
                onChange={(event) => modify({ title: event.target.value })}
              />
              <div className="sf-git-review-field">
                <span>Description</span>
                <IconButton
                  label="Copy description"
                  icon={<CopyOutlined />}
                  onClick={() => copy('description')}
                />
              </div>
              <Input.TextArea
                aria-label="Description"
                autoSize={{ minRows: 8, maxRows: 16 }}
                disabled={current?.busy}
                value={draft.description}
                onChange={(event) => modify({ description: event.target.value })}
              />
              {copied && <span role="status">{copied}</span>}
              {request.error && <div role="alert">{request.error}</div>}
              {draft.blockedReason && (
                <div role="alert">
                  {draft.blockedReason}{' '}
                  <Button
                    size="small"
                    loading={query.isFetching}
                    onClick={async () => {
                      const result = await query.refetch();
                      if (!result.error && result.data?.lookup_status === 'not_found')
                        save({ ...(drafts.get(identity) ?? draft), blockedReason: undefined });
                    }}
                  >
                    Recheck open {kind}
                  </Button>
                </div>
              )}
              {submitReady ? (
                <div className="sf-git-review-footer">
                  <Checkbox
                    checked={draft.draft}
                    disabled={current?.busy}
                    onChange={(event) => modify({ draft: event.target.checked })}
                  >
                    Draft
                  </Checkbox>
                  <Button
                    aria-label={createLabel}
                    type="primary"
                    loading={current?.busy}
                    disabled={
                      !draft.title.trim() ||
                      request.busy ||
                      !!draft.blockedReason ||
                      query.isFetching
                    }
                    onClick={submit}
                  >
                    {createLabel}
                  </Button>
                </div>
              ) : (
                status && (
                  <div className="sf-git-review-warning" role="status">
                    {status.cli_name && !cliReady && <strong>{status.cli_name}: </strong>}
                    {diagnostic ??
                      (status.cli_status === 'no_remote'
                        ? 'No Git remote is configured for this review.'
                        : status.cli_status === 'unsupported_host'
                          ? 'This Git host is not supported.'
                          : cliReady
                            ? 'Publish and synchronize the source branch before creating a review.'
                            : 'Hosted submission is unavailable.')}
                    {status.lookup_status === 'error' && !draft.blockedReason && (
                      <Button size="small" onClick={() => query.refetch()}>
                        Recheck open {kind}
                      </Button>
                    )}
                  </div>
                )
              )}
            </>
          )
        )}
      </div>
    </section>
  );
}
