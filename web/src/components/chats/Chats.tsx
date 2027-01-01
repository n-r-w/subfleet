import { ArrowRightOutlined, DatabaseOutlined, PlusOutlined } from '@ant-design/icons';
import { App as AntApp, Button, Spin } from 'antd';
import {
  type ComponentProps,
  memo,
  type ReactNode,
  useCallback,
  useEffect,
  useMemo,
  useRef,
} from 'react';
import { useLocation, useNavigate } from 'react-router';
import type { TaskCard } from '../../api/types';
import { useNavigationHistory } from '../../state/NavigationHistoryContext';
import { useManualContinuation } from '../../state/readFeedback';
import { useChatCheckout } from '../../state/useChatCheckout';
import type { useOutcomes } from '../../state/useOutcomes';
import { formatNoProjectsInScope, type ProjectGroupsScope } from '../../state/useProjectGroups';
import { taskDestination } from '../../state/useReview';
import type { LaunchPreset } from '../../state/useWorkbench';
import {
  abbreviateHomePath,
  detachedCheckoutLabel,
  stoppedLabel,
  taskCardTitle,
} from '../../utils/format';
import { formatDateTime, formatFullDateTime } from '../../utils/time';
import { REFERENCE_COPIED } from '../memory/referenceLabels';
import { ActionRow } from '../ui/ActionRow';
import { ActivityIcon } from '../ui/ActivityIcon';
import { Chevron } from '../ui/Disclosure';
import { ActiveSubagentCount, chatCallState, EntityIcon, WorktreeLabel } from '../ui/EntityIcon';
import { formatContinuationLabel, LoadMoreButton } from '../ui/LoadMoreButton';
import { ReadIssue } from '../ui/ReadIssue';
import { useCopyText } from '../ui/useCopyText';
import { IconButton } from '../ui/ViewHeader';
import { WorkflowBadge } from '../ui/WorkflowBadge';
import { WorkStageBadge } from '../workstages/WorkStageBadge';
import { WorkStageIcon } from '../workstages/WorkStageIcon';
import { ChatListControls } from './ChatListControls';
import { HighlightMatch } from './HighlightMatch';
import { ProjectLifecycleMenu, TaskLifecycleMenu } from './TaskLifecycleMenu';
import type { useChatList } from './useChatList';
import { itemHasActiveWork, type TaskLifecycle } from './useTaskLifecycle';

// Confirmation shared by both sidebar menus.
const PATH_COPIED = 'Path copied';

/** Accessible status for projects excluded from session memory. */
const NO_MEMORY = 'No memory';

/** Actions for the project section disclosure. */
const EXPAND_PROJECT = 'Expand';
const COLLAPSE_PROJECT = 'Collapse';

/** Continuation trigger identifier for the sidebar bottom Load more button. */
const BOTTOM_CONTINUATION = 'bottom';

/** Project-local parked disclosure and continuation labels. */
const PARKED_LABEL = 'Waiting & on hold';
const LOAD_MORE = 'Load more';
const CURRENT_CHAT = 'Current chat';
const ACTIVE_WORK = 'Active work';

/** Empty-state and recovery action labels for active, archive, and filtered views. */
const ARCHIVE_EMPTY_LABEL = 'Archive is empty';
const NO_CHATS_YET_LABEL = 'No chats yet';
const NO_MATCHING_ARCHIVED_LABEL = 'No matching archived items';
const NO_MATCHING_PROJECTS_LABEL = 'No matching projects';
const NO_MATCHING_CHATS_LABEL = 'No matching chats';
const CLEAR_SEARCH_LABEL = 'Clear search';
const CLEAR_FILTERS_LABEL = 'Clear filters';
const SHOW_ALL_GROUPS_LABEL = 'Show all groups';
const ADD_PROJECT_LABEL = 'Add project';
const EMPTY_ARCHIVE_LABEL = 'Empty archive';
const ARCHIVE_LABEL = 'Archive';

/** Formats the scoped empty-archive heading for the active project groups. */
function formatNoArchivedInScope(scopeLabel: string) {
  return `No archived chats in ${scopeLabel}`;
}

/** Formats the inline Archive match shortcut displayed under active search results. */
function formatArchiveMatches(count: number) {
  return `${count} ${count === 1 ? 'chat' : 'chats'} in Archive`;
}

// Renders chat metadata and a fixed creation timestamp.
function Card({
  task,
  outcome,
  highlight,
  showMatchedMainBranch,
}: {
  /** Task summary with its live checkout observation. */
  task: TaskCard;
  /** Unseen outcome, when the task has an unread change. */
  outcome?: string;
  /** Active chat-metadata search term highlighted inline when present. */
  highlight?: string;
  /** Reveals a plain highlighted branch line when a non-linked main checkout branch matches active search. */
  showMatchedMainBranch?: boolean;
}) {
  const workflow = task.workflow?.status === 'active' ? task.workflow : undefined;
  const title = taskCardTitle(task);
  const managed = task.kind === 'managed';
  const iconStatus = itemHasActiveWork(task) ? 'working' : task.status;
  const callState = chatCallState(iconStatus, task.outcome);
  const label = callState === 'stopped' ? stoppedLabel : iconStatus;
  const checkout = task.worktree?.is_linked ? task.worktree : undefined;
  const checkoutLabel = checkout?.branch ?? (checkout ? detachedCheckoutLabel : undefined);
  const titleContent = <HighlightMatch text={title.label} query={highlight} />;
  const branchContent = checkoutLabel ? (
    <HighlightMatch text={checkoutLabel} query={highlight} />
  ) : undefined;
  const queryNeedle = highlight?.trim().toLowerCase();
  const matchedMainBranch =
    showMatchedMainBranch &&
    !checkout &&
    queryNeedle &&
    task.worktree &&
    !task.worktree.is_linked &&
    task.worktree.branch?.toLowerCase().includes(queryNeedle)
      ? task.worktree.branch
      : undefined;
  return (
    <>
      <div className="sf-row">
        {managed ? (
          <EntityIcon kind="chat" callState={callState} data-state={label} title={label} />
        ) : (
          <EntityIcon kind="external" title="External session" />
        )}
        <strong title={title.label}>
          {title.untitled ? <em>{titleContent}</em> : titleContent}
        </strong>
        {outcome && (
          <span
            className="sf-chat-dot"
            role="img"
            data-state={outcome === 'Failed' ? 'failed' : 'Updated'}
            title={outcome}
            aria-label={outcome}
          />
        )}
      </div>
      {checkout && (
        <div className="sf-card-branch" title={`${checkoutLabel} · ${checkout.path}`}>
          <WorktreeLabel>
            {checkout.removed ? <del>{branchContent}</del> : branchContent}
          </WorktreeLabel>
        </div>
      )}
      {matchedMainBranch && (
        <div className="sf-card-branch" title={matchedMainBranch}>
          <HighlightMatch text={matchedMainBranch} query={highlight} />
        </div>
      )}
      {workflow && (
        <div className="sf-card-meta">
          <WorkflowBadge
            workflow={<HighlightMatch text={workflow.workflow_id} query={highlight} />}
            stage={<HighlightMatch text={workflow.stage_id} query={highlight} />}
            title={`${workflow.workflow_id} · ${workflow.stage_id} · ${workflow.status}`}
          />
        </div>
      )}
      <div className="sf-card-time">
        <span className="sf-card-time-text">
          <time dateTime={task.created_at} title={formatFullDateTime(task.created_at)}>
            {formatDateTime(task.created_at)}
          </time>
        </span>
        {(task.work_stage || task.active_count > 0) && (
          <span className="sf-card-time-signals">
            {task.work_stage && <WorkStageBadge stage={task.work_stage} />}
            {task.active_count > 0 && <ActiveSubagentCount count={task.active_count} />}
          </span>
        )}
      </div>
    </>
  );
}

/** Shares the same live checkout between the chat label and its contextual actions. */
const ChatRow = memo(function ChatRow({
  task,
  current,
  onSelect,
  outcome,
  highlight,
  showMatchedMainBranch,
  exposed,
  menu,
}: {
  /** Task summary shown in the sidebar. */
  task: TaskCard;
  /** Whether this is the current chat route. */
  current: boolean;
  /** Activates the supplied task by ID. */
  onSelect: (id: string) => void;
  /** Unseen outcome, when the task has an unread change. */
  outcome?: string;
  /** Active chat-metadata search term highlighted inline when present. */
  highlight?: string;
  /** Reveals a plain highlighted branch line when a non-linked main checkout branch matches active search. */
  showMatchedMainBranch?: boolean;
  /** Whether the sidebar is uncovered and the card may observe its checkout. */
  exposed: boolean;
  /** Neighboring contextual action handlers. */
  menu: Omit<ComponentProps<typeof TaskLifecycleMenu>, 'task'>;
}) {
  const worktree = useChatCheckout(task, exposed);
  const observed = worktree === task.worktree ? task : { ...task, worktree };
  return (
    <ActionRow className="sf-card-wrap">
      <button
        type="button"
        className="sf-card"
        data-unread={outcome ? 'true' : undefined}
        aria-current={current ? 'page' : undefined}
        onClick={() => onSelect(task.id)}
      >
        <Card
          outcome={outcome}
          task={observed}
          highlight={highlight}
          showMatchedMainBranch={showMatchedMainBranch}
        />
      </button>
      <TaskLifecycleMenu {...menu} task={observed} />
    </ActionRow>
  );
});

// Summarize hidden cards and, for collapsed projects, unread activity on later pages.
function summarizeHiddenActivity(
  items: TaskCard[],
  unseen: Map<string, string>,
  unloadedIds?: string[],
) {
  let activeCount = 0;
  let failedCount = 0;
  let unreadUpdated = false;

  // A loaded card's failed status and its unread failure count as one failure together.
  function includeOutcome(id: string, failedStatus: boolean) {
    const outcome = unseen.get(id);
    if (failedStatus || outcome === 'Failed') {
      failedCount += 1;
    } else if (outcome === 'Updated') {
      unreadUpdated = true;
    }
  }

  for (const task of items) {
    if (task.active_count > 0) {
      activeCount += task.active_count;
    } else if (task.status === 'working' || task.waiting) {
      activeCount += 1;
    }
    includeOutcome(task.id, task.status === 'failed');
  }
  for (const id of unloadedIds ?? []) includeOutcome(id, false);
  return { activeCount, failedCount, unreadUpdated };
}

/** Parked summary reports activity only while its cards are hidden. */
function ParkedToggle({
  parked,
  selected,
  unseen,
  onToggle,
}: {
  /** Disclosure state and parked tasks for this project. */
  parked: NonNullable<ReturnType<typeof useChatList>['sections'][number]['parked']>;
  /** ID of the chat currently shown in the workspace. */
  selected?: string;
  /** Unread outcome labels by task ID. */
  unseen: Map<string, string>;
  /** Expands or collapses the project's parked cards. */
  onToggle: () => void;
}) {
  const activity = parked.open ? undefined : summarizeHiddenActivity(parked.cards, unseen);
  const current = !parked.open && parked.cards.some((task) => task.id === selected);
  const outcome = activity?.failedCount
    ? 'Failed'
    : activity?.unreadUpdated
      ? 'Updated'
      : undefined;
  const cue = current ? CURRENT_CHAT : activity?.activeCount ? ACTIVE_WORK : undefined;
  return (
    <button
      type="button"
      className="sf-parked-toggle"
      aria-expanded={parked.open}
      onClick={onToggle}
    >
      <Chevron />
      <span>{PARKED_LABEL}</span>
      {parked.waiting > 0 && (
        <span
          className="sf-parked-count"
          role="img"
          aria-label={`${parked.waiting} waiting`}
          title={`${parked.waiting} waiting`}
        >
          <WorkStageIcon category="waiting" size={12} />
          {parked.waiting}
        </span>
      )}
      {parked.onHold > 0 && (
        <span
          className="sf-parked-count"
          role="img"
          aria-label={`${parked.onHold} on hold`}
          title={`${parked.onHold} on hold`}
        >
          <WorkStageIcon category="on_hold" size={12} />
          {parked.onHold}
        </span>
      )}
      {outcome && (
        <span
          className="sf-chat-dot"
          role="img"
          title={outcome}
          aria-label={outcome}
          data-state={outcome === 'Failed' ? 'failed' : outcome}
        />
      )}
      {cue && <span className="sf-parked-current" role="img" title={cue} aria-label={cue} />}
    </button>
  );
}

// Inputs for the active workspace and Archive sidebar.
interface ChatsProps {
  /** Current paginated sidebar model. */
  chatList: ReturnType<typeof useChatList>;
  /** Shared global project-group scope for scoped empty states and Archive deletion. */
  projectGroups: ProjectGroupsScope;
  /** Actions for chat lifecycle changes. */
  lifecycle: TaskLifecycle;
  /** Selected chat ID. */
  selected?: string;
  /** Whether visible cards can request checkout observations. */
  exposed?: boolean;
  /** Unread status indexed by chat ID. */
  unseen: Map<string, string>;
  /** Notifies the shell after navigating to a chat. */
  onSelect: () => void;
  /** Project currently displayed in the center. */
  selectedProject?: string;
  /** Selects a registered project to inspect in the center pane. */
  onSelectProject: (project: TaskCard['project']) => void;
  /** Opens the launcher at the project or checkout represented by a sidebar row. */
  onNewChat?: (preset: LaunchPreset) => void;
  /** Opens the explicit project-registration dialog. */
  onOpenAddProject?: () => void;
  /** Opens settings for the chosen project. */
  onOpenProjectSettings?: (project: TaskCard['project']) => void;
  /** Opens global history search scoped directly to the chosen project. */
  onSearchProject?: (project: TaskCard['project'], trigger: HTMLElement | null) => void;
  /** Outcome refresh failure, shown inside the sidebar. */
  outcomeQuery: ReturnType<typeof useOutcomes>['outcomeQuery'];
}

// Sidebar for the active workspace and Archive.
export const Chats: (props: ChatsProps) => ReactNode = memo(function Chats({
  chatList,
  projectGroups,
  lifecycle,
  selected,
  selectedProject,
  exposed = true,
  unseen,
  onSelect,
  onSelectProject,
  onNewChat,
  onOpenAddProject,
  onOpenProjectSettings,
  onSearchProject,
  outcomeQuery,
}: ChatsProps) {
  const navigate = useNavigate();
  const { search: routeSearch } = useLocation();
  const { message } = AntApp.useApp();
  const { copy, manualDialog } = useCopyText();
  const copyRef = useRef(copy);
  copyRef.current = copy;
  const copyPath = useCallback(
    async (path: string) => {
      if (await copyRef.current(path)) void message.success(PATH_COPIED);
    },
    [message],
  );
  const copyReference = useCallback(
    async (reference: string) => {
      if (await copyRef.current(reference)) void message.success(REFERENCE_COPIED);
    },
    [message],
  );
  const menu = useMemo(
    () => ({
      onCopyPath: copyPath,
      onCopyReference: copyReference,
      lifecycle,
      onNewInCheckout: onNewChat,
    }),
    [copyPath, copyReference, lifecycle, onNewChat],
  );
  const history = useNavigationHistory();
  const selectTask = useCallback(
    (taskId: string) => {
      const state = history.buildPushState();
      if (onSelect) history.stageCommand({ targetVisitId: state.nav.visitId, run: onSelect });
      void navigate(taskDestination(taskId, routeSearch), { state });
    },
    [history, navigate, routeSearch, onSelect],
  );
  const {
    list,
    filters,
    first,
    sections,
    totals,
    remainingTasks,
    listScope,
    onPointerDown,
    search,
    searchMode,
    archived,
    archivedCount,
    archiveScopeFingerprint,
    activeFilterCount,
    homePath,
  } = chatList;
  const projectHighlight =
    filters.q && (archived || searchMode !== 'chats') ? filters.q : undefined;
  const chatHighlight =
    filters.q && (archived || searchMode !== 'projects') ? filters.q : undefined;
  const showMatchedMainBranch = !archived && Boolean(filters.q) && searchMode !== 'projects';
  const hasLocalFilter = Boolean(filters.q) || activeFilterCount > 0;
  const isScopedEmptyActive =
    !archived && projectGroups.active && first?.projects.length === 0 && !first.total;
  const isScopedEmptyArchive = archived && projectGroups.active && !first?.total && !filters.q;
  const isFilteredEmpty =
    Boolean(first) &&
    !sections.length &&
    !isScopedEmptyActive &&
    !isScopedEmptyArchive &&
    ((first?.total ?? 0) > 0 || hasLocalFilter);

  function renderCard(task: TaskCard) {
    return (
      <ChatRow
        key={task.id}
        task={task}
        current={selected === task.id}
        outcome={unseen.get(task.id)}
        highlight={chatHighlight}
        showMatchedMainBranch={showMatchedMainBranch}
        exposed={exposed && !archived}
        onSelect={selectTask}
        menu={menu}
      />
    );
  }
  const continuation = useManualContinuation(listScope, Boolean(list.hasNextPage));
  const rawSource = continuation.active ?? continuation.failed?.source ?? null;
  let openParkedRemaining = 0;
  let rawSourceVisible = rawSource === BOTTOM_CONTINUATION;
  for (const { key, parked } of sections) {
    if (parked?.open && parked.remaining > 0) {
      openParkedRemaining += parked.remaining;
      if (rawSource === key) rawSourceVisible = true;
    }
  }
  // Avoid repeating a bottom Load more button when an open parked section owns all remaining rows.
  const showBottomLoadMore =
    list.hasNextPage && (openParkedRemaining === 0 || remainingTasks > openParkedRemaining);
  // Route progress and errors to the initiating trigger, falling back to bottom if its group closes.
  const routedSource = rawSource ? (rawSourceVisible ? rawSource : BOTTOM_CONTINUATION) : null;
  const activeSource = continuation.active ? routedSource : null;
  const failedSource = continuation.failed ? routedSource : null;
  const bottomError = failedSource === BOTTOM_CONTINUATION ? continuation.failed?.error : null;
  const continuationRef = useRef<HTMLDivElement>(null);
  useEffect(() => {
    if (bottomError) continuationRef.current?.scrollIntoView?.({ block: 'nearest' });
  }, [bottomError]);
  function loadNextPage(source: string) {
    if (!list.isFetching)
      void continuation.run(source, () => list.fetchNextPage({ cancelRefetch: false }));
  }
  return (
    <>
      {manualDialog}
      <ChatListControls chatList={chatList} onOpenAddProject={onOpenAddProject} />
      {outcomeQuery && <ReadIssue query={outcomeQuery} />}
      {list.error && !list.isFetchNextPageError && <ReadIssue query={list} />}
      <div className="sf-scroll" key={listScope} onPointerDown={onPointerDown}>
        {list.isLoading && <Spin />}
        {first && !sections.length && isScopedEmptyActive && (
          <div className="sf-empty-pad">
            <p>{formatNoProjectsInScope(projectGroups.scopeLabel)}</p>
            <div className="sf-empty-actions">
              <Button size="small" onClick={projectGroups.reset}>
                {SHOW_ALL_GROUPS_LABEL}
              </Button>
              {onOpenAddProject && (
                <Button size="small" onClick={onOpenAddProject}>
                  {ADD_PROJECT_LABEL}
                </Button>
              )}
            </div>
          </div>
        )}
        {first && !sections.length && isScopedEmptyArchive && (
          <div className="sf-empty-pad">
            <p>{formatNoArchivedInScope(projectGroups.scopeLabel)}</p>
            <div className="sf-empty-actions">
              <Button size="small" onClick={projectGroups.reset}>
                {SHOW_ALL_GROUPS_LABEL}
              </Button>
            </div>
          </div>
        )}
        {first && !sections.length && isFilteredEmpty && (
          <div className="sf-empty-pad">
            <p>
              {archived
                ? NO_MATCHING_ARCHIVED_LABEL
                : searchMode === 'projects' && filters.q
                  ? NO_MATCHING_PROJECTS_LABEL
                  : NO_MATCHING_CHATS_LABEL}
            </p>
            <Button
              size="small"
              disabled={!archived && !activeFilterCount && !search.trim()}
              onClick={archived ? chatList.clearSearch : chatList.clearFilters}
            >
              {archived ? CLEAR_SEARCH_LABEL : CLEAR_FILTERS_LABEL}
            </Button>
          </div>
        )}
        {first &&
          !sections.length &&
          !isScopedEmptyActive &&
          !isScopedEmptyArchive &&
          !isFilteredEmpty && (
            <div className="sf-empty-pad">
              {archived ? ARCHIVE_EMPTY_LABEL : NO_CHATS_YET_LABEL}
            </div>
          )}
        {sections.map(
          ({
            key,
            project,
            closed,
            extra,
            more,
            visible,
            hidden,
            unloadedIds,
            empty,
            parked,
            primaryCount,
          }) => {
            const selectable = !archived && project.registered && !!project.path;
            const hiddenActivity =
              hidden.length || unloadedIds?.length
                ? summarizeHiddenActivity(hidden, unseen, unloadedIds)
                : undefined;
            const projectQueryLower = projectHighlight?.toLowerCase();
            const abbreviatedPath = project.path
              ? abbreviateHomePath(project.path, homePath)
              : undefined;
            const nameMatches =
              projectQueryLower !== undefined &&
              project.name.toLowerCase().includes(projectQueryLower);
            // Reveal a muted path subline only when search matched the project's path rather than its name.
            const matchedPathDisplay =
              projectQueryLower && !nameMatches && project.path
                ? abbreviatedPath?.toLowerCase().includes(projectQueryLower)
                  ? abbreviatedPath
                  : project.path.toLowerCase().includes(projectQueryLower)
                    ? project.path
                    : undefined
                : undefined;
            return (
              <section key={key} className="sf-project-section">
                <ActionRow className="sf-group">
                  {selectable && (
                    <button
                      type="button"
                      className="sf-group-chev"
                      aria-expanded={!closed}
                      aria-label={`${closed ? EXPAND_PROJECT : COLLAPSE_PROJECT} ${project.name}`}
                      onClick={() => chatList.toggleCollapsed(key)}
                    >
                      <Chevron />
                    </button>
                  )}
                  <button
                    type="button"
                    className="sf-group-toggle"
                    aria-expanded={selectable ? undefined : !closed}
                    aria-current={selectable && selectedProject === key ? 'page' : undefined}
                    title={project.path}
                    onClick={() =>
                      selectable ? onSelectProject(project) : chatList.toggleCollapsed(key)
                    }
                  >
                    {!selectable && <Chevron />}
                    <EntityIcon kind="project" />
                    <span className="sf-group-name">
                      <HighlightMatch text={project.name} query={projectHighlight} />
                    </span>{' '}
                    {project.memory_excluded && (
                      <span
                        className="sf-project-memory-badge"
                        role="img"
                        aria-label={NO_MEMORY}
                        title={NO_MEMORY}
                      >
                        <DatabaseOutlined aria-hidden="true" />
                      </span>
                    )}
                    {((archived && closed) || (totals.get(key) ?? 0) > 1) && (
                      <span className="sf-count">{totals.get(key) ?? hidden.length}</span>
                    )}
                    {hiddenActivity &&
                      (hiddenActivity.activeCount > 0 ||
                        hiddenActivity.failedCount > 0 ||
                        hiddenActivity.unreadUpdated) && (
                        <span className="sf-group-indicators">
                          {hiddenActivity.activeCount > 0 && (
                            <span
                              className="sf-pill sf-running-group"
                              data-state="active"
                              role="img"
                              title={`${hiddenActivity.activeCount} active`}
                              aria-label={`${hiddenActivity.activeCount} active`}
                            >
                              <ActivityIcon pulsing={false} size={12} />
                              {hiddenActivity.activeCount}
                            </span>
                          )}
                          {hiddenActivity.failedCount > 0 && (
                            <span
                              className="sf-pill"
                              data-state="failed"
                              role="img"
                              title={`${hiddenActivity.failedCount} failed`}
                              aria-label={`${hiddenActivity.failedCount} failed`}
                            >
                              {hiddenActivity.failedCount}
                            </span>
                          )}
                          {hiddenActivity.unreadUpdated && (
                            <span
                              className="sf-chat-dot"
                              role="img"
                              data-state="Updated"
                              title="Updated"
                              aria-label="Updated"
                            />
                          )}
                        </span>
                      )}
                  </button>
                  <div className="sf-group-actions">
                    {project.path && (
                      <IconButton
                        icon={<PlusOutlined />}
                        disabled={!onNewChat}
                        label={`New chat in ${project.name}`}
                        onClick={() => onNewChat?.({ projectKey: project.key, cwd: project.path })}
                      />
                    )}
                    <ProjectLifecycleMenu
                      onCopyPath={copyPath}
                      project={project}
                      archived={archived}
                      lifecycle={lifecycle}
                      onOpenSettings={onOpenProjectSettings}
                      onSearchHistory={onSearchProject}
                    />
                  </div>
                </ActionRow>
                {matchedPathDisplay && (
                  <div className="sf-project-path-sub" title={project.path}>
                    <HighlightMatch text={matchedPathDisplay} query={projectHighlight} />
                  </div>
                )}
                {!closed && empty && <div className="sf-empty-project">{NO_CHATS_YET_LABEL}</div>}
                {visible.slice(0, primaryCount).map(renderCard)}
                {!closed && extra > 0 && (
                  <Button size="small" type="text" onClick={() => chatList.toggleFull(key)}>
                    {more ? 'Show less' : `Show more (${extra})`}
                  </Button>
                )}
                {!closed && parked && (
                  <div className="sf-parked-group">
                    <ParkedToggle
                      parked={parked}
                      selected={selected}
                      unseen={unseen}
                      onToggle={() => chatList.toggleParked(key)}
                    />
                    {parked.open && (
                      <div className="sf-parked-items">
                        {visible.slice(primaryCount).map(renderCard)}
                        {parked.remaining > 0 && list.hasNextPage && (
                          <div className="sf-parked-continuation">
                            <LoadMoreButton
                              type="text"
                              error={failedSource === key ? continuation.failed?.error : null}
                              remaining={parked.remaining}
                              loading={list.isFetchingNextPage && activeSource === key}
                              disabled={list.isFetching}
                              onLoad={() => loadNextPage(key)}
                            >
                              {formatContinuationLabel(LOAD_MORE, parked.remaining)}
                            </LoadMoreButton>
                          </div>
                        )}
                      </div>
                    )}
                  </div>
                )}
              </section>
            );
          },
        )}
        {showBottomLoadMore && (
          <div ref={continuationRef} className="sf-list-continuation">
            <LoadMoreButton
              block
              error={bottomError}
              remaining={remainingTasks}
              loading={list.isFetchingNextPage && activeSource === BOTTOM_CONTINUATION}
              disabled={list.isFetching}
              onLoad={() => loadNextPage(BOTTOM_CONTINUATION)}
            >
              {formatContinuationLabel(LOAD_MORE, remainingTasks)}
            </LoadMoreButton>
          </div>
        )}
        {!archived && search.trim() && filters.q === search.trim() && !!first?.archive_matches && (
          <Button
            className="sf-inline-action sf-archive-match"
            type="text"
            size="small"
            icon={<ArrowRightOutlined aria-hidden />}
            iconPlacement="end"
            onClick={() => chatList.openArchive(true)}
          >
            {formatArchiveMatches(first.archive_matches)}
          </Button>
        )}
      </div>
      {archivedCount > 0 && (
        <footer className="sf-archive-footer">
          <Button
            block={!archived}
            size="small"
            type="text"
            danger={archived}
            disabled={
              archived &&
              (!archiveScopeFingerprint || (projectGroups.active && !projectGroups.groupsResolved))
            }
            onClick={() =>
              archived
                ? lifecycle.empty({
                    count: archivedCount,
                    groups: [...projectGroups.selected],
                    fullScopeLabel: projectGroups.fullScopeLabel,
                    fingerprint: archiveScopeFingerprint,
                  })
                : chatList.openArchive()
            }
          >
            {archived ? EMPTY_ARCHIVE_LABEL : ARCHIVE_LABEL}{' '}
            <span className="sf-count">{archivedCount}</span>
          </Button>
        </footer>
      )}
    </>
  );
});
