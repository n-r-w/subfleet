import { describe, expect, it } from 'vitest';
import type { WebSessionSummary } from '../api/types';
import { buildSessionTrees, findSessionAncestorPath } from './sessionTree';

function makeSummary(overrides: Partial<WebSessionSummary> & { id: string }): WebSessionSummary {
  return {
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

describe('sessionTree builder and ancestor lookup', () => {
  // Verifies grouping by root_orchestrator_id, recursive parent-child nesting, and subtree counts.
  it('groups by root orchestrator, nests children recursively, and rolls up counts', () => {
    // Arrange two root orchestrators, one with 3-level nesting and a context-only parent.
    const sessions: WebSessionSummary[] = [
      makeSummary({
        id: 'sf-root-a',
        orchestrator_id: 'orch-a',
        root_orchestrator_id: 'orch-a',
        status: 'suspended',
        outcome: 'completed',
        context_only: true,
        latest_activity_at: '2026-12-17T12:00:00Z',
      }),
      makeSummary({
        id: 'sf-child-a1',
        orchestrator_id: 'orch-child-a',
        root_orchestrator_id: 'orch-a',
        parent_session_id: 'sf-root-a',
        status: 'running',
        outcome: undefined,
        latest_activity_at: '2026-12-17T12:05:00Z',
      }),
      makeSummary({
        id: 'sf-grandchild-a1',
        orchestrator_id: 'orch-grandchild-a',
        root_orchestrator_id: 'orch-a',
        parent_session_id: 'sf-child-a1',
        status: 'error',
        outcome: 'failed',
        has_write_fault: true,
        latest_activity_at: '2026-12-17T12:04:00Z',
      }),
      makeSummary({
        id: 'sf-root-b',
        orchestrator_id: 'orch-b',
        root_orchestrator_id: 'orch-b',
        status: 'suspended',
        outcome: 'completed',
        latest_activity_at: '2026-12-17T11:00:00Z',
      }),
    ];

    // Act build tree groups and look up ancestor path for deepest session.
    const groups = buildSessionTrees(sessions);
    const path = findSessionAncestorPath(groups, 'sf-grandchild-a1');

    // Assert two root orchestrator groups with rolled-up active/completed/failed/fault and descendant stats.
    expect(groups).toHaveLength(2);
    expect(groups[0]?.rootOrchestratorId).toBe('orch-a');
    expect(groups[0]?.totalCount).toBe(3);
    expect(groups[0]?.matchCount).toBe(2);
    expect(groups[0]?.activeCount).toBe(1);
    expect(groups[0]?.completedCount).toBe(0);
    expect(groups[0]?.failedCount).toBe(1);
    expect(groups[0]?.stoppedCount).toBe(0);
    expect(groups[0]?.faultCount).toBe(1);
    expect(groups[0]?.latestActivityAt).toBe('2026-12-17T12:05:00Z');
    expect(groups[1]?.completedCount).toBe(1);
    expect(groups[1]?.failedCount).toBe(0);

    const rootNode = groups[0]?.roots[0];
    expect(rootNode?.session.id).toBe('sf-root-a');
    expect(rootNode?.descendantCount).toBe(2);
    expect(rootNode?.activeDescendants).toBe(1);
    expect(rootNode?.errorDescendants).toBe(1);
    expect(rootNode?.children[0]?.session.id).toBe('sf-child-a1');
    expect(rootNode?.children[0]?.children[0]?.session.id).toBe('sf-grandchild-a1');

    expect(path).toEqual({
      rootOrchestratorId: 'orch-a',
      ancestorSessionIds: new Set(['sf-root-a', 'sf-child-a1']),
    });
  });

  // Verifies parent cycles do not cause infinite recursion and still keep sessions visible.
  it('breaks parent cycles safely without dropping nodes', () => {
    const sessions: WebSessionSummary[] = [
      makeSummary({
        id: 'sf-cyc-1',
        parent_session_id: 'sf-cyc-2',
      }),
      makeSummary({
        id: 'sf-cyc-2',
        parent_session_id: 'sf-cyc-1',
      }),
    ];

    const groups = buildSessionTrees(sessions);

    expect(groups).toHaveLength(1);
    expect(groups[0]?.totalCount).toBe(2);
    expect(groups[0]?.roots.length).toBeGreaterThanOrEqual(1);
  });

  // Verifies outcome counters separate completed, failed (both error status and failed outcome), stopped, and active sessions.
  it('counts completed, failed, stopped, and active outcomes accurately across orchestrator sessions', () => {
    // Arrange one orchestrator with suspended/failed, error, completed, stopped, and running sessions.
    const sessions: WebSessionSummary[] = [
      makeSummary({
        id: 'sf-ok-1',
        orchestrator_id: 'orch-mix',
        root_orchestrator_id: 'orch-mix',
        status: 'suspended',
        outcome: 'completed',
      }),
      makeSummary({
        id: 'sf-failed-suspended',
        orchestrator_id: 'orch-mix',
        root_orchestrator_id: 'orch-mix',
        parent_session_id: 'sf-ok-1',
        status: 'suspended',
        outcome: 'failed',
      }),
      makeSummary({
        id: 'sf-error-only',
        orchestrator_id: 'orch-mix',
        root_orchestrator_id: 'orch-mix',
        status: 'error',
        outcome: undefined,
      }),
      makeSummary({
        id: 'sf-stopped',
        orchestrator_id: 'orch-mix',
        root_orchestrator_id: 'orch-mix',
        status: 'suspended',
        outcome: 'stopped',
      }),
      makeSummary({
        id: 'sf-running-resumed',
        orchestrator_id: 'orch-mix',
        root_orchestrator_id: 'orch-mix',
        status: 'running',
        outcome: 'completed',
      }),
    ];

    // Act build tree groups.
    const groups = buildSessionTrees(sessions);

    // Assert each session is counted in its mutually exclusive bucket and failed child marks parent errorDescendants.
    expect(groups).toHaveLength(1);
    expect(groups[0]?.totalCount).toBe(5);
    expect(groups[0]?.activeCount).toBe(1);
    expect(groups[0]?.completedCount).toBe(1);
    expect(groups[0]?.failedCount).toBe(2);
    expect(groups[0]?.stoppedCount).toBe(1);
    expect(groups[0]?.roots[0]?.errorDescendants).toBe(1);
  });
});
