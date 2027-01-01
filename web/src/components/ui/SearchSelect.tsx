import { CheckOutlined, SearchOutlined } from '@ant-design/icons';
import { Input, type InputRef, Select, type SelectProps } from 'antd';
import {
  type ComponentRef,
  Fragment,
  type KeyboardEvent,
  type ReactNode,
  useEffect,
  useMemo,
  useRef,
  useState,
} from 'react';
import { Chevron } from './Disclosure';
import { pickerAlign } from './popupAlign';

/** Searchable row with an optional heading for consecutive options in the same group. */
export interface SearchSelectOption {
  /** Submitted choice. */
  value: string;
  /** Visible and searchable name. */
  label: string;
  /** Optional alternate searchable text matching additional option details. */
  searchText?: string;
  /** Heading shown before the first matching row in a group. */
  group?: string;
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

function SelectChevron({ open }: { open: boolean }) {
  return (
    <span className="sf-select-chevron" data-open={open} aria-hidden="true">
      <Chevron />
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
  const selectRef = useRef<ComponentRef<typeof Select>>(null);
  const searchRef = useRef<InputRef>(null);
  const listRef = useRef<HTMLDivElement>(null);

  const filtered = useMemo(() => {
    if (!searchable) return options;
    const term = query.trim().toLowerCase();
    if (!term) return options;
    return options.filter((opt) => (opt.searchText ?? opt.label).toLowerCase().includes(term));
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
    const active = listRef.current?.querySelectorAll('[role="option"]').item(highlighted);
    active?.scrollIntoView?.({ block: 'nearest' });
  }, [open, highlighted]);

  const restoreFocus = () => {
    selectRef.current?.focus();
  };

  const choose = (opt: SearchSelectOption) => {
    setQuery('');
    setOpen(false);
    onChange?.(opt.value, opt);
    // The portaled search may still be mounted during its closing animation.
    restoreFocus();
  };

  const handleKeyDown = (event: KeyboardEvent) => {
    if (!open) return;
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
    } else if (event.key === 'Tab' && !event.shiftKey) {
      const target = filtered[highlighted];
      if (target) {
        event.preventDefault();
        event.stopPropagation();
        choose(target);
      } else {
        setOpen(false);
      }
    } else if (event.key === 'Escape') {
      event.preventDefault();
      event.stopPropagation();
      setOpen(false);
      restoreFocus();
    }
  };

  return (
    <Select<string, SearchSelectOption>
      popupAlign={pickerAlign}
      {...rest}
      ref={selectRef}
      // Pass null instead of undefined when empty so rc-select stays controlled and clears immediately.
      value={(value ?? null) as unknown as string}
      open={open}
      options={options}
      suffix={<SelectChevron open={open} />}
      onOpenChange={setOpen}
      onKeyDown={(event) => {
        rest.onKeyDown?.(event);
        handleKeyDown(event);
      }}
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
                  <Fragment key={opt.value}>
                    {opt.group && opt.group !== filtered[idx - 1]?.group && (
                      <div role="presentation" className="sf-picker-group">
                        {opt.group}
                      </div>
                    )}
                    <button
                      type="button"
                      role="option"
                      tabIndex={-1}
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
                  </Fragment>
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
