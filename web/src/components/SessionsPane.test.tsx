import { fireEvent, render, screen } from '@testing-library/react';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import type { WebSessionSummary } from '../api/types';
import { SessionsPane } from './SessionsPane';

function makeSession(overrides: Partial<WebSessionSummary> & { id: string }): WebSessionSummary {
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
    description: `Description for ${overrides.id}`,
    has_write_fault: false,
    created_at: '2026-12-17T10:00:00Z',
    updated_at: '2026-12-17T10:05:00Z',
    latest_activity_at: '2026-12-17T10:05:00Z',
    ...overrides,
  };
}

describe('SessionsPane hierarchical tree', () => {
  beforeEach(() => {
    window.localStorage.clear();
  });

  // Verifies all groups and nested subtrees start collapsed by default and user expansions persist across project switches.
  it('starts fully collapsed by default, toggles nested children, and remembers expanded state per project', () => {
    // Arrange two root orchestrators where orch-1 has an active session and nested child, and orch-2 is idle.
    const sessions: WebSessionSummary[] = [
      makeSession({
        id: 'sf-10',
        orchestrator_id: 'orch-1',
        root_orchestrator_id: 'orch-1',
        status: 'running',
        outcome: undefined,
        latest_activity_at: '2026-12-17T12:00:00Z',
      }),
      makeSession({
        id: 'sf-11',
        orchestrator_id: 'orch-1-sub',
        root_orchestrator_id: 'orch-1',
        parent_session_id: 'sf-10',
        agent: 'analyst',
        initiator: 'coder',
        latest_activity_at: '2026-12-17T11:55:00Z',
      }),
      makeSession({
        id: 'sf-20',
        orchestrator_id: 'orch-2',
        root_orchestrator_id: 'orch-2',
        latest_activity_at: '2026-12-17T10:00:00Z',
      }),
    ];

    const onSelectSession = vi.fn();

    const baseProps = {
      projectKey: 'p_1',
      projectName: 'subfleet-go',
      summary: { total: 3, active: 1, errored: 0, faulted: 0 },
      sessions,
      totalMatching: 3,
      totalGroups: 2,
      hasMore: false,
      isLoading: false,
      isFetchingNextPage: false,
      isNotFound: false,
      availableRoles: ['analyst', 'coder'],
      selectedSessionId: undefined as string | undefined,
      searchInput: '',
      appliedSearchQuery: '',
      statusFilter: undefined,
      roleFilter: undefined,
      onSearchChange: vi.fn(),
      onStatusChange: vi.fn(),
      onRoleChange: vi.fn(),
      onResetFilters: vi.fn(),
      onSelectSession,
      onLoadMore: vi.fn(),
    };

    const { rerender } = render(<SessionsPane {...baseProps} />);

    // Assert every root orchestrator group starts collapsed by default (even active/first ones).
    expect(screen.queryByText('sf-10')).not.toBeInTheDocument();
    expect(screen.queryByText('sf-11')).not.toBeInTheDocument();
    expect(screen.queryByText('sf-20')).not.toBeInTheDocument();

    // Act expand orch-1 and nested children of sf-10, then select sf-11.
    fireEvent.click(screen.getByRole('button', { name: /orch-1/i }));
    expect(screen.getByText('sf-10')).toBeInTheDocument();
    expect(screen.queryByText('sf-11')).not.toBeInTheDocument();

    fireEvent.click(screen.getByRole('button', { name: /expand 1 child session of sf-10/i }));
    expect(screen.getByText('sf-11')).toBeInTheDocument();
    fireEvent.click(screen.getByText('sf-11'));
    expect(onSelectSession).toHaveBeenCalledWith('sf-11');

    // Act switch away to another project and return to p_1.
    rerender(
      <SessionsPane
        {...baseProps}
        projectKey="p_2"
        projectName="other"
        sessions={[
          makeSession({
            id: 'sf-other',
            orchestrator_id: 'orch-other',
            root_orchestrator_id: 'orch-other',
          }),
        ]}
      />,
    );
    expect(screen.queryByText('sf-other')).not.toBeInTheDocument();

    rerender(<SessionsPane {...baseProps} projectKey="p_1" />);

    // Assert previously expanded orch-1 and sf-10 remain expanded while orch-2 stays collapsed.
    expect(screen.getByText('sf-10')).toBeInTheDocument();
    expect(screen.getByText('sf-11')).toBeInTheDocument();
    expect(screen.queryByText('sf-20')).not.toBeInTheDocument();
  });

  // Verifies un-debounced input does not prematurely expand trees, selectedSessionId reveals its path, and filters stay isolated from saved state.
  it('waits for appliedSearchQuery, reveals selectedSessionId path, and keeps filter overrides separate from saved state', () => {
    const sessions: WebSessionSummary[] = [
      makeSession({
        id: 'sf-10',
        orchestrator_id: 'orch-1',
        root_orchestrator_id: 'orch-1',
        latest_activity_at: '2026-12-17T12:00:00Z',
      }),
      makeSession({
        id: 'sf-11',
        orchestrator_id: 'orch-1-sub',
        root_orchestrator_id: 'orch-1',
        parent_session_id: 'sf-10',
        agent: 'analyst',
        latest_activity_at: '2026-12-17T11:55:00Z',
      }),
      makeSession({
        id: 'sf-20',
        orchestrator_id: 'orch-2',
        root_orchestrator_id: 'orch-2',
        latest_activity_at: '2026-12-17T10:00:00Z',
      }),
    ];

    const baseProps = {
      projectKey: 'p_1',
      projectName: 'subfleet-go',
      summary: { total: 3, active: 0, errored: 0, faulted: 0 },
      sessions,
      totalMatching: 3,
      totalGroups: 2,
      hasMore: false,
      isLoading: false,
      isFetchingNextPage: false,
      isNotFound: false,
      availableRoles: ['analyst', 'coder'],
      selectedSessionId: undefined as string | undefined,
      searchInput: '',
      appliedSearchQuery: '',
      statusFilter: undefined,
      roleFilter: undefined as string | undefined,
      onSearchChange: vi.fn(),
      onStatusChange: vi.fn(),
      onRoleChange: vi.fn(),
      onResetFilters: vi.fn(),
      onSelectSession: vi.fn(),
      onLoadMore: vi.fn(),
    };

    const { rerender } = render(<SessionsPane {...baseProps} />);

    // Act type into searchInput before debounce applies (appliedSearchQuery still empty).
    rerender(<SessionsPane {...baseProps} searchInput="anal" appliedSearchQuery="" />);

    // Assert Clear filters appears, but unfiltered groups/subtrees do NOT expand yet.
    expect(screen.getByRole('button', { name: /clear filters/i })).toBeInTheDocument();
    expect(screen.queryByText('sf-10')).not.toBeInTheDocument();
    expect(screen.queryByText('sf-20')).not.toBeInTheDocument();

    // Act navigate directly to nested session sf-11 (e.g. via direct URL or Parent link).
    rerender(
      <SessionsPane
        {...baseProps}
        searchInput=""
        appliedSearchQuery=""
        selectedSessionId="sf-11"
      />,
    );

    // Assert selected session ancestor chain auto-expanded.
    expect(screen.getByText('sf-10')).toBeInTheDocument();
    expect(screen.getByText('sf-11')).toBeInTheDocument();

    // Act manually collapse orch-1 while sf-11 stays selected, then apply a role filter.
    fireEvent.click(screen.getByRole('button', { name: /orch-1/i }));
    expect(screen.queryByText('sf-11')).not.toBeInTheDocument();

    rerender(<SessionsPane {...baseProps} selectedSessionId="sf-11" roleFilter="analyst" />);

    // Assert applying a filter reveals matching branch.
    expect(screen.getByText('sf-11')).toBeInTheDocument();

    // Act clear filter without selectedSessionId -> returns to saved (collapsed) state.
    rerender(<SessionsPane {...baseProps} selectedSessionId={undefined} roleFilter={undefined} />);
    expect(screen.queryByText('sf-10')).not.toBeInTheDocument();
    expect(screen.queryByText('sf-11')).not.toBeInTheDocument();
  });

  // Verifies active filters auto-expand matching branches and render context-only ancestors with a parent badge.
  it('auto-expands filtered branches and marks context-only ancestors with parent tag', () => {
    const sessions: WebSessionSummary[] = [
      makeSession({
        id: 'sf-parent',
        orchestrator_id: 'orch-1',
        root_orchestrator_id: 'orch-1',
        context_only: true,
      }),
      makeSession({
        id: 'sf-match',
        orchestrator_id: 'orch-1-sub',
        root_orchestrator_id: 'orch-1',
        parent_session_id: 'sf-parent',
        agent: 'analyst',
      }),
    ];

    render(
      <SessionsPane
        projectKey="p_1"
        projectName="subfleet-go"
        summary={{ total: 2, active: 0, errored: 0, faulted: 0 }}
        sessions={sessions}
        totalMatching={1}
        totalGroups={1}
        hasMore={false}
        isLoading={false}
        isFetchingNextPage={false}
        isNotFound={false}
        availableRoles={['analyst', 'coder']}
        selectedSessionId={undefined}
        searchInput=""
        statusFilter={undefined}
        roleFilter="analyst"
        onSearchChange={vi.fn()}
        onStatusChange={vi.fn()}
        onRoleChange={vi.fn()}
        onResetFilters={vi.fn()}
        onSelectSession={vi.fn()}
        onLoadMore={vi.fn()}
      />,
    );

    expect(screen.getByText('sf-parent')).toBeInTheDocument();
    expect(screen.getByText('parent')).toBeInTheDocument();
    expect(screen.getByText('sf-match')).toBeInTheDocument();
    expect(screen.getByText('1 match')).toBeInTheDocument();
  });

  // Verifies orchestrator group headers display completed, failed, and stopped counters and omit zero counts.
  it('renders completed, failed, and stopped counters on orchestrator group headers', () => {
    // Arrange two orchestrators: one mixed (completed, suspended+failed, stopped) and one all-completed.
    const sessions: WebSessionSummary[] = [
      makeSession({
        id: 'sf-1',
        orchestrator_id: 'orch-170',
        root_orchestrator_id: 'orch-170',
        status: 'suspended',
        outcome: 'completed',
      }),
      makeSession({
        id: 'sf-2',
        orchestrator_id: 'orch-170',
        root_orchestrator_id: 'orch-170',
        status: 'suspended',
        outcome: 'completed',
      }),
      makeSession({
        id: 'sf-3',
        orchestrator_id: 'orch-170',
        root_orchestrator_id: 'orch-170',
        status: 'suspended',
        outcome: 'failed',
      }),
      makeSession({
        id: 'sf-4',
        orchestrator_id: 'orch-170',
        root_orchestrator_id: 'orch-170',
        status: 'suspended',
        outcome: 'stopped',
      }),
      makeSession({
        id: 'sf-5',
        orchestrator_id: 'orch-201',
        root_orchestrator_id: 'orch-201',
        status: 'idle',
        outcome: 'completed',
      }),
    ];

    // Act render sessions pane.
    render(
      <SessionsPane
        projectKey="p_1"
        projectName="subfleet-go"
        summary={{ total: 5, active: 0, errored: 0, faulted: 0 }}
        sessions={sessions}
        totalMatching={5}
        totalGroups={2}
        hasMore={false}
        isLoading={false}
        isFetchingNextPage={false}
        isNotFound={false}
        availableRoles={['coder']}
        selectedSessionId={undefined}
        searchInput=""
        statusFilter={undefined}
        roleFilter={undefined}
        onSearchChange={vi.fn()}
        onStatusChange={vi.fn()}
        onRoleChange={vi.fn()}
        onResetFilters={vi.fn()}
        onSelectSession={vi.fn()}
        onLoadMore={vi.fn()}
      />,
    );

    // Assert orch-170 shows completed, failed, and stopped counts; orch-201 shows only completed count.
    expect(screen.getByText('4 sessions')).toBeInTheDocument();
    expect(screen.getByText('2 completed')).toBeInTheDocument();
    expect(screen.getByText('1 failed')).toBeInTheDocument();
    expect(screen.getByText('1 stopped')).toBeInTheDocument();
    expect(screen.getByText('1 session')).toBeInTheDocument();
    expect(screen.getByText('1 completed')).toBeInTheDocument();
  });
});
