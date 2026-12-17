import { useInfiniteQuery, useQuery, useQueryClient } from '@tanstack/react-query';
import { Alert, Drawer, Empty, Spin } from 'antd';
import { useCallback, useEffect, useMemo, useState } from 'react';
import { useNavigate, useParams } from 'react-router';
import {
  ApiError,
  fetchProjectSessions,
  fetchProjects,
  fetchSessionDetail,
  postReload,
} from '../api/client';
import type { SessionDetailCache, WebSessionStatus, WebSessionSummary } from '../api/types';
import { mergeSessionDetailSnapshot, visibleTranscriptEntries } from '../state/sessionCache';
import type { ThemeMode } from '../state/theme';
import {
  PROJECT_SESSIONS_QUERY_KEY,
  PROJECTS_QUERY_KEY,
  sessionDetailQueryKey,
  useWebStream,
} from '../state/useWebStream';
import { ProjectsPane } from './ProjectsPane';
import { SessionHeader } from './SessionHeader';
import { SessionsPane } from './SessionsPane';
import { TopBar } from './TopBar';
import { TranscriptView } from './TranscriptView';

const SESSIONS_PAGE_SIZE = 20;
const NARROW_MEDIA_QUERY = '(max-width: 991px)';

function useIsNarrowViewport(): boolean {
  const [isNarrow, setIsNarrow] = useState<boolean>(() => {
    if (typeof window === 'undefined' || typeof window.matchMedia !== 'function') {
      return false;
    }
    return window.matchMedia(NARROW_MEDIA_QUERY).matches;
  });

  useEffect(() => {
    if (typeof window === 'undefined' || typeof window.matchMedia !== 'function') {
      return;
    }
    const mq = window.matchMedia(NARROW_MEDIA_QUERY);
    const update = () => setIsNarrow(mq.matches);
    update();
    mq.addEventListener('change', update);
    return () => mq.removeEventListener('change', update);
  }, []);

  return isNarrow;
}

export interface MonitorShellProps {
  themeMode: ThemeMode;
  onToggleTheme: () => void;
}

export function MonitorShell({ themeMode, onToggleTheme }: MonitorShellProps) {
  const { projectKey, sessionId } = useParams<{ projectKey?: string; sessionId?: string }>();
  const navigate = useNavigate();
  const queryClient = useQueryClient();
  const isNarrow = useIsNarrowViewport();

  const [filterProjectKey, setFilterProjectKey] = useState(projectKey);
  const [searchInput, setSearchInput] = useState('');
  const [debouncedQuery, setDebouncedQuery] = useState('');
  const [statusFilter, setStatusFilter] = useState<WebSessionStatus | undefined>(undefined);
  const [roleFilter, setRoleFilter] = useState<string | undefined>(undefined);
  const [projectsDrawerOpen, setProjectsDrawerOpen] = useState(false);
  const [sessionsDrawerOpen, setSessionsDrawerOpen] = useState(false);

  // Reset filters when switching projects so previous filters do not hide another project's sessions.
  if (filterProjectKey !== projectKey) {
    setFilterProjectKey(projectKey);
    setSearchInput('');
    setDebouncedQuery('');
    setStatusFilter(undefined);
    setRoleFilter(undefined);
  }

  useEffect(() => {
    const trimmed = searchInput.trim();
    if (!trimmed) {
      setDebouncedQuery('');
      return;
    }
    const timer = setTimeout(() => setDebouncedQuery(trimmed), 200);
    return () => clearTimeout(timer);
  }, [searchInput]);

  const projectsQuery = useQuery({
    queryKey: [...PROJECTS_QUERY_KEY],
    queryFn: ({ signal }) => fetchProjects(signal),
  });

  const projects = projectsQuery.data?.projects ?? [];

  // Auto-select first project on root route `/` once projects exist (`SCN.01`, `SCN.02`).
  useEffect(() => {
    if (!projectKey && !sessionId && projects.length > 0) {
      const first = projects[0];
      if (first) {
        void navigate(`/projects/${encodeURIComponent(first.key)}`, { replace: true });
      }
    }
  }, [navigate, projectKey, projects, sessionId]);

  const sessionDetailQuery = useQuery({
    queryKey: sessionId ? sessionDetailQueryKey(sessionId) : (['sessionDetail', null] as const),
    enabled: Boolean(sessionId),
    staleTime: Infinity,
    refetchOnWindowFocus: false,
    refetchOnReconnect: false,
    retry: (failureCount, error) => {
      if (error instanceof ApiError && (error.status === 404 || error.status === 400)) {
        return false;
      }
      return failureCount < 1;
    },
    queryFn: async ({ signal }) => {
      if (!sessionId) {
        throw new Error('session id is required');
      }
      const raw = await fetchSessionDetail(sessionId, signal);
      const existing = queryClient.getQueryData<SessionDetailCache>(
        sessionDetailQueryKey(sessionId),
      );
      return mergeSessionDetailSnapshot(existing, raw);
    },
  });

  const sessionDetail = sessionDetailQuery.data;

  // Reconcile canonical project URL for `/sessions/:sessionId` and mismatched `/projects/:projectKey/sessions/:sessionId`.
  useEffect(() => {
    if (!sessionId || !sessionDetail) {
      return;
    }
    if (!projectKey || projectKey !== sessionDetail.project_key) {
      void navigate(
        `/projects/${encodeURIComponent(sessionDetail.project_key)}/sessions/${encodeURIComponent(sessionId)}`,
        { replace: true },
      );
    }
  }, [navigate, projectKey, sessionDetail, sessionId]);

  const activeProjectKey = projectKey ?? sessionDetail?.project_key;

  const sessionsQuery = useInfiniteQuery({
    queryKey: [
      ...PROJECT_SESSIONS_QUERY_KEY,
      activeProjectKey ?? '',
      { status: statusFilter ?? '', role: roleFilter ?? '', q: debouncedQuery },
    ],
    enabled: Boolean(activeProjectKey),
    initialPageParam: 0,
    retry: (failureCount, error) => {
      if (error instanceof ApiError && (error.status === 404 || error.status === 400)) {
        return false;
      }
      return failureCount < 1;
    },
    queryFn: ({ pageParam, signal }) => {
      if (!activeProjectKey) {
        throw new Error('project key is required');
      }
      return fetchProjectSessions(
        activeProjectKey,
        {
          status: statusFilter,
          role: roleFilter,
          q: debouncedQuery || undefined,
          limit: SESSIONS_PAGE_SIZE,
          offset: pageParam > 0 ? pageParam : undefined,
        },
        signal,
      );
    },
    getNextPageParam: (lastPage, allPages) => {
      if (!lastPage.has_more) {
        return undefined;
      }
      return allPages.length * SESSIONS_PAGE_SIZE;
    },
  });

  const { connectionState, isSessionMissing, reconnectNow } = useWebStream({
    sessionId,
    sessionDetailReady: Boolean(sessionId && sessionDetailQuery.isSuccess && sessionDetail),
  });

  const sessions = useMemo<WebSessionSummary[]>(() => {
    const pages = sessionsQuery.data?.pages ?? [];
    const seen = new Set<string>();
    const merged: WebSessionSummary[] = [];
    for (const page of pages) {
      for (const item of page.sessions) {
        if (!seen.has(item.id)) {
          seen.add(item.id);
          merged.push(item);
        }
      }
    }
    return merged;
  }, [sessionsQuery.data?.pages]);

  const firstSessionsPage = sessionsQuery.data?.pages[0];
  const lastSessionsPage = sessionsQuery.data?.pages[sessionsQuery.data.pages.length - 1];

  const selectedProject = useMemo(
    () => projects.find((item) => item.key === activeProjectKey) ?? firstSessionsPage?.project,
    [activeProjectKey, firstSessionsPage?.project, projects],
  );

  const visibleEntries = useMemo(() => visibleTranscriptEntries(sessionDetail), [sessionDetail]);

  const handleSelectProject = useCallback(
    (key: string) => {
      setProjectsDrawerOpen(false);
      void navigate(`/projects/${encodeURIComponent(key)}`);
    },
    [navigate],
  );

  const handleSelectSession = useCallback(
    (id: string) => {
      setSessionsDrawerOpen(false);
      if (activeProjectKey) {
        void navigate(
          `/projects/${encodeURIComponent(activeProjectKey)}/sessions/${encodeURIComponent(id)}`,
        );
      } else {
        void navigate(`/sessions/${encodeURIComponent(id)}`);
      }
    },
    [activeProjectKey, navigate],
  );

  const handleResetFilters = useCallback(() => {
    setSearchInput('');
    setDebouncedQuery('');
    setStatusFilter(undefined);
    setRoleFilter(undefined);
  }, []);

  const hasProjectsData = Boolean(projectsQuery.data);
  const projectsErrorMessage =
    projectsQuery.error instanceof Error ? projectsQuery.error.message : undefined;
  const projectsBlockingError = hasProjectsData ? undefined : projectsErrorMessage;
  const projectsRefreshError =
    hasProjectsData && connectionState !== 'disconnected' ? projectsErrorMessage : undefined;

  const hasSessionsData = Boolean(sessionsQuery.data);
  const sessionsIsNotFound =
    sessionsQuery.error instanceof ApiError && sessionsQuery.error.status === 404;
  const sessionsErrorMessage =
    sessionsQuery.error instanceof Error ? sessionsQuery.error.message : undefined;
  const sessionsBlockingError = hasSessionsData ? undefined : sessionsErrorMessage;
  const sessionsRefreshError =
    hasSessionsData && !sessionsIsNotFound && connectionState !== 'disconnected'
      ? sessionsErrorMessage
      : undefined;

  const sessionIsNotFound =
    isSessionMissing ||
    (sessionDetailQuery.error instanceof ApiError && sessionDetailQuery.error.status === 404);
  const sessionErrorMessage =
    sessionDetailQuery.error instanceof Error ? sessionDetailQuery.error.message : undefined;

  const projectsPaneNode = (
    <ProjectsPane
      projects={projects}
      selectedProjectKey={activeProjectKey}
      isLoading={projectsQuery.isLoading}
      errorMessage={projectsBlockingError}
      refreshErrorMessage={projectsRefreshError}
      onSelectProject={handleSelectProject}
    />
  );

  const sessionsPaneNode = activeProjectKey ? (
    <SessionsPane
      projectKey={activeProjectKey}
      projectName={selectedProject?.name}
      summary={firstSessionsPage?.summary}
      availableRoles={firstSessionsPage?.available_roles ?? []}
      sessions={sessions}
      totalMatching={lastSessionsPage?.total_matching ?? 0}
      totalGroups={lastSessionsPage?.total_groups ?? 0}
      hasMore={Boolean(sessionsQuery.hasNextPage)}
      isLoading={sessionsQuery.isLoading}
      isFetchingNextPage={sessionsQuery.isFetchingNextPage}
      isNotFound={sessionsIsNotFound}
      errorMessage={sessionsBlockingError}
      refreshErrorMessage={sessionsRefreshError}
      selectedSessionId={sessionId}
      searchInput={searchInput}
      appliedSearchQuery={debouncedQuery}
      statusFilter={statusFilter}
      roleFilter={roleFilter}
      onSearchChange={setSearchInput}
      onStatusChange={setStatusFilter}
      onRoleChange={setRoleFilter}
      onResetFilters={handleResetFilters}
      onSelectSession={handleSelectSession}
      onLoadMore={() => {
        void sessionsQuery.fetchNextPage();
      }}
    />
  ) : (
    <section className="sf-pane" aria-label="Sessions">
      <div className="sf-pane-head">
        <span className="sf-pane-title">Sessions</span>
      </div>
      <div className="sf-empty-pad">
        <Empty
          image={Empty.PRESENTED_IMAGE_SIMPLE}
          description={
            projects.length === 0
              ? 'Sessions will appear here once a subagent starts.'
              : 'Select a project to view its sessions.'
          }
        />
      </div>
    </section>
  );

  const renderDetailPane = () => {
    if (!sessionId) {
      if (projects.length === 0 && !projectsQuery.isLoading && !projectKey) {
        return (
          <div className="sf-center-pad">
            <Empty description="No projects or sessions exist yet. Start a subagent session to begin monitoring in real time." />
          </div>
        );
      }
      return (
        <div className="sf-center-pad">
          <Empty description="Select a session to inspect its metadata and chronological transcript." />
        </div>
      );
    }

    if (sessionIsNotFound) {
      return (
        <div className="sf-empty-pad">
          <Alert
            type="warning"
            showIcon
            title="Session not found or unavailable"
            description={
              sessionErrorMessage ??
              `Session "${sessionId}" does not exist or is no longer available. Choose another session or project from the navigation panel.`
            }
          />
        </div>
      );
    }

    if (sessionDetailQuery.isLoading) {
      return (
        <div className="sf-center-pad">
          <Spin size="large" />
        </div>
      );
    }

    if (sessionErrorMessage && !sessionDetail) {
      return (
        <div className="sf-empty-pad">
          <Alert
            type="error"
            showIcon
            title="Failed to load session"
            description={sessionErrorMessage}
          />
        </div>
      );
    }

    if (!sessionDetail) {
      return null;
    }

    return (
      <>
        <SessionHeader session={sessionDetail.session} onSelectSession={handleSelectSession} />
        <TranscriptView
          sessionId={sessionDetail.session.id}
          lastEventSeq={sessionDetail.last_event_seq}
          entries={visibleEntries}
          subagentRoles={sessionDetail.subagent_roles}
        />
      </>
    );
  };

  return (
    <div className="sf-app-shell">
      <TopBar
        connectionState={connectionState}
        webMode={projectsQuery.data?.web_mode}
        webAddr={projectsQuery.data?.web_addr}
        themeMode={themeMode}
        onToggleTheme={onToggleTheme}
        onReloadConfig={postReload}
        isNarrow={isNarrow}
        onOpenProjects={() => setProjectsDrawerOpen(true)}
        onOpenSessions={sessionId ? () => setSessionsDrawerOpen(true) : undefined}
        onReconnect={reconnectNow}
        selectedProjectName={selectedProject?.name}
      />

      {isNarrow ? (
        <main className="sf-narrow-main">
          {sessionId ? (
            <section className="sf-pane sf-detail-pane" aria-label="Session detail">
              {renderDetailPane()}
            </section>
          ) : (
            sessionsPaneNode
          )}

          <Drawer
            title="Projects"
            placement="left"
            open={projectsDrawerOpen}
            onClose={() => setProjectsDrawerOpen(false)}
            size="default"
            styles={{
              wrapper: { maxWidth: '88vw' },
              body: { padding: 0, display: 'flex', flexDirection: 'column' },
            }}
          >
            {projectsPaneNode}
          </Drawer>

          {sessionId ? (
            <Drawer
              title={selectedProject ? `Sessions · ${selectedProject.name}` : 'Sessions'}
              placement="left"
              open={sessionsDrawerOpen}
              onClose={() => setSessionsDrawerOpen(false)}
              size="default"
              styles={{
                wrapper: { maxWidth: '88vw' },
                body: { padding: 0, display: 'flex', flexDirection: 'column' },
              }}
            >
              {sessionsPaneNode}
            </Drawer>
          ) : null}
        </main>
      ) : (
        <main className="sf-desktop-grid">
          {projectsPaneNode}
          {sessionsPaneNode}
          <section className="sf-pane sf-detail-pane" aria-label="Session detail">
            {renderDetailPane()}
          </section>
        </main>
      )}
    </div>
  );
}
