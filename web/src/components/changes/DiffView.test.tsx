import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { ConfigProvider } from 'antd';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { App } from '../../App';
import type { MonitorDemand, WebDiffSection } from '../../api/types';
import { StubEventSource } from '../../test/shell';

/** Sample CRLF working-tree text diff with enough unchanged context lines to collapse. */
const oldContent =
  'line 1\r\nline 2\r\nline 3\r\nline 4\r\nline 5\r\nold middle\r\nline 7\r\nline 8\r\nline 9\r\nline 10\r\n';
const newContent =
  'line 1\r\nline 2\r\nline 3\r\nline 4\r\nline 5\r\nnew middle\r\nline 7\r\nline 8\r\nline 9\r\nline 10\r\n';

/** Starts a standalone DiffViewerPage with controllable daemon responses. */
function openDiff({
  combined = false,
  historical = false,
  layer = historical ? 'commit' : 'local',
  editable = !historical,
  filePath = 'a.ts',
  sections: customSections,
  onSave,
  onDiff,
}: {
  combined?: boolean;
  historical?: boolean;
  layer?: 'local' | 'staged' | 'unstaged' | 'committed' | 'commit';
  editable?: boolean;
  filePath?: string;
  sections?: WebDiffSection[];
  onSave?: (body: Record<string, unknown>) => Response | Promise<Response>;
  onDiff?: (callIndex: number, defaultResponse: () => Response) => Response | Promise<Response>;
} = {}) {
  localStorage.clear();
  const files = [filePath, 'b.ts'].map((path) => ({
    path,
    preview: 'text' as const,
    index: { status: combined || layer === 'staged' ? 'M' : '' },
    worktree: { status: layer === 'staged' ? '' : 'M' },
  }));
  const defaultSections = (): WebDiffSection[] => {
    if (customSections) return customSections;
    if (historical) {
      return [
        {
          section: 'commit',
          kind: 'text',
          editable: false,
          old_name: filePath,
          new_name: filePath,
          old_content: oldContent,
          new_content: newContent,
        },
      ];
    }
    const list: WebDiffSection[] = [];
    if (combined || layer === 'staged') {
      list.push({
        section: 'staged',
        kind: 'text',
        editable: false,
        old_name: filePath,
        new_name: filePath,
        old_content: 'staged old\n',
        new_content: 'staged new\n',
      });
    }
    if (layer !== 'staged') {
      list.push({
        section: 'unstaged',
        kind: 'text',
        editable,
        old_name: filePath,
        new_name: filePath,
        old_content: oldContent,
        new_content: newContent,
        content_hash: 'hash-1',
      });
    }
    return list;
  };
  const state = {
    files,
    sections: defaultSections(),
    demand: undefined as MonitorDemand | undefined,
  };
  let diffCalls = 0;
  const request = vi.fn(async (input: string, init?: RequestInit) => {
    const url = new URL(input, 'http://localhost');
    if (url.pathname.endsWith('/monitor/demand')) {
      state.demand = JSON.parse(String(init?.body)) as MonitorDemand;
      return Response.json({ revision: state.demand.revision }, { status: 202 });
    }
    if (url.pathname.endsWith('/checkout-observation')) {
      return Response.json({
        id: 'selected',
        path: '/repo',
        branch: 'main',
        is_linked: true,
        removed: false,
      });
    }
    if (url.pathname.endsWith('/changes')) {
      return Response.json({
        root: '/repo',
        branch: 'main',
        files: state.files,
        selected_commit: historical
          ? {
              oid: 'abc1234567890',
              short_oid: 'abc1234',
              subject: 'Historical change',
              files: [{ path: filePath, status: 'M', preview: 'text' }],
            }
          : undefined,
        workspaces: [],
      });
    }
    if (url.pathname.endsWith('/diff/file') && init?.method === 'PUT') {
      const body = JSON.parse(String(init.body)) as Record<string, unknown>;
      if (onSave) return onSave(body);
      return Response.json({ content_hash: 'hash-2', size: String(body.content ?? '').length });
    }
    if (url.pathname.endsWith('/diff')) {
      diffCalls += 1;
      const targetPath = url.searchParams.get('path') ?? filePath;
      const file = state.files.find((entry) => entry.path === targetPath) ?? state.files[0];
      const makeDefault = () =>
        Response.json({
          file,
          sections: state.sections,
        });
      if (onDiff) return onDiff(diffCalls, makeDefault);
      return makeDefault();
    }
    throw new Error(`Unexpected request: ${input}`);
  });
  vi.stubGlobal('fetch', request);
  const query = new URLSearchParams({
    root: '/repo',
    diff: filePath,
    worktree: 'selected',
  });
  if (historical) {
    query.set('layer', 'commit');
    query.set('commit', 'abc1234');
  } else if (layer !== 'local') {
    query.set('layer', layer);
  }
  window.history.replaceState({}, '', `/tasks/one/diff?${query}`);
  render(
    <ConfigProvider theme={{ token: { motion: false } }}>
      <App />
    </ConfigProvider>,
  );
  return { state, request };
}

afterEach(() => {
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
  window.history.replaceState({}, '', '/');
});

describe('DiffView', () => {
  // Standalone monitoring refreshes an unchanged M comparison on git hints and purges removed owners.
  it('refreshes an unchanged M comparison on git hints and purges removed standalone owners', async () => {
    // Arrange a cursor-free standalone stream and an already modified file.
    StubEventSource.instances = [];
    vi.stubGlobal('EventSource', StubEventSource);
    const visibility = vi.spyOn(document, 'visibilityState', 'get').mockReturnValue('visible');
    const { state, request } = openDiff();
    await waitFor(() => expect(document.querySelector('.sf-diff-surface')).not.toBeNull());
    const stream = StubEventSource.instances.at(-1);
    expect(stream?.url).toMatch(/\?monitor_only=true$/);
    await act(async () => stream?.emitEvent('monitor_ready', { connection_id: 'diff' }));
    await waitFor(() => expect(state.demand?.interests[0]?.kind).toBe('git'));

    // Act: update disk text without changing status and emit a git dirty hint.
    const firstSection = state.sections[0];
    if (!firstSection) throw new Error('Expected initial section');
    state.sections = [
      {
        ...firstSection,
        new_content: newContent.replace('new middle', 'later middle'),
        content_hash: 'hash-later',
      },
    ];
    await act(async () =>
      stream?.emitEvent('monitor_update', {
        revision: state.demand?.revision,
        items: [{ key: state.demand?.interests[0]?.key, state: 'ready', dirty: true }],
      }),
    );

    // Assert the updated content synced in place via automatic reads.
    await waitFor(() =>
      expect(document.querySelector('.sf-diff-surface')?.textContent).toContain('later middle'),
    );
    expect(
      request.mock.calls.some(
        ([url]) =>
          url.includes('/changes?') &&
          url.includes('selected_only=true') &&
          url.includes('automatic=true'),
      ),
    ).toBe(true);
    expect(
      request.mock.calls.some(([url]) => url.includes('/diff?') && url.includes('automatic=true')),
    ).toBe(true);

    // Act & Assert: hidden tabs ignore hints; removing the bound checkout purges without extra reads.
    visibility.mockReturnValue('hidden');
    await act(async () => document.dispatchEvent(new Event('visibilitychange')));
    const reads = () =>
      request.mock.calls.filter(([url]) => !url.endsWith('/monitor/demand')).length;
    const before = reads();
    await act(async () => {
      stream?.emitEvent('monitor_update', {
        revision: state.demand?.revision,
        items: [{ key: state.demand?.interests[0]?.key, state: 'ready', dirty: true }],
      });
      stream?.emitEvent('monitor_removed', { items: [{ kind: 'checkout', worktree_id: 'peer' }] });
    });
    expect(reads()).toBe(before);

    await act(async () =>
      stream?.emitEvent('monitor_removed', {
        items: [{ kind: 'checkout', worktree_id: 'selected' }],
      }),
    );
    expect(document.querySelector('.sf-diff-surface')).toBeNull();
    expect(reads()).toBe(before);
  });

  // A pinned commit is read-only and does not subscribe to working-tree git hints.
  it('keeps pinned commit diffs strictly read-only without git monitor demand', async () => {
    // Arrange a historical commit diff.
    StubEventSource.instances = [];
    vi.stubGlobal('EventSource', StubEventSource);
    const { state } = openDiff({ historical: true });
    await screen.findByText(/abc1234/);
    const stream = StubEventSource.instances.at(-1);
    await act(async () => stream?.emitEvent('monitor_ready', { connection_id: 'pinned' }));
    await waitFor(() => expect(state.demand?.interests).toEqual([]));

    // Assert the rendered diff surface is strictly non-editable.
    await waitFor(() =>
      expect(document.querySelector('.sf-diff-surface')).toHaveAttribute('data-editable', 'false'),
    );
  });

  // Combined local diff keeps Staged read-only while allowing editing, saving, and conflict overwrite on Unstaged.
  it('edits working-tree Unstaged section, handles 409 conflict overwrite, and guards [ ] inside CM6', async () => {
    // Arrange a combined Staged + Unstaged diff where first save conflicts and second succeeds.
    const saves: Record<string, unknown>[] = [];
    openDiff({
      combined: true,
      onSave: (body) => {
        saves.push(body);
        if (saves.length === 1) {
          return Response.json(
            { code: 'conflict', error: 'Working tree changed externally', current_hash: 'disk-h9' },
            { status: 409 },
          );
        }
        return Response.json({ content_hash: 'saved-h2', size: 42 });
      },
    });

    await waitFor(() => expect(document.querySelectorAll('.sf-diff-surface')).toHaveLength(2));
    const surfaces = document.querySelectorAll<HTMLElement>('.sf-diff-surface');
    expect(surfaces[0]).toHaveAttribute('data-editable', 'false');
    expect(surfaces[1]).toHaveAttribute('data-editable', 'true');

    // Act: edit the working-tree side B of the Unstaged section.
    const editableTextbox = surfaces[1]?.querySelector<HTMLElement>(
      '.cm-merge-b .cm-content[contenteditable="true"]',
    );
    if (!editableTextbox) throw new Error('Expected editable working-tree CM6 pane');

    // Assert pressing ']' while focus is inside the editable CM6 editor does NOT step to b.ts.
    editableTextbox.focus();
    fireEvent.keyDown(editableTextbox, { key: ']' });
    expect(new URLSearchParams(location.search).get('diff')).toBe('a.ts');

    const middleLine = Array.from(editableTextbox.querySelectorAll('.cm-line')).find((el) =>
      el.textContent?.includes('new middle'),
    );
    if (!middleLine) throw new Error('Expected new middle line');
    act(() => {
      middleLine.textContent = 'edited middle';
    });

    // Assert dirty Save and Discard controls appear with wide Discard label, divider, and layout/wrap/context toggles work.
    const saveBtn = await screen.findByRole('button', { name: 'Save' });
    expect(saveBtn).toBeVisible();
    expect(screen.getByRole('button', { name: 'Discard changes' })).toHaveTextContent('Discard');
    expect(document.querySelector('.sf-diff-head .sf-view-header-divider')).not.toBeNull();
    fireEvent.click(screen.getByRole('button', { name: 'Word wrap' }));
    fireEvent.click(screen.getByRole('button', { name: 'Expand all unmodified lines' }));
    fireEvent.click(screen.getByRole('radio', { name: 'Unified' }));
    await waitFor(() =>
      expect(document.querySelectorAll('.sf-diff-surface')[1]?.textContent).toContain(
        'edited middle',
      ),
    );

    // Act: click Save -> hits 409 conflict -> header Save disables -> click Overwrite with my changes.
    fireEvent.click(saveBtn);
    expect(
      await screen.findByText(
        'File changed on disk since you opened it. Reload to discard your edits, or overwrite the disk version.',
      ),
    ).toBeVisible();
    expect(screen.getByRole('button', { name: 'Save' })).toBeDisabled();
    const overwriteBtn = screen.getByRole('button', { name: 'Overwrite with my changes' });
    expect(overwriteBtn).toHaveClass('ant-btn-primary');
    expect(overwriteBtn).toHaveClass('ant-btn-dangerous');
    fireEvent.click(overwriteBtn);

    // Assert both PUT requests carried exact CRLF content and conflict.current_hash on retry.
    await waitFor(() => expect(saves).toHaveLength(2));
    expect(saves[0]?.expected_hash).toBe('hash-1');
    expect(saves[1]?.expected_hash).toBe('disk-h9');
    expect(String(saves[1]?.content)).toContain('edited middle\r\n');
    await waitFor(() => expect(screen.queryByRole('button', { name: 'Save' })).toBeNull());
  });

  // Attempting to step to another file while dirty consults DirtyGuardContext (Cancel / Discard).
  it('guards file stepping when the working-tree diff has unsaved edits', async () => {
    // Arrange an editable working-tree diff and type a change.
    openDiff();
    await waitFor(() =>
      expect(document.querySelector('.sf-diff-surface[data-editable="true"]')).not.toBeNull(),
    );
    const editableTextbox = document.querySelector<HTMLElement>(
      '.sf-diff-surface[data-editable="true"] .cm-merge-b .cm-content[contenteditable="true"]',
    );
    if (!editableTextbox) throw new Error('Expected editable working-tree pane');
    const line = Array.from(editableTextbox.querySelectorAll('.cm-line')).find((el) =>
      el.textContent?.includes('new middle'),
    );
    act(() => {
      if (line) line.textContent = 'dirty edit';
    });
    expect(await screen.findByRole('button', { name: 'Save' })).toBeVisible();

    // Act: click Next file -> guard dialog opens -> Cancel stays on a.ts.
    fireEvent.click(screen.getByRole('button', { name: 'Next file' }));
    const dialog = await screen.findByRole('dialog');
    fireEvent.click(within(dialog).getByRole('button', { name: 'Cancel' }));
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    expect(new URLSearchParams(location.search).get('diff')).toBe('a.ts');

    // Act: click Next file again -> choose Discard -> navigates to b.ts.
    fireEvent.click(screen.getByRole('button', { name: 'Next file' }));
    const secondDialog = await screen.findByRole('dialog');
    fireEvent.click(within(secondDialog).getByRole('button', { name: 'Discard' }));
    await waitFor(() => expect(new URLSearchParams(location.search).get('diff')).toBe('b.ts'));
  });

  // Renders metadata-only plain patches and unavailable diagnostics cleanly without editor controls.
  it('renders metadata plain_patch and unavailable diagnostics accurately', async () => {
    // Arrange a diff with one metadata section and one unavailable section.
    openDiff({
      sections: [
        {
          section: 'staged',
          kind: 'metadata',
          editable: false,
          metadata_note: 'File mode changed 100644 -> 100755',
          plain_patch: 'old mode 100644\nnew mode 100755',
        },
        {
          section: 'unstaged',
          kind: 'unavailable',
          editable: false,
          diagnostic: 'File exceeds 1 MiB diff limit',
        },
      ],
    });

    // Assert metadata note, plain patch, and unavailable diagnostic render cleanly.
    expect(await screen.findByText('File mode changed 100644 -> 100755')).toBeVisible();
    expect(screen.getByText(/old mode 100644/)).toBeVisible();
    expect(screen.getByText('File exceeds 1 MiB diff limit')).toBeVisible();
    expect(screen.queryByRole('button', { name: 'Word wrap' })).toBeNull();
  });

  // Post-save diff refresh must not revert text to retained old bytes or erase CM6 undo history.
  it('preserves saved text and undo history across a delayed post-save diff refresh', async () => {
    // Arrange a working-tree diff whose second GET /diff is deferred after PUT succeeds.
    let savedText = newContent;
    let resolveSecondDiff!: (response: Response) => void;
    let secondDiffRequested = false;
    const { state } = openDiff({
      onSave: (body) => {
        savedText = String(body.content ?? '');
        state.sections = state.sections.map((section) =>
          section.section === 'unstaged'
            ? { ...section, new_content: savedText, content_hash: 'hash-saved' }
            : section,
        );
        return Response.json({ content_hash: 'hash-saved', size: savedText.length });
      },
      onDiff: (callIndex, makeDefault) => {
        if (callIndex === 2) {
          secondDiffRequested = true;
          return new Promise<Response>((resolve) => {
            resolveSecondDiff = resolve;
          });
        }
        return makeDefault();
      },
    });

    await waitFor(() =>
      expect(document.querySelector('.sf-diff-surface[data-editable="true"]')).not.toBeNull(),
    );
    const editableTextbox = document.querySelector<HTMLElement>(
      '.sf-diff-surface[data-editable="true"] .cm-merge-b .cm-content[contenteditable="true"]',
    );
    if (!editableTextbox) throw new Error('Expected editable working-tree pane');

    // Act: edit the middle line and click Save while the second GET /diff stays pending.
    const middleLine = Array.from(editableTextbox.querySelectorAll('.cm-line')).find((el) =>
      el.textContent?.includes('new middle'),
    );
    if (!middleLine) throw new Error('Expected middle line');
    act(() => {
      middleLine.textContent = 'saved middle';
    });
    const saveBtn = await screen.findByRole('button', { name: 'Save' });
    fireEvent.click(saveBtn);
    await waitFor(() => expect(secondDiffRequested).toBe(true));

    // Assert: while second GET is pending, editor still shows 'saved middle' (never reverted to 'new middle').
    expect(editableTextbox.textContent).toContain('saved middle');
    expect(editableTextbox.textContent).not.toContain('new middle');

    // Act: resolve the delayed GET with matching saved hash/content, then press Ctrl+Z to undo.
    await act(async () => {
      resolveSecondDiff(
        Response.json({
          file: state.files[0],
          sections: state.sections,
        }),
      );
    });
    await waitFor(() => expect(screen.queryByRole('button', { name: 'Save' })).toBeNull());
    fireEvent.keyDown(editableTextbox, { key: 'z', ctrlKey: true });

    // Assert undo history survived the self-save echo and restored 'new middle'.
    await waitFor(() => expect(editableTextbox.textContent).toContain('new middle'));
  });

  // Reload diff preserves the draft on failed reload without losing edits.
  it('preserves draft and shows an inline error when Reload diff fails', async () => {
    // Arrange a diff whose first Save conflicts and whose Reload diff GET fails with 500.
    openDiff({
      onSave: () =>
        Response.json(
          { code: 'conflict', error: 'file changed on disk before save', current_hash: 'disk-h2' },
          { status: 409 },
        ),
      onDiff: (callIndex, makeDefault) => {
        if (callIndex >= 2) {
          return Response.json({ error: 'temporary diff failure' }, { status: 500 });
        }
        return makeDefault();
      },
    });

    await waitFor(() =>
      expect(document.querySelector('.sf-diff-surface[data-editable="true"]')).not.toBeNull(),
    );
    const editableTextbox = document.querySelector<HTMLElement>(
      '.sf-diff-surface[data-editable="true"] .cm-merge-b .cm-content[contenteditable="true"]',
    );
    if (!editableTextbox) throw new Error('Expected editable working-tree pane');
    const middleLine = Array.from(editableTextbox.querySelectorAll('.cm-line')).find((el) =>
      el.textContent?.includes('new middle'),
    );
    act(() => {
      if (middleLine) middleLine.textContent = 'precious draft';
    });
    fireEvent.click(await screen.findByRole('button', { name: 'Save' }));
    expect(await screen.findByRole('button', { name: 'Reload diff' })).toBeVisible();

    // Act: click Reload diff while GET /diff returns 500.
    fireEvent.click(screen.getByRole('button', { name: 'Reload diff' }));
    expect(await screen.findByText('temporary diff failure')).toBeVisible();

    // Assert draft was NOT discarded on failed reload.
    expect(editableTextbox.textContent).toContain('precious draft');
  });

  // A delayed Reload diff issues a single GET for the fresh generation and replaces the draft only on success.
  it('deduplicates a delayed Reload diff into one GET and replaces the draft only when it resolves', async () => {
    // Arrange a diff whose Save hits 409 conflict and whose Reload diff GET is deferred.
    let diffCalls = 0;
    let resolveReloadDiff!: (response: Response) => void;
    const { state } = openDiff({
      onSave: () =>
        Response.json(
          { code: 'conflict', error: 'file changed on disk before save', current_hash: 'disk-h2' },
          { status: 409 },
        ),
      onDiff: (callIndex, makeDefault) => {
        diffCalls = callIndex;
        if (callIndex >= 2) {
          return new Promise<Response>((resolve) => {
            resolveReloadDiff = resolve;
          });
        }
        return makeDefault();
      },
    });

    await waitFor(() =>
      expect(document.querySelector('.sf-diff-surface[data-editable="true"]')).not.toBeNull(),
    );
    const editableTextbox = document.querySelector<HTMLElement>(
      '.sf-diff-surface[data-editable="true"] .cm-merge-b .cm-content[contenteditable="true"]',
    );
    if (!editableTextbox) throw new Error('Expected editable working-tree pane');
    const middleLine = Array.from(editableTextbox.querySelectorAll('.cm-line')).find((el) =>
      el.textContent?.includes('new middle'),
    );
    act(() => {
      if (middleLine) middleLine.textContent = 'pending reload draft';
    });
    fireEvent.click(await screen.findByRole('button', { name: 'Save' }));
    const reloadDiffButton = await screen.findByRole('button', { name: 'Reload diff' });
    expect(reloadDiffButton).toBeVisible();

    // Act: trigger Reload diff twice rapidly while the fresh diff request stays pending.
    fireEvent.click(reloadDiffButton);
    fireEvent.click(reloadDiffButton);
    await waitFor(() => expect(diffCalls).toBeGreaterThanOrEqual(2));
    // Give React effects a turn to run so any overlapping observed query would have started.
    await act(async () => {
      await new Promise((resolve) => setTimeout(resolve, 20));
    });

    // Assert only one GET was issued, Reload diff locked with stable loading, and draft remained intact.
    expect(reloadDiffButton).toBeDisabled();
    expect(reloadDiffButton).toHaveClass('sf-stable-loading');
    expect(reloadDiffButton).toHaveClass('ant-btn-loading');
    expect(diffCalls).toBe(2);
    expect(editableTextbox.textContent).toContain('pending reload draft');

    // Act: resolve the single reload GET with updated disk bytes.
    await act(async () => {
      resolveReloadDiff(
        Response.json({
          file: state.files[0],
          sections: state.sections.map((section) =>
            section.section === 'unstaged'
              ? {
                  ...section,
                  new_content: newContent.replace('new middle', 'authoritative disk line'),
                  content_hash: 'disk-h2',
                }
              : section,
          ),
        }),
      );
    });

    // Assert the draft was replaced with the authoritative disk content and no extra GET fired.
    await waitFor(() => expect(editableTextbox.textContent).toContain('authoritative disk line'));
    expect(screen.queryByRole('button', { name: 'Save' })).toBeNull();
    expect(diffCalls).toBe(2);
  });

  // Vanishing from Changes while dirty raises a dismissible notice; discarding transitions retained diff to read-only.
  it('lets Keep my edits dismiss a vanished-diff notice and drops editability once clean', async () => {
    // Arrange a working-tree diff with unsaved edits.
    const { state } = openDiff();
    await waitFor(() =>
      expect(document.querySelector('.sf-diff-surface[data-editable="true"]')).not.toBeNull(),
    );
    const editableTextbox = document.querySelector<HTMLElement>(
      '.sf-diff-surface[data-editable="true"] .cm-merge-b .cm-content[contenteditable="true"]',
    );
    if (!editableTextbox) throw new Error('Expected editable working-tree pane');
    const middleLine = Array.from(editableTextbox.querySelectorAll('.cm-line')).find((el) =>
      el.textContent?.includes('new middle'),
    );
    act(() => {
      if (middleLine) middleLine.textContent = 'vanished draft';
    });
    expect(await screen.findByRole('button', { name: 'Save' })).toBeVisible();

    // Act: remove file from Changes (vanished) and click Refresh diff -> click Keep my edits.
    state.files = [];
    fireEvent.click(screen.getByRole('button', { name: 'Refresh diff' }));
    expect(await screen.findByText('Working-tree diff changed on disk.')).toBeVisible();
    fireEvent.click(screen.getByRole('button', { name: 'Keep my edits' }));

    // Assert Keep my edits dismissed the banner while keeping the pinned draft intact.
    await waitFor(() =>
      expect(screen.queryByText('Working-tree diff changed on disk.')).toBeNull(),
    );
    expect(editableTextbox.textContent).toContain('vanished draft');

    // Act: discard the draft -> retained vanished diff must become strictly read-only.
    fireEvent.click(screen.getByRole('button', { name: 'Discard changes' }));
    const confirmBtn = await screen.findByRole('button', { name: 'Discard' });
    fireEvent.click(confirmBtn);
    await waitFor(() =>
      expect(document.querySelector('.sf-diff-surface')).toHaveAttribute('data-editable', 'false'),
    );
  });

  // Save-side checkout/access loss gates the diff view while write-only permission_denied stays recoverable inline.
  it('routes save-side checkout loss to the lost gate while keeping permission_denied inline', async () => {
    // Arrange a diff whose first save returns permission_denied and second returns 404 checkout lost.
    let putCount = 0;
    openDiff({
      onSave: () => {
        putCount += 1;
        if (putCount === 1) {
          return Response.json(
            { code: 'permission_denied', error: 'file is read-only' },
            { status: 403 },
          );
        }
        return Response.json({ error: 'task not found' }, { status: 404 });
      },
    });

    await waitFor(() =>
      expect(document.querySelector('.sf-diff-surface[data-editable="true"]')).not.toBeNull(),
    );
    const editableTextbox = document.querySelector<HTMLElement>(
      '.sf-diff-surface[data-editable="true"] .cm-merge-b .cm-content[contenteditable="true"]',
    );
    if (!editableTextbox) throw new Error('Expected editable working-tree pane');
    const middleLine = Array.from(editableTextbox.querySelectorAll('.cm-line')).find((el) =>
      el.textContent?.includes('new middle'),
    );
    act(() => {
      if (middleLine) middleLine.textContent = 'attempt save';
    });

    // Act: first Save returns write-only permission_denied -> stays inline with Retry save.
    fireEvent.click(await screen.findByRole('button', { name: 'Save' }));
    expect(await screen.findByText('file is read-only')).toBeVisible();
    expect(screen.getByRole('button', { name: 'Retry save' })).toBeVisible();

    // Act: Retry save returns 404 checkout lost -> lost gate renders problem and removes Save.
    fireEvent.click(screen.getByRole('button', { name: 'Retry save' }));
    expect(await screen.findByText('task not found')).toBeVisible();
    expect(screen.queryByRole('button', { name: 'Save' })).toBeNull();
  });
});
