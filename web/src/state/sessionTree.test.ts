import { describe, expect, it } from 'vitest';
import type { WebSessionSummary } from '../api/types';
import { sessionRows } from './sessionTree';

function makeSummary(overrides: Partial<WebSessionSummary> & { id: string }): WebSessionSummary {
  return {
    transcript_cursor: 0,
    local_id: overrides.id,
    orchestrator_id: 'orch-1',
    root_orchestrator_id: 'orch-1',
    agent: 'coder',
    initiator: 'orchestrator',
    cwd: '/repo',
    physical_cwd: '/repo',
    status: 'suspended',
    outcome: 'completed',
    description: `Task ${overrides.id}`,
    waiting: false,
    has_write_fault: false,
    created_at: '2026-12-17T10:00:00Z',
    updated_at: '2026-12-17T10:05:00Z',
    latest_activity_at: '2026-12-17T10:05:00Z',
    ...overrides,
  };
}

describe('sessionRows', () => {
  it('keeps root and sibling order, indenting only true descendants', () => {
    const sessions = [
      makeSummary({ id: 'grandchild', parent_session_id: 'child' }),
      makeSummary({ id: 'a' }),
      makeSummary({ id: 'child', parent_session_id: 'a' }),
      makeSummary({ id: 'b', parent_session_id: 'unavailable' }),
      makeSummary({ id: 'sibling', parent_session_id: 'a' }),
    ];
    expect(sessionRows(sessions).map(({ session, depth }) => [session.id, depth])).toEqual([
      ['a', 0],
      ['child', 1],
      ['grandchild', 2],
      ['sibling', 1],
      ['b', 0],
    ]);
  });
  it('sorts siblings while promoting entire active branches', () => {
    const sessions = [
      makeSummary({ id: 'a' }),
      makeSummary({ id: 'b', latest_activity_at: '2026-12-17T10:06:00Z' }),
      makeSummary({ id: 'c', parent_session_id: 'a', latest_activity_at: '2026-12-17T10:07:00Z' }),
      makeSummary({ id: 'd', parent_session_id: 'a', created_at: '2026-12-17T10:01:00Z' }),
      makeSummary({ id: 'e', parent_session_id: 'd', status: 'starting' }),
    ];
    const order = (sort?: 'active' | 'newest' | 'oldest') =>
      sessionRows(sessions, sort)
        .map(({ session }) => session.id)
        .join('');
    expect(order()).toBe('adecb');
    expect(order('newest')).toBe('bacde');
    expect(order('oldest')).toBe('adecb');
  });
  it('keeps every card reachable once even for a parent cycle', () => {
    const sessions = [
      makeSummary({ id: 'sf-1', parent_session_id: 'sf-2' }),
      makeSummary({ id: 'sf-2', parent_session_id: 'sf-1' }),
    ];
    expect(sessionRows(sessions).map((row) => row.session)).toEqual(sessions);
  });
});
