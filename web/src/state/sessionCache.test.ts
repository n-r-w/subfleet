import { expect, it } from 'vitest';
import type { SessionDetailResponse, WebSessionDetail } from '../api/types';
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
    count_before: 0,
    count_within: 0,
    count_after: 1,
    history_indices: [],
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

// Missing numeric cursors must normalize to zero instead of producing NaN and looping overlays.
it('converges without NaN when cursor or transcript_cursor is omitted', () => {
  // Arrange a cache built from a minimal fixture omitting cursor and transcript_cursor.
  const session = {
    id: 's',
    status: 'running',
  } as WebSessionDetail;
  const current = createSessionDetailCache({
    session,
    history: [],
    has_before: false,
    has_after: false,
    count_before: 0,
    count_within: 0,
    count_after: 0,
    history_indices: [],
    last_event_seq: 1,
    project_key: 'p',
    subagent_roles: {},
  } as unknown as SessionDetailResponse);
  // Act: apply the same summary twice at the same sequence.
  const first = overlaySession(current, session, 0, 0);
  const second = overlaySession(first, session, 0, 0);
  // Assert finite cursors and referential stability on repeated equal samples.
  expect(first.cursor).toBe(0);
  expect(first.session.transcript_cursor).toBe(0);
  expect(second).toBe(first);
});

// Metadata-only task refreshes propagate and clear context_usage without refetching detail.
it('updates and clears context_usage at equal transcript_cursor while ignoring stale reads', () => {
  // Arrange a cached session detail with detail-only backend metadata and no context_usage.
  const baseSession = {
    id: 's',
    transcript_cursor: 6,
    status: 'running',
    backend: 'codex',
    model: 'gpt-5',
  } as WebSessionDetail;
  const current = createSessionDetailCache({
    session: baseSession,
    cursor: 9,
    history: [],
    has_after: false,
    has_before: false,
    count_before: 0,
    count_within: 0,
    count_after: 0,
    history_indices: [],
    last_event_seq: 6,
    project_key: 'p',
    subagent_roles: {},
  });

  // Act: apply a fresher context_usage reading, reject an older read, then explicitly clear it.
  const withUsage = overlaySession(
    current,
    { ...baseSession, context_usage: { used_tokens: 156400, limit_tokens: 200000 } },
    9,
    2,
  );
  const stale = overlaySession(
    withUsage,
    { ...baseSession, context_usage: { used_tokens: 84200, limit_tokens: 200000 } },
    9,
    1,
  );
  const cleared = overlaySession(withUsage, { ...baseSession, context_usage: undefined }, 9, 3);

  // Assert updates and explicit clears take effect while detail-only fields survive.
  expect(withUsage.session.context_usage).toEqual({ used_tokens: 156400, limit_tokens: 200000 });
  expect(withUsage.session).toMatchObject({ backend: 'codex', model: 'gpt-5' });
  expect(stale).toBe(withUsage);
  expect(cleared.session.context_usage).toBeUndefined();
  expect(cleared.session).toMatchObject({ backend: 'codex', model: 'gpt-5' });
});

// Metadata-only task refreshes propagate and clear cumulative usage without refetching detail.
it('updates and clears cumulative usage at equal transcript_cursor while ignoring stale reads', () => {
  // Arrange a cached session detail with detail-only metadata and no cumulative usage.
  const baseSession = {
    id: 's',
    transcript_cursor: 6,
    status: 'running',
    backend: 'pi',
    model: 'claude-sonnet-4',
  } as WebSessionDetail;
  const current = createSessionDetailCache({
    session: baseSession,
    cursor: 9,
    history: [],
    has_after: false,
    has_before: false,
    count_before: 0,
    count_within: 0,
    count_after: 0,
    history_indices: [],
    last_event_seq: 6,
    project_key: 'p',
    subagent_roles: {},
  });

  // Act: apply a fresher usage sample, reject a stale sample, then clear usage via omission.
  const withUsage = overlaySession(
    current,
    {
      ...baseSession,
      usage: {
        total_tokens: 184200,
        input_tokens: 150000,
        output_tokens: 34200,
        cost: { amount: 0.42, currency: 'USD' },
      },
    },
    9,
    2,
  );
  const stale = overlaySession(withUsage, { ...baseSession, usage: { total_tokens: 1000 } }, 9, 1);
  const cleared = overlaySession(withUsage, { ...baseSession, usage: undefined }, 9, 3);

  // Assert live updates and clears propagate while preserving detail-only fields.
  expect(withUsage.session.usage).toEqual({
    total_tokens: 184200,
    input_tokens: 150000,
    output_tokens: 34200,
    cost: { amount: 0.42, currency: 'USD' },
  });
  expect(withUsage.session).toMatchObject({ backend: 'pi', model: 'claude-sonnet-4' });
  expect(stale).toBe(withUsage);
  expect(cleared.session.usage).toBeUndefined();
  expect(cleared.session).toMatchObject({ backend: 'pi', model: 'claude-sonnet-4' });
});
