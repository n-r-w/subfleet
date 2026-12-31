import { expect, it } from 'vitest';
import type { Activity, TaskSnapshot } from '../api/types';
import { detail } from '../test/fixtures';
import { appendActivity, taskState } from './taskHistory';
import { joinTaskPage, revalidateTaskWindow } from './taskWindow';

// A bounded repair or a live update settles the entire ordinary attempt, not adjacent corrections.
it.each(['live', 'repair', 'return'] as const)('settles a retained group via %s', (route) => {
  // Arrange a claim larger than one page and an unrelated correction in the same attempt.
  const exception = { status: 'not_delivered', diagnostic: 'Could not start' } as const;
  const posted = (cursor: number, origin: 'ordinary' | 'steer'): Activity => ({
    cursor,
    kind: origin === 'ordinary' ? 'ordinary_posted' : 'steer_posted',
    created_at: '2026-01-01T00:00:00Z',
    outgoing: {
      origin,
      attempt_id: 3,
      item_id: String(cursor),
      operation_id: String(cursor),
      text: 'Instruction',
      file_links: [],
      images: [],
      pending_delivery: origin === 'ordinary',
    },
  });
  const members = Array.from({ length: 60 }, (_, i) => posted(i + 2, 'ordinary'));
  const correction = posted(1, 'steer');
  const state = cut(61, [correction, ...members], true);
  const witness = posted(61, 'ordinary');
  if (witness.outgoing)
    witness.outgoing = { ...witness.outgoing, exception, pending_delivery: false };
  // Act with a cursor-bearing live change or an authoritative bounded page.
  const result =
    route === 'live'
      ? appendActivity(state, {
          cursor: 500,
          kind: 'outgoing_change',
          created_at: witness.created_at,
          outgoing_change: { origin: 'ordinary', attempt_id: 3, exception },
        })
      : revalidateTaskWindow(
          state,
          {
            ...detail,
            cursor: 500,
            timeline: route === 'repair' ? [witness] : [],
            has_before: true,
            count_before: 60,
            count_within: Number(route === 'repair'),
            count_after: 300,
            history_indices: route === 'repair' ? [60] : [],
            returned_attempt_id: route === 'return' ? 3 : undefined,
          } as TaskSnapshot,
          61,
          1,
        );
  // Assert that neither an unreturned member nor a fake activity row survives the update.
  expect(result?.timeline.first()).toEqual(correction);
  expect(result?.timeline.size).toBe(route === 'return' ? 1 : 61);
  if (route !== 'return')
    expect(
      result?.timeline
        .skip(1)
        .map((row) => row.outgoing?.exception)
        .toArray(),
    ).toEqual(Array(60).fill(exception));
  if (route === 'live') expect(result?.historyWindow).toEqual(state.historyWindow);
});

// A wide prose fold replaces only its own live prefix and can be followed by a newer delta.
it.each([false, true])(
  'merges authoritative prose without dropping interleaved facts (older=%s)',
  (older) => {
    // Arrange an interleaved event, a live prefix, and a delta racing the page read.
    const prose = (cursor: number, text: string, delta = true): Activity => ({
      cursor,
      kind: 'text',
      created_at: '2026-01-01T00:00:00Z',
      chat: { attempt_id: 1, item_id: 'answer', text, delta },
    });
    const tool = { ...prose(2, ''), kind: 'tool_call', chat: { attempt_id: 1, item_id: 'tool' } };
    const state = cut(7, [prose(1, 'A'), tool, prose(3, 'B'), prose(7, 'D')]);
    const page = (row: Activity): TaskSnapshot =>
      ({
        ...detail,
        cursor: 7,
        timeline: [row],
        has_before: true,
        has_after: true,
        count_before: 0,
        count_within: 4,
        count_after: 1,
        history_indices: [0],
      }) as TaskSnapshot;
    // Act on the fold, then a later-arriving shorter fold of the same item.
    const folded = { ...prose(1, 'ABC', false), end_cursor: 6 };
    const merged = joinTaskPage(state, page(folded), older, 1);
    const stale = joinTaskPage(merged, page({ ...prose(1, 'AB', false), end_cursor: 3 }), older, 2);
    // Assert unrelated facts and the overtaking delta survive without duplication.
    expect(stale.timeline.toArray()).toEqual([folded, tool, prose(7, 'D')]);
    expect(stale.history.rows.first()?.chat?.text).toBe('ABCD');
    expect(cut(6, [folded, tool]).loadedBounds.lastCursor).toBe(6);
  },
);

// Build a small chronological task cut with a matching rank for each cursor.
function cut(cursor: number, timeline: Activity[], hasAfter = false) {
  return taskState({
    ...detail,
    cursor,
    timeline,
    has_after: hasAfter,
    count_before: 0,
    count_within: timeline.length,
    count_after: Number(hasAfter),
    history_indices: timeline.map((_, index) => index),
  } as TaskSnapshot);
}

// A split background summary remains incomplete when a result arrives without its marker.
it('preserves background detail deferral and keeps unkeyed occurrences separate', () => {
  // Arrange a split keyed invocation and an unrelated unkeyed tool that reuses its item ID.
  const call: Activity = {
    cursor: 9,
    kind: 'tool_call',
    created_at: '2026-01-01T00:00:00Z',
    chat: {
      attempt_id: 1,
      item_id: 'invoke',
      tool_id: 'one',
      tool_background: true,
      tool_payload_deferred: true,
    },
  };
  const unkeyed = { ...call, cursor: 10, chat: { attempt_id: 1, item_id: 'invoke', tool_id: '' } };
  const state = cut(10, [call, unkeyed]);
  // Act on the post-gap result and a distinct result that does not carry a native key.
  const withResult = appendActivity(state, {
    ...call,
    cursor: 11,
    kind: 'tool_result',
    chat: { attempt_id: 1, item_id: 'invoke', tool_id: 'one', tool_args: {} },
  });
  const merged = appendActivity(withResult, { ...unkeyed, cursor: 12, kind: 'tool_result' });
  // Assert the incomplete logical payload still needs detail, and empty arguments are explicit.
  expect(merged?.history.rows.first()?.chat).toMatchObject({
    tool_background: true,
    tool_payload_deferred: true,
    tool_args: {},
  });
  expect(merged?.history.rows.toArray().map((row) => row.firstDisplayCursor)).toEqual([9, 10, 12]);
});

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
  const state = cut(2, [call, newer]);
  // Act on a same-cursor correction below the resume cursor.
  const retracted = appendActivity(state, { ...call, hidden: true });
  // Assert snapshot parity and that the raw cursor is still addressable.
  const displayedNewer = { ...newer, firstDisplayCursor: newer.cursor };
  expect(retracted?.history.rows.toArray()).toEqual([displayedNewer]);
  expect(retracted?.timeline.size).toBe(2);
  expect(retracted?.transportCursor).toBe(2);
  expect(cut(2, [{ ...call, hidden: true }, newer]).history.rows.toArray()).toEqual([
    displayedNewer,
  ]);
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
  const head = cut(20, [row], true);
  // Act on a live append, then on a correction to the original row.
  const live = appendActivity(head, { ...row, cursor: 21, kind: 'turn_finished' });
  const amended = appendActivity(live, { ...row, hidden: true });
  // Assert that only the correction changed the displayed window.
  expect(live?.timeline.toArray()).toEqual([row]);
  expect(amended?.history.rows.size).toBe(0);
  expect(amended?.transportCursor).toBe(21);
});

// Child completion can arrive beyond the loaded page after the script has returned.
it('keeps detached nested outcomes across an overlapping prepend', () => {
  // Arrange a retained script with an unfinished command.
  const child = { id: 'one', name: 'bash', state: 'pending' as const };
  const call = {
    cursor: 2,
    kind: 'tool_call',
    created_at: detail.task.created_at,
    chat: {
      attempt_id: 1,
      item_id: 'invoke',
      tool_id: 'script',
      tool: 'codemode',
      nested_tools: [child],
      tool_payload_deferred: true,
    },
  } satisfies Activity;
  const state = cut(4, [call], true);
  const completed_at = '2026-01-01T00:01:00Z';
  const nested_tools = [{ ...child, state: 'failed' as const }];

  // Act on a child-only marker and then an older snapshot of the same script.
  const updated = appendActivity(state, {
    ...call,
    cursor: 5,
    completed_at,
    chat: { ...call.chat, item_id: 'update', tool_anchor_cursor: 2, nested_tools },
  });
  if (!updated) throw new Error('Expected retained history');
  const prepended = joinTaskPage(
    updated,
    {
      ...detail,
      cursor: 4,
      has_after: true,
      timeline: [{ cursor: 1, kind: 'turn_started', created_at: call.created_at }, call],
      count_before: 0,
      count_within: 2,
      count_after: 2,
      history_indices: [0, 1],
    } as TaskSnapshot,
    true,
    1,
  );

  // Assert the failure stays on the returned script without attaching the live tail.
  const expected = { firstDisplayCursor: 2, completed_at, chat: { nested_tools } };
  expect(updated.history.rows.toArray()).toMatchObject([expected]);
  expect(updated.loadedBounds).toEqual(state.loadedBounds);
  expect(prepended.history.rows.last()).toMatchObject(expected);
});

// A detached background confirmation survives a marker-free result and a historical prepend.
it('keeps the background marker on the retained invocation across an overlapping prepend', () => {
  // Arrange two attempts that reuse a tool ID in a historical window.
  const call = {
    cursor: 2,
    kind: 'tool_call',
    created_at: detail.task.created_at,
    chat: { attempt_id: 1, item_id: 'invoke', tool_id: 'shared' },
  } satisfies Activity;
  const other = { ...call, cursor: 3, chat: { ...call.chat, attempt_id: 2 } };
  const state = cut(4, [call, other], true);

  // Act on confirmation of the original invocation and its marker-free result.
  const confirmed = appendActivity(state, {
    ...call,
    cursor: 5,
    chat: { ...call.chat, item_id: 'confirmation', tool_background: true },
  });
  // Assert the qualifier switches on without moving the invocation or its logical window.
  expect(confirmed?.timeline.first()?.chat?.tool_background).toBe(true);
  expect(confirmed?.history.rows.first()).toMatchObject({
    cursor: 2,
    firstDisplayCursor: 2,
    chat: { tool_background: true },
  });
  expect(confirmed?.loadedBounds).toEqual(state.loadedBounds);
  const settled = appendActivity(confirmed, { ...call, cursor: 6, kind: 'tool_result' });
  if (!settled) throw new Error('Expected retained history');
  expect(settled.history.rows.first()).toMatchObject({
    cursor: 6,
    firstDisplayCursor: 2,
    chat: { tool_background: true },
  });
  expect(settled.loadedBounds).toEqual(state.loadedBounds);

  // Act by prepending an older page that overlaps the original, unmarked invocation.
  const prepended = joinTaskPage(
    settled,
    {
      ...detail,
      cursor: 6,
      has_after: true,
      timeline: [{ cursor: 1, kind: 'turn_started', created_at: call.created_at }, call],
      count_before: 0,
      count_within: 2,
      count_after: 2,
      history_indices: [0, 1],
    } as TaskSnapshot,
    true,
    1,
  );
  // Assert only the older edge moves; the same-attempt result and its background context survive.
  expect(prepended.history.rows.find((row) => row.chat?.attempt_id === 1)).toMatchObject({
    cursor: 6,
    firstDisplayCursor: 2,
    chat: { tool_background: true },
  });
  const unaffected = prepended.history.rows.find((row) => row.chat?.attempt_id === 2);
  expect(unaffected).toMatchObject(other);
  expect(unaffected?.chat?.tool_background).toBeUndefined();
  expect(prepended.loadedBounds).toEqual({ firstCursor: 1, lastCursor: 3 });
});

// Identical commands retain distinct invocation rows when their background results arrive in reverse order.
it('folds background confirmations and out-of-order results into the original tools', () => {
  // Arrange two calls with identical commands but different IDs and start stamps.
  const args = { command: 'make check', background: true };
  const first = {
    cursor: 1,
    kind: 'tool_call',
    created_at: '2026-01-01T00:00:00Z',
    chat: {
      attempt_id: 1,
      item_id: 'invoke-1',
      tool_id: 'one',
      tool: 'bash',
      tool_args: args,
      tool_subject: 'make check',
    },
  } satisfies Activity;
  const second = {
    ...first,
    cursor: 2,
    created_at: '2026-01-01T00:00:01Z',
    chat: { ...first.chat, item_id: 'invoke-2', tool_id: 'two' },
  } satisfies Activity;
  const firstConfirmed: Activity = {
    ...first,
    cursor: 3,
    created_at: '2026-01-01T00:00:02Z',
    chat: {
      ...first.chat,
      tool_background: true,
      tool_args: {},
      tool_subject: '',
    },
  };
  const secondConfirmed = {
    ...second,
    cursor: 4,
    created_at: '2026-01-01T00:00:03Z',
    chat: { attempt_id: 1, item_id: 'confirmation-2', tool_id: 'two', tool_background: true },
  } satisfies Activity;
  const started = cut(2, [first, second]);
  const invocation = (call: Activity) => ({
    created_at: call.created_at,
    chat: {
      tool_id: call.chat?.tool_id,
      tool_args: args,
      tool_subject: 'make check',
      tool_background: true,
    },
  });

  // Act by receiving both confirmations, with empty and omitted invocation input respectively.
  const confirmed = appendActivity(appendActivity(started, firstConfirmed), secondConfirmed);
  // Assert that neither confirmation creates another row or replaces the invocation input.
  const firstPending = { ...invocation(first), kind: 'tool_call' };
  expect(confirmed?.history.rows.toArray()).toMatchObject([
    firstPending,
    { ...invocation(second), kind: 'tool_call' },
  ]);

  // Act by finishing the second command first, followed by the first command.
  const fast: Activity = {
    ...secondConfirmed,
    cursor: 5,
    kind: 'tool_result',
    created_at: '2026-01-01T00:00:04Z',
    chat: {
      ...secondConfirmed.chat,
      tool_background: undefined,
      tool_failed: true,
      text: 'fast error',
    },
  };
  const slow: Activity = {
    ...firstConfirmed,
    cursor: 6,
    kind: 'tool_result',
    created_at: '2026-01-01T00:00:06Z',
    completed_at: '2026-01-01T00:00:05Z',
    chat: {
      attempt_id: 1,
      item_id: 'result-1',
      tool_id: 'one',
      tool_failed: false,
      text: 'slow output',
    },
  };
  const fastDone = appendActivity(confirmed, fast);
  const allDone = appendActivity(fastDone, slow);
  // Assert that the newer results settle only their matching rows and preserve their first display cursors.
  const fastResult = {
    ...invocation(second),
    firstDisplayCursor: second.cursor,
    cursor: fast.cursor,
    kind: 'tool_result',
    completed_at: fast.created_at,
    chat: { ...invocation(second).chat, tool_failed: true, text: 'fast error' },
  };
  expect(fastDone?.history.rows.toArray()).toMatchObject([firstPending, fastResult]);
  expect(allDone?.history.rows.toArray()).toMatchObject([
    {
      ...invocation(first),
      firstDisplayCursor: first.cursor,
      cursor: slow.cursor,
      kind: 'tool_result',
      completed_at: slow.completed_at,
      chat: { ...invocation(first).chat, tool_failed: false, text: 'slow output' },
    },
    fastResult,
  ]);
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
  const state = cut(1, [call]);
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
  const state = cut(1, [result]);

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
  const state = cut(1, [call]);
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
  const terminalPage = cut(2, [replacement]);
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

// Direct-child settlements have a chronological row independent of the action.
it('keeps direct-child settlement chronological when its action is corrected', () => {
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
  const state = cut(3, [priorFinish, launch]);

  // Act by streaming the matching failed child settlement and then an action update.
  const child = {
    session_id: 'sf-1',
    agent: 'coder',
    description: 'Track A',
    prompt_number: 2,
    outcome: 'failed' as const,
    response: '',
  };
  const settled = appendActivity(state, {
    ...base,
    cursor: 4,
    kind: 'turn_finished',
    child_settlement: child,
  });
  const afterUpdate = appendActivity(settled, {
    ...launch,
    cursor: 5,
    action: { ...launchAction, returned: 5 },
  });

  // Assert each record remains independent and the empty response survives.
  expect(afterUpdate?.history.rows.size).toBe(3);
  expect(afterUpdate?.history.rows.get(1)?.action?.returned).toBe(5);
  expect(afterUpdate?.history.rows.get(2)?.child_settlement).toEqual(child);
});
