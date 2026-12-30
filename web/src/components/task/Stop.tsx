import { LoadingOutlined, WarningOutlined } from '@ant-design/icons';
import { type Query, useQueries, useQuery, useQueryClient } from '@tanstack/react-query';
import { Button, Modal, Popconfirm, Popover, type TooltipRef } from 'antd';
import { Fragment, useEffect, useMemo, useRef, useState } from 'react';
import { ApiError, fetchReceipt, fetchStopScope } from '../../api/client';
import type { Chat, Receipt, StopScope } from '../../api/types';
import { stopKey, type Workbench } from '../../state/useWorkbench';
import { outcomeLabel } from '../../utils/format';
import { DisclosureSummary } from '../ui/Disclosure';
import { IntentButton } from '../ui/IntentButton';

import { usePopconfirmEscape } from '../ui/usePopconfirmEscape';

// Action labels shared by chat and branch stop controls.
const stopLabel = 'Stop';
const stopIssuesLabel = 'Stop issues';
const stoppingLabel = 'Stopping…';
const retryStopLabel = 'Retry stop';
const leafStopTitle = 'Stop this subagent?';

// Coordinates stop review and receipts for one target; a mounted chat can outlive mutation permission.
export function useStop(
  work: Workbench,
  task: string,
  onSelect: (id: string) => void,
  chat?: Chat,
  session?: string,
  current = true,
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
  const canMutate = current && work.enabled;
  const blocked = !chat || !canMutate || !!pending || !!stopping || !!scope.error;
  // Empty startup omits Stop; an admitted instruction or active descendants can be stopped.
  const available =
    preview?.available &&
    (!!session ||
      (!chat?.can_open &&
        (chat?.status !== 'starting' || (!!chat.attempt_id && chat.delivery === 'preparing'))) ||
      preview.descendants > 0);
  const disabled = blocked || !available;
  function close() {
    setReview(undefined);
    work.report(key);
  }
  function submit(scope: StopScope) {
    if (blocked) return;
    close();
    void work.run({
      kind: 'stop',
      task,
      generation,
      body: { session_id: session, scope_token: scope.scope_token },
    });
  }
  function request() {
    if (disabled || !preview) return;
    if (preview.descendants) setReview(preview);
    else submit(preview);
  }
  const retry = results.some((r) => r.data?.disposition === 'failed');
  const intent = `stop:${preview?.scope_token}`;
  // A leaf confirmation authorizes only the scope shown when it opened.
  const leaf = !!session && preview?.descendants === 0 && !stopping;
  const [leafIntent, setLeafIntent] = useState<string>();
  const leafOpen = leaf && !disabled && leafIntent === intent;
  const confirmation = useRef<TooltipRef>(null);
  const cancel = useRef<HTMLButtonElement>(null);
  const cancelProps = { autoFocus: true, ref: cancel };
  usePopconfirmEscape(leafOpen, () => {
    setLeafIntent(undefined);
    confirmation.current?.nativeElement?.focus();
  });
  // The detailed scope can settle before the chat-level status is refreshed.
  const busy =
    !!stopping || (!!pending && !pending.error) || (!preview && !session && !!chat?.stopping);
  const label = busy ? stoppingLabel : retry && available ? retryStopLabel : stopLabel;
  const control = (
    <IntentButton
      intent={intent}
      type="text"
      className="sf-icon-btn"
      data-tone="danger"
      aria-label={label}
      title={label}
      icon={
        busy ? (
          <LoadingOutlined spin />
        ) : (
          <svg aria-hidden="true" width="15" height="15" viewBox="0 0 16 16" fill="none">
            <circle cx="8" cy="8" r="6.4" stroke="currentColor" strokeWidth="1.4" />
            <rect x="5.6" y="5.6" width="4.8" height="4.8" rx=".7" fill="currentColor" />
          </svg>
        )
      }
      disabled={disabled || busy}
      onClick={leaf ? undefined : () => request()}
    />
  );
  // Scope includes active descendants even when the selected parent is idle.
  const button =
    (available || busy || pending) &&
    (leaf ? (
      <Popconfirm
        ref={confirmation}
        placement="bottomRight"
        open={leafOpen}
        disabled={disabled}
        afterOpenChange={(open) => {
          // AntD retains the portal on reopen, so focus after it becomes visible.
          if (open) cancel.current?.focus();
        }}
        onOpenChange={(open) => setLeafIntent(open ? intent : undefined)}
        title={leafStopTitle}
        okText={stopLabel}
        okButtonProps={{ danger: true }}
        cancelButtonProps={cancelProps}
        onConfirm={() => {
          if (leafOpen) request();
        }}
      >
        {control}
      </Popconfirm>
    ) : (
      control
    ));
  const problems = results
    .map((r, i) => ({
      id: ids[i],
      r,
      members:
        r.data?.members?.filter((m) => m.retained || m.error || m.disposition === 'failed') ?? [],
    }))
    .filter(({ r, members }) => r.error || r.data?.error || members.length);
  const hasIssues = !!(scope.error || (error && !dialog) || pending?.error || problems.length);
  const issues = (
    <div className="sf-stop-issues">
      {scope.error && (
        <div role="alert">
          {scope.error.message}{' '}
          <Button size="small" disabled={!work.live} onClick={() => void scope.refetch()}>
            Try again
          </Button>
        </div>
      )}
      {error && !dialog && <div role="alert">{error.message}</div>}
      {pending?.error && (
        <div>
          <details>
            <DisclosureSummary>Technical details</DisclosureSummary>
            {pending.error}
          </details>
          <Button
            size="small"
            disabled={!canMutate}
            onClick={() => void work.run(pending.intent, pending)}
          >
            Retry original request
          </Button>
        </div>
      )}
      {problems.map(({ r, members, id }) => (
        <Fragment key={id}>
          {r.error && <div role="alert">{r.error.message}</div>}
          {r.data?.error && <div role="alert">{r.data.error}</div>}
          {members.map((m) => (
            <div key={m.id} data-state={m.disposition}>
              {m.name} · {outcomeLabel(m.disposition)}
              {m.retained && ' · may still be running'}
              {m.error && <div>{m.error}</div>}
              {m.id !== task && m.id !== session && (
                <Button size="small" onClick={() => onSelect(m.id)}>
                  Review subagent {m.name}
                </Button>
              )}
            </div>
          ))}
        </Fragment>
      ))}
    </div>
  );
  return {
    button:
      button || hasIssues || dialog ? (
        <>
          {hasIssues && (
            <Popover trigger="click" placement="bottomRight" destroyOnHidden content={issues}>
              <Button
                className="sf-icon-btn"
                data-tone="danger"
                type="text"
                size="small"
                aria-label={stopIssuesLabel}
                title={stopIssuesLabel}
                icon={<WarningOutlined />}
              />
            </Popover>
          )}
          {button}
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
                <Button size="small" danger disabled={blocked} onClick={() => submit(dialog)}>
                  {session ? 'Stop subagent' : 'Stop chat'}
                </Button>
              </div>
            </Modal>
          )}
        </>
      ) : null,
    descendants: preview?.descendants,
    intent,
    disabled,
    request,
    stopping: busy || !!pending || (!session && !!chat?.stopping),
  };
}
