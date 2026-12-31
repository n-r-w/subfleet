import { history, undo } from '@codemirror/commands';
import { EditorState } from '@codemirror/state';
import { EditorView } from '@codemirror/view';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { App } from 'antd';
import { afterEach, expect, it, vi } from 'vitest';
import * as actionRow from '../ui/ActionRow';
import { useEditorContextMenu } from './EditorContextMenu';

const writeText = vi.fn();
function Harness({ view, baseline }: { view: EditorView; baseline: boolean }) {
  const { menu, openMenu } = useEditorContextMenu({
    absPath: '/repo/a',
    baseDir: '/repo',
  });
  return (
    <>
      {menu}
      <button
        type="button"
        onContextMenu={(e) => openMenu(e.nativeEvent, view, baseline)}
        onKeyDown={(e) => openMenu(e.nativeEvent, view, baseline)}
      >
        editor
      </button>
    </>
  );
}
function setup({
  readOnly = false,
  baseline = false,
  readText,
}: {
  readOnly?: boolean;
  baseline?: boolean;
  readText?: () => Promise<string>;
} = {}) {
  vi.stubGlobal(
    'navigator',
    Object.create(navigator, { clipboard: { value: { writeText, readText } } }),
  );
  const view = new EditorView({
    parent: document.body,
    doc: 'abc\ndef',
    selection: { anchor: 1, head: 5 },
    extensions: [history(), EditorState.readOnly.of(readOnly)],
  });
  const pos = vi.spyOn(view, 'posAndSideAtCoords').mockReturnValue({ pos: 2, assoc: 1 });
  vi.spyOn(view, 'coordsAtPos').mockReturnValue({ left: 11, right: 11, top: 15, bottom: 29 });
  const surface = () => (
    <App>
      <Harness view={view} baseline={baseline} />
    </App>
  );
  const { rerender } = render(surface());
  const target = screen.getByRole('button');
  return { view, pos, target, refresh: () => rerender(surface()) };
}

afterEach(() => {
  for (const dom of document.querySelectorAll<HTMLElement>('.cm-editor')) {
    EditorView.findFromDOM(dom)?.destroy();
  }
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
  writeText.mockReset();
});

// A right click inside the range keeps the exact text and makes the deletion undoable.
it('cuts the selected text through history', async () => {
  // Arrange
  const { view, target } = setup();
  // Act
  fireEvent.contextMenu(target);
  fireEvent.click(await screen.findByText('Cut'));
  // Assert
  await waitFor(() => expect(view.state.doc.toString()).toBe('aef'));
  expect(writeText).toHaveBeenCalledWith('bc\nd');
  undo(view);
  expect(view.state.doc.toString()).toBe('abc\ndef');
});

// Both halves of a selected glyph count, but its neighbor shares the same insertion offset.
it.each([
  { offset: 1, assoc: 1, x: 11, selected: true },
  { offset: 2, assoc: -1, x: 19, selected: true },
  { offset: 1, assoc: -1, x: 9, selected: false },
  { offset: 2, assoc: -1, x: 80, selected: false },
] as const)('targets the glyph under x=$x', ({ offset, assoc, x, selected }) => {
  // Arrange
  const { view, pos, target } = setup();
  view.dispatch({ changes: { from: 2, to: 3 }, selection: { anchor: 1, head: 2 } });
  pos.mockReturnValue({ pos: offset, assoc });
  vi.spyOn(view, 'coordsForChar').mockReturnValue(new DOMRect(10, 0, 10, 20));
  // Act
  fireEvent.contextMenu(target, { clientX: x, clientY: 10 });
  // Assert
  expect(view.state.selection.main.empty).toBe(!selected);
});

// A live replacement can preserve offsets but invalidate the text shown by Cut.
it('dismisses the menu when the selected document changes', async () => {
  // Arrange
  const { view, target, refresh } = setup();
  fireEvent.contextMenu(target);
  await screen.findByText('Cut');
  // Act
  view.dispatch({ changes: { from: 1, to: 5, insert: 'xxxx' }, selection: view.state.selection });
  refresh();
  // Assert
  expect(screen.queryByText('Cut')).toBeNull();
});

// Outside the selection the menu targets a caret, including on LAN HTTP.
it('uses the clicked line and explains restricted paste', async () => {
  // Arrange
  const { pos, target, view } = setup();
  // The next line's first character is outside a selection ending at column zero.
  view.dispatch({ selection: { anchor: 0, head: 4 } });
  pos.mockReturnValue({ pos: 4, assoc: 1 });
  // Act
  fireEvent.contextMenu(target);
  // Assert
  expect(
    (await screen.findByText('Cut')).closest('[role=menuitem]')?.getAttribute('aria-disabled'),
  ).toBe('true');
  expect(
    screen
      .getByText(/restricted/)
      .closest('[role=menuitem]')
      ?.getAttribute('aria-disabled'),
  ).toBe('true');
  expect(screen.getByText(/Use Ctrl\+V/)).toBeTruthy();
  expect(screen.getAllByText('#L2')).toHaveLength(2);
  fireEvent.click(screen.getByText('Copy relative line reference'));
  expect(writeText).toHaveBeenCalledWith('"a#L2"');
});

// Keyboard invocation uses the active end without disturbing the range.
it('pastes at the keyboard selection', async () => {
  // Arrange
  const { view, target } = setup({ readText: async () => 'xyz' });
  const dropdown = vi.spyOn(actionRow, 'PointDropdown');
  view.dispatch({ selection: { anchor: 5, head: 1 } });
  vi.mocked(view.coordsAtPos).mockImplementation((pos) =>
    pos === 1 ? { left: 18, right: 18, top: 20, bottom: 34 } : null,
  );
  // Act
  fireEvent.keyDown(target, { key: 'F10', shiftKey: true });
  fireEvent.click(await screen.findByText('Paste'));
  // Assert
  expect(dropdown.mock.calls[0]?.[0].anchor).toMatchObject({ left: 18, top: 34 });
  await waitFor(() => expect(view.state.doc.toString()).toBe('axyzef'));
});

// An unrendered caret falls back to the visible pane rather than the end of the document.
it('opens keyboard commands within the scroller when the caret is offscreen', () => {
  // Arrange
  const { view, target } = setup();
  const dropdown = vi.spyOn(actionRow, 'PointDropdown');
  vi.mocked(view.coordsAtPos).mockReturnValue(null);
  vi.spyOn(view.scrollDOM, 'getBoundingClientRect').mockReturnValue(new DOMRect(80, 90, 300, 200));
  vi.spyOn(view.contentDOM, 'getBoundingClientRect').mockReturnValue(
    new DOMRect(80, -400, 300, 2000),
  );
  // Act
  fireEvent.keyDown(target, { key: 'ContextMenu' });
  // Assert
  expect(dropdown.mock.calls[0]?.[0].anchor).toMatchObject({ left: 80, top: 90 });
});

// Permission denial must not remove selected text.
it('suggests the native shortcut when clipboard access fails', async () => {
  // Arrange
  const { target, view } = setup({
    readText: async () => {
      throw Error();
    },
  });
  // Act
  fireEvent.keyDown(target, { key: 'ContextMenu' });
  fireEvent.click(await screen.findByText('Paste'));
  // Assert
  expect(await screen.findByText(/Ctrl\+V/)).toBeTruthy();
  expect(document.activeElement).toBe(view.contentDOM);
  expect(view.state.doc.toString()).toBe('abc\ndef');
});

// A stale file still identifies source lines but cannot accept edits.
it('keeps current line references in a read-only viewer', async () => {
  // Arrange
  const { target } = setup({ readOnly: true });
  // Act
  fireEvent.contextMenu(target);
  // Assert
  expect(await screen.findAllByText('#L1-L2')).toHaveLength(2);
  expect(screen.queryByText(/Cut|Paste/)).toBeNull();
  fireEvent.click(screen.getByText('Copy'));
  await screen.findByText('Copied');
  expect(writeText).toHaveBeenCalledWith('bc\nd');
});

// A non-working revision allows pane selection but not mutation or line references.
it('selects all in a historical pane', async () => {
  // Arrange
  const { view, target } = setup({ readOnly: true, baseline: true });
  // Act
  fireEvent.contextMenu(target);
  // Assert
  expect(await screen.findByText('Copy absolute path')).toBeTruthy();
  expect(screen.queryByText(/Cut|Paste/)).toBeNull();
  fireEvent.click(screen.getByText('Select all'));
  expect(view.state.selection.main.toJSON()).toEqual({ anchor: 0, head: 7 });
});

function selectedWidget() {
  const { target } = setup({ baseline: true });
  target.className = 'cm-deletedChunk';
  const selection = window.getSelection();
  if (!selection) throw Error('DOM selection unavailable');
  selection.selectAllChildren(target);
  Object.assign(selection.getRangeAt(0), { getClientRects: () => [new DOMRect(10, 0, 20, 20)] });
  return target;
}

// A deletion widget belongs to the baseline even in an editable view.
it('copies DOM text instead of the current selection on deleted chunks', async () => {
  // Arrange
  const target = selectedWidget();
  // Act
  fireEvent.contextMenu(target, { clientX: 15, clientY: 10 });
  // Assert
  expect(await screen.findByText('Copy relative path')).toBeTruthy();
  expect(screen.queryByText(/Cut|Paste/)).toBeNull();
  fireEvent.click(screen.getByText('Copy'));
  expect(writeText).toHaveBeenCalledWith('editor');
});

// Only the selected part of a deleted widget is a Copy target.
it('disables copy outside the DOM range in the same widget', async () => {
  // Arrange
  const target = selectedWidget();
  // Act
  fireEvent.contextMenu(target, { clientX: 40, clientY: 10 });
  // Assert
  const item = (await screen.findByText('Copy')).closest('[role=menuitem]');
  expect(item?.getAttribute('aria-disabled')).toBe('true');
});

// Native affordances must remain available without moving the editor selection.
it('leaves shift-click, touch, links and normal typing alone', () => {
  // Arrange
  const { target, pos } = setup();
  const link = target.appendChild(document.createElement('a'));
  link.href = '/';
  // Act and assert
  expect(fireEvent.contextMenu(target, { shiftKey: true })).toBe(true);
  expect(fireEvent.contextMenu(link)).toBe(true);
  expect(fireEvent.keyDown(target, { key: 'x' })).toBe(true);
  const touch = new MouseEvent('contextmenu', { bubbles: true, cancelable: true });
  Object.defineProperty(touch, 'pointerType', { value: 'touch' });
  expect(fireEvent(target, touch)).toBe(true);
  expect(pos).not.toHaveBeenCalled();
  expect(fireEvent.contextMenu(target)).toBe(false);
});
