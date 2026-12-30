import { CopyOutlined } from '@ant-design/icons';
import { Button } from 'antd';
import { memo, useLayoutEffect, useMemo, useRef, useState } from 'react';
import type { WebFileBlameResponse } from '../../api/types';
import { formatCalendarDate } from '../../utils/time';
import { type ReferenceActionsProps, useReferenceActions } from '../files/ReferenceActions';
import { PointDropdown, type PointMenuAnchor, useDismissPointMenuOnScroll } from '../ui/ActionRow';
import { BlamePopover } from './BlamePopover';
import { blameAgeBucket, slicePageBlame } from './blame';
import { highlightCodeLines, MAX_VISIBLE_LINES, sourceExcerpt } from './highlight';

/** Menu copy and confirmation labels for complete selected lines. */
const lineCopyLabels = {
  action: 'Copy contents',
  single: 'Copied selected line',
  multiple: 'Copied selected lines',
};

const PREVIOUS = 'Previous';
const NEXT = 'Next';

/** Accessible identity for a selectable source line. */
const lineLabel = (number: number) => `Line ${number}`;

/** Accessible name of the selected-line context menu. */
const lineActionsLabel = 'Highlighted line actions';

/** Distinguishes attribution controls from selectable line numbers. */
const blameLineLabel = (number: number) => `Git blame for line ${number}`;

/** Attribution label for lines not yet committed. */
const uncommittedLabel = 'Uncommitted';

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
  /** Host path and relative base, when line reference actions are available. */
  reference?: Pick<ReferenceActionsProps, 'absPath' | 'baseDir'>;
  /** Attribution verified against the displayed snapshot. */
  blame?: WebFileBlameResponse;
  /** Keeps copy feedback for this viewer in one slot. */
  copyNotice?: string;
  /** Whether the incoming locator also paints a non-interactive highlight. */
  highlightLocator?: boolean;
  onSelectRange?: (range?: LineRange) => void;
  text: string;
  language?: string;
  lineStart?: number;
  lineEnd?: number;
  scrollNonce: number;
}

/** Finds the owning source row, excluding native DOM or portal content outside this table. */
function sourceRow(node: Node, table: HTMLTableElement) {
  const element = node instanceof Element ? node : node.parentElement;
  const row = element?.closest('tr[data-line]');
  return row?.closest('table') === table ? row : undefined;
}

/** Leaves right-click on the actual highlighted substring to the browser. */
function hitsNativeSelection(x: number, y: number) {
  const selection = window.getSelection();
  if (!selection || selection.isCollapsed) return false;
  return Array.from(selection.getRangeAt(0).getClientRects()).some(
    ({ left, right, top, bottom }) => x >= left && x <= right && y >= top && y <= bottom,
  );
}

/** Browser context-menu shortcuts used on the focused gutter button. */
function isContextMenuKey(event: React.KeyboardEvent) {
  return event.key === 'ContextMenu' || (event.shiftKey && event.key === 'F10');
}

/** Context anchor tied to the exact active selection. */
interface SourceMenuAnchor extends PointMenuAnchor {
  /** Selection whose actions are presented by the menu. */
  range: LineRange;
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
  reference,
  copyNotice,
  onSelectRange,
  blame,
}: CodeViewerProps) {
  const anchor = useRef<number>(undefined);
  const [menuAnchor, setMenuAnchor] = useState<SourceMenuAnchor>();
  const dismissMenu = () => setMenuAnchor(undefined);
  const {
    items: lineActions,
    copyValue,
    manualDialog,
  } = useReferenceActions(
    {
      ...reference,
      absPath: selectedRange ? reference?.absPath : undefined,
      lineRange: selectedRange,
      onAction: () => {
        menuAnchor?.origin.focus({ preventScroll: true });
        dismissMenu();
      },
    },
    copyNotice,
  );
  if (selectedRange && text) {
    if (lineActions.length) lineActions.push({ type: 'divider' });
    lineActions.push({
      key: 'copy-contents',
      icon: <CopyOutlined aria-hidden />,
      label: lineCopyLabels.action,
      onClick: ({ domEvent }) => {
        domEvent.stopPropagation();
        const notice =
          selectedRange.start === selectedRange.end
            ? lineCopyLabels.single
            : lineCopyLabels.multiple;
        void copyValue(sourceExcerpt(text, selectedRange), notice);
      },
    });
  }
  // Reconcile before rendering so a changed range cannot reuse an old anchor.
  const openMenu =
    lineActions.length && menuAnchor?.range === selectedRange ? menuAnchor : undefined;
  if (menuAnchor && !openMenu) setMenuAnchor(undefined);
  useDismissPointMenuOnScroll(openMenu?.origin, dismissMenu);
  const isSelected = (number: number) =>
    !!selectedRange && number >= selectedRange.start && number <= selectedRange.end;
  const lineMenuOrigin = (row?: Element) => {
    if (!lineActions?.length || !isSelected(Number(row?.getAttribute('data-line')))) return;
    return row?.querySelector<HTMLButtonElement>('.sf-line-select');
  };
  const dismissWithEscape = (event: React.KeyboardEvent) => {
    if (!openMenu || event.key !== 'Escape') return;
    event.preventDefault();
    event.stopPropagation();
    openMenu.origin.focus({ preventScroll: true });
    dismissMenu();
  };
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
  const [position, setPosition] = useState({ scrollNonce, page: 0 });
  const goTo = (page: number) => {
    dismissMenu();
    setHoveredBlock(undefined);
    setPosition({ scrollNonce, page });
  };
  const center = lineStart && lineStart <= lineCount ? lineStart - 1 : 0;
  const origin = Math.max(
    0,
    Math.min(center - MAX_VISIBLE_LINES / 2, lineCount - MAX_VISIBLE_LINES),
  );
  const lastPage = Math.max(0, Math.ceil((lineCount - origin) / MAX_VISIBLE_LINES) - 1);
  const firstPage = origin === 0 ? 0 : -Math.ceil(origin / MAX_VISIBLE_LINES);
  const page =
    position.scrollNonce === scrollNonce
      ? Math.max(firstPage, Math.min(lastPage, position.page))
      : 0;
  if (position.scrollNonce === scrollNonce && position.page !== page)
    setPosition({ scrollNonce, page });
  const offset = origin + page * MAX_VISIBLE_LINES;
  const start = Math.max(0, offset);
  const end = Math.min(lineCount, offset + MAX_VISIBLE_LINES);
  const controls = useRef<HTMLElement>(null);
  const attribution = useMemo(
    () => blame && slicePageBlame(blame, start + 1, end),
    [blame, start, end],
  );
  const [hoveredBlock, setHoveredBlock] = useState<number>();
  const [blameAnchor, setBlameAnchor] = useState<{
    line: number;
    origin: HTMLButtonElement;
    start: number;
    end: number;
    scrollNonce: number;
  }>();
  const openBlame =
    attribution &&
    blameAnchor?.start === start &&
    blameAnchor.end === end &&
    blameAnchor.scrollNonce === scrollNonce
      ? blameAnchor
      : undefined;
  if (blameAnchor && !openBlame) setBlameAnchor(undefined);
  const activeBlock = openBlame && attribution?.[openBlame.line - start - 1]?.blockIndex;
  const nowMs = Date.now();

  useLayoutEffect(() => {
    // Repeated clicks on the same locator should center it again.
    void scrollNonce;
    if (page === 0 && lineStart) target.current?.scrollIntoView?.({ block: 'center' });
    else if (controls.current?.parentElement) controls.current.parentElement.scrollTop = 0;
  }, [page, scrollNonce, lineStart]);

  // Capture before the browser collapses its selection on a toolbar click.
  const captureSelection = (event: React.SyntheticEvent<HTMLTableElement>) => {
    const selection = window.getSelection();
    if (!selection || selection.isCollapsed || !selection.rangeCount) return;
    const range = selection.getRangeAt(0);
    const lineOf = (node: Node) =>
      Number(sourceRow(node, event.currentTarget)?.getAttribute('data-line'));
    const a = lineOf(range.startContainer);
    const b = lineOf(range.endContainer);
    if (!a || !b) return;
    anchor.current = a;
    onSelectRange?.({ start: Math.min(a, b), end: Math.max(a, b) });
  };
  const table = (
    <table
      className="sf-source"
      onMouseUp={(event) => {
        if (
          onSelectRange &&
          event.button === 0 &&
          !(event.target instanceof Element && event.target.closest('.sf-blame-cell'))
        )
          captureSelection(event);
      }}
      onKeyUp={(event) => {
        if (
          onSelectRange &&
          !openMenu &&
          !(event.target instanceof Element && event.target.closest('.sf-blame-cell')) &&
          !isContextMenuKey(event) &&
          event.key !== 'Escape'
        )
          captureSelection(event);
      }}
      onKeyDown={(event) => {
        if (openBlame && event.key === 'Escape') return;
        dismissWithEscape(event);
        if (!selectedRange || !isContextMenuKey(event) || !(event.target instanceof Element))
          return;
        const origin = lineMenuOrigin(sourceRow(event.target, event.currentTarget));
        if (!origin || origin !== event.target) return;
        event.preventDefault();
        const rect = origin.getBoundingClientRect();
        setMenuAnchor({ origin, left: rect.right, top: rect.bottom, range: selectedRange });
      }}
      onContextMenu={(event) => {
        dismissMenu();
        if (!selectedRange || event.defaultPrevented || !(event.target instanceof Element)) return;
        const origin = lineMenuOrigin(sourceRow(event.target, event.currentTarget));
        if (!origin || event.target.closest('a[href]')) return;
        if (event.target.closest('td') && hitsNativeSelection(event.clientX, event.clientY)) return;
        event.preventDefault();
        setMenuAnchor({ origin, left: event.clientX, top: event.clientY, range: selectedRange });
      }}
    >
      <tbody>
        {lines.slice(start, end).map((html, index) => {
          const number = start + index + 1;
          const located =
            highlightLocator &&
            lineStart !== undefined &&
            number >= lineStart &&
            number <= (lineEnd ?? lineStart);
          const selected = isSelected(number);
          const attributionRow = attribution?.[index];
          const open = openBlame?.line === number;
          return (
            <tr
              key={number}
              ref={number === lineStart ? target : null}
              data-line={number}
              className={selected || located ? 'sf-line-target' : undefined}
            >
              {attribution && (
                <td
                  className={[
                    'sf-blame-cell',
                    attributionRow?.isBlockStart && 'block-start',
                    attributionRow?.uncommitted && 'is-uncommitted',
                    attributionRow && attributionRow.blockIndex === hoveredBlock && 'group-hover',
                    attributionRow && attributionRow.blockIndex === activeBlock && 'group-active',
                  ]
                    .filter(Boolean)
                    .join(' ')}
                  data-age={
                    attributionRow?.commit &&
                    blameAgeBucket(attributionRow.commit.authored_at, nowMs)
                  }
                >
                  {attributionRow && (
                    <button
                      type="button"
                      className="sf-blame-btn"
                      aria-label={blameLineLabel(number)}
                      aria-haspopup="dialog"
                      aria-expanded={open}
                      onPointerEnter={() => setHoveredBlock(attributionRow.blockIndex)}
                      onPointerLeave={() => setHoveredBlock(undefined)}
                      onClick={(event) => {
                        dismissMenu();
                        setBlameAnchor(
                          open
                            ? undefined
                            : {
                                line: number,
                                origin: event.currentTarget,
                                start,
                                end,
                                scrollNonce,
                              },
                        );
                      }}
                    >
                      {attributionRow.isBlockStart && (
                        <>
                          <span className="sf-blame-author" title={attributionRow.commit?.author}>
                            {attributionRow.uncommitted
                              ? uncommittedLabel
                              : attributionRow.commit?.author}
                          </span>
                          {attributionRow.commit && (
                            <span className="sf-blame-date">
                              {formatCalendarDate(attributionRow.commit.authored_at)}
                            </span>
                          )}
                        </>
                      )}
                    </button>
                  )}
                  {open && attributionRow && (
                    <BlamePopover
                      key={attributionRow.commit?.oid ?? uncommittedLabel}
                      line={number}
                      commit={attributionRow.commit}
                      origin={openBlame.origin}
                      copyNotice={copyNotice}
                      onClose={() => setBlameAnchor(undefined)}
                    />
                  )}
                </td>
              )}
              <th scope="row">
                {onSelectRange ? (
                  <button
                    type="button"
                    className="sf-line-select"
                    data-line={number}
                    aria-label={lineLabel(number)}
                    aria-pressed={selected}
                    aria-haspopup={selected && lineActions?.length ? 'menu' : undefined}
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
  return (
    <>
      {lineCount > MAX_VISIBLE_LINES && (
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
      )}
      {table}
      {manualDialog}
      {openMenu && (
        <PointDropdown
          anchor={openMenu}
          menu={{
            items: lineActions,
            'aria-label': lineActionsLabel,
            onKeyDown: dismissWithEscape,
          }}
          onOpenChange={(open, { source }) => {
            if (open) return;
            if (source === 'menu') openMenu.origin.focus({ preventScroll: true });
            dismissMenu();
          }}
        />
      )}
    </>
  );
}
