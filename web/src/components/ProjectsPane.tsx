import { SearchOutlined } from '@ant-design/icons';
import { Alert, Button, Empty, Input, Spin, Tag } from 'antd';
import { useMemo, useState } from 'react';
import type { ProjectSummary } from '../api/types';
import { formatShortTime, formatTimestamp } from '../utils/format';

export interface ProjectsPaneProps {
  projects: ProjectSummary[];
  selectedProjectKey?: string;
  isLoading: boolean;
  errorMessage?: string;
  refreshErrorMessage?: string;
  onSelectProject: (projectKey: string) => void;
}

export function ProjectsPane({
  projects,
  selectedProjectKey,
  isLoading,
  errorMessage,
  refreshErrorMessage,
  onSelectProject,
}: ProjectsPaneProps) {
  const [filterQuery, setFilterQuery] = useState('');
  const normalizedQuery = filterQuery.trim().toLowerCase();

  const filteredProjects = useMemo(() => {
    if (!normalizedQuery) {
      return projects;
    }
    return projects.filter(
      (project) =>
        project.name.toLowerCase().includes(normalizedQuery) ||
        project.path.toLowerCase().includes(normalizedQuery),
    );
  }, [projects, normalizedQuery]);

  return (
    <section className="sf-pane" aria-label="Projects">
      <div className="sf-pane-head">
        <div className="sf-pane-title-row">
          <span className="sf-pane-title">Projects</span>
          <Tag>
            {normalizedQuery ? `${filteredProjects.length} / ${projects.length}` : projects.length}
          </Tag>
        </div>
        <Input
          size="small"
          allowClear
          prefix={<SearchOutlined />}
          placeholder="Filter projects..."
          value={filterQuery}
          onChange={(event) => setFilterQuery(event.target.value)}
          aria-label="Filter projects"
        />
      </div>

      <div className="sf-scroll">
        {!errorMessage && refreshErrorMessage ? (
          <Alert
            type="warning"
            banner
            showIcon
            title="Refresh failed — showing cached projects"
            description={refreshErrorMessage}
          />
        ) : null}
        {isLoading ? (
          <div className="sf-center-pad">
            <Spin />
          </div>
        ) : errorMessage ? (
          <div className="sf-empty-pad">
            <Alert
              type="error"
              showIcon
              title="Failed to load projects"
              description={errorMessage}
            />
          </div>
        ) : projects.length === 0 ? (
          <div className="sf-empty-pad">
            <Empty
              image={Empty.PRESENTED_IMAGE_SIMPLE}
              description="No projects or sessions recorded yet."
            />
          </div>
        ) : filteredProjects.length === 0 ? (
          <div className="sf-empty-pad">
            <Empty image={Empty.PRESENTED_IMAGE_SIMPLE} description="No matching projects.">
              <Button size="small" onClick={() => setFilterQuery('')}>
                Clear filter
              </Button>
            </Empty>
          </div>
        ) : (
          <ul className="sf-list">
            {filteredProjects.map((project) => {
              const isSelected = project.key === selectedProjectKey;
              return (
                <li key={project.key}>
                  <button
                    type="button"
                    aria-current={isSelected ? 'true' : undefined}
                    className={`sf-list-item${isSelected ? ' sf-list-item-active' : ''}`}
                    onClick={() => onSelectProject(project.key)}
                  >
                    <div className="sf-item-top">
                      <span className="sf-item-name" title={project.name}>
                        {project.name}
                      </span>
                      <Tag className="sf-mini-tag">{project.kind}</Tag>
                    </div>

                    <div className="sf-item-path" title={project.path}>
                      {project.path}
                    </div>

                    <div className="sf-item-badges">
                      <Tag className="sf-mini-tag">{project.total_count} total</Tag>
                      {project.active_count > 0 ? (
                        <Tag color="processing" className="sf-mini-tag">
                          {project.active_count} active
                        </Tag>
                      ) : null}
                      {project.error_count > 0 ? (
                        <Tag color="error" className="sf-mini-tag">
                          {project.error_count} err
                        </Tag>
                      ) : null}
                      {project.fault_count > 0 ? (
                        <Tag color="warning" className="sf-mini-tag">
                          {project.fault_count} fault
                        </Tag>
                      ) : null}
                      <span
                        className="sf-item-time"
                        title={formatTimestamp(project.latest_activity_at)}
                      >
                        {formatShortTime(project.latest_activity_at)}
                      </span>
                    </div>
                  </button>
                </li>
              );
            })}
          </ul>
        )}
      </div>
    </section>
  );
}
