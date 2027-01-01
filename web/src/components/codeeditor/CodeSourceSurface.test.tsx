import { Text } from '@codemirror/state';
import { EditorView } from '@codemirror/view';
import { act, fireEvent, render, screen } from '@testing-library/react';
import { App as AntApp, ConfigProvider } from 'antd';
import { createRef, type RefObject } from 'react';
import { describe, expect, it, vi } from 'vitest';
import { type CodeSourceHandle, CodeSourceSurface } from './CodeSourceSurface';

/** Controlled test harness for CodeSourceSurface. */
function SourceHarness({
  doc,
  editable,
  onDocChange,
  onSave,
  handleRef,
}: {
  doc: Text;
  editable: boolean;
  onDocChange: (doc: Text) => void;
  onSave: () => void;
  handleRef: RefObject<CodeSourceHandle | null>;
}) {
  return (
    <ConfigProvider theme={{ token: { motion: false } }}>
      <AntApp>
        <CodeSourceSurface
          doc={doc}
          externalSyncVersion={0}
          filename="sample.ts"
          language="typescript"
          editable={editable}
          reference={{ absPath: '/repo/sample.ts', baseDir: '/repo' }}
          onDocChange={onDocChange}
          onSave={onSave}
          handleRef={handleRef}
        />
      </AntApp>
    </ConfigProvider>
  );
}

/** Provides AntD feedback and a live source handle. */
function renderSource({
  text = 'alpha\nbeta\ngamma\n',
  editable = true,
  onDocChange = vi.fn(),
  onSave = vi.fn(),
  handleRef = createRef<CodeSourceHandle>(),
}: {
  text?: string;
  editable?: boolean;
  onDocChange?: (doc: Text) => void;
  onSave?: () => void;
  handleRef?: RefObject<CodeSourceHandle | null>;
} = {}) {
  const doc = Text.of(text.split('\n'));
  const utils = render(
    <SourceHarness
      doc={doc}
      editable={editable}
      onDocChange={onDocChange}
      onSave={onSave}
      handleRef={handleRef}
    />,
  );
  return { ...utils, handleRef, onDocChange, onSave };
}

describe('CodeSourceSurface', () => {
  // A direct jump uses the hit identifier rather than the caret, including UTF-16 prefixes.
  it('navigates a clean symbol and cancels a subsequent lookup on edit', async () => {
    // Arrange
    const handleRef = createRef<CodeSourceHandle>();
    const onJump = vi.fn();
    const location = {
      token: 'dest',
      path: '/a.ts',
      display_path: 'a.ts',
      line: 0,
      character: 0,
      end_line: 0,
      end_character: 4,
      same_file: false,
      read_only: false,
    };
    const request = vi
      .spyOn(globalThis, 'fetch')
      .mockResolvedValueOnce(Response.json({ status: 'ok', locations: [location] }))
      .mockImplementationOnce(() => new Promise<Response>(() => {}));
    render(
      <CodeSourceSurface
        handleRef={handleRef}
        editable
        doc={Text.of(['start', '😀 foo()'])}
        externalSyncVersion={0}
        navigation={{
          path: 'file.ts',
          source: { token: 'src' },
          revision: { expected_hash: 'hash' },
          onJump,
        }}
      />,
    );
    const view = handleRef.current?.getView();
    if (!view) throw Error();
    vi.spyOn(view, 'posAndSideAtCoords').mockReturnValue({ pos: 12, assoc: -1 });
    const line = view.contentDOM.lastElementChild as HTMLElement;
    // Act
    fireEvent.mouseMove(line, { ctrlKey: true });
    fireEvent.click(line, { ctrlKey: true });
    // Assert
    await vi.waitFor(() =>
      expect(onJump).toHaveBeenCalledWith(location, {
        line: 1,
        character: 3,
        end_line: 1,
        end_character: 6,
      }),
    );
    expect(request.mock.calls[0]?.[0]).toBe('/api/v1/web/code/definition');
    expect(JSON.parse(String(request.mock.calls[0]?.[1]?.body))).toEqual({
      token: 'src',
      expected_hash: 'hash',
      line: 1,
      character: 3,
    });
    // Act
    fireEvent.click(line, { metaKey: true });
    act(() => view.dispatch({ changes: { from: 0, insert: 'x' } }));
    // Assert
    expect(request.mock.calls[1]?.[1]?.signal?.aborted).toBe(true);
    request.mockRestore();
  });

  // Request a definition from the clean editor revision.
  function requestDefinition() {
    const handleRef = createRef<CodeSourceHandle>();
    render(
      <CodeSourceSurface
        handleRef={handleRef}
        editable
        doc={Text.of(['foo()'])}
        externalSyncVersion={0}
        navigation={{
          path: 'file.ts',
          source: { token: 'src' },
          revision: { expected_hash: 'hash' },
          onJump: vi.fn(),
        }}
      />,
    );
    const view = handleRef.current?.getView();
    if (!view) throw Error();
    vi.spyOn(view, 'posAndSideAtCoords').mockReturnValue({ pos: 1, assoc: 1 });
    fireEvent.click(view.contentDOM.firstElementChild as HTMLElement, { ctrlKey: true });
  }

  // Only an incomplete search qualifies the empty message.
  it.each([false, true])('explains empty results with truncated=%s', async (truncated) => {
    // Arrange
    const request = vi
      .spyOn(globalThis, 'fetch')
      .mockResolvedValueOnce(Response.json({ status: 'ok', locations: [], truncated }));
    // Act
    requestDefinition();
    // Assert
    const dialog = await screen.findByRole('dialog');
    expect(dialog).toHaveTextContent(/no locations/i);
    expect(/search limits/i.test(dialog.textContent)).toBe(truncated);
    request.mockRestore();
  });

  // A stale precondition needs a new source; transient failures allow another attempt.
  it.each([
    [409, 'conflict', /reload the file/i],
    [409, 'stale', /checkout/i],
    [500, 'internal_error', undefined],
  ] as const)('guides recovery for %s %s', async (status, code, message) => {
    // Arrange
    const request = vi
      .spyOn(globalThis, 'fetch')
      .mockResolvedValueOnce(Response.json({ code, error: 'failure' }, { status }));
    const log = vi.spyOn(console, 'error').mockImplementation(() => {});
    // Act
    requestDefinition();
    // Assert
    const dialog = await screen.findByRole('dialog');
    if (message) expect(dialog).toHaveTextContent(message);
    if (status === 500) {
      // Act by retrying the failed lookup.
      request.mockResolvedValueOnce(Response.json({ status: 'ok', locations: [] }));
      fireEvent.click(screen.getByRole('button', { name: 'Retry' }));
      // Assert the editor dispatches a second lookup.
      expect(request).toHaveBeenCalledTimes(2);
    } else {
      expect(screen.queryByRole('button', { name: 'Retry' })).toBeNull();
    }
    request.mockRestore();
    log.mockRestore();
  });

  // References preserve selection and support keyboard choice after filtering grouped previews.
  it.each(['Enter', 'Open', 'double click'])(
    'opens a selected draft reference with %s',
    async (action) => {
      // Arrange
      const handleRef = createRef<CodeSourceHandle>();
      const onJump = vi.fn();
      const content = 'foo()';
      const draft = Text.of([content]);
      const indented = '\t\treturn  foo()  ';
      const locations = ['one', 'two', 'three'].map((token, line) => ({
        token,
        line,
        path: `/${token}`,
        display_path: token,
        character: 12,
        end_character: 15,
        end_line: line,
        same_file: false,
        read_only: false,
        preview: line === 1 ? indented : 'x foo()',
        preview_start: line === 1 ? 2 : 10,
        after: [`after ${token}`],
      }));
      const request = vi
        .spyOn(globalThis, 'fetch')
        .mockResolvedValueOnce(Response.json({ status: 'ok', locations, truncated: true }));
      render(
        <AntApp>
          <CodeSourceSurface
            handleRef={handleRef}
            editable
            doc={draft}
            externalSyncVersion={0}
            navigation={{
              path: 'file.ts',
              source: { token: 'src' },
              revision: { content: draft },
              onJump,
            }}
          />
        </AntApp>,
      );
      const view = handleRef.current?.getView();
      if (!view) throw Error();
      act(() => view.dispatch({ selection: { anchor: 0, head: 5 } }));
      vi.spyOn(view, 'posAndSideAtCoords').mockReturnValue({ pos: 1, assoc: 1 });
      // Act
      fireEvent.contextMenu(view.contentDOM.firstElementChild as HTMLElement);
      fireEvent.click(await screen.findByText('Find References'));
      const filter = await screen.findByRole('combobox');
      // Assert initial context and pointer selection without jumping.
      expect(screen.getByText('after one')).toBeVisible();
      // Act
      fireEvent.click(screen.getByRole('button', { name: 'one' }));
      expect(screen.queryByRole('option', { name: 'one:1:13' })).toBeNull();
      fireEvent.click(screen.getByRole('option', { name: 'three:3:13' }));
      // Assert
      expect(onJump).not.toHaveBeenCalled();
      expect(screen.getByText('after three')).toBeVisible();
      // Act
      fireEvent.change(filter, { target: { value: 't' } });
      // Assert
      expect(view.state.selection.main.to).toBe(5);
      expect(request.mock.calls[0]?.[0]).toBe('/api/v1/web/code/references');
      expect(JSON.parse(String(request.mock.calls[0]?.[1]?.body))).toEqual({
        token: 'src',
        content,
        line: 0,
        character: 0,
      });
      expect(screen.getAllByRole('option')).toHaveLength(2);
      expect(screen.getAllByText('foo', { selector: 'mark' })).toHaveLength(3);
      expect(screen.getByText('after two')).toBeVisible();
      expect(screen.getByTitle(indented, { normalizer: (value) => value }).textContent).toBe(
        'return  foo()',
      );
      // Act
      fireEvent.keyDown(filter, { key: 'ArrowDown' });
      // Arrange a resize after keyboard navigation to a later result.
      const active = screen.getByRole('option', { selected: true });
      const reveal = vi.fn();
      active.scrollIntoView = reveal;
      // Act
      fireEvent.resize(window);
      // Assert
      expect(reveal).toHaveBeenCalledWith({ block: 'nearest' });
      // Act
      if (action === 'Enter') fireEvent.keyDown(filter, { key: 'Enter' });
      else if (action === 'Open')
        fireEvent.click(screen.getByRole('button', { name: 'Open in file' }));
      else fireEvent.doubleClick(active);
      // Assert
      expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
      expect(onJump.mock.calls[0]?.[0]).toEqual(locations[2]);
      request.mockRestore();
    },
  );
  // Renders virtualized CM6 lines, forwards edits as immutable Text, and handles Cmd/Ctrl+S.
  it('edits lines in place and triggers onSave on Cmd/Ctrl+S', () => {
    // Arrange an editable CodeSourceSurface with an imperative handle.
    const onDocChange = vi.fn();
    const onSave = vi.fn();
    const { handleRef } = renderSource({ onDocChange, onSave });
    const view = handleRef.current?.getView();
    if (!view) throw new Error('Expected mounted EditorView');

    // Act by dispatching a user edit and pressing Ctrl+S on contentDOM.
    act(() => {
      view.dispatch({ changes: { from: 0, to: 5, insert: 'ALPHA' } });
    });
    fireEvent.keyDown(view.contentDOM, { key: 's', ctrlKey: true });

    // Assert doc change propagated as CM6 Text and onSave fired.
    expect(onDocChange).toHaveBeenCalled();
    expect(onDocChange.mock.calls.at(-1)?.[0].toString()).toBe('ALPHA\nbeta\ngamma\n');
    expect(onSave).toHaveBeenCalledOnce();
  });

  // Only custom pointer gestures may suppress the browser's focus change.
  it('prevents native secondary presses from moving the selection before the menu opens', () => {
    // Arrange
    const { handleRef } = renderSource();
    const view = handleRef.current?.getView();
    if (!view) throw Error('Expected editor');
    // Act
    const press = (shiftKey: boolean) =>
      fireEvent.pointerDown(view.contentDOM, { button: 2, pointerType: 'mouse', shiftKey });
    // Assert
    expect(press(false)).toBe(false);
    expect(press(true)).toBe(true);
  });

  // A keyboard invocation uses the editor selection without requiring a gutter click.
  it('opens the source context menu for a keyboard selection', async () => {
    // Arrange
    const { handleRef } = renderSource();
    const view = handleRef.current?.getView();
    if (!view) throw Error('Expected editor');
    act(() => view.dispatch({ selection: { anchor: 0, head: 5 } }));
    // Act
    fireEvent.keyDown(view.contentDOM, { key: 'F10', shiftKey: true });
    // Assert
    expect(
      await screen.findByRole('menuitem', { name: /Copy relative line reference/ }),
    ).toHaveTextContent('#L1');
  });

  // Accepts composable CM6 extensions without changing editing or lifecycle contracts.
  it('attaches composable CodeMirror extensions cleanly', () => {
    // Arrange a custom EditorView attribute extension.
    const customExt = EditorView.editorAttributes.of({ 'data-custom-ext': 'enabled' });
    const doc = Text.of(['hello']);

    // Act by mounting CodeSourceSurface with the extension.
    const { container } = render(
      <ConfigProvider theme={{ token: { motion: false } }}>
        <AntApp>
          <CodeSourceSurface
            doc={doc}
            externalSyncVersion={0}
            editable={false}
            extensions={[customExt]}
          />
        </AntApp>
      </ConfigProvider>,
    );

    // Assert the extension took effect on the CM6 editor DOM.
    expect(container.querySelector('.cm-editor')).toHaveAttribute('data-custom-ext', 'enabled');
  });

  // Initial deep link scrolls to the target line once when the first non-empty snapshot arrives.
  it('defers initial locator scrollIntoView until the first non-empty snapshot loads without re-scrolling on refresh', () => {
    // Arrange a CodeSourceSurface mounted with an empty placeholder doc and deep link #L50.
    const scrollSpy = vi.spyOn(EditorView, 'scrollIntoView');
    const handleRef = createRef<CodeSourceHandle>();
    const longDoc = Text.of(Array.from({ length: 80 }, (_, index) => `line ${index + 1}`));
    const refreshedDoc = Text.of(Array.from({ length: 80 }, (_, index) => `updated ${index + 1}`));

    const { rerender } = render(
      <ConfigProvider theme={{ token: { motion: false } }}>
        <AntApp>
          <CodeSourceSurface
            doc={Text.of([''])}
            externalSyncVersion={0}
            editable
            lineStart={50}
            lineEnd={52}
            handleRef={handleRef}
          />
        </AntApp>
      </ConfigProvider>,
    );
    expect(scrollSpy).not.toHaveBeenCalled();

    // Act: deliver the first non-empty snapshot via externalSyncVersion bump.
    rerender(
      <ConfigProvider theme={{ token: { motion: false } }}>
        <AntApp>
          <CodeSourceSurface
            doc={longDoc}
            externalSyncVersion={1}
            editable
            lineStart={50}
            lineEnd={52}
            handleRef={handleRef}
          />
        </AntApp>
      </ConfigProvider>,
    );

    // Assert scrollIntoView fired once for line 50's start offset.
    expect(scrollSpy).toHaveBeenCalledOnce();
    expect(scrollSpy).toHaveBeenCalledWith(longDoc.line(50).from, { y: 'center' });
    const view = handleRef.current?.getView();
    if (!view) throw Error('Expected editor');
    expect(view.state.selection.main.from).toBe(longDoc.line(50).from);
    expect(view.state.selection.main.to).toBe(longDoc.line(52).to);
    // Act and assert: interactive selection does not replay the jump.
    act(() => view.dispatch({ selection: { anchor: 0, head: 4 } }));
    expect(scrollSpy).toHaveBeenCalledOnce();
    // Act: deliver a subsequent clean refresh.
    rerender(
      <ConfigProvider theme={{ token: { motion: false } }}>
        <AntApp>
          <CodeSourceSurface
            doc={refreshedDoc}
            externalSyncVersion={2}
            editable
            lineStart={50}
            lineEnd={52}
            handleRef={handleRef}
          />
        </AntApp>
      </ConfigProvider>,
    );

    // Assert subsequent refreshes do not re-scroll to line 50.
    expect(scrollSpy).toHaveBeenCalledOnce();
    scrollSpy.mockRestore();
  });

  // Find reveal preserves text selection and yields Escape to the find bar.
  it('reveals find matches without altering selection and yields Escape when inside an open find viewport', () => {
    // Arrange a CodeSourceSurface inside an open find viewport with an active line range and cursor selection.
    const scrollSpy = vi.spyOn(EditorView, 'scrollIntoView');
    const handleRef = createRef<CodeSourceHandle>();
    const doc = Text.of(['first line', 'second needle line', 'third line']);
    const { container } = render(
      <div className="sf-find-viewport sf-has-find">
        <SourceHarness
          doc={doc}
          editable
          onDocChange={vi.fn()}
          onSave={vi.fn()}
          handleRef={handleRef}
        />
      </div>,
    );
    const view = handleRef.current?.getView();
    if (!view) throw new Error('Expected mounted EditorView');
    act(() => {
      view.dispatch({ selection: { anchor: 0, head: 5 } });
    });

    // Act by revealing a match on line 2 and pressing Escape inside contentDOM.
    const needleStart = doc.toString().indexOf('needle');
    act(() => {
      handleRef.current?.revealMatch(needleStart, needleStart + 6);
    });
    const escapeEvent = new KeyboardEvent('keydown', {
      key: 'Escape',
      bubbles: true,
      cancelable: true,
    });
    fireEvent(view.contentDOM, escapeEvent);

    // Assert the selection survived and Escape was not swallowed.
    expect(scrollSpy).toHaveBeenCalled();
    expect(view.state.selection.main.from).toBe(0);
    expect(view.state.selection.main.to).toBe(5);
    expect(escapeEvent.defaultPrevented).toBe(false);

    // Act by removing sf-has-find (find bar closed) and pressing Escape inside the focused editor.
    container.querySelector('.sf-find-viewport')?.classList.remove('sf-has-find');
    view.contentDOM.focus();
    const blurEscape = new KeyboardEvent('keydown', {
      key: 'Escape',
      bubbles: true,
      cancelable: true,
    });
    fireEvent(view.contentDOM, blurEscape);
    expect(blurEscape.defaultPrevented).toBe(true);
    expect(view.state.selection.main.from).toBe(0);
    expect(view.state.selection.main.to).toBe(5);
    scrollSpy.mockRestore();
  });
});
