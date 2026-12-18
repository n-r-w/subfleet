import { Button } from 'antd';
import { useLayoutEffect, useMemo, useRef, useState } from 'react';
import { highlightCodeLines, MAX_VISIBLE_LINES } from './highlight';

const PREVIOUS = 'Previous';
const NEXT = 'Next';

interface CodeViewerProps {
  text: string;
  language?: string;
  lineStart?: number;
  lineEnd?: number;
  scrollNonce: number;
}

export function CodeViewer({ text, language, lineStart, lineEnd, scrollNonce }: CodeViewerProps) {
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

  const table = useMemo(
    () => (
      <table className="sf-source">
        <tbody>
          {lines.slice(start, end).map((html, index) => {
            const number = start + index + 1;
            const selected =
              lineStart !== undefined && number >= lineStart && number <= (lineEnd ?? lineStart);
            return (
              <tr
                key={number}
                ref={number === lineStart ? target : null}
                className={selected ? 'sf-line-target' : undefined}
              >
                <th scope="row">{number}</th>
                <td
                  ref={(cell) => {
                    if (cell) cell.innerHTML = html;
                  }}
                />
              </tr>
            );
          })}
        </tbody>
      </table>
    ),
    [lines, start, end, lineStart, lineEnd],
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
