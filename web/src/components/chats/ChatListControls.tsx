import { ArrowLeftOutlined, FolderAddOutlined } from '@ant-design/icons';
import { Input } from 'antd';
import type { TaskSearchMode } from '../../api/types';
import { SearchSelect } from '../ui/SearchSelect';
import { IconButton, ViewHeader } from '../ui/ViewHeader';
import { WorkStageIcon } from '../workstages/WorkStageIcon';
import { NO_STAGE_LABEL, UNSTAGED_STAGE_TOKEN } from '../workstages/workStageMeta';
import { StagesAndFoldingPopover } from './StagesAndFoldingPopover';
import {
  createdTaskSort,
  latestChatSort,
  projectNameSort,
  stageTaskSort,
  type useChatList,
} from './useChatList';
import './sidebar-controls.css';

// Archive navigation returns to the active chat list, not the current chat.
const ARCHIVE_TITLE = 'Archive';
const BACK_TO_CHATS_LABEL = 'Back to chats';

/** Toolbar action for explicit project registration. */
const ADD_PROJECT = 'Add project';

/** Active sidebar search mode selector options and mode-specific placeholders. */
const SEARCH_MODE_LABEL = 'Search mode';
const SEARCH_MODE_OPTIONS: readonly { value: TaskSearchMode; label: string }[] = [
  { value: 'all', label: 'All' },
  { value: 'projects', label: 'Projects' },
  { value: 'chats', label: 'Chats' },
];
const SEARCH_PLACEHOLDERS: Record<TaskSearchMode, string> = {
  all: 'Projects & chats',
  projects: 'Search projects',
  chats: 'Search chats',
};
const ARCHIVE_SEARCH_PLACEHOLDER = 'Search archive';

/** Active stage chip strip accessibility and clear labels. */
const ACTIVE_STAGES_LABEL = 'Active stage filters';
const CLEAR_STAGES_SHORT = 'Clear';

/** Project sort selector labels for the two navigation orders. */
const SORT_PROJECTS = 'Sort projects';
const PROJECT_SORT_OPTIONS = [
  { value: latestChatSort, label: 'Projects: Latest chat' },
  { value: projectNameSort, label: 'Projects: A–Z' },
];

/** Active sort labels combine the separate persisted project and chat orders. */
const ACTIVE_SORT_OPTIONS = (
  [
    { project: latestChatSort, task: stageTaskSort, label: 'Projects: Latest · by stage' },
    { project: latestChatSort, task: createdTaskSort, label: 'Projects: Latest · newest' },
    { project: projectNameSort, task: stageTaskSort, label: 'Projects: A–Z · by stage' },
    { project: projectNameSort, task: createdTaskSort, label: 'Projects: A–Z · newest' },
  ] as const
).map((option) => ({ ...option, value: `${option.project}:${option.task}` }));

// Search and filter controls for the active workspace and its read-only Archive.
export function ChatListControls({
  chatList,
  onOpenAddProject,
}: {
  /** Sidebar state and filter operations. */
  chatList: ReturnType<typeof useChatList>;
  /** Opens the folder registration dialog. */
  onOpenAddProject?: () => void;
}) {
  const {
    activeWorkspace,
    archived,
    archivedCount,
    projectSort,
    setProjectSort,
    search,
    setSearch,
    searchMode,
    setSearchMode,
    taskSort,
    setTaskSort,
    catalog,
    selectedStages,
    setSelectedStages,
    filtersOpen,
    setFiltersOpen,
    foldParked,
    setFoldParked,
  } = chatList;
  const stageById = new Map((catalog.data?.stages ?? []).map((stage) => [stage.id, stage]));
  const searchPlaceholder = archived ? ARCHIVE_SEARCH_PLACEHOLDER : SEARCH_PLACEHOLDERS[searchMode];

  return (
    <div className="sf-chat-tools">
      {archived && (
        <ViewHeader
          className="sf-archive-head"
          leading={
            <IconButton
              label={BACK_TO_CHATS_LABEL}
              icon={<ArrowLeftOutlined />}
              onClick={() => activeWorkspace()}
            />
          }
          heading={
            <>
              <strong>{ARCHIVE_TITLE}</strong> <span className="sf-count">{archivedCount}</span>
            </>
          }
        />
      )}
      <div className="sf-row">
        {archived ? (
          <Input
            size="small"
            placeholder={searchPlaceholder}
            aria-label={searchPlaceholder}
            allowClear
            value={search}
            onChange={(event) => setSearch(event.target.value)}
          />
        ) : (
          <div className="sf-search-combo">
            <select
              className="sf-search-mode"
              aria-label={SEARCH_MODE_LABEL}
              data-mode={searchMode}
              data-narrowed={searchMode !== 'all' ? 'true' : undefined}
              value={searchMode}
              onChange={(event) => setSearchMode(event.target.value as TaskSearchMode)}
            >
              {SEARCH_MODE_OPTIONS.map((option) => (
                <option key={option.value} value={option.value}>
                  {option.label}
                </option>
              ))}
            </select>
            <Input
              size="small"
              placeholder={searchPlaceholder}
              aria-label={searchPlaceholder}
              allowClear
              value={search}
              onChange={(event) => setSearch(event.target.value)}
            />
          </div>
        )}
        {!archived && onOpenAddProject && (
          <IconButton label={ADD_PROJECT} icon={<FolderAddOutlined />} onClick={onOpenAddProject} />
        )}
      </div>
      <div className="sf-row">
        <SearchSelect
          size="small"
          searchable={false}
          popupMatchSelectWidth={false}
          aria-label={SORT_PROJECTS}
          value={archived ? projectSort : `${projectSort}:${taskSort}`}
          onChange={(value) => {
            if (archived)
              setProjectSort(value === projectNameSort ? projectNameSort : latestChatSort);
            else {
              const selected = ACTIVE_SORT_OPTIONS.find((option) => option.value === value);
              if (selected) {
                setProjectSort(selected.project);
                setTaskSort(selected.task);
              }
            }
          }}
          options={archived ? PROJECT_SORT_OPTIONS : ACTIVE_SORT_OPTIONS}
        />
        {!archived && (
          <StagesAndFoldingPopover
            open={filtersOpen}
            onOpenChange={setFiltersOpen}
            catalog={catalog}
            selectedStages={selectedStages}
            onChangeStages={setSelectedStages}
            foldParked={foldParked}
            onFoldParkedChange={setFoldParked}
            search={search}
          />
        )}
      </div>
      {!archived && selectedStages.length > 0 && (
        <fieldset className="sf-stage-chips" aria-label={ACTIVE_STAGES_LABEL}>
          {selectedStages.map((stageId) => {
            const isUnstaged = stageId === UNSTAGED_STAGE_TOKEN;
            const stage = isUnstaged ? undefined : stageById.get(stageId);
            const label = isUnstaged ? NO_STAGE_LABEL : (stage?.name ?? stageId);
            return (
              <span key={stageId} className="sf-stage-chip">
                <WorkStageIcon category={stage?.category} size={12} />
                <span className="sf-stage-chip-label" title={label}>
                  {label}
                </span>
                <button
                  type="button"
                  className="sf-stage-chip-remove"
                  aria-label={`Remove ${label} stage filter`}
                  title={`Remove ${label}`}
                  onClick={() =>
                    setSelectedStages(selectedStages.filter((item) => item !== stageId))
                  }
                >
                  ×
                </button>
              </span>
            );
          })}
          <button
            type="button"
            className="sf-stage-chips-clear"
            onClick={() => setSelectedStages([])}
          >
            {CLEAR_STAGES_SHORT}
          </button>
        </fieldset>
      )}
    </div>
  );
}
