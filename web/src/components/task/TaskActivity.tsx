import { CloseOutlined, LoadingOutlined } from '@ant-design/icons';
import { Spin } from 'antd';
import type { ReactNode } from 'react';
import { lazy, memo, Suspense, useLayoutEffect, useMemo, useRef } from 'react';
import { outgoingOwnsFailure } from '../../state/outgoing';
import { projectOutgoing } from '../../state/outgoingProjection';
import type { FileRequest } from '../../state/sourceFiles';
import type { TaskState } from '../../state/taskHistory';
import { useChatCheckout } from '../../state/useChatCheckout';
import { useDelayedValue } from '../../state/useDelayedValue';
import { useOutgoingCue } from '../../state/useOutgoingCue';
import { useSteering } from '../../state/useSteering';
import type { Workbench } from '../../state/useWorkbench';
import { formatCount, stoppedChat } from '../../utils/format';
import type { TaskLifecycle } from '../chats/useTaskLifecycle';
import { Composer } from '../composer/Composer';
import outgoingStyles from '../composer/Outgoing.module.css';
import type { HistoryNavigation } from '../stream/historyCoordinates';
import type { MemoryLanding } from '../stream/useMemoryLanding';
import { History, type HistoryPositions } from '../transcript/History';
import { AcceptanceTime, exceptionLabel, OutgoingRecovery } from '../transcript/OutgoingException';
import { ChunkErrorBoundary, ChunkLoading } from '../ui/ChunkErrorBoundary';
import { IconButton, ViewHeader } from '../ui/ViewHeader';
import { useStop } from './Stop';
import { ChatNotice, TaskHeader } from './TaskHeader';

import '../files/files.css';

// Delegated subagents list and historical footer bars load only when their task state needs them.
const SessionsPane = lazy(() =>
  import('../sessions/SessionsPane').then(({ SessionsPane }) => ({ default: SessionsPane })),
);
const ArchivedBar = lazy(() =>
  import('./ArchivedBar').then(({ ArchivedBar }) => ({ default: ArchivedBar })),
);
const RemovedWorktreeBar = lazy(() =>
  import('./RemovedWorktreeBar').then(({ RemovedWorktreeBar }) => ({
    default: RemovedWorktreeBar,
  })),
);
const SESSIONS_PANE_LOAD_ERROR = 'The subagents panel could not be loaded.';
const FOOTER_BAR_LOAD_ERROR = 'The historical chat footer could not be loaded.';

interface ActivityProps {
  /** Whether the activity surface is shown and may tick. */
  visible?: boolean;
  /** Operator home path used to abbreviate session directories. */
  homePath?: string;
  /** Opens or closes a subagent session from the Inspector. */
  onSelect: (id: string) => void;
}

// Supplies the selected chat's subagent and workflow inventory to the Inspector.
interface InspectorProps extends ActivityProps {
  /** Canonical working directory for the selected chat. */
  workspace?: string;
  /** Delegated subagent sessions belonging to the selected chat. */
  sessions: TaskState['sessions'];
  /** Workflow runs associated with the selected chat. */
  workflows: TaskState['workflows'];
  /** Currently inspected subagent session ID, when open. */
  selected?: string;
}

// Presents the current chat's subagent inventory and active workflows.
export const Inspector = memo(function Inspector({
  visible,
  homePath,
  workspace,
  sessions,
  workflows: runs,
  onSelect,
  selected,
}: InspectorProps) {
  const workflows = useMemo(() => {
    // Task workflows arrive active first, then newest first for each owner.
    const active = new Map<string, TaskState['workflows'][number]>();
    for (const run of runs) {
      if (run.session_id && run.status === 'active' && !active.has(run.session_id))
        active.set(run.session_id, run);
    }
    return active;
  }, [runs]);
  return sessions.length ? (
    <ChunkErrorBoundary errorTitle={SESSIONS_PANE_LOAD_ERROR}>
      <Suspense fallback={<ChunkLoading />}>
        <SessionsPane
          visible={visible}
          homePath={homePath}
          workspace={workspace}
          sessions={sessions}
          workflows={workflows}
          selectedSessionId={selected}
          onSelectSession={onSelect}
        />
      </Suspense>
    </ChunkErrorBoundary>
  ) : (
    <div className="sf-center-pad">No subagents yet</div>
  );
});

// Live copy is shown only in the progress row, with delivery taking precedence over execution.
const preparingChat = 'Preparing chat…';
const sending = 'Sending…';
const waitingForSubagents = 'Waiting for subagents…';
const working = 'Working…';
const waiting = 'Waiting…';
const compacting = 'Compacting context…';

/** Opens the affected message without repeating its diagnostic. */
const showDeliveryIssue = 'Show message with a delivery issue';
/** Accessible name for dismissing the open chat's delivery cue. */
const dismissDeliveryIssue = 'Dismiss delivery issue';

// Pending categories and their English labels, in display order.
const backgroundLabels = {
  subagent: 'subagent',
  subagents: 'subagents',
  command: 'command',
  commands: 'commands',
} as const;
// Working uses metadata separators; waiting reads as a sentence.
const workingSeparator = ' · ';
const waitingSeparator = ' and ';

// Names the outstanding categories holding up continuation.
const formatWaiting = (counts: string[]) => `Waiting for ${counts.join(waitingSeparator)}…`;
const formatPreparing = (target?: string) => (target ? `Preparing ${target}…` : preparingChat);
const formatSending = (target?: string) => (target ? `Sending to ${target}…` : sending);

// Reports the current phase of the managed chat.
function chatProgress(snapshot: TaskState): string | undefined {
  const chat = snapshot.chat;
  if (chat?.status === 'ready' && chat.controls?.compacting) return compacting;
  if (!chat || (chat.status !== 'starting' && chat.status !== 'working')) {
    return undefined;
  }
  const target = snapshot.task.configuration?.trim();
  if (chat.status === 'starting') {
    const detail = chat.startup_status?.trim();
    return detail || formatPreparing(target);
  }
  if (chat.delivery === 'preparing' || chat.delivery === 'dispatching') {
    return formatSending(target);
  }
  const { background, waiting: parked } = snapshot.task;
  if (!background) return parked ? waitingForSubagents : working;

  const counts: string[] = [];
  if (background.subagents > 0) {
    counts.push(
      formatCount(background.subagents, backgroundLabels.subagent, backgroundLabels.subagents),
    );
  }
  if (background.commands > 0) {
    counts.push(
      formatCount(background.commands, backgroundLabels.command, backgroundLabels.commands),
    );
  }
  if (parked) return counts.length ? formatWaiting(counts) : waiting;
  return [working, ...counts].join(workingSeparator);
}

// Shows the task history independently of whether the current selection may be edited.
export function Timeline({
  historyButtons,
  visible,
  homePath,
  snapshot: rawSnapshot,
  task,
  onFile,
  onSelect,
  work,
  lifecycle,
  positions,
  expandedMembers,
  current,
  mounted,
  loadOlder,
  loadNewer,
  jumpToTop,
  jumpToLatest,
  jumpToMessage,
  pagingError,
  setVisibleEnd,
  registerFollowing,
  busy,
  historyPosition,
  seekHistory,
  historyTarget,
  memoryLanding,
  find,
  notice,
  findControl,
}: ActivityProps &
  HistoryNavigation & {
    /** Selected task identity and lifecycle, available from the sidebar. */
    task: TaskState['task'];
    /** History may still be loading on first selection. */
    snapshot?: TaskState;
    work: Workbench;
    lifecycle: TaskLifecycle;
    positions: HistoryPositions;
    /** Persisted step-group membership for this task stream. */
    expandedMembers?: Set<string>;
    onFile: (request: FileRequest) => void;
    current: boolean;
    mounted: boolean;
    loadOlder: () => Promise<boolean | undefined>;
    loadNewer: () => Promise<boolean | undefined>;
    jumpToTop: () => Promise<boolean | undefined>;
    jumpToLatest: () => Promise<boolean | undefined>;
    /** Lands on the committed placement without changing unread markers. */
    jumpToMessage?: (cursor: number, signal: AbortSignal) => Promise<unknown>;
    pagingError?: Error;
    setVisibleEnd: (cursor: number) => void;
    /** Connects the active task viewport to its recovery owner. */
    registerFollowing: (taskId: string, sample: () => boolean) => () => void;
    busy: boolean;
    /** Accepted exact transcript landing. */
    memoryLanding?: MemoryLanding;
    /** Floating conversation find controls. */
    find?: ReactNode;
    /** Non-blocking search jump feedback. */
    notice?: string;
    /** History when this view owns the central header. */
    historyButtons?: ReactNode;
    /** Context header trigger. */
    findControl?: ReactNode;
  }) {
  const snapshot = useMemo(
    () => rawSnapshot && projectOutgoing(rawSnapshot, Object.values(work.local.pending)),
    [rawSnapshot, work.local.pending],
  );
  const steering = useSteering(rawSnapshot, work.live && current && task.kind === 'managed');
  const first = snapshot?.chat?.controls?.steering ?? [];
  const corrections = [
    ...first,
    ...steering.items.filter(
      (item) => !first.some((shown) => shown.operation_id === item.operation_id),
    ),
  ];
  const cue = useOutgoingCue(task.id, snapshot, corrections, jumpToMessage);
  const showCue = useDelayedValue(cue.target?.key, {
    resetKey: task.id,
    immediateHide: !cue.target,
    delayInitial: true,
  });
  const rows =
    cue.item && !corrections.some((item) => item.operation_id === cue.item?.operation_id)
      ? [...corrections, cue.item].sort((a, b) => a.admission_cursor - b.admission_cursor)
      : corrections;
  const chat = task.kind === 'managed' ? snapshot?.chat : undefined;
  const checkout = useChatCheckout(
    snapshot?.task ?? task,
    visible !== false && mounted && !task.archived,
  );
  const observedTask = checkout === task.worktree ? task : { ...task, worktree: checkout };
  const removed = observedTask.worktree?.removed;
  const activeChat = mounted && !task.archived && !removed ? chat : undefined;
  const stop = useStop(work, task.id, onSelect, current ? activeChat : undefined);
  const writable = current && !task.archived && !stop.stopping;
  const recovery = useRef<HTMLButtonElement>(null);
  const { focus } = lifecycle;
  useLayoutEffect(() => {
    if (current && !task.archived && task.kind === 'external') focus?.();
  }, [current, focus, task.archived, task.kind]);
  // A stop can be in flight while the chat still reports working.
  const stopping = Boolean(chat?.stopping);
  const rawProgress = activeChat && snapshot && !stopping ? chatProgress(snapshot) : undefined;
  const liveProgress = useDelayedValue(rawProgress, {
    resetKey: task.id,
    immediateHide:
      stopping || stoppedChat(chat) || chat?.status === 'failed' || Boolean(chat?.error),
  });
  // Keep the same editor across the first history paint. Only confirmed controls can submit.
  const composer = task.kind === 'managed' &&
    !task.archived &&
    !removed &&
    (!mounted || activeChat) && (
      <Composer
        key={task.id}
        id={task.id}
        work={work}
        chat={activeChat}
        visible={visible !== false}
        current={writable}
        corrections={rows}
        moreCorrections={steering.more}
        moreCorrectionsCount={steering.remaining}
        loadingCorrections={steering.loading}
        busyCorrections={steering.busy}
        correctionError={steering.error}
        revealCorrection={cue.requested}
        focusRestored={focus}
        focusRecovery={() => recovery.current?.focus()}
      />
    );
  if (!snapshot)
    return (
      <OutgoingRecovery value={{}}>
        {historyButtons && <ViewHeader className="sf-task-head" historyButtons={historyButtons} />}
        <div className="sf-center-pad">
          <Spin />
        </div>
        {composer}
      </OutgoingRecovery>
    );
  const hasEvents = snapshot.history.rows.size > 0;
  const visibleProgress = task.archived || snapshot.has_after ? undefined : liveProgress;
  const hasLive = !!visibleProgress;
  const messageOwned = !removed && outgoingOwnsFailure(snapshot, chat);
  const recoveryActions = {
    restore:
      writable && !removed && activeChat && work.ready && !work.storageError
        ? (
            text: string,
            parts: Parameters<Workbench['restoreDraft']>[2],
            uncertain: boolean,
            signal: AbortSignal,
          ) => work.restoreDraft(task.id, text, parts, uncertain, signal)
        : undefined,
    seen: visible === false ? undefined : cue.seen,
  };
  const showHistory =
    hasEvents ||
    pagingError ||
    busy ||
    snapshot.has_before ||
    snapshot.has_after ||
    find ||
    notice ||
    memoryLanding?.jump;
  const progress = visibleProgress && (
    <div className="sf-chat-progress" role="status">
      <LoadingOutlined spin />
      <span title={visibleProgress}>{visibleProgress}</span>
    </div>
  );
  return (
    <OutgoingRecovery value={recoveryActions}>
      <TaskHeader
        historyButtons={historyButtons}
        checkout={checkout}
        homePath={homePath}
        snapshot={snapshot}
        work={work}
        current={writable}
        confirmed={mounted}
        lifecycle={lifecycle}
        recovery={recovery}
        stop={mounted ? stop.button : undefined}
        findControl={findControl}
      />
      {showHistory ? (
        <History
          historyPosition={historyPosition}
          seekHistory={seekHistory}
          historyTarget={historyTarget}
          memoryLanding={memoryLanding}
          find={find}
          notice={notice}
          visible={visible}
          hasMore={snapshot.has_before}
          loadOlder={loadOlder}
          loadNewer={loadNewer}
          jumpTop={jumpToTop}
          jumpLatest={jumpToLatest}
          setVisibleEnd={setVisibleEnd}
          registerFollowing={registerFollowing}
          pagingError={pagingError}
          loadingOlder={busy || !work.live}
          pagingBusy={busy}
          snapshot={snapshot}
          onSelect={onSelect}
          positions={positions}
          expandedMembers={expandedMembers}
          onFile={onFile}
          progress={progress}
        />
      ) : null}
      <ChatNotice
        chat={chat}
        empty={!hasEvents && !hasLive}
        messageOwned={messageOwned}
        archived={task.archived}
        removed={Boolean(removed)}
      />
      {!showHistory && progress && (
        <div className="sf-history sf-timeline sf-timeline-empty-live">{progress}</div>
      )}
      {mounted && visible !== false && showCue && cue.target && jumpToMessage && (
        <div className={outgoingStyles.outgoingCue}>
          <button
            type="button"
            className={outgoingStyles.outgoingLink}
            disabled={cue.busy}
            onClick={() => void cue.locate()}
          >
            {showDeliveryIssue}
          </button>
          <span
            className="sf-pill"
            data-state={cue.target.status === 'uncertain' ? 'uncertain' : 'failed'}
          >
            {exceptionLabel[cue.target.status]}
          </span>
          <AcceptanceTime at={cue.target.at} />
          <IconButton
            className={outgoingStyles.outgoingDismiss}
            label={dismissDeliveryIssue}
            icon={<CloseOutlined />}
            onClick={cue.dismiss}
          />
          {cue.error && (
            <div className={outgoingStyles.outgoingCueError} role="alert">
              {cue.error}
            </div>
          )}
        </div>
      )}
      {task.archived
        ? mounted && (
            <ChunkErrorBoundary errorTitle={FOOTER_BAR_LOAD_ERROR}>
              <Suspense fallback={null}>
                <ArchivedBar task={task} chat={chat} />
              </Suspense>
            </ChunkErrorBoundary>
          )
        : removed
          ? mounted && (
              <ChunkErrorBoundary errorTitle={FOOTER_BAR_LOAD_ERROR}>
                <Suspense fallback={null}>
                  <RemovedWorktreeBar
                    task={observedTask}
                    chat={chat}
                    onLaunch={work.live ? work.setLaunchPreset : undefined}
                  />
                </Suspense>
              </ChunkErrorBoundary>
            )
          : composer}
    </OutgoingRecovery>
  );
}
