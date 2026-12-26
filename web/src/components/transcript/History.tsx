import {
  type ReactNode,
  type RefObject,
  useCallback,
  useEffect,
  useId,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
} from 'react';
import { type StateSnapshot, Virtuoso, type VirtuosoHandle } from 'react-virtuoso';
import type { Activity } from '../../api/types';
import { type FileRequest, useTaskFiles } from '../../state/sourceFiles';
import {
  isFoldableCall,
  isIntermediateSubagent,
  isSubagentQuery,
  type Step,
} from '../../state/stepGroups';
import { type HistoryRow, itemKey, type TaskState } from '../../state/taskHistory';
import { useLiveNow } from '../../state/useLiveNow';
import type { Attachment } from '../../state/useWorkbench';
import {
  activityLabel,
  hasSubagentCallBody,
  hasWorkflowCallBody,
  outcomeLabel,
  singleLine,
  stoppedLabel,
  subagentCallPreview,
  toolContext,
  toolDisplayName,
} from '../../utils/format';
import { Attachments } from '../composer/Attachments';
import { renderTextWithFileLinks } from '../fileviewer/linkText';
import { DiagnosticRow } from '../stream/DiagnosticRow';
import { FloatingScrollNav } from '../stream/FloatingScrollNav';
import { displayCursors, type HistoryNavigation, historySpans } from '../stream/historyCoordinates';
import { StepGroupRow } from '../stream/StepGroupRow';
import { useHistorySeek } from '../stream/useHistorySeek';
import { useStepGroups } from '../stream/useStepGroups';
import { useStreamIndex } from '../stream/useStreamIndex';
import {
  nextStreamFollow,
  STREAM_DEFAULT_ITEM_HEIGHT,
  useStreamScroll,
  useTailJump,
} from '../stream/useStreamScroll';
import { BoundedPayloadBlock } from '../ui/BoundedPayloadBlock';
import { CopyButton } from '../ui/CopyButton';
import { DisclosureSummary } from '../ui/Disclosure';
import { type CallIconState, EntityIcon } from '../ui/EntityIcon';
import { OperationTiming } from '../ui/Timing';
import { backgroundToolQualifier, isSuccessfulBackgroundTool } from './backgroundTool';
import { ChildSettlement, Delegation } from './Delegation';
import { nativeWait, SubagentCallBody } from './SubagentCallBody';
import { ToolPayload } from './ToolPayload';
import { Answer } from './TranscriptEntryBody';
import { WaitHeading } from './WaitDetails';
import { WorkflowCallBody, WorkflowCallHeading } from './WorkflowCallBody';
import { WorkflowEventBody, WorkflowEventHeading } from './WorkflowEventBody';

// Task facts and navigation shared by the timeline and its rows.
interface Props {
  /** Current bounded task window and metadata. */
  snapshot: TaskState;
  /** Opens a subagent from the current task. */
  onSelect: (id: string) => void;
  /** Opens a file backed by a grant from this stream. */
  onFile: (request: FileRequest) => void;
}

// Labels a standalone turn-finished event when no message carries it.
function finishLabel(outcome: Activity['outcome']) {
  switch (outcome) {
    case 'completed':
      return 'Done';
    case 'failed':
      return 'Failed';
    case 'stopped':
      return stoppedLabel;
    default:
      return 'Finished';
  }
}

// Plain tool rows use the native event kind and explicit failures for their execution state.
function toolCallState({ kind, chat }: HistoryRow): CallIconState | undefined {
  if (!(kind === 'tool_call' || kind === 'tool_result' || chat?.tool)) return undefined;
  return chat?.tool_failed ? 'failed' : kind === 'tool_call' ? 'pending' : 'succeeded';
}

// Structured calls take precedence over plain tool facts when determining timing.
function activityCallState(row: HistoryRow): CallIconState | undefined {
  return (
    row.workflow_call?.state ??
    row.subagent?.state ??
    (row.kind === 'thinking' ? undefined : toolCallState(row))
  );
}

// ActivityItem renders one projected fact without interpreting native tool output.
function ActivityItem({
  row,
  snapshot,
  onSelect,
  onFile,
  subagentRoles,
  pending,
  now,
  openItems,
}: Props & {
  row: HistoryRow;
  subagentRoles: Record<string, string>;
  pending: boolean;
  now: number;
  /** Preserves individual disclosure while Virtuoso unmounts group children. */
  openItems: Set<string>;
}) {
  const { chat, kind } = row;
  const key = itemKey(row);
  const [expanded, setExpanded] = useState(() => openItems.has(key));
  const disclosure = {
    open: expanded,
    onToggle: (event: React.ToggleEvent<HTMLDetailsElement>) => {
      const open = event.currentTarget.open;
      if (open) openItems.add(key);
      else openItems.delete(key);
      setExpanded(open);
    },
  };
  const available = useTaskFiles(snapshot.task.id, row);
  const links = useMemo(
    () => chat?.file_links?.filter((l) => available.has(l.token)),
    [available, chat?.file_links],
  );
  const { cursor } = row;
  const source = useMemo(() => ({ kind: 'task' as const, cursor, item: key }), [cursor, key]);
  const open = onFile;
  const argLinks =
    chat?.tool_arg_links &&
    Object.fromEntries(
      Object.entries(chat.tool_arg_links).map(([key, grants]) => [
        key,
        grants.filter((link) => available.has(link.token)),
      ]),
    );
  if (row.child_settlement)
    return (
      <article data-anchor={itemKey(row)}>
        <ChildSettlement
          settlement={row.child_settlement}
          timestamp={row.created_at}
          onSelect={onSelect}
        />
      </article>
    );
  if (row.action)
    return (
      <article data-anchor={itemKey(row)}>
        <Delegation
          action={row.action}
          onSelect={onSelect}
          sessions={snapshot.sessions}
          now={now}
        />
      </article>
    );
  const steer = kind === 'turn_steered';
  const prompt = chat && (kind === 'input_sent' || kind === 'turn_accepted' || steer);
  const answer = chat && (kind === 'text' || (kind === 'turn_finished' && chat.text));
  const text = chat?.text;
  const toolState = toolCallState(row);
  const tool = toolState !== undefined;
  const timestamp = <OperationTiming timestamp={row.created_at} />;
  const callTiming = (
    <OperationTiming
      timestamp={row.created_at}
      completedAt={row.completed_at}
      pending={pending}
      now={now}
    />
  );
  if (row.workflow_call) {
    const call = row.workflow_call;
    const heading = (
      <>
        <WorkflowCallHeading call={call} pending={pending} />
        {callTiming}
      </>
    );
    return (
      <article data-anchor={itemKey(row)}>
        {hasWorkflowCallBody(call) ? (
          <details className="sf-step" {...disclosure}>
            <DisclosureSummary className="sf-row sf-stream-summary">{heading}</DisclosureSummary>
            <div>
              <WorkflowCallBody call={call} />
            </div>
          </details>
        ) : (
          <div className="sf-step sf-row">{heading}</div>
        )}
      </article>
    );
  }
  if (row.subagent) {
    const call = row.subagent;
    const { title, detail } = subagentCallPreview(call, subagentRoles);
    const wait = call.op === 'subagent_wait';
    const waitSummary = wait
      ? nativeWait(call, subagentRoles, snapshot.sessions, snapshot.task.id, onSelect)
      : undefined;
    const heading = (
      <>
        {waitSummary ? (
          <WaitHeading
            {...waitSummary}
            callState={
              waitSummary.callState === 'pending' && !pending ? 'succeeded' : waitSummary.callState
            }
          />
        ) : (
          <>
            <EntityIcon
              kind={call.op === 'init' ? 'setup' : 'subagent'}
              subtle={isSubagentQuery(call.op)}
              callState={call.state === 'pending' && !pending ? undefined : call.state}
              title={call.op === 'init' ? 'Setup' : 'Subagent'}
            />
            <span className="sf-priority-primary" title={title}>
              {title}
            </span>
            {detail && (
              <span className="sf-step-preview sf-priority-preview" title={detail}>
                {' '}
                · {detail}
              </span>
            )}
          </>
        )}
        {callTiming}
      </>
    );
    return (
      <article data-anchor={itemKey(row)}>
        {wait || hasSubagentCallBody(call) ? (
          <details className={wait ? 'sf-step sf-wait-step' : 'sf-step'} {...disclosure}>
            <DisclosureSummary className="sf-row sf-stream-summary">{heading}</DisclosureSummary>
            {waitSummary?.body ?? <SubagentCallBody call={call} subagentRoles={subagentRoles} />}
          </details>
        ) : (
          <div className="sf-step sf-row">{heading}</div>
        )}
      </article>
    );
  }
  if (row.workflow)
    return (
      <article data-anchor={itemKey(row)}>
        <details className="sf-step">
          <DisclosureSummary className="sf-row sf-stream-summary">
            <WorkflowEventHeading event={row.workflow} />
            {timestamp}
          </DisclosureSummary>
          <WorkflowEventBody event={row.workflow} />
        </details>
      </article>
    );
  if (tool || kind === 'thinking') {
    const background = chat?.tool_background;
    const qualifier = backgroundToolQualifier(background, toolState, pending);
    const toolName = toolDisplayName(chat?.tool, chat?.tool_server);
    const context = tool && !expanded && toolContext(chat?.tool_subject, chat?.tool_args, text);
    const thinkingTitle = !tool ? singleLine(text) || undefined : undefined;
    return (
      <article data-anchor={itemKey(row)}>
        <details className="sf-step" {...disclosure}>
          <DisclosureSummary className="sf-row sf-stream-summary">
            <EntityIcon
              kind={tool ? 'tool' : 'thinking'}
              callState={toolState === 'pending' && !pending ? undefined : toolState}
              title={tool ? 'Tool' : 'Thinking'}
            />
            {tool ? (
              <>
                <span className="sf-priority-primary" title={toolName}>
                  {toolName || 'Tool'}
                </span>
                {context && (
                  <span className="sf-priority-preview sf-tool-preview" title={context}>
                    {' '}
                    · {context}
                  </span>
                )}
              </>
            ) : (
              <span className="sf-step-preview sf-priority-preview" title={thinkingTitle}>
                {thinkingTitle}
              </span>
            )}
            {qualifier && <span className="sf-tool-qualifier">{qualifier}</span>}
            {tool && kind !== 'thinking' && (!qualifier || pending) ? callTiming : timestamp}
          </DisclosureSummary>
          {tool ? (
            <ToolPayload
              subject={chat?.tool_subject}
              args={chat?.tool_args}
              links={argLinks}
              source={source}
              onOpenFile={open}
              result={text}
              error={chat?.error}
              failed={chat?.tool_failed}
              showEmptyResult={isSuccessfulBackgroundTool(background, toolState)}
            />
          ) : (
            text && (
              <pre className="sf-plain-text">
                {renderTextWithFileLinks(text, links, source, open)}
              </pre>
            )
          )}
          {!tool && chat?.error && <BoundedPayloadBlock label="Error" text={chat.error} error />}
        </details>
      </article>
    );
  }
  const finished = kind === 'turn_finished' && !answer;
  // User bubbles show badges only for non-delivered or uncertain delivery exceptions.
  const promptStatus =
    prompt && chat.delivery
      ? chat.delivery === 'canceled'
        ? { label: 'Canceled', state: undefined }
        : chat.delivery === 'refused'
          ? { label: 'Not delivered', state: 'failed' }
          : chat.delivery === 'uncertain'
            ? { label: 'Delivery uncertain', state: 'uncertain' }
            : undefined
      : undefined;
  const inlineOutcome =
    !finished && !(answer && row.outcome === 'completed') ? row.outcome : undefined;
  if (prompt) {
    return (
      <article
        className="sf-message sf-message-prompt"
        data-speaker="You"
        data-anchor={itemKey(row)}
      >
        <div className="sf-prompt-main">
          {chat?.images && <Attachments task={snapshot.task.id} images={chat.images} />}
          {text && (
            <pre className="sf-plain-text">
              {renderTextWithFileLinks(text, links, source, open)}
            </pre>
          )}
          {chat?.error &&
            (chat.error !== snapshot.chat?.error ||
              chat.attempt_id !== snapshot.chat?.attempt_id) && (
              <details className="sf-failure">
                <DisclosureSummary>Technical details</DisclosureSummary>
                <pre className="sf-plain-text">{chat.error}</pre>
              </details>
            )}
        </div>
        <div className="sf-message-meta">
          {promptStatus && (
            <span className="sf-pill" data-state={promptStatus.state}>
              {promptStatus.label}
            </span>
          )}
          {inlineOutcome && <b data-state={inlineOutcome}>{outcomeLabel(inlineOutcome)}</b>}
          <OperationTiming
            timestamp={row.created_at}
            leading={text && <CopyButton message text={text} timestamp={row.created_at} />}
          />
        </div>
      </article>
    );
  }
  if (answer) {
    return (
      <article
        className="sf-message sf-message-answer"
        data-speaker="Answer"
        data-anchor={itemKey(row)}
      >
        <div className="sf-answer-main">
          {chat?.images && <Attachments task={snapshot.task.id} images={chat.images} />}
          {text && <Answer text={text} links={links} source={source} onOpenFile={open} />}
          {chat?.error &&
            (chat.error !== snapshot.chat?.error ||
              chat.attempt_id !== snapshot.chat?.attempt_id) && (
              <details className="sf-failure">
                <DisclosureSummary>Technical details</DisclosureSummary>
                <pre className="sf-plain-text">{chat.error}</pre>
              </details>
            )}
        </div>
        <div className="sf-message-meta">
          {(row.partial ||
            (kind === 'turn_finished' &&
              !chat.interrupted_answer_id &&
              (row.outcome === 'stopped' || row.outcome === 'failed'))) && (
            <span className="sf-pill">Partial</span>
          )}
          {inlineOutcome && <b data-state={inlineOutcome}>{outcomeLabel(inlineOutcome)}</b>}
          <OperationTiming
            timestamp={row.created_at}
            leading={text && <CopyButton message text={text} timestamp={row.created_at} />}
          />
        </div>
      </article>
    );
  }
  const error =
    chat?.error &&
    (chat.error !== snapshot.chat?.error || chat.attempt_id !== snapshot.chat?.attempt_id)
      ? chat.error
      : undefined;
  if (!finished || text || error)
    return (
      <article data-anchor={itemKey(row)}>
        <DiagnosticRow
          text={text}
          fallback={activityLabel(kind)}
          error={error}
          timestamp={row.created_at}
          failed={row.outcome === 'failed' || !!error}
        />
      </article>
    );
  return (
    <article data-anchor={itemKey(row)}>
      <div className="sf-row">
        <EntityIcon
          kind="system"
          title={finishLabel(row.outcome)}
          callState={row.outcome === 'failed' ? 'failed' : undefined}
        />
        <span data-state={row.outcome}>{finishLabel(row.outcome)}</span>
        {timestamp}
      </div>
    </article>
  );
}

// Saves the first visible member and its intra-row reading offset for each task.
export type HistoryPositions = Map<
  string,
  { key: string; offset: number; state?: StateSnapshot; index?: number }
>;

// Composer content rendered while the durable prompt is not yet visible.
export type PendingMessage = {
  /** Submitted prose, if any. */
  text: string;
  /** Submitted images, in composer order. */
  images: Attachment[];
};

// The footer receives only the pending message from the attached timeline.
interface TimelineContext {
  /** Owner of the pending attachments. */
  taskId: string;
  /** Local message visible at the attached tail, if present. */
  pendingMessage?: PendingMessage;
}

// Shows a locally admitted message until it appears in the durable timeline.
export function LiveActivityFooter({
  taskId,
  pendingMessage,
}: {
  taskId: string;
  pendingMessage?: PendingMessage;
}) {
  if (!pendingMessage) return null;
  return (
    <article className="sf-message sf-message-prompt" data-speaker="You">
      <div className="sf-prompt-main">
        {pendingMessage.images.length > 0 && (
          <Attachments task={taskId} images={pendingMessage.images} />
        )}
        {pendingMessage.text && <pre className="sf-plain-text">{pendingMessage.text}</pre>}
      </div>
    </article>
  );
}

// Supplies the pending message as the virtualized timeline's footer.
function TimelineFooter({ context }: { context: TimelineContext }) {
  return <LiveActivityFooter taskId={context.taskId} pendingMessage={context.pendingMessage} />;
}

// Renders the durable history and follows live additions until the user scrolls away.
export function History({
  snapshot,
  onSelect,
  onFile,
  positions,
  list,
  following,
  setFollowing,
  hasMore,
  loadingOlder,
  loadOlder,
  loadNewer,
  jumpTop,
  jumpLatest,
  pagingBusy = loadingOlder,
  pagingError,
  setVisibleEnd,
  startAtTop = false,
  settlingTail = false,
  pendingMessage,
  progress,
  expandedMembers,
  visible = true,
  windowVersion = 0,
  historyPosition,
  seekHistory,
  historyTarget,
}: Props &
  HistoryNavigation & {
    /** Identity of the window after an explicit top or latest jump. */
    windowVersion?: number;
    /** Whether another older page exists. */
    hasMore: boolean;
    /** Activity state of the earlier-page control. */
    loadingOlder: boolean;
    /** Prepends one page. */
    loadOlder: () => void | Promise<void>;
    /** Appends one page to a detached window. */
    loadNewer?: () => void | Promise<void>;
    /** Opens the oldest window. */
    jumpTop?: () => void | Promise<void>;
    /** Returns directly to the live tail. */
    jumpLatest?: () => void | Promise<void>;
    /** Whether any paging operation is running. */
    pagingBusy?: boolean;
    /** Latest navigation failure. */
    pagingError?: Error;
    /** Reports the cursor of the newest visible member. */
    setVisibleEnd?: (cursor: number) => void;
    /** Opens at the head when there is no saved position. */
    startAtTop?: boolean;
    /** Keeps pinning the tail while a cross-page Jump to latest remount measures rows. */
    settlingTail?: boolean;
    /** Reading positions retained across view switches. */
    positions: HistoryPositions;
    /** Parent-owned handle for imperative scroll navigation. */
    list: RefObject<VirtuosoHandle | null>;
    /** Follow intent independent of transient list measurements. */
    following: boolean;
    /** Persists a change in follow intent. */
    setFollowing: (value: boolean) => void;
    /** Submitted message not yet in the durable timeline. */
    pendingMessage?: PendingMessage;
    /** Live progress displayed below the scroller and beside its history rail. */
    progress?: ReactNode;
    /** Full membership of the stream's expanded groups. */
    expandedMembers?: Set<string>;
    /** Whether paging controls may react to viewport input. */
    visible?: boolean;
  }) {
  const id = snapshot.task.id;
  const viewportId = useId();
  const [openItems] = useState(() => new Set<string>());
  const { rows } = snapshot.history;
  const { timeline, chat, task } = snapshot;
  const settledAttempts = useMemo(() => {
    const attempts = new Set<number>();
    for (const row of timeline) {
      if ((row.kind === 'turn_finished' || row.kind === 'turn_failed') && row.chat)
        attempts.add(row.chat.attempt_id);
    }
    return attempts;
  }, [timeline]);
  const isPending = useCallback(
    (row: HistoryRow) => {
      if (row.action) return row.action.returned === undefined;
      if (row.completed_at || activityCallState(row) !== 'pending') return false;
      const attempt = row.chat?.attempt_id;
      if (attempt !== undefined && settledAttempts.has(attempt)) return false;
      if (task.archived) return false;
      if (task.kind === 'external') return true;
      // A newer streamed attempt may arrive before the managed chat summary refreshes.
      if (attempt !== undefined && chat?.attempt_id !== undefined && attempt !== chat.attempt_id)
        return attempt > chat.attempt_id;
      return chat ? chat.status === 'working' : task.status === 'working';
    },
    [chat, settledAttempts, task.archived, task.kind, task.status],
  );
  const hasPending = useMemo(() => rows.some(isPending), [rows, isPending]);
  const now = useLiveNow(visible && hasPending);
  const subagentRoles = useMemo(() => {
    const roles: Record<string, string> = {};
    for (const session of snapshot.sessions) {
      // Only direct children use local IDs in the managed caller's namespace.
      if (session.orchestrator_id === id) roles[session.local_id] = session.agent;
    }
    return roles;
  }, [id, snapshot.sessions]);
  const items = useMemo(() => rows.map((row) => ({ key: itemKey(row), row })).toArray(), [rows]);
  const classify = useCallback(
    ({ row }: { row: HistoryRow }): Step | undefined => {
      if (row.child_settlement || row.action || row.workflow) return undefined;
      const timing = { startedAt: row.created_at, endedAt: row.completed_at };
      if (row.kind === 'thinking' && row.chat?.text?.trim() && !row.chat.error)
        return { ...timing, thought: row.chat.text };
      const pending = isPending(row);
      if (!isFoldableCall(activityCallState(row), pending)) return undefined;

      if (row.workflow_call) {
        const { op, workflow_id } = row.workflow_call;
        const activePreview = pending ? [op, workflow_id].filter(Boolean).join(' · ') : undefined;
        return { ...timing, name: op, pending: pending || undefined, activePreview };
      }
      if (row.subagent) {
        if (!isIntermediateSubagent(row.subagent.op)) return undefined;
        const preview = pending ? subagentCallPreview(row.subagent, subagentRoles) : undefined;
        const activePreview = preview
          ? [preview.title, preview.detail].filter(Boolean).join(' · ')
          : undefined;
        return { ...timing, name: row.subagent.op, pending: pending || undefined, activePreview };
      }
      if (backgroundToolQualifier(row.chat?.tool_background, toolCallState(row), pending))
        return undefined;
      const name = toolDisplayName(row.chat?.tool, row.chat?.tool_server) ?? 'Tool';
      const activePreview = pending
        ? [name, toolContext(row.chat?.tool_subject, row.chat?.tool_args, row.chat?.text)]
            .filter(Boolean)
            .join(' · ')
        : undefined;
      return { ...timing, name, pending: pending || undefined, activePreview };
    },
    [isPending, subagentRoles],
  );
  const { rows: rendered, toggle } = useStepGroups(items, classify, expandedMembers);
  const [saved] = useState(() => positions.get(id));
  const spans = useMemo(
    () =>
      historyPosition
        ? historySpans(
            historyPosition,
            displayCursors(rendered, ({ row }) => row.firstDisplayCursor),
          )
        : [],
    [historyPosition, rendered],
  );
  const viewport = useRef<HTMLElement | null>(null);
  // Geometry can change without navigation (footer, streamed row, or composer resize).
  const frame = useRef(0);
  const scrollTrack = useRef({ top: 0, max: 0 });
  const tailJump = useTailJump();
  const followingRef = useRef(following);
  // Tracks prop transitions so internal re-renders while setFollowing(false) is in flight do not overwrite followingRef.current.
  const prevFollowingProp = useRef(following);
  if (prevFollowingProp.current !== following) {
    prevFollowingProp.current = following;
    followingRef.current = following;
  }
  const pauseFollow = useCallback(() => {
    tailJump.cancel();
    cancelAnimationFrame(frame.current);
    frame.current = 0;
    followingRef.current = false;
    setFollowing(false);
  }, [setFollowing, tailJump]);
  const resumeFollow = useCallback(() => {
    positions.delete(id);
    followingRef.current = true;
    setFollowing(true);
  }, [positions, id, setFollowing]);
  // Ref holds the latest followTail closure so jumpToTail can schedule pinning before useStreamScroll returns measure.
  const followTailRef = useRef<() => void>(() => {});
  const jumpToTail = useCallback(() => {
    resumeFollow();
    tailJump.start();
    // Pin physically without invoking Virtuoso's un-cancellable scrollToIndex retry timer.
    const el = viewport.current;
    if (el) {
      const max = Math.max(0, el.scrollHeight - el.clientHeight);
      el.scrollTop = max;
      scrollTrack.current = { top: el.scrollTop, max };
    }
    followTailRef.current();
  }, [resumeFollow, tailJump]);
  const recordScrollPosition = (el: HTMLElement) => {
    scrollTrack.current = {
      top: el.scrollTop,
      max: Math.max(0, el.scrollHeight - el.clientHeight),
    };
  };
  const seek = useHistorySeek(
    historyTarget,
    seekHistory,
    spans,
    windowVersion,
    () => {
      positions.delete(id);
      pauseFollow();
    },
    recordScrollPosition,
  );
  if (seek.landing?.pending) followingRef.current = false;
  const virtualKey = `${windowVersion}:${seek.landing?.version ?? ''}`;
  const { origin: firstItemIndex, indices } = useStreamIndex(rendered, virtualKey);
  const anchor =
    !seek.landing && windowVersion === 0 && saved ? (indices.get(saved.key) ?? -1) : -1;
  const at = (index: number) => rendered[index - firstItemIndex];
  const nav = useStreamScroll(
    {
      before: visible && hasMore,
      after: visible && snapshot.has_after,
      busy: loadingOlder,
      older: loadOlder,
      newer: loadNewer,
      top:
        jumpTop ??
        (() => {
          list.current?.scrollToIndex({ index: 0 });
        }),
      latest: jumpLatest ?? jumpToTail,
      pinLatest: !pagingBusy && !historyTarget ? jumpToTail : undefined,
      onUserScrollUp: () => {
        seek.interrupt();
        pauseFollow();
      },
      onUserScrollBottom: resumeFollow,
    },
    rendered,
    pagingError,
    {
      position: visible ? historyPosition : undefined,
      spans,
      seek: seek.seek,
      isPlacing: seek.isPlacing,
      pausedSeek: Boolean(seek.landing && !following),
      place: seek.place,
      onLocalScroll: recordScrollPosition,
    },
  );
  const { measure, listChanged, scrollerRef: navScrollerRef } = nav;
  // Keep scrollerRef stable so Virtuoso does not detach and re-attach its scroll listener on every render.
  const setScrollerRef = useCallback(
    (el: HTMLElement | Window | null) => {
      viewport.current = el instanceof HTMLElement ? el : null;
      navScrollerRef(el);
    },
    [navScrollerRef],
  );
  const followTail = useCallback(() => {
    if (!followingRef.current) return;
    cancelAnimationFrame(frame.current);
    frame.current = requestAnimationFrame(() => {
      frame.current = 0;
      const el = viewport.current;
      if (!el || !followingRef.current) return;
      const max = Math.max(0, el.scrollHeight - el.clientHeight);
      el.scrollTop = max;
      scrollTrack.current = { top: el.scrollTop, max };
      measure();
      tailJump.noteAtBottom(Math.max(0, max - el.scrollTop));
    });
  }, [measure, tailJump]);
  followTailRef.current = followTail;
  const latest = useRef({ indices, rendered });
  latest.current = { indices, rendered };
  const lastRow = rows.last();
  const tailKey = `${lastRow ? itemKey(lastRow) : ''}:${lastRow?.chat?.text?.length ?? 0}:${pendingMessage?.text ?? ''}:${pendingMessage?.images.length ?? 0}`;
  const prevTailKey = useRef(tailKey);
  useLayoutEffect(() => {
    if (!settlingTail || seek.landing) return;
    tailJump.start();
  }, [settlingTail, seek.landing, tailJump]);
  useLayoutEffect(() => {
    if (!settlingTail || seek.landing) return;
    const el = viewport.current;
    if (el) {
      const max = Math.max(0, el.scrollHeight - el.clientHeight);
      el.scrollTop = max;
      scrollTrack.current = { top: el.scrollTop, max };
    }
    followTail();
  }, [settlingTail, seek.landing, followTail]);
  useLayoutEffect(() => {
    if (prevTailKey.current === tailKey) return;
    prevTailKey.current = tailKey;
    if (following) followTail();
  }, [following, tailKey, followTail]);
  useLayoutEffect(
    () => () => {
      const reading = positions.get(id);
      if (reading)
        list.current?.getState((state) => {
          reading.state = state;
          reading.index = latest.current.indices.get(reading.key);
        });
    },
    [positions, id, list],
  );
  useEffect(() => {
    // The effect follows the physical viewport when disjoint navigation replaces it.
    void virtualKey;
    const el = viewport.current;
    if (!el) return;
    const items = () => Array.from(el.querySelectorAll<HTMLElement>('[data-anchor]'));
    scrollTrack.current = {
      top: el.scrollTop,
      max: Math.max(0, el.scrollHeight - el.clientHeight),
    };
    const remember = () => {
      const top = el.scrollTop;
      const max = Math.max(0, el.scrollHeight - el.clientHeight);
      const prev = scrollTrack.current;
      scrollTrack.current = { top, max };
      const jumpAction = tailJump.handleScroll({
        top,
        max,
        prevTop: prev.top,
        prevMax: prev.max,
      });
      if (jumpAction === 'repin') {
        followTail();
        return;
      }
      if (jumpAction === 'ignore' || seek.landing?.pending) return;
      // A clamp and subsequent growth can share one scroll event before the pending pin.
      // During that frame useStreamScroll handles actual upward input and cancels the pin.
      if (frame.current && followingRef.current && !snapshot.has_after) return;
      const transition = nextStreamFollow({
        following: followingRef.current,
        hasAfter: !!snapshot.has_after,
        top,
        max,
        prevTop: prev.top,
        prevMax: prev.max,
      });
      if (transition === 'pause') {
        pauseFollow();
      } else if (transition === 'resume' && !seek.landing) {
        resumeFollow();
        return;
      } else if (followingRef.current) {
        return;
      }
      const rectTop = el.getBoundingClientRect().top;
      const first = items().find((row) => row.getBoundingClientRect().bottom > rectTop);
      if (first?.dataset.anchor)
        positions.set(id, {
          key: first.dataset.anchor,
          offset: rectTop - first.getBoundingClientRect().top,
        });
    };
    // A docked column changes wrapping above the reader. Keep the same
    // passage even when the previous offset no longer fits in that row.
    const resize = new ResizeObserver(() => {
      if (followingRef.current) return followTail();
      const reading = positions.get(id);
      if (!reading) return;
      const index = latest.current.indices.get(reading.key);
      const key = index === undefined ? undefined : latest.current.rendered[index]?.item.key;
      const row = items().findLast((item) => item.dataset.anchor === key);
      if (row && reading.offset >= row.offsetHeight) {
        el.scrollTop -= reading.offset - Math.max(0, row.offsetHeight - 18);
      }
    });
    resize.observe(el);
    el.addEventListener('scroll', remember);
    return () => {
      cancelAnimationFrame(frame.current);
      frame.current = 0;
      resize.disconnect();
      el.removeEventListener('scroll', remember);
    };
  }, [
    positions,
    id,
    pauseFollow,
    resumeFollow,
    followTail,
    tailJump,
    snapshot.has_after,
    virtualKey,
    seek.landing,
  ]);

  return (
    <FloatingScrollNav
      className="sf-history"
      nav={nav}
      busy={pagingBusy}
      error={pagingError}
      viewportId={viewportId}
      footer={progress}
    >
      <Virtuoso
        ref={list}
        key={virtualKey}
        id={viewportId}
        components={{ Footer: TimelineFooter }}
        context={{ taskId: id, pendingMessage: snapshot.has_after ? undefined : pendingMessage }}
        scrollerRef={setScrollerRef}
        tabIndex={0}
        rangeChanged={({ endIndex }) => {
          listChanged();
          const row = at(endIndex);
          if (row)
            setVisibleEnd?.(
              (row.kind === 'group-header' ? (row.members.at(-1) ?? row.item) : row.item).row
                .cursor,
            );
        }}
        className="sf-timeline"
        restoreStateFrom={anchor >= 0 && saved?.index === anchor ? saved.state : undefined}
        totalCount={rendered.length}
        defaultItemHeight={STREAM_DEFAULT_ITEM_HEIGHT}
        computeItemKey={(index) => at(index)?.key ?? index}
        firstItemIndex={firstItemIndex}
        initialTopMostItemIndex={
          seek.landing
            ? (seek.landing.row?.index ?? 0)
            : anchor >= 0
              ? { index: anchor, align: 'start', offset: saved?.offset }
              : startAtTop || settlingTail
                ? 0
                : { index: 'LAST', align: 'end' }
        }
        itemsRendered={() => {
          listChanged();
          if (tailJump.active.current) followTail();
        }}
        totalListHeightChanged={() => {
          listChanged();
          if (tailJump.active.current) tailJump.noteGrowth();
          followTail();
        }}
        itemContent={(index) => {
          const item = at(index);
          if (!item) return null;
          if (item.kind === 'group-header')
            return (
              <div className="sf-step-group-header" data-anchor={item.item.key}>
                <StepGroupRow
                  steps={item.steps}
                  expanded={item.expanded}
                  now={now}
                  onToggle={() => toggle(item.members, !item.expanded)}
                />
              </div>
            );
          const { row } = item.item;
          return (
            <div className={item.kind === 'group-child' ? 'sf-step-group-child' : undefined}>
              <ActivityItem
                row={row}
                snapshot={snapshot}
                onSelect={onSelect}
                onFile={onFile}
                subagentRoles={subagentRoles}
                pending={isPending(row)}
                now={now}
                openItems={openItems}
              />
            </div>
          );
        }}
      />
    </FloatingScrollNav>
  );
}
