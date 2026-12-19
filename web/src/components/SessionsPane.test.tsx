import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import type { WebSessionSummary } from '../api/types';
import { formatShortTime } from '../utils/format';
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
    const cards = within(screen.getByRole('list')).getAllByRole('button');
    expect(cards).toHaveLength(3);
    for (const card of cards) expect(card.querySelector('[data-entity="subagent"]')).toBeVisible();
    expect(cards[0]).toHaveAccessibleName(/^coder/);
    expect(cards[0]).toHaveTextContent('completed');
    expect(cards[0]).not.toHaveTextContent(/idle|sf-1|by orchestrator|\/repo/);
    expect(screen.queryByText(/orch-1/)).toBeNull();

    const child = screen.getByRole('button', { name: /sf-2/ });
    expect(cards[1]).toBe(child);
    expect(child).toHaveAttribute('aria-current', 'true');
    expect(child).toHaveTextContent('storage fault');
    expect(child).toHaveTextContent('/other');
    expect(cards[2]).toHaveTextContent('stopped by you');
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
    const first = () => within(screen.getByRole('list')).getAllByRole('button')[0];
    expect(first()).toHaveTextContent('Analyze');
    expect(first()).toHaveAccessibleName(/^Analyze.*Scout/);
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
    expect(screen.getByRole('button', { name: /Analyze.*failed/i }).closest('li')).toHaveClass(
      'sf-nested',
    );
    fireEvent.mouseDown(status);
    fireEvent.click(screen.getByRole('option', { name: 'Failed' }));
    fireEvent.click(screen.getByRole('button', { name: /Analyze.*failed/i }));
    expect(select).toHaveBeenCalledWith('sf-3');
    expect(screen.queryByText('Scout')).toBeNull();
  });

  it('keeps elapsed time next to last activity and only advances live sessions', () => {
    vi.useFakeTimers();
    vi.setSystemTime(new Date('2026-12-17T10:00:59Z'));
    const live = makeSession({
      id: 'sf-1',
      status: 'running',
      outcome: undefined,
      latest_activity_at: '2026-12-17T10:00:30Z',
    });
    const done = makeSession({ id: 'sf-2', latest_activity_at: '2026-12-17T10:10:15Z' });
    render(<SessionsPane sessions={[live, done]} onSelectSession={vi.fn()} />);
    function timing(session: WebSessionSummary) {
      const card = within(screen.getByRole('button', { name: new RegExp(session.id) }));
      return card.getByText(formatShortTime(session.latest_activity_at)).parentElement;
    }
    expect(timing(live)).toHaveTextContent('59s');
    expect(timing(done)).toHaveTextContent('10m');
    act(() => vi.advanceTimersByTime(1000));
    expect(timing(live)).toHaveTextContent('1m');
    expect(timing(done)).toHaveTextContent('10m');
    expect(screen.queryByText(/elapsed/)).toBeNull();
  });
});
