import { Text } from '@codemirror/state';
import { EditorView } from '@codemirror/view';
import { act, fireEvent, render, screen } from '@testing-library/react';
import { App as AntApp, ConfigProvider } from 'antd';
import { createRef, type RefObject, useState } from 'react';
import { describe, expect, it, vi } from 'vitest';
import { type CodeSourceHandle, CodeSourceSurface } from './CodeSourceSurface';
import type { LineRange } from './textFormat';

/** Controlled test harness for CodeSourceSurface. */
function SourceHarness({
  doc,
  editable,
  initialRange,
  onDocChange,
  onSave,
  handleRef,
}: {
  doc: Text;
  editable: boolean;
  initialRange?: LineRange;
  onDocChange: (doc: Text) => void;
  onSave: () => void;
  handleRef: RefObject<CodeSourceHandle | null>;
}) {
  const [range, setRange] = useState<LineRange | undefined>(initialRange);
  return (
    <ConfigProvider theme={{ token: { motion: false } }}>
      <AntApp>
        <CodeSourceSurface
          doc={doc}
          externalSyncVersion={0}
          filename="sample.ts"
          language="typescript"
          editable={editable}
          scrollNonce={0}
          selectedRange={range}
          reference={{ absPath: '/repo/sample.ts', baseDir: '/repo' }}
          onSelectRange={setRange}
          onDocChange={onDocChange}
          onSave={onSave}
          handleRef={handleRef}
        />
        <output data-testid="range">{range ? `${range.start}-${range.end}` : 'none'}</output>
      </AntApp>
    </ConfigProvider>
  );
}

/** Minimal wrapper providing AntD App feedback context and controlled line selection. */
function renderSource({
  text = 'alpha\nbeta\ngamma\n',
  editable = true,
  onDocChange = vi.fn(),
  onSave = vi.fn(),
  initialRange,
  handleRef = createRef<CodeSourceHandle>(),
}: {
  text?: string;
  editable?: boolean;
  onDocChange?: (doc: Text) => void;
  onSave?: () => void;
  initialRange?: LineRange;
  handleRef?: RefObject<CodeSourceHandle | null>;
} = {}) {
  const doc = Text.of(text.split('\n'));
  const utils = render(
    <SourceHarness
      doc={doc}
      editable={editable}
      initialRange={initialRange}
      onDocChange={onDocChange}
      onSave={onSave}
      handleRef={handleRef}
    />,
  );
  return { ...utils, handleRef, onDocChange, onSave };
}

describe('CodeSourceSurface', () => {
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

  // Gutter clicks toggle/extend line selection while excluding the phantom trailing EOF row.
  it('selects and extends line ranges via line-number gutter clicks without selecting phantom EOF', async () => {
    // Arrange a 3-line file with a trailing newline (4 CM6 lines, 3 real source lines).
    const writeText = vi.fn().mockResolvedValue(undefined);
    vi.stubGlobal('navigator', { ...navigator, clipboard: { writeText } });
    const { container } = renderSource();
    const lineNumbers = Array.from(
      container.querySelectorAll<HTMLElement>('.cm-lineNumbers .cm-gutterElement'),
    ).filter(
      (el) => el.style.visibility !== 'hidden' && /^\d+$/.test(el.textContent?.trim() ?? ''),
    );
    const first = lineNumbers[0];
    const second = lineNumbers[1];
    const third = lineNumbers[2];
    if (!first || !second || !third) throw new Error('Expected visible line number elements');

    // Act: click line 1, Shift+click line 3, then attempt to click phantom line 4.
    fireEvent.click(first);
    expect(screen.getByTestId('range')).toHaveTextContent('1-1');

    fireEvent.click(third, { shiftKey: true });
    expect(screen.getByTestId('range')).toHaveTextContent('1-3');

    // Clicking phantom line 4 (empty trailing EOF line) must not expand the selection.
    if (lineNumbers[3]) {
      fireEvent.click(lineNumbers[3], { shiftKey: true });
    }
    expect(screen.getByTestId('range')).toHaveTextContent('1-3');

    // Act: right-click the selected gutter element and invoke Copy contents.
    fireEvent.contextMenu(second, { button: 2 });
    const copyContents = await screen.findByRole('menuitem', { name: 'Copy contents' });
    fireEvent.click(copyContents);

    // Assert excerpt excludes the final terminator.
    expect(writeText).toHaveBeenCalledWith('alpha\nbeta\ngamma');
    vi.unstubAllGlobals();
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
            scrollNonce={0}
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
            scrollNonce={0}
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
            scrollNonce={0}
            handleRef={handleRef}
          />
        </AntApp>
      </ConfigProvider>,
    );

    // Assert scrollIntoView fired once for line 50's start offset.
    expect(scrollSpy).toHaveBeenCalledOnce();
    expect(scrollSpy).toHaveBeenCalledWith(longDoc.line(50).from, { y: 'center' });

    // Act: deliver a subsequent clean refresh.
    rerender(
      <ConfigProvider theme={{ token: { motion: false } }}>
        <AntApp>
          <CodeSourceSurface
            doc={refreshedDoc}
            externalSyncVersion={2}
            editable
            lineStart={50}
            scrollNonce={0}
            handleRef={handleRef}
          />
        </AntApp>
      </ConfigProvider>,
    );

    // Assert subsequent refreshes do not re-scroll to line 50.
    expect(scrollSpy).toHaveBeenCalledOnce();
    scrollSpy.mockRestore();
  });

  // Find reveal scrolls to a match without disturbing editor selection or L<n> line selection, and Escape yields while find is open.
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
          initialRange={{ start: 1, end: 1 }}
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

    // Assert scrollIntoView ran while both CM6 selection and L1 range stayed untouched, and Escape was not swallowed.
    expect(scrollSpy).toHaveBeenCalled();
    expect(view.state.selection.main.from).toBe(0);
    expect(view.state.selection.main.to).toBe(5);
    expect(screen.getByTestId('range')).toHaveTextContent('1-1');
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
