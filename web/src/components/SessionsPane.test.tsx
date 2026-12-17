import { fireEvent, render, screen } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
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
  // Verifies default expand/collapse state for root orchestrators and nested subagent trees, plus manual toggling.
  it('expands active or first root orchestrator by default and toggles nested children', () => {
    // Arrange two root orchestrators where orch-1 has a nested child and orch-2 is older and idle.
    const sessions: WebSessionSummary[] = [
      makeSession({
        id: 'sf-10',
        orchestrator_id: 'orch-1',
        root_orchestrator_id: 'orch-1',
        status: 'suspended',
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

    render(
      <SessionsPane
        projectKey="p_1"
        projectName="subfleet-go"
        summary={{ total: 3, active: 0, errored: 0, faulted: 0 }}
        sessions={sessions}
        totalMatching={3}
        totalGroups={2}
        hasMore={false}
        isLoading={false}
        isFetchingNextPage={false}
        isNotFound={false}
        availableRoles={['analyst', 'coder']}
        selectedSessionId={undefined}
        searchInput=""
        statusFilter={undefined}
        roleFilter={undefined}
        onSearchChange={vi.fn()}
        onStatusChange={vi.fn()}
        onRoleChange={vi.fn()}
        onResetFilters={vi.fn()}
        onSelectSession={onSelectSession}
        onLoadMore={vi.fn()}
      />,
    );

    // Assert first group orch-1 is expanded showing sf-10, nested child sf-11 starts collapsed, and second group orch-2 starts collapsed.
    expect(screen.getByText('sf-10')).toBeInTheDocument();
    expect(screen.queryByText('sf-11')).not.toBeInTheDocument();
    expect(screen.queryByText('sf-20')).not.toBeInTheDocument();

    // Act expand nested children of sf-10 and select sf-11.
    fireEvent.click(screen.getByRole('button', { name: /expand 1 child session of sf-10/i }));
    expect(screen.getByText('sf-11')).toBeInTheDocument();
    fireEvent.click(screen.getByText('sf-11'));
    expect(onSelectSession).toHaveBeenCalledWith('sf-11');

    // Act expand second root orchestrator group orch-2.
    fireEvent.click(screen.getByRole('button', { name: /orch-2/i }));
    expect(screen.getByText('sf-20')).toBeInTheDocument();
  });

  // Verifies stale manual collapse overrides reset on filter change and selectedSessionId navigation, and un-debounced input does not prematurely expand trees.
  it('resets stale collapse overrides on filter/selection changes and waits for appliedSearchQuery', () => {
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

    // Act manually collapse orch-1.
    fireEvent.click(screen.getByRole('button', { name: /orch-1/i }));
    expect(screen.queryByText('sf-10')).not.toBeInTheDocument();

    // Act type into searchInput before debounce applies (appliedSearchQuery still empty).
    rerender(<SessionsPane {...baseProps} searchInput="anal" appliedSearchQuery="" />);

    // Assert Clear filters appears, but unfiltered groups/subtrees do NOT expand or switch to "matches" yet.
    expect(screen.getByRole('button', { name: /clear filters/i })).toBeInTheDocument();
    expect(screen.queryByText('sf-10')).not.toBeInTheDocument();
    expect(screen.queryByText('sf-20')).not.toBeInTheDocument();

    // Act navigate directly to nested session sf-11 (e.g. via Parent link or Browser Back) while orch-1 was collapsed.
    rerender(
      <SessionsPane
        {...baseProps}
        searchInput=""
        appliedSearchQuery=""
        selectedSessionId="sf-11"
      />,
    );

    // Assert stale collapse override was cleared for the newly selected session's ancestor chain.
    expect(screen.getByText('sf-10')).toBeInTheDocument();
    expect(screen.getByText('sf-11')).toBeInTheDocument();

    // Act collapse orch-1 again, then apply a role filter.
    fireEvent.click(screen.getByRole('button', { name: /orch-1/i }));
    expect(screen.queryByText('sf-11')).not.toBeInTheDocument();

    rerender(<SessionsPane {...baseProps} selectedSessionId="sf-11" roleFilter="analyst" />);

    // Assert applying a filter cleared stale collapse override and revealed matching branch.
    expect(screen.getByText('sf-11')).toBeInTheDocument();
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
});
