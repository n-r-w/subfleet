import { SearchOutlined } from '@ant-design/icons';
import { Input, type InputRef, Select, type SelectProps } from 'antd';
import { useEffect, useMemo, useRef, useState } from 'react';

export interface SearchSelectOption {
  value: string;
  label: string;
}

export type SearchSelectProps = Omit<
  SelectProps<string, SearchSelectOption>,
  'showSearch' | 'popupRender' | 'options'
> & {
  options: SearchSelectOption[];
  searchPlaceholder?: string;
};

export function SearchSelect({
  options,
  searchPlaceholder = 'Search…',
  onOpenChange,
  onChange,
  open: controlledOpen,
  ...rest
}: SearchSelectProps) {
  const [uncontrolledOpen, setUncontrolledOpen] = useState(false);
  const open = controlledOpen ?? uncontrolledOpen;
  const [query, setQuery] = useState('');
  const searchRef = useRef<InputRef>(null);

  const filtered = useMemo(() => {
    const term = query.trim().toLowerCase();
    if (!term) return options;
    return options.filter((opt) => opt.label.toLowerCase().includes(term));
  }, [options, query]);

  useEffect(() => {
    if (!open) {
      setQuery('');
      return;
    }
    const frame = requestAnimationFrame(() => {
      searchRef.current?.focus({ preventScroll: true });
    });
    return () => cancelAnimationFrame(frame);
  }, [open]);

  const handleOpenChange = (next: boolean) => {
    if (controlledOpen === undefined) setUncontrolledOpen(next);
    onOpenChange?.(next);
  };

  return (
    <Select<string, SearchSelectOption>
      {...rest}
      open={open}
      options={filtered}
      onOpenChange={handleOpenChange}
      onChange={(value, option) => {
        setQuery('');
        onChange?.(value, option);
      }}
      popupRender={(menu) => (
        <div className="sf-select-popup">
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
              onChange={(event) => setQuery(event.target.value)}
              onKeyDown={(event) => {
                if (event.key === 'Escape') {
                  event.stopPropagation();
                  handleOpenChange(false);
                }
              }}
            />
          </div>
          {menu}
        </div>
      )}
    />
  );
}
