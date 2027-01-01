import { CheckOutlined, LinkOutlined, SearchOutlined } from '@ant-design/icons';
import { useQuery } from '@tanstack/react-query';
import { App, Modal } from 'antd';
import { type KeyboardEvent, useEffect, useMemo, useRef, useState } from 'react';
import { useNavigate } from 'react-router';
import { getProjects, searchMemoryHistory } from '../../api/client';
import type {
  MemorySearchQuery,
  WebMemoryBlockFilter,
  WebMemoryBlockKind,
  WebMemoryMatchRange,
  WebMemorySearchHit,
  WebMemorySearchResponse,
} from '../../api/types';
import { memoryJump } from '../../state/memoryJump';
import { memoryKey } from '../../state/memoryQueries';
import { useNavigationHistory } from '../../state/NavigationHistoryContext';
import { nextReadSequence } from '../../state/readSequence';
import { useDelayedValue } from '../../state/useDelayedValue';
import { abbreviateHomePath } from '../../utils/format';
import { formatDateTime, formatFullDateTime } from '../../utils/time';
import type { SearchProjectTarget } from '../shell/useWorkbenchMemory';
import { EntityIcon } from '../ui/EntityIcon';
import { ReadIssue } from '../ui/ReadIssue';
import { SearchSelect } from '../ui/SearchSelect';
import { useCopyText } from '../ui/useCopyText';
import { IconButton } from '../ui/ViewHeader';
import { REFERENCE_COPIED } from './referenceLabels';
import './global-search.css';

/** Minimum characters, typing debounce, and transient indicator timings for interactive search. */
const minSearchChars = 3;
const searchDebounceMs = 180;
const searchIndicatorDelayMs = 200;
const searchIndicatorHoldMs = 300;

/** Scope labels in button display order so Project sits directly beside the project picker. */
const scopes: Record<MemorySearchQuery['scope'], string> = {
  current: 'Current chat',
  groups: 'Groups',
  all: 'All projects',
  project: 'Project',
};
const GROUPS_SCOPE_PREFIX = 'Groups: ';
/** Accessible labels and placeholders for the searchable project selector. */
const projectPickerLabel = 'Project scope';
const chooseProjectPlaceholder = 'Choose project';
const filterProjectsPlaceholder = 'Filter projects';
/** Selectable content category chip metadata in canonical filter order. */
interface ContentCategoryOption {
  /** Query parameter token sent in repeated block_kind values. */
  id: WebMemoryBlockFilter;
  /** Concise chip label rendered on the filter bar. */
  label: string;
  /** Tooltip explaining what this category includes. */
  title: string;
}

/** Content category toggle chips; Messages is active by default and others are opt-in. */
const contentCategories: readonly ContentCategoryOption[] = [
  {
    id: 'conversation',
    label: 'Messages',
    title: 'User prompts, agent replies, and turn outcomes',
  },
  { id: 'thinking', label: 'Thinking', title: 'Model reasoning (full-text & Exact)' },
  { id: 'tool_call', label: 'Tool calls', title: 'Tool invocations (full-text & Exact)' },
  {
    id: 'tool_output',
    label: 'Tool output',
    title: 'Command and tool results (full-text & Exact)',
  },
];
const defaultContentCategories: WebMemoryBlockFilter[] = ['conversation'];
const allContentCategories: WebMemoryBlockFilter[] = contentCategories.map((item) => item.id);
const contentCategoriesGroupLabel = 'Content categories';
const soleCategoryTitlePrefix = 'Select another category to turn off ';
const searchAllContentLabel = 'Search all content';
const clearTimeRangeLabel = 'Any time';
const retryProjectsLabel = 'Retry';
const projectsLoadErrorPrefix = 'Could not load all projects: ';

/** Rolling time-range option metadata for the search filter select. */
interface TimeRangeOption {
  /** Query parameter token accepted by the Operator search API. */
  value: NonNullable<MemorySearchQuery['period']>;
  /** Human-readable option label. */
  label: string;
}

/** Supported rolling time-range choices in display order. */
const timeRanges: readonly TimeRangeOption[] = [
  { value: 'all', label: 'Any time' },
  { value: '1d', label: 'Last 24h' },
  { value: '7d', label: 'Last 7d' },
  { value: '30d', label: 'Last 30d' },
];
/** Display label and explanatory tooltip for one non-default content category badge. */
interface CategoryBadge {
  /** Short pill text rendered on the search result row. */
  label: string;
  /** Tooltip text describing what matched in the conversation. */
  title: string;
}

/** Non-default content badges and tooltips; ordinary user/assistant messages carry no badge. */
const categoryBadges: Partial<Record<WebMemoryBlockKind, CategoryBadge>> = {
  thinking: { label: 'Thinking', title: 'Matched in model reasoning' },
  tool_call: { label: 'Tool call', title: 'Matched in a tool invocation' },
  tool_output: { label: 'Tool output', title: 'Matched in tool output' },
  outcome: { label: 'Outcome', title: 'Matched in a turn outcome' },
};
/** Explanatory tooltips and prefixes for provenance badges and reference copy controls. */
const projectBadgeTitlePrefix = 'Project: ';
const roleBadgeTitlePrefix = 'Delegated subagent role: ';
const archivedBadgeTitle = 'Archived conversation';
const semanticBadgeTitle = 'Matched by meaning (no exact phrase match)';
const copyReferenceTitlePrefix = 'Copy reference · ';
const modes = {
  full_text: 'Full-text',
  hybrid: 'Hybrid',
  full_text_fallback: 'Full-text',
  exact: 'Exact',
};

/** Renders only the backend's valid UTF-16 ranges, never a heuristic semantic highlight. */
function Snippet({ text, ranges }: { text: string; ranges: WebMemoryMatchRange[] }) {
  let end = 0;
  const segments = [];
  for (const range of ranges) {
    if (range.start < end || range.end <= range.start || range.end > text.length) continue;
    segments.push(
      text.slice(end, range.start),
      <mark key={range.start}>{text.slice(range.start, range.end)}</mark>,
    );
    end = range.end;
  }
  return (
    <>
      {segments}
      {text.slice(end)}
    </>
  );
}

/** Keeps Tab in Search without intercepting keystrokes from a nested copy dialog. */
function wrapSearchFocus(event: KeyboardEvent<HTMLDivElement>) {
  if (event.key !== 'Tab' || event.defaultPrevented || !(event.target instanceof HTMLElement))
    return;
  const dialog = event.target.closest('[role="dialog"]');
  if (!dialog?.classList.contains('sf-search-modal')) return;
  const controls = Array.from(
    dialog.querySelectorAll<HTMLElement>('button, input, select, [tabindex]'),
  ).filter(
    (control) =>
      control.tabIndex >= 0 &&
      !control.matches(':disabled') &&
      !control.closest('[hidden], [inert]'),
  );
  const first = controls[0];
  const last = controls.at(-1);
  if (!first || !last || event.target !== (event.shiftKey ? first : last)) return;
  event.preventDefault();
  (event.shiftKey ? last : first).focus();
}

/** Search applies to the selected chat/subagent and any chosen searchable project. */
export default function GlobalSearchOverlay({
  taskId,
  sessionId,
  currentProject,
  initialProject,
  activeGroups,
  groupScopeLabel,
  fullGroupScopeLabel,
  projects,
  homePath,
  onClose,
  onDiagnostics,
  onSelect,
}: {
  /** Open managed main chat. */
  taskId?: string;
  /** Open managed delegated session. */
  sessionId?: string;
  /** Project metadata of the open chat when it participates in session memory. */
  currentProject?: SearchProjectTarget;
  /** Explicit project preselected when launched from a project menu. */
  initialProject?: SearchProjectTarget;
  /** Active TopBar global project-group tokens when group filtering is active. */
  activeGroups?: readonly string[];
  /** Compact label describing active global project groups for the Groups scope chip. */
  groupScopeLabel?: string;
  /** Full untruncated list of active group names for tooltip and empty-state copy. */
  fullGroupScopeLabel?: string;
  /** Projects already known from the active sidebar view. */
  projects?: SearchProjectTarget[];
  /** Home directory used to abbreviate project paths in the picker. */
  homePath?: string;
  /** Dismisses search and restores trigger focus. */
  onClose: () => void;
  /** Switches to settings diagnostics. */
  onDiagnostics: () => void;
  /** Closes search without restoring focus on navigation. */
  onSelect: () => void;
}) {
  const input = useRef<HTMLInputElement>(null);
  const navigate = useNavigate();
  const history = useNavigationHistory();
  function onHit(hit: WebMemorySearchHit) {
    const task = `/tasks/${encodeURIComponent(hit.task_id)}`;
    const path = hit.session_id ? `${task}/sessions/${encodeURIComponent(hit.session_id)}` : task;
    const state = history.buildPushState(undefined, {
      memoryJump: memoryJump(hit, nextReadSequence()),
    });
    history.stageCommand({ targetVisitId: state.nav.visitId, run: onSelect });
    void navigate(path, { state });
  }
  const results = useRef<HTMLElement>(null);
  const normalizedGroups = useMemo(
    () => (activeGroups && activeGroups.length > 0 ? [...activeGroups] : []),
    [activeGroups],
  );
  const groupsKey = normalizedGroups.join(',');
  const hasActiveGroups = normalizedGroups.length > 0;
  const defaultProjectKey = initialProject?.key ?? currentProject?.key;
  const [active, setActive] = useState(0);
  const [query, setQuery] = useState('');
  const [debouncedQuery, setDebouncedQuery] = useState('');
  const [scope, setScope] = useState<MemorySearchQuery['scope']>(() => {
    if (initialProject) return 'project';
    if (activeGroups && activeGroups.length > 0) return 'groups';
    return defaultProjectKey ? 'project' : 'all';
  });
  // Fall back immediately to All projects if the last active group is deleted/pruned while open.
  const effectiveScope: MemorySearchQuery['scope'] =
    scope === 'groups' && !hasActiveGroups ? 'all' : scope;
  const [selectedProjectKey, setSelectedProjectKey] = useState<string | undefined>(
    defaultProjectKey,
  );
  const [pickerOpened, setPickerOpened] = useState(false);
  const [archived, setArchived] = useState(true);
  const [subagents, setSubagents] = useState(true);
  const [exact, setExact] = useState(false);
  const [categories, setCategories] = useState<WebMemoryBlockFilter[]>(defaultContentCategories);
  const [period, setPeriod] = useState<MemorySearchQuery['period']>('all');
  const { message } = App.useApp();
  const [copied, setCopied] = useState<string>();
  const [prior, setPrior] = useState<{
    /** Scope identity guarding retained hits across scope/project switches. */
    scopeKey: string;
    /** Last settled search response shown while a refinement query is in flight. */
    data: WebMemorySearchResponse;
  }>();
  const { copy, manualDialog } = useCopyText();
  // Fetch registered projects lazily when opening the picker or entering Project scope without a cached project.
  const registeredProjects = useQuery({
    queryKey: ['projects'],
    queryFn: ({ signal }) => getProjects(signal),
    enabled: pickerOpened || (effectiveScope === 'project' && !selectedProjectKey),
    staleTime: 30_000,
  });
  const { projectChoices, excludedProjectKeys } = useMemo(() => {
    const byKey = new Map<string, SearchProjectTarget>();
    const excluded = new Set<string>();
    for (const item of projects ?? []) {
      if (item.memoryExcluded) excluded.add(item.key);
      else byKey.set(item.key, item);
    }
    for (const fallback of [currentProject, initialProject]) {
      if (!fallback) continue;
      if (fallback.memoryExcluded) {
        excluded.add(fallback.key);
        byKey.delete(fallback.key);
      } else if (!excluded.has(fallback.key)) {
        byKey.set(fallback.key, fallback);
      }
    }
    // Live registry flags supersede cached sidebar or launch snapshots in either direction.
    for (const item of registeredProjects.data ?? []) {
      if (item.memory_excluded) {
        excluded.add(item.key);
        byKey.delete(item.key);
      } else {
        excluded.delete(item.key);
        byKey.set(item.key, {
          key: item.key,
          name: item.name,
          path: item.root_path,
          memoryExcluded: false,
        });
      }
    }
    const sorted = Array.from(byKey.values()).sort(
      (a, b) =>
        a.name.toLowerCase().localeCompare(b.name.toLowerCase()) || a.key.localeCompare(b.key),
    );
    return { projectChoices: sorted, excludedProjectKeys: excluded };
  }, [currentProject, initialProject, projects, registeredProjects.data]);
  const projectByKey = useMemo(
    () => new Map(projectChoices.map((item) => [item.key, item])),
    [projectChoices],
  );
  const projectOptions = useMemo(
    () =>
      projectChoices.map((item) => ({
        value: item.key,
        label: item.path ? `${item.name} · ${abbreviateHomePath(item.path, homePath)}` : item.name,
      })),
    [homePath, projectChoices],
  );
  // Drop an active selection if fresher project policy marks that project excluded.
  const effectiveProjectKey =
    selectedProjectKey && !excludedProjectKeys.has(selectedProjectKey)
      ? selectedProjectKey
      : undefined;
  const activeProjectKey = effectiveProjectKey ?? projectChoices[0]?.key;
  const selectedProject = effectiveProjectKey ? projectByKey.get(effectiveProjectKey) : undefined;
  const trimmedLength = Array.from(query.trim()).length;
  const hasMinQuery = trimmedLength >= minSearchChars;
  useEffect(() => {
    if (!hasMinQuery) {
      setDebouncedQuery('');
      setPrior(undefined);
      return;
    }
    const timer = setTimeout(() => setDebouncedQuery(query), searchDebounceMs);
    return () => clearTimeout(timer);
  }, [hasMinQuery, query]);
  const toggleCategory = (id: WebMemoryBlockFilter) => {
    setCategories((prev) => {
      if (prev.includes(id)) {
        if (prev.length === 1) return prev;
        return prev.filter((item) => item !== id);
      }
      // Keep categories in canonical chip order so query cache keys remain stable.
      return allContentCategories.filter((item) => item === id || prev.includes(item));
    });
    setActive(0);
  };
  const activeQuery = hasMinQuery && query === debouncedQuery ? debouncedQuery : '';
  const scopeKey =
    effectiveScope === 'project'
      ? `project:${effectiveProjectKey ?? ''}`
      : effectiveScope === 'groups'
        ? `groups:${groupsKey}`
        : effectiveScope;
  const params: MemorySearchQuery = {
    q: activeQuery,
    scope: effectiveScope,
    include_archived: archived,
    include_subagents: subagents,
    exact,
    block_kind: categories,
    period,
    ...(effectiveScope === 'project' ? { project_key: effectiveProjectKey } : {}),
    ...(effectiveScope === 'groups' ? { group: normalizedGroups } : {}),
    ...(effectiveScope === 'current'
      ? sessionId
        ? { session_id: sessionId }
        : { task_id: taskId }
      : {}),
  };
  const result = useQuery({
    queryKey: [...memoryKey, 'search', groupsKey, params],
    queryFn: ({ signal }) => searchMemoryHistory(params, signal),
    enabled: !!activeQuery && (effectiveScope !== 'project' || Boolean(effectiveProjectKey)),
  });
  const scopeButtons: readonly MemorySearchQuery['scope'][] = hasActiveGroups
    ? ['current', 'groups', 'all', 'project']
    : ['current', 'all', 'project'];
  const showProjectBadge = effectiveScope === 'all' || effectiveScope === 'groups';
  const emptyScopeLabel =
    effectiveScope === 'project' && selectedProject
      ? selectedProject.name
      : effectiveScope === 'groups'
        ? (fullGroupScopeLabel ?? groupScopeLabel ?? scopes.groups)
        : scopes[effectiveScope];
  useEffect(() => {
    if (activeQuery && result.data) {
      setPrior({ scopeKey, data: result.data });
    }
  }, [activeQuery, result.data, scopeKey]);
  const fetching = !!activeQuery && result.isFetching;
  const showSearching =
    useDelayedValue(fetching ? true : undefined, {
      showDelayMs: searchIndicatorDelayMs,
      minVisibleMs: searchIndicatorHoldMs,
      immediateHide: !!result.error || !hasMinQuery,
    }) ?? false;
  const retained = hasMinQuery && prior?.scopeKey === scopeKey ? prior.data : undefined;
  const displayData = result.data ?? retained;
  const stale = !activeQuery || result.isFetching || !result.data;
  const updating = fetching && showSearching;
  const hits = hasMinQuery ? (displayData?.hits ?? []) : [];
  const activeHit = Math.min(active, Math.max(hits.length - 1, 0));
  const remainingChars = minSearchChars - trimmedLength;
  return (
    <Modal
      open
      className="sf-search-modal"
      title="Search conversation history"
      width={740}
      styles={{ container: { padding: 0, overflow: 'hidden' } }}
      closable={false}
      footer={null}
      onCancel={onClose}
      modalRender={(dialog) => (
        // biome-ignore lint/a11y/noStaticElementInteractions: keyboard containment belongs to the entire dialog.
        <div onKeyDown={wrapSearchFocus}>{dialog}</div>
      )}
      afterOpenChange={(open) => {
        if (open) {
          input.current?.focus();
          input.current?.select();
        }
      }}
    >
      <div className="sf-search-top">
        <span className="sf-search-icon" aria-hidden="true">
          {showSearching ? (
            <span className="sf-spin-ring sf-search-spinner" data-testid="search-spinner" />
          ) : (
            <SearchOutlined />
          )}
        </span>
        <input
          ref={input}
          aria-label="Search query"
          placeholder="Search history (min 3 chars)…"
          value={query}
          onChange={(e) => {
            setActive(0);
            setQuery(e.target.value);
          }}
          onKeyDown={(event) => {
            if (event.nativeEvent.isComposing) return;
            if (event.key === 'Enter') {
              if (hasMinQuery && query !== debouncedQuery) {
                event.preventDefault();
                setDebouncedQuery(query);
                return;
              }
              const chosen = !stale ? hits[activeHit] : undefined;
              if (chosen) {
                event.preventDefault();
                onHit(chosen);
              }
            } else if (hits.length && (event.key === 'ArrowDown' || event.key === 'ArrowUp')) {
              event.preventDefault();
              const index =
                (activeHit + (event.key === 'ArrowDown' ? 1 : -1) + hits.length) % hits.length;
              setActive(index);
              results.current?.children[index]?.scrollIntoView?.({ block: 'nearest' });
            }
          }}
        />
        <button
          type="button"
          className="sf-search-chip"
          aria-pressed={exact}
          onClick={() => setExact(!exact)}
        >
          Exact
        </button>
        <IconButton label="Close search" icon="×" onClick={onClose} />
      </div>
      <div className="sf-search-filters">
        <div className="sf-search-scope-row">
          <fieldset aria-label="Search scope">
            {scopeButtons.map((value) => (
              <button
                key={value}
                type="button"
                className="sf-search-chip"
                aria-pressed={value === effectiveScope}
                disabled={value === 'current' && !taskId && !sessionId}
                title={value === 'groups' ? (fullGroupScopeLabel ?? groupScopeLabel) : undefined}
                onClick={() => {
                  if (value === 'project' && !effectiveProjectKey && activeProjectKey) {
                    setSelectedProjectKey(activeProjectKey);
                  }
                  setScope(value);
                  setActive(0);
                }}
              >
                {value === 'groups'
                  ? `${GROUPS_SCOPE_PREFIX}${groupScopeLabel ?? scopes.groups}`
                  : scopes[value]}
              </button>
            ))}
          </fieldset>
          {effectiveScope === 'project' && (
            <SearchSelect
              size="small"
              className="sf-search-project-select"
              aria-label={projectPickerLabel}
              placeholder={chooseProjectPlaceholder}
              searchPlaceholder={filterProjectsPlaceholder}
              listHeight={240}
              popupMatchSelectWidth={260}
              value={effectiveProjectKey}
              options={projectOptions}
              onOpenChange={(open) => {
                if (open) {
                  setPickerOpened(true);
                  if (registeredProjects.isError) void registeredProjects.refetch();
                }
              }}
              labelRender={(option) => {
                const item = projectByKey.get(String(option.value));
                return (
                  <span className="sf-search-project-value" title={item?.path || item?.name}>
                    <EntityIcon kind="project" size={12} />
                    <span>{item?.name ?? option.label}</span>
                  </span>
                );
              }}
              renderOption={(option) => {
                const item = projectByKey.get(option.value);
                return item ? (
                  <div className="sf-project-option" title={item.path || item.name}>
                    <span className="sf-project-name">{item.name}</span>
                    {item.path && (
                      <span className="sf-project-path">
                        <bdi dir="ltr">{abbreviateHomePath(item.path, homePath)}</bdi>
                      </span>
                    )}
                  </div>
                ) : (
                  option.label
                );
              }}
              onChange={(value) => {
                setSelectedProjectKey(value);
                setScope('project');
                setActive(0);
              }}
            />
          )}
        </div>
        <div className="sf-search-refine-row">
          <fieldset className="sf-search-categories" aria-label={contentCategoriesGroupLabel}>
            {contentCategories.map((item) => {
              const pressed = categories.includes(item.id);
              const sole = pressed && categories.length === 1;
              return (
                <button
                  key={item.id}
                  type="button"
                  className="sf-search-chip"
                  aria-pressed={pressed}
                  title={sole ? `${soleCategoryTitlePrefix}${item.label}` : item.title}
                  onClick={() => toggleCategory(item.id)}
                >
                  {item.label}
                </button>
              );
            })}
          </fieldset>
          <span className="sf-search-filter-divider" aria-hidden="true" />
          <button
            type="button"
            className="sf-search-chip"
            aria-pressed={archived}
            onClick={() => setArchived(!archived)}
          >
            Archived
          </button>
          <button
            type="button"
            className="sf-search-chip"
            aria-pressed={subagents}
            onClick={() => setSubagents(!subagents)}
          >
            Subagents
          </button>
          <select
            aria-label="Time range"
            className="sf-search-chip"
            value={period}
            onChange={(e) => setPeriod(e.target.value as MemorySearchQuery['period'])}
          >
            {timeRanges.map((item) => (
              <option key={item.value} value={item.value}>
                {item.label}
              </option>
            ))}
          </select>
        </div>
        {effectiveScope === 'project' && registeredProjects.isRefetchError && (
          <ReadIssue query={registeredProjects} />
        )}
        {effectiveScope === 'project' && registeredProjects.error && !registeredProjects.data && (
          <div className="sf-search-picker-error" role="alert">
            <span>
              {projectsLoadErrorPrefix}
              {registeredProjects.error.message}
            </span>
            <button type="button" onClick={() => void registeredProjects.refetch()}>
              {retryProjectsLabel}
            </button>
          </div>
        )}
      </div>
      {result.isRefetchError && <ReadIssue query={result} />}
      {result.data?.degraded_reason && (
        <div className="sf-search-degraded" role="status">
          {result.data.mode === 'full_text_fallback'
            ? 'Embeddings unavailable · showing full-text results'
            : 'Search is degraded'}{' '}
          <button type="button" onClick={onDiagnostics}>
            View diagnostics
          </button>
        </div>
      )}
      <section
        ref={results}
        className="sf-search-hits"
        role={hits.length ? 'listbox' : undefined}
        aria-label="Search results"
        aria-busy={fetching}
        data-updating={updating && hits.length > 0 ? 'true' : undefined}
      >
        {trimmedLength === 0 ? (
          <p className="sf-search-empty">
            Enter at least {minSearchChars} characters to search conversation history.
          </p>
        ) : !hasMinQuery ? (
          <p className="sf-search-empty" role="status">
            Type {remainingChars} more {remainingChars === 1 ? 'character' : 'characters'} to
            search.
          </p>
        ) : result.error && !result.data ? (
          <p role="alert">{result.error.message}</p>
        ) : hits.length > 0 ? (
          hits.map((hit, index) => {
            const stamp = formatDateTime(hit.created_at);
            const fullStamp = formatFullDateTime(hit.created_at);
            const categoryBadge = categoryBadges[hit.block_kind];
            const hasMeta = Boolean(
              hit.role || hit.archived || categoryBadge || hit.semantic_only || showProjectBadge,
            );
            const reference = [
              hit.title,
              hit.role,
              categoryBadge?.label,
              showProjectBadge ? hit.project_name : undefined,
              stamp,
            ]
              .filter(Boolean)
              .join(' · ');
            return (
              <article className="sf-search-hit" key={hit.id} data-active={index === activeHit}>
                <button
                  type="button"
                  role="option"
                  aria-selected={index === activeHit}
                  aria-disabled={stale || undefined}
                  className="sf-search-open-hit"
                  onFocus={() => setActive(index)}
                  onClick={() => {
                    if (!stale) onHit(hit);
                  }}
                >
                  <span className="sf-search-hit-head">
                    <span className="sf-search-identity">
                      <EntityIcon kind={hit.session_id ? 'subagent' : 'chat'} />
                      <strong title={hit.title}>{hit.title}</strong>
                    </span>
                    {hasMeta && (
                      <span className="sf-search-meta">
                        {showProjectBadge && (
                          <span
                            className="sf-search-project"
                            title={`${projectBadgeTitlePrefix}${hit.project_name}`}
                          >
                            <EntityIcon kind="project" size={12} />
                            <span>{hit.project_name}</span>
                          </span>
                        )}
                        {hit.role && (
                          <span title={`${roleBadgeTitlePrefix}${hit.role}`}>{hit.role}</span>
                        )}
                        {hit.archived && <span title={archivedBadgeTitle}>Archived</span>}
                        {categoryBadge && (
                          <span data-kind={hit.block_kind} title={categoryBadge.title}>
                            {categoryBadge.label}
                          </span>
                        )}
                        {hit.semantic_only && <span title={semanticBadgeTitle}>Semantic</span>}
                      </span>
                    )}
                  </span>
                  <span className="sf-search-snippet">
                    <Snippet
                      text={hit.snippet}
                      ranges={hit.semantic_only ? [] : hit.match_ranges}
                    />
                  </span>
                </button>
                <div className="sf-search-hit-trail">
                  <IconButton
                    className="sf-search-copy"
                    label={`Copy reference for ${hit.title}`}
                    title={`${copyReferenceTitlePrefix}${fullStamp}`}
                    icon={copied === hit.id ? <CheckOutlined /> : <LinkOutlined />}
                    disabled={stale}
                    onClick={async () => {
                      if (stale) return;
                      if (await copy(`${hit.memory_ref} · ${reference}\n${hit.snippet}`)) {
                        setCopied(hit.id);
                        void message.success(REFERENCE_COPIED);
                      }
                    }}
                  />
                  <time dateTime={hit.created_at} title={fullStamp}>
                    {stamp}
                  </time>
                </div>
              </article>
            );
          })
        ) : fetching ? (
          showSearching ? (
            <p className="sf-search-empty sf-search-loading" role="status">
              Searching…
            </p>
          ) : null
        ) : result.data ? (
          <div className="sf-search-empty">
            <p>No matching passages in {emptyScopeLabel}.</p>
            {categories.length < contentCategories.length && (
              <button
                type="button"
                className="sf-search-chip"
                onClick={() => {
                  setCategories(allContentCategories);
                  setActive(0);
                }}
              >
                {searchAllContentLabel}
              </button>
            )}
            {period !== 'all' && (
              <button
                type="button"
                className="sf-search-chip"
                onClick={() => {
                  setPeriod('all');
                  setActive(0);
                }}
              >
                {clearTimeRangeLabel}
              </button>
            )}
            {effectiveScope !== 'all' && (
              <button type="button" className="sf-search-chip" onClick={() => setScope('all')}>
                Search all projects
              </button>
            )}
            {exact && (
              <button type="button" className="sf-search-chip" onClick={() => setExact(false)}>
                Turn off Exact
              </button>
            )}
          </div>
        ) : null}
      </section>
      {displayData && hasMinQuery && (
        <footer className="sf-search-summary">
          <span>
            {hits.length} {hits.length === 1 ? 'match' : 'matches'} · {modes[displayData.mode]}
            {updating && ' · Searching…'}
          </span>
          {displayData.excluded_projects_omitted && <span>Excluded projects omitted</span>}
        </footer>
      )}
      {manualDialog}
    </Modal>
  );
}
