import { Button, Input } from 'antd';
import { type ReactNode, useState } from 'react';
import type { TaskFilters } from '../../api/types';
import { abbreviateHomePath } from '../../utils/format';
import { SearchSelect } from '../ui/SearchSelect';
import { IconButton, ViewHeader } from '../ui/ViewHeader';
import type { useChatList } from './useChatList';

// Archive navigation returns to the active chat list, not the current chat.
const archiveTitle = 'Archive';
const backToChatsLabel = 'Back to chats';

// Stable accessibility and tooltip labels for the filter drawer toggle.
const FILTERS_LABEL = 'Filters';
const SHOW_FILTERS_TITLE = 'Show filters';
const HIDE_FILTERS_TITLE = 'Hide filters';

// Three-bar filter icon that rotates 180 degrees when the filter drawer is expanded.
function FilterBarsIcon() {
  return (
    <svg
      className="sf-filter-icon"
      aria-hidden="true"
      width="14"
      height="14"
      viewBox="0 0 16 16"
      fill="none"
      stroke="currentColor"
      strokeWidth="1.75"
      strokeLinecap="round"
    >
      <path d="M2 4.2h12" />
      <path d="M4.2 8h7.6" />
      <path d="M6.4 11.8h3.2" />
    </svg>
  );
}

// Search and filter controls for the active workspace and its read-only Archive.
export function ChatListControls({
  chatList,
  launch,
}: {
  chatList: ReturnType<typeof useChatList>;
  launch: ReactNode;
}) {
  const {
    activeWorkspace,
    archived,
    archivedCount,
    activeFilterCount,
    first,
    filters,
    setFilters,
    homePath,
    search,
    setSearch,
  } = chatList;
  const [expanded, setExpanded] = useState(false);
  const activeSuffix = activeFilterCount ? ` (${activeFilterCount} active)` : '';
  return (
    <div className="sf-chat-tools">
      {archived && (
        <ViewHeader
          className="sf-archive-head"
          backTitle={backToChatsLabel}
          onBack={() => activeWorkspace()}
          heading={
            <>
              <strong>{archiveTitle}</strong> <span className="sf-count">{archivedCount}</span>
            </>
          }
        />
      )}
      <div className="sf-row">
        <Input
          size="small"
          placeholder={archived ? 'Search archive' : 'Search chats'}
          aria-label={archived ? 'Search archive' : 'Search chats'}
          allowClear
          value={search}
          onChange={(event) => setSearch(event.target.value)}
        />
        {!archived && launch}
      </div>
      {!archived && (
        <div className="sf-row">
          <SearchSelect
            size="small"
            searchable={false}
            popupMatchSelectWidth={false}
            aria-label="Grouping"
            value={filters.grouping}
            onChange={(grouping) =>
              setFilters({ ...filters, grouping: grouping as TaskFilters['grouping'] })
            }
            options={[
              { value: 'feed', label: 'Recent first' },
              { value: 'activity', label: 'Activity' },
              { value: 'project', label: 'Project' },
            ]}
          />
          <span className="sf-filter-btn-wrap">
            <IconButton
              aria-expanded={expanded}
              label={FILTERS_LABEL + activeSuffix}
              title={(expanded ? HIDE_FILTERS_TITLE : SHOW_FILTERS_TITLE) + activeSuffix}
              className="sf-filter-toggle"
              data-filtered={activeFilterCount > 0 ? 'true' : undefined}
              icon={<FilterBarsIcon />}
              onClick={() => setExpanded(!expanded)}
            />
            {activeFilterCount > 0 && (
              <span className="sf-filter-badge" aria-hidden="true">
                {activeFilterCount}
              </span>
            )}
          </span>
        </div>
      )}
      {!archived && expanded && (
        <div className="sf-filter-drawer">
          <SearchSelect
            size="small"
            aria-label="Project"
            placeholder="All projects"
            searchPlaceholder="Filter projects"
            allowClear
            listHeight={240}
            value={filters.project || undefined}
            onChange={(value) => setFilters({ ...filters, project: value ?? '' })}
            options={(first?.projects ?? []).map((project) => ({
              value: project.key,
              label: project.path
                ? `${project.name} · ${abbreviateHomePath(project.path, homePath)}`
                : project.name,
            }))}
            renderOption={(option) => {
              const project = first?.projects.find((item) => item.key === option.value);
              return project ? (
                <div className="sf-project-option" title={project.path || project.name}>
                  <span className="sf-project-name">{project.name}</span>
                  {project.path && (
                    <span className="sf-project-path">
                      {abbreviateHomePath(project.path, homePath)}
                    </span>
                  )}
                </div>
              ) : (
                option.label
              );
            }}
          />
          <label>
            <input
              type="checkbox"
              checked={!!filters.hide_external}
              onChange={(event) => setFilters({ ...filters, hide_external: event.target.checked })}
            />{' '}
            Hide external
          </label>
          <label>
            <input
              type="checkbox"
              checked={!!filters.active_workflow}
              onChange={(event) =>
                setFilters({ ...filters, active_workflow: event.target.checked })
              }
            />{' '}
            Active workflow only
          </label>
          <Button
            size="small"
            disabled={!activeFilterCount && !search.trim()}
            onClick={chatList.clearFilters}
          >
            Clear filters
          </Button>
        </div>
      )}
    </div>
  );
}
