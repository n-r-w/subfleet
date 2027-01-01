import { CloseOutlined, EnterOutlined, LoadingOutlined } from '@ant-design/icons';
import type { EditorView } from '@codemirror/view';
import { Button } from 'antd';
import {
  Fragment,
  useEffect,
  useEffectEvent,
  useId,
  useLayoutEffect,
  useRef,
  useState,
} from 'react';
import { createPortal } from 'react-dom';
import type { CodeNavigationResponse } from '../../api/types';
import { useDelayedValue } from '../../state/useDelayedValue';
import { useDismissPointMenuOnScroll } from '../ui/ActionRow';
import { IconButton } from '../ui/ViewHeader';
import type { SymbolHit } from './navigationExtension';
import { pickerLayout } from './pickerLayout';
import type { CodeLocation } from './types';
import './navigation.css';

/** Picker labels shared by keyboard and pointer affordances. */
const labels = {
  definition: 'Definitions',
  references: 'References',
  open: 'Open in file',

  usage: 'usage',
  usages: 'usages',
  filter: 'Filter locations',
  close: 'Close',
  retry: 'Retry',
  loading: 'Searching…',
  empty: 'No locations found.',
  partialEmpty: 'No locations found within search limits.',
  noMatch: 'No matching locations.',
  unavailable: 'Navigation unavailable for this symbol.',
  partial: 'Partial results',
};

/** Highlight the exact occurrence, even for repeated names in a clipped line. */
function preview(row: CodeLocation, context = false) {
  if (!row.preview) return null;
  const start = row.preview_start ?? 0;
  const from = Math.max(0, row.character - start),
    to = row.end_character - start;
  // Slice at the original UTF-16 offsets before removing outer indentation.
  const prefix = row.preview.slice(0, from).trimStart();
  return (
    <span className="sf-nav-preview" title={context ? undefined : row.preview}>
      <span className="sf-nav-prefix">
        <bdi>{prefix}</bdi>
      </span>
      <mark>{row.preview.slice(from, to)}</mark>
      <span className="sf-nav-tail">{row.preview.slice(to).trimEnd()}</span>
    </span>
  );
}

/** Show the selected occurrence in its source revision without moving the editor. */
function ReferenceContext({
  row,
  open,
}: {
  /** Active result from the filtered list. */
  row: CodeLocation;
  /** Commit the jump through the viewer. */
  open: () => void;
}) {
  const pane = useRef<HTMLDivElement>(null);
  const before = row.before ?? [];
  const lines = [...before, row.preview ?? '', ...(row.after ?? [])];
  useLayoutEffect(() => {
    const box = pane.current;
    const mark = box?.querySelector('mark');
    if (!box || !mark) return;
    const bounds = box.getBoundingClientRect(),
      hit = mark.getBoundingClientRect();
    box.scrollLeft += hit.left - bounds.left - box.clientWidth / 2;
    box.scrollTop += hit.top - bounds.top - (box.clientHeight - hit.height) / 2;
  }, []);
  return (
    <section className="sf-nav-context">
      <header>
        {fileLabel(row.display_path)}
        <IconButton
          label={labels.open}
          icon={<EnterOutlined style={{ transform: 'scaleX(-1)' }} />}
          onClick={open}
        />
      </header>
      <div ref={pane} className="sf-nav-code">
        {lines.map((line, i) => {
          const number = row.line + 1 - before.length + i;
          const active = i === before.length;
          return (
            <div key={number} className={active ? 'sf-nav-current' : undefined}>
              <small>{number}</small>
              {active ? (
                <span>
                  {line.slice(0, line.length - line.trimStart().length)}
                  {preview(row, true)}
                </span>
              ) : (
                <span>{line}</span>
              )}
            </div>
          );
        })}
      </div>
    </section>
  );
}

/** File name takes priority over repeated directory prefixes. */
function fileLabel(path: string) {
  const slash = Math.max(path.lastIndexOf('/'), path.lastIndexOf('\\'));
  return (
    <>
      <b>{path.slice(slash + 1)}</b>
      <small>
        <bdi>{path.slice(0, Math.max(0, slash))}</bdi>
      </small>
    </>
  );
}

/** A bounded location list anchored to the initiating editor gesture. */
export function NavigationPopover({
  view,
  hit,
  operation,
  result,
  choose,
  dismiss,
  retry,
}: {
  /** Editor retaining the originating selection. */
  view: EditorView;
  /** Client point and logical range. */
  hit: SymbolHit;
  /** Displayed action. */
  operation: 'definition' | 'references';
  /** Error copy or response, absent while searching. */
  result?: CodeNavigationResponse | string;
  /** Hand a chosen location to the host. */
  choose: (row: CodeLocation) => void;
  /** Cancel without changing location. */
  dismiss: () => void;
  /** Repeat the failed request. */
  retry?: () => void;
}) {
  const panel = useRef<HTMLDivElement>(null);
  const input = useRef<HTMLInputElement>(null);
  const [query, setQuery] = useState('');
  const [index, setIndex] = useState(0);
  const id = useId();
  const loading = useDelayedValue(result ? undefined : true, { delayInitial: true });
  const response = typeof result === 'object' ? result : undefined;
  const locations = response?.locations ?? [];
  const filter = query.toLowerCase().trim();
  const references = operation === 'references';
  const touch = useRef(false);
  const [collapsed, setCollapsed] = useState<string[]>([]);
  const matches = locations.filter((row) =>
    `${row.display_path}:${row.line + 1} ${row.preview ?? ''}`.toLowerCase().includes(filter),
  );
  const rows = matches.filter((row) => !collapsed.includes(row.path));
  const current = rows[index];
  const selected = current ? `${id}-${index}` : undefined;
  const title = labels[operation];
  useDismissPointMenuOnScroll(view.contentDOM, dismiss);
  useEffect(() => {
    function outside(event: PointerEvent) {
      if (event.target instanceof Node && !panel.current?.contains(event.target)) dismiss();
    }
    function handleEscape(event: KeyboardEvent) {
      if (event.key !== 'Escape') return;
      event.stopPropagation();
      event.preventDefault();
      dismiss();
      view.focus();
    }
    window.addEventListener('keydown', handleEscape, true);
    window.addEventListener('pointerdown', outside, true);
    return () => {
      window.removeEventListener('keydown', handleEscape, true);
      window.removeEventListener('pointerdown', outside, true);
    };
  }, [view, dismiss]);
  // Resizing needs the latest selection without measuring a filtered list again.
  const revealSelection = useEffectEvent(() => {
    if (selected) document.getElementById(selected)?.scrollIntoView({ block: 'nearest' });
  });
  const displayed = result || loading;
  useLayoutEffect(() => {
    const element = panel.current;
    if (!element || !displayed) return;
    // Measure the full list once before filtering; resizing reuses its intrinsic size.
    const style = element.style;
    style.width = '';
    style.maxHeight = '';
    const { width, height } = element.getBoundingClientRect();
    function place() {
      const layout = pickerLayout(
        hit.left,
        hit.top,
        width,
        height,
        window.innerWidth,
        window.innerHeight,
        references && !!locations.length,
      );
      style.width = `${layout.width}px`;
      style.maxHeight = `${layout.maxHeight}px`;
      style.left = `${layout.left}px`;
      style.top = `${layout.top}px`;
      style.transform = layout.above ? 'translateY(-100%)' : '';
    }
    function resize() {
      place();
      revealSelection();
    }
    place();
    window.addEventListener('resize', resize);
    return () => window.removeEventListener('resize', resize);
  }, [displayed, hit, references, locations.length]);
  useLayoutEffect(() => {
    // Do not open the virtual keyboard over the results on touch devices.
    const target = window.matchMedia('(pointer: coarse)').matches
      ? panel.current
      : (input.current ?? panel.current);
    if (result) target?.focus({ preventScroll: true });
  }, [result]);
  useLayoutEffect(() => {
    // A changed filter can move the same indexed option to another group.
    void filter;
    if (selected) revealSelection();
  }, [selected, filter]);
  if (!displayed) return null;
  const message = !result
    ? labels.loading
    : typeof result === 'string'
      ? result
      : result.status === 'unavailable'
        ? labels.unavailable
        : locations.length
          ? labels.noMatch
          : result.truncated
            ? labels.partialEmpty
            : labels.empty;
  return createPortal(
    <div ref={panel} className="sf-nav-picker" role="dialog" tabIndex={-1} aria-label={title}>
      <header>
        <strong>{title}</strong>
        {references && !!locations.length && (
          <>
            <code>
              {view.state.doc
                .line(hit.range.line + 1)
                .text.slice(hit.range.character, hit.range.end_character)}
            </code>
            <small>
              {matches.length} {matches.length === 1 ? labels.usage : labels.usages}
            </small>
          </>
        )}
        {response?.truncated && <small>{labels.partial}</small>}
        <IconButton
          label={labels.close}
          icon={<CloseOutlined />}
          onClick={() => {
            dismiss();
            view.focus();
          }}
        />
      </header>
      {!!locations.length && (
        <input
          ref={input}
          role="combobox"
          aria-expanded
          aria-controls={id}
          aria-activedescendant={selected}
          aria-label={labels.filter}
          placeholder={labels.filter}
          value={query}
          onChange={(event) => {
            setQuery(event.target.value);
            setIndex(0);
            setCollapsed([]);
          }}
          onKeyDown={(event) => {
            const row = rows[index];
            if (!row || event.nativeEvent.isComposing) return;
            if (event.key === 'ArrowDown' || event.key === 'ArrowUp') {
              event.preventDefault();
              setIndex((index + (event.key === 'ArrowDown' ? 1 : -1) + rows.length) % rows.length);
            } else if (event.key === 'Enter') {
              event.preventDefault();
              choose(row);
            }
          }}
        />
      )}
      {!!locations.length && (
        <div role="listbox" aria-label={title} id={id} className="sf-nav-results">
          {matches.map((row, position) => {
            const i = rows.indexOf(row);
            const folded = i < 0;
            return (
              <Fragment key={`${row.path}:${row.line}:${row.character}`}>
                {row.path !== matches[position - 1]?.path &&
                  (references ? (
                    <button
                      type="button"
                      className="sf-nav-group"
                      title={row.display_path}
                      aria-label={row.display_path}
                      aria-expanded={!folded}
                      onClick={() => {
                        setCollapsed(
                          folded
                            ? collapsed.filter((path) => path !== row.path)
                            : [...collapsed, row.path],
                        );
                        setIndex(0);
                      }}
                    >
                      <span aria-hidden>{folded ? '▸' : '▾'}</span>
                      {fileLabel(row.display_path)}
                    </button>
                  ) : (
                    <div className="sf-nav-group" title={row.display_path}>
                      <bdi>{row.display_path}</bdi>
                    </div>
                  ))}
                {!folded && (
                  <button
                    type="button"
                    role="option"
                    id={`${id}-${i}`}
                    aria-selected={index === i}
                    aria-label={`${row.display_path}:${row.line + 1}:${row.character + 1}`}
                    tabIndex={-1}
                    onPointerDown={(event) => {
                      touch.current = event.pointerType === 'touch';
                    }}
                    onClick={() => {
                      if (!references) {
                        choose(row);
                        return;
                      }
                      setIndex(i);
                      if (!touch.current) input.current?.focus({ preventScroll: true });
                    }}
                    onDoubleClick={() => {
                      if (references && !touch.current) choose(row);
                    }}
                  >
                    <small>
                      {row.line + 1}
                      {!references && `:${row.character + 1}`}
                    </small>
                    {preview(row)}
                  </button>
                )}
              </Fragment>
            );
          })}
        </div>
      )}
      {references && current && (
        <ReferenceContext
          key={`${current.path}:${current.line}:${current.character}`}
          row={current}
          open={() => choose(current)}
        />
      )}
      {!matches.length && (
        <div className="sf-nav-message">
          {!result && <LoadingOutlined spin />}
          {message}
          {retry && (
            <Button size="small" onClick={retry}>
              {labels.retry}
            </Button>
          )}
        </div>
      )}
    </div>,
    document.body,
  );
}
