import { expect, it } from 'vitest';
import type { Activity, Controls, Receipt, SteeringItem, TaskSnapshot } from '../api/types';
import { controls } from '../test/composer';
import { managed, ready } from '../test/workbench';
import { projectOutgoing } from './outgoingProjection';
import { appendActivity, taskState } from './taskHistory';
import { overlayTask } from './taskWindow';
import type { Operation } from './workbenchJournal';

const accepted = '2026-01-01T12:23:00Z';

// A server projection at a selected cut, with identity and ordering supplied by production types.
function page(fields: Partial<Controls>, timeline: Activity[] = [], cursor = 9): TaskSnapshot {
  return {
    ...managed,
    chat: { ...ready, controls: { ...controls, queue: [], ...fields } },
    timeline,
    cursor,
    has_after: false,
    count_before: 0,
    count_within: timeline.length,
    count_after: 0,
    history_indices: timeline.map((_, i) => i),
  } as TaskSnapshot;
}

// A receipt is only a coordinate until combined with the operation or the authoritative row.
function admission(kind: 'send' | 'queue' | 'steer', fields: Partial<Receipt>): Operation {
  return {
    id: 'admission',
    intent: { kind, task: managed.task.id, body: { text: 'Original' } },
    source: { text: 'Original', images: [] },
    receipt: {
      task_id: managed.task.id,
      kind,
      disposition: 'admitted',
      epoch: 1,
      attempt_id: 1,
      operation_id: 'admission',
      accepted_at: accepted,
      ...fields,
    },
  };
}

// A replay has no Queue body, while a first response supplies retained server attachment IDs.
it('separates a replay preview from an editable provisional Queue row', () => {
  // Arrange an older pinned Queue cut and the same admission in two response forms.
  const state = taskState(page({ queue_revision: 1 }));
  const part = { id: 'server-part', media_type: 'image/png', size: 12, width: 1, height: 1 };
  // Act by projecting the reservations with and without commit metadata.
  const provisional = projectOutgoing(state, [
    admission('queue', { item_id: 4, revision: 1, queue_revision: 2, images: [part] }),
  ]);
  const replay = projectOutgoing(state, [admission('queue', { item_id: 4, revision: 1 })]);
  // Assert that only the commit can support an immediate edit using server part IDs.
  expect(provisional.chat?.controls?.queue[0]).toMatchObject({
    text: 'Original',
    images: [part],
    awaitingControls: false,
  });
  expect(replay.chat?.controls?.queue[0]).toMatchObject({
    text: 'Original',
    awaitingControls: true,
  });
});

// A mutation on another tab owns the correction even if an old initial response reaches this tab later.
it('does not reintroduce a superseded correction from its submission source', () => {
  // Arrange a hydrated correction and a delayed response for its original content.
  const edited: SteeringItem = {
    operation_id: 'admission',
    attempt_id: 1,
    admission_cursor: 10,
    edit_revision: 3,
    text: 'Remote edit',
    images: [],
    sending: false,
    can_edit: true,
    can_withdraw: true,
  };
  const original = admission('steer', { admission_cursor: 10, edit_revision: 0, text: 'Original' });
  // Act against snapshots on either side of a subsequent withdrawal.
  const edit = projectOutgoing(taskState(page({ steering: [edited], steering_total: 1 }, [], 11)), [
    original,
  ]);
  const withdrawn = projectOutgoing(taskState(page({ steering: [], steering_total: 0 }, [], 11)), [
    original,
  ]);
  // Assert edit wins once and withdrawal stays absent.
  expect(edit.chat?.controls?.steering).toEqual([edited]);
  expect(withdrawn.chat?.controls?.steering).toEqual([]);
});

// Claims and safe returns must each have one representation in either arrival order.
it.each(['activity', 'controls'] as const)('hands Queue membership across %s first', (first) => {
  // Arrange a Queue member, its later claim, and a return at a higher revision.
  const item = { id: 4, revision: 1, operation_id: 'admission', text: 'Queued', images: [] };
  const claim: Activity = {
    cursor: 10,
    kind: 'ordinary_posted',
    created_at: accepted,
    outgoing: {
      origin: 'ordinary',
      attempt_id: 1,
      item_id: 'member',
      message_id: item.id,
      operation_id: item.operation_id,
      queue_revision: 2,
      text: item.text,
      images: [],
      file_links: [],
      pending_delivery: true,
    },
  };
  const returning: Activity = {
    cursor: 11,
    kind: 'outgoing_change',
    created_at: accepted,
    outgoing_change: { origin: 'ordinary', attempt_id: 1, queue_revision: 3, returned: true },
  };
  const controlsCut = page({ queue: [{ ...item, revision: 2 }], queue_revision: 3 }, [], 11);
  const queued = taskState(page({ queue: [item], queue_revision: 1 }));
  // Act on history before its controls, then deliver return evidence in the chosen order.
  const claimed = appendActivity(queued, claim);
  if (!claimed) throw new Error('Missing claim');
  const projected = projectOutgoing(claimed, []);
  const intermediate =
    first === 'activity'
      ? appendActivity(claimed, returning)
      : overlayTask(claimed, controlsCut, 1);
  if (!intermediate) throw new Error('Missing return');
  const complete =
    first === 'activity'
      ? overlayTask(intermediate, controlsCut, 1)
      : appendActivity(intermediate, returning);
  if (!complete) throw new Error('Missing return cut');
  // Assert that only the appropriate representation is displayed at each cut.
  expect(projected.chat?.controls?.queue).toEqual([]);
  expect(projected.history.rows.first()?.outgoing?.text).toBe('Queued');
  expect(
    intermediate.history.rows.size +
      (projectOutgoing(intermediate, []).chat?.controls?.queue.length ?? 0),
  ).toBe(1);
  expect(complete.history.rows.size).toBe(0);
  expect(complete.chat?.controls?.queue).toEqual(controlsCut.chat?.controls?.queue);
});

// A revision-only correction edit may not move the activity high-water mark.
it('keeps the newer pinned Steering cut across out-of-order reads at the same cursor', () => {
  // Arrange two independent reads of the same history coordinate.
  const correction: SteeringItem = {
    operation_id: 'correction',
    attempt_id: 1,
    admission_cursor: 8,
    edit_revision: 1,
    text: 'Previous',
    images: [],
    sending: false,
    can_edit: true,
    can_withdraw: true,
  };
  const before = page({ steering: [correction], steering_revision: 1, steering_total: 1 });
  const after = page({
    steering: [{ ...correction, text: 'Edited', edit_revision: 2 }],
    steering_revision: 2,
    steering_total: 1,
  });
  // Act with a newer body in the earlier-started read, then a late stale response.
  const current = overlayTask(taskState(before, undefined, 2), after, 1);
  const late = overlayTask(current, before, 3);
  // Assert history and Steering cuts remain coherent, without restoring stale controls.
  expect(late.chat?.controls?.steering_revision).toBe(2);
  expect(late.chat?.controls?.steering[0]?.text).toBe('Edited');
});

// A direct send returned to the paused queue must not duplicate into the timeline as a provisional row.
it('skips provisional Send projection when the same operation is already returned to controls.queue', () => {
  // Arrange a paused queue containing a returned direct send and its unsettled receipt.
  const returnedItem = {
    id: 4,
    revision: 2,
    operation_id: 'admission',
    text: 'Original',
    images: [],
  };
  const state = taskState(page({ paused: true, queue: [returnedItem], queue_revision: 3 }, [], 9));
  const sendOp = admission('send', {
    item_id: 4,
    placement_cursor: 10,
    delivery: 'preparing',
  });

  // Act by projecting pending operations against the returned-queue snapshot.
  const projected = projectOutgoing(state, [sendOp]);

  // Assert the prompt appears only in the paused queue without a duplicate timeline row.
  expect(projected.timeline.size).toBe(0);
  expect(projected.chat?.controls?.queue).toEqual([returnedItem]);
  expect(projected.chat?.can_send).toBe(true);
});
