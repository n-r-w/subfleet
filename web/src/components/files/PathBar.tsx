import { EditOutlined } from '@ant-design/icons';
import { useQuery } from '@tanstack/react-query';
import { Dropdown, Input } from 'antd';
import { useEffect, useId, useLayoutEffect, useRef, useState } from 'react';
import { fetchHostEntries } from '../../api/client';
import { IconButton } from '../ui/ViewHeader';
import { useFileFilter } from './FileRows';

/** Labels for breadcrumb navigation and its editable form. */
const labels = {
  breadcrumbs: 'Folder path',
  ancestors: 'Ancestor folders',
  overflow: '…',
  edit: 'Edit folder path',
  input: 'Host path',
  completions: 'Folder completions',
};

/** Separates a typed path for completion or resolution without collapsing physical .. segments. */
export function splitHostPath(value: string) {
  const clean = value === '/' || value === '~' ? value : value.replace(/\/+$/, '');
  const index = clean.lastIndexOf('/');
  return {
    parent: index < 0 ? undefined : clean.slice(0, index) || '/',
    name: index < 0 ? clean : clean.slice(index + 1),
  };
}

/** Displays clickable breadcrumbs with an editable, keyboard-operated path combobox. */
export function PathBar({
  path,
  showHidden,
  editing,
  onEdit,
  onCancel,
  onNavigate,
  onSubmit,
}: {
  /** Currently resolved absolute folder. */
  path: string;
  /** Whether completion includes hidden directories. */
  showHidden: boolean;
  /** Whether the editable address is open. */
  editing: boolean;
  onEdit: () => void;
  onCancel: () => void;
  onNavigate: (path: string) => void;
  onSubmit: (path: string) => void;
}) {
  const [draft, setDraft] = useState(path);
  const [highlight, setHighlight] = useState(-1);
  const [suppressed, setSuppressed] = useState(false);
  const listId = useId();
  const crumbs = useRef<HTMLElement>(null);
  const ancestors = useRef<HTMLSpanElement>(null);
  const current = useRef<HTMLSpanElement>(null);
  const [collapsed, setCollapsed] = useState(false);
  const filtered = useFileFilter(editing ? draft : '');
  const last = filtered.lastIndexOf('/');
  const parent = last === -1 ? '~' : filtered.slice(0, last) || '/';
  const prefix = filtered === '~' ? '' : filtered.slice(last + 1);
  const eligible = filtered.startsWith('/') || filtered.startsWith('~/') || filtered === '~';
  const completionEnabled = editing && eligible && !suppressed && draft === filtered;
  const suggestions = useQuery({
    queryKey: ['hostPathCompletion', parent, prefix, showHidden],
    queryFn: ({ signal }) =>
      fetchHostEntries({ path: parent, dirsOnly: true, prefix, showHidden }, signal),
    enabled: completionEnabled,
    retry: false,
  });
  const entries = completionEnabled ? (suggestions.data?.entries ?? []) : [];
  const selected = entries[highlight];
  useLayoutEffect(() => {
    const nav = crumbs.current;
    const leading = ancestors.current;
    const trailing = current.current;
    if (editing || !nav || !leading || !trailing) return;
    // Measure complete segments, even when they are out of layout behind the menu.
    const measure = () =>
      setCollapsed(leading.offsetWidth + trailing.scrollWidth > nav.clientWidth);
    measure();
    if (typeof ResizeObserver === 'undefined') return;
    const observer = new ResizeObserver(measure);
    for (const element of [nav, leading, trailing]) observer.observe(element);
    return () => observer.disconnect();
  }, [editing]);
  useEffect(() => {
    if (selected)
      document.getElementById(`${listId}-${highlight}`)?.scrollIntoView?.({ block: 'nearest' });
  }, [listId, highlight, selected]);

  function edit(value: string) {
    setDraft(value);
    setHighlight(-1);
    setSuppressed(false);
  }

  function submit(value: string) {
    setSuppressed(true);
    onSubmit(value);
  }

  const parts = path.split('/').filter(Boolean);
  const parents = ['/', ...parts.slice(0, -1)].map((name, index) => ({
    name,
    destination: index ? `/${parts.slice(0, index).join('/')}` : '/',
  }));
  return editing ? (
    <div className="sf-path-editor">
      <Input
        size="small"
        autoFocus
        role="combobox"
        aria-label={labels.input}
        value={draft}
        aria-expanded={entries.length > 0}
        aria-autocomplete="list"
        aria-controls={listId}
        aria-activedescendant={selected ? `${listId}-${highlight}` : undefined}
        onFocus={(event) => event.target.select()}
        onChange={(event) => edit(event.target.value)}
        onKeyDown={(event) => {
          if (event.nativeEvent.isComposing) return;
          const { key } = event;
          if (key === 'Escape') {
            event.stopPropagation();
            onCancel();
          } else if (key === 'Enter') {
            event.preventDefault();
            submit(selected?.abs_path ?? draft);
          } else if (entries.length && (key === 'ArrowDown' || key === 'ArrowUp')) {
            event.preventDefault();
            setHighlight((old) =>
              old < 0
                ? key === 'ArrowDown'
                  ? 0
                  : entries.length - 1
                : (old + (key === 'ArrowDown' ? 1 : entries.length - 1)) % entries.length,
            );
          } else if (entries.length && key === 'Tab' && !event.shiftKey) {
            event.preventDefault();
            const match = selected ?? entries[0];
            if (match) edit(match.abs_path === '/' ? '/' : `${match.abs_path}/`);
          }
        }}
      />
      {entries.length > 0 && (
        <div role="listbox" id={listId} aria-label={labels.completions} className="sf-path-matches">
          {entries.map((entry, index) => (
            <button
              type="button"
              role="option"
              aria-selected={highlight === index}
              tabIndex={-1}
              id={`${listId}-${index}`}
              key={entry.path}
              title={entry.abs_path}
              onMouseDown={(event) => event.preventDefault()}
              onClick={() => submit(entry.abs_path)}
            >
              {entry.name}
            </button>
          ))}
        </div>
      )}
    </div>
  ) : (
    <div className="sf-path-bar">
      <nav ref={crumbs} className="sf-path-crumbs" aria-label={labels.breadcrumbs}>
        {parts.length > 0 && (
          <>
            <span className="sf-path-ancestors" ref={ancestors} data-collapsed={collapsed}>
              {parents.map(({ name, destination }) => (
                <button
                  type="button"
                  key={destination}
                  title={destination}
                  onClick={() => onNavigate(destination)}
                >
                  {destination !== '/' && (
                    <span className="sf-path-separator" aria-hidden="true">
                      ›
                    </span>
                  )}
                  {name}
                </button>
              ))}
            </span>
            {collapsed && (
              <Dropdown
                trigger={['click']}
                menu={{
                  style: { maxHeight: 'min(260px, 45vh)', overflowY: 'auto' },
                  items: parents.map(({ name, destination }) => ({
                    key: destination,
                    label: name,
                    title: destination,
                    onClick: () => onNavigate(destination),
                  })),
                }}
              >
                <button type="button" aria-label={labels.ancestors} title={labels.ancestors}>
                  {labels.overflow}
                </button>
              </Dropdown>
            )}
          </>
        )}
        <button
          type="button"
          className="sf-path-current"
          title={path}
          aria-current="location"
          onClick={() => onNavigate(path)}
        >
          <span className="sf-path-current-label" ref={current}>
            {parts.length > 0 && (
              <span className="sf-path-separator" aria-hidden="true">
                ›
              </span>
            )}
            {parts.at(-1) ?? '/'}
          </span>
        </button>
      </nav>
      <IconButton
        label={labels.edit}
        icon={<EditOutlined />}
        onClick={() => {
          edit(path);
          onEdit();
        }}
      />
    </div>
  );
}
