import { useQuery, useQueryClient } from '@tanstack/react-query';
import { Alert, Button, Empty, Spin } from 'antd';
import { useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react';
import { useLocation, useNavigate, useParams } from 'react-router';
import { ApiError, fetchSessionDetail, postReload } from '../api/client';
import type { SessionDetailCache } from '../api/types';
import {
  deriveActiveWorkflow,
  mergeSessionDetailSnapshot,
  visibleTranscriptEntries,
} from '../state/sessionCache';
import type { ThemeMode } from '../state/theme';
import { useLinkedEntries } from '../state/useAvailableFiles';
import { useOutcomes } from '../state/useOutcomes';
import { usePanels } from '../state/usePanels';
import { useTask } from '../state/useTask';
import { sessionDetailQueryKey, useWebStream } from '../state/useWebStream';
import { useWorkbench } from '../state/useWorkbench';
import { Chats, taskPath } from './Chats';
import { FileViewerDrawer } from './fileviewer/FileViewerDrawer';
import type { FileRequest, FileTarget } from './fileviewer/linkText';
import type { HistoryPositions } from './History';
import { Launch } from './Launch';
import { Panel } from './Panel';
import { SessionHeader } from './SessionHeader';
import { BranchStop } from './Stop';
import { Inspector, Timeline } from './TaskActivity';

import { TopBar } from './TopBar';
import { type TranscriptPosition, TranscriptView } from './TranscriptView';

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
  const { taskId, sessionId } = useParams();
  const location = useLocation();
  const panels = usePanels();
  const [positions] = useState(() => new Map<string, TranscriptPosition>());
  const review = useRef<HTMLElement>(null);
  const navigate = useNavigate();
  const queryClient = useQueryClient();
  const isNarrow = useIsNarrowViewport();

  const [fileStack, setFileStack] = useState<(FileRequest | FileTarget)[]>([]);
  const [fileSession, setFileSession] = useState(sessionId);
  if (fileSession !== sessionId) {
    setFileSession(sessionId);
    setFileStack([]);
  }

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

  const owner = sessionDetail?.session.root_orchestrator_id;
  const id = taskId || owner;
  const { query: task, loading, loadOlder, olderError, reset } = useTask(id);
  const snapshot = task.data;
  const [historyPositions] = useState<HistoryPositions>(() => new Map());
  const { connectionState, isSessionMissing, reconnectNow } = useWebStream({
    sessionId,
    taskId: !sessionId ? snapshot?.task.id : undefined,
    reset,
    sessionDetailReady: Boolean(
      sessionId && sessionDetail?.session.id === sessionId && !detailNotFound,
    ),
  });

  const visibleEntries = useMemo(() => visibleTranscriptEntries(sessionDetail), [sessionDetail]);
  const linkedEntries = useLinkedEntries(visibleEntries);
  const activeWorkflow = useMemo(() => deriveActiveWorkflow(visibleEntries), [visibleEntries]);

  const work = useWorkbench(connectionState === 'live', snapshot);
  const { unseen, error } = useOutcomes(snapshot);
  const { chats, activity, overlay, dismiss } = panels;
  const closeOverlay = overlay === 'Chats' ? chats.close : activity.close;
  const failures = [...unseen.values()].filter((label) => label === 'New failure').length;
  const handleSelectSession = (target: string) => {
    dismiss();
    if (target === sessionId) return;
    void navigate(`${id ? taskPath(id) : ''}/sessions/${encodeURIComponent(target)}`, {
      state: { fromTask: !!id },
    });
  };
  const closeReview = () => {
    if (location.state?.fromTask) void navigate(-1);
    else void navigate(id ? taskPath(id) : '/', { replace: true });
  };
  useLayoutEffect(() => {
    if (!sessionId) return;
    const previous = document.activeElement;
    review.current?.focus();
    return () => {
      if (previous instanceof HTMLElement) previous.focus({ preventScroll: true });
    };
  }, [sessionId]);
  useEffect(() => {
    function handleEscape(event: KeyboardEvent) {
      if (
        event.key !== 'Escape' ||
        event.defaultPrevented ||
        fileStack.length ||
        document.querySelector('[role="dialog"]')
      )
        return;
      if (overlay) closeOverlay();
      else if (sessionId) closeReview();
    }
    window.addEventListener('keydown', handleEscape);
    return () => window.removeEventListener('keydown', handleEscape);
  });
  const sessionIsNotFound = isSessionMissing || detailNotFound;
  const branchChat =
    snapshot?.task.kind === 'managed' && owner === snapshot.task.id && !sessionIsNotFound
      ? snapshot.chat
      : undefined;
  const sessionErrorMessage = sessionDetailQuery.error?.message;
  const renderDetailPane = () => {
    if (taskId && owner && taskId !== owner)
      return <Alert type="error" title="Session belongs to a different chat" />;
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
          key={sessionId}
          positions={positions}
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
        themeMode={themeMode}
        onToggleTheme={onToggleTheme}
        onReloadConfig={postReload}
        onReconnect={reconnectNow}
        navigation={
          <>
            <Button size="small" aria-expanded={chats.visible} onClick={chats.toggle}>
              Chats
              {unseen.size > 0 && (
                <b data-state={failures ? 'failed' : 'finished'}>
                  {unseen.size} new
                  {failures ? ` · ${failures} failure${failures === 1 ? '' : 's'}` : ''}
                </b>
              )}
            </Button>
            <Button size="small" aria-expanded={activity.visible} onClick={activity.toggle}>
              Activity
              {!activity.visible && snapshot?.task.active_count
                ? ` · ${snapshot.task.active_count}`
                : ''}
            </Button>
          </>
        }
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

      <div className="sf-work" ref={panels.container}>
        {overlay && (
          <button
            type="button"
            aria-label="Dismiss panel"
            className="sf-shade"
            onClick={closeOverlay}
          />
        )}
        <Panel panel={chats} inert={overlay === 'Activity'}>
          <Chats
            launch={<Launch work={work} dismiss={dismiss} />}
            selected={id}
            onSelect={dismiss}
            unseen={unseen}
            error={error}
          />
        </Panel>
        <main inert={!!overlay}>
          <section className="sf-task" inert={!!sessionId} key={id}>
            {olderError && <div role="alert">{olderError.message}</div>}
            {task.error && (
              <div role="alert">
                {task.error.message}{' '}
                <Button size="small" onClick={() => task.refetch()}>
                  Retry
                </Button>
              </div>
            )}
            {!id ? (
              <div className="sf-center-pad">
                <Empty description="Choose a chat to inspect its activity">
                  <Button onClick={chats.toggle} disabled={chats.visible}>
                    Browse chats
                  </Button>
                </Empty>
              </div>
            ) : task.isLoading ? (
              <Spin />
            ) : (
              snapshot && (
                <Timeline
                  snapshot={snapshot}
                  work={work}
                  positions={historyPositions}
                  current={!task.error && !task.isFetching}
                  onSelect={handleSelectSession}
                  busy={loading}
                  loadOlder={loadOlder}
                />
              )
            )}
          </section>
          {sessionId && (
            <section aria-label="Session detail" ref={review} tabIndex={-1} className="sf-review">
              <header className="sf-row">
                <Button size="small" onClick={closeReview}>
                  Back
                </Button>
                <strong>{branchChat ? 'Session' : 'Session · View only'}</strong>
                {branchChat && id && (
                  <BranchStop
                    key={sessionId}
                    work={work}
                    task={id}
                    session={sessionId}
                    onSelect={handleSelectSession}
                    chat={branchChat}
                  />
                )}
                <Button
                  size="small"
                  aria-label="Close session"
                  onClick={() => navigate(id ? taskPath(id) : '/', { replace: true })}
                >
                  ×
                </Button>
              </header>
              {renderDetailPane()}
            </section>
          )}
        </main>
        <Panel panel={activity} inert={overlay === 'Chats'}>
          {snapshot ? (
            <Inspector
              key={id}
              snapshot={snapshot}
              selected={sessionId}
              onSelect={handleSelectSession}
            />
          ) : (
            <div className="sf-empty-pad">{id ? 'No activity available' : 'Select a chat'}</div>
          )}
        </Panel>
      </div>
    </div>
  );
}
