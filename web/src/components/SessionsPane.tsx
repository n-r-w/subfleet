import {
  ClearOutlined,
  DownOutlined,
  RightOutlined,
  SearchOutlined,
  WarningOutlined,
} from '@ant-design/icons';
import { Alert, Button, Empty, Input, Select, Spin, Tag } from 'antd';
import { useMemo, useState } from 'react';
import type { ProjectSessionsSummary, WebSessionStatus, WebSessionSummary } from '../api/types';
import {
  buildSessionTrees,
  findSessionAncestorPath,
  type SessionTreeNode,
} from '../state/sessionTree';
import {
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

interface StoredProjectExpansion {
  groups: string[];
  nodes: string[];
}

interface ProjectExpansionState {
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

function readAllStoredExpansions(): Record<string, StoredProjectExpansion> {
  try {
    const raw = window.localStorage.getItem(EXPANDED_TREE_STORAGE_KEY);
    if (!raw) {
      return {};
    }
    const parsed: unknown = JSON.parse(raw);
    if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) {
      return {};
    }
    return parsed as Record<string, StoredProjectExpansion>;
  } catch {
    return {};
  }
}

function readProjectExpansion(projectKey?: string): ProjectExpansionState {
  if (!projectKey) {
    return { groups: {}, nodes: {} };
  }
  const entry = readAllStoredExpansions()[projectKey];
  if (!entry || typeof entry !== 'object') {
    return { groups: {}, nodes: {} };
  }
  return {
    groups: toLookup(entry.groups),
    nodes: toLookup(entry.nodes),
  };
}

function saveProjectExpansion(projectKey: string | undefined, state: ProjectExpansionState): void {
  if (!projectKey) {
    return;
  }
  try {
    const all = readAllStoredExpansions();
    const groups = Object.keys(state.groups);
    const nodes = Object.keys(state.nodes);
    if (groups.length === 0 && nodes.length === 0) {
      delete all[projectKey];
    } else {
      all[projectKey] = { groups, nodes };
    }
    window.localStorage.setItem(EXPANDED_TREE_STORAGE_KEY, JSON.stringify(all));
  } catch {
    // Ignore unavailable or quota-limited localStorage.
  }
}

export interface SessionsPaneProps {
  projectKey?: string;
  projectName?: string;
  summary?: ProjectSessionsSummary;
  availableRoles: string[];
  sessions: WebSessionSummary[];
  totalMatching: number;
  totalGroups: number;
  hasMore: boolean;
  isLoading: boolean;
  isFetchingNextPage: boolean;
  isNotFound: boolean;
  errorMessage?: string;
  refreshErrorMessage?: string;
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
  onLoadMore: () => void;
}

export function SessionsPane({
  projectKey,
  projectName,
  summary,
  availableRoles,
  sessions,
  totalMatching,
  totalGroups,
  hasMore,
  isLoading,
  isFetchingNextPage,
  isNotFound,
  errorMessage,
  refreshErrorMessage,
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
  onLoadMore,
}: SessionsPaneProps) {
  const effectiveAppliedQuery = (appliedSearchQuery ?? searchInput).trim();
  const appliedFilterKey = `${effectiveAppliedQuery}\0${statusFilter ?? ''}\0${roleFilter ?? ''}`;

  const [prevProjectKey, setPrevProjectKey] = useState(projectKey);
  const [prevAppliedFilterKey, setPrevAppliedFilterKey] = useState(appliedFilterKey);
  const [prevSelectedSessionId, setPrevSelectedSessionId] = useState(selectedSessionId);
  const [savedExpansion, setSavedExpansion] = useState<ProjectExpansionState>(() =>
    readProjectExpansion(projectKey),
  );
  const [collapsedSelectedGroups, setCollapsedSelectedGroups] = useState<Record<string, true>>({});
  const [collapsedSelectedNodes, setCollapsedSelectedNodes] = useState<Record<string, true>>({});
  const [filterGroupOverrides, setFilterGroupOverrides] = useState<Record<string, boolean>>({});
  const [filterNodeOverrides, setFilterNodeOverrides] = useState<Record<string, boolean>>({});

  const hasFilterInputs = Boolean(searchInput.trim() || statusFilter || roleFilter);
  const hasAppliedFilters = Boolean(effectiveAppliedQuery || statusFilter || roleFilter);
  const roleOptions = availableRoles.map((role) => ({ value: role, label: role }));

  const groups = useMemo(() => buildSessionTrees(sessions), [sessions]);
  const selectedPath = useMemo(
    () => findSessionAncestorPath(groups, selectedSessionId),
    [groups, selectedSessionId],
  );

  if (prevProjectKey !== projectKey) {
    setPrevProjectKey(projectKey);
    setPrevAppliedFilterKey(appliedFilterKey);
    setPrevSelectedSessionId(selectedSessionId);
    setSavedExpansion(readProjectExpansion(projectKey));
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
    return selectedPath.rootOrchestratorId === groupId && !collapsedSelectedGroups[groupId];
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
      const next: ProjectExpansionState = { groups: nextGroups, nodes: prev.nodes };
      saveProjectExpansion(projectKey, next);
      return next;
    });
    if (selectedPath.rootOrchestratorId === groupId) {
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
      const next: ProjectExpansionState = { groups: prev.groups, nodes: nextNodes };
      saveProjectExpansion(projectKey, next);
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
                {session.status}
              </Tag>
              {session.outcome ? (
                <Tag color={sessionOutcomeColor(session.outcome)} className="sf-mini-tag">
                  {session.outcome}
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
              <span className="sf-item-path" title={session.cwd}>
                {session.cwd}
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
        <div className="sf-pane-title-row">
          <span className="sf-pane-title" title={projectName}>
            {projectName ? `Sessions · ${projectName}` : 'Sessions'}
          </span>
          {summary ? (
            <span className="sf-muted sf-count-caption">
              {totalMatching} / {summary.total}
            </span>
          ) : null}
        </div>

        {summary ? (
          <section className="sf-summary-strip" aria-label="Project summary counts">
            <Tag className="sf-mini-tag">Total: {summary.total}</Tag>
            <Tag color={summary.active > 0 ? 'processing' : 'default'} className="sf-mini-tag">
              Active: {summary.active}
            </Tag>
            <Tag color={summary.errored > 0 ? 'error' : 'default'} className="sf-mini-tag">
              Errored: {summary.errored}
            </Tag>
            <Tag color={summary.faulted > 0 ? 'warning' : 'default'} className="sf-mini-tag">
              Faulted: {summary.faulted}
            </Tag>
          </section>
        ) : null}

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
        {!isNotFound && !errorMessage && refreshErrorMessage ? (
          <Alert
            type="warning"
            banner
            showIcon
            title="Refresh failed — showing cached sessions"
            description={refreshErrorMessage}
          />
        ) : null}
        {isNotFound ? (
          <div className="sf-empty-pad">
            <Alert
              type="warning"
              showIcon
              title="Project not found"
              description={
                errorMessage ??
                'The requested project does not exist. Select another project from the project list.'
              }
            />
          </div>
        ) : isLoading ? (
          <div className="sf-center-pad">
            <Spin />
          </div>
        ) : errorMessage ? (
          <div className="sf-empty-pad">
            <Alert
              type="error"
              showIcon
              title="Failed to load sessions"
              description={errorMessage}
            />
          </div>
        ) : groups.length === 0 ? (
          <div className="sf-empty-pad">
            <Empty
              image={Empty.PRESENTED_IMAGE_SIMPLE}
              description={
                hasAppliedFilters
                  ? 'No matching sessions for the current filters.'
                  : 'No sessions in this project yet.'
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
          <>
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

            {hasMore ? (
              <div className="sf-load-more">
                <Button size="small" loading={isFetchingNextPage} onClick={onLoadMore} block>
                  Load older sessions ({groups.length} of {totalGroups} orchestrators)
                </Button>
              </div>
            ) : null}
          </>
        )}
      </div>
    </section>
  );
}
