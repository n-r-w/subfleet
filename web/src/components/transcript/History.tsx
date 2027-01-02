import {
  memo,
  type ReactNode,
  useCallback,
  useContext,
  useId,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
} from 'react';
import { Virtuoso } from 'react-virtuoso';
import type { Activity } from '../../api/types';
import { hasPendingNested } from '../../state/nestedTools';
import { ordinaryExceptions, outgoingExceptionKey, outgoingKey } from '../../state/outgoing';
import {
  type FileRequest,
  TranscriptGrantContinuity,
  taskInlineFileSource,
  useRetainedTaskTool,
  useTaskFiles,
} from '../../state/sourceFiles';
import {
  isFoldableCall,
  isIntermediateSubagent,
  isSubagentQuery,
  type Step,
  useStepGroupHeaders,
} from '../../state/stepGroups';
import { type HistoryRow, hasTaskAnchor, itemKey, type TaskState } from '../../state/taskHistory';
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
import { type StreamRowCopy, useStreamContextMenu } from '../stream/useStreamContextMenu';
import {
  readingRowIndex,
  type SavedReadingPosition,
  sameStreamMembers,
  useStreamIndex,
  useStreamInitialTarget,
  visibleStreamMembers,
} from '../stream/useStreamIndex';
import { STREAM_DEFAULT_ITEM_HEIGHT, useStreamScroll } from '../stream/useStreamScroll';
import { BoundedPayloadBlock } from '../ui/BoundedPayloadBlock';
import { DisclosureSummary } from '../ui/Disclosure';
import { type CallIconState, EntityIcon } from '../ui/EntityIcon';
import { OperationTiming } from '../ui/Timing';
import { backgroundToolQualifier, isSuccessfulBackgroundTool } from './backgroundTool';
import { ChildSettlement, Delegation } from './Delegation';
import { OutgoingException } from './OutgoingException';
import { nativeWait, SubagentCallBody } from './SubagentCallBody';
import { ToolDetailBody, ToolPayload } from './ToolPayload';
import { Answer } from './TranscriptEntryBody';
import { useTaskToolDetail } from './useToolDetail';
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

// Labels a standalone non-baseline turn-finished event when no message carries it.
function finishLabel(outcome: Activity['outcome']) {
  switch (outcome) {
    case 'failed':
      return 'Failed';
    case 'stopped':
      return stoppedLabel;
    default:
      return 'Finished';
  }
}

// Context passed to the stable virtualized list footer so progress updates never remount it.
interface HistoryFooterContext {
  /** Live progress rendered at the end of the scrollable stream. */
  progress?: ReactNode;
}

// Renders live progress inside the scrollable stream tail rather than pinning a bar below it.
function HistoryFooter({ context }: { context?: HistoryFooterContext }) {
  return <>{context?.progress ?? null}</>;
}

// Keep Virtuoso's custom component identity stable so live progress updates pass through context without remounting.
const historyComponents = { Footer: HistoryFooter };

// Plain tool rows use the native event kind and explicit failures for their execution state.
function toolCallState({ kind, chat, completed_at }: HistoryRow): CallIconState | undefined {
  if (!(kind === 'tool_call' || kind === 'tool_result' || chat?.tool)) return undefined;
  if (chat?.tool_failed) return 'failed';
  return kind === 'tool_result' || completed_at ? 'succeeded' : 'pending';
}

// Structured calls take precedence over plain tool facts when determining timing.
function activityCallState(row: HistoryRow): CallIconState | undefined {
  return (
    row.workflow_call?.state ??
    row.subagent?.state ??
    (row.kind === 'thinking' ? undefined : toolCallState(row))
  );
}

// Remember native disclosure choices even when virtualization unmounts the row.
function useActivityDisclosure(
  openItems: Set<string>,
  key: string,
  openToken?: number,
  consumed?: { current?: number },
) {
  const [open, setOpen] = useState(() => openItems.has(key));
  useLayoutEffect(() => {
    if (openToken === undefined || !consumed || consumed.current === openToken) return;
    consumed.current = openToken;
    openItems.add(key);
    setOpen(true);
  }, [openItems, key, openToken, consumed]);
  return {
    open,
    onToggle: (event: React.ToggleEvent<HTMLDetailsElement>) => {
      const open = event.currentTarget.open;
      if (open) openItems.add(key);
      else openItems.delete(key);
      setOpen(open);
    },
  };
}

// Label for the optional historical delivery failure disclosure.
const technicalDetailsLabel = 'Technical details';

// The historical failure disclosure does not share state with the row's regular payload.
function TechnicalDetails({
  error,
  item,
  openItems,
}: {
  /** Original error text for the historical message. */
  error: string;
  /** Stable timeline item identity. */
  item: string;
  /** Disclosure choices shared across virtual remounts. */
  openItems: Set<string>;
}) {
  const disclosure = useActivityDisclosure(openItems, `technical-details:${item}`);
  return (
    <details className="sf-failure" {...disclosure}>
      <DisclosureSummary>{technicalDetailsLabel}</DisclosureSummary>
      {disclosure.open && <pre className="sf-plain-text">{error}</pre>}
    </details>
  );
}

// A deferred body only reads while its disclosure is mounted.
function DeferredActivityBody({
  taskId,
  row,
  revision,
  grantEpoch,
  onFile,
  expanded,
  stale,
  pending,
}: {
  /** Whether nested work can still run. */
  pending?: boolean;
  /** Owner of the logical payload. */
  taskId: string;
  /** Loaded endpoint and projection state. */
  row: HistoryRow;
  /** Logical projection version. */
  revision: number;
  /** Continuity epoch for file grants. */
  grantEpoch: number;
  /** Opens a grant from the complete payload. */
  onFile: Props['onFile'];
  /** Whether to render the payload or only refresh the collapsed projection. */
  expanded: boolean;
  /** Whether this read must also repair the retained projection. */
  stale: boolean;
}) {
  const version = { revision, grantEpoch };
  const detail = useTaskToolDetail(taskId, row, version);
  useRetainedTaskTool(taskId, row, version, stale && !!detail.payload);
  return expanded ? <ToolDetailBody pending={pending} detail={detail} onOpenFile={onFile} /> : null;
}

// ActivityItem renders one projected fact without interpreting native tool output.
const ActivityItem = memo(function ActivityItem({
  row,
  taskId,
  onSelect,
  onFile,
  sessions,
  subagentRoles,
  pending,
  live,
  streaming,
  error,
  openItems,
  openOnLanding,
  consumedLanding,
  grantEpoch,
  revision,
  stale,
  refreshVisible,
}: Pick<Props, 'onSelect' | 'onFile'> & {
  /** Projected fact for this row. */
  row: HistoryRow;
  /** Task that owns attachments and file grants. */
  taskId: string;
  /** Session inventory, only needed by delegation and wait rows. */
  sessions?: TaskState['sessions'];
  /** Role labels for local subagents. */
  subagentRoles: Record<string, string>;
  /** Whether this operation is still in progress. */
  pending: boolean;
  /** Whether the timeline is visible. */
  live: boolean;
  /** Whether this is the current streaming answer. */
  streaming: boolean;
  /** Inline error not already shown by the chat-level status. */
  error?: string;
  /** Shares step disclosure choices across row virtualization and reading restoration. */
  openItems: Set<string>;
  /** Opens the exact disclosed row on a new landing. */
  openOnLanding?: number;
  /** Most recent jump opened by this virtualized timeline. */
  consumedLanding: { current?: number };
  /** Grant epoch of the displayed task. */
  grantEpoch: number;
  /** Revision of the logical detail, independent of its endpoint cursor. */
  revision: number;
  /** Whether this row straddles an unresolved discontinuity. */
  stale: boolean;
  /** Whether the stale logical row is inside the measured viewport. */
  refreshVisible: boolean;
}) {
  const { chat, kind, outgoing } = row;
  const key = itemKey(row);
  const timingAttrs = {
    'data-anchor': key,
    'data-timing-target': key,
  } as const;
  const disclosure = useActivityDisclosure(
    openItems,
    key,
    row.workflow ? undefined : openOnLanding,
    consumedLanding,
  );
  const expanded = disclosure.open;
  const steer = kind === 'turn_steered';
  const prompt = chat && (kind === 'input_sent' || kind === 'turn_accepted' || steer);
  const answer = chat && (kind === 'text' || (kind === 'turn_finished' && chat.text));
  const deferred = stale || chat?.tool_payload_deferred === true;
  const available = useTaskFiles(
    taskId,
    row,
    (expanded && !deferred) || !!outgoing || !!prompt || !!answer,
  );
  const links = useMemo(
    () => (outgoing?.file_links ?? chat?.file_links)?.filter((l) => available.has(l.token)),
    [available, chat?.file_links, outgoing?.file_links],
  );
  const source = taskInlineFileSource(row);
  const open = onFile;
  const argLinks =
    expanded && chat?.tool_arg_links
      ? Object.fromEntries(
          Object.entries(chat.tool_arg_links).map(([key, grants]) => [
            key,
            grants.filter((link) => available.has(link.token)),
          ]),
        )
      : undefined;
  if (row.child_settlement)
    return (
      <article {...timingAttrs}>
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
      <article {...timingAttrs}>
        <Delegation action={row.action} onSelect={onSelect} sessions={sessions ?? []} live={live} />
      </article>
    );
  if (outgoing)
    return (
      <article className="sf-message sf-message-prompt" data-speaker="You" {...timingAttrs}>
        <OperationTiming timestamp={outgoing.accepted_at ?? row.created_at} />
        <div className="sf-prompt-main">
          {!!outgoing.images.length && <Attachments task={taskId} images={outgoing.images} />}
          {outgoing.text && (
            <pre className="sf-plain-text">
              {renderTextWithFileLinks(outgoing.text, links, source, open)}
            </pre>
          )}
          {outgoing.exception && (
            <OutgoingException
              id={outgoingExceptionKey(outgoing)}
              group={outgoingKey(outgoing)}
              text={outgoing.text}
              parts={outgoing.images}
              at={outgoing.accepted_at}
              exception={outgoing.exception}
            />
          )}
        </div>
      </article>
    );
  const text = chat?.text;
  const toolState = toolCallState(row);
  const tool = toolState !== undefined;
  const timestamp = <OperationTiming timestamp={row.created_at} />;
  const callTiming = (
    <OperationTiming
      timestamp={row.created_at}
      completedAt={row.completed_at}
      pending={pending}
      live={live}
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
      <article {...timingAttrs}>
        {hasWorkflowCallBody(call) ? (
          <details className="sf-step" {...disclosure}>
            <DisclosureSummary className="sf-row sf-stream-summary">{heading}</DisclosureSummary>
            {expanded && (
              <div>
                <WorkflowCallBody call={call} />
              </div>
            )}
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
      ? nativeWait(call, subagentRoles, sessions ?? [], taskId, onSelect)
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
      <article {...timingAttrs}>
        {wait || hasSubagentCallBody(call) ? (
          <details className={wait ? 'sf-step sf-wait-step' : 'sf-step'} {...disclosure}>
            <DisclosureSummary className="sf-row sf-stream-summary">{heading}</DisclosureSummary>
            {expanded &&
              (waitSummary?.body ?? <SubagentCallBody call={call} subagentRoles={subagentRoles} />)}
          </details>
        ) : (
          <div className="sf-step sf-row">{heading}</div>
        )}
      </article>
    );
  }
  if (row.workflow)
    return (
      <article {...timingAttrs}>
        <details className="sf-step" {...disclosure}>
          <DisclosureSummary className="sf-row sf-stream-summary">
            <WorkflowEventHeading event={row.workflow} />
            {timestamp}
          </DisclosureSummary>
          {expanded && <WorkflowEventBody event={row.workflow} />}
        </details>
      </article>
    );
  if (tool || kind === 'thinking') {
    const background = chat?.tool_background;
    const qualifier = backgroundToolQualifier(background, toolState, pending);
    const toolName = toolDisplayName(chat?.tool, chat?.tool_server);
    const context =
      tool &&
      !expanded &&
      toolContext(chat?.tool_subject, chat?.tool_args, text, chat?.tool_preview);
    const thinkingTitle = !tool ? singleLine(text) || undefined : undefined;
    return (
      <article {...timingAttrs}>
        <details className="sf-step" {...disclosure}>
          <DisclosureSummary className="sf-row sf-stream-summary">
            <EntityIcon
              kind={tool ? 'tool' : 'thinking'}
              callState={
                toolState === 'failed'
                  ? 'failed'
                  : pending
                    ? 'pending'
                    : toolState === 'pending'
                      ? undefined
                      : toolState
              }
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
          {tool && deferred && (expanded || (stale && refreshVisible)) && (
            <DeferredActivityBody
              pending={pending}
              taskId={taskId}
              row={row}
              revision={revision}
              grantEpoch={grantEpoch}
              onFile={open}
              expanded={expanded}
              stale={stale}
            />
          )}
          {expanded &&
            (tool
              ? !deferred && (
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
                )
              : text && (
                  <pre className="sf-plain-text">
                    {renderTextWithFileLinks(text, links, source, open)}
                  </pre>
                ))}
          {expanded && !tool && chat?.error && (
            <BoundedPayloadBlock label="Error" text={chat.error} error />
          )}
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
      <article className="sf-message sf-message-prompt" data-speaker="You" {...timingAttrs}>
        <OperationTiming timestamp={row.created_at} />
        <div className="sf-prompt-main">
          {chat?.images && <Attachments task={taskId} images={chat.images} />}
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
          {error && <TechnicalDetails error={error} item={key} openItems={openItems} />}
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
      <article className="sf-message sf-message-answer" data-speaker="Answer" {...timingAttrs}>
        <OperationTiming timestamp={row.created_at} />
        <div className="sf-answer-main">
          {chat?.images && <Attachments task={taskId} images={chat.images} />}
          {text && (
            <Answer
              text={text}
              links={links}
              source={source}
              onOpenFile={open}
              streamingKey={streaming ? key : undefined}
            />
          )}
          {hasStatus && (
            <div className="sf-message-status">
              {partial && <span className="sf-pill">Partial</span>}
              {inlineOutcome && <b data-state={inlineOutcome}>{outcomeLabel(inlineOutcome)}</b>}
            </div>
          )}
          {error && <TechnicalDetails error={error} item={key} openItems={openItems} />}
        </div>
      </article>
    );
  }
  if (!finished || text || error)
    return (
      <article {...timingAttrs}>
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
    <article {...timingAttrs}>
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
});

// A detached task's reading position, with a physical fallback for unmeasured rows.
interface HistoryPosition extends SavedReadingPosition {
  /** Keys of open step disclosures, applied before measuring the restored passage. */
  openItems: Set<string>;
}

// Tasks absent from the map have no saved reading position.
export type HistoryPositions = Map<string, HistoryPosition>;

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
  registerFollowing,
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
    /** Live progress displayed at the end of the scrollable stream. */
    progress?: ReactNode;
    /** Whether another older page exists. */
    hasMore: boolean;
    /** Activity state of the earlier-page control. */
    loadingOlder: boolean;
    /** Prepends one page. */
    loadOlder: () => Promise<boolean | undefined>;
    /** Appends one page to a detached window. */
    loadNewer?: () => Promise<boolean | undefined>;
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
    /** Connects the viewport's current intent to the selected task. */
    registerFollowing?: (taskId: string, sample: () => boolean) => () => void;
    /** Reading positions retained across view switches. */
    positions: HistoryPositions;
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
  const confirmedGrants = useContext(TranscriptGrantContinuity);
  // Rows keep stable event props while actions still read the latest shell handlers.
  const actions = useRef({ onFile, onSelect });
  useLayoutEffect(() => {
    actions.current = { onFile, onSelect };
  }, [onFile, onSelect]);
  const openFile = useCallback((request: FileRequest) => actions.current.onFile(request), []);
  const selectSession = useCallback((id: string) => actions.current.onSelect(id), []);
  const [saved] = useState(() => positions.get(id));
  const savedGeneration = useRef(snapshot.placementResetGen);
  useLayoutEffect(() => {
    if (savedGeneration.current === snapshot.placementResetGen) return;
    savedGeneration.current = snapshot.placementResetGen;
    positions.delete(id);
  }, [id, positions, snapshot.placementResetGen]);
  const [openItems] = useState(() => saved?.openItems ?? new Set<string>());
  const consumedLanding = useRef<number | undefined>(undefined);
  const [visibleMembers, setVisibleMembers] = useState<ReadonlySet<string>>(() => new Set());
  const hasStale = useMemo(
    () => snapshot.toolRevisions.some(({ stale }) => stale === true),
    [snapshot.toolRevisions],
  );
  const { rows } = snapshot.history;
  const { timeline, chat, task, sessions, has_after: hasAfter } = snapshot;
  const { status: chatStatus, attempt_id: attemptId, error: currentError } = chat ?? {};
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
      if (
        !hasPendingNested(row.chat?.nested_tools) &&
        (row.completed_at || activityCallState(row) !== 'pending')
      )
        return false;
      const attempt = row.chat?.attempt_id;
      if (attempt !== undefined && settledAttempts.has(attempt)) return false;
      if (task.archived) return false;
      if (task.kind === 'external') return true;
      // A newer streamed attempt may arrive before the managed chat summary refreshes.
      if (attempt !== undefined && attemptId !== undefined && attempt !== attemptId)
        return attempt > attemptId;
      return (chatStatus ?? task.status) === 'working';
    },
    [attemptId, chatStatus, settledAttempts, task.archived, task.kind, task.status],
  );
  // Throttle only an answer at the active attempt's loaded tail. A lost grant cut
  // must drop links immediately, even when the answer would otherwise be throttled.
  const streamingKey = useMemo(() => {
    if (
      !confirmedGrants ||
      hasAfter ||
      task.archived ||
      chatStatus !== 'working' ||
      attemptId === undefined ||
      settledAttempts.has(attemptId)
    )
      return undefined;
    const tail = rows.last();
    return tail?.kind === 'text' &&
      tail.chat?.attempt_id === attemptId &&
      !tail.partial &&
      !tail.completed_at
      ? itemKey(tail)
      : undefined;
  }, [confirmedGrants, hasAfter, task.archived, chatStatus, attemptId, settledAttempts, rows]);
  const subagentRoles = useMemo(() => {
    const roles: Record<string, string> = {};
    for (const session of sessions) {
      // Only direct children use local IDs in the managed caller's namespace.
      if (session.orchestrator_id === id) roles[session.local_id] = session.agent;
    }
    return roles;
  }, [id, sessions]);
  const deliveryErrors = useMemo(() => ordinaryExceptions(snapshot), [snapshot]);
  const items = useMemo(
    () =>
      rows
        .filter((row) => {
          if (!row.chat || (row.kind !== 'turn_finished' && row.kind !== 'submission_failed'))
            return true;
          // Baseline completed turns without answer text or diagnostics must not render a standalone row.
          if (
            row.kind === 'turn_finished' &&
            !row.chat.text &&
            !row.chat.error &&
            (!row.outcome || row.outcome === 'completed')
          )
            return false;
          const exception = deliveryErrors.get(row.chat.attempt_id);
          if (!exception || (row.chat.error && row.chat.error !== exception.diagnostic))
            return true;
          if (row.kind === 'turn_finished' && row.chat.text) return true;
          return !!row.chat.text && row.chat.text !== exception.diagnostic;
        })
        .map((row) => ({ key: itemKey(row), row }))
        .toArray(),
    [rows, deliveryErrors],
  );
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
        ? [
            name,
            toolContext(
              row.chat?.tool_subject,
              row.chat?.tool_args,
              row.chat?.text,
              row.chat?.tool_preview,
            ),
          ]
            .filter(Boolean)
            .join(' · ')
        : undefined;
      return { ...timing, name, pending: pending || undefined, activePreview };
    },
    [isPending, subagentRoles],
  );
  const { rows: rendered, toggle } = useStepGroups(items, classify, expandedMembers);
  const jump = memoryLanding?.jump;
  const match =
    jump &&
    items.find(({ row }) => hasTaskAnchor(row, jump.resolvedAnchorCursor ?? jump.aroundCursor));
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
        if (hasStale) {
          const members = visibleStreamMembers(
            el,
            '[data-anchor]',
            ({ dataset }) => dataset.groupKey ?? dataset.anchor,
          );
          setVisibleMembers((old) => (sameStreamMembers(old, members) ? old : members));
        }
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
    snapshot.placementResetGen,
  );
  const {
    placement,
    virtualKey,
    seekIndex,
    listChanged,
    restoreOffset,
    scrollerRef,
    isFollowing,
    viewportChanged,
  } = nav;
  useLayoutEffect(() => {
    if (visible && hasStale) viewportChanged();
  }, [hasStale, viewportChanged, visible]);
  useLayoutEffect(() => registerFollowing?.(id, isFollowing), [id, isFollowing, registerFollowing]);
  const virtuosoContext = useMemo<HistoryFooterContext>(() => ({ progress }), [progress]);
  const copyByTarget = useMemo(() => {
    const map = new Map<string, StreamRowCopy>();
    for (const { key, row } of items) {
      const text = row.outgoing?.text ?? row.chat?.text;
      if (!text?.trim()) continue;
      if (
        row.outgoing ||
        row.kind === 'input_sent' ||
        row.kind === 'turn_accepted' ||
        row.kind === 'turn_steered' ||
        row.kind === 'text' ||
        row.kind === 'turn_finished'
      ) {
        map.set(key, { text, label: 'Copy message' });
      } else if (row.kind === 'thinking') {
        map.set(key, { text, label: 'Copy' });
      }
    }
    return map;
  }, [items]);
  const resolveCopy = useCallback((target: string) => copyByTarget.get(target), [copyByTarget]);
  const contextMenu = useStreamContextMenu(id, scrollerRef, resolveCopy, (key) => {
    const row = items.find((item) => item.key === key)?.row;
    if (!task.memory_ref || !row || row.child_settlement || row.firstDisplayCursor <= 0) return;
    return {
      reference: task.memory_ref,
      cursor: row.firstDisplayCursor,
      referenceCursor: row.chat?.tool_anchor_cursor ?? row.firstDisplayCursor,
      slot: 0,
      tool: !!activityCallState(row) || !!row.action || !!row.workflow,
      revision: `${chat?.attempt_id}:${chat?.status ?? task.status}:${settledAttempts.size}`,
    };
  });
  const { origin: firstItemIndex, indices } = useStreamIndex(rendered, virtualKey);
  const initialTarget = useStreamInitialTarget(placement, indices, saved, restoreOffset, seekIndex);
  const at = useCallback(
    (index: number) => rendered[index - firstItemIndex],
    [rendered, firstItemIndex],
  );
  const computeItemKey = useCallback((index: number) => at(index)?.key ?? index, [at]);

  const rangeChanged = useCallback(
    ({ endIndex }: { endIndex: number }) => {
      listChanged();
      const row = at(endIndex);
      if (row)
        setVisibleEnd?.(
          (row.kind === 'group-header' ? (row.members.at(-1) ?? row.item) : row.item).row.cursor,
        );
    },
    [at, listChanged, setVisibleEnd],
  );
  const groupHeaders = useStepGroupHeaders(rendered, toggle);
  const matchKey = match?.key;
  const findQuery = jump?.findQuery;
  const openToken = jump && (jump.expandTool || jump.findQuery) ? jump.token : undefined;
  const itemContent = useCallback(
    (index: number) => {
      const item = at(index);
      if (!item) return null;
      if (item.kind === 'group-header') {
        const header = groupHeaders.get(item.key);
        if (!header) return null;
        const stale =
          visible && !item.expanded && visibleMembers.has(item.key)
            ? item.members.findLast(({ key }) => snapshot.toolRevisions.get(key)?.stale)
            : undefined;
        return (
          <div
            className="sf-step-group-header"
            data-anchor={item.item.key}
            data-group-key={item.key}
            data-timing-target={item.key}
          >
            <StepGroupRow {...header} expanded={item.expanded} live={visible} />
            {stale && (
              <DeferredActivityBody
                taskId={id}
                row={stale.row}
                revision={snapshot.toolRevisions.get(stale.key)?.revision ?? 0}
                grantEpoch={snapshot.grantEpoch}
                onFile={openFile}
                expanded={false}
                stale
              />
            )}
          </div>
        );
      }
      const { row } = item.item;
      const landed = item.key === matchKey;
      return (
        <div
          data-find-row=""
          data-find-match={(landed && !!findQuery) || undefined}
          className={[
            item.kind === 'group-child' && 'sf-step-group-child',
            landed && 'sf-memory-landed',
          ]
            .filter(Boolean)
            .join(' ')}
        >
          <ActivityItem
            row={row}
            taskId={id}
            sessions={row.action || row.subagent?.op === 'subagent_wait' ? sessions : undefined}
            error={
              (row.chat?.attempt_id === attemptId && row.chat?.error === currentError) ||
              (row.kind === 'turn_finished' &&
                row.chat &&
                row.chat.error === deliveryErrors.get(row.chat.attempt_id)?.diagnostic)
                ? undefined
                : row.chat?.error
            }
            streaming={item.key === streamingKey}
            onSelect={selectSession}
            onFile={openFile}
            subagentRoles={subagentRoles}
            pending={isPending(row)}
            live={visible}
            openItems={openItems}
            openOnLanding={landed ? openToken : undefined}
            consumedLanding={consumedLanding}
            grantEpoch={snapshot.grantEpoch}
            revision={snapshot.toolRevisions.get(item.key)?.revision ?? 0}
            stale={snapshot.toolRevisions.get(item.key)?.stale === true}
            refreshVisible={visible && visibleMembers.has(item.key)}
          />
        </div>
      );
    },
    [
      at,
      groupHeaders,
      matchKey,
      findQuery,
      openToken,
      visible,
      id,
      sessions,
      currentError,
      deliveryErrors,
      attemptId,
      streamingKey,
      selectSession,
      openFile,
      subagentRoles,
      isPending,
      openItems,
      snapshot.grantEpoch,
      snapshot.toolRevisions,
      visibleMembers,
    ],
  );

  return (
    <FloatingScrollNav
      className="sf-history"
      nav={nav}
      busy={pagingBusy}
      error={pagingError}
      viewportId={viewportId}
      find={find}
      notice={notice}
    >
      <Virtuoso
        key={virtualKey}
        id={viewportId}
        scrollerRef={contextMenu.scrollerRef}
        tabIndex={0}
        rangeChanged={rangeChanged}
        className="sf-timeline"
        totalCount={rendered.length}
        defaultItemHeight={STREAM_DEFAULT_ITEM_HEIGHT}
        computeItemKey={computeItemKey}
        firstItemIndex={firstItemIndex}
        initialTopMostItemIndex={initialTarget}
        itemsRendered={listChanged}
        totalListHeightChanged={listChanged}
        itemContent={itemContent}
        context={virtuosoContext}
        components={historyComponents}
      />
      {contextMenu.menuPortal}
    </FloatingScrollNav>
  );
}
