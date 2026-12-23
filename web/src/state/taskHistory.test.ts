import { expect, it } from 'vitest';
import type { Activity, TaskSnapshot } from '../api/types';
import { detail } from '../test/shell';
import { appendActivity, taskState } from './taskHistory';

// A server correction updates saved activity without changing its resume cursor.
it('retracts and restores the same visible invocation on live corrections', () => {
  // Arrange a pending invocation followed by a newer task fact.
  const call: Activity = {
    cursor: 1,
    created_at: '2026-01-01T00:00:00Z',
    kind: 'tool_call',
    chat: { attempt_id: 1, item_id: 'invoke', tool_id: 'one', tool: 'workflow_transition' },
  };
  const newer = { ...call, chat: undefined, cursor: 2, kind: 'turn_started' };
  const state = taskState({ ...detail, cursor: 2, timeline: [call, newer] } as TaskSnapshot);
  // Act on a same-cursor correction below the resume cursor.
  const retracted = appendActivity(state, { ...call, hidden: true });
  // Assert snapshot parity and that the raw cursor is still addressable.
  expect(retracted?.history.rows.toArray()).toEqual([newer]);
  expect(retracted?.timeline.size).toBe(2);
  expect(retracted?.transportCursor).toBe(2);
  expect(
    taskState({
      ...detail,
      cursor: 2,
      timeline: [{ ...call, hidden: true }, newer],
    } as TaskSnapshot).history.rows.toArray(),
  ).toEqual([newer]);
  // Act on a correction releasing the match.
  const restored = appendActivity(retracted, { ...call, hidden: false });
  // Assert it returns in the original order.
  expect(restored?.history.rows.map((row) => row.cursor).toArray()).toEqual([1, 2]);
});

// Detached history accepts corrections, but not live rows outside its page.
it('keeps keyed corrections in the window and advances transport past discarded facts', () => {
  // Arrange a historical window whose transport is already at the live cut.
  const row: Activity = {
    cursor: 1,
    created_at: '2026-01-01T00:00:00Z',
    kind: 'tool_call',
    chat: { attempt_id: 1, item_id: 'invoke', tool_id: 'one' },
  };
  const head = taskState({
    ...detail,
    cursor: 20,
    has_after: true,
    timeline: [row],
  } as TaskSnapshot);
  // Act on a live append, then on a correction to the original row.
  const live = appendActivity(head, { ...row, cursor: 21, kind: 'turn_finished' });
  const amended = appendActivity(live, { ...row, hidden: true });
  // Assert that only the correction changed the displayed window.
  expect(live?.timeline.toArray()).toEqual([row]);
  expect(amended?.history.rows.size).toBe(0);
  expect(amended?.transportCursor).toBe(21);
});

// A live subagent result retains omitted input and discards explicitly replaced input.
it('folds structured subagent outcomes without losing invocation input', () => {
  // Arrange a pending start carrying typed arguments.
  const flags = {
    list_parsed: false,
    status_parsed: false,
    wait_parsed: false,
    wait_timeout: false,
  };
  const call = {
    created_at: '2026-01-01T00:00:00Z',
    cursor: 1,
    kind: 'tool_call',
    chat: { attempt_id: 1, item_id: 'invoke', tool_id: 'start' },
    subagent: {
      ...flags,
      op: 'subagent_start',
      state: 'pending',
      cwd: '/repo',
      target_role: 'coder',
      description: 'Fix',
      prompt: 'Investigate',
    },
  } satisfies Activity;
  const state = taskState({ ...detail, cursor: 1, timeline: [call] } as TaskSnapshot);
  const result = {
    ...call,
    cursor: 2,
    kind: 'tool_result',
    subagent: { ...flags, op: 'subagent_start', state: 'failed', error_text: 'Cannot start' },
  } satisfies Activity;

  // Act with a failed result and then a same-cursor correction.
  const failed = appendActivity(state, result);
  const success = appendActivity(failed, {
    ...result,
    subagent: { ...flags, op: 'subagent_start', state: 'succeeded', started_id: 'sf-1' },
  });

  // Assert only invocation input survives a state change.
  expect(failed?.history.rows.first()?.subagent).toEqual({ ...call.subagent, ...result.subagent });
  expect(success?.history.rows.first()?.subagent).toEqual({
    ...call.subagent,
    state: 'succeeded',
    started_id: 'sf-1',
  });

  // Act with explicitly empty input.
  const replaced = appendActivity(state, { ...result, chat: { ...result.chat, tool_args: {} } });

  // Assert omitted arguments are actually removed.
  expect(replaced?.history.rows.first()?.subagent).toEqual(result.subagent);
});

// A corrected wait result replaces inactive IDs without dropping invocation arguments.
it('does not inherit stale inactive IDs when a wait result changes', () => {
  // Arrange a wait result with an inactive target.
  const result = {
    cursor: 1,
    created_at: '2026-01-01T00:00:00Z',
    kind: 'tool_result',
    chat: { attempt_id: 1, item_id: 'invoke', tool_id: 'wait' },
    subagent: {
      op: 'subagent_wait',
      state: 'succeeded',
      session_ids: ['sf-1'],
      timeout_seconds: 30,
      wait_parsed: true,
      wait_timeout: false,
      list_parsed: false,
      status_parsed: false,
      wait_inactive_session_ids: ['sf-1'],
    },
  } satisfies Activity;
  const state = taskState({ ...detail, cursor: 1, timeline: [result] } as TaskSnapshot);

  // Act with a correction that supplies a result and no inactive sessions.
  const corrected = appendActivity(state, {
    ...result,
    subagent: {
      op: 'subagent_wait',
      state: 'succeeded',
      wait_parsed: true,
      wait_timeout: false,
      list_parsed: false,
      status_parsed: false,
      wait_results: [{ id: 'sf-1', outcome: 'completed', response: '' }],
    },
  });

  // Assert invocation metadata is retained but no old classification survives.
  const call = corrected?.history.rows.first()?.subagent;
  expect(call?.wait_inactive_session_ids).toBeUndefined();
  expect(call?.session_ids).toEqual(['sf-1']);
  expect(call?.timeout_seconds).toBe(30);
  expect(call?.wait_results).toEqual([{ id: 'sf-1', outcome: 'completed', response: '' }]);
});

// Terminal presentation preserves invocation context and consumes explicit false.
it('folds a read result and accepts a same-cursor outcome correction', () => {
  // Arrange a pending call with its canonical identity and directory.
  const call: Activity = {
    cursor: 1,
    created_at: '2026-01-01T00:00:00Z',
    kind: 'tool_call',
    chat: {
      attempt_id: 1,
      item_id: 'invoke',
      tool_id: 'one',
      tool: 'workflow_find',
      tool_subject: '/repo',
      tool_args: { cwd: '/repo' },
      tool_server: 'subfleet',
    },
    workflow_call: { op: 'workflow_find', state: 'pending', cwd: '/repo' },
  };
  const state = taskState({ ...detail, cursor: 1, timeline: [call] } as TaskSnapshot);
  const result = {
    ...call,
    cursor: 2,
    created_at: '2026-01-01T00:00:10Z',
    kind: 'tool_result',
    chat: { attempt_id: 1, item_id: 'invoke', tool_id: 'one', tool_failed: true },
    workflow_call: { op: 'workflow_find', state: 'failed', error_text: 'Cannot search' },
  } satisfies Activity;
  // Act with a terminal result and a corrected outcome at the same cursor.
  const failed = appendActivity(state, result);
  const succeeded = appendActivity(failed, {
    ...result,
    chat: { ...result.chat, tool_failed: false },
    workflow_call: { op: 'workflow_find', state: 'succeeded', runs: [] },
  });
  // Assert the result replaced stale failure but retained call context.
  expect(failed?.history.rows.first()?.chat?.tool_failed).toBe(true);
  expect(succeeded?.history.rows.first()).toMatchObject({
    created_at: call.created_at,
    completed_at: result.created_at,
  });
  expect(state.history.rows.first()?.completed_at).toBeUndefined();
  expect(succeeded?.history.rows.first()?.chat).toMatchObject({
    tool_server: 'subfleet',
    tool_failed: false,
  });
  expect(succeeded?.history.rows.first()?.workflow_call).toEqual({
    op: 'workflow_find',
    state: 'succeeded',
    cwd: '/repo',
    runs: [],
  });
  expect(succeeded?.history.rows.first()?.chat?.tool_subject).toBe('/repo');

  // Act with an explicit replacement that removes the original directory.
  const replacement: Activity = {
    ...result,
    chat: { ...result.chat, tool_args: {}, tool_failed: false },
    workflow_call: { op: 'workflow_find', state: 'succeeded', runs: [] },
  };
  const replaced = appendActivity(state, replacement)?.history.rows.first();
  const corrected = appendActivity(failed, replacement)?.history.rows.first();
  // Assert settled context is the same with and without the older call, including after correction.
  const terminalPage = taskState({ ...detail, cursor: 2, timeline: [replacement] } as TaskSnapshot);
  expect(corrected).toEqual(replaced);
  expect(replaced?.workflow_call).toEqual(terminalPage.history.rows.first()?.workflow_call);
  expect(replaced?.chat?.tool_subject).toBeUndefined();
  expect(replaced?.chat?.tool_args).toEqual({});
  expect(terminalPage.history.rows.first()?.completed_at).toBeUndefined();

  // Act with a correction explicitly omitting the previously recorded authoritative completion.
  const completed_at = '2026-01-01T00:00:12Z';
  const authoritative = appendActivity(state, { ...result, completed_at });
  // Assert replay cannot replace the authoritative completion with the result's fallback time.
  expect(
    appendActivity(authoritative, { ...replacement, completed_at: undefined })?.history.rows.first()
      ?.completed_at,
  ).toBe(completed_at);
});

// Subagent turn completions fold into their matching start/send action while unmatched completions stay visible.
it('folds subagent turn_finished into its matching delegation row and preserves standalone completions', () => {
  // Arrange an earlier standalone completion followed by a matched start and completion pair.
  const base = { created_at: '2026-01-01T00:00:00Z' };
  const priorFinish: Activity = {
    ...base,
    cursor: 1,
    kind: 'turn_finished',
    session_id: 'sf-1',
    prompt_number: 1,
    outcome: 'completed',
  };
  const launchAction = {
    id: 'start-2',
    owner: 'task',
    tool: 'subagent_start' as const,
    target_id: 'sf-1',
    target_prompt: 2,
    invoked: 2,
    invoked_at: base.created_at,
    returned: 3,
    timeout_seconds: 0,
    targets: [],
  };
  const launch: Activity = {
    ...base,
    cursor: 2,
    kind: 'tool_call',
    action: launchAction,
  };
  const state = taskState({
    ...detail,
    cursor: 3,
    timeline: [priorFinish, launch],
  } as TaskSnapshot);

  // Act by streaming the matching failed turn_finished and then an action update.
  const settled = appendActivity(state, {
    ...base,
    cursor: 4,
    kind: 'turn_finished',
    session_id: 'sf-1',
    prompt_number: 2,
    outcome: 'failed',
  });
  const afterUpdate = appendActivity(settled, {
    ...launch,
    cursor: 5,
    action: { ...launchAction, returned: 5 },
  });

  // Assert the prior unmatched completion stays standalone while the matched pair folds into one row.
  expect(settled?.history.rows.size).toBe(2);
  expect(settled?.history.rows.get(0)?.kind).toBe('turn_finished');
  expect(settled?.history.rows.get(1)?.action?.id).toBe('start-2');
  expect(settled?.history.rows.get(1)?.subagent_result).toEqual({
    outcome: 'failed',
    stopped_by: undefined,
    text: undefined,
    error: undefined,
  });
  expect(afterUpdate?.history.rows.size).toBe(2);
  expect(afterUpdate?.history.rows.get(1)?.subagent_result?.outcome).toBe('failed');
});
