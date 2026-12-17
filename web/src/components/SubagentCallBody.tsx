import { Descriptions, Tag } from 'antd';
import type { TranscriptSubagentCall } from '../api/types';

export interface SubagentCallBodyProps {
  call: TranscriptSubagentCall;
  subagentRoles: Record<string, string>;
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

export function SubagentCallBody({ call, subagentRoles }: SubagentCallBodyProps) {
  const resolvedRole =
    call.target_role ??
    (call.target_session_id ? subagentRoles[call.target_session_id] : undefined);

  const metaItems: { key: string; label: string; children: React.ReactNode }[] = [
    { key: 'op', label: 'Operation', children: <code>{call.op}</code> },
    {
      key: 'state',
      label: 'State',
      children: <Tag color={stateTagColor(call.state)}>{call.state}</Tag>,
    },
  ];

  if (resolvedRole) {
    metaItems.push({ key: 'role', label: 'Target role', children: <code>{resolvedRole}</code> });
  }
  if (call.target_session_id) {
    metaItems.push({
      key: 'target_session',
      label: 'Target session',
      children: <code>{call.target_session_id}</code>,
    });
  }
  if (call.started_id) {
    metaItems.push({
      key: 'started_id',
      label: 'Started session',
      children: <code>{call.started_id}</code>,
    });
  }
  if (call.session_ids && call.session_ids.length > 0) {
    metaItems.push({
      key: 'session_ids',
      label: 'Session IDs',
      children: <code>{call.session_ids.join(', ')}</code>,
    });
  }
  if (call.cwd) {
    metaItems.push({ key: 'cwd', label: 'Working dir', children: <code>{call.cwd}</code> });
  }
  if (call.mode) {
    metaItems.push({ key: 'mode', label: 'Mode', children: <code>{call.mode}</code> });
  }
  if (typeof call.timeout_seconds === 'number') {
    metaItems.push({
      key: 'timeout',
      label: 'Timeout',
      children: `${call.timeout_seconds}s`,
    });
  }
  if (call.stop_outcome) {
    metaItems.push({
      key: 'stop_outcome',
      label: 'Stop outcome',
      children: <Tag>{call.stop_outcome}</Tag>,
    });
  }
  if (call.wait_timeout) {
    metaItems.push({
      key: 'wait_timeout',
      label: 'Wait timeout',
      children: <Tag color="warning">Timed out</Tag>,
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
                <code>{sess.id}</code> (<Tag>{sess.subagent}</Tag> {sess.status}
                {sess.outcome ? `/${sess.outcome}` : ''}) — {sess.description}
              </li>
            ))}
          </ul>
        </div>
      ) : null}

      {call.wait_results && call.wait_results.length > 0 ? (
        <div className="sf-section">
          <div className="sf-section-label">Wait results</div>
          {call.wait_results.map((res) => {
            const role = subagentRoles[res.id];
            return (
              <div key={res.id} className="sf-sub-card">
                <div className="sf-sub-card-head">
                  <code>{res.id}</code>
                  {role ? <Tag color="purple">{role}</Tag> : null}
                  <Tag>{res.outcome}</Tag>
                </div>
                {res.response !== undefined ? (
                  <pre className="sf-code-block">{res.response || '(empty response)'}</pre>
                ) : null}
              </div>
            );
          })}
        </div>
      ) : null}

      {call.error_text ? (
        <div className="sf-section">
          <div className="sf-section-label sf-text-danger">Error</div>
          <pre className="sf-code-block sf-code-error">{call.error_text}</pre>
        </div>
      ) : null}

      {call.op !== 'init' && call.raw_result ? (
        <div className="sf-section">
          <div className="sf-section-label">Raw result</div>
          <pre className="sf-code-block">{call.raw_result}</pre>
        </div>
      ) : null}
    </div>
  );
}
