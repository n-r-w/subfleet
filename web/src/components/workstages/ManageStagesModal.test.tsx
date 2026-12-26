import { fireEvent, screen, waitFor, within } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import type { WorkStage } from '../../api/types';
import { board, qa, research, stages, waiting } from '../../test/board';
import { registerMonitorShellHooks } from '../../test/monitorShell';
import { browse, page } from '../../test/shell';

describe('Manage stages', () => {
  registerMonitorShellHooks();

  // The dialog edits the same catalog as the board, and the anchored confirmation owns its Escape.
  it('adds, validates, renames, recategorizes, reorders, and confirms exact deletion usage', async () => {
    // Arrange a stateful HTTP substitute for catalog writes and reads.
    let catalog: WorkStage[] = stages.map((stage) =>
      stage.id === qa.id ? { ...stage, active_task_count: 1, archived_task_count: 0 } : stage,
    );
    const writes = vi.fn();
    globalThis.fetch = vi.fn(async (input, init) => {
      const url = new URL(String(input), location.origin);
      const method = init?.method ?? 'GET';
      if (url.pathname.endsWith('/board')) return Response.json(board());
      if (!url.pathname.includes('/work-stages')) return Response.json({ ...page, outcomes: [] });
      const id = url.pathname.split('/').at(-1);
      const body = init?.body && JSON.parse(String(init.body));
      if (method === 'GET') return Response.json({ stages: catalog });
      writes(method, id, body);
      if (method === 'DELETE') {
        catalog = catalog.filter((stage) => stage.id !== id);
        return Response.json({ deleted_id: id, cleared_count: 3 });
      }
      if (id === 'order') {
        catalog = catalog.map((stage) =>
          body.stage_ids.includes(stage.id)
            ? { ...stage, sort_order: body.stage_ids.indexOf(stage.id) }
            : stage,
        );
        return Response.json({ stages: catalog });
      }
      if (catalog.some((stage) => stage.id !== id && stage.name === body.name))
        return Response.json({ error: 'A stage with that name already exists.' }, { status: 409 });
      if (method === 'POST') {
        const created = {
          ...research,
          id: 'new',
          active_task_count: 0,
          archived_task_count: 0,
          ...body,
        };
        catalog = [...catalog, created];
        return Response.json(created);
      }
      const updated = { ...catalog.find((stage) => stage.id === id), ...body };
      catalog = catalog.map((stage) => (stage.id === id ? updated : stage));
      return Response.json(updated);
    });

    // Act and assert: only the board opens the dialog, and duplicate failures stay inline.
    browse();
    fireEvent.click(screen.getByRole('button', { name: 'Workspace board' }));
    const manage = await screen.findByRole('button', { name: 'Manage stages' });
    fireEvent.click(manage);
    const title = await screen.findByText('Manage stages');
    const modal = title.closest<HTMLElement>('[role="dialog"]');
    if (!modal) throw new Error('Missing stage manager dialog');
    expect(modal).toHaveAttribute('aria-labelledby', title.id);
    const dialog = within(modal);
    const name = await dialog.findByRole('textbox', { name: 'New stage name' });
    fireEvent.change(name, { target: { value: research.name } });
    fireEvent.click(dialog.getByRole('button', { name: 'Add stage' }));
    expect(await dialog.findByText('A stage with that name already exists.')).toBeVisible();
    fireEvent.change(name, { target: { value: 'Build' } });
    fireEvent.change(dialog.getByRole('combobox', { name: 'New stage category' }), {
      target: { value: 'active' },
    });
    fireEvent.click(dialog.getByRole('button', { name: 'Add stage' }));
    expect(await dialog.findByRole('textbox', { name: 'Stage name: Build' })).toHaveValue('Build');
    // Assert usage reads as chat counts, with the original breakdown still available.
    expect(dialog.getByText('0 chats')).toHaveAttribute('title', '0 active · 0 archived');
    expect(dialog.getByText('1 chat')).toHaveAttribute('title', '1 active · 0 archived');
    for (const usage of dialog.getAllByText('3 chats'))
      expect(usage).toHaveAttribute('title', '2 active · 1 archived');

    // Act and assert: keyboard rename, category reassignment, and order writes.
    const editable = await dialog.findByDisplayValue(waiting.name);
    fireEvent.change(editable, { target: { value: 'Discard this' } });
    fireEvent.keyDown(editable, { key: 'Escape' });
    expect(editable).toHaveValue(waiting.name);
    fireEvent.change(editable, { target: { value: 'Review' } });
    fireEvent.keyDown(editable, { key: 'Enter' });
    await waitFor(() =>
      expect(writes).toHaveBeenCalledWith('PATCH', waiting.id, { name: 'Review' }),
    );
    fireEvent.click(dialog.getByRole('button', { name: `Move ${qa.name} up` }));
    await waitFor(() =>
      expect(writes).toHaveBeenCalledWith('PUT', 'order', {
        category: 'waiting',
        stage_ids: [qa.id, waiting.id],
      }),
    );
    fireEvent.change(dialog.getByRole('combobox', { name: 'Category for Build' }), {
      target: { value: 'on_hold' },
    });
    await waitFor(() =>
      expect(writes).toHaveBeenCalledWith('PATCH', 'new', { category: 'on_hold' }),
    );

    // Act and assert: confirmation Escape stays inside the editor, then deletion persists.
    const remove = dialog.getByRole('button', { name: 'Delete Research' });
    fireEvent.click(remove);
    const impact = await screen.findByText(
      '3 chats (1 archived) use this stage and will become unstaged.',
    );
    fireEvent.keyDown(impact, { key: 'Escape' });
    expect(modal).toBeInTheDocument();
    expect(writes).not.toHaveBeenCalledWith('DELETE', research.id, undefined);
    fireEvent.click(remove);
    fireEvent.click(await screen.findByRole('button', { name: 'Delete' }));
    await waitFor(() => expect(dialog.queryByDisplayValue(research.name)).toBeNull());
    fireEvent.keyDown(name, { key: 'Escape' });
    await waitFor(() => expect(manage).toHaveFocus());
    expect(screen.getByRole('region', { name: 'Workspace board' })).toBeVisible();
  });
});
