import { Descriptions, Tag } from 'antd';
import type { TranscriptSubagentCall } from '../api/types';
import { formatElapsed, subagentLabel, subagentRole } from '../utils/format';
import { DisclosureSummary } from './Disclosure';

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
  const resolvedRole = subagentRole(call, subagentRoles);

  const metaItems: { key: string; label: string; children: React.ReactNode }[] = [
    { key: 'op', label: 'Operation', children: subagentLabel(call) },
    {
      key: 'state',
      label: 'State',
      children: <Tag color={stateTagColor(call.state)}>{call.state}</Tag>,
    },
  ];

  if (resolvedRole) {
    metaItems.push({ key: 'role', label: 'Target role', children: <code>{resolvedRole}</code> });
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

      {call.wait_results && call.wait_results.length > 0 ? (
        <div className="sf-section">
          <div className="sf-section-label">Wait results</div>
          {call.wait_results.map((res) => {
            const role = subagentRoles[res.id];
            return (
              <div key={res.id} className="sf-sub-card">
                <div className="sf-sub-card-head">
                  <Tag color="purple">{role || 'Subagent'}</Tag>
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
          <details>
            <DisclosureSummary>Technical details</DisclosureSummary>
            <pre className="sf-code-block sf-code-error">{call.error_text}</pre>
          </details>
        </div>
      ) : null}

      {call.op !== 'init' &&
      !call.started_id &&
      !call.wait_parsed &&
      !call.status_parsed &&
      call.raw_result ? (
        <div className="sf-section">
          <div className="sf-section-label">Raw result</div>
          <pre className="sf-code-block">{call.raw_result}</pre>
        </div>
      ) : null}
    </div>
  );
}
