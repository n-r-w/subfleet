import { describe, expect, it } from 'vitest';
import type { TranscriptEntry, TranscriptSubagentCall } from '../api/types';
import {
  abbreviateHomePath,
  buildEntryPreview,
  formatCount,
  formatToolArgument,
  hasExpandableTranscriptBody,
  hasSubagentCallBody,
  hasWorkflowCallBody,
  nativeWaitSummary,
  stoppedChat,
  subagentCallPreview,
  workflowCallPreview,
} from './format';

it.each([
  ['/home/ann', '~'],
  ['/home/ann/code', '~/code'],
  ['/home/anna/code', '/home/anna/code'],
  ['/tmp', '/tmp'],
])('abbreviates only paths under home: %s', (path, expected) => {
  expect(abbreviateHomePath(path, '/home/ann')).toBe(expected);
  expect(abbreviateHomePath(path, undefined)).toBe(path);
});
// Only a count of one uses the singular label.
it.each([
  [0, '0 commands'],
  [1, '1 command'],
  [2, '2 commands'],
])('formats a count of %i', (count, expected) => {
  // Act and assert the formatted count.
  expect(formatCount(count, 'command', 'commands')).toBe(expected);
});

// The canonical argument value preserves significant whitespace and makes empty strings searchable.
it('formats string arguments on the same line boundaries as Find', () => {
  // Act and assert canonical text.
  expect(formatToolArgument('one\r\ntwo\rthree')).toBe('one\ntwo\nthree');
  expect(formatToolArgument('')).toBe('""');
});

// A tool summary can carry only the server preview and still open its detail.
it('prefers the server preview and allows a deferred tool with no inline body to expand', () => {
  // Arrange a deferred summary and a live inline fallback.
  const entry: TranscriptEntry = {
    index: 4,
    kind: 'tool',
    hidden: false,
    turn_number: 1,
    created_at: '2026-01-01T00:00:00Z',
    status: 'success',
    tool_name: 'read',
    tool_preview: 'canonical preview',
    tool_payload_deferred: true,
  };
  // Act and assert the summary and live preview paths.
  expect(buildEntryPreview({ ...entry, subject: 'client fallback' }, {})).toContain(
    'canonical preview',
  );
  expect(hasExpandableTranscriptBody(entry)).toBe(true);
  expect(
    buildEntryPreview({ ...entry, tool_preview: undefined, subject: 'client fallback' }, {}),
  ).toContain('client fallback');
});

// Empty and pending reads stay compact; an empty search can still explain its filter.
it('distinguishes a pending workflow read from an exhausted search', () => {
  // Arrange initial, empty and filtered results.
  const pending = { op: 'workflow_inspect', state: 'pending', cwd: '/repo' } as const;
  const empty = { op: 'workflow_find', state: 'succeeded', runs: [] } as const;
  const emptySearch = { ...empty, runs: [] };
  // Act and assert the resulting labels and disclosure affordances.
  expect(workflowCallPreview(pending).title).toBe('Workflow · Inspect');
  expect(hasWorkflowCallBody(pending)).toBe(false);
  expect(hasWorkflowCallBody({ op: pending.op, state: 'succeeded', successor_id: 'opaque' })).toBe(
    false,
  );
  expect(
    workflowCallPreview({ ...pending, state: 'succeeded', raw_result: 'Unparsed\n  reply' }).detail,
  ).toBe('Unparsed reply');
  expect(workflowCallPreview(emptySearch).title).toBe('Workflows · None active');
  expect(hasWorkflowCallBody(emptySearch)).toBe(false);
  expect(hasWorkflowCallBody({ ...emptySearch, cwd: '/repo' })).toBe(true);
});

// A failed native response can carry diagnostic JSON, but it does not belong in the preview.
it('builds subagent previews from structured fields rather than wire content', () => {
  // Arrange setup and stop results plus complete but unstructured failure diagnostics.
  const flags = {
    list_parsed: false,
    status_parsed: false,
    wait_parsed: false,
    wait_timeout: false,
  };
  const secret = '{"orchestrator_token":"fixture-secret"}';

  // Act by formatting the compact rows.
  const setup = subagentCallPreview(
    { ...flags, op: 'init', state: 'succeeded', raw_result: secret },
    {},
  );
  const failed = subagentCallPreview(
    { ...flags, op: 'subagent_start', state: 'failed', error_text: secret },
    {},
  );
  const stopped = subagentCallPreview(
    {
      ...flags,
      op: 'subagent_stop',
      state: 'succeeded',
      target_session_id: 'sf-1',
      stop_outcome: 'completed',
    },
    { 'sf-1': 'coder' },
  );

  // Assert titles carry useful context but never display the wire payload.
  expect(setup).toEqual({ title: 'Setup', detail: '' });
  expect(failed).toEqual({ title: 'Start', detail: '' });
  expect(stopped).toEqual({ title: 'Stop · coder', detail: '' });
});

// Empty parsed subagent discovery/status stay flat, while multi-target waits remain expandable.
it('expands subagent calls only when body content is present', () => {
  // Arrange empty parsed results and a pending multi-target wait.
  const flags = {
    list_parsed: false,
    status_parsed: false,
    wait_parsed: false,
    wait_timeout: false,
  };
  const emptyList: TranscriptSubagentCall = {
    ...flags,
    op: 'subagent_list',
    state: 'succeeded',
    list_parsed: true,
    list_items: [],
  };
  const emptyStatus: TranscriptSubagentCall = {
    ...flags,
    op: 'subagent_status',
    state: 'succeeded',
    status_parsed: true,
    sessions: [],
  };
  const emptyWait: TranscriptSubagentCall = {
    ...flags,
    op: 'subagent_wait',
    state: 'succeeded',
    wait_parsed: true,
    wait_results: [],
  };
  const timedOutWait: TranscriptSubagentCall = {
    ...flags,
    op: 'subagent_wait',
    state: 'succeeded',
    wait_parsed: true,
    wait_timeout: true,
  };
  const multiTargetWait: TranscriptSubagentCall = {
    ...flags,
    op: 'subagent_wait',
    state: 'pending',
    session_ids: ['sf-1', 'sf-2'],
  };

  const allInactive = { ...emptyWait, wait_inactive_session_ids: ['sf-1'] };

  // Act and assert expandability for each shape.
  expect(hasSubagentCallBody(allInactive)).toBe(true);
  expect(hasSubagentCallBody(emptyList)).toBe(false);
  expect(hasSubagentCallBody(emptyStatus)).toBe(false);
  expect(hasSubagentCallBody(emptyWait)).toBe(false);
  expect(hasSubagentCallBody(timedOutWait)).toBe(true);
  expect(nativeWaitSummary(timedOutWait)).toMatchObject({
    callState: 'succeeded',
    note: { label: 'Timed out', state: 'timed_out' },
    badge: { label: 'Timed out', state: 'timed_out' },
  });
  expect(hasSubagentCallBody(multiTargetWait)).toBe(true);
  expect(subagentCallPreview(multiTargetWait, { 'sf-1': 'coder' })).toEqual({
    title: 'Wait',
    detail: 'coder, Subagent',
  });
});

describe('buildEntryPreview', () => {
  // Tool previews choose context independently of name and failure status.
  it('prefers tool detail, then bounded arguments, then uncut single-line output', () => {
    // Arrange a result with no useful arguments.
    const entry: TranscriptEntry = {
      index: 1,
      kind: 'tool',
      created_at: '',
      turn_number: 1,
      hidden: false,
      status: 'failure',
      tool_name: 'read',
      tool_state: 'failed',
      result: 'a\r\nb'.repeat(300),
    };
    // Act supply argument and subject variants.
    const args = { ...entry, tool_args: [{ key: 'code', value: 'run'.repeat(300) }] };
    const excerpt = buildEntryPreview(args, {});
    // Assert selection and truncation policy without redundant status text.
    expect(buildEntryPreview(entry, {})).toBe(`read · ${'a b'.repeat(300)}`);
    expect(excerpt).toContain('code');
    expect(excerpt).toContain('run');
    expect(excerpt.length).toBeLessThan(550);
    expect(buildEntryPreview({ ...args, detail: ' src/file ' }, {})).toBe('read · src/file');
  });

  // Verifies long single-line previews stay intact past 110 chars so CSS handles width-based ellipsis, and outcome precedes event_kind.
  it('preserves full preview text for CSS truncation and prefers semantic outcome over event_kind', () => {
    const longText =
      'Uncovered conditional logic detected in the web controller mapping implementation, specifically around flag evaluation and nested parent session hierarchy handling across paginated orchestrator trees.';
    const thinkingEntry: TranscriptEntry = {
      index: 0,
      kind: 'thinking',
      hidden: false,
      turn_number: 1,
      created_at: '2026-12-17T14:00:00Z',
      status: 'info',
      event_kind: 'output',
      text: longText,
    };

    expect(buildEntryPreview(thinkingEntry, {})).toBe(longText);
    expect(buildEntryPreview({ ...thinkingEntry, text: undefined }, {})).toBe('');
    expect(buildEntryPreview({ ...thinkingEntry, text: 'a\nb'.repeat(300) }, {})).toBe(
      'a b'.repeat(300),
    );

    const otherFinished: TranscriptEntry = {
      index: 1,
      kind: 'turn_finished_other',
      hidden: false,
      turn_number: 1,
      created_at: '2026-12-17T14:00:01Z',
      status: 'info',
      event_kind: 'turn_finished',
      outcome: 'timed_out',
    };

    expect(buildEntryPreview(otherFinished, {})).toBe('timed_out');
  });
});

describe('stoppedChat', () => {
  it('recognizes both released and retained ready stopped chats without errors', () => {
    expect(
      stoppedChat({ status: 'released', outcome: 'stopped', revision: 1, epoch: 1 } as never),
    ).toBe(true);
    expect(
      stoppedChat({ status: 'ready', outcome: 'stopped', revision: 1, epoch: 1 } as never),
    ).toBe(true);
    expect(
      stoppedChat({ status: 'ready', stopped_by: 'user', revision: 1, epoch: 1 } as never),
    ).toBe(true);
    expect(
      stoppedChat({
        status: 'ready',
        outcome: 'stopped',
        error: 'failed',
        revision: 1,
        epoch: 1,
      } as never),
    ).toBe(false);
    expect(
      stoppedChat({ status: 'working', outcome: 'stopped', revision: 1, epoch: 1 } as never),
    ).toBe(false);
  });
});
