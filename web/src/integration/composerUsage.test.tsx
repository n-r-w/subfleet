import { act, fireEvent, screen, waitFor, within } from '@testing-library/react';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import type { Chat, WebContextUsage, WebSessionUsage } from '../api/types';
import composerStyles from '../components/composer/Composer.module.css';
import { changed, controls, working } from '../test/composer';
import { browse } from '../test/shell';
import { connect, managed, peer, ready, typeText } from '../test/workbench';

// Desktop scenarios can hover unless a test opts into touch-only input.
let hoverCapable: boolean;
beforeEach(() => {
  hoverCapable = true;
  const matchMedia = window.matchMedia.bind(window);
  vi.spyOn(window, 'matchMedia').mockImplementation((query) => {
    const result = matchMedia(query);
    if (query === '(hover: hover)') {
      Object.defineProperty(result, 'matches', { value: hoverCapable });
    }
    return result;
  });
});

afterEach(() => {
  vi.restoreAllMocks();
});

// Mount a busy chat with usage and record compaction submissions.
async function browseTouchChat() {
  const mutations: string[] = [];
  peer((path, body) => {
    if (path === 'tasks/orch-alpha')
      return Response.json({
        ...managed,
        chat: {
          ...working,
          controls: { ...controls, compact: true, can_compact: true },
          context_usage: { used_tokens: 82, limit_tokens: 100 },
        },
      });
    if (path === 'tasks/orch-alpha/compact' && body.operation_id) {
      mutations.push(path);
      return Response.json({
        task_id: managed.task.id,
        disposition: 'admitted',
        operation_id: body.operation_id,
      });
    }
  });
  browse('/tasks/orch-alpha');
  await connect();
  const meter = await screen.findByRole('meter', { name: 'Context window' });
  const ring = contextRing(meter);
  return { ring, mutations };
}

// Require the interaction wrapper rather than dispatching events on the meter.
function contextRing(meter: HTMLElement) {
  const ring = meter.closest<HTMLElement>(`.${composerStyles.contextRing}`);
  if (!ring) throw new Error('Missing context ring around usage meter');
  return ring;
}

// Dispatch the pointer and click portions of a touch tap in order.
function tap(target: Element) {
  fireEvent.pointerDown(target, { pointerType: 'touch' });
  fireEvent.click(target);
}

// Let the popover's delayed hover action settle before checking that it stayed open.
async function settleHoverLeave(target: Element, enter?: Element) {
  vi.useFakeTimers();
  try {
    fireEvent.mouseLeave(target);
    if (enter) fireEvent.mouseEnter(enter);
    await act(() => vi.advanceTimersByTimeAsync(200));
  } finally {
    vi.useRealTimers();
  }
}

// Touch-only devices keep usage open through Cancel and submit only on confirmation.
it('keeps touch-only usage open after a compatibility leave and Cancel', async () => {
  // Arrange a busy chat on a non-hover device.
  hoverCapable = false;
  const { ring, mutations } = await browseTouchChat();

  // Act and assert: tap once, then allow the compatibility leave to settle.
  tap(ring);
  const trigger = await screen.findByRole('button', { name: 'Compact context' });
  await settleHoverLeave(ring);
  await waitFor(() => expect(trigger).toBeVisible());

  // Act and assert: Cancel closes only the confirmation without submitting.
  tap(trigger);
  const cancel = await screen.findByRole('button', { name: 'Cancel' });
  tap(cancel);
  await waitFor(() => expect(cancel).not.toBeVisible());
  expect(trigger).toBeVisible();
  expect(mutations).toEqual([]);

  // Act and assert: confirming closes both surfaces and submits exactly once.
  tap(trigger);
  const compact = await screen.findByRole('button', { name: 'Compact' });
  tap(compact);
  await waitFor(() => {
    expect(compact).not.toBeVisible();
    expect(trigger).not.toBeVisible();
    expect(mutations).toEqual(['tasks/orch-alpha/compact']);
  });
});

// Hybrid devices distinguish a touch-opened popover from subsequent mouse use.
it('pins hybrid touch taps until a deliberate dismissal or mouse re-entry', async () => {
  // Arrange a busy chat on a hover-capable device.
  const { ring } = await browseTouchChat();

  // Act and assert: touch re-entry and compatibility leave do not dismiss a tap.
  tap(ring);
  const trigger = await screen.findByRole('button', { name: 'Compact context' });
  fireEvent.pointerOver(ring, { pointerType: 'touch' });
  await settleHoverLeave(ring);
  await waitFor(() => expect(trigger).toBeVisible());

  // Act and assert: tapping the ring again toggles it closed.
  tap(ring);
  await waitFor(() => expect(trigger).not.toBeVisible());

  // Act and assert: tapping outside also closes a touch-opened popover.
  tap(ring);
  await waitFor(() => expect(trigger).toBeVisible());
  tap(screen.getByLabelText('Instruction'));
  await waitFor(() => expect(trigger).not.toBeVisible());

  // Act and assert: mouse re-entry restores normal hover-leave dismissal.
  tap(ring);
  await waitFor(() => expect(trigger).toBeVisible());
  fireEvent.pointerOver(ring, { pointerType: 'mouse' });
  fireEvent.mouseLeave(ring);
  await waitFor(() => expect(trigger).not.toBeVisible());
});

it('refreshes and clears context usage without advancing the transcript', async () => {
  // Arrange a managed task with no initial estimate.
  let usage: Chat['context_usage'];
  peer((path) =>
    path === 'tasks/orch-alpha'
      ? Response.json({ ...managed, chat: { ...ready, controls, context_usage: usage } })
      : undefined,
  );
  browse('/tasks/orch-alpha');
  await connect();
  await screen.findByLabelText('Model');
  const meter = () => screen.queryByRole('meter', { name: /Context window/ });
  expect(meter()).toBeNull();

  // Act and assert zero is distinct from unknown.
  usage = { used_tokens: 0, limit_tokens: 100000 };
  changed();
  const ring = await screen.findByRole('meter', { name: /Context window/ });
  expect(ring).toHaveProperty('value', 0);
  fireEvent.mouseEnter(ring);
  await waitFor(() => expect(screen.getByText('0/100,000 (0%)')).toBeVisible());

  // Act on successive live updates while the detail stays open.
  for (const used of [32000, 70000, 90000, 100000, 120000]) {
    usage = { used_tokens: used, limit_tokens: 100000 };
    changed();
    // Assert the ring stays mounted, even at capacity.
    await waitFor(() => expect(ring).toHaveProperty('value', Math.min(100, used / 1000)));
    expect(meter()).toBe(ring);
  }
  expect(await screen.findByText('120,000/100,000 (120%)')).toBeVisible();

  // Act and assert leaving hides the detail and tapping opens it.
  fireEvent.mouseLeave(ring);
  await waitFor(() => expect(screen.getByText('120,000/100,000 (120%)')).not.toBeVisible());
  fireEvent.click(ring);
  await waitFor(() => expect(screen.getByText('120,000/100,000 (120%)')).toBeVisible());
  // Act on a post-compaction clear where the window limit remains known.
  usage = { limit_tokens: 100000 };
  changed();
  // Assert the ring stays mounted in its cleared state and explains when fresh counts arrive.
  await waitFor(() =>
    expect(ring).toHaveAttribute('aria-valuetext', '–/100,000 · Updates after next reply'),
  );
  expect(meter()).toBe(ring);
  expect(screen.getByText('–/100,000')).toBeVisible();
  expect(screen.getByText('Updates after next reply')).toBeVisible();

  // Act on absent telemetry (such as a backend that never reports capacity).
  usage = undefined;
  changed();
  // Assert no placeholder remains.
  await waitFor(() => expect(meter()).toBeNull());
});

// The usage indicator exposes compaction only when the backend supports it.
it('omits unsupported pointer controls and abandons a confirmation when availability is lost', async () => {
  // Arrange a chat reporting usage but initially without compaction support.
  let compact = false;
  let available = false;
  peer((path) =>
    path === 'tasks/orch-alpha'
      ? Response.json({
          ...managed,
          chat: {
            ...ready,
            controls: { ...controls, compact, can_compact: available },
            context_usage: { used_tokens: 80, limit_tokens: 100 },
          },
        })
      : undefined,
  );
  browse('/tasks/orch-alpha');
  await connect();
  const meter = await screen.findByRole('meter', { name: 'Context window' });

  // Act: tap the non-focusable indicator.
  const ring = contextRing(meter);
  fireEvent.click(ring);
  // Assert usage opens without showing a compaction control or confirmation.
  expect(ring).not.toHaveAttribute('tabindex');
  expect(ring).not.toHaveAttribute('role', 'button');
  await waitFor(() => expect(screen.getByText('80/100 (80%)')).toBeVisible());
  expect(screen.queryByRole('button', { name: 'Compact context' })).not.toBeInTheDocument();
  expect(screen.queryByText('Compact context?')).not.toBeInTheDocument();

  // Act and assert: advertise support, then make the control temporarily available.
  compact = true;
  changed();
  const button = await screen.findByRole('button', { name: 'Compact context' });
  expect(button).toBeDisabled();
  available = true;
  changed();
  await waitFor(() => expect(button).toBeEnabled());
  fireEvent.click(button);
  const confirmation = await screen.findByText('Compact context?');
  await waitFor(() => expect(confirmation).toBeVisible());

  // Act and assert: losing access closes the confirmation; regaining it does not reopen it.
  available = false;
  changed();
  await waitFor(() => expect(confirmation).not.toBeVisible());
  available = true;
  changed();
  await waitFor(() => expect(button).toBeEnabled());
  expect(confirmation).not.toBeVisible();
});

// The same anchored pointer flow protects drafts in both ready and busy chats.
it.each(['idle', 'busy'])(
  'confirms pointer compaction without consuming the draft while %s',
  async (state) => {
    // Arrange a compaction-capable chat with usage and a place to record mutations.
    let usage: Chat['context_usage'] = { used_tokens: 164000, limit_tokens: 200000 };
    const mutations: string[] = [];
    const base = state === 'busy' ? working : ready;
    peer((path, body) => {
      if (path === 'tasks/orch-alpha')
        return Response.json({
          ...managed,
          chat: {
            ...base,
            controls: { ...controls, compact: true, can_compact: true },
            context_usage: usage,
          },
        });
      if (body.operation_id || path.startsWith('operations/')) {
        if (body.operation_id) mutations.push(path);
        return Response.json({
          task_id: managed.task.id,
          disposition: body.operation_id ? 'admitted' : 'completed',
          operation_id: body.operation_id,
        });
      }
    });
    browse('/tasks/orch-alpha');
    await connect();
    const field = await screen.findByLabelText('Instruction');
    typeText(field, 'Unsent follow-up');
    const meter = await screen.findByRole('meter', { name: 'Context window' });
    const ring = contextRing(meter);

    // Act: hover the ring, then click the distinct compaction trigger.
    fireEvent.mouseEnter(ring);
    const trigger = await screen.findByRole('button', { name: 'Compact context' });
    const detail = screen.getByText('164,000/200,000 (82%)');
    await waitFor(() => expect(detail).toBeVisible());
    expect(screen.queryByText('Compact context?')).not.toBeInTheDocument();
    fireEvent.click(trigger);
    const confirmation = await screen.findByText('Compact context?');
    const warning = screen.getByText('The assistant may forget some details.');
    const cancel = await screen.findByRole('button', { name: 'Cancel' });
    const confirm = screen.getByRole('button', { name: 'Compact' });
    // Assert the confirmation copy, focus, and ability to cross between the popovers.
    await waitFor(() => expect(cancel).toHaveFocus());
    expect(warning).toBeVisible();
    expect(confirm).toBeVisible();
    const popup = detail.closest('.ant-popover') ?? detail;
    await settleHoverLeave(popup, cancel);
    for (const inside of [ring, detail, cancel]) {
      fireEvent.pointerDown(inside, { pointerType: 'mouse' });
    }
    expect(detail).toBeVisible();
    expect(confirmation).toBeVisible();

    // Act and assert: Cancel and Escape dismiss only the confirmation, without submitting,
    // even when closing the portaled Popconfirm triggers a hover leave on the outer Popover.
    fireEvent.pointerDown(cancel.firstChild ?? cancel, { pointerType: 'mouse' });
    fireEvent.click(cancel);
    await waitFor(() => expect(confirmation).not.toBeVisible());
    await settleHoverLeave(popup);
    expect(detail).toBeVisible();
    fireEvent.click(trigger);
    await waitFor(() => expect(cancel).toHaveFocus());
    fireEvent.keyDown(cancel, { key: 'Escape' });
    await waitFor(() => expect(confirmation).not.toBeVisible());
    await settleHoverLeave(popup);
    expect(trigger).toHaveFocus();
    expect(detail).toBeVisible();
    expect(mutations).toEqual([]);

    // Act: reopen the confirmation and compact (including pointerDown before click as in real browsers).
    fireEvent.click(trigger);
    await waitFor(() => expect(confirm).toBeVisible());
    fireEvent.pointerDown(confirm.firstChild ?? confirm, { pointerType: 'mouse' });
    fireEvent.click(confirm);
    // Assert both surfaces close, and admission preserves the unrelated draft.
    await waitFor(() => expect(mutations).toEqual(['tasks/orch-alpha/compact']));
    await waitFor(() => {
      expect(detail).not.toBeVisible();
      expect(confirmation).not.toBeVisible();
    });
    expect(field.textContent).toBe('Unsent follow-up');

    // Act and assert: cleared post-compaction usage keeps the ring in place without reopening popovers.
    usage = { limit_tokens: 200000 };
    changed();
    await waitFor(() =>
      expect(meter).toHaveAttribute('aria-valuetext', '–/200,000 · Updates after next reply'),
    );
    expect(confirmation).not.toBeVisible();
    expect(screen.queryByRole('button', { name: 'Compact context' })).not.toBeInTheDocument();

    // Act and assert: opening the cleared ring still surfaces the known limit and compaction control.
    fireEvent.click(ring);
    await waitFor(() => expect(screen.getByText('–/200,000')).toBeVisible());
    expect(screen.getByText('Updates after next reply')).toBeVisible();
    expect(screen.getByRole('button', { name: 'Compact context' })).toBeVisible();
    fireEvent.pointerDown(field, { pointerType: state === 'idle' ? 'mouse' : 'touch' });
    await waitFor(() => expect(screen.getByText('–/200,000')).not.toBeVisible());

    // Act and assert: fresh usage updates the same ring without reopening popovers, and click-away closes both surfaces.
    usage = { used_tokens: 82000, limit_tokens: 200000 };
    changed();
    await waitFor(() => expect(meter).toHaveProperty('value', 41));
    expect(screen.queryByRole('button', { name: 'Compact context' })).not.toBeInTheDocument();
    fireEvent.click(ring);
    fireEvent.click(await screen.findByRole('button', { name: 'Compact context' }));
    const reopened = await screen.findByText('Compact context?');
    await waitFor(() => expect(reopened).toBeVisible());
    fireEvent.pointerDown(field, { pointerType: state === 'idle' ? 'mouse' : 'touch' });
    await waitFor(() => {
      expect(screen.getByText('82,000/200,000 (41%)')).not.toBeVisible();
      expect(reopened).not.toBeVisible();
    });
    expect(mutations).toEqual(['tasks/orch-alpha/compact']);
  },
);

// Main chats fold cumulative session usage into the context ring popover and fall back when context is absent.
it('folds main chat cumulative usage into the context ring popover and falls back when context_usage is absent', async () => {
  // Arrange a managed task starting with both context_usage and full cumulative usage.
  let contextUsage: WebContextUsage | undefined = { used_tokens: 156400, limit_tokens: 200000 };
  let sessionUsage: WebSessionUsage | undefined = {
    total_tokens: 184200,
    input_tokens: 150000,
    output_tokens: 34200,
    cached_input_tokens: 120000,
    cost: { amount: 0.42, currency: 'USD' },
  };
  peer((path) =>
    path === 'tasks/orch-alpha'
      ? Response.json({
          ...managed,
          chat: {
            ...ready,
            controls: { ...controls, compact: true, can_compact: true },
            context_usage: contextUsage,
            usage: sessionUsage,
          },
        })
      : undefined,
  );
  browse('/tasks/orch-alpha');
  await connect();

  // Assert only the context ring renders visibly inline while preserving the closed accessible cumulative summary.
  const meter = await screen.findByRole('meter', { name: 'Context window' });
  const ring = contextRing(meter);
  const submitBar = ring.closest(`.${composerStyles.submit}`) as HTMLElement;
  expect(submitBar.querySelector('.sf-session-usage')).toBeNull();
  const ringSr = within(submitBar).getByText('Session usage: 184K tokens · $0.42');
  expect(ringSr).toHaveClass('sf-sr-only');
  expect(ring).not.toHaveAttribute('tabindex');

  fireEvent.mouseEnter(ring);
  await waitFor(() => expect(screen.getByText('156,400/200,000 (78%)')).toBeVisible());
  expect(screen.getByText('Session usage')).toBeVisible();
  expect(screen.getByText('184,200')).toBeVisible();
  expect(screen.getByText('120,000 (80%)')).toBeVisible();
  expect(screen.getByText('$0.42')).toBeVisible();
  expect(screen.getByRole('button', { name: 'Compact context' })).toBeVisible();

  // Act: clear context_usage after compaction (limit only) while keeping cumulative session usage.
  contextUsage = { limit_tokens: 200000 };
  changed();
  await waitFor(() => expect(screen.getByText('–/200,000')).toBeVisible());
  expect(screen.getByText('Updates after next reply')).toBeVisible();
  expect(screen.getByText('Session usage')).toBeVisible();
  expect(screen.getByText('184,200')).toBeVisible();
  fireEvent.mouseLeave(ring);

  // Act: remove context_usage and switch to cost-only cumulative usage via metadata-only task_changed.
  contextUsage = undefined;
  sessionUsage = { cost: { amount: 0.14, currency: 'USD' } };
  changed();
  await waitFor(() => {
    expect(screen.queryByRole('meter', { name: 'Context window' })).toBeNull();
    const costSummary = screen
      .getByText('Session usage: $0.14')
      .closest('[data-surface]') as HTMLElement;
    expect(costSummary.querySelector('[aria-hidden="true"]')).toHaveTextContent('$0.14');
    expect(costSummary).not.toHaveAttribute('tabindex');
    expect(costSummary.closest('button')).toBeNull();
  });

  // Act: switch to tokens-only usage, then omit usage completely.
  sessionUsage = { total_tokens: 52000, input_tokens: 40000, output_tokens: 12000 };
  changed();
  await waitFor(() => {
    const tokenSummary = screen
      .getByText('Session usage: 52K tokens')
      .closest('[data-surface]') as HTMLElement;
    expect(tokenSummary.querySelector('[aria-hidden="true"]')).toHaveTextContent('52K tokens');
  });

  sessionUsage = undefined;
  changed();
  await waitFor(() => expect(screen.queryByText(/Session usage:/)).toBeNull());
});

// Archived and removed-worktree read-only bars show one unified context ring with cumulative usage in its popover.
it.each(['archived', 'removed'] as const)(
  'shows unified read-only session metrics in the %s chat bar when available',
  async (mode) => {
    // Arrange an archived or removed-worktree managed chat carrying both metrics.
    const taskOverride =
      mode === 'archived'
        ? { ...managed.task, archived: true }
        : {
            ...managed.task,
            worktree: {
              id: 'wt-1',
              name: 'feature',
              branch: 'feat/metrics',
              path: '/tmp/wt',
              is_linked: true,
              removed: true,
              branch_exists: true,
            },
          };
    peer((path) =>
      path === 'tasks/orch-alpha'
        ? Response.json({
            ...managed,
            task: taskOverride,
            chat: {
              ...ready,
              controls,
              context_usage: { used_tokens: 122400, limit_tokens: 200000 },
              usage: { total_tokens: 184200, cost: { amount: 0.42, currency: 'USD' } },
            },
          })
        : undefined,
    );
    browse('/tasks/orch-alpha');
    await connect();

    // Assert the read-only footer displays only the context ring visibly while keeping closed accessible usage text.
    const sr = await screen.findByText('Session usage: 184K tokens · $0.42');
    const metrics = sr.closest('.sf-archived-bar .sf-archived-metrics') as HTMLElement;
    expect(metrics).not.toBeNull();
    expect(sr).toHaveClass('sf-sr-only');
    expect(metrics.querySelector('.sf-session-usage')).toBeNull();
    const meter = within(metrics).getByRole('meter', { name: 'Context window' });
    expect(meter).toHaveTextContent('61%');

    fireEvent.click(meter);
    await waitFor(() => expect(screen.getByText('122,400/200,000 (61%)')).toBeVisible());
    expect(screen.getByText('Session usage')).toBeVisible();
    expect(screen.getByText('184,200')).toBeVisible();
    expect(screen.getByText('$0.42')).toBeVisible();
  },
);

// Archived bars fall back to a standalone cumulative summary when context usage is absent or cleared.
it('shows standalone cumulative usage in archived bars when context_usage is unavailable', async () => {
  // Arrange an archived chat with cleared limit-only context and preserved cumulative usage.
  peer((path) =>
    path === 'tasks/orch-alpha'
      ? Response.json({
          ...managed,
          task: { ...managed.task, archived: true },
          chat: {
            ...ready,
            controls,
            context_usage: { limit_tokens: 200000 },
            usage: { total_tokens: 184200, input_tokens: 150000, output_tokens: 34200 },
          },
        })
      : undefined,
  );
  browse('/tasks/orch-alpha');
  await connect();

  // Assert the archived footer falls back to a clean cumulative summary chip and opens its breakdown popover.
  const sr = await screen.findByText('Session usage: 184K tokens');
  const metrics = sr.closest('.sf-archived-bar .sf-archived-metrics') as HTMLElement;
  expect(metrics).not.toBeNull();
  expect(within(metrics).queryByRole('meter', { name: 'Context window' })).toBeNull();
  const summary = sr.closest('[data-surface]') as HTMLElement;
  expect(summary.querySelector('[aria-hidden="true"]')).toHaveTextContent('184K tokens');

  fireEvent.click(summary);
  await waitFor(() => expect(screen.getByText('184,200')).toBeVisible());
});
