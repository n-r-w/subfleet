import { type Query, useQueries, useQuery, useQueryClient } from '@tanstack/react-query';
import { Button, Modal } from 'antd';
import { useEffect, useMemo, useState } from 'react';
import { ApiError, fetchReceipt, fetchStopScope } from '../api/client';
import type { Chat, Receipt, StopScope } from '../api/types';
import { stopKey, type Workbench } from '../state/useWorkbench';
import { attributed } from '../utils/format';
import { DisclosureSummary } from './Disclosure';
import { IntentButton } from './IntentButton';

export function useStop(
  work: Workbench,
  task: string,
  onSelect: (id: string) => void,
  chat?: Chat,
  session?: string,
) {
  const client = useQueryClient();
  const key = stopKey(task, session);
  const pending = work.pending(key);
  const error = work.errors[key];
  const generation = `${chat?.epoch}:${chat?.attempt_id}`;
  const scope = useQuery({
    queryKey: ['stopScope', task, session, generation],
    enabled: !!chat && work.live,
    queryFn: ({ signal }) => fetchStopScope(task, session, signal),
    retry: false,
  });
  const preview = scope.data;
  const [review, setReview] = useState<StopScope>();
  const [command, setCommand] = useState<(typeof work.local.drafts)[string]>();
  const updated = error instanceof ApiError ? error.scope : undefined;
  const dialog = updated?.available && !updated.stopping ? updated : review;
  // Keep following operations discovered on another tab even after the fence disappears.
  const saved = work.local.stops?.[key];
  const last = saved?.generation === generation ? saved.id : undefined;
  const [observed, setObserved] = useState<{ generation: string; last?: string; ids: string[] }>({
    generation,
    ids: [],
  });
  const operations = preview?.operations;
  if (operations?.length && operations !== observed.ids)
    setObserved({ generation, last, ids: operations });
  const ids = useMemo(() => {
    const following = operations?.length
      ? operations
      : observed.generation === generation && observed.last === last
        ? observed.ids
        : [];
    return Array.from(new Set(last ? [last, ...following] : following));
  }, [operations, observed, last, generation]);
  // Cleanup in another tab can clear retention on an otherwise terminal receipt.
  useEffect(() => {
    if (!operations) return;
    for (const id of ids) {
      if (operations.includes(id)) continue;
      const queryKey = ['stopReceipt', id];
      if (client.getQueryData<Receipt>(queryKey)?.members?.some((member) => member.retained))
        void client.invalidateQueries({ queryKey });
    }
  }, [client, operations, ids]);
  const results = useQueries({
    queries: ids.map((id) => ({
      queryKey: ['stopReceipt', id],
      enabled: work.live,
      staleTime: Infinity,
      queryFn: async ({ signal }: { signal: AbortSignal }) => {
        const receipt = await fetchReceipt(id, signal);
        if (receipt.disposition !== 'stopping') {
          void client.invalidateQueries({ queryKey: ['stopScope', task] });
          void client.invalidateQueries({ queryKey: ['task', task] });
          void client.invalidateQueries({ queryKey: ['tasks'] });
          for (const member of receipt.members ?? [])
            if (member.id !== task)
              void client.invalidateQueries({ queryKey: ['sessionDetail', member.id] });
        }
        return receipt;
      },
      refetchInterval: (query: Query<Receipt>) =>
        !query.state.data || query.state.data.disposition === 'stopping' ? 1000 : false,
    })),
  });
  // A retained failure still blocks chat commands, but not an explicit Stop retry.
  const stopping = preview?.stopping || results.some((r) => r.data?.disposition === 'stopping');
  const blocked = !chat || !work.enabled || !!pending || !!stopping || !!scope.error;
  const available = preview?.available && (!!session || !chat?.can_open || preview.descendants > 0);
  const disabled = blocked || !available;
  function close() {
    setReview(undefined);
    work.report(key);
  }
  function submit(scope: StopScope, fromCommand: boolean) {
    close();
    void work.run({
      kind: 'stop',
      task,
      generation,
      command: fromCommand,
      body: { session_id: session, scope_token: scope.scope_token },
    });
  }
  function request(fromCommand = false) {
    if (disabled || !preview) return;
    setCommand(fromCommand ? work.local.drafts[task] : undefined);
    if (preview.descendants) setReview(preview);
    else submit(preview, fromCommand);
  }
  const retry = results.some((r) => r.data?.disposition === 'failed');
  const intent = `stop:${preview?.scope_token}`;
  const startup = !session && chat?.status === 'starting' && preview?.descendants === 0;
  // Scope includes active descendants even when the selected parent is idle.
  const button = (available || stopping || pending || startup) && (
    <IntentButton intent={intent} danger disabled={disabled} onClick={() => request()}>
      {stopping
        ? 'Stopping…'
        : startup
          ? 'Cancel'
          : retry && preview?.available
            ? 'Retry stop'
            : session
              ? 'Stop session'
              : 'Stop'}
    </IntentButton>
  );
  const status = (
    <>
      {dialog && (
        <Modal
          open
          title={session ? 'Stop subagent?' : 'Stop chat?'}
          onCancel={close}
          footer={null}
        >
          {updated && <div role="alert">{error?.message}</div>}
          <p>
            {dialog.name} · {dialog.descendants} active subagent
            {dialog.descendants === 1 ? '' : 's'}.{' '}
            {!session && !!chat?.controls?.queue.length && 'Queued messages will be paused.'}{' '}
            Changes will not be undone.
          </p>
          <div className="sf-row">
            <Button size="small" onClick={close}>
              Cancel
            </Button>
            <Button
              size="small"
              danger
              disabled={blocked}
              onClick={() => submit(dialog, !!command && command === work.local.drafts[task])}
            >
              {session ? 'Stop subagent' : 'Stop chat'}
            </Button>
          </div>
        </Modal>
      )}
      <div className="sf-stop-status" aria-live="polite">
        {scope.error && (
          <div role="alert">
            {scope.error.message}{' '}
            <Button size="small" disabled={!work.live} onClick={() => void scope.refetch()}>
              Try again
            </Button>
          </div>
        )}
        {error && !dialog && <div role="alert">{error.message}</div>}
        {pending && (
          <div>
            Confirming stop…{' '}
            {pending.error && (
              <details>
                <DisclosureSummary>Technical details</DisclosureSummary>
                {pending.error}
              </details>
            )}{' '}
            {pending.error && (
              <Button
                size="small"
                disabled={!work.enabled}
                onClick={() => void work.run(pending.intent, pending)}
              >
                Retry original request
              </Button>
            )}
          </div>
        )}
        {results.map((r, i) => (
          <div key={ids[i]}>
            {r.error && <div role="alert">{r.error.message}</div>}
            {r.data?.error && <div role="alert">{r.data.error}</div>}
            {r.data?.members?.map((m) => (
              <div key={m.id} data-state={m.disposition}>
                {m.name} · {attributed(m.disposition, m.stopped_by)}
                {m.retained && ' · may still be running'} {m.error}
                {m.id !== task &&
                  m.id !== session &&
                  (m.disposition === 'failed' || m.retained) && (
                    <Button size="small" onClick={() => onSelect(m.id)}>
                      Review subagent {m.name}
                    </Button>
                  )}
              </div>
            ))}
          </div>
        ))}
      </div>
    </>
  );
  return {
    button,
    descendants: preview?.descendants,
    status,
    intent,
    disabled,
    request,
    stopping: !!stopping || !!pending || (!session && !!chat?.stopping),
  };
}

// Keep scope review and receipt feedback mounted after the action disappears.
export function BranchStop({
  work,
  task,
  chat,
  session,
  onSelect,
}: {
  work: Workbench;
  task: string;
  chat: Chat;
  session: string;
  onSelect: (id: string) => void;
}) {
  const stop = useStop(work, task, onSelect, chat, session);
  return (
    <>
      {stop.button && <div className="sf-detail-stop">{stop.button}</div>}
      {stop.status}
    </>
  );
}
