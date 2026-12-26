import { Button } from 'antd';
import { memo, useLayoutEffect, useMemo, useRef, useState } from 'react';
import { highlightCodeLines, MAX_VISIBLE_LINES } from './highlight';

const PREVIOUS = 'Previous';
const NEXT = 'Next';

/** Accessible identity for a selectable source line. */
const lineLabel = (number: number) => `Line ${number}`;

/** Inclusive source line range, independent of incoming navigation locators. */
export interface LineRange {
  /** First source line. */
  start: number;
  /** Last source line. */
  end: number;
}

/** Source, locator, and optional controlled selection for the code table. */
interface CodeViewerProps {
  /** Current interactive range. */
  selectedRange?: LineRange;
  /** Whether the incoming locator also paints a non-interactive highlight. */
  highlightLocator?: boolean;
  onSelectRange?: (range?: LineRange) => void;
  text: string;
  language?: string;
  lineStart?: number;
  lineEnd?: number;
  scrollNonce: number;
}

/** Keeps source DOM nodes stable when only the active line selection changes. */
const SourceCell = memo(function SourceCell({ html }: { html: string }) {
  return (
    <td
      ref={(cell) => {
        if (cell) cell.innerHTML = html;
      }}
    />
  );
});

// Highlights source and optionally reports gutter and native text selections.
export function CodeViewer({
  text,
  language,
  lineStart,
  lineEnd,
  scrollNonce,
  highlightLocator = true,
  selectedRange,
  onSelectRange,
}: CodeViewerProps) {
  const anchor = useRef<number>(undefined);
  const selectLine = (line: number, extend: boolean) => {
    if (extend && selectedRange) {
      const first = anchor.current ?? selectedRange.start;
      onSelectRange?.({ start: Math.min(first, line), end: Math.max(first, line) });
    } else {
      anchor.current = line;
      onSelectRange?.(
        selectedRange?.start === line && selectedRange.end === line
          ? undefined
          : { start: line, end: line },
      );
    }
  };
  const target = useRef<HTMLTableRowElement>(null);
  const lines = useMemo(() => highlightCodeLines(text, language), [text, language]);
  // Page zero is centered on the locator. Clip the outer pages, not their stride.
  const lineCount = lines.length;
  const [position, setPosition] = useState({ scrollNonce, lineCount, page: 0 });
  const page =
    position.scrollNonce === scrollNonce && position.lineCount === lineCount ? position.page : 0;
  const goTo = (page: number) => setPosition({ scrollNonce, lineCount, page });
  const center = lineStart && lineStart <= lineCount ? lineStart - 1 : 0;
  const origin = Math.max(
    0,
    Math.min(center - MAX_VISIBLE_LINES / 2, lineCount - MAX_VISIBLE_LINES),
  );
  const offset = origin + page * MAX_VISIBLE_LINES;
  const start = Math.max(0, offset);
  const end = Math.min(lineCount, offset + MAX_VISIBLE_LINES);
  const controls = useRef<HTMLElement>(null);

  useLayoutEffect(() => {
    // Repeated clicks on the same locator should center it again.
    void scrollNonce;
    if (page === 0 && lineStart && (lineEnd === undefined || lineEnd >= lineStart))
      target.current?.scrollIntoView?.({ block: 'center' });
    else if (controls.current?.parentElement) controls.current.parentElement.scrollTop = 0;
  }, [page, scrollNonce, lineStart, lineEnd]);

  // Capture before the browser collapses its selection on a toolbar click.
  const captureSelection = (event: React.SyntheticEvent<HTMLTableElement>) => {
    const selection = window.getSelection();
    if (!selection || selection.isCollapsed || !selection.rangeCount) return;
    const range = selection.getRangeAt(0);
    const lineOf = (node: Node) => {
      const el = node instanceof Element ? node : node.parentElement;
      const row = el?.closest('tr[data-line]');
      return row?.closest('table') === event.currentTarget
        ? Number(row?.getAttribute('data-line'))
        : 0;
    };
    const a = lineOf(range.startContainer);
    const b = lineOf(range.endContainer);
    if (!a || !b) return;
    anchor.current = a;
    onSelectRange?.({ start: Math.min(a, b), end: Math.max(a, b) });
  };
  const table = (
    <table
      className="sf-source"
      onMouseUp={onSelectRange ? captureSelection : undefined}
      onKeyUp={onSelectRange ? captureSelection : undefined}
    >
      <tbody>
        {lines.slice(start, end).map((html, index) => {
          const number = start + index + 1;
          const located =
            highlightLocator &&
            lineStart !== undefined &&
            number >= lineStart &&
            number <= (lineEnd ?? lineStart);
          const selected =
            !!selectedRange && number >= selectedRange.start && number <= selectedRange.end;
          return (
            <tr
              key={number}
              ref={number === lineStart ? target : null}
              data-line={number}
              className={selected || located ? 'sf-line-target' : undefined}
            >
              <th scope="row">
                {onSelectRange ? (
                  <button
                    type="button"
                    className="sf-line-select"
                    data-line={number}
                    aria-label={lineLabel(number)}
                    aria-pressed={selected}
                    onClick={(event) => selectLine(number, event.shiftKey)}
                  >
                    {number}
                  </button>
                ) : (
                  number
                )}
              </th>
              <SourceCell html={html} />
            </tr>
          );
        })}
      </tbody>
    </table>
  );
  if (lineCount <= MAX_VISIBLE_LINES) return table;

  return (
    <>
      <nav className="sf-source-pages" ref={controls}>
        <Button size="small" disabled={start === 0} onClick={() => goTo(page - 1)}>
          {PREVIOUS}
        </Button>
        <span>
          Lines {start + 1}–{end} of {lineCount}
        </span>
        <Button size="small" disabled={end === lineCount} onClick={() => goTo(page + 1)}>
          {NEXT}
        </Button>
      </nav>
      {table}
    </>
  );
}
