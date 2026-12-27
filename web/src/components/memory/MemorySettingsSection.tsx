import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { Button } from 'antd';
import { useEffect, useRef, useState } from 'react';
import { rebuildMemoryIndex } from '../../api/client';
import type { WebMemoryProviderStatus } from '../../api/types';
import { memoryKey, memoryStatusOptions } from '../../state/memoryQueries';
import { formatDuration } from '../../utils/time';
import './memory-settings.css';

/** Formats a positive backend ETA estimate through the shared Workbench duration formatter. */
function formatETA(seconds?: number): string | undefined {
  if (seconds === undefined || seconds <= 0) return undefined;
  const formatted = formatDuration(seconds * 1000);
  return formatted ? `~${formatted} left` : undefined;
}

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

/** Fixed status copy shown on line two of Index when no background work is running. */
const indexUpToDate = 'Up to date';

/** Shows one provider's complete diagnostic independently of its peers. */
function Provider({
  label,
  labelTitle,
  provider,
}: {
  label: string;
  labelTitle?: string;
  provider?: WebMemoryProviderStatus;
}) {
  return (
    <div>
      <dt title={labelTitle}>{label}</dt>
      <dd>
        {provider?.model ?? 'Not configured'}
        {provider?.status === 'unavailable' && ' · Unavailable'}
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
  const index = status?.index;
  const pendingEta = !index?.rebuilding ? formatETA(index?.embeddings_eta_seconds) : undefined;
  const rebuildEta = index?.rebuilding ? formatETA(index?.rebuild_eta_seconds) : undefined;
  // Keep Index to two stable lines across rebuild, embedding catch-up, and idle states.
  const indexStatus = index?.rebuilding
    ? `Rebuilding ${index.rebuild_done ?? 0} / ${index.rebuild_total ?? 0}${rebuildEta ? ` · ${rebuildEta}` : ''}`
    : index && index.embeddings_pending > 0
      ? `${index.embeddings_pending} pending${pendingEta ? ` · ${pendingEta}` : ''}`
      : indexUpToDate;
  const indexActive = Boolean(index?.rebuilding || (index && index.embeddings_pending > 0));
  return (
    <section className="sf-memory-settings" aria-label="Memory & Search">
      <div className="sf-memory-head">
        <h3>Memory &amp; Search</h3>
        {status?.enabled && (
          <Button
            ref={trigger}
            size="small"
            disabled={index?.rebuilding || confirm}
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
                  {index.chunks_total} chunks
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
