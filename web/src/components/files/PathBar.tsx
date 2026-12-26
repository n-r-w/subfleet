import { EditOutlined } from '@ant-design/icons';
import { useQuery } from '@tanstack/react-query';
import { Input } from 'antd';
import { useEffect, useId, useLayoutEffect, useRef, useState } from 'react';
import { fetchHostEntries } from '../../api/client';
import { IconButton } from '../ui/ViewHeader';
import { useFileFilter } from './FileRows';

/** Labels for breadcrumb navigation and its editable form. */
const labels = {
  breadcrumbs: 'Folder path',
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
  onNavigate,
  onSubmit,
}: {
  /** Currently resolved absolute folder. */
  path: string;
  /** Whether completion includes hidden directories. */
  showHidden: boolean;
  onNavigate: (path: string) => void;
  onSubmit: (path: string) => Promise<boolean>;
}) {
  const [editing, setEditing] = useState(false);
  const [draft, setDraft] = useState(path);
  const [highlight, setHighlight] = useState(-1);
  const [suppressed, setSuppressed] = useState(false);
  const listId = useId();
  const crumbs = useRef<HTMLDivElement>(null);
  const filtered = useFileFilter(editing ? draft : '');
  const last = filtered.lastIndexOf('/');
  const parent = last === -1 ? '~' : filtered.slice(0, last) || '/';
  const prefix = filtered === '~' ? '' : filtered.slice(last + 1);
  const eligible = filtered.startsWith('/') || filtered.startsWith('~/') || filtered === '~';
  const suggestions = useQuery({
    queryKey: ['hostPathCompletion', parent, prefix, showHidden],
    queryFn: ({ signal }) =>
      fetchHostEntries({ path: parent, dirsOnly: true, prefix, showHidden }, signal),
    enabled: editing && eligible && !suppressed && draft === filtered,
    retry: false,
  });
  const entries =
    editing && eligible && !suppressed && draft === filtered
      ? (suggestions.data?.entries ?? [])
      : [];
  const selected = entries[highlight];
  useLayoutEffect(() => {
    const toolbar = crumbs.current;
    if (!editing && toolbar?.lastElementChild?.getAttribute('title') === path)
      toolbar.scrollLeft = toolbar.scrollWidth;
  }, [path, editing]);
  useEffect(() => {
    if (selected)
      document.getElementById(`${listId}-${highlight}`)?.scrollIntoView?.({ block: 'nearest' });
  }, [listId, highlight, selected]);

  function edit(value: string) {
    setDraft(value);
    setHighlight(-1);
    setSuppressed(false);
  }

  async function submit(value: string) {
    setSuppressed(true);
    if (await onSubmit(value)) setEditing(false);
  }

  const parts = path.split('/').filter(Boolean);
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
            setEditing(false);
          } else if (key === 'Enter') {
            event.preventDefault();
            void submit(selected?.abs_path ?? draft);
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
              onClick={() => void submit(entry.abs_path)}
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
        {['/', ...parts].map((part, index) => {
          const destination = index ? `/${parts.slice(0, index).join('/')}` : '/';
          return (
            <button
              type="button"
              key={destination}
              title={destination}
              aria-current={destination === path ? 'location' : undefined}
              onClick={() => onNavigate(destination)}
            >
              {index > 0 && (
                <span className="sf-path-separator" aria-hidden="true">
                  ›
                </span>
              )}
              {part}
            </button>
          );
        })}
      </nav>
      <IconButton
        label={labels.edit}
        icon={<EditOutlined />}
        onClick={() => {
          edit(path);
          setEditing(true);
        }}
      />
    </div>
  );
}
