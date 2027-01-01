import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { App, ConfigProvider } from 'antd';
import { describe, expect, it, vi } from 'vitest';
import type { WebSessionDetail } from '../../api/types';
import { formatFullDateTime } from '../../utils/time';
import { SessionHeader } from './SessionHeader';

function makeDetail(overrides: Partial<WebSessionDetail> = {}): WebSessionDetail {
  return {
    transcript_cursor: 0,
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
  // The reference action follows the session metadata and copies without changing its label.
  it('copies the reference only when provided', async () => {
    // Arrange an eligible subagent and clipboard.
    const memoryRef = 'mref_czpzZi0xOTY';
    const writeText = vi.fn().mockResolvedValue(undefined);
    vi.stubGlobal('navigator', Object.create(navigator, { clipboard: { value: { writeText } } }));
    try {
      const { rerender } = render(
        <SessionHeader
          session={makeDetail({ memory_ref: memoryRef })}
          onClose={vi.fn()}
          actions={<button type="button">Stop</button>}
          findControl={<button type="button">Find</button>}
        />,
        { wrapper: App },
      );
      // Assert session tools precede the root dismissal action.
      const copy = screen.getByRole('button', { name: 'Copy reference' });
      const find = screen.getByRole('button', { name: 'Find' });
      expect(screen.getByRole('button', { name: 'Stop' })).toAppearBefore(find);
      expect(find).toAppearBefore(copy);
      expect(copy).toAppearBefore(screen.getByRole('button', { name: 'Close' }));
      // Act on the utility button.
      fireEvent.click(screen.getByRole('button', { name: 'Copy reference' }));
      // Assert the pasted value is the exact reference.
      await waitFor(() => expect(writeText).toHaveBeenCalledWith(memoryRef));
      expect(screen.getByRole('button', { name: 'Copy reference' })).toHaveAttribute(
        'title',
        'Copy reference',
      );
      // Act on a fresh projection without the reference.
      rerender(<SessionHeader session={makeDetail()} />);
      // Assert the unavailable action is omitted.
      expect(screen.queryByRole('button', { name: 'Copy reference' })).toBeNull();
    } finally {
      vi.unstubAllGlobals();
    }
  });

  // A settled or resumed subagent reflects baseline state on its icon and shows only non-baseline text qualifiers.
  it.each([
    ['completed', 'succeeded'],
    ['failed', 'failed'],
    ['stopped', 'stopped'],
  ] as const)(
    'reflects %s on the icon without idle clutter and prioritizes a resumed turn',
    (outcome, expectedState) => {
      // Arrange a settled session.
      const { container, rerender } = render(
        <SessionHeader session={makeDetail({ status: 'idle', outcome })} />,
      );
      // Assert icon state reflects outcome and baseline text tags are omitted.
      const icon = () => container.querySelector('svg[data-entity="subagent"]');
      const metadata = screen.getByText('analyst').closest('.sf-detail-meta-strip') as HTMLElement;
      expect(icon()).toHaveAttribute('data-call-state', expectedState);
      expect(screen.queryByText(new RegExp(`^${outcome}(?:\\s+by.*)?$`, 'i'))).toBeNull();
      expect(screen.queryByText('idle')).toBeNull();
      expect(metadata).toContainElement(screen.getByText('analyst'));
      // Act by resuming the session while waiting on a child subagent.
      rerender(
        <SessionHeader session={makeDetail({ status: 'running', outcome, waiting: true })} />,
      );
      // Assert running status switches icon to pending and omits both prior outcome and Waiting tags.
      expect(icon()).toHaveAttribute('data-call-state', 'pending');
      expect(icon()).toHaveAttribute('aria-label', 'Subagent: running');
      expect(screen.queryByText('running')).toBeNull();
      expect(screen.queryByText('Waiting')).toBeNull();
      expect(screen.queryByText(outcome)).toBeNull();
      // Act by returning to idle with no outcome.
      rerender(<SessionHeader session={makeDetail({ status: 'idle', outcome: undefined })} />);
      // Assert clean base icon without idle text clutter.
      expect(icon()).toHaveAttribute('data-call-state', 'succeeded');
      expect(screen.queryByText('idle')).toBeNull();
    },
  );
  // Verifies compact header shows only creation time and duration, omits removed fields, and links Parent.
  it('shows only creation time and duration and lets the user navigate to Parent', () => {
    // Arrange session detail with parent session and selection callback.
    const onSelectSession = vi.fn();
    render(
      <SessionHeader
        homePath="/home/user"
        session={makeDetail({ initiator: 'coder' })}
        parentAgent="coder"
        parentDescription="Review the changes and verify the state of all open issues"
        onSelectSession={onSelectSession}
      />,
    );
    expect(screen.getByText('Compact header verification', { selector: 'strong' })).toBeVisible();
    expect(document.body).not.toHaveTextContent(/sf-|orch-|Initiator|Orchestrator/);

    // Assert compact dates and metadata chips are shown without removed noisy fields.
    const facts = document.querySelector('.sf-detail-facts');
    const stamp = facts?.querySelector('time');
    const createdAt = makeDetail().created_at;
    expect(stamp).toHaveAttribute('datetime', createdAt);
    expect(stamp).toHaveAttribute('title', formatFullDateTime(createdAt));
    expect(facts).toHaveTextContent(
      /antigravity · gemini-4-neon-xhigh · high · ~\/subfleet-go · Dec 17, \d{2}:\d{2}, 10m/,
    );
    // Keep the location separator inside .sf-detail-location so collapsing location leaves no orphaned dot.
    expect(facts?.querySelector('.sf-detail-location')?.textContent).toMatch(/·\s*$/);
    expect(facts?.querySelector('.sf-detail-timing')?.textContent).not.toMatch(/^\s*·/);
    expect(screen.queryByText(/^(Backend|Model|Dir|Created|Duration|Parent)$/)).toBeNull();
    expect(screen.getByRole('button', { name: 'coder' })).toHaveAttribute(
      'title',
      'Review the changes and verify the state of all open issues',
    );
    expect(facts).not.toHaveTextContent('coder');
    expect(screen.queryByText('suspended')).toBeNull();
    expect(screen.getByTitle('/home/user/subfleet-go')).toHaveTextContent('· ~/subfleet-go');
    expect(screen.queryByText(/Local ID/i)).not.toBeInTheDocument();
    expect(screen.queryByText(/Updated:/i)).not.toBeInTheDocument();
    expect(screen.queryByText(/Last turn:/i)).not.toBeInTheDocument();
    expect(facts).toHaveTextContent('antigravity · gemini-4-neon-xhigh · high');

    // Act click the Parent session link.
    fireEvent.click(screen.getByRole('button', { name: 'coder' }));

    // Assert parent session selection callback fired.
    expect(onSelectSession).toHaveBeenCalledWith('sf-179');
  });

  // Pending durations tick until the session becomes inactive.
  it('ticks only while active and freezes at the final activity', () => {
    // Arrange a live session and a controlled wall clock.
    vi.useFakeTimers();
    try {
      vi.setSystemTime(new Date('2026-12-17T13:09:10Z'));
      const { rerender } = render(<SessionHeader session={makeDetail({ status: 'running' })} />);
      const duration = () => document.querySelector('.sf-detail-facts');
      // Assert the initial duration.
      expect(duration()).toHaveTextContent('4s');
      // Act by advancing time and assert the live display.
      act(() => vi.advanceTimersByTime(1000));
      expect(duration()).toHaveTextContent('5s');
      // Act by settling the session and assert time no longer changes the duration.
      rerender(<SessionHeader session={makeDetail()} />);
      act(() => vi.advanceTimersByTime(60000));
      expect(duration()).toHaveTextContent('10m');
    } finally {
      vi.useRealTimers();
    }
  });
  it('shows workflow progress only while the session is active', () => {
    const activeWorkflow = {
      run_id: 'wf-1',
      workflow_id: 'subagent-arch-assessment',
      revision: 1,
      stage_id: 'business_model',
      stage_summary: 'Build independent domain model',
      status: 'active',
      cwd: '/work',
      physical_cwd: '/work',
    } as const;
    const { rerender } = render(
      <SessionHeader session={makeDetail({ status: 'running' })} activeWorkflow={activeWorkflow} />,
    );

    // Assert active workflow tag shows composite workflow ID and stage ID with stage summary tooltip.
    expect(document.querySelector('[data-entity="subagent"]')).toBeVisible();
    expect(document.querySelector('[data-entity="workflow"]')).toBeVisible();
    const wfBadge = screen.getByTitle(
      'Workflow subagent-arch-assessment · stage business_model: Build independent domain model',
    );
    expect(wfBadge).toHaveTextContent('subagent-arch-assessment · business_model');
    expect(wfBadge.querySelector('.sf-wf-label-prefix')).toHaveTextContent(
      'subagent-arch-assessment',
    );
    expect(wfBadge.querySelector('.sf-wf-label-detail')).toHaveTextContent('business_model');

    // A suspended session can still have an active workflow.
    rerender(<SessionHeader session={makeDetail()} activeWorkflow={activeWorkflow} />);

    expect(document.querySelector('.sf-detail-workflow-tag')).toBeNull();

    // A resumed session without a workflow also has no stage badge.
    rerender(<SessionHeader session={makeDetail({ status: 'running' })} />);
    expect(document.querySelector('.sf-detail-workflow-tag')).toBeNull();
  });

  // Context usage renders inline after timing with a read-only popover and omits unavailable states.
  it('shows read-only context usage inline with popover details and omits unavailable telemetry', async () => {
    // Arrange a hover-capable viewport and a session detail with warning-tier context usage.
    const matchMedia = window.matchMedia.bind(window);
    vi.spyOn(window, 'matchMedia').mockImplementation((query) => {
      const result = matchMedia(query);
      if (query === '(hover: hover)') {
        Object.defineProperty(result, 'matches', { value: true });
      }
      return result;
    });
    const wrap = (session: WebSessionDetail) => (
      <ConfigProvider theme={{ token: { motion: false } }}>
        <SessionHeader session={session} />
      </ConfigProvider>
    );
    try {
      const { rerender } = render(
        wrap(
          makeDetail({
            context_usage: { used_tokens: 156400, limit_tokens: 200000 },
          }),
        ),
      );

      // Assert the non-focusable meter sits inside the timing slot with rounded percent and tone.
      const timing = document.querySelector('.sf-detail-timing') as HTMLElement;
      const meter = screen.getByRole('meter', { name: 'Context window' });
      expect(timing).toContainElement(meter);
      expect(meter).toHaveAttribute('aria-valuenow', '78');
      expect(meter).toHaveAttribute('aria-valuetext', '156,400/200,000 (78%)');
      expect(meter).toHaveAttribute('data-tone', 'warning');
      expect(meter).not.toHaveAttribute('tabindex');
      expect(meter.closest('button')).toBeNull();
      expect(meter).toHaveTextContent('78%');
      expect(timing.querySelector('.sf-metrics-sep')).toHaveTextContent('·');

      // Act by hovering the indicator to open the read-only popover.
      fireEvent.mouseEnter(meter);
      await waitFor(() => expect(screen.getByText('156,400/200,000 (78%)')).toBeVisible());
      expect(screen.getByText('Context window')).toBeVisible();
      expect(screen.queryByRole('button', { name: /compact/i })).toBeNull();

      // Act by updating to an overshoot reading exceeding 100%.
      rerender(
        wrap(
          makeDetail({
            context_usage: { used_tokens: 204120, limit_tokens: 200000 },
          }),
        ),
      );
      expect(meter).toHaveAttribute('aria-valuenow', '100');
      expect(meter).toHaveAttribute('aria-valuetext', '204,120/200,000 (102%)');
      expect(meter).toHaveAttribute('data-tone', 'danger');
      expect(meter).toHaveTextContent('100%');
      await waitFor(() => expect(screen.getByText('204,120/200,000 (102%)')).toBeVisible());

      // Act by clearing to limit-only and then removing telemetry completely.
      rerender(wrap(makeDetail({ context_usage: { limit_tokens: 200000 } })));
      expect(screen.queryByRole('meter', { name: 'Context window' })).toBeNull();
      expect(timing.querySelector('.sf-metrics-sep')).toBeNull();

      rerender(wrap(makeDetail({ context_usage: undefined })));
      expect(screen.queryByRole('meter', { name: 'Context window' })).toBeNull();
    } finally {
      vi.restoreAllMocks();
    }
  });

  // Cumulative session usage folds into the context ring popover and falls back inline when context is absent.
  it('folds cumulative session usage into the context popover and falls back standalone without context', async () => {
    // Arrange a hover-capable viewport and a session reporting both context and cumulative usage.
    const matchMedia = window.matchMedia.bind(window);
    vi.spyOn(window, 'matchMedia').mockImplementation((query) => {
      const result = matchMedia(query);
      if (query === '(hover: hover)') {
        Object.defineProperty(result, 'matches', { value: true });
      }
      return result;
    });
    const wrap = (session: WebSessionDetail) => (
      <ConfigProvider theme={{ token: { motion: false } }}>
        <SessionHeader session={session} />
      </ConfigProvider>
    );
    try {
      const { rerender } = render(
        wrap(
          makeDetail({
            context_usage: { used_tokens: 156400, limit_tokens: 200000 },
            usage: {
              total_tokens: 184200,
              input_tokens: 150000,
              output_tokens: 34200,
              cached_input_tokens: 120000,
              cost: { amount: 0.42, currency: 'USD' },
            },
          }),
        ),
      );

      // Assert only the single context ring renders visibly in the timing strip while preserving accessible usage text.
      const timing = document.querySelector('.sf-detail-timing') as HTMLElement;
      const meter = screen.getByRole('meter', { name: 'Context window' });
      expect(timing).toContainElement(meter);
      expect(timing.querySelector('.sf-session-usage')).toBeNull();
      expect(within(timing).getByText('Session usage: 184K tokens · $0.42')).toHaveClass(
        'sf-sr-only',
      );
      expect(timing.querySelectorAll('.sf-metrics-sep')).toHaveLength(1);

      // Act by hovering the ring to inspect both context window and cumulative session usage in one popover.
      fireEvent.mouseEnter(meter);
      await waitFor(() => expect(screen.getByText('156,400/200,000 (78%)')).toBeVisible());
      expect(screen.getByText('Session usage')).toBeVisible();
      expect(screen.getByText('184,200')).toBeVisible();
      expect(screen.getByText('150,000')).toBeVisible();
      expect(screen.getByText('120,000 (80%)')).toBeVisible();
      expect(screen.getByText('34,200')).toBeVisible();
      expect(screen.getByText('$0.42')).toBeVisible();

      // Act by removing context_usage while keeping cumulative usage so the fallback summary appears.
      rerender(
        wrap(
          makeDetail({
            context_usage: undefined,
            usage: { cost: { amount: 0.14, currency: 'USD' } },
          }),
        ),
      );
      expect(screen.queryByRole('meter', { name: 'Context window' })).toBeNull();
      expect(timing.querySelectorAll('.sf-metrics-sep')).toHaveLength(1);
      const costSummary = screen
        .getByText('Session usage: $0.14')
        .closest('[data-surface]') as HTMLElement;
      expect(costSummary.querySelector('[aria-hidden="true"]')).toHaveTextContent('$0.14');
      expect(costSummary).not.toHaveAttribute('tabindex');
      expect(costSummary.closest('button')).toBeNull();

      // Act by clearing cumulative usage as well.
      rerender(wrap(makeDetail({ context_usage: undefined, usage: undefined })));
      expect(screen.queryByText(/Session usage:/)).toBeNull();
      expect(timing.querySelectorAll('.sf-metrics-sep')).toHaveLength(0);
    } finally {
      vi.restoreAllMocks();
    }
  });
});
