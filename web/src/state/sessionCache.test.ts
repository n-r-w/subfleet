import { expect, it } from 'vitest';
import type { WebSessionDetail } from '../api/types';
import { createSessionDetailCache, overlaySession } from './sessionCache';

// A later equal-cursor sample can publish and then clear an intermittent live fault.
it('replaces absent summary values and rejects older equal-cursor samples', () => {
  // Arrange a detailed session with a live fault at a fixed cursor.
  const session = {
    id: 's',
    transcript_cursor: 6,
    status: 'running',
    backend: 'driver',
    has_write_fault: true,
    stopped_by: 'user',
  } as WebSessionDetail;
  const current = createSessionDetailCache({
    session,
    cursor: 9,
    history: [],
    has_after: true,
    has_before: false,
    last_event_seq: 6,
    project_key: 'p',
    subagent_roles: {},
  });
  // Act: apply a fresh summary without the optional fields, followed by a stale one.
  const fresh = overlaySession(
    current,
    { ...session, has_write_fault: false, stopped_by: undefined },
    9,
    2,
  );
  const stale = overlaySession(fresh, session, 9, 1);
  // Assert that only the fresh metadata is visible; detail-only data survives.
  expect(stale.session).toMatchObject({ backend: 'driver', has_write_fault: false });
  expect(stale.session.stopped_by).toBeUndefined();
  expect(stale.history).toBe(current.history);
});
