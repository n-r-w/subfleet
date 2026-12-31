import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { ConfigProvider } from 'antd';
import { afterEach, describe, expect, it, vi } from 'vitest';
import type { WebSessionSummary } from '../../api/types';
import { formatFullDateTime } from '../../utils/time';
import { SessionsPane } from './SessionsPane';

function makeSession(overrides: Partial<WebSessionSummary> & { id: string }): WebSessionSummary {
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
    description: `Description for ${overrides.id}`,
    waiting: false,
    has_write_fault: false,
    created_at: '2026-12-17T10:00:00Z',
    updated_at: '2026-12-17T10:05:00Z',
    latest_activity_at: '2026-12-17T10:05:00Z',
    ...overrides,
  };
}

describe('SessionsPane', () => {
  afterEach(() => {
    vi.useRealTimers();
  });

  it('lists every delegation immediately, keeping descendants under their parent and selection on the right card', () => {
    const sessions = [
      makeSession({
        id: 'sf-2',
        parent_session_id: 'sf-1',
        orchestrator_id: 'orch-2',
        initiator: 'coder',
        has_write_fault: true,
        physical_cwd: '/other',
      }),
      makeSession({ id: 'sf-1', status: 'idle', description: '' }),
      makeSession({ id: 'sf-3', outcome: 'stopped', stopped_by: 'user' }),
    ];
    const select = vi.fn();
    render(
      <SessionsPane
        sessions={sessions}
        workspace="/repo"
        selectedSessionId="sf-2"
        onSelectSession={select}
      />,
    );
    const items = within(screen.getByRole('list')).getAllByRole('listitem');
    expect(items).toHaveLength(3);
    for (const item of items) expect(item.querySelector('[data-entity="subagent"]')).toBeVisible();
    const completed = within(items[0] as HTMLElement);
    expect(completed.getByRole('button', { name: /coder/ })).toBeVisible();
    expect(completed.getByRole('img', { name: 'Subagent: succeeded' })).toBeVisible();
    expect(items[0]).not.toHaveTextContent(/completed|idle|sf-1|by orchestrator|\/repo/);
    expect(screen.queryByText(/orch-1/)).toBeNull();

    const child = screen.getByRole('button', { name: /sf-2/ });
    expect(items[1]).toContainElement(child);
    expect(child).toHaveAttribute('aria-current', 'true');
    expect(items[1]).toHaveTextContent('storage fault');
    expect(items[1]).toHaveTextContent('/other');
    expect(within(items[2] as HTMLElement).getByRole('img', { name: /: stopped$/ })).toBeVisible();
    expect(
      within(items[2] as HTMLElement).queryByText(/^stopped(?:\s+by.*)?$/i, {
        selector: ':not(title)',
      }),
    ).toBeNull();
    fireEvent.click(child);
    expect(select).toHaveBeenCalledWith('sf-2');
  });

  it('combines search and outcome filters without losing selection or sort', async () => {
    const select = vi.fn();
    render(
      <SessionsPane
        sessions={[
          makeSession({ id: 'sf-1' }),
          makeSession({ id: 'sf-2', status: 'running', agent: 'Scout', description: 'Analyze' }),
          makeSession({
            id: 'sf-3',
            parent_session_id: 'sf-1',
            description: 'Analyze',
            outcome: 'failed',
          }),
        ]}
        onSelectSession={select}
      />,
    );
    const change = (label: string, value: string) =>
      fireEvent.change(screen.getByLabelText(label), { target: { value } });
    const first = () => within(screen.getByRole('list')).getAllByRole('listitem')[0];
    expect(first()).toHaveTextContent('Analyze');
    expect(first()).toHaveTextContent(/Analyze.*Scout/);
    expect(first()).not.toHaveTextContent('sf-2');
    change('Search subagents', 'SF-2');
    expect(screen.getAllByRole('listitem')).toHaveLength(1);
    change('Search subagents', '');
    const status = screen.getByRole('combobox', { name: 'Filter by status' });
    const sort = screen.getByRole('combobox', { name: 'Sort subagents' });
    fireEvent.mouseDown(status);
    expect(status).toHaveAttribute('aria-expanded', 'true');
    fireEvent.mouseDown(sort);
    expect(sort).toHaveAttribute('aria-expanded', 'true');
    await waitFor(() => expect(status).toHaveAttribute('aria-expanded', 'false'));
    fireEvent.click(screen.getByRole('option', { name: 'Oldest' }));
    expect(first()).toHaveTextContent('Description for sf-1');
    fireEvent.mouseDown(status);
    fireEvent.click(screen.getByRole('option', { name: 'Completed' }));
    expect(screen.queryByText('Scout')).toBeNull();
    change('Search subagents', 'SCOUT');
    expect(screen.getByText('No matching subagents')).toBeVisible();
    fireEvent.click(screen.getByText('Reset'));
    change('Search subagents', 'ANALYZE');
    const matches = screen.getAllByRole('listitem');
    expect(matches).toHaveLength(2);
    for (const match of matches) expect(match).not.toHaveClass('sf-nested');
    change('Search subagents', '');
    // Completed subtree collapses by default; expanding reveals the nested failed child with failed icon.
    const singleToggle = screen.getByRole('button', { name: 'Expand 1 subagent' });
    expect(singleToggle).toHaveAttribute('title', '1 subagent');
    fireEvent.click(singleToggle);
    expect(
      screen
        .getAllByRole('listitem')
        .find((item) =>
          item.querySelector('svg[data-entity="subagent"][data-call-state="failed"]'),
        ),
    ).toHaveClass('sf-nested');
    fireEvent.mouseDown(status);
    fireEvent.click(screen.getByRole('option', { name: 'Failed' }));
    fireEvent.click(screen.getByRole('button', { name: /Analyze/ }));
    expect(select).toHaveBeenCalledWith('sf-3');
    expect(screen.queryByText('Scout')).toBeNull();
  });

  // Verifies multi-level nesting collapses finished branches by default, expands active ones, and toggles independently.
  it('collapses finished nested trees by default across multiple levels and shows compact status indicators', () => {
    // Arrange a 3-level completed tree and a 2-level tree with an active child.
    const select = vi.fn();
    render(
      <SessionsPane
        sessions={[
          makeSession({ id: 'root-done', description: 'Root done', outcome: 'completed' }),
          makeSession({
            id: 'mid-done',
            parent_session_id: 'root-done',
            description: 'Mid done',
            outcome: 'completed',
          }),
          makeSession({
            id: 'leaf-fail',
            parent_session_id: 'mid-done',
            description: 'Leaf fail',
            outcome: 'failed',
          }),
          makeSession({ id: 'root-live', description: 'Root live', outcome: 'completed' }),
          makeSession({
            id: 'child-live',
            parent_session_id: 'root-live',
            description: 'Child live',
            status: 'running',
            outcome: undefined,
          }),
        ]}
        onSelectSession={select}
      />,
    );

    // Assert finished 3-level subtree is collapsed with a compact failed count, while active subtree is expanded.
    expect(screen.getByText('Root done')).toBeVisible();
    expect(screen.queryByText('Mid done')).toBeNull();
    expect(screen.queryByText('Leaf fail')).toBeNull();
    expect(screen.getByText('Root live')).toBeVisible();
    expect(screen.getByText('Child live')).toBeVisible();
    const rootDoneItem = screen.getByText('Root done').closest('li') as HTMLElement;
    expect(within(rootDoneItem).getByTitle('1 failed')).toHaveTextContent('1');

    // Act by expanding the top completed node; its nested completed child stays collapsed until expanded.
    const rootToggle = within(rootDoneItem).getByRole('button', { name: 'Expand 2 subagents' });
    expect(rootToggle).toHaveAttribute('title', '2 subagents');
    fireEvent.click(rootToggle);
    expect(select).not.toHaveBeenCalled();
    expect(screen.getByText('Mid done')).toBeVisible();
    expect(screen.queryByText('Leaf fail')).toBeNull();

    // Act by expanding the second level to reveal the third-level leaf.
    const midItem = screen.getByText('Mid done').closest('li') as HTMLElement;
    fireEvent.click(within(midItem).getByRole('button', { name: 'Expand 1 subagent' }));
    expect(screen.getByText('Leaf fail')).toBeVisible();

    // Act by collapsing the active branch and asserting its compact active indicator appears.
    const rootLiveItem = screen.getByText('Root live').closest('li') as HTMLElement;
    fireEvent.click(within(rootLiveItem).getByRole('button', { name: 'Collapse 1 subagent' }));
    expect(screen.queryByText('Child live')).toBeNull();
    expect(within(rootLiveItem).getByTitle('1 active')).toHaveTextContent('1');
  });

  // Live and settled cards share a bottom timing row with the workflow inline beside the role.
  it('keeps elapsed time next to creation time and only advances live sessions', () => {
    // Arrange active and settled sessions at a controlled wall clock.
    vi.useFakeTimers();
    vi.setSystemTime(new Date('2026-12-17T10:00:59Z'));
    const live = makeSession({
      id: 'sf-1',
      status: 'running',
      outcome: undefined,
      latest_activity_at: '2026-12-17T10:00:30Z',
    });
    const done = makeSession({ id: 'sf-2', latest_activity_at: '2026-12-17T10:10:15Z' });
    const workflows = new Map([
      [
        live.id,
        {
          run_id: 'wf-1',
          workflow_id: 'coding',
          revision: 1,
          stage_id: 'implement',
          stage_summary: 'Implement changes',
          status: 'active' as const,
          cwd: '/repo',
          physical_cwd: '/repo',
        },
      ],
    ]);
    // Act by rendering the cards with an active workflow.
    const select = vi.fn();
    const child = makeSession({ id: 'sf-child', parent_session_id: live.id });
    const view = (visible = true) => (
      <SessionsPane
        sessions={[live, done, child]}
        workflows={workflows}
        onSelectSession={select}
        visible={visible}
      />
    );
    const { rerender } = render(view());
    // Assert the workflow shares the role row and timing stays beneath it.
    const badge = screen.getByTitle(/^coding · implement · active/m);
    expect(within(badge).getByText('implement')).toBeVisible();
    const metadata = badge.closest('.sf-session-meta') as HTMLElement;
    expect(within(metadata).getByText('coder')).toBeVisible();
    function timing(session: WebSessionSummary) {
      const card = within(
        screen.getByRole('button', { name: new RegExp(session.id) }).closest('li') as HTMLElement,
      );
      const stamp = card.getByText(/Dec 17, \d{2}:\d{2}/);
      expect(stamp).toHaveAttribute('datetime', session.created_at);
      expect(stamp).toHaveAttribute('title', formatFullDateTime(session.created_at));
      return stamp.closest('.sf-card-time');
    }
    expect(timing(live)).toHaveTextContent('59s');
    expect(timing(done)).toHaveTextContent('10m');
    act(() => vi.advanceTimersByTime(1000));
    expect(timing(live)).toHaveTextContent('1m');
    // Act by keeping the cards mounted while hiding Activity.
    rerender(view(false));
    act(() => vi.advanceTimersByTime(60000));
    expect(timing(live)).toHaveTextContent('1m');
    rerender(view());
    // Assert the clock catches up immediately and titled siblings select only once.
    expect(timing(live)).toHaveTextContent('2m');
    fireEvent.click(badge);
    expect(select).toHaveBeenCalledExactlyOnceWith(live.id);
    select.mockClear();
    const card = badge.closest('.sf-session-card') as HTMLElement;
    fireEvent.click(within(card).getByRole('button', { name: /subagent/ }));
    expect(select).not.toHaveBeenCalled();
    const time = card.querySelector('time[title]') as HTMLElement;
    expect(time.closest('button')).toBeNull();
    fireEvent.click(time);
    expect(select).toHaveBeenCalledExactlyOnceWith(live.id);
    expect(timing(done)).toHaveTextContent('10m');
    expect(screen.queryByText(/elapsed/)).toBeNull();
  });

  // Verifies live status transitions between pointerdown and click keep row order stable until click completes.
  it('defers live row reordering while a pointer press is in progress', () => {
    // Arrange two running sessions with sf-1 ordered ahead of sf-2.
    const select = vi.fn();
    const first = makeSession({
      id: 'sf-1',
      status: 'running',
      outcome: undefined,
      description: 'First agent',
      latest_activity_at: '2026-12-17T10:06:00Z',
    });
    const second = makeSession({
      id: 'sf-2',
      status: 'running',
      outcome: undefined,
      description: 'Second agent',
      latest_activity_at: '2026-12-17T10:05:00Z',
    });
    const { rerender } = render(
      <SessionsPane sessions={[first, second]} onSelectSession={select} />,
    );

    // Act by pressing the first card while sf-1 completes and would sort below sf-2.
    const firstButton = screen.getByRole('button', { name: /First agent/ });
    fireEvent.pointerDown(firstButton, { button: 0 });
    rerender(
      <SessionsPane
        sessions={[
          makeSession({
            id: 'sf-1',
            status: 'idle',
            outcome: 'completed',
            description: 'First agent',
            latest_activity_at: '2026-12-17T10:06:00Z',
          }),
          second,
        ]}
        onSelectSession={select}
      />,
    );

    // Assert row order stays stable until the click finishes, then applies the new order.
    expect(screen.getAllByRole('listitem')[0]).toHaveTextContent('First agent');
    fireEvent.pointerUp(firstButton);
    fireEvent.click(firstButton);
    expect(select).toHaveBeenCalledWith('sf-1');
    expect(screen.getAllByRole('listitem')[0]).toHaveTextContent('Second agent');
  });

  // Running subagents blocked on child waits rely on their running icon and timeline instead of a Waiting tag.
  it('omits the Waiting tag on running subagent cards', () => {
    // Arrange a waiting active subagent.
    const sessions = [
      makeSession({
        id: 'sf-wait',
        status: 'running',
        outcome: undefined,
        waiting: true,
        description: 'Waiting subagent',
      }),
    ];

    // Act by rendering the Activity list.
    render(<SessionsPane sessions={sessions} onSelectSession={vi.fn()} />);

    // Assert the waiting subagent renders its running icon without a Waiting tag.
    const waitingCard = within(screen.getByRole('list')).getAllByRole('listitem')[0] as HTMLElement;
    expect(waitingCard.querySelector('svg[data-entity="subagent"]')).toHaveAttribute(
      'data-call-state',
      'pending',
    );
    expect(within(waitingCard).queryByText('Waiting')).toBeNull();
  });

  // Subagent cards display context usage on the timing row and keep indicator/popover clicks isolated from card selection.
  it('renders right-aligned context usage on cards and isolates popover interactions from selection', async () => {
    // Arrange a hover-capable viewport and sessions covering active, zero, cleared, and missing telemetry.
    const matchMedia = window.matchMedia.bind(window);
    vi.spyOn(window, 'matchMedia').mockImplementation((query) => {
      const result = matchMedia(query);
      if (query === '(hover: hover)') {
        Object.defineProperty(result, 'matches', { value: true });
      }
      return result;
    });
    const select = vi.fn();
    try {
      render(
        <ConfigProvider theme={{ token: { motion: false } }}>
          <SessionsPane
            sessions={[
              makeSession({
                id: 'sf-warn',
                description: 'High context subagent',
                context_usage: { used_tokens: 188200, limit_tokens: 200000 },
              }),
              makeSession({
                id: 'sf-zero',
                description: 'Fresh subagent',
                context_usage: { used_tokens: 0, limit_tokens: 200000 },
              }),
              makeSession({
                id: 'sf-cleared',
                description: 'Cleared subagent',
                context_usage: { limit_tokens: 200000 },
              }),
              makeSession({
                id: 'sf-no-usage',
                description: 'Terminal subagent',
              }),
            ]}
            onSelectSession={select}
          />
        </ConfigProvider>,
      );

      // Assert valid readings render inside the card timing row and unavailable readings are omitted.
      const warnCard = screen
        .getByText('High context subagent')
        .closest('.sf-session-card') as HTMLElement;
      const zeroCard = screen
        .getByText('Fresh subagent')
        .closest('.sf-session-card') as HTMLElement;
      const clearedCard = screen
        .getByText('Cleared subagent')
        .closest('.sf-session-card') as HTMLElement;
      const noUsageCard = screen
        .getByText('Terminal subagent')
        .closest('.sf-session-card') as HTMLElement;

      const warnMeter = within(warnCard).getByRole('meter', { name: 'Context window' });
      expect(warnMeter.closest('.sf-session-card-time')).not.toBeNull();
      expect(warnMeter).toHaveAttribute('aria-valuenow', '94');
      expect(warnMeter).toHaveAttribute('data-tone', 'danger');
      expect(warnMeter).toHaveTextContent('94%');

      const zeroMeter = within(zeroCard).getByRole('meter', { name: 'Context window' });
      expect(zeroMeter).toHaveAttribute('aria-valuenow', '0');
      expect(zeroMeter).toHaveAttribute('data-tone', 'normal');
      expect(zeroMeter).toHaveTextContent('0%');

      expect(within(clearedCard).queryByRole('meter', { name: 'Context window' })).toBeNull();
      expect(within(noUsageCard).queryByRole('meter', { name: 'Context window' })).toBeNull();

      // Act by hovering the indicator to open and then close its read-only popover without selecting.
      fireEvent.mouseEnter(zeroMeter);
      await waitFor(() => expect(screen.getByText('0/200,000 (0%)')).toBeVisible());
      fireEvent.mouseLeave(zeroMeter);
      await waitFor(() => expect(screen.getByText('0/200,000 (0%)')).not.toBeVisible());
      expect(select).not.toHaveBeenCalled();

      // Act by tapping the card indicator and then clicking inside its portaled popover.
      fireEvent.click(warnMeter);
      await waitFor(() => expect(screen.getByText('188,200/200,000 (94%)')).toBeVisible());
      expect(select).not.toHaveBeenCalled();

      const warnDetail = screen.getByText('188,200/200,000 (94%)');
      const warnPopover = warnDetail.closest('.ant-popover') as HTMLElement;
      fireEvent.click(within(warnPopover).getByText('Context window'));
      fireEvent.click(warnDetail);
      expect(select).not.toHaveBeenCalled();

      // Act by clicking the timestamp text elsewhere on the card.
      const timeText = warnCard.querySelector('.sf-session-card-time-text') as HTMLElement;
      fireEvent.click(timeText);

      // Assert normal card navigation remains intact outside the metric indicator.
      expect(select).toHaveBeenCalledExactlyOnceWith('sf-warn');
    } finally {
      vi.restoreAllMocks();
    }
  });

  // Subagent cards show cumulative usage inside the context popover or standalone when context is absent.
  it('displays cumulative usage in card context popovers and standalone usage-only cards without selecting', async () => {
    // Arrange a hover-capable viewport and sessions covering combined, usage-only, and omitted metrics.
    const matchMedia = window.matchMedia.bind(window);
    vi.spyOn(window, 'matchMedia').mockImplementation((query) => {
      const result = matchMedia(query);
      if (query === '(hover: hover)') {
        Object.defineProperty(result, 'matches', { value: true });
      }
      return result;
    });
    const select = vi.fn();
    try {
      render(
        <ConfigProvider theme={{ token: { motion: false } }}>
          <SessionsPane
            sessions={[
              makeSession({
                id: 'sf-both',
                description: 'Combined metrics subagent',
                context_usage: { used_tokens: 156400, limit_tokens: 200000 },
                usage: {
                  total_tokens: 184200,
                  input_tokens: 150000,
                  output_tokens: 34200,
                  cost: { amount: 0.42, currency: 'USD' },
                },
              }),
              makeSession({
                id: 'sf-usage-only',
                description: 'Cumulative only subagent',
                context_usage: { limit_tokens: 200000 },
                usage: {
                  total_tokens: 92400,
                  cost: { amount: 0.14, currency: 'USD' },
                },
              }),
              makeSession({
                id: 'sf-cost-only',
                description: 'Cost only subagent',
                usage: { cost: { amount: 12.5, currency: 'credits' } },
              }),
              makeSession({
                id: 'sf-none',
                description: 'Unreported subagent',
              }),
            ]}
            onSelectSession={select}
          />
        </ConfigProvider>,
      );

      const bothCard = screen
        .getByText('Combined metrics subagent')
        .closest('.sf-session-card') as HTMLElement;
      const usageOnlyCard = screen
        .getByText('Cumulative only subagent')
        .closest('.sf-session-card') as HTMLElement;
      const costOnlyCard = screen
        .getByText('Cost only subagent')
        .closest('.sf-session-card') as HTMLElement;
      const noneCard = screen
        .getByText('Unreported subagent')
        .closest('.sf-session-card') as HTMLElement;

      // Assert the combined card renders only the ring visibly while exposing accessible usage text and combined popover.
      const bothMeter = within(bothCard).getByRole('meter', { name: 'Context window' });
      expect(bothCard.querySelector('.sf-session-usage')).toBeNull();
      expect(within(bothCard).getByText('Session usage: 184K tokens · $0.42')).toHaveClass(
        'sf-sr-only',
      );
      fireEvent.click(bothMeter);
      await waitFor(() => expect(screen.getByText('156,400/200,000 (78%)')).toBeVisible());
      expect(screen.getByText('Session usage')).toBeVisible();
      expect(screen.getByText('184,200')).toBeVisible();
      expect(screen.getByText('$0.42')).toBeVisible();
      expect(select).not.toHaveBeenCalled();

      // Assert usage-only cards render clean middle-dot cumulative labels right-aligned and isolate clicks.
      const usageSummary = within(usageOnlyCard)
        .getByText('Session usage: 92K tokens · $0.14')
        .closest('[data-surface]') as HTMLElement;
      expect(usageSummary.closest('.sf-session-card-time')).not.toBeNull();
      expect(usageSummary.querySelector('[aria-hidden="true"]')).toHaveTextContent('92K · $0.14');
      fireEvent.click(usageSummary);
      await waitFor(() => expect(screen.getByText('92,400')).toBeVisible());
      fireEvent.click(screen.getByText('92,400'));
      expect(select).not.toHaveBeenCalled();

      const costSummary = within(costOnlyCard)
        .getByText('Session usage: 12.5 credits')
        .closest('[data-surface]') as HTMLElement;
      expect(costSummary.querySelector('[aria-hidden="true"]')).toHaveTextContent('12.5 credits');
      expect(within(noneCard).queryByRole('meter', { name: 'Context window' })).toBeNull();
      expect(within(noneCard).queryByText(/Session usage:/)).toBeNull();
    } finally {
      vi.restoreAllMocks();
    }
  });
});
