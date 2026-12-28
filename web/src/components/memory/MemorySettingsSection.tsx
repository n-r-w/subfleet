import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { Button } from 'antd';
import { useEffect, useRef, useState } from 'react';
import { rebuildMemoryIndex } from '../../api/client';
import type { WebMemoryProviderStatus, WebMemoryStatusResponse } from '../../api/types';
import { memoryKey, memoryStatusOptions } from '../../state/memoryQueries';
import { formatDuration } from '../../utils/time';
import './memory-settings.css';

/** Labels distinguish interactive retrieval from agent-only reranking. */
const modes = {
  disabled: 'Disabled in config',
  full_text: 'Full-text',
  hybrid: 'Hybrid',
  full_text_fallback: 'Full-text fallback',
};

/** Explanatory tooltip for the optional reranker row. */
const rerankerTitle =
  'Used to rerank agent memory recall results; interactive search skips reranking to stay fast.';

/** Stable labels and units for provider and index rows. */
const providerNotConfigured = 'Not configured';
const providerUnavailableSuffix = ' · Unavailable';
const indexChunksUnit = 'chunks';
const indexRebuildPrefix = 'Rebuilding ';
const indexRebuildUnit = ' chats';
const indexPendingUnit = ' to embed';
const indexEtaPrefix = '~';
const indexEtaSuffix = ' left';
const indexUpToDate = 'Up to date';
const indexStorageErrorStatus = 'Check storage error';

/** Formats non-negative integer counts with locale-independent thousands separators. */
function formatCount(count: number): string {
  return String(Math.trunc(count)).replace(/\B(?=(\d{3})+(?!\d))/g, ',');
}

/** Formats a positive backend ETA estimate through the shared Workbench duration formatter. */
function formatETA(seconds?: number): string | undefined {
  if (seconds === undefined || seconds <= 0) return undefined;
  const formatted = formatDuration(seconds * 1000);
  return formatted ? `${indexEtaPrefix}${formatted}${indexEtaSuffix}` : undefined;
}

/** Builds line two of the Index row across rebuild, embedding backlog, storage error, and idle states. */
function formatIndexStatus(index?: WebMemoryStatusResponse['index']): string {
  if (!index) return indexUpToDate;
  if (index.rebuilding) {
    const rebuildEta = formatETA(index.rebuild_eta_seconds);
    return `${indexRebuildPrefix}${formatCount(index.rebuild_done ?? 0)} / ${formatCount(index.rebuild_total ?? 0)}${indexRebuildUnit}${rebuildEta ? ` · ${rebuildEta}` : ''}`;
  }
  if (index.embeddings_pending > 0) {
    const pendingEta = formatETA(index.embeddings_eta_seconds);
    return `${formatCount(index.embeddings_pending)}${indexPendingUnit}${pendingEta ? ` · ${pendingEta}` : ''}`;
  }
  if (index.storage_error) return indexStorageErrorStatus;
  return indexUpToDate;
}

/** Row inputs for one memory provider's configuration and diagnostic state. */
interface ProviderProps {
  /** Visible row heading shown in the left `<dt>` column. */
  label: string;
  /** Optional tooltip explaining where the provider is applied. */
  labelTitle?: string;
  /** Current provider health, model name, and error from status diagnostics. */
  provider?: WebMemoryProviderStatus;
}

/** Shows one provider's complete diagnostic independently of its peers. */
function Provider({ label, labelTitle, provider }: ProviderProps) {
  return (
    <div>
      <dt title={labelTitle}>{label}</dt>
      <dd>
        {provider?.model ?? providerNotConfigured}
        {provider?.status === 'unavailable' && providerUnavailableSuffix}
      </dd>
      {provider?.error && <dd className="sf-memory-error">{provider.error}</dd>}
    </div>
  );
}

/** Diagnostics and confirmed rebuild controls; mounted only with Settings open. */
export default function MemorySettingsSection() {
  const query = useQuery(memoryStatusOptions());
  const client = useQueryClient();
  const [confirm, setConfirm] = useState(false);
  const cancel = useRef<HTMLButtonElement>(null);
  const trigger = useRef<HTMLButtonElement>(null);
  const rebuild = useMutation({
    mutationFn: () => rebuildMemoryIndex(),
    onSuccess: () => {
      setConfirm(false);
      void client.invalidateQueries({ queryKey: memoryKey });
    },
  });
  useEffect(() => {
    if (!confirm) return;
    cancel.current?.focus();
    cancel.current?.scrollIntoView?.({ block: 'nearest' });
  }, [confirm]);
  // Do not show cached provider health while the status for this opening is still loading.
  const status = query.isFetching && !query.isFetchedAfterMount ? undefined : query.data;
  const loading = status === undefined && !query.error;
  const index = status?.index;
  // Keep Index to two stable lines across rebuild, embedding catch-up, error, and idle states.
  const indexStatus = formatIndexStatus(index);
  const indexActive = Boolean(index?.rebuilding || (index && index.embeddings_pending > 0));
  return (
    <section className="sf-memory-settings" aria-label="Memory & Search">
      <div className="sf-memory-head">
        <h3>Memory &amp; Search</h3>
        {(loading || status?.enabled) && (
          <Button
            ref={trigger}
            size="small"
            disabled={loading || index?.rebuilding || confirm}
            onClick={() => setConfirm(true)}
          >
            Rebuild index
          </Button>
        )}
      </div>
      {query.error && (
        <p role="alert" className="sf-memory-error">
          {query.error.message}
        </p>
      )}
      {status?.enabled === false && <p>{modes.disabled}</p>}
      {loading && (
        <dl aria-busy="true">
          <div>
            <dt>Interactive search</dt>
            <dd>
              <span className="sf-memory-skeleton sf-memory-skeleton-sm" />
            </dd>
          </div>
          <div>
            <dt>Embeddings</dt>
            <dd>
              <span className="sf-memory-skeleton sf-memory-skeleton-md" />
            </dd>
          </div>
          <div>
            <dt title={rerankerTitle}>Reranker</dt>
            <dd>
              <span className="sf-memory-skeleton sf-memory-skeleton-lg" />
            </dd>
          </div>
          <div>
            <dt>Index</dt>
            <dd>
              <span className="sf-memory-skeleton sf-memory-skeleton-md" />
              <span className="sf-memory-index-status">
                <span className="sf-memory-skeleton sf-memory-skeleton-sm" />
              </span>
            </dd>
          </div>
        </dl>
      )}
      {status?.enabled && (
        <>
          {confirm && (
            <fieldset className="sf-memory-confirm" aria-label="Confirm index rebuild">
              <p>Rebuild the search index from saved history? Saved chats will not change.</p>
              <div>
                <Button
                  ref={cancel}
                  size="small"
                  disabled={rebuild.isPending}
                  onClick={() => {
                    setConfirm(false);
                    rebuild.reset();
                    requestAnimationFrame(() => trigger.current?.focus());
                  }}
                >
                  Cancel
                </Button>
                <Button
                  type="primary"
                  size="small"
                  disabled={rebuild.isPending}
                  onClick={() => rebuild.mutate()}
                >
                  Rebuild
                </Button>
              </div>
            </fieldset>
          )}
          <dl>
            <div>
              <dt>Interactive search</dt>
              <dd>{modes[status.interactive_mode ?? 'full_text']}</dd>
            </div>
            <Provider label="Embeddings" provider={status.embeddings} />
            <Provider label="Reranker" labelTitle={rerankerTitle} provider={status.reranker} />
            {index && (
              <div>
                <dt>Index</dt>
                <dd>
                  {formatCount(index.chunks_total)} {indexChunksUnit}
                  <span
                    className="sf-memory-index-status"
                    data-active={indexActive ? 'true' : undefined}
                    role={index.rebuilding ? 'status' : undefined}
                    title={indexStatus}
                  >
                    {indexStatus}
                  </span>
                </dd>
              </div>
            )}
          </dl>
          {index?.storage_error && (
            <p className="sf-memory-error" role="alert">
              {index.storage_error}
            </p>
          )}
          {rebuild.error && (
            <p className="sf-memory-error" role="alert">
              {rebuild.error.message}
            </p>
          )}
        </>
      )}
    </section>
  );
}
