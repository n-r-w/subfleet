import { Descriptions, Tag } from 'antd';
import type { TranscriptSubagentCall } from '../api/types';
import {
  attributed,
  formatElapsed,
  nativeWaitStatus,
  nativeWaitTargetIDs,
  subagentOperation,
  subagentRawFallback,
  subagentRole,
  waitLabels,
} from '../utils/format';
import { WaitDetails, waitTimeoutText } from './WaitDetails';

// Rendering inputs for one structured native subagent call.
export interface SubagentCallBodyProps {
  /** Structured native tool invocation and result. */
  call: TranscriptSubagentCall;
  /** Role names keyed by the caller's session references. */
  subagentRoles: Record<string, string>;
  /** Workbench timelines omit historical wait response bodies. */
  compactWait?: boolean;
}

function stateTagColor(state: TranscriptSubagentCall['state']): string {
  switch (state) {
    case 'succeeded':
      return 'success';
    case 'failed':
      return 'error';
    case 'pending':
      return 'processing';
  }
}

function stateLabel(state: TranscriptSubagentCall['state']): string {
  switch (state) {
    case 'succeeded':
      return 'Succeeded';
    case 'failed':
      return 'Failed';
    case 'pending':
      return 'Pending';
  }
}

// Renders the structured fields and diagnostics for a native subagent operation.
export function SubagentCallBody({ call, subagentRoles, compactWait }: SubagentCallBodyProps) {
  if (call.op === 'subagent_wait')
    return <NativeWaitBody call={call} subagentRoles={subagentRoles} compactWait={compactWait} />;
  const resolvedRole = subagentRole(call, subagentRoles);
  const rawFallback = subagentRawFallback(call);

  const metaItems: { key: string; label: string; children: React.ReactNode }[] = [
    { key: 'op', label: 'Operation', children: subagentOperation(call) },
    {
      key: 'state',
      label: 'State',
      children: <Tag color={stateTagColor(call.state)}>{stateLabel(call.state)}</Tag>,
    },
  ];

  if (resolvedRole) {
    metaItems.push({ key: 'role', label: 'Target role', children: <code>{resolvedRole}</code> });
  }

  if (call.cwd) {
    metaItems.push({ key: 'cwd', label: 'Working dir', children: <code>{call.cwd}</code> });
  }
  if (typeof call.timeout_seconds === 'number') {
    metaItems.push({
      key: 'timeout',
      label: 'Timeout',
      children: formatElapsed(call.timeout_seconds * 1000),
    });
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

      {call.prompt ? (
        <div className="sf-section">
          <div className="sf-section-label">Prompt</div>
          <pre className="sf-code-block">{call.prompt}</pre>
        </div>
      ) : null}

      {call.message ? (
        <div className="sf-section">
          <div className="sf-section-label">Message</div>
          <pre className="sf-code-block">{call.message}</pre>
        </div>
      ) : null}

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
            {call.sessions.map((sess) => (
              <li key={sess.id}>
                <Tag>{sess.subagent || subagentRoles[sess.id] || 'Subagent'}</Tag>{' '}
                {sess.outcome && ['idle', 'suspended'].includes(sess.status)
                  ? sess.outcome
                  : sess.status}{' '}
                — {sess.description}
              </li>
            ))}
          </ul>
        </div>
      ) : null}

      {call.session_ids && call.session_ids.length > 0 ? (
        <div className="sf-section">
          <div className="sf-section-label">Targets</div>
          <ul className="sf-structured-list">
            {call.session_ids.map((id) => {
              const role = subagentRoles[id];
              return <li key={id}>{role ? <Tag>{role}</Tag> : <code>{id}</code>}</li>;
            })}
          </ul>
        </div>
      ) : null}

      {call.error_text ? (
        <div className="sf-section">
          <pre className="sf-code-block sf-code-error">{call.error_text}</pre>
        </div>
      ) : null}

      {rawFallback ? (
        <div className="sf-section">
          <div className="sf-section-label">Raw result</div>
          <pre className="sf-code-block">{rawFallback}</pre>
        </div>
      ) : null}
    </div>
  );
}

// Native waits account for caller-local references without exposing them as display labels.
function NativeWaitBody({ call, subagentRoles, compactWait }: SubagentCallBodyProps) {
  const target = (id: string) => ({ key: id, role: subagentRoles[id] || waitLabels.subagent });
  const inactive = (call.wait_inactive_session_ids ?? []).map(target);
  const results = (call.wait_results ?? []).map((res) => ({
    ...target(res.id),
    outcome: res.outcome,
    response: res.response,
    stoppedBy: res.stopped_by,
  }));
  const accountedFor = new Set([...inactive, ...results].map(({ key }) => key));
  const waiting = nativeWaitTargetIDs(call)
    .filter((id) => !accountedFor.has(id))
    .map(target);
  const { label, state } = nativeWaitStatus(call);
  if (compactWait) {
    return (
      <div>
        <span className="sf-wait-caption">
          {waitLabels.timeout} {waitTimeoutText(call.timeout_seconds)}
        </span>
        {waiting.map(({ key, role }) => (
          <div key={key}>{role}</div>
        ))}
        {results.map(({ key, role, outcome, stoppedBy }) => (
          <div key={key}>
            {role} <b data-state={outcome}>{attributed(outcome, stoppedBy)}</b>
          </div>
        ))}
        {inactive.map(({ key, role }) => (
          <div key={key}>
            {role} <b data-state="inactive">{waitLabels.inactive}</b>
          </div>
        ))}
        {call.error_text && <pre className="sf-code-block sf-code-error">{call.error_text}</pre>}
      </div>
    );
  }
  return (
    <WaitDetails
      timeoutSeconds={call.timeout_seconds}
      timedOut={call.wait_timeout}
      diagnostic={state === 'failed' ? { label, text: call.error_text } : undefined}
      waiting={waiting}
      results={results}
      inactive={inactive}
    />
  );
}
