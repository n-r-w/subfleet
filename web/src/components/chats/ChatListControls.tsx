import { FolderAddOutlined } from '@ant-design/icons';
import { useQuery } from '@tanstack/react-query';
import { Button, Input } from 'antd';
import { type ReactNode, useState } from 'react';
import { listAllWorktrees } from '../../api/client';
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

/** Values shared by checkout choices and task filtering. */
const ALL_CHECKOUTS = '';
const MAIN_CHECKOUT = 'main';

/** Toolbar action for explicit project registration. */
const ADD_PROJECT = 'Add project';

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
  onOpenAddProject,
}: {
  /** Sidebar state and filter operations. */
  chatList: ReturnType<typeof useChatList>;
  /** Existing chat launcher. */
  launch: ReactNode;
  /** Opens the folder registration dialog. */
  onOpenAddProject?: () => void;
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
  const checkouts = useQuery({
    queryKey: ['allWorktrees'],
    queryFn: ({ signal }) => listAllWorktrees(signal),
    enabled: expanded && !archived,
  });
  const projects = new Map(first?.projects.map((project) => [project.key, project.name]));
  const checkoutChoices = (checkouts.data ?? [])
    .filter((tree) => !filters.project || tree.project_key === filters.project)
    .map((tree) => ({
      value: tree.id,
      label: [
        tree.branch ?? abbreviateHomePath(tree.path, homePath),
        !filters.project ? projects.get(tree.project_key) : undefined,
      ]
        .filter(Boolean)
        .join(' · '),
    }));
  // A checkout removed in another tab must not expose its opaque ID in the filter.
  if (
    filters.checkout &&
    filters.checkout !== MAIN_CHECKOUT &&
    !checkoutChoices.some((choice) => choice.value === filters.checkout)
  )
    checkoutChoices.push({
      value: filters.checkout,
      label: checkouts.isPending ? 'Selected checkout' : 'Unavailable checkout',
    });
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
        {!archived && onOpenAddProject && (
          <IconButton label={ADD_PROJECT} icon={<FolderAddOutlined />} onClick={onOpenAddProject} />
        )}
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
            onChange={(value) => {
              const selectedCheckout = checkouts.data?.find((tree) => tree.id === filters.checkout);
              const checkout =
                !value ||
                filters.checkout === MAIN_CHECKOUT ||
                selectedCheckout?.project_key === value
                  ? filters.checkout
                  : undefined;
              setFilters({ ...filters, project: value || undefined, checkout });
            }}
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
          <SearchSelect
            size="small"
            aria-label="Checkout"
            searchPlaceholder="Filter checkouts"
            listHeight={240}
            value={filters.checkout ?? ALL_CHECKOUTS}
            onChange={(value) => setFilters({ ...filters, checkout: value || undefined })}
            options={[
              { value: ALL_CHECKOUTS, label: 'All checkouts' },
              { value: MAIN_CHECKOUT, label: 'Main checkout only' },
              ...checkoutChoices,
            ]}
          />
          {checkouts.error && (
            <small role="alert">
              {checkouts.error.message}{' '}
              <Button size="small" type="text" onClick={() => checkouts.refetch()}>
                Retry
              </Button>
            </small>
          )}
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
