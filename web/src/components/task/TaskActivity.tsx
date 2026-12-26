import { CloseOutlined, LoadingOutlined } from '@ant-design/icons';
import { lazy, Suspense, useId, useLayoutEffect, useRef, useState } from 'react';
import type { VirtuosoHandle } from 'react-virtuoso';
import type { FileRequest, FileTarget } from '../../state/sourceFiles';
import type { TaskState } from '../../state/taskHistory';
import { useDelayedValue } from '../../state/useDelayedValue';
import type { CenterPreviewEntry, CenterTab } from '../../state/useFileBrowser';
import type { Workbench } from '../../state/useWorkbench';
import { normalizePosixPath } from '../../utils/fileReferences';
import { formatCount, stoppedChat } from '../../utils/format';
import type { TaskLifecycle } from '../chats/useTaskLifecycle';
import { Composer } from '../composer/Composer';
import { SessionsPane } from '../sessions/SessionsPane';
import {
  History,
  type HistoryPositions,
  LiveActivityFooter,
  type PendingMessage,
} from '../transcript/History';
import { ChunkErrorBoundary, ChunkLoading } from '../ui/ChunkErrorBoundary';
import { IconButton } from '../ui/ViewHeader';
import { ArchivedBar } from './ArchivedBar';
import { RemovedWorktreeBar } from './RemovedWorktreeBar';
import { useStop } from './Stop';
import { ChatNotice, TaskHeader } from './TaskHeader';

import '../files/files.css';

/** Heavy inspection and syntax highlighting load only when a file is opened. */
const LazyCenterFilePreview = lazy(() => import('../files/CenterFilePreview'));

/** Center tab and preview close labels. */
const centerLabels = { tabs: 'Chat and file preview', chat: 'Chat', close: 'Close preview' };

/** Center navigation and current editor capabilities supplied by the shell. */
interface CenterActivityProps {
  /** Ordered browser and nested preview locations. */
  previewStack: CenterPreviewEntry[];
  /** Active center workspace surface. */
  centerTab: CenterTab;
  /** Registered chat directory, if any. */
  registeredBase?: string;
  /** Loaded absolute file path for the preview label. */
  previewPath?: string;
  /** Reading offsets for Markdown pages in a preview stack. */
  previewPositions: Map<string, number>;
  onSelectCenterTab: (tab: CenterTab) => void;
  onClosePreview: () => void;
  onBackPreview: () => void;
  onOpenNestedFile: (target: FileTarget) => void;
  onRegisterReferenceInserter: (inserter?: (reference: string) => void) => void;
  onInsertReference?: (reference: string) => void;
  onLoadedPreviewPath: (path?: string) => void;
}

interface ActivityProps {
  visible?: boolean; // Whether the activity surface is shown and may tick.
  homePath?: string;
  snapshot: TaskState;
  onSelect: (id: string) => void;
}

export function Inspector({
  visible,
  homePath,
  snapshot,
  onSelect,
  selected,
}: { selected?: string } & ActivityProps) {
  const workspace = snapshot.task.physical_cwd || snapshot.task.cwd;
  // Task workflows arrive active first, then newest first for each owner.
  const workflows = new Map<string, TaskState['workflows'][number]>();
  for (const run of snapshot.workflows) {
    if (run.session_id && run.status === 'active' && !workflows.has(run.session_id))
      workflows.set(run.session_id, run);
  }
  return snapshot.sessions.length ? (
    <SessionsPane
      visible={visible}
      homePath={homePath}
      workspace={workspace}
      sessions={snapshot.sessions}
      workflows={workflows}
      selectedSessionId={selected}
      onSelectSession={onSelect}
    />
  ) : (
    <div className="sf-center-pad">No subagents yet</div>
  );
}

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
  busy,
  previewStack,
  centerTab,
  registeredBase,
  previewPath,
  previewPositions,
  onSelectCenterTab,
  onClosePreview,
  onBackPreview,
  onOpenNestedFile,
  onRegisterReferenceInserter,
  onInsertReference,
  onLoadedPreviewPath,
}: ActivityProps &
  CenterActivityProps & {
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
    busy: boolean;
  }) {
  const { task } = snapshot;
  const tabsId = useId();
  const entry = previewStack.at(-1);
  const showingPreview = !!entry && centerTab === 'preview';
  const displayPath =
    previewPath ??
    (entry?.kind === 'browser'
      ? entry.scope === 'project' && registeredBase
        ? normalizePosixPath(`${registeredBase}/${entry.path}`)
        : entry.path
      : undefined);
  const chat = task.kind === 'managed' ? snapshot.chat : undefined;
  const removed = task.worktree?.removed;
  const activeChat = mounted && !task.archived && !removed ? chat : undefined;
  const stop = useStop(work, task.id, onSelect, current ? activeChat : undefined);
  const writable = current && !task.archived && !stop.stopping;
  const recovery = useRef<HTMLButtonElement>(null);
  const { focus } = lifecycle;
  useLayoutEffect(() => {
    if (current && !task.archived && task.kind === 'external') focus?.();
  }, [current, focus, task.archived, task.kind]);
  const hasEvents = snapshot.history.rows.size > 0;
  const pendingMessage = activeChat ? pendingSend(work, snapshot) : undefined;
  // A stop can be in flight while the chat still reports working.
  const stopping = Boolean(chat?.stopping);
  const rawProgress = activeChat && !stopping ? chatProgress(snapshot) : undefined;
  const liveProgress = useDelayedValue(rawProgress, {
    resetKey: task.id,
    immediateHide:
      stopping || stoppedChat(chat) || chat?.status === 'failed' || Boolean(chat?.error),
  });
  const visibleProgress = task.archived || snapshot.has_after ? undefined : liveProgress;
  const liveMessage = snapshot.has_after ? undefined : pendingMessage;
  const hasLive = !!(liveMessage || visibleProgress);
  const list = useRef<VirtuosoHandle>(null);
  const [following, setFollowing] = useState(() => !snapshot.has_after && !positions.has(task.id));
  const [jump, setJump] = useState({ version: 0, top: snapshot.has_after });
  // Recreate Virtuoso only after an intentional disjoint navigation lands.
  const navigate = async (top: boolean) => {
    const moved = await (top ? jumpToTop() : jumpToLatest());
    if (!moved) return;
    positions.delete(task.id);
    setFollowing(!top);
    setJump((old) => ({ version: old.version + 1, top }));
  };
  return (
    <>
      {entry && (
        <div
          className="sf-center-tabs"
          role="tablist"
          aria-label={centerLabels.tabs}
          onKeyDown={(event) => {
            if (!['ArrowLeft', 'ArrowRight', 'Home', 'End'].includes(event.key)) return;
            event.preventDefault();
            const next =
              event.key === 'Home'
                ? 'chat'
                : event.key === 'End' || !showingPreview
                  ? 'preview'
                  : 'chat';
            onSelectCenterTab(next);
            document.getElementById(`${tabsId}-${next}`)?.focus();
          }}
        >
          <button
            type="button"
            className="sf-workbench-tab sf-center-chat-tab"
            role="tab"
            id={`${tabsId}-chat`}
            aria-controls={`${tabsId}-chat-panel`}
            aria-selected={!showingPreview}
            tabIndex={showingPreview ? -1 : 0}
            onClick={() => onSelectCenterTab('chat')}
          >
            {centerLabels.chat}
          </button>
          <div className="sf-center-preview-tab">
            <button
              type="button"
              className="sf-workbench-tab"
              role="tab"
              id={`${tabsId}-preview`}
              aria-controls={`${tabsId}-preview-panel`}
              aria-selected={showingPreview}
              tabIndex={showingPreview ? 0 : -1}
              title={displayPath ?? entry.name}
              onClick={() => onSelectCenterTab('preview')}
            >
              {previewPath?.split('/').at(-1) ?? entry.name}
            </button>
            <IconButton
              label={centerLabels.close}
              icon={<CloseOutlined />}
              onClick={onClosePreview}
            />
          </div>
        </div>
      )}
      <div className="sf-center-stage">
        <section
          className="sf-center-chat"
          inert={showingPreview}
          aria-hidden={showingPreview || undefined}
          id={`${tabsId}-chat-panel`}
          role={entry ? 'tabpanel' : undefined}
          aria-labelledby={entry ? `${tabsId}-chat` : undefined}
        >
          <TaskHeader
            homePath={homePath}
            snapshot={snapshot}
            work={work}
            current={writable}
            confirmed={mounted}
            lifecycle={lifecycle}
            recovery={recovery}
            stop={mounted ? stop.button : undefined}
          />
          {hasEvents || pagingError || busy || snapshot.has_before || snapshot.has_after ? (
            <History
              key={jump.version}
              startAtTop={jump.top}
              settlingTail={jump.version > 0 && !jump.top}
              visible={visible && !showingPreview}
              hasMore={snapshot.has_before}
              loadOlder={async () => {
                await loadOlder();
              }}
              loadNewer={async () => {
                await loadNewer();
              }}
              jumpTop={() => navigate(true)}
              jumpLatest={snapshot.has_after ? () => navigate(false) : undefined}
              setVisibleEnd={setVisibleEnd}
              pagingError={pagingError}
              loadingOlder={busy || !work.live}
              pagingBusy={busy}
              list={list}
              following={!snapshot.has_after && following}
              setFollowing={setFollowing}
              snapshot={snapshot}
              onSelect={onSelect}
              positions={positions}
              expandedMembers={expandedMembers}
              onFile={onFile}
              pendingMessage={liveMessage}
            />
          ) : (
            hasLive && (
              <div className="sf-history sf-timeline sf-timeline-empty-live">
                <LiveActivityFooter taskId={task.id} pendingMessage={liveMessage} />
              </div>
            )
          )}
          <ChatNotice chat={chat} empty={!hasEvents && !hasLive} archived={task.archived} />
          {visibleProgress && (
            <div className="sf-chat-progress" role="status">
              <LoadingOutlined spin />
              <span>{visibleProgress}</span>
            </div>
          )}
        </section>
        {entry && (
          <section
            className="sf-center-file"
            hidden={!showingPreview}
            inert={!showingPreview}
            id={`${tabsId}-preview-panel`}
            role="tabpanel"
            aria-labelledby={`${tabsId}-preview`}
          >
            <ChunkErrorBoundary>
              <Suspense fallback={<ChunkLoading />}>
                <LazyCenterFilePreview
                  entry={entry}
                  taskId={task.id}
                  positions={previewPositions}
                  registeredBase={registeredBase}
                  onBack={previewStack.length > 1 ? onBackPreview : undefined}
                  onOpenNestedFile={onOpenNestedFile}
                  onInsertReference={onInsertReference}
                  onLoadedPath={onLoadedPreviewPath}
                />
              </Suspense>
            </ChunkErrorBoundary>
          </section>
        )}
      </div>
      {task.archived
        ? mounted && <ArchivedBar task={task} />
        : removed
          ? mounted && (
              <RemovedWorktreeBar
                task={task}
                onLaunch={work.live ? work.setLaunchPreset : undefined}
              />
            )
          : activeChat && (
              <Composer
                snapshot={snapshot}
                work={work}
                chat={activeChat}
                current={writable}
                focusRestored={focus}
                focusRecovery={() => recovery.current?.focus()}
                onRegisterReferenceInserter={onRegisterReferenceInserter}
              />
            )}
    </>
  );
}
