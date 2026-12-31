import { QueryClient } from '@tanstack/react-query';
import { act, fireEvent, screen, waitFor, within } from '@testing-library/react';
import { IDBFactory } from 'fake-indexeddb';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import type { TaskOutcomes } from '../api/types';
import { retryRead } from '../state/readFeedback';
import { detail } from '../test/fixtures';
import { registerMonitorShellHooks } from '../test/monitorShell';
import { faviconBadgeColor, faviconHref, stubAudioContext } from '../test/notifications';
import {
  defaultProjectGroupsShellResponse,
  makeGroupedTask,
  personalProject,
  workProject,
} from '../test/projectGroups';
import { browse, page, StubEventSource } from '../test/shell';

describe('Workbench browser tab and sound notifications', () => {
  registerMonitorShellHooks();

  beforeEach(() => {
    vi.stubGlobal('indexedDB', new IDBFactory());
    localStorage.clear();
    sessionStorage.clear();
    document.title = 'Subfleet Monitor';
    document.head.innerHTML = '<link rel="icon" type="image/svg+xml" href="/favicon.svg" />';
  });

  // Notifications stay daemon-wide across group filters, update hidden tabs via SSE, and disable without clearing unread dots.
  it('alerts across all projects regardless of group filter, updates while hidden, and restores tab without clearing unread dots', async () => {
    // Arrange a Work chat with an intermediate reply and an existing stopped Work chat,
    // plus a Personal project hidden by an active Work-only group filter.
    const audio = stubAudioContext();
    const visibility = vi.spyOn(document, 'visibilityState', 'get').mockReturnValue('visible');
    const workReplyChat = makeGroupedTask('t-work-reply', 'Streaming work chat', workProject, {
      status: 'working',
    });
    const workDoneChat = makeGroupedTask('t-work-done', 'Completed work chat', workProject);
    localStorage.setItem('subfleet:project-groups', JSON.stringify(['grp_work']));

    let currentOutcomes: TaskOutcomes['outcomes'] = [
      {
        id: workReplyChat.id,
        project_key: workProject.key,
        group_ids: ['grp_work'],
        cursor: 0,
        attention_cursor: 10,
      },
      {
        id: workDoneChat.id,
        project_key: workProject.key,
        group_ids: ['grp_work'],
        cursor: 12,
        attention_cursor: 12,
        alert_cursor: 12,
      },
    ];

    globalThis.fetch = vi.fn(async (input) => {
      const url = new URL(String(input), location.origin);
      if (url.pathname.endsWith('/outcomes')) {
        return Response.json({ outcomes_cut: 'boot:1', outcomes: currentOutcomes });
      }
      const shared = defaultProjectGroupsShellResponse(url);
      if (shared) return shared;
      if (url.pathname.endsWith('/tasks')) {
        return Response.json({
          ...page,
          projects: [workProject],
          tasks: [
            { group_key: workProject.key, task: workReplyChat },
            { group_key: workProject.key, task: workDoneChat },
          ],
          groups: [{ key: workProject.key, count: 2 }],
        });
      }
      return Response.json({});
    });

    browse();
    await screen.findByText('Streaming work chat');
    await act(async () => {
      const stream = StubEventSource.instances.at(-1);
      stream?.emitOpen();
      stream?.emitEvent('stream_synced', { boot_id: 'boot', task_synced: false });
    });

    // Assert both Work chats show quiet green dots in the sidebar while tab stays default because notifications are off.
    await waitFor(() => expect(screen.getAllByRole('img', { name: 'Updated' })).toHaveLength(2));
    expect(document.title).toBe('Subfleet Monitor');
    expect(faviconBadgeColor()).toBeNull();

    // Act by opening Settings > General and enabling notifications.
    fireEvent.click(screen.getByRole('button', { name: 'Settings' }));
    const dialog = await screen.findByRole('dialog');
    const toggle = await within(dialog).findByRole('switch', { name: 'Enable notifications' });
    const interval = within(dialog).getByRole('spinbutton', { name: 'Sound interval' });
    expect(toggle).not.toBeChecked();
    expect(interval).toBeDisabled();
    expect(interval).toHaveValue(30);

    fireEvent.click(toggle);
    expect(toggle).toBeChecked();
    expect(interval).toBeEnabled();

    // Assert enabling counts only the 1 stopped alerting chat (not the still-working reply) without replaying sound.
    expect(document.title).toBe('(1) Subfleet Monitor');
    expect(faviconBadgeColor()).toBe('#4ade80');
    expect(audio.plays).toBe(0);

    // Act by closing Settings, hiding the tab, and receiving a failure in the filtered-out Personal group over SSE.
    const closeButton = within(dialog).getAllByRole('button', { name: 'Close' })[0];
    expect(closeButton).toBeDefined();
    if (closeButton) fireEvent.click(closeButton);
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    visibility.mockReturnValue('hidden');
    fireEvent(document, new Event('visibilitychange'));

    currentOutcomes = [
      ...currentOutcomes,
      {
        id: 't-personal-failed',
        project_key: personalProject.key,
        group_ids: ['grp_personal'],
        cursor: 20,
        attention_cursor: 20,
        failure_cursor: 20,
        alert_cursor: 20,
      },
    ];
    await act(async () => {
      StubEventSource.instances.at(-1)?.emitEvent('fleet_changed', {});
    });

    // Assert the hidden tab refetches outcomes, counts the filtered-out failed chat, switches badge to red, and plays once.
    await waitFor(() => expect(document.title).toBe('(2) Subfleet Monitor'));
    expect(faviconBadgeColor()).toBe('#f85149');
    await waitFor(() => expect(audio.plays).toBe(1));

    // Act by returning to the visible tab and turning notifications off in Settings > General.
    visibility.mockReturnValue('visible');
    fireEvent(document, new Event('visibilitychange'));
    fireEvent.click(screen.getByRole('button', { name: 'Settings' }));
    const reopened = await screen.findByRole('dialog');
    fireEvent.click(await within(reopened).findByRole('switch', { name: 'Enable notifications' }));

    // Assert disabling restores the original title and favicon while keeping sidebar unread markers intact.
    expect(document.title).toBe('Subfleet Monitor');
    expect(faviconHref()).toBe('/favicon.svg');
    expect(faviconBadgeColor()).toBeNull();
    expect(screen.getAllByRole('img', { name: 'Updated' })).toHaveLength(2);
  });

  // Never replays historical sound on cold reload with notifications enabled, disconnect-reconnect, or hidden peer enable.
  it('suppresses historical chimes across real shell reload, disconnect-reconnect, and hidden peer enable', async () => {
    // Arrange notifications already enabled before mount with one unread stopped chat.
    const audio = stubAudioContext();
    const visibility = vi.spyOn(document, 'visibilityState', 'get').mockReturnValue('visible');
    localStorage.setItem('subfleet:notifications-enabled', 'on');
    const workDoneChat = makeGroupedTask('t-existing', 'Existing finished chat', workProject);
    let currentOutcomes = [
      {
        id: workDoneChat.id,
        project_key: workProject.key,
        cursor: 12,
        attention_cursor: 12,
        alert_cursor: 12,
      },
    ];

    globalThis.fetch = vi.fn(async (input) => {
      const url = new URL(String(input), location.origin);
      if (url.pathname.endsWith('/outcomes')) {
        return Response.json({ outcomes_cut: 'boot:1', outcomes: currentOutcomes });
      }
      const shared = defaultProjectGroupsShellResponse(url);
      if (shared) return shared;
      if (url.pathname.endsWith('/tasks')) {
        return Response.json({
          ...page,
          projects: [workProject],
          tasks: [{ group_key: workProject.key, task: workDoneChat }],
          groups: [{ key: workProject.key, count: 1 }],
        });
      }
      return Response.json({});
    });

    // Act by mounting the shell (simulating page reload) and completing SSE open + sync.
    const view = browse();
    await screen.findByText('Existing finished chat');
    await act(async () => {
      const stream = StubEventSource.instances.at(-1);
      stream?.emitOpen();
      stream?.emitEvent('stream_synced', { boot_id: 'boot', task_synced: false });
    });

    // Assert cold reload mirrors the existing unread alert in title/favicon with zero chimes.
    await waitFor(() => expect(document.title).toBe('(1) Subfleet Monitor'));
    expect(faviconBadgeColor()).toBe('#4ade80');
    expect(audio.plays).toBe(0);

    // Act by disconnecting, adding an offline completion, and reconnecting.
    await act(async () => {
      StubEventSource.instances.at(-1)?.emitError();
    });
    currentOutcomes = [
      ...currentOutcomes,
      {
        id: 't-offline',
        project_key: workProject.key,
        cursor: 25,
        attention_cursor: 25,
        alert_cursor: 25,
      },
    ];
    await act(async () => {
      const stream = StubEventSource.instances.at(-1);
      stream?.emitOpen();
      stream?.emitEvent('stream_synced', { boot_id: 'boot', task_synced: false });
    });

    // Assert reconnect updates the title to 2 without replaying the offline completion.
    await waitFor(() => expect(document.title).toBe('(2) Subfleet Monitor'));
    expect(audio.plays).toBe(0);

    // Act by delivering a fresh live completion after reconnect.
    currentOutcomes = [
      ...currentOutcomes,
      {
        id: 't-live',
        project_key: workProject.key,
        cursor: 30,
        attention_cursor: 30,
        alert_cursor: 30,
      },
    ];
    await act(async () => {
      StubEventSource.instances.at(-1)?.emitEvent('fleet_changed', {});
    });
    await waitFor(() => expect(document.title).toBe('(3) Subfleet Monitor'));
    await waitFor(() => expect(audio.plays).toBe(1));

    // Act by disabling, hiding the tab, delivering a fleet change while disabled, then enabling via peer storage event.
    view.unmount();
    localStorage.clear();
    document.title = 'Subfleet Monitor';
    const hiddenView = browse();
    await screen.findByText('Existing finished chat');
    await act(async () => {
      const stream = StubEventSource.instances.at(-1);
      stream?.emitOpen();
      stream?.emitEvent('stream_synced', { boot_id: 'boot', task_synced: false });
    });
    visibility.mockReturnValue('hidden');
    fireEvent(document, new Event('visibilitychange'));
    currentOutcomes = [
      ...currentOutcomes,
      {
        id: 't-hidden-off',
        project_key: workProject.key,
        cursor: 40,
        attention_cursor: 40,
        alert_cursor: 40,
      },
    ];
    await act(async () => {
      StubEventSource.instances.at(-1)?.emitEvent('fleet_changed', {});
    });
    localStorage.setItem('subfleet:notifications-enabled', 'on');
    await act(async () => {
      window.dispatchEvent(
        new StorageEvent('storage', {
          key: 'subfleet:notifications-enabled',
          newValue: 'on',
          storageArea: localStorage,
        }),
      );
    });

    // Assert enabling in the stale hidden tab fetches catch-up and updates the title without playing history.
    await waitFor(() => expect(document.title).toBe('(4) Subfleet Monitor'));
    expect(audio.plays).toBe(1);
    hiddenView.unmount();
  });

  // Hidden tabs keep receiving fleet alerts across detached-history outages and recover from paused read retries.
  it('recovers hidden-tab alerts across detached-history disconnects and paused query retries', async () => {
    // Arrange notifications enabled on a detached chat (has_after=true) with production retryRead enabled.
    const audio = stubAudioContext();
    const visibility = vi.spyOn(document, 'visibilityState', 'get').mockReturnValue('visible');
    localStorage.setItem('subfleet:notifications-enabled', 'on');
    let failNextOutcomes = false;
    let currentOutcomes: TaskOutcomes['outcomes'] = [];

    globalThis.fetch = vi.fn(async (input) => {
      const url = new URL(String(input), location.origin);
      if (url.pathname.endsWith('/outcomes')) {
        if (failNextOutcomes) {
          failNextOutcomes = false;
          throw new TypeError('transient network error');
        }
        return Response.json({ outcomes_cut: 'boot:1', outcomes: currentOutcomes });
      }
      if (url.pathname.endsWith(`/tasks/${detail.task.id}`)) {
        return Response.json({ ...detail, has_after: true });
      }
      const shared = defaultProjectGroupsShellResponse(url);
      if (shared) return shared;
      if (url.pathname.endsWith('/tasks')) {
        return Response.json({
          ...page,
          tasks: [{ group_key: detail.task.project.key, task: detail.task }],
        });
      }
      return Response.json({});
    });

    const queryClient = new QueryClient({
      defaultOptions: {
        queries: {
          refetchOnWindowFocus: false,
          retry: retryRead,
          retryDelay: 10,
        },
      },
    });
    const rendered = browse(`/tasks/${detail.task.id}`, { client: queryClient });

    await screen.findByTitle('Check dependencies');
    await act(async () => {
      const stream = StubEventSource.instances.at(-1);
      stream?.emitOpen();
      stream?.emitEvent('stream_synced', { boot_id: 'boot', task_synced: true });
    });

    // Act by hiding the detached tab, failing one outcomes read into paused retry state, then dropping the detached stream.
    visibility.mockReturnValue('hidden');
    fireEvent(document, new Event('visibilitychange'));
    failNextOutcomes = true;
    await act(async () => {
      StubEventSource.instances.at(-1)?.emitEvent('fleet_changed', {});
    });
    await waitFor(() =>
      expect(queryClient.getQueryState(['outcomes'])?.fetchStatus).toBe('paused'),
    );

    // Emit a fresh fleet event after the endpoint recovers while the tab stays hidden.
    currentOutcomes = [
      {
        id: 'other-recovered',
        project_key: workProject.key,
        cursor: 90,
        attention_cursor: 90,
        alert_cursor: 90,
      },
    ];
    await act(async () => {
      StubEventSource.instances.at(-1)?.emitEvent('fleet_changed', {});
    });

    // Assert the paused retry cleared and updated the hidden tab title and sound.
    await waitFor(() => expect(document.title).toBe('(1) Subfleet Monitor'));
    await waitFor(() => expect(audio.plays).toBe(1));

    // Act by dropping the detached stream while hidden (error closes EventSource -> backoff -> taskless fallback).
    const beforeErrorCount = StubEventSource.instances.length;
    await act(async () => {
      StubEventSource.instances.at(-1)?.emitError();
    });
    await waitFor(
      () => expect(StubEventSource.instances.length).toBeGreaterThan(beforeErrorCount),
      {
        timeout: 3000,
      },
    );
    const fallbackStream = StubEventSource.instances.at(-1);
    expect(fallbackStream?.url).not.toContain('task=');
    await act(async () => {
      fallbackStream?.emitOpen();
      fallbackStream?.emitEvent('stream_synced', { boot_id: 'boot', task_synced: false });
    });
    currentOutcomes = [
      ...currentOutcomes,
      {
        id: 'after-detached-outage',
        project_key: workProject.key,
        cursor: 95,
        attention_cursor: 95,
        alert_cursor: 95,
      },
    ];
    await act(async () => {
      fallbackStream?.emitEvent('fleet_changed', {});
    });

    // Assert the hidden taskless fallback stream still delivers alerts before focus returns.
    await waitFor(() => expect(document.title).toBe('(2) Subfleet Monitor'));
    rendered.unmount();
  });
});
