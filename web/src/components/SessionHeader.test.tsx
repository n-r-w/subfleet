import { fireEvent, render, screen } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import type { WebSessionDetail } from '../api/types';
import { SessionHeader } from './SessionHeader';

function makeDetail(overrides: Partial<WebSessionDetail> = {}): WebSessionDetail {
  return {
    id: 'sf-196',
    local_id: 'sf-1',
    orchestrator_id: 'orch-184',
    root_orchestrator_id: 'orch-170',
    parent_session_id: 'sf-179',
    agent: 'analyst',
    initiator: 'coder',
    cwd: '/home/user/subfleet-go',
    physical_cwd: '/home/user/subfleet-go',
    status: 'suspended',
    outcome: 'completed',
    description: 'Compact header verification',
    waiting: false,
    has_write_fault: false,
    created_at: '2026-12-17T13:09:06Z',
    updated_at: '2026-12-17T13:38:06Z',
    latest_activity_at: '2026-12-17T13:19:55Z',
    last_turn_at: '2026-12-17T13:19:55Z',
    backend: 'antigravity',
    driver: 'acp',
    model: 'gemini-4-neon-xhigh',
    thinking: 'high',
    last_event_seq: 12,
    has_runtime: false,
    ...overrides,
  };
}

describe('SessionHeader compact layout', () => {
  it.each(['completed', 'failed', 'stopped'] as const)(
    'shows %s instead of idle but prioritizes a resumed turn',
    (outcome) => {
      const { rerender } = render(
        <SessionHeader session={makeDetail({ status: 'idle', outcome })} />,
      );
      expect(screen.getByText(outcome)).toBeVisible();
      expect(screen.queryByText('idle')).toBeNull();
      expect(screen.getByText('analyst')).toBeVisible();
      rerender(<SessionHeader session={makeDetail({ status: 'running', outcome })} />);
      expect(screen.getByText('running')).toBeVisible();
      expect(screen.queryByText(outcome)).toBeNull();
      rerender(<SessionHeader session={makeDetail({ status: 'idle', outcome: undefined })} />);
      expect(screen.getByText('idle')).toBeVisible();
    },
  );
  // Verifies compact header shows only Created and Last change dates, omits removed fields, and links Parent.
  it('shows only Created and Last change dates and lets the user navigate to Parent', () => {
    // Arrange session detail with parent session and selection callback.
    const onSelectSession = vi.fn();
    render(<SessionHeader session={makeDetail()} onSelectSession={onSelectSession} />);

    // Assert compact dates and metadata chips are shown without removed noisy fields.
    expect(screen.getByText('Created:')).toBeInTheDocument();
    expect(screen.getByText('Last change:')).toBeInTheDocument();
    expect(screen.queryByText(/Local ID/i)).not.toBeInTheDocument();
    expect(screen.queryByText(/Updated:/i)).not.toBeInTheDocument();
    expect(screen.queryByText(/Last turn:/i)).not.toBeInTheDocument();
    expect(screen.getByText('antigravity (acp)')).toBeInTheDocument();
    expect(screen.getByText('gemini-4-neon-xhigh · high')).toBeInTheDocument();

    // Act click the Parent session link.
    fireEvent.click(screen.getByRole('button', { name: 'sf-179' }));

    // Assert parent session selection callback fired.
    expect(onSelectSession).toHaveBeenCalledWith('sf-179');
  });

  // Verifies active workflow and current stage badge renders when active and disappears when absent.
  it('displays the active workflow and stage with tooltip only when a workflow is active', () => {
    // Arrange session header with an active workflow state.
    const { rerender } = render(
      <SessionHeader
        session={makeDetail()}
        activeWorkflow={{
          run_id: 'wf-1',
          workflow_id: 'subagent-arch-assessment',
          revision: 1,
          stage_id: 'business_model',
          stage_summary: 'Build independent domain model',
          status: 'active',
          cwd: '/work',
          physical_cwd: '/work',
        }}
      />,
    );

    // Assert active workflow tag shows workflow ID, stage ID, and stage summary tooltip.
    expect(document.querySelector('[data-entity="subagent"]')).toBeVisible();
    expect(document.querySelector('[data-entity="workflow"]')).toBeVisible();
    const wfBadge = screen.getByText('subagent-arch-assessment · business_model');
    expect(wfBadge).toBeInTheDocument();
    expect(wfBadge.closest('.sf-detail-workflow-tag')).toHaveAttribute(
      'title',
      'Workflow subagent-arch-assessment · stage business_model: Build independent domain model',
    );

    // Act clear active workflow (e.g. after workflow exit).
    rerender(<SessionHeader session={makeDetail()} activeWorkflow={undefined} />);

    // Assert workflow badge is no longer shown.
    expect(screen.queryByText('subagent-arch-assessment · business_model')).not.toBeInTheDocument();
  });
});
