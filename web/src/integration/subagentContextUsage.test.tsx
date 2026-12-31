import { act, fireEvent, screen, waitFor, within } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { WebContextUsage, WebSessionUsage } from '../api/types';
import {
  registerMonitorShellHooks,
  SAMPLE_SESSIONS,
  snapshot,
  taskStream,
} from '../test/monitorShell';
import { browse, detail, page, StubEventSource } from '../test/shell';

// Dispatch the pointer and click events of a touch tap in browser order.
function tap(target: Element) {
  fireEvent.pointerDown(target, { pointerType: 'touch' });
  fireEvent.click(target);
}

// Allow delayed hover-leave timers in the popover to settle before asserting visibility.
async function settleHoverLeave(target: Element) {
  vi.useFakeTimers();
  try {
    fireEvent.mouseLeave(target);
    await act(() => vi.advanceTimersByTimeAsync(200));
  } finally {
    vi.useRealTimers();
  }
}

describe('Subagent context window usage integration', () => {
  registerMonitorShellHooks();

  beforeEach(() => {
    localStorage.clear();
    const matchMedia = window.matchMedia.bind(window);
    vi.spyOn(window, 'matchMedia').mockImplementation((query) => {
      const result = matchMedia(query);
      if (query === '(hover: hover)') {
        Object.defineProperty(result, 'matches', { value: true });
      }
      return result;
    });
  });

  afterEach(() => {
    vi.useRealTimers();
  });

  // A metadata-only task_changed updates both card and open header without refetching child history.
  it('updates both subagent card and open session header on metadata-only task_changed and removes both when cleared', async () => {
    // Arrange a task with an active delegated subagent starting without context telemetry.
    let currentUsage: WebContextUsage | undefined;
    let detailFetchCount = 0;
    globalThis.fetch = vi.fn(async (input) => {
      const url = String(input);
      if (url.endsWith('/outcomes')) return Response.json({ outcomes_cut: 'boot:1', outcomes: [] });
      if (url.includes('/web/quota')) {
        return Response.json({
          display_mode: 'remaining',
          refreshing: false,
          disabled_subscriptions: [],
          subscriptions: [],
        });
      }
      if (url.includes('/sessions/sf-cached-1')) {
        detailFetchCount += 1;
        return Response.json({
          ...snapshot,
          session: { ...snapshot.session, context_usage: currentUsage },
        });
      }
      if (url.includes('/web/tasks/orch-alpha')) {
        return Response.json({
          ...detail,
          sessions: [{ ...SAMPLE_SESSIONS[0], context_usage: currentUsage }],
        });
      }
      return Response.json(page);
    });

    // Act by opening the delegated subagent directly while the Inspector lists its card.
    browse('/tasks/orch-alpha/sessions/sf-cached-1');
    const sessionRegion = within(await screen.findByRole('region', { name: 'Session detail' }));
    const inspector = within(await screen.findByRole('complementary', { name: 'Inspector' }));
    await inspector.findByRole('list');
    await taskStream();

    // Assert initial load fetched session detail once and shows no placeholder meters.
    expect(detailFetchCount).toBe(1);
    expect(sessionRegion.queryByRole('meter', { name: 'Context window' })).toBeNull();
    expect(inspector.queryByRole('meter', { name: 'Context window' })).toBeNull();

    const emitTaskChanged = () =>
      act(() => StubEventSource.instances.at(-1)?.emitEvent('task_changed', {}));

    // Act on a metadata-only task_changed carrying warning-tier usage at the same transcript_cursor.
    currentUsage = { used_tokens: 156400, limit_tokens: 200000 };
    emitTaskChanged();

    // Assert both the card and the open header update without refetching child session detail.
    const headerMeter = await sessionRegion.findByRole('meter', { name: 'Context window' });
    const cardMeter = await inspector.findByRole('meter', { name: 'Context window' });
    expect(headerMeter).toHaveAttribute('aria-valuenow', '78');
    expect(headerMeter).toHaveAttribute('aria-valuetext', '156,400/200,000 (78%)');
    expect(headerMeter).toHaveTextContent('78%');
    expect(cardMeter).toHaveAttribute('aria-valuenow', '78');
    expect(cardMeter).toHaveAttribute('aria-valuetext', '156,400/200,000 (78%)');
    expect(cardMeter).toHaveTextContent('78%');
    expect(detailFetchCount).toBe(1);

    // Act on an overshoot update while keeping the same transcript_cursor.
    currentUsage = { used_tokens: 204120, limit_tokens: 200000 };
    emitTaskChanged();

    await waitFor(() => {
      expect(headerMeter).toHaveAttribute('aria-valuenow', '100');
      expect(headerMeter).toHaveAttribute('aria-valuetext', '204,120/200,000 (102%)');
      expect(cardMeter).toHaveAttribute('aria-valuenow', '100');
      expect(cardMeter).toHaveAttribute('aria-valuetext', '204,120/200,000 (102%)');
    });
    expect(detailFetchCount).toBe(1);

    // Act by clearing context_usage via metadata-only task_changed.
    currentUsage = undefined;
    emitTaskChanged();

    // Assert both indicators disappear cleanly without refetching child history.
    await waitFor(() => {
      expect(sessionRegion.queryByRole('meter', { name: 'Context window' })).toBeNull();
      expect(inspector.queryByRole('meter', { name: 'Context window' })).toBeNull();
    });
    expect(detailFetchCount).toBe(1);
  });

  // Touch taps pin the card popover across compatibility mouse-leave without selecting the card.
  it('pins hybrid touch taps on a card indicator without selecting the session', async () => {
    // Arrange a task view with a subagent card reporting context usage.
    const sessionWithUsage = {
      ...SAMPLE_SESSIONS[0],
      id: 'sf-cached-1',
      context_usage: { used_tokens: 84200, limit_tokens: 200000 },
    };
    let detailFetchCount = 0;
    globalThis.fetch = vi.fn(async (input) => {
      const url = String(input);
      if (url.endsWith('/outcomes')) return Response.json({ outcomes_cut: 'boot:1', outcomes: [] });
      if (url.includes('/web/quota')) {
        return Response.json({
          display_mode: 'remaining',
          refreshing: false,
          disabled_subscriptions: [],
          subscriptions: [],
        });
      }
      if (url.includes('/sessions/')) {
        detailFetchCount += 1;
        return Response.json(snapshot);
      }
      if (url.includes('/web/tasks/orch-alpha')) {
        return Response.json({ ...detail, sessions: [sessionWithUsage] });
      }
      return Response.json(page);
    });

    browse('/tasks/orch-alpha');
    const inspector = within(await screen.findByRole('complementary', { name: 'Inspector' }));
    const cardMeter = await inspector.findByRole('meter', { name: 'Context window' });

    // Act: touch tap the card meter and simulate a compatibility mouseLeave.
    tap(cardMeter);
    const detailText = await screen.findByText('84,200/200,000 (42%)');
    await settleHoverLeave(cardMeter);

    // Assert the popover remains visible and the subagent was never opened.
    await waitFor(() => expect(detailText).toBeVisible());
    expect(detailFetchCount).toBe(0);

    // Act: tap outside the popover and indicator to dismiss.
    tap(document.body);
    await waitFor(() => expect(detailText).not.toBeVisible());
    expect(detailFetchCount).toBe(0);
  });

  // A metadata-only task_changed updates and clears cumulative usage across card and open header.
  it('updates and clears subagent cumulative usage on metadata-only task_changed without refetching detail', async () => {
    // Arrange an open delegated subagent starting without cumulative or context metrics.
    let currentSessionUsage: WebSessionUsage | undefined;
    let detailFetchCount = 0;
    globalThis.fetch = vi.fn(async (input) => {
      const url = String(input);
      if (url.endsWith('/outcomes')) return Response.json({ outcomes_cut: 'boot:1', outcomes: [] });
      if (url.includes('/web/quota')) {
        return Response.json({
          display_mode: 'remaining',
          refreshing: false,
          disabled_subscriptions: [],
          subscriptions: [],
        });
      }
      if (url.includes('/sessions/sf-cached-1')) {
        detailFetchCount += 1;
        return Response.json({
          ...snapshot,
          session: { ...snapshot.session, usage: currentSessionUsage },
        });
      }
      if (url.includes('/web/tasks/orch-alpha')) {
        return Response.json({
          ...detail,
          sessions: [{ ...SAMPLE_SESSIONS[0], usage: currentSessionUsage }],
        });
      }
      return Response.json(page);
    });

    browse('/tasks/orch-alpha/sessions/sf-cached-1');
    const sessionRegion = within(await screen.findByRole('region', { name: 'Session detail' }));
    const inspector = within(await screen.findByRole('complementary', { name: 'Inspector' }));
    await inspector.findByRole('list');
    await taskStream();
    expect(detailFetchCount).toBe(1);
    expect(sessionRegion.queryByText(/Session usage:/)).toBeNull();
    expect(inspector.queryByText(/Session usage:/)).toBeNull();

    const emitTaskChanged = () =>
      act(() => StubEventSource.instances.at(-1)?.emitEvent('task_changed', {}));

    // Act on a metadata-only task_changed supplying cumulative tokens and cost.
    currentSessionUsage = {
      total_tokens: 184200,
      input_tokens: 150000,
      output_tokens: 34200,
      cost: { amount: 0.42, currency: 'USD' },
    };
    emitTaskChanged();

    // Assert header and usage-only card both show cumulative usage with unit clarity without refetching detail.
    const headerSr = await sessionRegion.findByText('Session usage: 184K tok, $0.42');
    const cardSr = await inspector.findByText('Session usage: 184K tok, $0.42');
    const headerTrigger = headerSr.closest('[data-surface]') as HTMLElement;
    const cardTrigger = cardSr.closest('[data-surface]') as HTMLElement;
    expect(headerTrigger.querySelector('[aria-hidden="true"]')).toHaveTextContent(
      '184K tok, $0.42',
    );
    expect(cardTrigger.querySelector('[aria-hidden="true"]')).toHaveTextContent('184K tok, $0.42');
    expect(detailFetchCount).toBe(1);

    // Act by clearing cumulative usage via metadata-only task_changed.
    currentSessionUsage = undefined;
    emitTaskChanged();

    await waitFor(() => {
      expect(sessionRegion.queryByText(/Session usage:/)).toBeNull();
      expect(inspector.queryByText(/Session usage:/)).toBeNull();
    });
    expect(detailFetchCount).toBe(1);
  });
});
