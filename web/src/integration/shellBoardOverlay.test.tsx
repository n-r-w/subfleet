import { act, fireEvent, screen, waitFor, within } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { board, boardTask, lane, otherProject, stages } from '../test/board';
import { registerMonitorShellHooks } from '../test/monitorShell';
import { browse, detail, page, StubEventSource, task } from '../test/shell';
import { formatFullDateTime } from '../utils/time';

describe('Workspace board shell', () => {
  registerMonitorShellHooks();
  beforeEach(() => localStorage.clear());
  afterEach(() => window.history.replaceState(null, '', '/'));

  // The overlay covers and preserves its workspace while nested controls get Escape first.
  it('covers the workspace and restores focus only after the nested control closes', async () => {
    // Arrange an idle workspace.
    globalThis.fetch = vi.fn(async () => Response.json({ ...page, outcomes: [] }));
    const { container } = browse();
    const workspace = container.querySelector('.sf-work');
    if (!workspace) throw new Error('Missing workspace');

    // Act by opening the board and its settings popover.
    const trigger = screen.getByRole('button', { name: 'Workspace board', pressed: false });
    fireEvent.click(trigger);
    const frame = workspace.querySelector('.sf-board-frame');
    expect(frame).toHaveFocus();
    expect(trigger).toHaveAttribute('aria-pressed', 'true');
    for (const pane of [...workspace.children].filter((child) => child !== frame))
      expect(pane).toHaveAttribute('inert');
    const settings = screen.getByRole('button', { name: 'Settings' });
    fireEvent.click(settings);
    const radio = await screen.findByRole('radio', { name: 'Queue' });
    fireEvent.keyDown(radio, { key: 'Escape' });

    // Assert a second Escape closes just the board and keeps the original workspace.
    expect(settings).toHaveFocus();
    expect(frame).toBeInTheDocument();
    fireEvent.keyDown(settings, { key: 'Escape' });
    expect(frame).not.toBeInTheDocument();
    expect(trigger).toHaveFocus();
    expect(trigger).toHaveAttribute('aria-pressed', 'false');
    expect(within(workspace as HTMLElement).getByRole('main')).not.toHaveAttribute('inert');
  });

  // Covered chats retain unread outcomes, but external acknowledgements remain live.
  it('pauses only local acknowledgement while the active chat is covered', async () => {
    // Arrange unread outcomes for the selected chat and another project.
    const visibility = vi.spyOn(document, 'visibilityState', 'get').mockReturnValue('hidden');
    const other = { ...boardTask, id: 'other', project: otherProject, title: 'Other unread chat' };
    const seenKey = `subfleet:viewed:${task.id}`;
    globalThis.fetch = vi.fn(async (input) => {
      const url = new URL(String(input), location.origin);
      if (url.pathname.endsWith('/board'))
        return Response.json(
          board([lane(boardTask), lane(other)], {
            counts: { ...board().counts, unstaged: 2 },
          }),
        );
      if (url.pathname.endsWith('/work-stages')) return Response.json({ stages });
      if (url.pathname.endsWith('/outcomes'))
        return Response.json({
          outcomes_cut: 'boot:1',
          outcomes: [
            {
              id: task.id,
              cursor: detail.cursor,
              attention_cursor: detail.cursor,
              failure_cursor: detail.cursor,
            },
            { id: other.id, cursor: 1, attention_cursor: 1 },
          ],
        });
      return Response.json(url.pathname.endsWith(task.id) ? detail : page);
    });
    browse(`/tasks/${task.id}`);
    const timeline = await screen.findByTitle('Check dependencies');

    // Act and assert: revealing the browser tab acknowledges nothing underneath the board.
    fireEvent.click(screen.getByRole('button', { name: 'Workspace board' }));
    const scope = within(await screen.findByRole('region', { name: 'Workspace board' }));
    const card = within(await scope.findByRole('link', { name: new RegExp(task.title) }));
    expect(card.queryByRole('img', { name: 'Failed' })).toBeNull();
    visibility.mockReturnValue('visible');
    fireEvent(document, new Event('visibilitychange'));
    expect(await card.findByRole('img', { name: 'Failed' })).toBeVisible();
    expect(localStorage.getItem(seenKey)).toBeNull();

    // Act and assert: another tab can acknowledge its chat; then closing resumes the active chat.
    const otherCard = within(scope.getByRole('link', { name: /Other unread chat/ }));
    expect(otherCard.getByRole('img', { name: 'Updated' })).toBeVisible();
    fireEvent(window, new StorageEvent('storage', { key: 'subfleet:viewed:other', newValue: '1' }));
    expect(otherCard.queryByRole('img', { name: 'Updated' })).toBeNull();
    fireEvent.click(scope.getByRole('button', { name: 'Close workspace board' }));
    await waitFor(() => expect(localStorage.getItem(seenKey)).toBe(String(detail.cursor)));
    expect(screen.getByTitle('Check dependencies')).toBe(timeline);
  });

  // Selecting another card never acknowledges the newly updated chat behind the board.
  it('only acknowledges the selected chat on a BrowserRouter card transition', async () => {
    // Arrange two chats, with the first already viewed at its initial cursor.
    vi.spyOn(document, 'visibilityState', 'get').mockReturnValue('visible');
    const other = { ...boardTask, id: 'target', project: otherProject, title: 'Target chat' };
    const viewed = (id: string) => localStorage.getItem(`subfleet:viewed:${id}`);
    const updatedCursor = detail.cursor + 1;
    let cursor = detail.cursor;
    globalThis.fetch = vi.fn(async (input) => {
      const url = new URL(String(input), location.origin);
      if (url.pathname.endsWith('/board'))
        return Response.json(
          board([lane(boardTask), lane(other)], {
            counts: { ...board().counts, unstaged: 2 },
          }),
        );
      if (url.pathname.endsWith('/work-stages')) return Response.json({ stages });
      if (url.pathname.endsWith('/outcomes'))
        return Response.json({
          outcomes_cut: 'boot:1',
          outcomes: [
            { id: task.id, cursor, attention_cursor: cursor, failure_cursor: cursor },
            { id: other.id, cursor: updatedCursor, attention_cursor: updatedCursor },
          ],
        });
      if (url.pathname.endsWith(other.id))
        return Response.json({ ...detail, task: other, cursor: updatedCursor });
      if (url.pathname.endsWith(task.id)) {
        const entry = detail.timeline[0];
        return Response.json({
          ...detail,
          cursor,
          timeline:
            cursor === updatedCursor && entry
              ? [
                  ...detail.timeline,
                  {
                    ...entry,
                    cursor,
                    workflow: { ...entry.workflow, basis: 'Outcome arrived while covered' },
                  },
                ]
              : detail.timeline,
        });
      }
      return Response.json(page);
    });
    const { container } = browse(`/tasks/${task.id}`, { browser: true });
    await waitFor(() => expect(viewed(task.id)).toBe(String(detail.cursor)));

    // Act and assert: both the updated chat snapshot and its unread outcome arrive under cover.
    const toggle = screen.getByRole('button', { name: 'Workspace board' });
    fireEvent.click(toggle);
    const scope = within(await screen.findByRole('region', { name: 'Workspace board' }));
    await scope.findByRole('link', { name: /Target chat/ });
    cursor = updatedCursor;
    act(() => {
      const stream = StubEventSource.instances.at(-1);
      stream?.emitEvent('fleet_changed', {});
      stream?.emitEvent('task_changed', {});
    });
    expect(await screen.findByTitle('Outcome arrived while covered')).toBeInTheDocument();
    expect(await scope.findByRole('img', { name: 'Failed' })).toBeVisible();
    expect(viewed(task.id)).toBe(String(detail.cursor));
    expect(viewed(other.id)).toBeNull();

    // Act and assert: clicking the timestamp navigates and acknowledges only the target.
    const targetLink = scope.getByRole('link', { name: /^Target chat(?: Updated)?$/ });
    fireEvent.click(within(targetLink).getByTitle(formatFullDateTime(other.created_at)));
    await waitFor(() => expect(viewed(other.id)).toBe(String(updatedCursor)));
    expect(window.location.pathname).toBe(`/tasks/${other.id}`);
    expect(screen.getByRole('main')).toHaveTextContent(other.title);
    expect(viewed(task.id)).toBe(String(detail.cursor));
    expect(container.querySelector('.sf-board-frame')).toBeNull();
    fireEvent.click(toggle);
    const reopened = within(await screen.findByRole('region', { name: 'Workspace board' }));
    expect(await reopened.findByRole('img', { name: 'Failed' })).toBeVisible();
    expect(reopened.queryByRole('img', { name: 'Updated' })).toBeNull();
  });

  // Escape preserves a floating inspector, and a card route dismisses it without changing dock preferences.
  it('gives the board Escape precedence over narrow Activity and preserves its dock preference on navigation', async () => {
    // Arrange a narrow workspace, an open inspector, and a board card for a second task.
    vi.stubGlobal('innerWidth', 800);
    const target = { ...boardTask, id: 'target', title: 'Target chat' };
    globalThis.fetch = vi.fn(async (input) => {
      const url = new URL(String(input), location.origin);
      if (url.pathname.endsWith('/board'))
        return Response.json(
          board([lane(target)], {
            counts: { ...board().counts, unstaged: 1 },
          }),
        );
      if (url.pathname.endsWith('/work-stages')) return Response.json({ stages });
      if (url.pathname.endsWith('/outcomes'))
        return Response.json({ outcomes_cut: 'boot:1', outcomes: [] });
      if (url.pathname.endsWith('/target')) return Response.json({ ...detail, task: target });
      return Response.json(page);
    });
    browse();
    const inspector = screen.getByRole('button', {
      name: 'Activity, Changes, Files, and Terminal',
    });
    fireEvent.click(inspector);
    const trigger = screen.getByRole('button', { name: 'Workspace board' });
    fireEvent.click(trigger);

    // Act and assert: Escape restores just the board trigger; Activity stays open.
    const frame = screen.getByRole('region', { name: 'Workspace board' });
    expect(frame).toHaveFocus();
    expect(screen.getByLabelText('Dismiss panel')).toHaveAttribute('inert');
    fireEvent.keyDown(frame, { key: 'Escape' });
    expect(trigger).toHaveFocus();
    expect(inspector).toHaveAttribute('aria-expanded', 'true');

    // Act and assert: open the alternate task from the board without restoring trigger focus.
    fireEvent.click(trigger);
    const covered = within(screen.getByRole('region', { name: 'Workspace board' }));
    fireEvent.click(await covered.findByRole('link', { name: target.title }));
    expect(await screen.findByRole('main')).toHaveTextContent(target.title);
    expect(screen.queryByRole('region', { name: 'Workspace board' })).toBeNull();
    expect(trigger).not.toHaveFocus();
    expect(inspector).toHaveAttribute('aria-expanded', 'false');
    expect(localStorage.getItem('subfleet:activity')).toBe('open');
  });
});
