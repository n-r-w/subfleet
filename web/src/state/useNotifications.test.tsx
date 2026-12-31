import { act, cleanup, renderHook, waitFor } from '@testing-library/react';
import { IDBFactory } from 'fake-indexeddb';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { faviconBadgeColor, faviconHref, stubAudioContext } from '../test/notifications';
import {
  DEFAULT_NOTIFICATION_INTERVAL_SECONDS,
  parseNotificationInterval,
  parsePositiveWholeSeconds,
  type TabNotificationsOptions,
  useNotificationPreferences,
  useTabNotifications,
} from './useNotifications';
import type { AlertOutcome, AlertsSnapshot } from './useOutcomes';

/** Builds an AlertsSnapshot from concise tuples for unit tests. */
function makeSnapshot(
  entries: Array<[string, 'Updated' | 'Failed', number]>,
  {
    ready = true,
    fresh = true,
    settledSeq = 1,
    latestStartSeq = settledSeq,
  }: Partial<Omit<AlertsSnapshot, 'alerts'>> = {},
): AlertsSnapshot {
  return {
    alerts: new Map<string, AlertOutcome>(
      entries.map(([id, badge, cursor]) => [id, { badge, cursor }]),
    ),
    ready,
    fresh,
    settledSeq,
    latestStartSeq,
  };
}

beforeEach(() => {
  localStorage.clear();
  document.title = 'Subfleet Monitor';
  document.head.innerHTML = '<link rel="icon" type="image/svg+xml" href="/favicon.svg" />';
});

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
  vi.useRealTimers();
  localStorage.clear();
});

describe('useNotificationPreferences', () => {
  // Persists enabled state and interval locally, keeping the interval when disabled and syncing across tabs.
  it('defaults to disabled with a 30s interval, preserves interval across disable, and syncs across tabs', () => {
    // Arrange clean browser storage.
    const { result } = renderHook(() => useNotificationPreferences());

    // Assert defaults match specification.
    expect(result.current.enabled).toBe(false);
    expect(result.current.intervalSeconds).toBe(DEFAULT_NOTIFICATION_INTERVAL_SECONDS);

    // Act by enabling, setting a custom interval over one day, and disabling again.
    act(() => {
      result.current.setEnabled(true);
      result.current.setIntervalSeconds(90000);
    });
    expect(result.current.enabled).toBe(true);
    expect(result.current.intervalSeconds).toBe(90000);

    act(() => result.current.setEnabled(false));

    // Assert disabling keeps the configured interval in state and storage without capping.
    expect(result.current.enabled).toBe(false);
    expect(result.current.intervalSeconds).toBe(90000);
    expect(localStorage.getItem('subfleet:notifications-enabled')).toBe('off');
    expect(localStorage.getItem('subfleet:notifications-interval')).toBe('90000');

    // Act by receiving cross-tab storage updates from another tab.
    act(() => {
      window.dispatchEvent(
        new StorageEvent('storage', {
          key: 'subfleet:notifications-enabled',
          newValue: 'on',
          storageArea: localStorage,
        }),
      );
      window.dispatchEvent(
        new StorageEvent('storage', {
          key: 'subfleet:notifications-interval',
          newValue: '12',
          storageArea: localStorage,
        }),
      );
    });

    // Assert both preferences mirror peer-tab changes immediately.
    expect(result.current.enabled).toBe(true);
    expect(result.current.intervalSeconds).toBe(12);
  });

  // Invalid persisted interval strings fall back to the default while positive integers stay uncapped.
  it('validates positive whole-second intervals without silently clamping valid large durations', () => {
    // Assert invalid strings reject or fall back while positive whole numbers parse intact.
    expect(parsePositiveWholeSeconds('')).toBeUndefined();
    expect(parsePositiveWholeSeconds('0')).toBeUndefined();
    expect(parsePositiveWholeSeconds('-5')).toBeUndefined();
    expect(parsePositiveWholeSeconds('1.5')).toBeUndefined();
    expect(parsePositiveWholeSeconds('abc')).toBeUndefined();
    expect(parsePositiveWholeSeconds('90000')).toBe(90000);
    expect(parseNotificationInterval('bad')).toBe(30);
    expect(parseNotificationInterval('90000')).toBe(90000);
  });
});

describe('useTabNotifications', () => {
  // Mirrors alert counts and red-over-green priority in document title and favicon badge circle, restoring on clear or disable.
  it('updates title and favicon badge dot across Updated, Failed, Mixed, downgrade, disable, and clear', () => {
    // Arrange notifications enabled with one updated chat.
    stubAudioContext();
    const baseProps: TabNotificationsOptions = {
      enabled: true,
      intervalSeconds: 30,
      alertsSnapshot: makeSnapshot([['chat-1', 'Updated', 10]], { settledSeq: 1 }),
      connectionState: 'live',
    };
    const { rerender } = renderHook(
      (props: TabNotificationsOptions) => useTabNotifications(props),
      {
        initialProps: baseProps,
      },
    );

    // Assert green badge circle and count prefix appear immediately.
    expect(document.title).toBe('(1) Subfleet Monitor');
    expect(faviconBadgeColor()).toBe('#4ade80');

    // Act by adding a failed chat alongside the updated chat.
    rerender({
      ...baseProps,
      alertsSnapshot: makeSnapshot(
        [
          ['chat-1', 'Updated', 10],
          ['chat-2', 'Failed', 20],
        ],
        { settledSeq: 2 },
      ),
    });

    // Assert red takes priority and count shows both alerting chats.
    expect(document.title).toBe('(2) Subfleet Monitor');
    expect(faviconBadgeColor()).toBe('#f85149');

    // Act by clearing the failed chat while the updated chat remains unread.
    rerender({
      ...baseProps,
      alertsSnapshot: makeSnapshot([['chat-1', 'Updated', 10]], { settledSeq: 3 }),
    });

    // Assert the badge dot switches back from red to green.
    expect(document.title).toBe('(1) Subfleet Monitor');
    expect(faviconBadgeColor()).toBe('#4ade80');

    // Act by turning notifications off while an alert remains unread.
    rerender({
      ...baseProps,
      enabled: false,
      alertsSnapshot: makeSnapshot([['chat-1', 'Updated', 10]], { settledSeq: 3 }),
    });

    // Assert disabling restores original title and favicon immediately.
    expect(document.title).toBe('Subfleet Monitor');
    expect(faviconHref()).toBe('/favicon.svg');
    expect(faviconBadgeColor()).toBeNull();

    // Act by re-enabling, then clearing all alerts.
    rerender({
      ...baseProps,
      enabled: true,
      alertsSnapshot: makeSnapshot([['chat-1', 'Updated', 10]], { settledSeq: 3 }),
    });
    expect(document.title).toBe('(1) Subfleet Monitor');

    rerender({
      ...baseProps,
      enabled: true,
      alertsSnapshot: makeSnapshot([], { settledSeq: 4 }),
    });

    // Assert clearing all alerts restores the original title and favicon.
    expect(document.title).toBe('Subfleet Monitor');
    expect(faviconHref()).toBe('/favicon.svg');
  });

  // Never replays historical alerts on reload, stale enable, or reconnect (including pre-reconnect in-flight reads).
  it('suppresses sound replay on reload, stale enable, and reconnect with in-flight pre-reconnect reads', () => {
    // Arrange initial page load with an already-unread alerting chat.
    vi.useFakeTimers();
    vi.setSystemTime(new Date('2026-12-31T10:00:00Z'));
    const audio = stubAudioContext();
    const initial: TabNotificationsOptions = {
      enabled: true,
      intervalSeconds: 30,
      alertsSnapshot: makeSnapshot([['old-1', 'Updated', 10]], { settledSeq: 1 }),
      connectionState: 'live',
    };
    const { rerender } = renderHook(
      (props: TabNotificationsOptions) => useTabNotifications(props),
      {
        initialProps: initial,
      },
    );

    // Assert initial load updates the tab without replaying sound.
    expect(document.title).toBe('(1) Subfleet Monitor');
    expect(audio.plays).toBe(0);

    // Act by disconnecting while fetch #2 is already in flight, reconnecting, settling fetch #2, then post-reconnect fetch #3.
    rerender({
      ...initial,
      alertsSnapshot: makeSnapshot([['old-1', 'Updated', 10]], {
        fresh: false,
        settledSeq: 1,
        latestStartSeq: 2,
      }),
      connectionState: 'disconnected',
    });
    rerender({
      ...initial,
      alertsSnapshot: makeSnapshot(
        [
          ['old-1', 'Updated', 10],
          ['pre-reconnect', 'Updated', 15],
        ],
        { fresh: true, settledSeq: 2, latestStartSeq: 2 },
      ),
      connectionState: 'live',
    });
    rerender({
      ...initial,
      alertsSnapshot: makeSnapshot(
        [
          ['old-1', 'Updated', 10],
          ['pre-reconnect', 'Updated', 15],
          ['offline-2', 'Failed', 20],
        ],
        { fresh: true, settledSeq: 3, latestStartSeq: 3 },
      ),
      connectionState: 'live',
    });

    // Assert neither pre-reconnect nor post-reconnect catch-up replays audio.
    expect(document.title).toBe('(3) Subfleet Monitor');
    expect(audio.plays).toBe(0);

    // Act by receiving a genuinely new live completion after the post-reconnect baseline settled.
    rerender({
      ...initial,
      alertsSnapshot: makeSnapshot(
        [
          ['old-1', 'Updated', 10],
          ['pre-reconnect', 'Updated', 15],
          ['offline-2', 'Failed', 20],
          ['live-3', 'Updated', 30],
        ],
        { fresh: true, settledSeq: 4, latestStartSeq: 4 },
      ),
      connectionState: 'live',
    });

    // Assert the new live outcome triggers exactly one sound.
    expect(audio.plays).toBe(1);

    // Act by disabling, then re-enabling while the cache is invalidated (stale) before the catch-up read completes.
    vi.advanceTimersByTime(60_000);
    rerender({
      ...initial,
      enabled: false,
      alertsSnapshot: makeSnapshot([['old-1', 'Updated', 10]], {
        fresh: false,
        settledSeq: 4,
        latestStartSeq: 4,
      }),
    });
    rerender({
      ...initial,
      enabled: true,
      alertsSnapshot: makeSnapshot([['old-1', 'Updated', 10]], {
        fresh: false,
        settledSeq: 4,
        latestStartSeq: 5,
      }),
    });
    rerender({
      ...initial,
      enabled: true,
      alertsSnapshot: makeSnapshot(
        [
          ['old-1', 'Updated', 10],
          ['while-off-4', 'Updated', 40],
        ],
        { fresh: true, settledSeq: 5, latestStartSeq: 5 },
      ),
    });

    // Assert disabling closes the live AudioContext and waiting for the fresh catch-up snapshot prevents replay.
    expect(audio.closes).toBe(1);
    expect(document.title).toBe('(2) Subfleet Monitor');
    expect(audio.plays).toBe(1);
  });

  // Serializes cross-tab decisions in IndexedDB so simultaneous, delayed, and suppressed peer alerts never double-chime.
  it('deduplicates simultaneous, delayed-past-interval, and suppressed outcomes across peer tabs via IndexedDB', async () => {
    // Arrange a clean browser IndexedDB instance shared by two independent mounted tab hooks with a 1s cooldown.
    vi.stubGlobal('indexedDB', new IDBFactory());
    let now = Date.parse('2026-12-31T10:00:00Z');
    vi.spyOn(Date, 'now').mockImplementation(() => now);
    const audio = stubAudioContext();

    const empty = makeSnapshot([], { settledSeq: 1 });
    const tab1 = renderHook((props: TabNotificationsOptions) => useTabNotifications(props), {
      initialProps: {
        enabled: true,
        intervalSeconds: 1,
        alertsSnapshot: empty,
        connectionState: 'live',
      },
    });
    const tab2 = renderHook((props: TabNotificationsOptions) => useTabNotifications(props), {
      initialProps: {
        enabled: true,
        intervalSeconds: 1,
        alertsSnapshot: empty,
        connectionState: 'live',
      },
    });

    // Act by delivering the exact same alert cursor 5 to both tabs simultaneously.
    const sameAlert = makeSnapshot([['task-a', 'Updated', 5]], { settledSeq: 2 });
    tab1.rerender({
      enabled: true,
      intervalSeconds: 1,
      alertsSnapshot: sameAlert,
      connectionState: 'live',
    });
    tab2.rerender({
      enabled: true,
      intervalSeconds: 1,
      alertsSnapshot: sameAlert,
      connectionState: 'live',
    });

    // Assert serialized IndexedDB transactions emit only one tone across both tabs.
    await waitFor(() => expect(audio.plays).toBe(1));

    // Act by delivering a second task within cooldown to tab1 (suppressed), then delivering both delayed past 1s to tab2.
    now += 400;
    tab1.rerender({
      enabled: true,
      intervalSeconds: 1,
      alertsSnapshot: makeSnapshot(
        [
          ['task-a', 'Updated', 5],
          ['task-b', 'Failed', 6],
        ],
        { settledSeq: 3 },
      ),
      connectionState: 'live',
    });
    await act(async () => {
      await new Promise((resolve) => setTimeout(resolve, 20));
    });
    expect(audio.plays).toBe(1);

    // Advance past the 1s cooldown and deliver task-b (cursor 6) and a delayed copy of task-a (cursor 5) to tab2.
    now += 1500;
    tab2.rerender({
      enabled: true,
      intervalSeconds: 1,
      alertsSnapshot: makeSnapshot(
        [
          ['task-a', 'Updated', 5],
          ['task-b', 'Failed', 6],
        ],
        { settledSeq: 3 },
      ),
      connectionState: 'live',
    });
    await act(async () => {
      await new Promise((resolve) => setTimeout(resolve, 20));
    });

    // Assert neither the already-played task-a nor the interval-suppressed task-b replays in tab2 after cooldown.
    expect(audio.plays).toBe(1);

    // Act with a genuinely new cursor on task-c after cooldown.
    tab2.rerender({
      enabled: true,
      intervalSeconds: 1,
      alertsSnapshot: makeSnapshot(
        [
          ['task-a', 'Updated', 5],
          ['task-b', 'Failed', 6],
          ['task-c', 'Updated', 7],
        ],
        { settledSeq: 4 },
      ),
      connectionState: 'live',
    });

    // Assert the new unhandled outcome plays once.
    await waitFor(() => expect(audio.plays).toBe(2));
  });

  // Autoplay blocks, broken audio setup, and viewed-during-resume alerts never play stale chimes or silence peers.
  it('keeps indicators working on autoplay or device failure and skips stale alerts viewed before prompt resume', async () => {
    // Arrange a broken AudioContext whose oscillator setup throws.
    vi.useFakeTimers();
    vi.setSystemTime(new Date('2026-12-31T10:00:00Z'));
    stubAudioContext({ throwOnCreateOscillator: true });
    const base: TabNotificationsOptions = {
      enabled: true,
      intervalSeconds: 30,
      alertsSnapshot: makeSnapshot([], { settledSeq: 1 }),
      connectionState: 'live',
    };
    const broken = renderHook((props: TabNotificationsOptions) => useTabNotifications(props), {
      initialProps: base,
    });

    // Act by receiving a failure alert while audio node creation throws.
    broken.rerender({
      ...base,
      alertsSnapshot: makeSnapshot([['device-err', 'Failed', 50]], { settledSeq: 2 }),
    });

    // Assert visual tab indicators update cleanly and the failed device did not spend the shared ledger.
    expect(document.title).toBe('(1) Subfleet Monitor');
    expect(faviconBadgeColor()).toBe('#f85149');
    expect(localStorage.getItem('subfleet:notifications-sound-ledger')).toBeNull();
    broken.unmount();

    // Arrange a suspended AudioContext whose prompt resume resolves after the alert is already viewed.
    const suspended = stubAudioContext({ initialState: 'suspended', manualResume: true });
    const tab = renderHook((props: TabNotificationsOptions) => useTabNotifications(props), {
      initialProps: base,
    });

    // Act by receiving a new alert, clearing it as viewed before resume resolves, then resolving resume within 50ms.
    tab.rerender({
      ...base,
      alertsSnapshot: makeSnapshot([['viewed-fast', 'Updated', 60]], { settledSeq: 2 }),
    });
    expect(suspended.resumes).toBe(1);
    tab.rerender({
      ...base,
      alertsSnapshot: makeSnapshot([], { settledSeq: 3 }),
    });
    vi.advanceTimersByTime(50);
    await act(async () => {
      suspended.resolveResume();
      await Promise.resolve();
    });

    // Assert the viewed alert does not chime on prompt resume, nor does a late resume after an autoplay block.
    expect(suspended.plays).toBe(0);
    expect(localStorage.getItem('subfleet:notifications-sound-ledger')).toBeNull();
    tab.unmount();

    const blocked = stubAudioContext({ initialState: 'suspended', manualResume: true });
    const blockedTab = renderHook((props: TabNotificationsOptions) => useTabNotifications(props), {
      initialProps: base,
    });
    blockedTab.rerender({
      ...base,
      alertsSnapshot: makeSnapshot([['late-blocked', 'Updated', 61]], { settledSeq: 2 }),
    });
    expect(blocked.resumes).toBe(1);
    vi.advanceTimersByTime(5_000);
    await act(async () => {
      blocked.resolveResume();
      await Promise.resolve();
    });
    expect(blocked.plays).toBe(0);
    expect(localStorage.getItem('subfleet:notifications-sound-ledger')).toBeNull();
  });
});
