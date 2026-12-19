import { CheckOutlined, SearchOutlined } from '@ant-design/icons';
import { Input, type InputRef, Select, type SelectProps } from 'antd';
import { type KeyboardEvent, type ReactNode, useEffect, useMemo, useRef, useState } from 'react';

export interface SearchSelectOption {
  value: string;
  label: string;
}

export type SearchSelectProps = Omit<
  SelectProps<string, SearchSelectOption>,
  'showSearch' | 'popupRender' | 'options' | 'optionRender'
> & {
  options: SearchSelectOption[];
  searchable?: boolean;
  searchPlaceholder?: string;
  renderOption?: (option: SearchSelectOption) => ReactNode;
};

function Chevron({ open }: { open: boolean }) {
  return (
    <span className="sf-select-chevron" data-open={open} aria-hidden="true">
      <svg
        aria-hidden="true"
        width="12"
        height="12"
        viewBox="0 0 12 12"
        fill="none"
        stroke="currentColor"
        strokeWidth="1.6"
        strokeLinecap="round"
        strokeLinejoin="round"
      >
        <path d="M3 4.5l3 3 3-3" />
      </svg>
    </span>
  );
}

export function SearchSelect({
  options,
  searchable = true,
  searchPlaceholder = 'Search…',
  renderOption,
  listHeight = 240,
  value,
  onOpenChange,
  onChange,
  open: controlledOpen,
  ...rest
}: SearchSelectProps) {
  const [uncontrolledOpen, setUncontrolledOpen] = useState(false);
  const open = controlledOpen ?? uncontrolledOpen;
  const [query, setQuery] = useState('');
  const [highlighted, setHighlighted] = useState(0);
  const searchRef = useRef<InputRef>(null);
  const listRef = useRef<HTMLDivElement>(null);

  const filtered = useMemo(() => {
    if (!searchable) return options;
    const term = query.trim().toLowerCase();
    if (!term) return options;
    return options.filter((opt) => opt.label.toLowerCase().includes(term));
  }, [options, query, searchable]);

  const setOpen = (next: boolean) => {
    if (next) {
      setQuery('');
      setHighlighted(
        Math.max(
          options.findIndex((opt) => opt.value === value),
          0,
        ),
      );
    }
    if (controlledOpen === undefined) setUncontrolledOpen(next);
    onOpenChange?.(next);
  };

  useEffect(() => {
    if (!open) {
      setQuery('');
      return;
    }
    const frame = requestAnimationFrame(() => {
      if (searchable) searchRef.current?.focus({ preventScroll: true });
      else listRef.current?.focus({ preventScroll: true });
    });
    return () => cancelAnimationFrame(frame);
  }, [open, searchable]);

  useEffect(() => {
    if (!open) return;
    const active = listRef.current?.children.item(highlighted) as HTMLElement | null;
    active?.scrollIntoView?.({ block: 'nearest' });
  }, [open, highlighted]);

  const choose = (opt: SearchSelectOption) => {
    setQuery('');
    setOpen(false);
    onChange?.(opt.value, opt);
  };

  const handleKeyDown = (event: KeyboardEvent) => {
    if (event.key === 'ArrowDown') {
      event.preventDefault();
      event.stopPropagation();
      if (filtered.length) setHighlighted((prev) => (prev + 1) % filtered.length);
    } else if (event.key === 'ArrowUp') {
      event.preventDefault();
      event.stopPropagation();
      if (filtered.length) setHighlighted((prev) => (prev - 1 + filtered.length) % filtered.length);
    } else if (event.key === 'Enter') {
      event.preventDefault();
      event.stopPropagation();
      const target = filtered[highlighted];
      if (target) choose(target);
    } else if (event.key === 'Escape') {
      event.preventDefault();
      event.stopPropagation();
      setOpen(false);
    }
  };

  return (
    <Select<string, SearchSelectOption>
      {...rest}
      value={value}
      open={open}
      options={options}
      suffixIcon={<Chevron open={open} />}
      onOpenChange={setOpen}
      onChange={(next, option) => {
        setQuery('');
        onChange?.(next, option);
      }}
      popupRender={() => (
        <div className="sf-select-popup">
          {searchable && (
            <div className="sf-select-search">
              <Input
                ref={searchRef}
                size="small"
                allowClear
                prefix={<SearchOutlined aria-hidden="true" />}
                placeholder={searchPlaceholder}
                aria-label={searchPlaceholder}
                value={query}
                onMouseDown={(event) => event.stopPropagation()}
                onChange={(event) => {
                  setQuery(event.target.value);
                  setHighlighted(0);
                }}
                onKeyDown={handleKeyDown}
              />
            </div>
          )}
          <div
            ref={listRef}
            className="sf-select-list"
            role="listbox"
            tabIndex={searchable ? undefined : -1}
            style={{ maxHeight: listHeight }}
            onKeyDown={searchable ? undefined : handleKeyDown}
          >
            {filtered.length ? (
              filtered.map((opt, idx) => {
                const selected = opt.value === value;
                return (
                  <button
                    key={opt.value}
                    type="button"
                    role="option"
                    aria-selected={selected}
                    className="sf-select-option"
                    data-selected={selected}
                    data-highlighted={idx === highlighted}
                    onMouseDown={(event) => event.preventDefault()}
                    onMouseEnter={() => setHighlighted(idx)}
                    onClick={() => choose(opt)}
                  >
                    <span className="ant-select-item-option-content">
                      {renderOption ? renderOption(opt) : opt.label}
                    </span>
                    {selected && <CheckOutlined className="sf-select-check" aria-hidden="true" />}
                  </button>
                );
              })
            ) : (
              <div className="sf-select-empty">No matches</div>
            )}
          </div>
        </div>
      )}
    />
  );
}
