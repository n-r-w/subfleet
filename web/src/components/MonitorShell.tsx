import { useInfiniteQuery, useQuery, useQueryClient } from '@tanstack/react-query';
import { Alert, Drawer, Empty, Spin, Splitter } from 'antd';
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
import {
  deriveActiveWorkflow,
  mergeSessionDetailSnapshot,
  visibleTranscriptEntries,
} from '../state/sessionCache';
import type { ThemeMode } from '../state/theme';
import { useLinkedEntries } from '../state/useAvailableFiles';
import {
  PROJECT_SESSIONS_QUERY_KEY,
  PROJECTS_QUERY_KEY,
  sessionDetailQueryKey,
  useWebStream,
} from '../state/useWebStream';
import { FileViewerDrawer } from './fileviewer/FileViewerDrawer';
import type { FileRequest, FileTarget } from './fileviewer/linkText';
import { ProjectsPane } from './ProjectsPane';
import { SessionHeader } from './SessionHeader';
import { SessionsPane } from './SessionsPane';
import { TopBar } from './TopBar';
import { TranscriptView } from './TranscriptView';

const SESSIONS_PAGE_SIZE = 20;
const NARROW_MEDIA_QUERY = '(max-width: 991px)';
const PANE_WIDTHS_STORAGE_KEY = 'subfleet:pane-widths:v1';
const DEFAULT_PROJECTS_WIDTH = 245;
const DEFAULT_SESSIONS_WIDTH = 320;
const MIN_PROJECTS_WIDTH = 180;
const MIN_SESSIONS_WIDTH = 240;
const MIN_DETAIL_WIDTH = 320;

function readStoredPaneWidths(): [number, number] {
  try {
    const raw = window.localStorage.getItem(PANE_WIDTHS_STORAGE_KEY);
    if (!raw) {
      return [DEFAULT_PROJECTS_WIDTH, DEFAULT_SESSIONS_WIDTH];
    }
    const parsed: unknown = JSON.parse(raw);
    if (
      Array.isArray(parsed) &&
      parsed.length === 2 &&
      typeof parsed[0] === 'number' &&
      typeof parsed[1] === 'number' &&
      Number.isFinite(parsed[0]) &&
      Number.isFinite(parsed[1]) &&
      parsed[0] >= MIN_PROJECTS_WIDTH &&
      parsed[1] >= MIN_SESSIONS_WIDTH
    ) {
      return [parsed[0], parsed[1]];
    }
  } catch {
    // Ignore unavailable or corrupt localStorage.
  }
  return [DEFAULT_PROJECTS_WIDTH, DEFAULT_SESSIONS_WIDTH];
}

function saveStoredPaneWidths(widths: [number, number]): void {
  try {
    window.localStorage.setItem(PANE_WIDTHS_STORAGE_KEY, JSON.stringify(widths));
  } catch {
    // Ignore storage quota or privacy-mode errors.
  }
}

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

  const [fileStack, setFileStack] = useState<(FileRequest | FileTarget)[]>([]);
  const [fileSession, setFileSession] = useState(sessionId);
  if (fileSession !== sessionId) {
    setFileSession(sessionId);
    setFileStack([]);
  }
  const [filterProjectKey, setFilterProjectKey] = useState(projectKey);
  const [searchInput, setSearchInput] = useState('');
  const [debouncedQuery, setDebouncedQuery] = useState('');
  const [statusFilter, setStatusFilter] = useState<WebSessionStatus | undefined>(undefined);
  const [roleFilter, setRoleFilter] = useState<string | undefined>(undefined);
  const [projectsDrawerOpen, setProjectsDrawerOpen] = useState(false);
  const [sessionsDrawerOpen, setSessionsDrawerOpen] = useState(false);
  const [paneWidths, setPaneWidths] = useState<[number, number]>(readStoredPaneWidths);

  const handleSplitterResize = useCallback((sizes: number[]) => {
    const projectsSize = sizes[0];
    const sessionsSize = sizes[1];
    if (
      typeof projectsSize === 'number' &&
      typeof sessionsSize === 'number' &&
      projectsSize >= MIN_PROJECTS_WIDTH &&
      sessionsSize >= MIN_SESSIONS_WIDTH
    ) {
      setPaneWidths([projectsSize, sessionsSize]);
    }
  }, []);

  const handleSplitterResizeEnd = useCallback((sizes: number[]) => {
    const projectsSize = sizes[0];
    const sessionsSize = sizes[1];
    if (
      typeof projectsSize === 'number' &&
      typeof sessionsSize === 'number' &&
      projectsSize >= MIN_PROJECTS_WIDTH &&
      sessionsSize >= MIN_SESSIONS_WIDTH
    ) {
      const rounded: [number, number] = [Math.round(projectsSize), Math.round(sessionsSize)];
      setPaneWidths(rounded);
      saveStoredPaneWidths(rounded);
    }
  }, []);

  const handleSplitterDoubleClick = useCallback((index: number) => {
    setPaneWidths((prev) => {
      const next: [number, number] =
        index === 0 ? [DEFAULT_PROJECTS_WIDTH, prev[1]] : [prev[0], DEFAULT_SESSIONS_WIDTH];
      saveStoredPaneWidths(next);
      return next;
    });
  }, []);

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
  const detailNotFound =
    sessionDetailQuery.error instanceof ApiError && sessionDetailQuery.error.status === 404;

  // A quiet cached transcript may still contain expired native links. Refresh only on entry.
  useEffect(() => {
    if (!sessionId) return;
    const queryKey = sessionDetailQueryKey(sessionId);
    const cached = queryClient.getQueryData<SessionDetailCache>(queryKey);
    if (
      cached?.entryIndices.some((index) => {
        const entry = cached.entriesByIndex[index];
        return entry?.file_links?.length || entry?.tool_args?.some((arg) => arg.file_links?.length);
      })
    ) {
      void queryClient.refetchQueries({ queryKey, exact: true }, { cancelRefetch: false });
    }
  }, [queryClient, sessionId]);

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
    sessionDetailReady: Boolean(
      sessionId && sessionDetail?.session.id === sessionId && !detailNotFound,
    ),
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
  const linkedEntries = useLinkedEntries(visibleEntries);
  const activeWorkflow = useMemo(() => deriveActiveWorkflow(visibleEntries), [visibleEntries]);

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

  const sessionIsNotFound = isSessionMissing || detailNotFound;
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
        <SessionHeader
          session={sessionDetail.session}
          activeWorkflow={activeWorkflow}
          onSelectSession={handleSelectSession}
        />
        <TranscriptView
          onOpenFile={(request) => setFileStack([request])}
          sessionId={sessionDetail.session.id}
          lastEventSeq={sessionDetail.last_event_seq}
          entries={linkedEntries}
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

      <FileViewerDrawer
        request={fileStack.at(-1)}
        onNavigateFile={(target) => setFileStack((stack) => [...stack, target])}
        onBack={
          fileStack.length > 1 ? () => setFileStack((stack) => stack.slice(0, -1)) : undefined
        }
        isNarrow={isNarrow}
        onClose={() => setFileStack([])}
        refetch={sessionDetailQuery.refetch}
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
        <main className="sf-desktop-main">
          <Splitter
            className="sf-desktop-splitter"
            onResize={handleSplitterResize}
            onResizeEnd={handleSplitterResizeEnd}
            onDraggerDoubleClick={handleSplitterDoubleClick}
          >
            <Splitter.Panel
              size={paneWidths[0]}
              min={MIN_PROJECTS_WIDTH}
              max="40%"
              className="sf-splitter-panel"
            >
              {projectsPaneNode}
            </Splitter.Panel>
            <Splitter.Panel
              size={paneWidths[1]}
              min={MIN_SESSIONS_WIDTH}
              max="55%"
              className="sf-splitter-panel"
            >
              {sessionsPaneNode}
            </Splitter.Panel>
            <Splitter.Panel min={MIN_DETAIL_WIDTH} className="sf-splitter-panel">
              <section className="sf-pane sf-detail-pane" aria-label="Session detail">
                {renderDetailPane()}
              </section>
            </Splitter.Panel>
          </Splitter>
        </main>
      )}
    </div>
  );
}
