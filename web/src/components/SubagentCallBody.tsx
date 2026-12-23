import { Descriptions, Tag } from 'antd';
import type { TranscriptSubagentCall, WebSessionSummary } from '../api/types';
import {
  formatWaitTargets,
  nativeWaitSummary,
  nativeWaitTargetIDs,
  subagentOperation,
  subagentRawFallback,
  subagentRole,
  waitLabels,
} from '../utils/format';
import { EntityIcon, sessionCallState } from './EntityIcon';
import { BoundedPayloadBlock } from './ui/BoundedPayloadBlock';
import { WaitDetails } from './WaitDetails';

// Rendering inputs for one structured native subagent call.
export interface SubagentCallBodyProps {
  /** Structured native tool invocation and result. */
  call: TranscriptSubagentCall;
  /** Role names keyed by the caller's session references. */
  subagentRoles: Record<string, string>;
}

// Renders the structured fields and diagnostics for a native subagent operation.
export function SubagentCallBody({ call, subagentRoles }: SubagentCallBodyProps) {
  if (call.op === 'subagent_wait') return nativeWait(call, subagentRoles).body;
  const resolvedRole = subagentRole(call, subagentRoles);
  const rawFallback = subagentRawFallback(call);

  const metaItems: { key: string; label: string; children: React.ReactNode }[] = [
    { key: 'op', label: 'Operation', children: subagentOperation(call) },
  ];

  if (resolvedRole) {
    metaItems.push({ key: 'role', label: 'Target role', children: <code>{resolvedRole}</code> });
  }

  if (call.cwd) {
    metaItems.push({ key: 'cwd', label: 'Working dir', children: <code>{call.cwd}</code> });
  }
  if (call.stop_outcome) {
    metaItems.push({
      key: 'stop_outcome',
      label: 'Stop outcome',
      children: <Tag>{call.stop_outcome}</Tag>,
    });
  }

  return (
    <div className="sf-structured-body">
      <Descriptions size="small" column={{ xs: 1, sm: 2 }} items={metaItems} />

      {call.description ? (
        <div className="sf-section">
          <div className="sf-section-label">Description</div>
          <div className="sf-plain-text">{call.description}</div>
        </div>
      ) : null}

      {call.prompt ? <BoundedPayloadBlock label="Prompt" text={call.prompt} /> : null}

      {call.message ? <BoundedPayloadBlock label="Message" text={call.message} /> : null}

      {call.init_subagents && call.init_subagents.length > 0 ? (
        <div className="sf-section">
          <div className="sf-section-label">Available subagents</div>
          <ul className="sf-structured-list">
            {call.init_subagents.map((item) => (
              <li key={item.name}>
                <code>{item.name}</code> — {item.description}
              </li>
            ))}
          </ul>
        </div>
      ) : null}

      {call.available_workflows && call.available_workflows.length > 0 ? (
        <div className="sf-section">
          <div className="sf-section-label">Available workflows</div>
          <ul className="sf-structured-list">
            {call.available_workflows.map((wf) => (
              <li key={wf.id}>
                <code>{wf.id}</code> — {wf.description}
              </li>
            ))}
          </ul>
        </div>
      ) : null}

      {call.list_items && call.list_items.length > 0 ? (
        <div className="sf-section">
          <div className="sf-section-label">Subagents</div>
          <ul className="sf-structured-list">
            {call.list_items.map((item) => (
              <li key={item.name}>
                <code>{item.name}</code> — {item.description}
              </li>
            ))}
          </ul>
        </div>
      ) : null}

      {call.sessions && call.sessions.length > 0 ? (
        <div className="sf-section">
          <div className="sf-section-label">Sessions</div>
          <ul className="sf-structured-list">
            {call.sessions.map((sess) => {
              const role = sess.subagent || subagentRoles[sess.id] || 'Subagent';
              const qualifier =
                sess.outcome &&
                ['idle', 'suspended'].includes(sess.status) &&
                sess.outcome !== 'completed' &&
                sess.outcome !== 'failed'
                  ? sess.outcome
                  : undefined;
              return (
                <li key={sess.id} className="sf-row">
                  <EntityIcon
                    kind="subagent"
                    size={14}
                    callState={sessionCallState(sess.status, sess.outcome)}
                    title={role}
                  />
                  <Tag>{role}</Tag>
                  {qualifier && <b data-state={qualifier}>{qualifier}</b>}
                  <span>{sess.description}</span>
                </li>
              );
            })}
          </ul>
        </div>
      ) : null}

      {call.error_text ? <BoundedPayloadBlock label="Error" text={call.error_text} error /> : null}

      {rawFallback ? <BoundedPayloadBlock label="Raw result" text={rawFallback} /> : null}
    </div>
  );
}

// Adapts the native wait projection without parsing or displaying caller-local IDs.
export function nativeWait(
  call: TranscriptSubagentCall,
  roles: Record<string, string>,
  sessions?: WebSessionSummary[],
  owner?: string,
  onSelect?: (id: string) => void,
) {
  const target = (key: string) => {
    const session = owner
      ? sessions?.find(
          (candidate) => candidate.orchestrator_id === owner && candidate.local_id === key,
        )
      : undefined;
    return {
      key,
      role: roles[key] || session?.agent || waitLabels.subagent,
      title: session?.description,
      onSelect: session && onSelect ? () => onSelect(session.id) : undefined,
    };
  };
  const inactive = (call.wait_inactive_session_ids ?? []).map(target);
  const results = (call.wait_results ?? []).map((res) => ({
    ...target(res.id),
    outcome: res.outcome,
    ...(res.response !== undefined && { response: res.response }),
    stoppedBy: res.stopped_by,
  }));
  const accountedFor = new Set([...inactive, ...results].map(({ key }) => key));
  const targets = nativeWaitTargetIDs(call).map(target);
  const waiting =
    call.state !== 'succeeded' || call.wait_timeout
      ? targets.filter(({ key }) => !accountedFor.has(key))
      : [];
  const { badge, callState, note } = nativeWaitSummary(call);
  return {
    detail: formatWaitTargets(targets.map(({ role }) => role)),
    title: targets.map(({ role, title }) => [role, title].filter(Boolean).join(' · ')).join(', '),
    callState,
    note,
    body: (
      <WaitDetails
        timeoutSeconds={call.timeout_seconds}
        diagnostic={
          badge.state === 'failed' ? { label: badge.label, text: call.error_text } : undefined
        }
        rawResult={call.state === 'succeeded' && !call.wait_parsed ? call.raw_result : undefined}
        waiting={waiting}
        results={results}
        inactive={inactive}
      />
    ),
  };
}
