import { ClearOutlined, SearchOutlined, WarningOutlined } from '@ant-design/icons';
import { Alert, Button, Empty, Input, Select, Spin, Tag } from 'antd';
import type { ProjectSessionsSummary, WebSessionStatus, WebSessionSummary } from '../api/types';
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

export interface SessionsPaneProps {
  projectName?: string;
  summary?: ProjectSessionsSummary;
  availableRoles: string[];
  sessions: WebSessionSummary[];
  totalMatching: number;
  hasMore: boolean;
  isLoading: boolean;
  isFetchingNextPage: boolean;
  isNotFound: boolean;
  errorMessage?: string;
  refreshErrorMessage?: string;
  selectedSessionId?: string;
  searchInput: string;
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
  projectName,
  summary,
  availableRoles,
  sessions,
  totalMatching,
  hasMore,
  isLoading,
  isFetchingNextPage,
  isNotFound,
  errorMessage,
  refreshErrorMessage,
  selectedSessionId,
  searchInput,
  statusFilter,
  roleFilter,
  onSearchChange,
  onStatusChange,
  onRoleChange,
  onResetFilters,
  onSelectSession,
  onLoadMore,
}: SessionsPaneProps) {
  const hasActiveFilters = Boolean(searchInput.trim() || statusFilter || roleFilter);

  const roleOptions = availableRoles.map((role) => ({ value: role, label: role }));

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
          {hasActiveFilters ? (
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
        ) : sessions.length === 0 ? (
          <div className="sf-empty-pad">
            <Empty
              image={Empty.PRESENTED_IMAGE_SIMPLE}
              description={
                hasActiveFilters
                  ? 'No matching sessions for the current filters.'
                  : 'No sessions in this project yet.'
              }
            >
              {hasActiveFilters ? (
                <Button size="small" onClick={onResetFilters}>
                  Clear filters
                </Button>
              ) : null}
            </Empty>
          </div>
        ) : (
          <>
            <ul className="sf-list">
              {sessions.map((session) => {
                const isSelected = session.id === selectedSessionId;
                return (
                  <li key={session.id}>
                    <button
                      type="button"
                      aria-current={isSelected ? 'true' : undefined}
                      className={`sf-list-item${isSelected ? ' sf-list-item-active' : ''}`}
                      onClick={() => onSelectSession(session.id)}
                    >
                      <div className="sf-item-top">
                        <span className="sf-sess-id">{session.id}</span>
                        <span
                          className="sf-item-time"
                          title={formatTimestamp(session.latest_activity_at)}
                        >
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
                      </div>

                      {session.description ? (
                        <div className="sf-sess-desc" title={session.description}>
                          {session.description}
                        </div>
                      ) : null}

                      <div className="sf-sess-meta">
                        <span title={`Initiator: ${session.initiator}`}>
                          by {session.initiator}
                        </span>
                        <span className="sf-item-path" title={session.cwd}>
                          {session.cwd}
                        </span>
                      </div>
                    </button>
                  </li>
                );
              })}
            </ul>

            {hasMore ? (
              <div className="sf-load-more">
                <Button size="small" loading={isFetchingNextPage} onClick={onLoadMore} block>
                  Load older sessions ({sessions.length} of {totalMatching})
                </Button>
              </div>
            ) : null}
          </>
        )}
      </div>
    </section>
  );
}
