import { CloseOutlined, DownOutlined, SettingOutlined } from '@ant-design/icons';
import { Button, Popover } from 'antd';
import { useEffect, useRef, useState } from 'react';
import {
  ALL_PROJECT_GROUPS_LABEL,
  type ProjectGroupsScope,
  UNGROUPED_PROJECT_GROUP_LABEL,
  UNGROUPED_PROJECT_GROUP_TOKEN,
} from '../../state/useProjectGroups';
import { ReadStatus } from '../ui/ReadIssue';
import { usePopconfirmEscape } from '../ui/usePopconfirmEscape';
import { IconButton } from '../ui/ViewHeader';
import './project-groups.css';

/** Responsive rendering tiers driven by TopBar's single width owner. */
export type ProjectGroupSwitcherMode = 'full' | 'no-reset' | 'icon';

/** Stable UI copy and accessible labels for the TopBar project groups switcher. */
const DIALOG_LABEL = 'Project groups';
const CLEAR_SCOPE_LABEL = 'Show all project groups';
const SEARCH_PLACEHOLDER = 'Filter groups…';
const SEARCH_ARIA_LABEL = 'Filter groups';
const ONLY_LABEL = 'Only';
const MANAGE_GROUPS_LABEL = 'Manage groups…';
const RESET_LABEL = 'Reset';
const LOADING_LABEL = 'Loading project groups…';
const EMPTY_CATALOG_LABEL = 'No project groups yet';
const NO_MATCHES_LABEL = 'No matching groups';
const RETRY_LABEL = 'Retry';

/** Formats the full accessible summary for the project groups trigger. */
function formatFullSummary(scopeLabel: string) {
  return `${DIALOG_LABEL}: ${scopeLabel}`;
}

/** Formats the accessible label for isolating a single group row. */
function formatOnlyAriaLabel(name: string) {
  return `${ONLY_LABEL} ${name}`;
}

/** Formats the tooltip title for isolating a single group row. */
function formatShowOnlyTitle(name: string) {
  return `Show only ${name}`;
}

/** Layers glyph representing project groups across TopBar and Settings. */
export function ProjectGroupsIcon({
  size = 14,
}: {
  /** Square icon dimension in pixels. */
  size?: number;
}) {
  return (
    <svg
      aria-hidden="true"
      width={size}
      height={size}
      viewBox="0 0 16 16"
      fill="none"
      stroke="currentColor"
      strokeWidth="1.4"
      strokeLinecap="round"
      strokeLinejoin="round"
    >
      <path d="M8 2.2 14 5.4 8 8.6 2 5.4 8 2.2Z" />
      <path d="m2 8.2 6 3.2 6-3.2" />
      <path d="m2 11 6 3.2 6-3.2" />
    </svg>
  );
}

/** Props for the global TopBar project-groups multi-select switcher. */
interface ProjectGroupSwitcherProps {
  /** Shared browser-local group scope state and catalog projection. */
  scope: ProjectGroupsScope;
  /** Width-budgeted presentation mode owned by TopBar. */
  mode: ProjectGroupSwitcherMode;
  /** Opens global Settings directly on the Project groups tab. */
  onManageGroups: () => void;
}

/** Multi-select global project-groups switcher mounted in TopBar. */
export function ProjectGroupSwitcher({ scope, mode, onManageGroups }: ProjectGroupSwitcherProps) {
  const [open, setOpen] = useState(false);
  const [query, setQuery] = useState('');
  const triggerRef = useRef<HTMLButtonElement>(null);
  const searchRef = useRef<HTMLInputElement>(null);

  function closePopover(restoreFocus: boolean) {
    setOpen(false);
    setQuery('');
    if (restoreFocus) {
      triggerRef.current?.focus();
    }
  }

  function handleOpenChange(next: boolean) {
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

  const { catalog } = scope;
  const groups = catalog.groups;
  const totalProjects = catalog.totalProjectCount;
  const ungroupedCount = catalog.ungroupedCount;
  const normalizedQuery = query.trim().toLowerCase();
  const showAllRow =
    !normalizedQuery || ALL_PROJECT_GROUPS_LABEL.toLowerCase().includes(normalizedQuery);
  const filteredGroups = groups.filter(
    (group) => !normalizedQuery || group.name.toLowerCase().includes(normalizedQuery),
  );
  const ungroupedSelected = scope.selected.includes(UNGROUPED_PROJECT_GROUP_TOKEN);
  const ungroupedAvailable = ungroupedCount > 0 || ungroupedSelected;
  const showUngrouped =
    ungroupedAvailable &&
    (!normalizedQuery || UNGROUPED_PROJECT_GROUP_LABEL.toLowerCase().includes(normalizedQuery));
  const noCatalogGroups = !normalizedQuery && groups.length === 0 && !ungroupedAvailable;
  const noSearchMatches =
    Boolean(normalizedQuery) && !showAllRow && filteredGroups.length === 0 && !showUngrouped;

  const fullSummary = formatFullSummary(scope.fullScopeLabel);
  const isIconMode = mode === 'icon';

  function renderOptionRow({
    token,
    label,
    count,
    muted = false,
  }: {
    token: string;
    label: string;
    count: number;
    muted?: boolean;
  }) {
    const checked = scope.selected.includes(token);
    return (
      <div key={token} className="sf-group-opt" data-selected={checked || undefined}>
        <label className="sf-group-opt-check">
          <input type="checkbox" checked={checked} onChange={() => scope.toggle(token)} />
          <span
            className={muted ? 'sf-group-opt-label sf-group-opt-label-muted' : 'sf-group-opt-label'}
            title={muted ? undefined : label}
          >
            {label}
          </span>
        </label>
        <span className="sf-group-opt-count">{count}</span>
        <button
          type="button"
          className="sf-group-only"
          aria-label={formatOnlyAriaLabel(label)}
          title={formatShowOnlyTitle(label)}
          onClick={() => {
            scope.selectOnly(token);
            closePopover(true);
          }}
        >
          {ONLY_LABEL}
        </button>
      </div>
    );
  }

  const popoverContent = open ? (
    <div className="sf-group-popover" role="dialog" aria-label={DIALOG_LABEL}>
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
        <div className="sf-group-pop-status">
          {catalog.error ? (
            <span role="alert">{catalog.error.message}</span>
          ) : (
            <ReadStatus stale={!!catalog.groups.length} />
          )}
          <Button size="small" onClick={() => void catalog.refetch()}>
            {RETRY_LABEL}
          </Button>
        </div>
      ) : (
        <div className="sf-group-pop-list">
          {showAllRow && (
            <>
              <button
                type="button"
                className="sf-group-opt sf-group-opt-all"
                data-selected={!scope.active || undefined}
                onClick={() => {
                  scope.reset();
                  closePopover(true);
                }}
              >
                <span className="sf-group-opt-check-mark" aria-hidden="true">
                  {scope.active ? '' : '✓'}
                </span>
                <span className="sf-group-opt-label">
                  <strong>{ALL_PROJECT_GROUPS_LABEL}</strong>
                </span>
                <span className="sf-group-opt-count">{totalProjects}</span>
              </button>
              {(filteredGroups.length > 0 || showUngrouped || noCatalogGroups) && (
                <div className="sf-group-pop-divider" />
              )}
            </>
          )}
          {noCatalogGroups && <div className="sf-group-pop-status">{EMPTY_CATALOG_LABEL}</div>}
          {filteredGroups.map((group) =>
            renderOptionRow({
              token: group.id,
              label: group.name,
              count: group.project_count,
            }),
          )}
          {showUngrouped && (
            <>
              {filteredGroups.length > 0 && <div className="sf-group-pop-divider" />}
              {renderOptionRow({
                token: UNGROUPED_PROJECT_GROUP_TOKEN,
                label: UNGROUPED_PROJECT_GROUP_LABEL,
                count: ungroupedCount,
                muted: true,
              })}
            </>
          )}
          {noSearchMatches && <div className="sf-group-pop-status">{NO_MATCHES_LABEL}</div>}
        </div>
      )}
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
          <span className="sf-link-text">{MANAGE_GROUPS_LABEL}</span>
        </button>
        {scope.active && (
          <button
            type="button"
            className="sf-group-pop-link"
            onClick={() => {
              scope.reset();
              closePopover(true);
            }}
          >
            <span className="sf-link-text">{RESET_LABEL}</span>
          </button>
        )}
      </div>
    </div>
  ) : null;

  return (
    <div className="sf-group-switcher" data-mode={mode}>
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
        <button
          ref={triggerRef}
          type="button"
          className={
            isIconMode
              ? 'sf-icon-btn sf-group-switcher-trigger sf-group-switcher-icon-only'
              : 'sf-group-switcher-trigger'
          }
          data-filtered={scope.active || undefined}
          aria-haspopup="dialog"
          aria-expanded={open}
          aria-label={fullSummary}
          title={fullSummary}
          // AntD Popover skips click binding while content is omitted in the closed state.
          onClick={() => {
            if (!open) handleOpenChange(true);
          }}
        >
          <span className="sf-group-switcher-icon">
            <ProjectGroupsIcon size={isIconMode ? 15 : 14} />
          </span>
          {!isIconMode && (
            <>
              <span className="sf-group-switcher-label">{scope.scopeLabel}</span>
              <span className="sf-group-switcher-caret" aria-hidden="true">
                <DownOutlined style={{ fontSize: 9 }} />
              </span>
            </>
          )}
          {isIconMode && scope.active && (
            <b className="sf-group-switcher-badge" aria-hidden="true">
              {scope.selected.length}
            </b>
          )}
        </button>
      </Popover>
      {mode === 'full' && scope.active && (
        <IconButton
          className="sf-group-switcher-reset"
          icon={<CloseOutlined />}
          label={CLEAR_SCOPE_LABEL}
          title={CLEAR_SCOPE_LABEL}
          onClick={scope.reset}
        />
      )}
    </div>
  );
}
