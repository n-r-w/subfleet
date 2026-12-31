import { DownOutlined, SettingOutlined } from '@ant-design/icons';
import { Button, Popover } from 'antd';
import { type KeyboardEvent, useEffect, useMemo, useRef, useState } from 'react';
import {
  normalizeProjectGroupTokens,
  UNGROUPED_PROJECT_GROUP_TOKEN,
  useProjectGroups,
} from '../../state/useProjectGroups';
import { usePopconfirmEscape } from '../ui/usePopconfirmEscape';
import './project-groups.css';
import './project-group-picker.css';

/** Stable UI copy for the reusable project group tag picker. */
const PLACEHOLDER_LABEL = 'Select project groups…';
const DEFAULT_ARIA_LABEL = 'Project groups';
const SEARCH_PLACEHOLDER = 'Filter groups…';
const SEARCH_ARIA_LABEL = 'Filter groups';
const LOADING_LABEL = 'Loading project groups…';
const EMPTY_CATALOG_LABEL = 'No project groups yet';
const NO_MATCHES_LABEL = 'No matching groups';
const MANAGE_IN_SETTINGS_LABEL = 'Manage groups in Settings…';
const RETRY_LABEL = 'Retry';
const LOAD_ERROR_FALLBACK = 'Could not load project groups.';

/** Props for the reusable searchable multi-select project group tag picker. */
export interface ProjectGroupPickerProps {
  /** Selected project group IDs. */
  value: readonly string[];
  /** Called with the updated deduplicated group IDs. */
  onChange: (next: string[]) => void;
  /** Disables opening and editing while a parent form saves. */
  disabled?: boolean;
  /** Optional element ID for label association. */
  id?: string;
  /** Accessible name for the picker trigger. */
  ariaLabel?: string;
  /** Optional description element ID for assistive technology. */
  ariaDescribedBy?: string;
  /** Optional link handler opening Settings > Project groups. */
  onManageGroups?: () => void;
}

/** Reusable searchable multi-select tag picker for assigning groups to a project. */
export function ProjectGroupPicker({
  value,
  onChange,
  disabled = false,
  id,
  ariaLabel = DEFAULT_ARIA_LABEL,
  ariaDescribedBy,
  onManageGroups,
}: ProjectGroupPickerProps) {
  const [open, setOpen] = useState(false);
  const [query, setQuery] = useState('');
  const triggerRef = useRef<HTMLDivElement>(null);
  const searchRef = useRef<HTMLInputElement>(null);
  const catalog = useProjectGroups(true);
  const groups = catalog.data?.groups ?? [];

  const selectedIds = useMemo(
    () =>
      normalizeProjectGroupTokens(value).filter((token) => token !== UNGROUPED_PROJECT_GROUP_TOKEN),
    [value],
  );
  const selectedSet = useMemo(() => new Set(selectedIds), [selectedIds]);
  const groupById = useMemo(() => new Map(groups.map((group) => [group.id, group])), [groups]);

  function closePopover(restoreFocus: boolean) {
    setOpen(false);
    setQuery('');
    if (restoreFocus) {
      triggerRef.current?.focus();
    }
  }

  function handleOpenChange(next: boolean) {
    if (disabled && next) return;
    setOpen(next);
    if (!next) {
      setQuery('');
    }
  }

  usePopconfirmEscape(open, () => closePopover(true));

  useEffect(() => {
    if (open) {
      searchRef.current?.focus();
    }
  }, [open]);

  function toggleGroup(groupId: string) {
    if (disabled) return;
    const next = selectedSet.has(groupId)
      ? selectedIds.filter((item) => item !== groupId)
      : normalizeProjectGroupTokens([...selectedIds, groupId]);
    onChange(next);
  }

  function handleTriggerKeyDown(event: KeyboardEvent<HTMLDivElement>) {
    // Only open/toggle when the combobox trigger itself is focused so nested remove buttons activate natively.
    if (disabled || event.target !== event.currentTarget) return;
    if (event.key === 'Enter' || event.key === ' ' || event.key === 'ArrowDown') {
      event.preventDefault();
      handleOpenChange(!open || event.key === 'ArrowDown');
    }
  }

  const normalizedQuery = query.trim().toLowerCase();
  const filteredGroups = groups.filter(
    (group) => !normalizedQuery || group.name.toLowerCase().includes(normalizedQuery),
  );
  const selectedTags = selectedIds
    .map((groupId) => ({ id: groupId, name: groupById.get(groupId)?.name ?? groupId }))
    .sort((a, b) => a.name.localeCompare(b.name));

  const popoverContent = open ? (
    <div
      className="sf-group-popover sf-group-picker-popover"
      role="listbox"
      aria-multiselectable="true"
      aria-label={ariaLabel}
    >
      <input
        ref={searchRef}
        className="sf-group-pop-search"
        type="search"
        placeholder={SEARCH_PLACEHOLDER}
        aria-label={SEARCH_ARIA_LABEL}
        value={query}
        onChange={(event) => setQuery(event.target.value)}
      />
      {catalog.isPending ? (
        <div className="sf-group-pop-status" role="status">
          {LOADING_LABEL}
        </div>
      ) : catalog.isError ? (
        <div className="sf-group-pop-status" role="alert">
          <span>{catalog.error?.message || LOAD_ERROR_FALLBACK}</span>
          <Button size="small" onClick={() => void catalog.refetch()}>
            {RETRY_LABEL}
          </Button>
        </div>
      ) : (
        <div className="sf-group-pop-list sf-group-picker-list">
          {groups.length === 0 ? (
            <div className="sf-group-pop-status">{EMPTY_CATALOG_LABEL}</div>
          ) : filteredGroups.length === 0 ? (
            <div className="sf-group-pop-status">{NO_MATCHES_LABEL}</div>
          ) : (
            filteredGroups.map((group) => {
              const checked = selectedSet.has(group.id);
              return (
                <div key={group.id} className="sf-group-opt" data-selected={checked || undefined}>
                  <label className="sf-group-opt-check">
                    <input
                      type="checkbox"
                      checked={checked}
                      disabled={disabled}
                      onChange={() => toggleGroup(group.id)}
                    />
                    <span className="sf-group-opt-label" title={group.name}>
                      {group.name}
                    </span>
                  </label>
                </div>
              );
            })
          )}
        </div>
      )}
      {onManageGroups && (
        <div className="sf-group-pop-footer">
          <button
            type="button"
            className="sf-group-pop-link"
            onClick={() => {
              closePopover(false);
              onManageGroups();
            }}
          >
            <SettingOutlined aria-hidden="true" />
            <span className="sf-link-text">{MANAGE_IN_SETTINGS_LABEL}</span>
          </button>
        </div>
      )}
    </div>
  ) : null;

  return (
    <Popover
      fresh
      trigger="click"
      placement="bottomLeft"
      align={{ overflow: { adjustX: false, shiftX: true, adjustY: true } }}
      arrow={false}
      open={open}
      onOpenChange={handleOpenChange}
      destroyOnHidden
      classNames={{
        root: 'sf-group-popover-root',
        container: 'sf-group-popover-container',
      }}
      content={popoverContent}
    >
      <div
        ref={triggerRef}
        id={id}
        role="combobox"
        tabIndex={disabled ? -1 : 0}
        aria-label={ariaLabel}
        aria-describedby={ariaDescribedBy}
        aria-expanded={open}
        aria-haspopup="listbox"
        aria-disabled={disabled || undefined}
        className="sf-group-picker-trigger"
        onClick={() => {
          if (!disabled && !open) handleOpenChange(true);
        }}
        onKeyDown={handleTriggerKeyDown}
      >
        {selectedTags.length === 0 ? (
          <span className="sf-group-picker-placeholder">{PLACEHOLDER_LABEL}</span>
        ) : (
          selectedTags.map((tag) => (
            <span key={tag.id} className="sf-group-picker-tag">
              <span className="sf-group-picker-tag-label" title={tag.name}>
                {tag.name}
              </span>
              <button
                type="button"
                className="sf-group-picker-tag-remove"
                aria-label={`Remove ${tag.name}`}
                disabled={disabled}
                onClick={(event) => {
                  event.stopPropagation();
                  toggleGroup(tag.id);
                }}
              >
                ×
              </button>
            </span>
          ))
        )}
        <span className="sf-group-picker-caret" aria-hidden="true">
          <DownOutlined style={{ fontSize: 10 }} />
        </span>
      </div>
    </Popover>
  );
}
