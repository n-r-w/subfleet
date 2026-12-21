import { describe, expect, it } from 'vitest';
import type { TranscriptEntry, TranscriptSubagentCall } from '../api/types';
import {
  abbreviateHomePath,
  buildEntryPreview,
  formatElapsed,
  formatShortTime,
  hasSubagentCallBody,
  hasWorkflowCallBody,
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
// Empty and pending reads stay compact; an empty search can still explain its filter.
it('distinguishes a pending workflow read from an exhausted search', () => {
  // Arrange initial, empty and filtered results.
  const pending = { op: 'workflow_inspect', state: 'pending', cwd: '/repo' } as const;
  const empty = { op: 'workflow_find', state: 'succeeded', runs: [] } as const;
  const emptySearch = { ...empty, runs: [] };
  // Act and assert the resulting labels and disclosure affordances.
  expect(workflowCallPreview(pending).title).toBe('Workflow · Inspecting…');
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
  expect(failed).toEqual({ title: 'Start subagent', detail: '' });
  expect(stopped).toEqual({ title: 'Stopped · coder', detail: 'completed' });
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
  expect(hasSubagentCallBody(multiTargetWait)).toBe(true);
  expect(subagentCallPreview(multiTargetWait, { 'sf-1': 'coder' })).toEqual({
    title: 'Waiting',
    detail: 'coder, Subagent',
  });
});

describe('formatElapsed', () => {
  it.each([
    [-100, '0s'],
    [42999, '42s'],
    [59999, '59s'],
    [60000, '1m'],
    [615000, '10m'],
    [775000, '12m'],
    [3599999, '59m'],
    [3600000, '1h 0m'],
    [4320000, '1h 12m'],
  ] as const)('formats %i milliseconds as %s', (ms, expected) => {
    expect(formatElapsed(ms)).toBe(expected);
  });
});

describe('formatShortTime', () => {
  // Verifies Finding #8: same local calendar day renders time-only while prior days include month and day.
  it('renders time-only for today and includes month and day for prior days', () => {
    const referenceNow = new Date(2026, 11, 17, 15, 30, 0); // Dec 17, 2026 15:30:00 local
    const sameDay = new Date(2026, 11, 17, 9, 5, 42);
    const priorDaySameYear = new Date(2026, 11, 15, 14, 22, 10);
    const priorYear = new Date(2025, 10, 3, 8, 15, 0);

    const sameDayFormatted = formatShortTime(sameDay.toISOString(), referenceNow);
    const priorDayFormatted = formatShortTime(priorDaySameYear.toISOString(), referenceNow);
    const priorYearFormatted = formatShortTime(priorYear.toISOString(), referenceNow);

    const expectedSameDay = sameDay.toLocaleTimeString(undefined, {
      hour: '2-digit',
      minute: '2-digit',
      second: '2-digit',
      hour12: false,
    });
    const expectedPriorDay = priorDaySameYear.toLocaleString(undefined, {
      month: 'short',
      day: '2-digit',
      hour: '2-digit',
      minute: '2-digit',
      hour12: false,
    });
    const expectedPriorYear = priorYear.toLocaleString(undefined, {
      year: 'numeric',
      month: 'short',
      day: '2-digit',
      hour: '2-digit',
      minute: '2-digit',
      hour12: false,
    });

    expect(sameDayFormatted).toBe(expectedSameDay);
    expect(priorDayFormatted).toBe(expectedPriorDay);
    expect(priorDayFormatted).not.toBe(
      priorDaySameYear.toLocaleTimeString(undefined, {
        hour: '2-digit',
        minute: '2-digit',
        second: '2-digit',
        hour12: false,
      }),
    );
    expect(priorYearFormatted).toBe(expectedPriorYear);
  });

  it('handles empty and invalid timestamps gracefully', () => {
    expect(formatShortTime(undefined)).toBe('');
    expect(formatShortTime('not-a-date')).toBe('not-a-date');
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
    // Assert selection and truncation policy.
    expect(buildEntryPreview(entry, {})).toBe(`read (failed) — ${'a b'.repeat(300)}`);
    expect(excerpt).toContain('code');
    expect(excerpt).toContain('run');
    expect(excerpt.length).toBeLessThan(550);
    expect(buildEntryPreview({ ...args, detail: ' src/file ' }, {})).toBe(
      'read (failed) — src/file',
    );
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
