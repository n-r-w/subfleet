import { CopyOutlined, ExportOutlined, StopOutlined } from '@ant-design/icons';
import { Button, Checkbox, Input, Select, Spin } from 'antd';
import { useId, useLayoutEffect, useRef, useState } from 'react';
import { type GitSchemas, git } from '../../api/git';
import { copyText } from '../../utils/clipboard';
import { pickerAlign, useSearchListHeight } from '../ui/popupAlign';
import { ReadStatus } from '../ui/ReadIssue';
import { IconButton, ViewHeader } from '../ui/ViewHeader';
import {
  canonicalReviewPair,
  emptyReviewDraft,
  type ReviewContext,
  type ReviewDraft,
  reviewKind,
  reviewLabel,
  reviewPairKey,
  reviewReference,
  useReviewStatus,
} from './reviewPair';
import { useDraftRequest } from './useDraftRequest';
import { WritingIcon } from './WritingIcon';
import './git-review.css';

/** Review returned by hosted creation or lookup. */
type HostedReview = GitSchemas['WebGitHostedReview'];

/** Hosted review form for committed source-to-target changes. */
export default function HostedReviewView({
  context,
  drafts,
  updateDraft,
  close,
  onClose,
  onPairChange,
}: {
  /** Returns directly to the owning workspace. */ onClose?: () => void;
  /** Persists the requested branch locator on the current visit. */ onPairChange?: (
    pair: ReviewContext['pair'],
  ) => void;
  /** Initial checkout and branch pair. */ context: ReviewContext;
  /** Drafts survive closing the form and switching checkouts. */ drafts: ReadonlyMap<
    string,
    ReviewDraft
  >;
  /** Merges edits and asynchronous results into the latest shell-owned draft. */
  updateDraft: (key: string, update: (previous?: ReviewDraft) => ReviewDraft) => void;
  /** Dismisses the hosted review. */ close: () => void;
}) {
  const listHeight = useSearchListHeight();
  const sourceId = useId();
  const targetId = useId();
  const [pair, setPair] = useState(context.pair);
  const locator = JSON.stringify(context.pair);
  const [currentLocator, setCurrentLocator] = useState(locator);
  if (currentLocator !== locator) {
    setCurrentLocator(locator);
    setPair(context.pair);
  }
  const query = useReviewStatus(context, pair);
  const status = query.data;
  const canonical = status && canonicalReviewPair(pair, status);
  const identity = canonical && status ? reviewPairKey(canonical, status) : undefined;
  const activeIdentity = useRef(identity);
  useLayoutEffect(() => {
    activeIdentity.current = identity;
  }, [identity]);
  const request = useDraftRequest(identity ?? '');
  const [copied, setCopied] = useState<string>();
  const authoritativeLookup =
    status?.lookup_status === 'found' || status?.lookup_status === 'not_found'
      ? query.dataUpdatedAt
      : undefined;
  const [receipt, setReceipt] = useState<{
    /** Canonical pair that produced the receipt. */ pair?: string;
    /** Definitive lookup timestamp captured alongside the receipt. */ lookup?: number;
    /** Newly created review shown until a fresh definitive lookup replaces it. */
    review?: HostedReview;
  }>({ pair: identity, lookup: authoritativeLookup });
  // Only a new definitive lookup or a different pair supersedes this form's receipt.
  if (
    receipt.pair !== identity ||
    (authoritativeLookup && authoritativeLookup !== receipt.lookup)
  ) {
    setReceipt({ pair: identity, lookup: authoritativeLookup });
  }
  const draft = (identity && drafts.get(identity)) || emptyReviewDraft;
  const save = (patch: Partial<ReviewDraft>) => {
    if (identity)
      updateDraft(identity, (previous) => ({ ...(previous ?? emptyReviewDraft), ...patch }));
  };
  const modify = (next: Partial<ReviewDraft>) => {
    request.cancel();
    save(next);
  };
  const kind = reviewKind(status?.provider ?? context.status?.provider);
  const createdReview = receipt.pair === identity ? receipt.review : undefined;
  const existing = createdReview ?? status?.existing;
  const cliReady = status?.cli_status === 'ready';
  const submitReady =
    cliReady &&
    status.lookup_status === 'not_found' &&
    status.source_published &&
    !status.source_ahead &&
    !status.source_behind &&
    status.commit_count > 0;
  const initial = context.status;
  const source = status?.source_branch ?? pair.source_branch;
  const target = status?.target_branch ?? pair.target_branch ?? initial?.target_branch;
  const sources = [
    ...new Set([source, ...(status?.source_branches ?? initial?.source_branches ?? [])]),
  ];
  const targets = [
    ...new Set([
      ...(target ? [target] : []),
      ...(status?.target_branches ?? initial?.target_branches ?? []),
    ]),
  ];
  const canSubmit =
    !!canonical &&
    submitReady &&
    !query.isError &&
    !query.isFetching &&
    !draft.submitting &&
    !draft.needsRecheck &&
    !request.busy &&
    !!draft.title.trim();
  const select = (next: typeof pair) => {
    request.cancel();
    setCopied(undefined);
    setPair(next);
    onPairChange?.(next);
  };
  const submit = async () => {
    if (!canSubmit || !canonical) return;
    save({ submitting: true });
    try {
      const result = await git.createReview(context.target, {
        ...canonical,
        title: draft.title,
        description: draft.description,
        draft: draft.draft,
      });
      save({ submitting: false });
      // Ignore late receipts after switching the form to another host or branch pair.
      if (activeIdentity.current === identity) {
        setReceipt((current) =>
          current.pair === identity ? { ...current, review: result.review } : current,
        );
        void query.refetch();
      }
    } catch (reason) {
      save({
        submitting: false,
        needsRecheck: true,
        submitError: reason instanceof Error ? reason.message : String(reason),
      });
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
  const diagnostic = status?.cli_reason;
  const cliPrefix = status?.cli_name ? `${status.cli_name}:` : undefined;
  const normalizedDiagnostic = diagnostic?.trimStart().toLowerCase();
  const showCLIPrefix =
    cliPrefix &&
    !cliReady &&
    !normalizedDiagnostic?.startsWith(cliPrefix) &&
    !normalizedDiagnostic?.startsWith(`run ${cliPrefix}`);
  const generateLabel = request.busy ? 'Stop generation' : 'Generate title and description';
  const createLabel = `Create ${draft.draft ? 'draft ' : ''}${kind}`;
  const canGenerate =
    !!status?.commit_count &&
    (!status.source_published || (!status.source_ahead && !status.source_behind));
  const existingRef = existing
    ? reviewReference((status ?? initial)?.provider, existing.number)
    : undefined;
  const headingLabel =
    existingRef ??
    reviewLabel({
      ...(status ?? initial),
      existing: undefined,
    });
  const mergedExisting = existing?.state === 'merged';
  const existingLabel = existing ? reviewLabel({ ...(status ?? initial), existing }) : '';
  return (
    <section className="sf-hosted-review" aria-label="Hosted review">
      <ViewHeader
        className="sf-viewer-header"
        heading={
          <>
            <strong>{headingLabel}</strong>
            <span className="sf-pill" title={source}>
              {source}
            </span>
          </>
        }
        onClose={
          onClose
            ? () => {
                request.cancel();
                onClose();
              }
            : undefined
        }
        onBack={() => {
          request.cancel();
          close();
        }}
      />
      <div className="sf-scroll sf-git-review-body">
        <div className="sf-git-review-branches">
          <label htmlFor={sourceId}>
            Source branch
            <Select
              listHeight={listHeight}
              popupAlign={pickerAlign}
              id={sourceId}
              aria-label="Source branch"
              value={source}
              showSearch
              disabled={draft.submitting}
              options={sources.map((value) => ({ value, label: value }))}
              onChange={(value) => select({ ...pair, source_branch: value })}
            />
          </label>
          <span aria-hidden="true">→</span>
          <label htmlFor={targetId}>
            Target branch
            <Select
              listHeight={listHeight}
              popupAlign={pickerAlign}
              id={targetId}
              aria-label="Target branch"
              value={target}
              showSearch
              disabled={draft.submitting}
              options={targets.map((value) => ({ value, label: value }))}
              onChange={(value) => select({ ...pair, target_branch: value })}
            />
          </label>
        </div>
        {query.error && (
          <div>
            {query.manualError ? (
              <span role="alert">{query.error.message}</span>
            ) : (
              <ReadStatus stale={!!status} />
            )}{' '}
            {!draft.needsRecheck && (
              <Button size="small" loading={query.isFetching} onClick={() => query.refresh()}>
                Recheck open {kind}
              </Button>
            )}
          </div>
        )}
        {!status && !query.error && <Spin />}
        {existing ? (
          <>
            <p>
              {createdReview
                ? `${kind} created.`
                : existing.state === 'merged'
                  ? `${existingRef} is already merged for these branches.`
                  : `An open ${kind} already exists for these branches.`}
            </p>
            <Button
              size="small"
              type={mergedExisting ? 'default' : 'primary'}
              className={mergedExisting ? 'sf-git-merged-link' : undefined}
              icon={mergedExisting ? <ExportOutlined aria-hidden /> : undefined}
              iconPlacement={mergedExisting ? 'end' : undefined}
              href={existing.url}
              target="_blank"
              rel="noopener noreferrer"
              title="Open in browser"
            >
              {mergedExisting ? (
                <span className="sf-link-text">{existingLabel}</span>
              ) : (
                existingLabel
              )}
            </Button>
          </>
        ) : status?.same_branch ? (
          <p>Choose a different target.</p>
        ) : (
          (status || query.error) && (
            <>
              <p>Published changes only. Local edits are excluded.</p>
              <Button
                size="small"
                aria-label={generateLabel}
                icon={request.busy ? <StopOutlined aria-hidden /> : <WritingIcon />}
                disabled={!!draft.submitting || (!request.busy && (!canGenerate || !canonical))}
                onClick={() =>
                  request.busy
                    ? request.cancel()
                    : canonical &&
                      request.run(
                        (signal) => git.draftReview(context.target, canonical, signal),
                        ({ title, description }) => save({ title, description }),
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
                  disabled={!draft.title}
                  onClick={() => copy('title')}
                />
              </div>
              <Input.TextArea
                aria-label="Title"
                placeholder="Title"
                autoSize={{ minRows: 2, maxRows: 5 }}
                disabled={!identity}
                value={draft.title}
                onChange={(event) => modify({ title: event.target.value })}
              />
              <div className="sf-git-review-field">
                <span>Description</span>
                <IconButton
                  label="Copy description"
                  icon={<CopyOutlined />}
                  disabled={!draft.description}
                  onClick={() => copy('description')}
                />
              </div>
              <Input.TextArea
                aria-label="Description"
                placeholder="Description"
                autoSize={{ minRows: 8, maxRows: 16 }}
                disabled={!identity}
                value={draft.description}
                onChange={(event) => modify({ description: event.target.value })}
              />
              {copied && <span role="status">{copied}</span>}
              {request.error && <div role="alert">{request.error}</div>}
              {draft.needsRecheck && (
                <div role="alert">
                  {draft.submitError}{' '}
                  <Button
                    size="small"
                    aria-label={`Recheck open ${kind}`}
                    disabled={query.isFetching}
                    className="sf-stable-loading"
                    loading={query.isFetching}
                    onClick={async () => {
                      const result = await query.refresh();
                      if (!result.error && result.data?.lookup_status === 'not_found')
                        save({ needsRecheck: false, submitError: undefined });
                    }}
                  >
                    <span>Recheck open {kind}</span>
                  </Button>
                </div>
              )}
              {submitReady ? (
                <div className="sf-git-review-footer">
                  <Checkbox
                    checked={draft.draft}
                    disabled={draft.submitting}
                    onChange={(event) => modify({ draft: event.target.checked })}
                  >
                    Draft
                  </Checkbox>
                  <Button
                    size="small"
                    aria-label={createLabel}
                    type="primary"
                    className="sf-stable-loading"
                    loading={draft.submitting}
                    disabled={!canSubmit}
                    onClick={submit}
                  >
                    {createLabel}
                  </Button>
                </div>
              ) : (
                status && (
                  <div className="sf-git-review-warning" role="status">
                    {showCLIPrefix && <strong>{cliPrefix} </strong>}
                    {diagnostic ??
                      (status.cli_status === 'no_remote'
                        ? 'No Git remote is configured for this review.'
                        : status.cli_status === 'unsupported_host'
                          ? 'This Git host is not supported.'
                          : cliReady
                            ? 'Publish and synchronize the source branch before creating a review.'
                            : 'Hosted submission is unavailable.')}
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
