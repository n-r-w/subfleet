import { Button, Input } from 'antd';
import { type ReactNode, useState } from 'react';
import type { TaskFilters } from '../api/types';
import { abbreviateHomePath } from '../utils/format';
import { SearchSelect } from './SearchSelect';
import type { useChatList } from './useChatList';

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
    first,
    filters,
    setFilters,
    homePath,
    search,
    setSearch,
  } = chatList;
  const [expanded, setExpanded] = useState(false);
  const active = [filters.project, filters.active_workflow, filters.hide_external].filter(
    Boolean,
  ).length;
  return (
    <div className="sf-chat-tools">
      {archived && (
        <div className="sf-row sf-archive-head">
          <Button size="small" type="text" onClick={() => activeWorkspace()}>
            ← Back to chats
          </Button>
          <strong>Archive</strong> <span className="sf-count">{archivedCount}</span>
        </div>
      )}
      <div className="sf-row">
        {!archived && launch}
        <Input
          size="small"
          placeholder={archived ? 'Search archive' : 'Search chats'}
          aria-label={archived ? 'Search archive' : 'Search chats'}
          allowClear
          value={search}
          onChange={(event) => setSearch(event.target.value)}
        />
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
          <Button
            size="small"
            aria-expanded={expanded}
            className={active ? 'sf-toggle-active' : undefined}
            onClick={() => setExpanded(!expanded)}
          >
            Filters{active ? ` · ${active}` : ''}
          </Button>
        </div>
      )}
      {!archived && expanded && (
        <>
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
          <Button size="small" disabled={!active && !search.trim()} onClick={chatList.clearFilters}>
            Clear filters
          </Button>
        </>
      )}
    </div>
  );
}
