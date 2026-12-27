import { CheckOutlined, CopyOutlined, SearchOutlined } from '@ant-design/icons';
import { useQuery } from '@tanstack/react-query';
import { Modal } from 'antd';
import { type KeyboardEvent, useEffect, useRef, useState } from 'react';
import { useNavigate } from 'react-router';
import { searchMemoryHistory } from '../../api/client';
import type {
  MemorySearchQuery,
  WebMemoryBlockKind,
  WebMemoryMatchRange,
  WebMemorySearchHit,
  WebMemorySearchResponse,
} from '../../api/types';
import { memoryJump } from '../../state/memoryJump';
import { memoryKey } from '../../state/memoryQueries';
import { nextReadSequence } from '../../state/readSequence';
import { useDelayedValue } from '../../state/useDelayedValue';
import { formatDateTime, formatFullDateTime } from '../../utils/time';
import { EntityIcon } from '../ui/EntityIcon';
import { useCopyText } from '../ui/useCopyText';
import { IconButton } from '../ui/ViewHeader';
import './global-search.css';

/** Minimum characters, typing debounce, and transient indicator timings for interactive search. */
const minSearchChars = 3;
const searchDebounceMs = 180;
const searchIndicatorDelayMs = 200;
const searchIndicatorHoldMs = 300;

/** Scope and category labels used by the search controls and result rows. */
const scopes = {
  current: 'Current chat',
  project: 'Current project',
  all: 'All projects',
} as const;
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

/** Search applies to the selected chat/subagent and its canonical project. */
export default function GlobalSearchOverlay({
  taskId,
  sessionId,
  projectKey,
  onClose,
  onDiagnostics,
  onSelect,
}: {
  /** Open managed main chat. */
  taskId?: string;
  /** Open managed delegated session. */
  sessionId?: string;
  /** Canonical project for project-scoped searches. */
  projectKey?: string;
  /** Dismisses search and restores trigger focus. */
  onClose: () => void;
  /** Switches to settings diagnostics. */
  onDiagnostics: () => void;
  /** Closes search without restoring focus on navigation. */
  onSelect: () => void;
}) {
  const input = useRef<HTMLInputElement>(null);
  const navigate = useNavigate();
  function onHit(hit: WebMemorySearchHit) {
    onSelect();
    const task = `/tasks/${encodeURIComponent(hit.task_id)}`;
    const path = hit.session_id ? `${task}/sessions/${encodeURIComponent(hit.session_id)}` : task;
    void navigate(path, { state: { memoryJump: memoryJump(hit, nextReadSequence()) } });
  }
  const results = useRef<HTMLElement>(null);
  const [active, setActive] = useState(0);
  const [query, setQuery] = useState('');
  const [debouncedQuery, setDebouncedQuery] = useState('');
  const [scope, setScope] = useState<MemorySearchQuery['scope']>(projectKey ? 'project' : 'all');
  const [archived, setArchived] = useState(true);
  const [subagents, setSubagents] = useState(true);
  const [exact, setExact] = useState(false);
  const [category, setCategory] = useState<MemorySearchQuery['block_kind']>('all');
  const [period, setPeriod] = useState<MemorySearchQuery['period']>('all');
  const [copied, setCopied] = useState<string>();
  const [prior, setPrior] = useState<{
    scope: MemorySearchQuery['scope'];
    data: WebMemorySearchResponse;
  }>();
  const { copy, manualDialog } = useCopyText();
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
  const activeQuery = hasMinQuery && query === debouncedQuery ? debouncedQuery : '';
  const params: MemorySearchQuery = {
    q: activeQuery,
    scope,
    include_archived: archived,
    include_subagents: subagents,
    exact,
    block_kind: category,
    period,
    ...(scope === 'project' ? { project_key: projectKey } : {}),
    ...(scope === 'current' ? (sessionId ? { session_id: sessionId } : { task_id: taskId }) : {}),
  };
  const result = useQuery({
    queryKey: [...memoryKey, 'search', params],
    queryFn: ({ signal }) => searchMemoryHistory(params, signal),
    enabled: !!activeQuery,
    retry: false,
  });
  useEffect(() => {
    if (activeQuery && result.data) {
      setPrior({ scope, data: result.data });
    }
  }, [activeQuery, result.data, scope]);
  const fetching = !!activeQuery && result.isFetching;
  const showSearching =
    useDelayedValue(fetching ? true : undefined, {
      showDelayMs: searchIndicatorDelayMs,
      minVisibleMs: searchIndicatorHoldMs,
      immediateHide: !!result.error || !hasMinQuery,
    }) ?? false;
  const retained = hasMinQuery && prior?.scope === scope ? prior.data : undefined;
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
        <fieldset aria-label="Search scope">
          {(Object.keys(scopes) as (keyof typeof scopes)[]).map((value) => (
            <button
              key={value}
              type="button"
              className="sf-search-chip"
              aria-pressed={value === scope}
              disabled={
                (value === 'current' && !taskId && !sessionId) ||
                (value === 'project' && !projectKey)
              }
              onClick={() => setScope(value)}
            >
              {scopes[value]}
            </button>
          ))}
        </fieldset>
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
          aria-label="Content category"
          className="sf-search-chip"
          value={category}
          onChange={(e) => setCategory(e.target.value as MemorySearchQuery['block_kind'])}
        >
          <option value="all">All content</option>
          <option value="conversation">Conversation</option>
          <option value="thinking">Thinking</option>
          <option value="tool_call">Tool call</option>
          <option value="tool_output">Tool output</option>
        </select>
        <select
          aria-label="Time range"
          className="sf-search-chip"
          value={period}
          onChange={(e) => setPeriod(e.target.value as MemorySearchQuery['period'])}
        >
          <option value="all">Any time</option>
          <option value="7d">Last 7d</option>
          <option value="30d">Last 30d</option>
        </select>
      </div>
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
        ) : result.error ? (
          <p role="alert">{result.error.message}</p>
        ) : hits.length > 0 ? (
          hits.map((hit, index) => {
            const stamp = formatDateTime(hit.created_at);
            const fullStamp = formatFullDateTime(hit.created_at);
            const categoryBadge = categoryBadges[hit.block_kind];
            const hasMeta = Boolean(
              hit.role || hit.archived || categoryBadge || hit.semantic_only || scope === 'all',
            );
            const reference = [
              hit.title,
              hit.role,
              categoryBadge?.label,
              scope === 'all' ? hit.project_name : undefined,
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
                        {scope === 'all' && (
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
                    icon={copied === hit.id ? <CheckOutlined /> : <CopyOutlined />}
                    disabled={stale}
                    onClick={async () => {
                      if (stale) return;
                      if (await copy(`${reference}\n${hit.snippet}`)) setCopied(hit.id);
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
            <p>No matching passages in {scopes[scope]}.</p>
            {scope !== 'all' && (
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
