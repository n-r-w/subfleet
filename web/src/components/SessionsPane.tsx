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
  const [groupOverrides, setGroupOverrides] = useState<Record<string, boolean>>({});
  const [nodeOverrides, setNodeOverrides] = useState<Record<string, boolean>>({});

  const hasFilterInputs = Boolean(searchInput.trim() || statusFilter || roleFilter);
  const hasAppliedFilters = Boolean(effectiveAppliedQuery || statusFilter || roleFilter);
  const roleOptions = availableRoles.map((role) => ({ value: role, label: role }));

  const groups = useMemo(() => buildSessionTrees(sessions), [sessions]);
  const selectedPath = useMemo(
    () => findSessionAncestorPath(groups, selectedSessionId),
    [groups, selectedSessionId],
  );
  const anyActiveGroup = useMemo(() => groups.some((group) => group.activeCount > 0), [groups]);

  if (prevProjectKey !== projectKey || prevAppliedFilterKey !== appliedFilterKey) {
    setPrevProjectKey(projectKey);
    setPrevAppliedFilterKey(appliedFilterKey);
    setPrevSelectedSessionId(selectedSessionId);
    setGroupOverrides({});
    setNodeOverrides({});
  } else if (prevSelectedSessionId !== selectedSessionId) {
    setPrevSelectedSessionId(selectedSessionId);
    if (
      selectedPath.rootOrchestratorId &&
      groupOverrides[selectedPath.rootOrchestratorId] === false
    ) {
      const nextGroups = { ...groupOverrides };
      delete nextGroups[selectedPath.rootOrchestratorId];
      setGroupOverrides(nextGroups);
    }
    const staleAncestors = [...selectedPath.ancestorSessionIds].filter(
      (id) => nodeOverrides[id] === false,
    );
    if (staleAncestors.length > 0) {
      const nextNodes = { ...nodeOverrides };
      for (const id of staleAncestors) {
        delete nextNodes[id];
      }
      setNodeOverrides(nextNodes);
    }
  }

  const isGroupExpanded = (groupId: string, index: number, activeCount: number): boolean => {
    const override = groupOverrides[groupId];
    if (override !== undefined) {
      return override;
    }
    if (hasAppliedFilters) {
      return true;
    }
    if (selectedPath.rootOrchestratorId === groupId) {
      return true;
    }
    if (activeCount > 0) {
      return true;
    }
    return !anyActiveGroup && index === 0;
  };

  const isNodeExpanded = (node: SessionTreeNode): boolean => {
    const override = nodeOverrides[node.session.id];
    if (override !== undefined) {
      return override;
    }
    if (selectedPath.ancestorSessionIds.has(node.session.id)) {
      return true;
    }
    if (hasAppliedFilters && node.hasMatchingDescendant) {
      return true;
    }
    return false;
  };

  const toggleGroup = (groupId: string, currentlyExpanded: boolean) => {
    setGroupOverrides((prev) => ({ ...prev, [groupId]: !currentlyExpanded }));
  };

  const toggleNode = (sessionId: string, currentlyExpanded: boolean) => {
    setNodeOverrides((prev) => ({ ...prev, [sessionId]: !currentlyExpanded }));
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
                <span className="sf-tree-dot sf-tree-dot-error" title="Errored child session" />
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
              {groups.map((group, index) => {
                const expanded = isGroupExpanded(
                  group.rootOrchestratorId,
                  index,
                  group.activeCount,
                );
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
                        {group.errorCount > 0 ? (
                          <Tag color="error" className="sf-mini-tag">
                            {group.errorCount} err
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
