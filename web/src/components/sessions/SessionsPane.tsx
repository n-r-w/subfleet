import { WarningOutlined } from '@ant-design/icons';
import { Button, Input, Tag } from 'antd';
import { useMemo, useState } from 'react';
import type { TaskSnapshot, WebSessionSummary } from '../../api/types';
import { isActiveStatus, type SessionSort, sessionRows } from '../../state/sessionTree';
import { useFrozenWhilePressed } from '../../state/useFrozenWhilePressed';
import { abbreviateHomePath } from '../../utils/format';
import { metricPopoverRootClass } from '../metrics/MetricPopover';
import { SubagentContextUsage } from '../metrics/SubagentContextUsage';
import { Chevron } from '../ui/Disclosure';
import { ActiveSubagentCount, EntityIcon, sessionCallState } from '../ui/EntityIcon';
import { SearchSelect } from '../ui/SearchSelect';
import { EntityTiming } from '../ui/Timing';
import { WorkflowBadge } from '../ui/WorkflowBadge';

// Entity noun for the accessible stopped icon label and selectors ignored by card clicks.
const subagentIconLabel = 'Subagent';
const ignoredCardClickSelector = `button, a, [data-metrics-trigger], .${metricPopoverRootClass}`;

interface SubtreeStats {
  descendantCount: number;
  activeDescendants: number;
  failedDescendants: number;
  hasSelectedDescendant: boolean;
}

// Compute descendant counts and status summaries for each row in DFS pre-order.
function computeSubtreeStats(
  rows: { session: WebSessionSummary; depth: number }[],
  selectedSessionId?: string,
): SubtreeStats[] {
  return rows.map((row, index) => {
    let descendantCount = 0;
    let activeDescendants = 0;
    let failedDescendants = 0;
    let hasSelectedDescendant = false;
    for (let j = index + 1; j < rows.length; j++) {
      const next = rows[j];
      if (!next || next.depth <= row.depth) break;
      descendantCount += 1;
      if (isActiveStatus(next.session.status)) activeDescendants += 1;
      if (next.session.outcome === 'failed' || next.session.status === 'error') {
        failedDescendants += 1;
      }
      if (next.session.id === selectedSessionId) hasSelectedDescendant = true;
    }
    return { descendantCount, activeDescendants, failedDescendants, hasSelectedDescendant };
  });
}

interface SessionsPaneProps {
  visible?: boolean; // Whether the panel is shown; pauses its live clock when hidden.
  homePath?: string;
  workspace?: string;
  sessions: WebSessionSummary[];
  workflows?: ReadonlyMap<string, TaskSnapshot['workflows'][number]>;
  selectedSessionId?: string;
  onSelectSession: (id: string) => void;
}

export function SessionsPane({
  visible = true,
  homePath,
  workspace,
  sessions,
  workflows,
  selectedSessionId,
  onSelectSession,
}: SessionsPaneProps) {
  const [sort, setSort] = useState<SessionSort>('active');
  const [search, setSearch] = useState('');
  const [status, setStatus] = useState('all');
  const [overrides, setOverrides] = useState<Map<string, boolean>>(() => new Map());
  const filtering = search.trim() !== '' || status !== 'all';
  const rows = useMemo(() => {
    const query = search.trim().toLowerCase();
    const matchingSessions = sessions.filter((session) => {
      const outcome = isActiveStatus(session.status)
        ? 'active'
        : (session.outcome ?? (session.status === 'error' ? 'failed' : undefined));
      if (status !== 'all' && status !== outcome) return false;
      const run = workflows?.get(session.id);
      return (
        !query ||
        [session.id, session.agent, session.description, run?.workflow_id, run?.stage_id].some(
          (value) => value?.toLowerCase().includes(query),
        )
      );
    });
    return sessionRows(matchingSessions, sort);
  }, [sessions, sort, search, status, workflows]);
  const visibleRows = useMemo(() => {
    const stats = computeSubtreeStats(rows, selectedSessionId);
    const result: {
      session: WebSessionSummary;
      depth: number;
      stats: SubtreeStats;
      expanded: boolean;
    }[] = [];
    let collapsedDepth: number | null = null;
    for (let i = 0; i < rows.length; i++) {
      const row = rows[i];
      const rowStats = stats[i];
      if (!row || !rowStats) continue;
      if (collapsedDepth !== null) {
        if (row.depth > collapsedDepth) continue;
        collapsedDepth = null;
      }
      const hasChildren = rowStats.descendantCount > 0;
      const expanded =
        !hasChildren ||
        filtering ||
        (overrides.has(row.session.id)
          ? Boolean(overrides.get(row.session.id))
          : rowStats.activeDescendants > 0 || rowStats.hasSelectedDescendant);
      result.push({ session: row.session, depth: row.depth, stats: rowStats, expanded });
      if (hasChildren && !expanded) collapsedDepth = row.depth;
    }
    return result;
  }, [rows, selectedSessionId, filtering, overrides]);
  const { value: renderedRows, onPointerDown: handleListPointerDown } =
    useFrozenWhilePressed(visibleRows);
  function toggleBranch(id: string, currentlyExpanded: boolean) {
    setOverrides((prev) => {
      const next = new Map(prev);
      next.set(id, !currentlyExpanded);
      return next;
    });
  }

  if (!sessions.length) return null;
  return (
    <>
      <div className="sf-chat-tools">
        <Input
          size="small"
          allowClear
          placeholder="Search subagents"
          aria-label="Search subagents"
          value={search}
          onChange={(event) => setSearch(event.target.value)}
        />
        <div className="sf-row">
          <SearchSelect
            size="small"
            searchable={false}
            popupMatchSelectWidth={false}
            aria-label="Filter by status"
            value={status}
            onChange={setStatus}
            options={[
              { value: 'all', label: 'All' },
              { value: 'active', label: 'Running' },
              { value: 'completed', label: 'Completed' },
              { value: 'failed', label: 'Failed' },
              { value: 'stopped', label: 'Stopped' },
            ]}
          />
          <SearchSelect
            size="small"
            searchable={false}
            popupMatchSelectWidth={false}
            aria-label="Sort subagents"
            value={sort}
            onChange={(next) => setSort(next as SessionSort)}
            options={[
              { value: 'active', label: 'Running first' },
              { value: 'newest', label: 'Newest' },
              { value: 'oldest', label: 'Oldest' },
            ]}
          />
        </div>
      </div>
      {!rows.length && (
        <div className="sf-empty-pad">
          No matching subagents{' '}
          <Button
            size="small"
            onClick={() => {
              setSearch('');
              setStatus('all');
            }}
          >
            Reset
          </Button>
        </div>
      )}
      <ul
        className="sf-scroll sf-session-list"
        aria-label="Subagents"
        onPointerDown={handleListPointerDown}
      >
        {renderedRows.map(({ session, depth, stats, expanded }) => {
          const running = isActiveStatus(session.status);
          const callState = sessionCallState(session.status, session.outcome);
          const run = running ? workflows?.get(session.id) : undefined;
          const headline = session.description || session.agent;
          const path = session.physical_cwd || session.cwd;
          const selected = session.id === selectedSessionId;
          const hasChildren = stats.descendantCount > 0;
          return (
            <li
              key={session.id}
              className={depth ? 'sf-nested' : undefined}
              style={{ marginInlineStart: Math.min(depth, 4) * 16 }}
            >
              {/* biome-ignore lint/a11y/useKeyWithClickEvents: The title button is the keyboard equivalent. */}
              {/* biome-ignore lint/a11y/noStaticElementInteractions: The card click is a pointer shortcut for the title button. */}
              <div
                className="sf-session-card"
                onClick={(event) => {
                  if (
                    event.target instanceof Element &&
                    !event.target.closest(ignoredCardClickSelector)
                  )
                    onSelectSession(session.id);
                }}
                data-active={running}
                data-selected={selected ? 'true' : undefined}
              >
                <button
                  type="button"
                  className="sf-session-select"
                  aria-current={selected ? 'true' : undefined}
                  onClick={() => onSelectSession(session.id)}
                >
                  <span className="sf-row">
                    <EntityIcon
                      kind="subagent"
                      callState={callState}
                      title={callState === 'stopped' ? subagentIconLabel : undefined}
                    />
                    <strong className="sf-sess-desc" title={headline}>
                      {headline}
                    </strong>
                  </span>
                </button>
                <div className="sf-row sf-session-meta">
                  <Tag color="purple">{session.agent}</Tag>
                  {run && (
                    <WorkflowBadge
                      workflow={run.workflow_id}
                      stage={run.stage_id}
                      state={run.status}
                      title={[
                        `${run.workflow_id} · ${run.stage_id} · ${run.status}`,
                        run.description,
                        run.stage_summary,
                        run.reason,
                      ]
                        .filter(Boolean)
                        .join('\n')}
                    />
                  )}
                  {session.has_write_fault && (
                    <Tag color="warning" icon={<WarningOutlined />}>
                      storage fault
                    </Tag>
                  )}
                  {hasChildren && (
                    <button
                      type="button"
                      className="sf-session-toggle"
                      aria-expanded={expanded}
                      aria-label={`${expanded ? 'Collapse' : 'Expand'} ${stats.descendantCount} ${stats.descendantCount === 1 ? 'subagent' : 'subagents'}`}
                      title={`${stats.descendantCount} ${stats.descendantCount === 1 ? 'subagent' : 'subagents'}`}
                      onClick={() => toggleBranch(session.id, expanded)}
                    >
                      <Chevron />
                      <span className="sf-count">{stats.descendantCount}</span>
                    </button>
                  )}
                  {hasChildren &&
                    !expanded &&
                    (stats.activeDescendants > 0 || stats.failedDescendants > 0) && (
                      <span className="sf-group-indicators">
                        {stats.activeDescendants > 0 && (
                          <ActiveSubagentCount count={stats.activeDescendants} />
                        )}
                        {stats.failedDescendants > 0 && (
                          <span
                            className="sf-pill"
                            data-state="failed"
                            title={`${stats.failedDescendants} failed`}
                          >
                            {stats.failedDescendants}
                          </span>
                        )}
                      </span>
                    )}
                </div>
                {path !== workspace && (
                  <span className="sf-item-path" title={path}>
                    {path ? abbreviateHomePath(path, homePath) : 'Unknown directory'}
                  </span>
                )}
                <span className="sf-card-time sf-session-card-time">
                  <span className="sf-session-card-time-text">
                    <EntityTiming
                      createdAt={session.created_at}
                      latestActivityAt={session.latest_activity_at}
                      active={running}
                      live={visible}
                    />
                  </span>
                  <SubagentContextUsage
                    usage={session.context_usage}
                    sessionUsage={session.usage}
                    surface="card"
                  />
                </span>
              </div>
            </li>
          );
        })}
      </ul>
    </>
  );
}
