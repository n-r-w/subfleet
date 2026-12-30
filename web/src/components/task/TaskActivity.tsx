import { LoadingOutlined } from '@ant-design/icons';
import { Spin } from 'antd';
import type { ReactNode } from 'react';
import { memo, useLayoutEffect, useMemo, useRef } from 'react';
import type { FileRequest } from '../../state/sourceFiles';
import type { TaskState } from '../../state/taskHistory';
import { useChatCheckout } from '../../state/useChatCheckout';
import { useDelayedValue } from '../../state/useDelayedValue';
import type { Workbench } from '../../state/useWorkbench';
import { formatCount, stoppedChat } from '../../utils/format';
import type { TaskLifecycle } from '../chats/useTaskLifecycle';
import { Composer } from '../composer/Composer';
import { SessionsPane } from '../sessions/SessionsPane';
import type { HistoryNavigation } from '../stream/historyCoordinates';
import type { MemoryLanding } from '../stream/useMemoryLanding';
import {
  History,
  type HistoryPositions,
  LiveActivityFooter,
  type PendingMessage,
} from '../transcript/History';
import { ArchivedBar } from './ArchivedBar';
import { RemovedWorktreeBar } from './RemovedWorktreeBar';
import { useStop } from './Stop';
import { ChatNotice, TaskHeader } from './TaskHeader';

import '../files/files.css';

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
    <SessionsPane
      visible={visible}
      homePath={homePath}
      workspace={workspace}
      sessions={sessions}
      workflows={workflows}
      selectedSessionId={selected}
      onSelectSession={onSelect}
    />
  ) : (
    <div className="sf-center-pad">No subagents yet</div>
  );
});

function pendingSend(work: Workbench, snapshot: TaskState): PendingMessage | undefined {
  const chat = snapshot.chat;
  if (
    !chat ||
    (chat.status !== 'starting' && chat.status !== 'working') ||
    (chat.delivery !== 'preparing' && chat.delivery !== 'dispatching')
  ) {
    return undefined;
  }
  const op = Object.values(work.local.pending).find(
    (item) =>
      item.intent.kind === 'send' &&
      item.intent.task === snapshot.task.id &&
      item.receipt?.disposition === 'admitted' &&
      item.source &&
      (item.receipt.attempt_id === undefined ||
        chat.attempt_id === undefined ||
        item.receipt.attempt_id === chat.attempt_id),
  );
  if (!op?.source) return undefined;
  const attemptId = op.receipt?.attempt_id ?? chat.attempt_id;
  const rows = snapshot.history.rows;
  const start = Math.max(0, rows.size - 20);
  for (let i = rows.size - 1; i >= start; i--) {
    const row = rows.get(i);
    if (
      row?.kind === 'input_sent' &&
      (attemptId === undefined || row.chat?.attempt_id === attemptId)
    ) {
      return undefined;
    }
  }
  return op.source;
}

// Live copy is shown only in the progress row, with delivery taking precedence over execution.
const preparingChat = 'Preparing chat…';
const sending = 'Sending…';
const waitingForSubagents = 'Waiting for subagents…';
const working = 'Working…';
const waiting = 'Waiting…';
const compacting = 'Compacting context…';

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
    return formatPreparing(target);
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
  visible,
  homePath,
  snapshot,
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
    /** Context header trigger. */
    findControl?: ReactNode;
  }) {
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
  const pendingMessage = activeChat && snapshot ? pendingSend(work, snapshot) : undefined;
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
        current={writable}
        focusRestored={focus}
        focusRecovery={() => recovery.current?.focus()}
      />
    );
  if (!snapshot)
    return (
      <>
        <div className="sf-center-pad">
          <Spin />
        </div>
        {composer}
      </>
    );
  const hasEvents = snapshot.history.rows.size > 0;
  const visibleProgress = task.archived || snapshot.has_after ? undefined : liveProgress;
  const liveMessage = snapshot.has_after ? undefined : pendingMessage;
  const hasLive = !!(liveMessage || visibleProgress);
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
      <span>{visibleProgress}</span>
    </div>
  );
  return (
    <>
      <TaskHeader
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
          loadOlder={async () => {
            await loadOlder();
          }}
          loadNewer={async () => {
            await loadNewer();
          }}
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
          pendingMessage={liveMessage}
          progress={progress}
        />
      ) : (
        hasLive && (
          <div className="sf-history sf-timeline sf-timeline-empty-live">
            <LiveActivityFooter taskId={task.id} pendingMessage={liveMessage} />
          </div>
        )
      )}
      <ChatNotice
        chat={chat}
        empty={!hasEvents && !hasLive}
        archived={task.archived}
        removed={Boolean(removed)}
      />
      {!showHistory && progress}
      {task.archived
        ? mounted && <ArchivedBar task={task} />
        : removed
          ? mounted && (
              <RemovedWorktreeBar
                task={observedTask}
                onLaunch={work.live ? work.setLaunchPreset : undefined}
              />
            )
          : composer}
    </>
  );
}
