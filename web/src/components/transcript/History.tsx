import { type ReactNode, useCallback, useEffect, useId, useMemo, useRef, useState } from 'react';
import { Virtuoso } from 'react-virtuoso';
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
import { type MemoryLanding, useMemoryLanding } from '../stream/useMemoryLanding';
import { useStepGroups } from '../stream/useStepGroups';
import {
  readingRowIndex,
  type SavedReadingPosition,
  useStreamIndex,
  useStreamInitialTarget,
} from '../stream/useStreamIndex';
import { STREAM_DEFAULT_ITEM_HEIGHT, useStreamScroll } from '../stream/useStreamScroll';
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

// Interactive targets inside a message handle their own clicks without toggling the touch pill.
const interactiveMessageTarget =
  'a, button, summary, input, textarea, select, [role="button"], [role="link"], .sf-message-meta';

// Identifies non-hover pointers where message metadata opens on tap instead of mouse hover.
function isTouchPointer() {
  return typeof window !== 'undefined' && window.matchMedia?.('(hover: none)').matches === true;
}

// Ignores interactive elements and active text selections when toggling the touch metadata pill.
function touchMessageAnchor(event: MouseEvent) {
  if (!isTouchPointer()) return undefined;
  if (!(event.target instanceof Element)) return undefined;
  if (event.target.closest(interactiveMessageTarget)) return undefined;
  if (window.getSelection()?.toString()) return undefined;
  return event.target.closest('article.sf-message')?.getAttribute('data-anchor') ?? undefined;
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
  openOnLanding,
  metaOpen,
}: Props & {
  row: HistoryRow;
  subagentRoles: Record<string, string>;
  pending: boolean;
  now: number;
  /** Shares step disclosure choices across row virtualization and reading restoration. */
  openItems: Set<string>;
  /** Opens the exact disclosed row on a new landing. */
  openOnLanding?: number;
  /** Whether the touch floating metadata pill is open for this message. */
  metaOpen?: boolean;
}) {
  const { chat, kind } = row;
  const key = itemKey(row);
  const [expanded, setExpanded] = useState(() => openItems.has(key) || openOnLanding !== undefined);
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
          openOnLanding={openOnLanding}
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
    const hasStatus = Boolean(promptStatus || inlineOutcome);
    return (
      <article
        className="sf-message sf-message-prompt"
        data-speaker="You"
        data-anchor={key}
        data-meta-open={metaOpen ? 'true' : undefined}
      >
        <div className="sf-message-overlay">
          <div className="sf-message-meta">
            <OperationTiming
              timestamp={row.created_at}
              leading={text && <CopyButton message text={text} timestamp={row.created_at} />}
            />
          </div>
        </div>
        <div className="sf-prompt-main">
          {chat?.images && <Attachments task={snapshot.task.id} images={chat.images} />}
          {text && (
            <pre className="sf-plain-text">
              {renderTextWithFileLinks(text, links, source, open)}
            </pre>
          )}
          {hasStatus && (
            <div className="sf-message-status">
              {promptStatus && (
                <span className="sf-pill" data-state={promptStatus.state}>
                  {promptStatus.label}
                </span>
              )}
              {inlineOutcome && <b data-state={inlineOutcome}>{outcomeLabel(inlineOutcome)}</b>}
            </div>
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
      </article>
    );
  }
  if (answer) {
    const partial =
      row.partial ||
      (kind === 'turn_finished' &&
        !chat.interrupted_answer_id &&
        (row.outcome === 'stopped' || row.outcome === 'failed'));
    const hasStatus = Boolean(partial || inlineOutcome);
    return (
      <article
        className="sf-message sf-message-answer"
        data-speaker="Answer"
        data-anchor={key}
        data-meta-open={metaOpen ? 'true' : undefined}
      >
        <div className="sf-message-overlay">
          <div className="sf-message-meta">
            <OperationTiming
              timestamp={row.created_at}
              leading={text && <CopyButton message text={text} timestamp={row.created_at} />}
            />
          </div>
        </div>
        <div className="sf-answer-main">
          {chat?.images && <Attachments task={snapshot.task.id} images={chat.images} />}
          {text && <Answer text={text} links={links} source={source} onOpenFile={open} />}
          {hasStatus && (
            <div className="sf-message-status">
              {partial && <span className="sf-pill">Partial</span>}
              {inlineOutcome && <b data-state={inlineOutcome}>{outcomeLabel(inlineOutcome)}</b>}
            </div>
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

// A detached task's reading position, with a physical fallback for unmeasured rows.
interface HistoryPosition extends SavedReadingPosition {
  /** Keys of open step disclosures, applied before measuring the restored passage. */
  openItems: Set<string>;
}

// Tasks absent from the map have no saved reading position.
export type HistoryPositions = Map<string, HistoryPosition>;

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
  hasMore,
  loadingOlder,
  loadOlder,
  loadNewer,
  jumpTop,
  jumpLatest,
  pagingBusy = loadingOlder,
  pagingError,
  setVisibleEnd,
  pendingMessage,
  progress,
  expandedMembers,
  visible = true,
  historyPosition,
  seekHistory,
  historyTarget,
  memoryLanding,
  find,
  notice,
}: Props &
  HistoryNavigation & {
    /** Live progress displayed below the scroller and beside its history rail. */
    progress?: ReactNode;
    /** Whether another older page exists. */
    hasMore: boolean;
    /** Activity state of the earlier-page control. */
    loadingOlder: boolean;
    /** Prepends one page. */
    loadOlder: () => void | Promise<void>;
    /** Appends one page to a detached window. */
    loadNewer?: () => void | Promise<void>;
    /** Opens the oldest window. */
    jumpTop?: () => Promise<boolean | undefined>;
    /** Returns directly to the live tail. */
    jumpLatest?: () => Promise<boolean | undefined>;
    /** Whether any paging operation is running. */
    pagingBusy?: boolean;
    /** Latest navigation failure. */
    pagingError?: Error;
    /** Reports the cursor of the newest visible member. */
    setVisibleEnd?: (cursor: number) => void;
    /** Reading positions retained across view switches. */
    positions: HistoryPositions;
    /** Submitted message not yet in the durable timeline. */
    pendingMessage?: PendingMessage;
    /** Full membership of the stream's expanded groups. */
    expandedMembers?: Set<string>;
    /** Whether paging controls may react to viewport input. */
    visible?: boolean;
    /** Accepted search or find jump. */
    memoryLanding?: MemoryLanding;
    /** Floating conversation find controls. */
    find?: ReactNode;
    /** Feedback from a stale or failed search jump. */
    notice?: string;
  }) {
  const id = snapshot.task.id;
  const viewportId = useId();
  const [saved] = useState(() => positions.get(id));
  const [openItems] = useState(() => saved?.openItems ?? new Set<string>());
  const scrollerNode = useRef<HTMLElement | null>(null);
  const [openMeta, setOpenMeta] = useState<{ taskId: string; anchor: string } | null>(null);
  const openMetaKey = openMeta?.taskId === id ? openMeta.anchor : null;

  // Handle touch message tap delegation and outside-tap/Escape dismissal for the floating pill.
  useEffect(() => {
    const handleClick = (event: MouseEvent) => {
      if (!scrollerNode.current?.contains(event.target as Node | null)) return;
      const anchor = touchMessageAnchor(event);
      if (!anchor) return;
      setOpenMeta((current) =>
        current?.taskId === id && current.anchor === anchor ? null : { taskId: id, anchor },
      );
    };
    document.addEventListener('click', handleClick);
    return () => {
      document.removeEventListener('click', handleClick);
    };
  }, [id]);

  useEffect(() => {
    if (!openMetaKey) return;
    const handlePointerDown = (event: PointerEvent) => {
      const article =
        event.target instanceof Element ? event.target.closest('article.sf-message') : null;
      if (article?.getAttribute('data-anchor') !== openMetaKey) setOpenMeta(null);
    };
    const handleKeyDown = (event: KeyboardEvent) => {
      if (event.key === 'Escape') setOpenMeta(null);
    };
    document.addEventListener('pointerdown', handlePointerDown);
    document.addEventListener('keydown', handleKeyDown);
    return () => {
      document.removeEventListener('pointerdown', handlePointerDown);
      document.removeEventListener('keydown', handleKeyDown);
    };
  }, [openMetaKey]);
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
  const jump = memoryLanding?.jump;
  const match = jump && items.find(({ row }) => row.firstDisplayCursor === jump.aroundCursor);
  const target = useMemoryLanding(rendered, memoryLanding, match?.key, toggle);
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
  const nav = useStreamScroll(
    {
      initialFollowing: saved ? false : undefined,
      before: hasMore,
      after: snapshot.has_after,
      busy: loadingOlder,
      covered: !visible,
      older: loadOlder,
      newer: loadNewer,
      top: jumpTop,
      latest: jumpLatest,
      onViewportChange: (el, following) => {
        if (following) {
          positions.delete(id);
          return;
        }
        const rectTop = el.getBoundingClientRect().top;
        const first = [...el.querySelectorAll<HTMLElement>('[data-anchor]')].find(
          (row) => row.getBoundingClientRect().bottom > rectTop,
        );
        if (first?.dataset.anchor)
          positions.set(id, {
            anchor: first.dataset.anchor,
            groupKey: first.dataset.groupKey,
            offset: rectTop - first.getBoundingClientRect().top,
            top: el.scrollTop,
            openItems,
          });
        else if (!positions.has(id)) positions.set(id, { offset: 0, top: el.scrollTop, openItems });
      },
      onResize: (el, following) => {
        if (following) return;
        const reading = positions.get(id);
        const index = readingRowIndex(indices, reading);
        const key = index === undefined ? undefined : rendered[index]?.key;
        const row = [...el.querySelectorAll<HTMLElement>('[data-anchor]')].find(
          ({ dataset }) => (dataset.groupKey ?? dataset.anchor) === key,
        );
        // A docked column can rewrap the passage so the old offset no longer fits.
        if (row && reading && reading.offset >= row.offsetHeight)
          el.scrollTop -= reading.offset - Math.max(0, row.offsetHeight - 18);
      },
    },
    rendered,
    pagingError,
    {
      position: visible ? historyPosition : undefined,
      spans,
      seek: seekHistory,
      target: target ?? historyTarget,
    },
  );
  const { placement, virtualKey, seekIndex, listChanged, restoreOffset, scrollerRef } = nav;
  const setScroller = useCallback(
    (node: HTMLElement | Window | null) => {
      scrollerNode.current = node instanceof HTMLElement ? node : null;
      scrollerRef(node);
    },
    [scrollerRef],
  );
  const { origin: firstItemIndex, indices } = useStreamIndex(rendered, virtualKey);
  const initialTarget = useStreamInitialTarget(placement, indices, saved, restoreOffset, seekIndex);
  const at = (index: number) => rendered[index - firstItemIndex];

  return (
    <FloatingScrollNav
      className="sf-history"
      nav={nav}
      busy={pagingBusy}
      error={pagingError}
      viewportId={viewportId}
      footer={progress}
      find={find}
      notice={notice}
    >
      <Virtuoso
        key={virtualKey}
        id={viewportId}
        components={{ Footer: TimelineFooter }}
        context={{ taskId: id, pendingMessage: snapshot.has_after ? undefined : pendingMessage }}
        scrollerRef={setScroller}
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
        totalCount={rendered.length}
        defaultItemHeight={STREAM_DEFAULT_ITEM_HEIGHT}
        computeItemKey={(index) => at(index)?.key ?? index}
        firstItemIndex={firstItemIndex}
        initialTopMostItemIndex={initialTarget}
        itemsRendered={listChanged}
        totalListHeightChanged={listChanged}
        itemContent={(index) => {
          const item = at(index);
          if (!item) return null;
          if (item.kind === 'group-header')
            return (
              <div
                className="sf-step-group-header"
                data-anchor={item.item.key}
                data-group-key={item.key}
              >
                <StepGroupRow
                  steps={item.steps}
                  expanded={item.expanded}
                  now={now}
                  onToggle={() => toggle(item.members, !item.expanded)}
                />
              </div>
            );
          const { row } = item.item;
          const landed = item.key === match?.key;
          return (
            <div
              data-find-match={(landed && !!jump?.findQuery) || undefined}
              className={[
                item.kind === 'group-child' && 'sf-step-group-child',
                landed && 'sf-memory-landed',
              ]
                .filter(Boolean)
                .join(' ')}
            >
              <ActivityItem
                row={row}
                snapshot={snapshot}
                onSelect={onSelect}
                onFile={onFile}
                subagentRoles={subagentRoles}
                pending={isPending(row)}
                now={now}
                openItems={openItems}
                openOnLanding={
                  landed && (jump?.expandTool || jump?.findQuery) ? jump.token : undefined
                }
                metaOpen={openMetaKey === item.item.key}
              />
            </div>
          );
        }}
      />
    </FloatingScrollNav>
  );
}
