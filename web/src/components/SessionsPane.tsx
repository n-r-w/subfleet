import {
  ClearOutlined,
  DownOutlined,
  RightOutlined,
  SearchOutlined,
  WarningOutlined,
} from '@ant-design/icons';
import { Button, Empty, Input, Select, Tag } from 'antd';
import { useEffect, useMemo, useState } from 'react';
import type { WebSessionStatus, WebSessionSummary } from '../api/types';
import {
  buildSessionTrees,
  findSessionAncestorPath,
  isActiveStatus,
  type SessionTreeNode,
} from '../state/sessionTree';
import {
  activityStatus,
  attributed,
  formatShortTime,
  formatTimestamp,
  sessionOutcomeColor,
  sessionStatusColor,
} from '../utils/format';

const STATUS_OPTIONS: { value: WebSessionStatus; label: string }[] = [
  { value: 'starting', label: 'starting' },
  { value: 'running', label: 'running' },
  { value: 'idle', label: 'idle' },
  { value: 'suspended', label: 'suspended' },
  { value: 'error', label: 'error' },
];

const MAX_VISUAL_TREE_DEPTH = 4;
const EXPANDED_TREE_STORAGE_KEY = 'subfleet:expanded-tree:v1';

interface StoredTaskExpansion {
  groups: string[];
  nodes: string[];
}

interface TaskExpansionState {
  groups: Record<string, true>;
  nodes: Record<string, true>;
}

function toLookup(ids: unknown): Record<string, true> {
  const result: Record<string, true> = {};
  if (!Array.isArray(ids)) {
    return result;
  }
  for (const item of ids) {
    if (typeof item === 'string' && item) {
      result[item] = true;
    }
  }
  return result;
}

function readAllStoredExpansions(): Record<string, StoredTaskExpansion> {
  try {
    const raw = window.localStorage.getItem(EXPANDED_TREE_STORAGE_KEY);
    if (!raw) {
      return {};
    }
    const parsed: unknown = JSON.parse(raw);
    if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) {
      return {};
    }
    return parsed as Record<string, StoredTaskExpansion>;
  } catch {
    return {};
  }
}

function readTaskExpansion(taskId?: string): TaskExpansionState {
  if (!taskId) {
    return { groups: {}, nodes: {} };
  }
  const entry = readAllStoredExpansions()[taskId];
  if (!entry || typeof entry !== 'object') {
    return { groups: {}, nodes: {} };
  }
  return {
    groups: toLookup(entry.groups),
    nodes: toLookup(entry.nodes),
  };
}

function saveTaskExpansion(taskId: string | undefined, state: TaskExpansionState): void {
  if (!taskId) {
    return;
  }
  try {
    const all = readAllStoredExpansions();
    const groups = Object.keys(state.groups);
    const nodes = Object.keys(state.nodes);
    if (groups.length === 0 && nodes.length === 0) {
      delete all[taskId];
    } else {
      all[taskId] = { groups, nodes };
    }
    window.localStorage.setItem(EXPANDED_TREE_STORAGE_KEY, JSON.stringify(all));
  } catch {
    // Ignore unavailable or quota-limited localStorage.
  }
}

export interface SessionsPaneProps {
  taskId: string;
  availableRoles: string[];
  sessions: WebSessionSummary[];
  selectedSessionId?: string;
  searchInput: string;
  appliedSearchQuery?: string;
  statusFilter?: WebSessionStatus;
  roleFilter?: string;
  onSearchChange: (value: string) => void;
  onStatusChange: (value?: WebSessionStatus) => void;
  onRoleChange: (value?: string) => void;
  onResetFilters: () => void;
  onSelectSession: (sessionId: string) => void;
}

export function SessionsPane({
  taskId,
  availableRoles,
  sessions,
  selectedSessionId,
  searchInput,
  appliedSearchQuery,
  statusFilter,
  roleFilter,
  onSearchChange,
  onStatusChange,
  onRoleChange,
  onResetFilters,
  onSelectSession,
}: SessionsPaneProps) {
  const effectiveAppliedQuery = (appliedSearchQuery ?? searchInput).trim();
  const appliedFilterKey = `${effectiveAppliedQuery}\0${statusFilter ?? ''}\0${roleFilter ?? ''}`;

  const [prevTaskId, setPrevTaskId] = useState(taskId);
  const [prevAppliedFilterKey, setPrevAppliedFilterKey] = useState(appliedFilterKey);
  const [prevSelectedSessionId, setPrevSelectedSessionId] = useState(selectedSessionId);
  const [savedExpansion, setSavedExpansion] = useState<TaskExpansionState>(() =>
    readTaskExpansion(taskId),
  );
  const [collapsedSelectedGroups, setCollapsedSelectedGroups] = useState<Record<string, true>>({});
  const [collapsedSelectedNodes, setCollapsedSelectedNodes] = useState<Record<string, true>>({});
  const [filterGroupOverrides, setFilterGroupOverrides] = useState<Record<string, boolean>>({});
  const [filterNodeOverrides, setFilterNodeOverrides] = useState<Record<string, boolean>>({});

  const hasFilterInputs = Boolean(searchInput.trim() || statusFilter || roleFilter);
  const hasAppliedFilters = Boolean(effectiveAppliedQuery || statusFilter || roleFilter);
  const roleOptions = availableRoles.map((role) => ({ value: role, label: role }));

  const [now, setNow] = useState(Date.now);
  const active = sessions.some((s) => isActiveStatus(s.status));
  useEffect(() => {
    if (!active) return;
    const timer = setInterval(() => setNow(Date.now()), 1000);
    return () => clearInterval(timer);
  }, [active]);
  const groups = useMemo(() => buildSessionTrees(sessions), [sessions]);
  const selectedPath = useMemo(
    () => findSessionAncestorPath(groups, selectedSessionId),
    [groups, selectedSessionId],
  );

  if (prevTaskId !== taskId) {
    setPrevTaskId(taskId);
    setPrevAppliedFilterKey(appliedFilterKey);
    setPrevSelectedSessionId(selectedSessionId);
    setSavedExpansion(readTaskExpansion(taskId));
    setCollapsedSelectedGroups({});
    setCollapsedSelectedNodes({});
    setFilterGroupOverrides({});
    setFilterNodeOverrides({});
  } else if (prevAppliedFilterKey !== appliedFilterKey) {
    setPrevAppliedFilterKey(appliedFilterKey);
    setPrevSelectedSessionId(selectedSessionId);
    setFilterGroupOverrides({});
    setFilterNodeOverrides({});
  } else if (prevSelectedSessionId !== selectedSessionId) {
    setPrevSelectedSessionId(selectedSessionId);
    setCollapsedSelectedGroups({});
    setCollapsedSelectedNodes({});
  }

  const isGroupExpanded = (groupId: string): boolean => {
    if (hasAppliedFilters) {
      return filterGroupOverrides[groupId] ?? true;
    }
    if (savedExpansion.groups[groupId]) {
      return true;
    }
    return (
      (selectedPath.rootOrchestratorId === groupId || taskId === groupId) &&
      !collapsedSelectedGroups[groupId]
    );
  };

  const isNodeExpanded = (node: SessionTreeNode): boolean => {
    const id = node.session.id;
    if (hasAppliedFilters) {
      return filterNodeOverrides[id] ?? node.hasMatchingDescendant;
    }
    if (savedExpansion.nodes[id]) {
      return true;
    }
    return selectedPath.ancestorSessionIds.has(id) && !collapsedSelectedNodes[id];
  };

  const toggleGroup = (groupId: string, currentlyExpanded: boolean) => {
    if (hasAppliedFilters) {
      setFilterGroupOverrides((prev) => ({ ...prev, [groupId]: !currentlyExpanded }));
      return;
    }
    setSavedExpansion((prev) => {
      const nextGroups = { ...prev.groups };
      if (currentlyExpanded) {
        delete nextGroups[groupId];
      } else {
        nextGroups[groupId] = true;
      }
      const next: TaskExpansionState = { groups: nextGroups, nodes: prev.nodes };
      saveTaskExpansion(taskId, next);
      return next;
    });
    if (selectedPath.rootOrchestratorId === groupId || taskId === groupId) {
      setCollapsedSelectedGroups((prev) => {
        const next = { ...prev };
        if (currentlyExpanded) {
          next[groupId] = true;
        } else {
          delete next[groupId];
        }
        return next;
      });
    }
  };

  const toggleNode = (sessionId: string, currentlyExpanded: boolean) => {
    if (hasAppliedFilters) {
      setFilterNodeOverrides((prev) => ({ ...prev, [sessionId]: !currentlyExpanded }));
      return;
    }
    setSavedExpansion((prev) => {
      const nextNodes = { ...prev.nodes };
      if (currentlyExpanded) {
        delete nextNodes[sessionId];
      } else {
        nextNodes[sessionId] = true;
      }
      const next: TaskExpansionState = { groups: prev.groups, nodes: nextNodes };
      saveTaskExpansion(taskId, next);
      return next;
    });
    if (selectedPath.ancestorSessionIds.has(sessionId)) {
      setCollapsedSelectedNodes((prev) => {
        const next = { ...prev };
        if (currentlyExpanded) {
          next[sessionId] = true;
        } else {
          delete next[sessionId];
        }
        return next;
      });
    }
  };

  const renderTreeNode = (node: SessionTreeNode, depth: number) => {
    const { session } = node;
    const isSelected = session.id === selectedSessionId;
    const hasChildren = node.children.length > 0;
    const expanded = hasChildren && isNodeExpanded(node);

    return (
      <li key={session.id} className={depth > 0 ? 'sf-tree-child-item' : 'sf-tree-root-item'}>
        <div
          className={`sf-session-row${isSelected ? ' sf-list-item-active' : ''}${session.context_only ? ' sf-list-item-context' : ''}`}
        >
          {hasChildren ? (
            <button
              type="button"
              className="sf-tree-toggle"
              aria-expanded={expanded}
              aria-label={`${expanded ? 'Collapse' : 'Expand'} ${node.descendantCount} child session${node.descendantCount === 1 ? '' : 's'} of ${session.id}`}
              onClick={() => toggleNode(session.id, expanded)}
            >
              {expanded ? <DownOutlined /> : <RightOutlined />}
              <span className="sf-tree-count">{node.descendantCount}</span>
              {!expanded && node.activeDescendants > 0 ? (
                <span className="sf-tree-dot sf-tree-dot-active" title="Active child session" />
              ) : null}
              {!expanded && node.errorDescendants > 0 ? (
                <span className="sf-tree-dot sf-tree-dot-error" title="Failed child session" />
              ) : null}
              {!expanded && node.faultDescendants > 0 ? (
                <span
                  className="sf-tree-dot sf-tree-dot-fault"
                  title="Child session with storage fault"
                />
              ) : null}
            </button>
          ) : null}

          <button
            type="button"
            aria-current={isSelected ? 'true' : undefined}
            className="sf-session-card-btn"
            onClick={() => onSelectSession(session.id)}
          >
            <div className="sf-item-top">
              <span className="sf-sess-id">{session.id}</span>
              <span className="sf-item-time" title={formatTimestamp(session.latest_activity_at)}>
                {formatShortTime(session.latest_activity_at)}
              </span>
            </div>

            <div className="sf-item-badges">
              <Tag color={sessionStatusColor(session.status)} className="sf-mini-tag">
                {activityStatus(session)}
              </Tag>
              <span>
                {Math.max(
                  0,
                  Math.floor(
                    ((isActiveStatus(session.status)
                      ? now
                      : Date.parse(session.latest_activity_at)) -
                      Date.parse(session.created_at)) /
                      1000,
                  ),
                )}
                s elapsed
              </span>
              {session.outcome ? (
                <Tag color={sessionOutcomeColor(session.outcome)} className="sf-mini-tag">
                  {attributed(session.outcome, session.stopped_by)}
                </Tag>
              ) : null}
              <Tag color="purple" className="sf-mini-tag">
                {session.agent}
              </Tag>
              {session.has_write_fault ? (
                <Tag color="warning" icon={<WarningOutlined />} className="sf-mini-tag">
                  storage fault
                </Tag>
              ) : null}
              {session.context_only ? <Tag className="sf-mini-tag">parent</Tag> : null}
            </div>

            {session.description ? (
              <div className="sf-sess-desc" title={session.description}>
                {session.description}
              </div>
            ) : null}

            <div className="sf-sess-meta">
              <span title={`Initiator: ${session.initiator}`}>by {session.initiator}</span>
              <span className="sf-item-path" title={session.physical_cwd}>
                {session.physical_cwd || 'Unknown directory'}
              </span>
            </div>
          </button>
        </div>

        {hasChildren && expanded ? (
          <ul
            className={
              depth < MAX_VISUAL_TREE_DEPTH
                ? 'sf-tree-children'
                : 'sf-tree-children sf-tree-children-flat'
            }
          >
            {node.children.map((child) => renderTreeNode(child, depth + 1))}
          </ul>
        ) : null}
      </li>
    );
  };

  return (
    <section className="sf-pane" aria-label="Sessions">
      <div className="sf-pane-head">
        <span className="sf-pane-title">Sessions</span>

        <div className="sf-filters">
          <Input
            size="small"
            allowClear
            prefix={<SearchOutlined />}
            placeholder="Search ID, role, initiator, cwd, description..."
            value={searchInput}
            onChange={(event) => onSearchChange(event.target.value)}
            aria-label="Search sessions"
          />
          <div className="sf-filter-row">
            <Select<WebSessionStatus>
              size="small"
              allowClear
              placeholder="Status"
              value={statusFilter}
              options={STATUS_OPTIONS}
              onChange={(val) => onStatusChange(val)}
              aria-label="Filter by status"
            />
            <Select<string>
              size="small"
              allowClear
              placeholder="Role"
              value={roleFilter}
              options={roleOptions}
              onChange={(val) => onRoleChange(val)}
              aria-label="Filter by role"
            />
          </div>
          {hasFilterInputs ? (
            <Button size="small" icon={<ClearOutlined />} onClick={onResetFilters} block>
              Clear filters
            </Button>
          ) : null}
        </div>
      </div>

      <div className="sf-scroll">
        {groups.length === 0 ? (
          <div className="sf-empty-pad">
            <Empty
              image={Empty.PRESENTED_IMAGE_SIMPLE}
              description={
                hasAppliedFilters
                  ? 'No matching sessions for the current filters.'
                  : 'No sessions in this task yet.'
              }
            >
              {hasFilterInputs ? (
                <Button size="small" onClick={onResetFilters}>
                  Clear filters
                </Button>
              ) : null}
            </Empty>
          </div>
        ) : (
          <ul className="sf-orch-list">
            {groups.map((group) => {
              const expanded = isGroupExpanded(group.rootOrchestratorId);
              const countLabel = hasAppliedFilters
                ? `${group.matchCount} match${group.matchCount === 1 ? '' : 'es'}`
                : `${group.totalCount} session${group.totalCount === 1 ? '' : 's'}`;

              return (
                <li key={group.rootOrchestratorId} className="sf-orch-group">
                  <button
                    type="button"
                    className="sf-orch-header"
                    aria-expanded={expanded}
                    onClick={() => toggleGroup(group.rootOrchestratorId, expanded)}
                  >
                    <div className="sf-orch-header-top">
                      <span className="sf-orch-title">
                        {expanded ? <DownOutlined /> : <RightOutlined />}
                        <code className="sf-orch-id">{group.rootOrchestratorId}</code>
                      </span>
                      <span
                        className="sf-item-time"
                        title={formatTimestamp(group.latestActivityAt)}
                      >
                        {formatShortTime(group.latestActivityAt)}
                      </span>
                    </div>
                    <div className="sf-item-badges">
                      <Tag className="sf-mini-tag">{countLabel}</Tag>
                      {group.activeCount > 0 ? (
                        <Tag color="processing" className="sf-mini-tag">
                          {group.activeCount} active
                        </Tag>
                      ) : null}
                      {group.completedCount > 0 ? (
                        <Tag color="success" className="sf-mini-tag">
                          {group.completedCount} completed
                        </Tag>
                      ) : null}
                      {group.failedCount > 0 ? (
                        <Tag color="error" className="sf-mini-tag">
                          {group.failedCount} failed
                        </Tag>
                      ) : null}
                      {group.stoppedCount > 0 ? (
                        <Tag color="warning" className="sf-mini-tag">
                          {group.stoppedCount} stopped
                        </Tag>
                      ) : null}
                      {group.faultCount > 0 ? (
                        <Tag color="warning" className="sf-mini-tag">
                          {group.faultCount} fault
                        </Tag>
                      ) : null}
                    </div>
                    {!expanded && group.previewDescription ? (
                      <div className="sf-orch-preview" title={group.previewDescription}>
                        {group.previewDescription}
                      </div>
                    ) : null}
                  </button>

                  {expanded ? (
                    <ul className="sf-tree-list">
                      {group.roots.map((root) => renderTreeNode(root, 0))}
                    </ul>
                  ) : null}
                </li>
              );
            })}
          </ul>
        )}
      </div>
    </section>
  );
}
