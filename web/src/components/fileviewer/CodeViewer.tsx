import { useLayoutEffect, useMemo, useRef } from 'react';
import { highlightCodeLines } from './highlight';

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
  useLayoutEffect(() => {
    // Repeated clicks on the same locator should center it again.
    void scrollNonce;
    if (lineStart && (lineEnd === undefined || lineEnd >= lineStart))
      target.current?.scrollIntoView?.({ block: 'center' });
  }, [scrollNonce, lineStart, lineEnd]);

  return useMemo(
    () => (
      <table className="sf-source">
        <tbody>
          {lines.map((html, index) => {
            const number = index + 1;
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
    [lines, lineStart, lineEnd],
  );
}
