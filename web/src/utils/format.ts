import type {
  Chat,
  TranscriptEntry,
  TranscriptEntryKind,
  TranscriptEntryStatus,
  TranscriptSubagentCall,
  WebSessionOutcome,
  WorkflowCall,
  WorkflowEvent,
} from '../api/types';

export function abbreviateHomePath(path: string, homePath?: string) {
  if (!homePath) return path;
  if (path === homePath) return '~';
  const prefix = homePath.endsWith('/') ? homePath : `${homePath}/`;
  return path.startsWith(prefix) ? `~/${path.slice(prefix.length)}` : path;
}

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

// Preserve the full preview for width-based clipping unless a caller requests a bound.
export function singleLine(raw?: string) {
  return raw?.replace(/\s+/g, ' ').trim() ?? '';
}

export function truncateOneLine(raw: string | undefined, maxLength = PREVIEW_MAX_LENGTH): string {
  const line = singleLine(raw);
  if (line.length <= maxLength) return line;
  return `${line.slice(0, maxLength - 1)}…`;
}

export function stoppedChat(chat?: Chat) {
  return (
    (chat?.status === 'released' || chat?.status === 'ready') &&
    !chat.error &&
    (chat.outcome === 'stopped' || !!chat.stopped_by)
  );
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
      return 'Failed';
    case 'turn_finished_other':
      return 'Finished';
    case 'interrupt_diagnostic':
      return 'Interrupted';
    case 'lifecycle_failure':
      return 'Session error';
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

// Header labels for workflow reads; in-progress state is shown on the entity icon.
const workflowReadLabels = {
  workflow_inspect: ['Workflow · Inspect', 'Workflow · Inspect'],
  workflow_find: ['Workflows · Find', 'Workflows · Find'],
  workflow_list: ['Workflows · List', 'Workflows · List'],
} as const;

// Allow fallback only when no typed result can explain the response.
export function workflowRawFallback(call: WorkflowCall) {
  if (
    call.state !== 'succeeded' ||
    call.workflow_id ||
    call.stage_id ||
    call.stage_summary ||
    call.run_status ||
    call.reason ||
    call.successor_id ||
    call.runs ||
    call.workflows
  )
    return undefined;
  return call.raw_result;
}

// Only actionable details make a workflow call expandable.
export function hasWorkflowCallBody(call: WorkflowCall) {
  if (call.state === 'pending') return false;
  if (call.state === 'failed') return Boolean(call.error_text);
  return Boolean(
    call.stage_id ||
      call.stage_summary ||
      call.run_status ||
      call.reason ||
      call.cwd ||
      call.runs?.length ||
      call.workflows?.length ||
      workflowRawFallback(call),
  );
}

// Separates the operation label from its optional collapsed context.
export function workflowCallPreview(call: WorkflowCall): { title: string; detail?: string } {
  const [operation, pending] = workflowReadLabels[call.op];
  if (call.state === 'pending') return { title: pending };
  if (call.state === 'failed') return { title: operation, detail: singleLine(call.error_text) };
  switch (call.op) {
    case 'workflow_inspect':
      if (call.workflow_id) {
        const stage =
          call.run_status === 'exited' || call.run_status === 'replaced'
            ? call.run_status
            : call.stage_id;
        return {
          title: [call.workflow_id, 'Inspected', stage].filter(Boolean).join(' · '),
          detail: singleLine(call.reason || call.stage_summary),
        };
      }
      break;
    case 'workflow_find': {
      if (call.runs?.length === 0) return { title: 'Workflows · None active' };
      const run = call.runs?.[0];
      if (run && call.runs?.length === 1) {
        return {
          title: [run.workflow_id, 'Found', run.stage_id].filter(Boolean).join(' · '),
          detail: singleLine(run.description),
        };
      }
      if (call.runs)
        return {
          title: `Workflows · ${call.runs.length} active runs`,
          detail: call.runs.map((run) => run.workflow_id).join(', '),
        };
      break;
    }
    case 'workflow_list':
      if (call.workflows)
        return {
          title: `Workflows · ${call.workflows.length} available`,
          detail: call.workflows.map((workflow) => workflow.id).join(', '),
        };
      break;
  }
  return { title: operation, detail: singleLine(workflowRawFallback(call)) };
}

// Display canonical foreign names without interpreting provider wire prefixes.
export function toolDisplayName(tool?: string, server?: string) {
  return tool && server && server !== 'subfleet' ? `${server}/${tool}` : tool;
}

export function workflowGround(ground: string) {
  return ground === 'user_requests_fix' ? 'Fix requested' : activityLabel(ground);
}

export function activityLabel(kind: string) {
  const labels: Record<string, string> = {
    session_created: 'Session created',
    session_started: 'Started',
    turn_started: 'Working',
    turn_failed: 'Failed',
    turn_finished: 'Finished',
    input_sent: 'Message sent',
    turn_accepted: 'Accepted',
    turn_steered: 'Steered',
    lifecycle_failure: 'Session error',
    interrupt_diagnostic: 'Interrupted',
    command_started: 'Running command',
    command_finished: 'Command finished',
    command_failed: 'Command failed',
    diagnostic: 'Diagnostic',
    initial_workflow: 'Workflow selected',
    transition: 'Stage changed',
    exit: 'Exited',
  };
  return labels[kind] ?? kind.charAt(0).toUpperCase() + kind.slice(1).replaceAll('_', ' ');
}
export function workflowStages(event: WorkflowEvent) {
  return [event.from?.id, event.to?.id].filter(Boolean).join(' → ');
}

// Resolve the target role without displaying opaque session identifiers.
export function subagentRole(call: TranscriptSubagentCall, roles: Record<string, string>) {
  const id =
    call.target_session_id ||
    call.started_id ||
    (call.session_ids?.length === 1 ? call.session_ids[0] : undefined);
  return call.target_role || (id && roles[id]);
}

// Labels distinguish the operation itself from its terminal context; progress lives on the icon.
const subagentLabels = {
  init: { operation: 'Setup', pending: 'Setup', success: 'Setup', failure: 'Setup' },
  subagent_list: {
    operation: 'Subagents',
    pending: 'Subagents',
    success: 'Subagents',
    failure: 'Subagents',
  },
  subagent_status: {
    operation: 'Status',
    pending: 'Status',
    success: 'Status',
    failure: 'Subagents · Status',
  },
  subagent_start: {
    operation: 'Start',
    pending: 'Start',
    success: 'Started',
    failure: 'Start subagent',
  },
  subagent_send: {
    operation: 'Send',
    pending: 'Send',
    success: 'Sent',
    failure: 'Send message',
  },
  subagent_wait: {
    operation: 'Wait',
    pending: 'Waiting',
    success: 'Waited',
    failure: 'Waited',
  },
  subagent_stop: {
    operation: 'Stop',
    pending: 'Stop',
    success: 'Stopped',
    failure: 'Stop subagent',
  },
};

// The operation name is independent of the call's execution state.
export function subagentOperation(call: TranscriptSubagentCall) {
  return subagentLabels[call.op].operation;
}

// Shared labels and tones for all wait disclosures.
export const waitLabels = {
  error: 'Error',
  canceled: 'Canceled',
  timedOut: 'Timed out',
  inactive: 'Inactive',
  pending: 'Pending',
  timeout: 'Timeout',
  subagent: 'Subagent',
} as const;

// Collapse repeated role names in wait headers (for example, "investigator ×2").
export function formatWaitTargets(names: string[]) {
  const counts = new Map<string, number>();
  for (const name of names) {
    counts.set(name, (counts.get(name) ?? 0) + 1);
  }
  return Array.from(counts, ([name, count]) => (count > 1 ? `${name} ×${count}` : name)).join(', ');
}

// Keep the preview separator with the preview so both disappear when expanded.
export const waitPreviewSeparator = ' · ';

// The title describes the call phase, leaving terminal diagnostics to the badge.
export function waitTitle(pending: boolean) {
  const labels = subagentLabels.subagent_wait;
  return pending ? labels.pending : labels.success;
}

// Counts remain available for the Workbench metadata when a diagnostic takes precedence.
export function waitStatus({
  total,
  settled,
  inactive,
  pending,
  error,
  canceled,
  timedOut,
}: {
  total: number;
  settled: number;
  inactive: number;
  pending: boolean;
  error?: boolean;
  canceled?: boolean;
  timedOut?: boolean;
}) {
  const plural = settled === 1 ? 'result' : 'results';
  const count = `${settled} ${plural}`;
  const results = inactive
    ? `${count}${waitPreviewSeparator}${inactive} inactive`
    : settled < total
      ? `${settled} of ${total} results`
      : count;
  const outcome = error
    ? { label: waitLabels.error, state: 'failed' }
    : canceled
      ? { label: waitLabels.canceled, state: 'canceled' }
      : timedOut
        ? { label: waitLabels.timedOut, state: 'Waiting' }
        : undefined;
  const badge =
    outcome ??
    (pending
      ? { label: waitLabels.pending }
      : inactive > 0 && inactive === total
        ? { label: waitLabels.inactive, state: 'inactive' }
        : { label: results });
  // Icon state replaces Pending/Error text; only non-obvious terminal outcomes keep a trailing note.
  const callState = error
    ? ('failed' as const)
    : pending
      ? ('pending' as const)
      : ('succeeded' as const);
  const note =
    error || pending
      ? undefined
      : canceled
        ? { label: waitLabels.canceled, state: 'canceled' }
        : timedOut
          ? { label: waitLabels.timedOut, state: 'Waiting' }
          : inactive > 0 && inactive === total
            ? { label: waitLabels.inactive, state: 'inactive' }
            : undefined;
  return { badge, outcome, results, callState, note };
}

// Native arguments can repeat a target; wait observes each session only once.
export function nativeWaitTargetIDs(call: TranscriptSubagentCall) {
  return [...new Set(call.session_ids)];
}

// Derives the shared wait icon state, trailing note, and diagnostic badge from a native result.
export function nativeWaitSummary(call: TranscriptSubagentCall) {
  const settled = call.wait_results?.length ?? 0;
  const inactive = call.wait_inactive_session_ids?.length ?? 0;
  return waitStatus({
    total: call.session_ids ? nativeWaitTargetIDs(call).length : settled + inactive,
    settled,
    inactive,
    pending: call.state === 'pending',
    error: call.state === 'failed' || !!call.error_text,
    timedOut: call.wait_timeout,
  });
}

// Derives the shared badge from a native transcript result.
export function nativeWaitStatus(call: TranscriptSubagentCall) {
  return nativeWaitSummary(call).badge;
}

// Only an unparsed successful result may fall back to raw output, never setup or a diagnostic.
export function subagentRawFallback(call: TranscriptSubagentCall) {
  if (
    call.state !== 'succeeded' ||
    call.op === 'init' ||
    call.started_id ||
    call.op === 'subagent_wait' ||
    call.status_parsed ||
    call.list_parsed ||
    call.stop_outcome ||
    call.error_text
  )
    return undefined;
  return call.raw_result;
}

// Structured fields and complete diagnostics belong in the disclosure.
export function hasSubagentCallBody(call: TranscriptSubagentCall) {
  return Boolean(
    call.cwd ||
      call.target_role ||
      call.description ||
      call.prompt ||
      call.message ||
      call.timeout_seconds !== undefined ||
      call.stop_outcome ||
      call.wait_results?.length ||
      call.wait_inactive_session_ids?.length ||
      call.wait_timeout ||
      call.session_ids?.length ||
      call.list_items?.length ||
      call.sessions?.length ||
      call.init_subagents?.length ||
      call.available_workflows?.length ||
      call.error_text ||
      subagentRawFallback(call),
  );
}

// Compact previews never repeat a wire payload; structured diagnostics stay in details.
export function subagentCallPreview(call: TranscriptSubagentCall, roles: Record<string, string>) {
  if (call.op === 'subagent_wait') {
    return {
      title: waitTitle(call.state === 'pending'),
      detail: formatWaitTargets(
        nativeWaitTargetIDs(call).map((id) => roles[id] || waitLabels.subagent),
      ),
    };
  }
  const labels = subagentLabels[call.op];
  const target = subagentRole(call, roles);
  const titleWithTarget = (title: string) => (target ? `${title} · ${target}` : title);
  const detail = (text?: string) => {
    const line = singleLine(text);
    return line.startsWith('{') || line.startsWith('[') || line.includes('orchestrator_token')
      ? ''
      : line;
  };
  if (call.state === 'failed')
    return { title: titleWithTarget(labels.failure), detail: detail(call.error_text) };
  if (call.state === 'pending')
    return {
      title: titleWithTarget(labels.pending),
      detail: detail(call.description || call.message),
    };
  switch (call.op) {
    case 'init': {
      const subagents = call.init_subagents?.length ?? 0;
      const workflows = call.available_workflows?.length ?? 0;
      return {
        title: labels.success,
        detail:
          call.init_subagents || call.available_workflows
            ? `${subagents} ${subagents === 1 ? 'subagent' : 'subagents'}, ${workflows} ${workflows === 1 ? 'workflow' : 'workflows'}`
            : detail(call.cwd),
      };
    }
    case 'subagent_list':
      return {
        title: call.list_parsed
          ? `Subagents · ${call.list_items?.length ?? 0} available`
          : labels.success,
        detail: detail(call.list_items?.map((item) => item.name).join(', ')),
      };
    case 'subagent_status': {
      const count = call.sessions?.length ?? 0;
      const title = count ? `${count} ${count === 1 ? 'session' : 'sessions'}` : 'No sessions';
      return {
        title: `Subagents · ${call.status_parsed ? title : labels.success}`,
        detail: detail(
          call.sessions
            ?.map((session) => session.subagent || roles[session.id])
            .filter(Boolean)
            .join(', '),
        ),
      };
    }
    default:
      return {
        title: titleWithTarget(labels.success),
        detail: detail(call.stop_outcome || call.description || call.message || call.prompt),
      };
  }
}

// Scalars read as text; nested values retain stable JSON formatting.
export function formatToolArgument(value: unknown, indentation = 2): string {
  if (value === null || typeof value !== 'object') return String(value);
  return JSON.stringify(
    value,
    (_key, nested: unknown) =>
      nested && typeof nested === 'object' && !Array.isArray(nested)
        ? Object.fromEntries(
            Object.entries(nested).sort(([a], [b]) => (a < b ? -1 : a > b ? 1 : 0)),
          )
        : nested,
    indentation,
  );
}

// Select context before adding a tool label; only argument excerpts have a fixed budget.
export function toolContext(
  subject: string | undefined,
  args: Record<string, unknown> | TranscriptEntry['tool_args'],
  output?: string,
) {
  if (subject?.trim()) return singleLine(subject);
  if (args && Object.keys(args).length) {
    const excerpt = Array.isArray(args)
      ? args.map(({ key, value }) => `${key}: ${value}`).join(', ')
      : Object.keys(args)
          .sort()
          .map((key) => `${key}: ${formatToolArgument(args[key], 0)}`)
          .join(', ');
    return truncateOneLine(excerpt);
  }
  return singleLine(output);
}

// Keep original whitespace for copy and expansion, skipping empty streaming fragments.
export function entryContent(entry: TranscriptEntry) {
  return [entry.text, entry.detail, entry.result].find((value) => value?.trim());
}

// Some tool entries carry output in text instead of a separate result.
export function toolOutput(entry: TranscriptEntry) {
  return entry.result?.trim() ? entry.result : entry.text;
}

// Build the compact header text independently of disclosure state.
export function buildEntryPreview(
  entry: TranscriptEntry,
  subagentRoles: Record<string, string>,
): string {
  if (entry.kind === 'tool') {
    const name = toolDisplayName(entry.tool_name, entry.tool_server) ?? 'tool';
    const detail = toolContext(entry.detail, entry.tool_args, toolOutput(entry));
    return `${name}${detail ? ` · ${detail}` : ''}`;
  }
  if (entry.kind === 'subagent' && entry.subagent) {
    const call = entry.subagent;
    if (call.op === 'subagent_wait') {
      const { title, detail } = subagentCallPreview(call, subagentRoles);
      return detail ? `${title}${waitPreviewSeparator}${detail}` : title;
    }
    const target = subagentRole(call, subagentRoles);
    const summary = call.description ?? call.message ?? call.prompt ?? '';
    return truncateOneLine(
      [subagentOperation(call), target ? `[${target}]` : '', summary ? `· ${summary}` : '']
        .filter(Boolean)
        .join(' '),
    );
  }
  if (entry.kind === 'workflow' && entry.workflow) {
    const wf = entry.workflow;

    return truncateOneLine(
      [wf.workflow_id, activityLabel(wf.kind), workflowStages(wf), wf.basis ?? wf.reason ?? '']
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
  const content = entryContent(entry);
  if (entry.kind === 'thinking') return singleLine(content);
  const primary = content || entry.outcome;
  if (entry.settlement) {
    return truncateOneLine(`[${entry.settlement}] ${primary ?? ''}`);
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
    case 'thinking':
      return Boolean(entryContent(entry));
    case 'subagent': {
      const call = entry.subagent;
      return (
        !!call &&
        ((call.op !== 'subagent_start' && call.op !== 'subagent_send') ||
          call.state === 'failed' ||
          !!call.error_text)
      );
    }
    case 'workflow':
      return entry.workflow_call
        ? hasWorkflowCallBody(entry.workflow_call)
        : Boolean(entry.workflow);
    case 'tool':
      return Boolean(
        entry.detail ||
          entry.result ||
          entry.text ||
          (entry.tool_args && entry.tool_args.length > 0),
      );
    case 'unknown_event':
      return Boolean(entry.text || entry.detail || entry.result || entry.event_kind);
    default:
      return Boolean(entry.text || entry.detail || entry.result);
  }
}
