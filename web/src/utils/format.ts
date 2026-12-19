import type {
  TranscriptEntry,
  TranscriptEntryKind,
  TranscriptEntryStatus,
  WebSessionOutcome,
  WebSessionStatus,
} from '../api/types';

const PREVIEW_MAX_LENGTH = 500;

export function formatTimestamp(iso?: string): string {
  if (!iso) {
    return '—';
  }
  const date = new Date(iso);
  if (Number.isNaN(date.getTime())) {
    return iso;
  }
  return date.toLocaleString(undefined, {
    month: 'short',
    day: '2-digit',
    hour: '2-digit',
    minute: '2-digit',
    second: '2-digit',
    hour12: false,
  });
}

export function formatElapsed(ms: number): string {
  const seconds = Math.max(0, Math.floor(ms / 1000));
  if (seconds < 60) return `${seconds}s`;
  const minutes = Math.floor(seconds / 60);
  if (minutes < 60) return `${minutes}m`;
  return `${Math.floor(minutes / 60)}h ${minutes % 60}m`;
}

export function formatShortTime(iso?: string, now: Date = new Date()): string {
  if (!iso) {
    return '';
  }
  const date = new Date(iso);
  if (Number.isNaN(date.getTime())) {
    return iso;
  }
  const sameLocalDay =
    date.getFullYear() === now.getFullYear() &&
    date.getMonth() === now.getMonth() &&
    date.getDate() === now.getDate();
  if (sameLocalDay) {
    return date.toLocaleTimeString(undefined, {
      hour: '2-digit',
      minute: '2-digit',
      second: '2-digit',
      hour12: false,
    });
  }
  const sameLocalYear = date.getFullYear() === now.getFullYear();
  return date.toLocaleString(undefined, {
    ...(sameLocalYear ? {} : { year: 'numeric' }),
    month: 'short',
    day: '2-digit',
    hour: '2-digit',
    minute: '2-digit',
    hour12: false,
  });
}

export function truncateOneLine(raw: string | undefined, maxLength = PREVIEW_MAX_LENGTH): string {
  if (!raw) {
    return '';
  }
  const singleLine = raw.replace(/\s+/g, ' ').trim();
  if (singleLine.length <= maxLength) {
    return singleLine;
  }
  return `${singleLine.slice(0, maxLength - 1)}…`;
}

export function sessionStatusColor(status: WebSessionStatus): string {
  switch (status) {
    case 'running':
      return 'processing';
    case 'starting':
      return 'cyan';
    case 'idle':
      return 'default';
    case 'suspended':
      return 'warning';
    case 'error':
      return 'error';
  }
}

export function activityStatus({ waiting, status }: { waiting: boolean; status: string }) {
  return waiting ? 'Waiting' : status;
}

export function attributed(outcome?: string, by?: string) {
  return by ? `${outcome || 'stopped'} by ${by === 'user' ? 'you' : by}` : outcome;
}

export function sessionOutcomeColor(outcome: WebSessionOutcome): string {
  switch (outcome) {
    case 'completed':
      return 'success';
    case 'failed':
      return 'error';
    case 'stopped':
      return 'warning';
  }
}

export function entryKindLabel(kind: TranscriptEntryKind): string {
  switch (kind) {
    case 'prompt':
      return 'Prompt';
    case 'answer':
      return 'Answer';
    case 'thinking':
      return 'Thinking';
    case 'tool':
      return 'Tool';
    case 'subagent':
      return 'Subagent';
    case 'workflow':
      return 'Workflow';
    case 'diagnostic':
      return 'Diagnostic';
    case 'session_started':
      return 'Started';
    case 'session_suspended':
      return 'Suspended';
    case 'turn_failed':
      return 'Turn Failed';
    case 'turn_finished_other':
      return 'Turn Finished';
    case 'interrupt_diagnostic':
      return 'Interrupted';
    case 'lifecycle_failure':
      return 'Lifecycle Failure';
    case 'unknown_event':
      return 'Event';
  }
}

export function entryStatusColor(status: TranscriptEntryStatus, kind: TranscriptEntryKind): string {
  if (kind === 'prompt') {
    return 'blue';
  }
  if (kind === 'answer') {
    return 'green';
  }
  if (kind === 'thinking') {
    return 'purple';
  }
  if (kind === 'workflow') {
    return 'geekblue';
  }
  if (kind === 'subagent') {
    return status === 'failure' ? 'error' : 'cyan';
  }
  switch (status) {
    case 'success':
      return 'success';
    case 'failure':
      return 'error';
    case 'warning':
      return 'warning';
    case 'info':
      return 'blue';
    case 'assistant':
      return 'green';
    case 'neutral':
      return 'default';
  }
}

export function buildEntryPreview(
  entry: TranscriptEntry,
  subagentRoles: Record<string, string>,
): string {
  if (entry.kind === 'tool') {
    const name = entry.tool_name ?? 'tool';
    const state = entry.tool_state ? ` (${entry.tool_state})` : '';
    const detail = entry.detail ? ` — ${entry.detail}` : '';
    return truncateOneLine(`${name}${state}${detail}`);
  }
  if (entry.kind === 'subagent' && entry.subagent) {
    const call = entry.subagent;
    const role =
      call.target_role ||
      (call.target_session_id ? subagentRoles[call.target_session_id] : undefined);
    const target = [role, call.target_session_id ?? call.started_id].filter(Boolean).join(' ');
    const summary = call.description ?? call.message ?? call.prompt ?? call.error_text ?? '';
    return truncateOneLine(
      [call.op, target ? `[${target}]` : '', summary ? `— ${summary}` : '']
        .filter(Boolean)
        .join(' '),
    );
  }
  if (entry.kind === 'workflow' && entry.workflow) {
    const wf = entry.workflow;
    const transition =
      wf.from && wf.to
        ? `${wf.from.id} → ${wf.to.id}`
        : wf.to
          ? wf.to.id
          : wf.from
            ? wf.from.id
            : '';
    return truncateOneLine(
      [wf.workflow_id, wf.kind, transition, wf.basis ?? wf.reason ?? '']
        .filter(Boolean)
        .join(' · '),
    );
  }
  if (entry.kind === 'session_started') {
    return truncateOneLine(entry.detail || 'Session started');
  }
  if (entry.kind === 'session_suspended') {
    return truncateOneLine(entry.detail || 'Session suspended');
  }
  const primary = entry.text || entry.detail || entry.result || entry.outcome || entry.event_kind;
  if (entry.settlement) {
    const prefix = `[${entry.settlement}] `;
    return truncateOneLine(prefix + (primary ?? ''));
  }
  return truncateOneLine(primary || '(empty)');
}

/**
 * Returns true only when an entry has body content worth expanding inside a collapse panel.
 */
export function hasExpandableTranscriptBody(entry: TranscriptEntry): boolean {
  switch (entry.kind) {
    case 'answer':
      return Boolean(entry.text);
    case 'subagent':
      return Boolean(entry.subagent);
    case 'workflow':
      return Boolean(entry.workflow);
    case 'tool':
      return Boolean(
        entry.detail || entry.result || (entry.tool_args && entry.tool_args.length > 0),
      );
    case 'unknown_event':
      return Boolean(entry.text || entry.detail || entry.result || entry.event_kind);
    default:
      return Boolean(entry.text || entry.detail || entry.result);
  }
}
