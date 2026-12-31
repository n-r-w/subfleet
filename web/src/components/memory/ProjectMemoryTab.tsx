import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { Button, Switch } from 'antd';
import { useLayoutEffect, useRef, useState } from 'react';
import { fetchMemoryStatus, updateProjectMemory } from '../../api/client';
import type { WebMemoryStatusResponse } from '../../api/types';
import { memoryKey, memoryStatusOptions } from '../../state/memoryQueries';
import './memory-settings.css';

/** Accessible switch name used across included and excluded states. */
const includeLabel = 'Include this project in session memory';
/** Secondary footer action, matching the other project tabs. */
const closeLabel = 'Close';

/** Returns the configured models that must be disclosed before re-inclusion. */
function configuredModels(status?: WebMemoryStatusResponse) {
  return [status?.embeddings, status?.reranker].flatMap((provider) =>
    provider?.model ? [provider.model] : [],
  );
}

/** Controls project inclusion without modifying or deleting the underlying chats. */
export function ProjectMemoryTab({
  projectKey,
  memoryExcluded,
  onChanged,
  onClose,
}: {
  /** Canonical project identity. */
  projectKey: string;
  /** Policy from the opening project row while diagnostics load. */
  memoryExcluded: boolean;
  /** Refreshes other workspace consumers after committing the policy. */
  onChanged?: () => void;
  /** Dismisses project settings. */
  onClose: () => void;
}) {
  const options = memoryStatusOptions(projectKey);
  const status = useQuery(options);
  const client = useQueryClient();
  const [confirm, setConfirm] = useState<boolean>();
  const toggle = useRef<HTMLButtonElement>(null);
  const cancel = useRef<HTMLButtonElement>(null);
  const data = status.data;
  const loading = data === undefined && !status.error;
  const project = data?.project;
  const excluded = project?.excluded ?? memoryExcluded;
  const providers = configuredModels(data);
  const update = useMutation({
    mutationFn: (next: boolean) => updateProjectMemory(projectKey, { excluded: next }),
    onSuccess: (receipt) => {
      client.setQueryData(
        options.queryKey,
        (prev) =>
          prev?.project && {
            ...prev,
            project: {
              ...prev.project,
              excluded: receipt.excluded,
              indexing_queued: receipt.indexing_queued,
              chunks_count: 0,
            },
          },
      );
      void client.invalidateQueries({ queryKey: memoryKey });
      onChanged?.();
      dismiss();
    },
  });
  const checkInclusion = useMutation({
    mutationFn: () => fetchMemoryStatus({ project_key: projectKey }),
    onSuccess: (fresh) => {
      client.setQueryData(options.queryKey, fresh);
      if (!fresh.enabled || !fresh.project?.excluded) return;
      if (configuredModels(fresh).length) setConfirm(false);
      else update.mutate(false);
    },
  });
  function dismiss() {
    setConfirm(undefined);
    requestAnimationFrame(() => toggle.current?.focus());
  }
  useLayoutEffect(() => {
    if (confirm !== undefined) cancel.current?.focus();
  }, [confirm]);
  return (
    <section role="tabpanel" id="sf-project-memory-panel" aria-labelledby="sf-project-memory-tab">
      <div className="sf-project-slot sf-project-memory">
        {status.error && (
          <p className="sf-memory-error" role="alert">
            {status.error.message}
          </p>
        )}
        {loading && (
          <div aria-busy="true">
            <div className="sf-project-memory-toggle">
              <div className="sf-project-memory-copy">
                <strong>{includeLabel}</strong>
                <p>
                  <span className="sf-memory-skeleton sf-memory-skeleton-wide" />
                </p>
              </div>
              <span className="sf-memory-skeleton sf-memory-skeleton-switch" aria-hidden="true" />
            </div>
            <p className="sf-project-memory-count">
              <span className="sf-memory-skeleton sf-memory-skeleton-lg" />
            </p>
          </div>
        )}
        {data?.enabled === false && <p>Disabled in config</p>}
        {data?.enabled && (
          <>
            <div className="sf-project-memory-toggle">
              <div>
                <strong>{includeLabel}</strong>
                <p>
                  {excluded
                    ? 'Conversations are not indexed, returned in search or recall, or sent to external providers.'
                    : providers.length
                      ? 'Chats and subagents, including archived history, are indexed locally and may be sent to configured providers for search and agent recall.'
                      : 'Chats and subagents, including archived history, are indexed locally for search and agent recall.'}
                </p>
              </div>
              <Switch
                ref={toggle}
                size="small"
                aria-label={includeLabel}
                checked={!excluded}
                onChange={() => {
                  update.reset();
                  if (!excluded || providers.length) setConfirm(!excluded);
                  // A reload can add external providers after the cached status was read.
                  else checkInclusion.mutate();
                }}
                disabled={update.isPending || checkInclusion.isPending || confirm !== undefined}
              />
            </div>
            <p className="sf-project-memory-count" role="status">
              {!excluded && project?.indexing_queued ? 'Indexing queued · ' : ''}
              {excluded ? 0 : (project?.chunks_count ?? 0)} indexed chunks
              {!excluded &&
                project &&
                project.chats_count > 0 &&
                ` · ${project.chats_count} ${project.chats_count === 1 ? 'chat' : 'chats'} (${project.archived_chats_count} archived)`}
            </p>
            {data.index?.storage_error && (
              <p className="sf-memory-error" role="alert">
                {data.index.storage_error}
              </p>
            )}
            {(checkInclusion.error ?? update.error) && (
              <p className="sf-memory-error" role="alert">
                {(checkInclusion.error ?? update.error)?.message}
              </p>
            )}
            {confirm !== undefined && (
              <fieldset
                aria-label={confirm ? 'Confirm project exclusion' : 'Confirm project inclusion'}
                className="sf-memory-confirm"
              >
                <p>
                  {confirm
                    ? 'Indexed entries will be purged immediately. Future history will not be indexed or sent to external providers. Saved chats remain intact.'
                    : `Project history may be processed by configured external providers (${providers.join(', ')}).`}
                </p>
                <div>
                  <Button
                    ref={cancel}
                    size="small"
                    disabled={update.isPending}
                    onClick={() => {
                      update.reset();
                      dismiss();
                    }}
                  >
                    Cancel
                  </Button>
                  <Button
                    size="small"
                    type="primary"
                    danger={confirm}
                    disabled={update.isPending}
                    onClick={() => update.mutate(confirm)}
                  >
                    {confirm ? 'Exclude & purge index' : 'Include project'}
                  </Button>
                </div>
              </fieldset>
            )}
          </>
        )}
      </div>
      <div className="sf-project-footer">
        <Button size="small" onClick={onClose}>
          {closeLabel}
        </Button>
      </div>
    </section>
  );
}
