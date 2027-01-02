import { EditorView } from '@codemirror/view';
import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { ConfigProvider } from 'antd';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { App } from '../../App';
import type { MonitorDemand, WebDiffSection } from '../../api/types';
import { inspector } from '../../test/fileBrowser';
import { stubElementWidth } from '../../test/layout';
import { daemon, repo, route } from '../../test/projectWorkspace';
import { browse, StubEventSource } from '../../test/shell';
import { connect } from '../../test/workbench';

/** Sample CRLF working-tree text diff with enough unchanged context lines to collapse. */
const oldContent =
  'start\r\nmore\r\ncontext\r\nline 1\r\nline 2\r\nline 3\r\nline 4\r\nline 5\r\nold middle\r\nline 7\r\nline 8\r\nline 9\r\nline 10\r\n';
const newContent =
  'start\r\nmore\r\ncontext\r\nline 1\r\nline 2\r\nline 3\r\nline 4\r\nline 5\r\nnew middle\r\nline 7\r\nline 8\r\nline 9\r\nline 10\r\n';

/** Locates the currently mounted editable working-tree pane in DiffView. */
function getEditableDiffTextbox(): HTMLElement {
  const textbox = document.querySelector<HTMLElement>(
    '.sf-diff-surface[data-editable="true"] .cm-merge-b .cm-content[contenteditable="true"]',
  );
  if (!textbox) throw new Error('Expected editable working-tree pane');
  return textbox;
}

/** Replaces target text in the mounted editable working-tree CodeMirror editor via a real transaction. */
function replaceEditableDiffText(target: string, replacement: string) {
  const textbox = getEditableDiffTextbox();
  const view = EditorView.findFromDOM(textbox);
  if (!view) throw new Error('Expected mounted CodeMirror EditorView');
  const doc = view.state.doc.toString();
  const from = doc.indexOf(target);
  if (from < 0) throw new Error(`Expected "${target}" in diff editor document`);
  act(() => {
    view.dispatch({ changes: { from, to: from + target.length, insert: replacement } });
  });
}

/** Asserts that an Ant Design button exposes its disabled pending state and loading spinner semantically. */
function expectPendingButton(button: HTMLElement) {
  expect(button).toBeInTheDocument();
  expect(button).toBeDisabled();
  expect(within(button).getByRole('img', { name: 'loading' })).toBeInTheDocument();
}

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
  onChanges,
}: {
  combined?: boolean;
  historical?: boolean;
  layer?: 'local' | 'staged' | 'unstaged' | 'committed' | 'commit';
  editable?: boolean;
  filePath?: string;
  sections?: WebDiffSection[];
  onSave?: (body: Record<string, unknown>) => Response | Promise<Response>;
  onDiff?: (callIndex: number, defaultResponse: () => Response) => Response | Promise<Response>;
  onChanges?: (
    callIndex: number,
    defaultResponse: () => Response,
    signal?: AbortSignal | null,
  ) => Response | Promise<Response>;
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
  let changesCalls = 0;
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
      changesCalls += 1;
      const makeDefault = () =>
        Response.json({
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
        });
      if (onChanges) return onChanges(changesCalls, makeDefault, init?.signal);
      return makeDefault();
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

// Save yields its text before secondary tools move to overflow.
it.each([700, 900, 970])(
  'budgets compact Save beside pinned history at %i pixels',
  async (width) => {
    // Arrange
    stubElementWidth('sf-diff', width);
    StubEventSource.instances = [];
    vi.stubGlobal('EventSource', StubEventSource);
    daemon(repo);
    browse(route);
    await connect();
    fireEvent.click(await inspector().findByRole('button', { name: /guide\.md/ }));
    const diff = await screen.findByLabelText('Diff');
    const view = await waitFor(() => {
      const node = diff.querySelector<HTMLElement>('[contenteditable=true]');
      const editor = node && EditorView.findFromDOM(node);
      if (!editor?.state.doc.length) throw Error('Missing editor');
      return editor;
    });
    // Act
    act(() => view.dispatch({ changes: { from: 0, insert: 'draft' } }));
    // Assert
    const header = within(diff);
    expect(await header.findByRole('button', { name: 'Save' })).not.toHaveTextContent('Save');
    expect(header.getByRole('navigation', { name: 'Navigation history' })).toBeVisible();
    if (width >= 900) {
      expect(header.getByRole('button', { name: 'Word wrap' })).toBeVisible();
      expect(header.getByRole('button', { name: 'Refresh diff' })).toBeVisible();
    }
    if (width === 970) {
      expect(header.getByRole('button', { name: 'Open in Files' })).toBeVisible();
      expect(header.queryByRole('button', { name: 'More actions' })).toBeNull();
    } else {
      // Act and assert: displaced tools remain reachable next to the arrows.
      fireEvent.click(header.getByRole('button', { name: 'More actions' }));
      await waitFor(() =>
        expect(screen.getByRole('menuitem', { name: /Open in Files/ })).toBeVisible(),
      );
      if (width === 700) expect(screen.getByRole('menuitem', { name: /word wrap/i })).toBeVisible();
    }
  },
);

afterEach(() => {
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
  window.history.replaceState({}, '', '/');
});

describe('DiffView', () => {
  // Plain patches have no CodeMirror ready notification.
  it('restores a plain patch on Back', async () => {
    // Arrange
    openDiff({
      sections: [
        { section: 'unstaged', kind: 'metadata', editable: false, plain_patch: 'mode changed' },
      ],
    });
    const pane = () => document.querySelector<HTMLElement>('.sf-diff-sections');
    await screen.findByText('mode changed');
    const first = pane();
    if (!first) throw Error();
    first.scrollTop = 84;
    // Act
    fireEvent.click(screen.getByRole('button', { name: 'Next file' }));
    await screen.findByText('2/2');
    window.history.back();
    // Assert
    await screen.findByText('1/2');
    await waitFor(() => expect(pane()?.scrollTop).toBe(84));
  });
  // Collapsed staged and working sections retain independent reopened blocks.
  it.each([true, false])(
    'restores merge sections, selection and scroll with passive caret: %s',
    async (passive) => {
      // Arrange
      const text = {
        kind: 'text' as const,
        old_content: oldContent.repeat(4),
        new_content: newContent.repeat(4),
      };
      openDiff({
        combined: true,
        sections: [
          { ...text, section: 'staged', editable: false },
          { ...text, section: 'unstaged', editable: true, content_hash: 'working' },
        ],
      });
      await waitFor(() => expect(getEditableDiffTextbox()).toBeVisible());
      const folds = () => Array.from(document.querySelectorAll('.cm-merge-b .cm-collapsedLines'));
      fireEvent.click(screen.getByRole('button', { name: 'Collapse unmodified lines' }));
      await waitFor(() => expect(folds().length).toBeGreaterThan(2));
      const blocks = () =>
        Array.from(document.querySelectorAll<HTMLElement>('.cm-merge-b .cm-content'), (node) => {
          const view = EditorView.findFromDOM(node);
          if (!view) throw Error();
          return [2, 15, 28, 41].map(
            (line) => view.lineBlockAt(view.state.doc.line(line).from).type,
          );
        });
      for (const section of ['staged', 'unstaged']) {
        const fold = Array.from(
          document.querySelectorAll(`[data-section="${section}"] .cm-merge-b .cm-collapsedLines`),
        ).at(passive ? -1 : 0);
        if (!fold) throw Error();
        fireEvent.click(fold);
      }
      const remaining = blocks();

      const editor = () => EditorView.findFromDOM(getEditableDiffTextbox());
      const view = editor();
      if (!view) throw Error();
      if (!passive) act(() => view.dispatch({ selection: { anchor: 2, head: 4 } }));
      view.scrollDOM.scrollLeft = 37;
      const pane = () => document.querySelector<HTMLElement>('.sf-diff-sections');
      const first = pane();
      if (!first) throw Error();
      first.scrollTop = 152;
      // Act
      fireEvent.click(screen.getByRole('button', { name: 'Next file' }));
      await screen.findByText('2/2');
      await waitFor(() => expect(editor()).not.toBe(view));
      window.history.back();
      // Assert
      await screen.findByText('1/2');
      await waitFor(() => expect(pane()?.scrollTop).toBe(152));
      expect(editor()?.scrollDOM.scrollLeft).toBe(37);
      expect(editor()?.state.selection.main).toMatchObject(
        passive ? { anchor: 0, head: 0 } : { anchor: 2, head: 4 },
      );
      expect(blocks()).toEqual(remaining);
      expect(screen.getByRole('button', { name: 'Expand all unmodified lines' })).toBeVisible();
    },
  );
  // Expanded comparisons reveal the changed line instead of leaving the reader at the file header.
  it('centers the first change when opening and re-expanding a comparison', async () => {
    // Load the lazy editor before measuring initial navigation on a cold module cache.
    await import('../codeeditor/CodeDiffSurface');
    // Arrange a file with unchanged leading context.
    const scroll = vi.spyOn(EditorView, 'scrollIntoView');
    const firstChange = newContent.replaceAll('\r\n', '\n').indexOf('new middle');

    // Act and assert: opening the file reveals the first changed line.
    openDiff();
    await waitFor(() => expect(scroll).toHaveBeenCalledWith(firstChange, { y: 'center' }));

    // Act: collapse the context and then show the full file again.
    fireEvent.click(screen.getByRole('button', { name: 'Collapse unmodified lines' }));
    scroll.mockClear();
    fireEvent.click(screen.getByRole('button', { name: 'Expand all unmodified lines' }));

    // Assert the change stays discoverable when the leading lines return.
    await waitFor(() => expect(scroll).toHaveBeenCalledWith(firstChange, { y: 'center' }));

    // Act: return to the expanded viewport after the neighboring comparison has settled.
    const pane = document.querySelector<HTMLElement>('.sf-diff-sections');
    if (!pane) throw Error();
    pane.scrollTop = 73;
    scroll.mockClear();
    fireEvent.click(screen.getByRole('button', { name: 'Next file' }));
    await screen.findByText('2/2');
    await waitFor(() => expect(scroll).toHaveBeenCalledWith(firstChange, { y: 'center' }));
    scroll.mockClear();
    window.history.back();

    // Assert a saved visit is not a request to center the first change.
    await waitFor(() => expect(document.querySelector('.sf-diff-sections')?.scrollTop).toBe(73));
    await act(async () => new Promise<void>((resolve) => requestAnimationFrame(() => resolve())));
    expect(scroll).not.toHaveBeenCalledWith(firstChange, { y: 'center' });
  });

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

    // Arrange an active search for text that will disappear on refresh.
    fireEvent.click(screen.getByRole('button', { name: 'Find in diff' }));
    const bar = await screen.findByRole('search', { name: 'Find in diff' });
    const input = within(bar).getByRole('textbox', { name: 'Find in diff' });
    fireEvent.change(input, { target: { value: 'new middle' } });
    await waitFor(() => expect(within(bar).getByRole('status')).toHaveTextContent('1 / 1'));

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
        ([url]) => url.includes('/changes?') && url.includes('automatic=true'),
      ),
    ).toBe(true);
    expect(
      request.mock.calls.some(([url]) => url.includes('/diff?') && url.includes('automatic=true')),
    ).toBe(true);

    await waitFor(() => expect(within(bar).getByRole('status')).toHaveTextContent('0 / 0'));
    expect(input).toHaveValue('new middle');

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

    // Act: open the keyboard menu on the after side of the snapshot.
    const pane = document.querySelector<HTMLElement>('.cm-merge-b .cm-content');
    if (!pane) throw Error('Missing historical pane');
    expect(pane.tabIndex).toBe(0);
    fireEvent.keyDown(pane, { key: 'ContextMenu' });

    // Assert: historical line numbers cannot address the current file.
    await waitFor(() =>
      expect(screen.getByRole('menuitem', { name: /Copy absolute path/ })).toBeVisible(),
    );
  });

  // Header references follow the working selection until another pane becomes active.
  it('scopes line references to the active working side across diff layouts', async () => {
    // Arrange
    openDiff({ combined: true });
    await waitFor(() => expect(document.querySelectorAll('.sf-diff-surface')).toHaveLength(2));
    const working = EditorView.findFromDOM(getEditableDiffTextbox());
    if (!working) throw Error('Missing working editor');

    // Act
    act(() => {
      working.focus();
      working.dispatch({ selection: { anchor: 6, head: 12 } });
    });

    // Assert
    expect(screen.getByRole('button', { name: 'Copy line reference' })).toBeVisible();
    const staged = document.querySelector<HTMLElement>(
      '[data-section="staged"] .cm-merge-b .cm-content',
    );
    if (!staged) throw Error('Missing staged editor');
    act(() => staged.focus());
    expect(screen.getByRole('button', { name: 'Copy file path' })).toBeVisible();
    act(() => working.focus());
    fireEvent.click(screen.getByRole('radio', { name: 'Unified' }));
    expect(screen.getByRole('button', { name: 'Copy line reference' })).toBeVisible();
    const deletedText = document.querySelector(
      '[data-section="unstaged"] .cm-deletedChunk .cm-deletedLine',
    );
    if (!deletedText) throw Error('Missing deletion');
    fireEvent.pointerDown(deletedText);
    expect(screen.getByRole('button', { name: 'Copy file path' })).toBeVisible();
    fireEvent.contextMenu(deletedText);
    await waitFor(() =>
      expect(screen.getByRole('menuitem', { name: /Copy absolute path/ })).toBeVisible(),
    );
  });

  // A working editor replaced by external staging has no selection to transfer.
  it('resets header targeting when the working section disappears and returns', async () => {
    // Arrange
    const { state } = openDiff({ combined: true });
    const combined = state.sections;
    const file = state.files[0];
    if (!file) throw Error('Missing changed file');
    await waitFor(() => expect(document.querySelectorAll('.sf-diff-surface')).toHaveLength(2));
    const working = EditorView.findFromDOM(getEditableDiffTextbox());
    if (!working) throw Error('Missing working editor');
    act(() => {
      working.focus();
      working.dispatch({ selection: { anchor: 6, head: 12 } });
    });
    expect(screen.getByRole('button', { name: 'Copy line reference' })).toBeVisible();

    // Act: stage all changes, then modify the same file again.
    file.worktree.status = '';
    state.sections = combined.filter((section) => section.section === 'staged');
    fireEvent.click(screen.getByRole('button', { name: 'Refresh diff' }));
    await waitFor(() => expect(document.querySelectorAll('.sf-diff-surface')).toHaveLength(1));
    file.worktree.status = 'M';
    state.sections = combined;
    fireEvent.click(screen.getByRole('button', { name: 'Refresh diff' }));

    // Assert
    await waitFor(() => expect(document.querySelectorAll('.sf-diff-surface')).toHaveLength(2));
    expect(screen.getByRole('button', { name: 'Copy file path' })).toBeVisible();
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
    expect(document.querySelector('.cm-collapsedLines')).toBeNull();
    fireEvent.click(screen.getByRole('button', { name: 'Collapse unmodified lines' }));
    expect(document.querySelector('.cm-collapsedLines')).not.toBeNull();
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
    await waitFor(() => expect(diffCalls).toBe(2));

    // Assert only one GET was issued, Reload diff locked with a loading indicator, and draft remained intact.
    await waitFor(() => expectPendingButton(reloadDiffButton));
    expect(diffCalls).toBe(2);
    expect(getEditableDiffTextbox().textContent).toContain('pending reload draft');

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
    await waitFor(() =>
      expect(getEditableDiffTextbox().textContent).toContain('authoritative disk line'),
    );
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

  // Edits typed while a Reload diff GET is in flight are preserved as dirty instead of being replaced or discarded.
  it('preserves edits typed while Reload diff is pending when disk content updates or section vanishes', async () => {
    // Arrange a diff whose Save hits 409 conflict and whose subsequent Reload diff GETs stay pending until released.
    let resolveReload!: (response: Response) => void;
    let diffCalls = 0;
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
            resolveReload = resolve;
          });
        }
        return makeDefault();
      },
    });
    await waitFor(() =>
      expect(document.querySelector('.sf-diff-surface[data-editable="true"]')).not.toBeNull(),
    );
    replaceEditableDiffText('new middle', 'initial conflicted draft');
    fireEvent.click(await screen.findByRole('button', { name: 'Save' }));
    const reloadButton = await screen.findByRole('button', { name: 'Reload diff' });

    // Act: click Reload diff, type newer text while pending, then resolve with different disk content.
    fireEvent.click(reloadButton);
    await waitFor(() => expect(diffCalls).toBe(2));
    await waitFor(() => expectPendingButton(reloadButton));
    replaceEditableDiffText('initial conflicted draft', 'typed during reload diff');
    expect(getEditableDiffTextbox().textContent).toContain('typed during reload diff');

    await act(async () => {
      resolveReload(
        Response.json({
          file: state.files[0],
          sections: state.sections.map((section) =>
            section.section === 'unstaged'
              ? {
                  ...section,
                  new_content: newContent.replace('new middle', 'disk replacement'),
                  content_hash: 'disk-h3',
                }
              : section,
          ),
        }),
      );
    });
    await waitFor(() => expect(reloadButton).not.toBeDisabled());

    // Assert newer user text stayed intact and dirty in the mounted editor rather than being overwritten.
    expect(getEditableDiffTextbox().textContent).toContain('typed during reload diff');
    expect(screen.getByRole('button', { name: 'Save' })).toBeVisible();

    // Act: click Reload diff again, type again while pending, and resolve with a vanished editable section.
    fireEvent.click(reloadButton);
    await waitFor(() => expect(diffCalls).toBe(3));
    await waitFor(() => expectPendingButton(reloadButton));
    replaceEditableDiffText('typed during reload diff', 'typed before section vanished');
    expect(getEditableDiffTextbox().textContent).toContain('typed before section vanished');

    await act(async () => {
      resolveReload(
        Response.json({
          file: state.files[0],
          sections: [
            {
              section: 'staged',
              kind: 'text',
              editable: false,
              old_name: 'a.ts',
              new_name: 'a.ts',
              old_content: oldContent,
              new_content: newContent,
            },
          ],
        }),
      );
    });
    await waitFor(() => expect(reloadButton).not.toBeDisabled());

    // Assert newer user text was not discarded when the editable section vanished during reload.
    expect(getEditableDiffTextbox().textContent).toContain('typed before section vanished');
    expect(screen.getByRole('button', { name: 'Save' })).toBeVisible();
  });

  // Retry save, Overwrite with my changes, and Diff reload-error retry stay mounted, disabled, and spinning while pending.
  it('keeps Retry save, Overwrite with my changes, and reload-error Reload diff mounted and spinning while pending', async () => {
    // Arrange a diff with deferred PUTs and a failing then pending Reload diff GET.
    let putCount = 0;
    let resolveRetrySave!: (response: Response) => void;
    let resolveOverwrite!: (response: Response) => void;
    let resolveReloadRetry!: (response: Response) => void;
    let reloadMode: 'initial' | 'fail' | 'pending' = 'initial';
    let pendingReloadFetches = 0;
    openDiff({
      onSave: () => {
        putCount += 1;
        if (putCount === 1) {
          return Response.json(
            { code: 'permission_denied', error: 'file is read-only' },
            { status: 403 },
          );
        }
        if (putCount === 2) {
          return new Promise<Response>((resolve) => {
            resolveRetrySave = resolve;
          });
        }
        return new Promise<Response>((resolve) => {
          resolveOverwrite = resolve;
        });
      },
      onDiff: (_callIndex, makeDefault) => {
        if (reloadMode === 'fail') {
          return Response.json({ error: 'temporary diff failure' }, { status: 500 });
        }
        if (reloadMode === 'pending') {
          pendingReloadFetches += 1;
          return new Promise<Response>((resolve) => {
            resolveReloadRetry = resolve;
          });
        }
        return makeDefault();
      },
    });
    await waitFor(() =>
      expect(document.querySelector('.sf-diff-surface[data-editable="true"]')).not.toBeNull(),
    );
    replaceEditableDiffText('new middle', 'retry spinner draft');

    // Act: trigger initial 403 save failure, then click Retry save while pending.
    fireEvent.click(await screen.findByRole('button', { name: 'Save' }));
    const retrySaveButton = await screen.findByRole('button', { name: 'Retry save' });
    fireEvent.click(retrySaveButton);

    // Assert Retry save stays mounted, disabled, and spinning while pending.
    await waitFor(() => expectPendingButton(retrySaveButton));

    // Act: resolve Retry save with 409 conflict, fail Reload diff once, then retry Reload diff from error banner.
    await act(async () => {
      resolveRetrySave(
        Response.json(
          { code: 'conflict', error: 'file changed on disk', current_hash: 'disk-h2' },
          { status: 409 },
        ),
      );
    });
    reloadMode = 'fail';
    fireEvent.click(await screen.findByRole('button', { name: 'Reload diff' }));
    const errorMessage = await screen.findByText('temporary diff failure');
    const errorBanner = errorMessage.closest<HTMLElement>('[role="alert"]');
    if (!errorBanner) throw new Error('Expected reload error alert');
    const errorReloadButton = within(errorBanner).getByRole('button', { name: 'Reload diff' });
    await waitFor(() => expect(errorReloadButton).not.toBeDisabled());
    reloadMode = 'pending';
    fireEvent.click(errorReloadButton);
    fireEvent.click(errorReloadButton);

    // Assert the reload error alert and its Reload diff button stay mounted, disabled, and spinning while pending.
    await waitFor(() => expectPendingButton(errorReloadButton));
    expect(within(errorBanner).getByText('temporary diff failure')).toBeInTheDocument();
    expect(pendingReloadFetches).toBe(1);

    // Act: settle the reload retry with another error, then click Overwrite with my changes while pending.
    await act(async () => {
      resolveReloadRetry(Response.json({ error: 'second reload error' }, { status: 500 }));
    });
    expect(await screen.findByText('second reload error')).toBeVisible();

    const overwriteButton = screen.getByRole('button', { name: 'Overwrite with my changes' });
    fireEvent.click(overwriteButton);

    // Assert Overwrite stays mounted, disabled, and spinning while the overwrite PUT is pending.
    await waitFor(() => expectPendingButton(overwriteButton));

    // Act: resolve overwrite cleanly.
    await act(async () => {
      resolveOverwrite(Response.json({ content_hash: 'hash-overwritten', size: 120 }));
    });
    await waitFor(() =>
      expect(screen.queryByRole('button', { name: 'Overwrite with my changes' })).toBeNull(),
    );
    expect(screen.queryByRole('button', { name: 'Save' })).toBeNull();
    expect(getEditableDiffTextbox().textContent).toContain('retry spinner draft');
  });

  // Manual Refresh diff errors while dirty surface an inline alert alongside the mounted draft editor.
  it('surfaces an inline alert without hiding the draft when manual Refresh diff fails while dirty', async () => {
    // Arrange a dirty working-tree diff whose subsequent /changes refresh fails with HTTP 500, then recovers.
    let failRefresh = false;
    openDiff({
      onChanges: (_callIndex, makeDefault) => {
        if (failRefresh) {
          return Response.json({ error: 'git status failed on disk' }, { status: 500 });
        }
        return makeDefault();
      },
    });
    await waitFor(() =>
      expect(document.querySelector('.sf-diff-surface[data-editable="true"]')).not.toBeNull(),
    );
    replaceEditableDiffText('new middle', 'dirty draft during refresh failure');
    expect(await screen.findByRole('button', { name: 'Save' })).toBeVisible();

    // Act: trigger manual Refresh diff while the backend returns HTTP 500.
    failRefresh = true;
    fireEvent.click(screen.getByRole('button', { name: 'Refresh diff' }));

    // Assert both the draft editor and an inline alert with the failure diagnostic are visible.
    const alert = await screen.findByRole('alert');
    expect(within(alert).getByText('git status failed on disk')).toBeVisible();
    expect(getEditableDiffTextbox().textContent).toContain('dirty draft during refresh failure');
    expect(screen.getByRole('button', { name: 'Save' })).toBeVisible();

    // Act: recover on a subsequent manual Refresh diff.
    failRefresh = false;
    fireEvent.click(screen.getByRole('button', { name: 'Refresh diff' }));

    // Assert the error alert clears while the user's unsaved draft stays intact.
    await waitFor(() => expect(screen.queryByText('git status failed on disk')).toBeNull());
    expect(getEditableDiffTextbox().textContent).toContain('dirty draft during refresh failure');
  });

  // Repeated clicks on CoverageNotice Retry during a pending checkout read do not cancel and restart the fetch.
  it('joins an in-flight checkout read instead of canceling it on repeated CoverageNotice Retry clicks', async () => {
    // Arrange a loaded diff with partial monitor coverage and a deferred second /changes fetch.
    StubEventSource.instances = [];
    vi.stubGlobal('EventSource', StubEventSource);
    let resolvePendingChanges!: (response: Response) => void;
    let secondFetchAborted = false;
    let changesFetchCount = 0;
    const { state } = openDiff({
      onChanges: (callIndex, makeDefault, signal) => {
        changesFetchCount = callIndex;
        if (callIndex === 2) {
          signal?.addEventListener('abort', () => {
            secondFetchAborted = true;
          });
          return new Promise<Response>((resolve) => {
            resolvePendingChanges = resolve;
          });
        }
        return makeDefault();
      },
    });
    await waitFor(() =>
      expect(document.querySelector('.sf-diff-surface[data-editable="true"]')).not.toBeNull(),
    );
    const stream = StubEventSource.instances.at(-1);
    if (!stream) throw new Error('Expected live monitor stream');
    act(() => stream.emitEvent('monitor_ready', { connection_id: 'conn-1' }));
    await waitFor(() =>
      expect(state.demand?.interests.some((item) => item.kind === 'git')).toBe(true),
    );
    const gitInterest = state.demand?.interests.find((item) => item.kind === 'git');
    if (!gitInterest || !state.demand) throw new Error('Expected git monitor interest');
    act(() =>
      stream.emitEvent('monitor_update', {
        revision: state.demand?.revision,
        items: [{ key: gitInterest.key, state: 'partial', message: 'watcher limit reached' }],
      }),
    );
    const coverageRetry = await screen.findByRole('button', { name: 'Retry' });

    // Act: click CoverageNotice Retry twice while the /changes refetch stays pending, then settle it.
    fireEvent.click(coverageRetry);
    await waitFor(() => expect(changesFetchCount).toBe(2));
    fireEvent.click(coverageRetry);
    expect(secondFetchAborted).toBe(false);
    expect(changesFetchCount).toBe(2);

    await act(async () => {
      resolvePendingChanges(
        Response.json({
          root: '/repo',
          branch: 'main',
          files: state.files,
        }),
      );
    });

    // Assert the single refetch completed without aborting or issuing a third request.
    expect(secondFetchAborted).toBe(false);
    expect(changesFetchCount).toBe(2);
  });

  // Steps across stacked Staged and Unstaged sections with wrap-around via buttons, Alt+F5 inside CM6, and live edits.
  it('navigates changes across sections with wrap-around via header buttons, Alt+F5, and edits above active chunk', async () => {
    // Arrange a combined diff with 1 Staged hunk and 2 Unstaged hunks.
    const stagedOld = 'marker 1\nstaged old\nmarker 3\n';
    const stagedNew = 'marker 1\nstaged new\nmarker 3\n';
    const unstagedOld = 'u1\nu2\nu3\nu4\nu5\nu6\nu7\nu8\n';
    const unstagedNew = 'u1\nu2 changed\nu3\nu4\nu5\nu6\nu7 changed\nu8\n';

    openDiff({
      sections: [
        {
          section: 'staged',
          kind: 'text',
          editable: false,
          old_name: 'a.ts',
          new_name: 'a.ts',
          old_content: stagedOld,
          new_content: stagedNew,
        },
        {
          section: 'unstaged',
          kind: 'text',
          editable: true,
          old_name: 'a.ts',
          new_name: 'a.ts',
          old_content: unstagedOld,
          new_content: unstagedNew,
          content_hash: 'h-multi',
        },
      ],
    });

    const nextBtn = await screen.findByRole('button', { name: 'Next change' });
    const prevBtn = screen.getByRole('button', { name: 'Previous change' });
    await waitFor(() => expect(nextBtn).toBeEnabled());
    expect(prevBtn).toBeEnabled();

    // Give the diff scrollport a realistic visible height so stepping exercises real visible wrap-around.
    const scroller = document.querySelector<HTMLElement>('.sf-diff-sections');
    if (!scroller) throw new Error('Expected diff scrollport');
    Object.defineProperty(scroller, 'clientHeight', { value: 400, configurable: true });
    Object.defineProperty(scroller, 'scrollHeight', { value: 400, configurable: true });

    const highlightedTexts = () =>
      Array.from(document.querySelectorAll('.sf-diff-jump-line'), (el) => el.textContent);

    // Act: search the staged section before navigating into the working tree.
    fireEvent.click(screen.getByRole('button', { name: 'Find in diff' }));
    const bar = await screen.findByRole('search', { name: 'Find in diff' });
    const input = within(bar).getByRole('textbox', { name: 'Find in diff' });
    fireEvent.change(input, { target: { value: 'marker' } });
    await waitFor(() => expect(within(bar).getByRole('status')).toHaveTextContent('1 / 2'));
    fireEvent.click(within(bar).getByRole('button', { name: 'Next match' }));
    await waitFor(() => expect(within(bar).getByRole('status')).toHaveTextContent('2 / 2'));

    // Act: click Next change to step from initial Staged hunk into Unstaged hunk 0, then edit u1 above it.
    fireEvent.click(nextBtn);
    // Assert: change navigation does not advance or dismiss the active search.
    expect(highlightedTexts()).toContain('u2 changed');
    expect(input).toHaveValue('marker');
    expect(within(bar).getByRole('status')).toHaveTextContent('2 / 2');

    // Insert a new change on line u1 above the currently active u2 changed hunk, then press Next.
    replaceEditableDiffText('u1', 'u1 new');
    fireEvent.click(nextBtn);
    // Assert stepping continues forward to u7 changed without repeating u2 changed.
    expect(highlightedTexts()).toContain('u7 changed');

    // Act: click Next change once more -> wraps around to Staged hunk and clears Unstaged highlight.
    fireEvent.click(nextBtn);
    expect(highlightedTexts()).toContain('staged new');
    expect(highlightedTexts()).not.toContain('u7 changed');

    // Act: press Alt+Shift+F5 while focus is inside the editable CM6 textbox -> wraps backward to u7 changed.
    const textbox = getEditableDiffTextbox();
    textbox.focus();
    fireEvent.keyDown(textbox, { key: 'F5', altKey: true, shiftKey: true });
    expect(highlightedTexts()).toContain('u7 changed');
    expect(highlightedTexts()).not.toContain('staged new');

    // Act: press Alt+F5 from inside CM6 -> wraps forward back to Staged hunk.
    fireEvent.keyDown(textbox, { key: 'F5', altKey: true });
    expect(highlightedTexts()).toContain('staged new');
    expect(highlightedTexts()).not.toContain('u7 changed');
  });

  // Disables change steppers when a text diff has zero hunks and enables them live once an edit creates a diff.
  it('disables change buttons on identical text diffs and enables them after a live edit', async () => {
    // Arrange an identical editable text diff with zero initial changes.
    const sameText = 'alpha\nbeta\n';
    openDiff({
      sections: [
        {
          section: 'unstaged',
          kind: 'text',
          editable: true,
          old_name: 'a.ts',
          new_name: 'a.ts',
          old_content: sameText,
          new_content: sameText,
          content_hash: 'h-same',
        },
      ],
    });

    const nextBtn = await screen.findByRole('button', { name: 'Next change' });
    const prevBtn = screen.getByRole('button', { name: 'Previous change' });
    await waitFor(() => expect(getEditableDiffTextbox()).toBeVisible());
    expect(nextBtn).toBeDisabled();
    expect(prevBtn).toBeDisabled();
    // Assert disabled buttons expose the explanatory tooltip via their wrapper rather than native button title.
    expect(nextBtn).not.toHaveAttribute('title');
    const slot = nextBtn.parentElement;
    if (!slot) throw new Error('Expected tooltip wrapper around Next change button');
    fireEvent.mouseOver(slot);
    expect(await screen.findByRole('tooltip')).toHaveTextContent('No changes');

    // Act: edit the working-tree side so a change appears.
    replaceEditableDiffText('beta', 'beta edited');

    // Assert buttons enable dynamically once a diff hunk exists.
    await waitFor(() => expect(nextBtn).toBeEnabled());
    expect(prevBtn).toBeEnabled();
  });

  // Omits in-file change steppers when a diff contains no text sections.
  it('omits change navigation buttons for non-text diffs', async () => {
    // Arrange a metadata-only diff with no text sections.
    openDiff({
      sections: [
        { section: 'unstaged', kind: 'metadata', editable: false, plain_patch: 'mode 100755' },
      ],
    });

    // Act & Assert
    await screen.findByText('mode 100755');
    expect(screen.queryByRole('button', { name: 'Next change' })).toBeNull();
    expect(screen.queryByRole('button', { name: 'Previous change' })).toBeNull();
  });

  // DiffView searches across combined Staged + Unstaged sections, auto-uncollapses context, syncs live edits, preserves wrap, and resets on file step.
  it('searches across combined Split and Unified sections, updates live on working-tree edits, preserves Word wrap, and resets on next file', async () => {
    // Arrange a combined Staged + Unstaged diff where "shared" appears in both sections and inside unchanged context.
    openDiff({
      combined: true,
      sections: [
        {
          section: 'staged',
          kind: 'text',
          editable: false,
          old_name: 'a.ts',
          new_name: 'a.ts',
          old_content: 'shared staged old\ncontext shared\n',
          new_content: 'shared staged new\ncontext shared\n',
        },
        {
          section: 'unstaged',
          kind: 'text',
          editable: true,
          content_hash: 'h1',
          old_name: 'a.ts',
          new_name: 'a.ts',
          old_content:
            'line 1\nline 2\nline 3\nline 4\nline 5\nline 6\nline 7\nline 8\nline 9\nold work shared\n',
          new_content:
            'line 1\nline 2\nline 3\nline 4\nline 5\nline 6\nline 7\nline 8\nline 9\nnew work shared\n',
        },
      ],
    });
    await waitFor(() =>
      expect(document.querySelector('.sf-diff-surface[data-editable="true"]')).not.toBeNull(),
    );

    // Act: open Find via Ctrl+F and search "shared" across Split (staged: old+new+unchanged=3, unstaged: old+new=2 -> total 5, unchanged counted once).
    const shortcut = new KeyboardEvent('keydown', {
      key: 'f',
      ctrlKey: true,
      bubbles: true,
      cancelable: true,
    });
    fireEvent(window, shortcut);
    expect(shortcut.defaultPrevented).toBe(true);
    const bar = await screen.findByRole('search', { name: 'Find in diff' });
    const input = within(bar).getByRole('textbox', { name: 'Find in diff' });
    fireEvent.change(input, { target: { value: 'shared' } });

    await waitFor(() => expect(within(bar).getByRole('status')).toHaveTextContent('1 / 5'));

    // Act: step to match 3 / 5, toggle Word wrap, and confirm index and query stay intact.
    fireEvent.keyDown(input, { key: 'Enter' });
    fireEvent.keyDown(input, { key: 'Enter' });
    expect(within(bar).getByRole('status')).toHaveTextContent('3 / 5');
    fireEvent.click(screen.getByRole('button', { name: 'Word wrap' }));
    expect(within(bar).getByRole('status')).toHaveTextContent('3 / 5');

    // Act: edit the working-tree side to add another occurrence of "shared" and verify live count updates to 6.
    replaceEditableDiffText('line 1', 'line 1 shared');
    await waitFor(() => expect(within(bar).getByRole('status')).toHaveTextContent('3 / 6'));

    // Act: switch Split -> Unified and verify query and combined count survive cleanly.
    fireEvent.click(screen.getByText('Unified'));
    await waitFor(() => expect(within(bar).getByRole('status')).toHaveTextContent('/ 6'));

    // Act: step to the next file (confirming dirty discard) and verify find resets cleanly.
    fireEvent.click(screen.getByRole('button', { name: 'Next file' }));
    const discardBtn = await screen.findByRole('button', { name: 'Discard' });
    fireEvent.click(discardBtn);
    await waitFor(() => expect(screen.queryByRole('search', { name: 'Find in diff' })).toBeNull());
  });

  // Initial query immediately reveals match 1 (including recovering from 0 / 0) without waiting for Enter.
  it('auto-reveals the first diff match on initial query entry and after recovering from zero matches', async () => {
    // Arrange a textual diff whose match is deep inside a collapsed unchanged region.
    const scrollSpy = vi.spyOn(EditorView, 'scrollIntoView');
    const lines = Array.from({ length: 24 }, (_, i) =>
      i === 14 ? 'line 15 deepNeedle' : `line ${i + 1} common`,
    );
    const updated = [...lines];
    updated[0] = 'line 1 changed';
    openDiff({
      sections: [
        {
          section: 'unstaged',
          kind: 'text',
          editable: false,
          old_name: 'a.ts',
          new_name: 'a.ts',
          old_content: `${lines.join('\n')}\n`,
          new_content: `${updated.join('\n')}\n`,
        },
      ],
    });
    const trigger = await screen.findByRole('button', { name: 'Find in diff' });
    fireEvent.click(screen.getByRole('button', { name: 'Collapse unmodified lines' }));
    await waitFor(() => expect(document.querySelector('.cm-collapsedLines')).not.toBeNull());
    fireEvent.click(trigger);
    const bar = await screen.findByRole('search', { name: 'Find in diff' });
    const input = within(bar).getByRole('textbox', { name: 'Find in diff' });
    scrollSpy.mockClear();

    try {
      // Act 1: enter a query that initially misses (0 / 0), then replace it with the folded match.
      fireEvent.change(input, { target: { value: 'does-not-exist' } });
      await waitFor(() => expect(within(bar).getByRole('status')).toHaveTextContent('0 / 0'));

      fireEvent.change(input, { target: { value: 'deepNeedle' } });

      // Assert match 1 / 1 automatically uncollapsed and revealed without pressing Enter.
      await waitFor(() => expect(within(bar).getByRole('status')).toHaveTextContent('1 / 1'));
      await waitFor(() => expect(document.querySelector('.cm-collapsedLines')).toBeNull());
      expect(scrollSpy).toHaveBeenCalled();
    } finally {
      scrollSpy.mockRestore();
    }
  });

  // Plain-text metadata patches are searchable via Find in diff.
  it('searches plain metadata patches via Find in diff', async () => {
    // Arrange a historical diff containing a plain metadata patch section.
    openDiff({
      historical: true,
      sections: [
        {
          section: 'commit',
          kind: 'metadata',
          editable: false,
          plain_patch: 'old mode 100644\nnew mode 100755\n',
        },
      ],
    });
    const trigger = await screen.findByRole('button', { name: 'Find in diff' });
    fireEvent.click(trigger);
    const bar = await screen.findByRole('search', { name: 'Find in diff' });
    const port = document.querySelector<HTMLElement>('.sf-diff-sections');
    if (!port) throw Error('Missing diff scrollport');
    Object.defineProperties(port, { clientHeight: { value: 300 }, scrollHeight: { value: 1200 } });
    const bounds = vi
      .spyOn(Range.prototype, 'getBoundingClientRect')
      .mockReturnValue(new DOMRect(0, 700, 40, 20));
    try {
      // Act
      fireEvent.change(within(bar).getByRole('textbox', { name: 'Find in diff' }), {
        target: { value: 'mode' },
      });
      // Assert the selected match is revealed in the patch scrollport.
      expect(within(bar).getByRole('status')).toHaveTextContent('1 / 2');
      await waitFor(() => expect(port.scrollTop).toBeGreaterThan(400));
    } finally {
      bounds.mockRestore();
    }
  });

  // Unavailable binary diffs omit the Find trigger entirely.
  it('omits Find in diff on unavailable binary diffs', async () => {
    // Arrange an unavailable binary diff response.
    openDiff({
      filePath: 'logo.png',
      onDiff: () =>
        Response.json({
          file: {
            path: 'logo.png',
            index: { status: '' },
            worktree: { status: 'M' },
            preview: 'binary',
          },
          sections: [{ section: 'unstaged', kind: 'unavailable', editable: false }],
        }),
    });

    // Assert unavailable preview renders without any Find trigger.
    expect(await screen.findByText('Preview unavailable: binary')).toBeVisible();
    expect(screen.queryByRole('button', { name: 'Find in diff' })).toBeNull();
  });
});
