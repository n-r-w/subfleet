import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { Button } from 'antd';
import { useEffect, useRef, useState } from 'react';
import { rebuildMemoryIndex } from '../../api/client';
import type { WebMemoryProviderStatus } from '../../api/types';
import { memoryKey, memoryStatusOptions } from '../../state/memoryQueries';
import './memory-settings.css';

/** Labels distinguish interactive retrieval from agent-only reranking. */
const modes = {
  disabled: 'Disabled in config',
  full_text: 'Full-text',
  hybrid: 'Hybrid',
  full_text_fallback: 'Full-text fallback',
};

/** Shows one provider's complete diagnostic independently of its peers. */
function Provider({ label, provider }: { label: string; provider?: WebMemoryProviderStatus }) {
  return (
    <div>
      <dt>{label}</dt>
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
  return (
    <section className="sf-memory-settings" aria-label="Memory & Search">
      <h3>Memory &amp; Search</h3>
      {query.error && (
        <p role="alert" className="sf-memory-error">
          {query.error.message}
        </p>
      )}
      {status?.enabled === false && <p>{modes.disabled}</p>}
      {status?.enabled && (
        <>
          <dl>
            <div>
              <dt>Interactive search</dt>
              <dd>{modes[status.interactive_mode ?? 'full_text']}</dd>
            </div>
            <Provider label="Embeddings" provider={status.embeddings} />
            <Provider label="Reranker (agent recall)" provider={status.reranker} />
            {index && (
              <div>
                <dt>Index</dt>
                <dd>
                  {index.chunks_total} indexed chunks ·{' '}
                  <span className="sf-memory-pending">
                    {index.embeddings_pending} embeddings pending
                  </span>
                </dd>
              </div>
            )}
          </dl>
          {index?.rebuilding && (
            <p role="status">
              Rebuilding… {index.rebuild_done ?? 0} / {index.rebuild_total ?? 0} conversations
            </p>
          )}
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
          <Button
            ref={trigger}
            size="small"
            disabled={index?.rebuilding || confirm}
            onClick={() => setConfirm(true)}
          >
            Rebuild index
          </Button>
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
        </>
      )}
    </section>
  );
}
