import { ArrowLeftOutlined } from '@ant-design/icons';
import { replaceEqualDeep, useQuery, useQueryClient } from '@tanstack/react-query';
import { Alert, Button, Empty, Spin } from 'antd';
import { useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react';
import { useParams } from 'react-router';
import { ApiError, fetchSessionDetail, postReload } from '../api/client';
import type { SessionDetailCache } from '../api/types';
import { mergeSessionDetailSnapshot, visibleTranscriptEntries } from '../state/sessionCache';
import type { ThemeMode } from '../state/theme';
import { useLinkedEntries } from '../state/useAvailableFiles';
import { useOutcomes } from '../state/useOutcomes';
import { usePanels } from '../state/usePanels';
import { useReview } from '../state/useReview';
import { useTask } from '../state/useTask';
import { sessionDetailQueryKey, useWebStream } from '../state/useWebStream';
import { useWorkbench } from '../state/useWorkbench';
import { ChangeList, DiffView, useBranches, useCheckout } from './Changes';
import { Chats } from './Chats';
import { sessionLabel } from './Delegation';
import { FileViewerDrawer } from './fileviewer/FileViewerDrawer';

import type { HistoryPositions } from './History';
import { Launch } from './Launch';
import { Panel } from './Panel';
import { SessionHeader } from './SessionHeader';
import { BranchStop } from './Stop';
import { Inspector, Timeline } from './TaskActivity';

import { TopBar } from './TopBar';
import { type TranscriptPosition, TranscriptView } from './TranscriptView';

export interface MonitorShellProps {
  themeMode: ThemeMode;
  onToggleTheme: () => void;
}

export function MonitorShell({ themeMode, onToggleTheme }: MonitorShellProps) {
  const { taskId, sessionId } = useParams();

  const panels = usePanels();
  const [positions] = useState(() => new Map<string, TranscriptPosition>());
  const review = useRef<HTMLElement>(null);
  const inspectorButton = useRef<HTMLButtonElement>(null);

  const queryClient = useQueryClient();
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
  const {
    query: task,
    loading,
    loadOlder,
    olderError,
    reset,
    confirmed,
    readError,
    onReconnect,
  } = useTask(id);
  const snapshot = task.data;
  const [historyPositions] = useState<HistoryPositions>(() => new Map());
  const { connectionState, reconnectNow } = useWebStream({
    sessionId,
    onReconnect,
    taskId: snapshot?.task.id,
    reset,
  });

  const visibleEntries = useMemo(() => visibleTranscriptEntries(sessionDetail), [sessionDetail]);
  const linkedEntries = useLinkedEntries(visibleEntries);

  const work = useWorkbench(connectionState === 'live', snapshot);
  const { unseen, error } = useOutcomes(snapshot);
  const { chats, activity, overlay, dismiss } = panels;
  const closeOverlay = overlay === 'Chats' ? chats.close : activity.close;
  const failures = [...unseen.values()].filter((label) => label === 'New failure').length;
  const route = useReview(id, sessionId);
  const reviewing = !!sessionId || !!route.path;
  const { branch, remember } = useBranches();
  const root = useCheckout(
    snapshot,
    undefined,
    (activity.visible && route.panel) || (!sessionId && !!route.path),
    remember,
  );
  const member = useCheckout(
    snapshot,
    sessionId,
    route.changes && owner === id && !!owner,
    remember,
  );
  const handleSelectSession = (target: string, showChanges = false) => {
    dismiss();
    route.select(target, showChanges);
  };
  // A verified action can settle without advancing the native session sequence.
  // Don't abort an in-flight read for every new frame; catch up after it returns.
  const summary = snapshot?.sessions.find((session) => session.id === sessionId);
  const selected = sessionDetail?.session;
  // Native output may only be reflected in the snapshot's session summary.
  // Never apply that summary at a newer, unrelated streaming cursor.
  const changed =
    summary &&
    selected &&
    (summary.updated_at !== selected.updated_at ||
      summary.last_activity_at !== selected.last_activity_at ||
      summary.status !== selected.status ||
      summary.waiting !== selected.waiting ||
      summary.has_write_fault !== selected.has_write_fault ||
      replaceEqualDeep(summary.write_fault, selected.write_fault) !== summary.write_fault ||
      replaceEqualDeep(summary.failure, selected.failure) !== summary.failure);
  const cursor = Math.max(
    sessionId ? (snapshot?.history.sessionCursors.get(sessionId) ?? 0) : 0,
    changed ? (snapshot?.snapshotCursor ?? 0) : 0,
  );
  const { refetch, isFetching } = sessionDetailQuery;
  // A live fault can change at the same cursor. A racing detail read can also
  // be newer than the summary: reconcile once per signal, not until equal.
  const requested = useRef<{ cursor: number; summary: typeof summary } | undefined>(undefined);
  useEffect(() => {
    if (!sessionDetail || owner !== id || detailNotFound) return;
    if (sessionDetail.cursor > cursor || (sessionDetail.cursor === cursor && !changed)) {
      requested.current = undefined;
      return;
    }
    const last = requested.current;
    if (isFetching || (last?.cursor === cursor && last.summary === summary)) return;
    requested.current = { cursor, summary };
    void refetch();
  }, [cursor, summary, changed, sessionDetail, owner, id, detailNotFound, isFetching, refetch]);

  const returnFocus = useRef<Element | null>(null);
  useLayoutEffect(() => {
    if (reviewing) {
      returnFocus.current ??= document.activeElement;
      if (sessionId || !review.current?.contains(document.activeElement))
        review.current?.focus({ preventScroll: true });
    } else if (returnFocus.current) {
      const previous = returnFocus.current;
      returnFocus.current = null;
      if (previous instanceof HTMLElement) previous.focus({ preventScroll: true });
      if (document.activeElement === document.body)
        inspectorButton.current?.focus({ preventScroll: true });
    }
  }, [reviewing, sessionId]);
  useEffect(() => {
    function handleEscape(event: KeyboardEvent) {
      if (
        event.key !== 'Escape' ||
        event.defaultPrevented ||
        route.files.length ||
        Array.from(document.querySelectorAll('[role="dialog"]')).some(
          (dialog) =>
            dialog.checkVisibility?.({ visibilityProperty: true }) ?? !dialog.closest('[hidden]'),
        )
      )
        return;
      if (overlay) closeOverlay();
      else if (reviewing) route.close();
    }
    window.addEventListener('keydown', handleEscape);
    return () => window.removeEventListener('keydown', handleEscape);
  });
  const branchChat =
    snapshot?.task.kind === 'managed' && owner === snapshot.task.id && !detailNotFound
      ? snapshot.chat
      : undefined;
  const sessionErrorMessage = sessionDetailQuery.error?.message;
  const renderDetailPane = () => {
    if (taskId && owner && taskId !== owner)
      return <Alert type="error" title="Session belongs to a different chat" />;
    if (detailNotFound) {
      return (
        <div className="sf-empty-pad">
          <Alert
            type="warning"
            showIcon
            title="Session not found or unavailable"
            description={
              sessionErrorMessage ?? 'Choose another session or project from the navigation panel.'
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

    if (route.changes && id)
      return (
        <div className={route.path ? 'sf-split reviewing' : 'sf-split'}>
          <ChangeList
            checkout={member}
            visiblePath={route.root ?? undefined}
            review={route}
            session={sessionId}
            open={(root, path) => route.diff(root, path, sessionId)}
            select={(target) => handleSelectSession(target, true)}
          />
          {route.path && (
            <DiffView
              key={route.path}
              checkout={member}
              task={id}
              session={sessionId}
              review={route}
              theme={themeMode}
            />
          )}
        </div>
      );
    return (
      <>
        {sessionErrorMessage && (
          <div role="alert">
            {sessionErrorMessage}{' '}
            <Button size="small" onClick={() => refetch()}>
              Retry
            </Button>
          </div>
        )}
        <SessionHeader
          session={sessionDetail.session}
          parentLabel={sessionLabel(
            snapshot?.sessions.find((s) => s.id === sessionDetail.session.parent_session_id),
            'Parent session',
          )}
          activeWorkflow={snapshot?.workflows.find(
            (run) => run.session_id === sessionDetail.session.id && run.status === 'active',
          )}
          onSelectSession={handleSelectSession}
        />
        <TranscriptView
          key={sessionId}
          positions={positions}
          onOpenFile={route.openFile}
          onSelect={handleSelectSession}
          history={sessionDetail.history}
          sessionId={sessionDetail.session.id}
          lastEventSeq={sessionDetail.last_event_seq}
          entries={linkedEntries}
          sessions={snapshot?.sessions}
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
        navigation={{
          chats,
          activity,
          inspectorButton,
          unseen: unseen.size,
          failures,
          active: snapshot?.task.active_count ?? 0,
        }}
        sending={work.sending}
      />
      <FileViewerDrawer
        review={route}
        task={snapshot}
        session={owner === id ? sessionDetail : undefined}
        sessionId={sessionId}
        refetch={refetch}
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
            branch={branch}
            launch={<Launch work={work} dismiss={dismiss} />}
            selected={id}
            onSelect={dismiss}
            onNewInProject={work.live ? work.setLaunchIn : undefined}
            unseen={unseen}
            error={error}
          />
        </Panel>
        <main inert={!!overlay}>
          <section className="sf-task" inert={reviewing} key={id}>
            {olderError && <div role="alert">{olderError.message}</div>}
            {readError && (
              <div role="alert">
                {readError.message}{' '}
                <Button size="small" onClick={() => task.refetch()}>
                  Retry
                </Button>
              </div>
            )}
            {!id ? (
              <div className="sf-center-pad">
                <Empty description="Choose a chat to inspect its activity" />
              </div>
            ) : task.isLoading ? (
              <Spin />
            ) : (
              snapshot && (
                <Timeline
                  snapshot={snapshot}
                  work={work}
                  positions={historyPositions}
                  onFile={route.openFile}
                  current={confirmed}
                  onSelect={handleSelectSession}
                  busy={loading}
                  loadOlder={loadOlder}
                />
              )
            )}
          </section>
          {reviewing && (
            <section
              aria-label={sessionId ? 'Session detail' : 'File review'}
              ref={review}
              tabIndex={-1}
              className="sf-review"
            >
              {sessionId && (
                <header className="sf-row">
                  <span className="sf-tabs">
                    <Button
                      size="small"
                      type="text"
                      className="sf-tab"
                      aria-pressed={!route.changes}
                      onClick={() => handleSelectSession(sessionId)}
                    >
                      Session
                    </Button>
                    <Button
                      size="small"
                      type="text"
                      className="sf-tab"
                      aria-pressed={route.changes}
                      onClick={() => handleSelectSession(sessionId, true)}
                    >
                      Changes
                    </Button>
                  </span>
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
                  <span className="sf-review-actions">
                    <Button
                      size="small"
                      icon={<ArrowLeftOutlined aria-hidden="true" />}
                      onClick={route.back}
                    >
                      Back
                    </Button>
                    {route.path && (
                      <Button size="small" aria-label="Close session" onClick={route.close}>
                        ×
                      </Button>
                    )}
                  </span>
                </header>
              )}
              {sessionId
                ? renderDetailPane()
                : id && (
                    <DiffView
                      key={route.path}
                      checkout={root}
                      task={id}
                      review={route}
                      theme={themeMode}
                      back={route.back}
                    />
                  )}
            </section>
          )}
        </main>
        <Panel
          panel={activity}
          inert={overlay === 'Chats'}
          title={
            snapshot && (
              <span className="sf-tabs">
                <Button
                  size="small"
                  aria-label="Show activity"
                  aria-pressed={!route.panel}
                  className="sf-tab"
                  type="text"
                  onClick={() => route.tab(false)}
                >
                  Activity
                </Button>
                <Button
                  size="small"
                  aria-pressed={route.panel}
                  className="sf-tab"
                  type="text"
                  onClick={() => route.tab(true)}
                >
                  Changes
                </Button>
              </span>
            )
          }
        >
          {snapshot && route.panel ? (
            <ChangeList
              checkout={root}
              visiblePath={
                reviewing
                  ? (route.root ?? undefined)
                  : snapshot.task.physical_cwd || snapshot.task.cwd
              }
              review={route}
              open={(checkout, path) => {
                dismiss();
                if (!sessionId && route.root === checkout && route.path === path) {
                  route.close();
                  return;
                }
                route.diff(checkout, path);
              }}
              select={(target) => handleSelectSession(target, true)}
            />
          ) : snapshot ? (
            <Inspector
              key={id}
              snapshot={snapshot}
              selected={sessionId}
              onSelect={(target) => {
                if (target === sessionId && !route.changes) {
                  dismiss();
                  route.close();
                  return;
                }
                handleSelectSession(target);
              }}
            />
          ) : (
            <div className="sf-empty-pad">{id ? 'No activity available' : 'Select a chat'}</div>
          )}
        </Panel>
      </div>
    </div>
  );
}
