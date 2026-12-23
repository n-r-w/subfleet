import { Button } from 'antd';
import {
  type RefObject,
  useCallback,
  useEffect,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
} from 'react';
import { type StateSnapshot, Virtuoso, type VirtuosoHandle } from 'react-virtuoso';
import type { Action, Activity } from '../api/types';
import { useTaskFiles } from '../state/sourceFiles';
import { type HistoryRow, itemKey, type TaskState } from '../state/taskHistory';
import { useLiveNow } from '../state/useLiveNow';
import type { Attachment } from '../state/useWorkbench';
import {
  activityLabel,
  attributed,
  hasSubagentCallBody,
  hasWorkflowCallBody,
  nativeWaitSummary,
  singleLine,
  subagentCallPreview,
  toolContext,
  toolDisplayName,
  workflowGround,
  workflowStages,
} from '../utils/format';
import { Attachments } from './Attachments';
import { CopyButton } from './CopyButton';
import { Delegation, sessionLabel } from './Delegation';
import { DisclosureSummary } from './Disclosure';
import { type CallIconState, EntityIcon } from './EntityIcon';
import { type FileRequest, renderTextWithFileLinks } from './fileviewer/linkText';
import { SubagentCallBody } from './SubagentCallBody';
import { FloatingScrollNav } from './stream/FloatingScrollNav';
import { useStreamIndex } from './stream/useStreamIndex';
import { useStreamScroll } from './stream/useStreamScroll';
import { thinking } from './Thinking';
import { OperationTiming } from './Timing';
import { ToolArgumentsList } from './ToolArgumentsList';
import { Answer } from './TranscriptEntryBody';
import { WorkflowLabel } from './WorkflowBadge';
import { WorkflowCallBody, WorkflowCallHeading } from './WorkflowCallBody';
import { WorkflowEventBody } from './WorkflowEventBody';

interface Props {
  snapshot: TaskState;
  onSelect: (id: string) => void;
  onFile: (request: FileRequest) => void;
}

function finishLabel(outcome: Activity['outcome']) {
  switch (outcome) {
    case 'completed':
      return 'Done';
    case 'failed':
      return 'Failed';
    case 'stopped':
      return 'Stopped';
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
  activeTurn,
  pending,
  now,
}: Props & {
  row: HistoryRow;
  subagentRoles: Record<string, string>;
  activeTurn: boolean;
  pending: boolean;
  now: number;
}) {
  const { chat, kind } = row;
  const [expanded, setExpanded] = useState(false);
  const available = useTaskFiles(snapshot.task.id, row);
  const links = useMemo(
    () => chat?.file_links?.filter((l) => available.has(l.token)),
    [available, chat?.file_links],
  );
  const source = { kind: 'task' as const, cursor: row.cursor, item: itemKey(row) };
  const open = onFile;
  const argLinks =
    chat?.tool_arg_links &&
    Object.fromEntries(
      Object.entries(chat.tool_arg_links).map(([key, grants]) => [
        key,
        grants.filter((link) => available.has(link.token)),
      ]),
    );
  const id = row.action?.target_id || chat?.target_id || row.session_id;
  const session = id ? snapshot.sessions.find((s) => s.id === id) : undefined;
  if (row.action)
    return (
      <article data-anchor={itemKey(row)}>
        <Delegation
          action={row.action}
          onSelect={onSelect}
          sessions={snapshot.sessions}
          result={row.subagent_result}
          activeTurn={activeTurn}
          pending={pending}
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
  const label = sessionLabel(session, 'Open subagent');
  const sessionButton = id && (
    <Button size="small" onClick={() => onSelect(id)}>
      {label}
    </Button>
  );
  if (row.workflow_call) {
    const call = row.workflow_call;
    const heading = (
      <>
        <WorkflowCallHeading call={call} />
        {callTiming}
      </>
    );
    return (
      <article data-anchor={itemKey(row)}>
        {hasWorkflowCallBody(call) ? (
          <details className="sf-step">
            <DisclosureSummary className="sf-row">{heading}</DisclosureSummary>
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
    const waitSummary = wait ? nativeWaitSummary(call) : undefined;
    const heading = (
      <>
        <EntityIcon
          kind={wait ? 'wait' : 'subagent'}
          callState={wait ? waitSummary?.callState : call.state}
          title={wait ? 'Wait' : 'Subagent'}
        />
        {waitSummary ? (
          <>
            <span className="sf-wait-heading" title={detail || 'Wait'}>
              <span>{detail || 'Wait'}</span>
            </span>
            {waitSummary.note && (
              <b data-state={waitSummary.note.state}>{waitSummary.note.label}</b>
            )}
          </>
        ) : (
          <>
            <span className="sf-priority-primary" title={title}>
              {title}
            </span>
            {detail && (
              <span className="sf-step-preview sf-priority-preview" title={detail}>
                {detail}
              </span>
            )}
          </>
        )}
        {callTiming}
      </>
    );
    return (
      <article data-anchor={itemKey(row)}>
        {hasSubagentCallBody(call) ? (
          <details className={wait ? 'sf-step sf-wait-step' : 'sf-step'}>
            <DisclosureSummary className="sf-row">{heading}</DisclosureSummary>
            <SubagentCallBody call={call} subagentRoles={subagentRoles} compactWait />
          </details>
        ) : (
          <div className="sf-step sf-row">{heading}</div>
        )}
      </article>
    );
  }
  if (row.workflow) {
    const event = row.workflow;
    const workflowDetail =
      event.successor_workflow_id ||
      (event.kind === 'exit' ? 'exited' : workflowStages(event) || event.kind);
    const workflowSeparator = event.successor_workflow_id ? ' → ' : ' · ';
    const action = `${event.workflow_id}${workflowSeparator}${workflowDetail}`;
    const roleLabel = session?.agent || 'Subagent';
    const groundLabel = event.ground ? workflowGround(event.ground) : undefined;
    const previewText = event.basis || event.reason;

    return (
      <article data-anchor={itemKey(row)} className={id ? 'sf-subagent-step' : undefined}>
        <details className="sf-step">
          <DisclosureSummary className="sf-row">
            <EntityIcon kind="workflow" title="Workflow" />
            <WorkflowLabel
              workflow={event.workflow_id}
              detail={workflowDetail}
              separator={workflowSeparator}
              title={action}
            />
            {id && (
              <span className="sf-pill" title={roleLabel}>
                {roleLabel}
              </span>
            )}
            {groundLabel && (
              <span
                className="sf-priority-context sf-priority-context-pill sf-step-preview"
                title={groundLabel}
              >
                <span className="sf-pill">{groundLabel}</span>
              </span>
            )}
            {previewText && (
              <span className="sf-step-preview sf-priority-preview" title={previewText}>
                {previewText}
              </span>
            )}
            {timestamp}
          </DisclosureSummary>
          {sessionButton}
          <WorkflowEventBody event={event} />
        </details>
      </article>
    );
  }
  if (tool || kind === 'thinking') {
    const toolName = toolDisplayName(chat?.tool, chat?.tool_server);
    // Expanded tools already display their full arguments and output in the body.
    const context =
      tool &&
      (!expanded || chat?.tool_subject?.trim()) &&
      toolContext(chat?.tool_subject, chat?.tool_args, text);
    const toolTitle = [toolName, context].filter(Boolean).join(' · ') || undefined;
    const thinkingTitle = !tool ? singleLine(text) || undefined : undefined;
    return (
      <article data-anchor={itemKey(row)}>
        <details className="sf-step" onToggle={(event) => setExpanded(event.currentTarget.open)}>
          <DisclosureSummary className="sf-row">
            <EntityIcon
              kind={tool ? 'tool' : 'thinking'}
              callState={toolState}
              title={tool ? 'Tool' : 'Thinking'}
            />
            {tool ? (
              <span className="sf-priority-primary" title={toolTitle}>
                {toolName}
                {context && (
                  <span>
                    {toolName && ' · '}
                    {context}
                  </span>
                )}
              </span>
            ) : (
              <span className="sf-step-preview sf-priority-preview" title={thinkingTitle}>
                {thinking(singleLine(text))}
              </span>
            )}
            {tool && kind !== 'thinking' ? callTiming : timestamp}
          </DisclosureSummary>
          {sessionButton}
          {chat?.tool_args && (
            <ToolArgumentsList
              args={chat.tool_args}
              source={source}
              links={argLinks}
              onOpenFile={open}
            />
          )}
          {text && (
            <pre className={chat?.tool_failed ? 'sf-code-block sf-code-error' : 'sf-plain-text'}>
              {tool
                ? renderTextWithFileLinks(text, links, source, open)
                : thinking(text, links, source, open)}
            </pre>
          )}
          {chat?.error && (
            <pre className="sf-code-block sf-code-error" role="alert">
              {chat.error}
            </pre>
          )}
        </details>
      </article>
    );
  }
  const finished = kind === 'turn_finished' && !answer;
  const speaker = prompt ? 'You' : answer ? 'Answer' : undefined;
  const promptStatus =
    prompt && (steer || chat.delivery !== 'acknowledged')
      ? steer
        ? 'Steered'
        : chat.delivery === 'canceled'
          ? 'Canceled'
          : chat.delivery === 'refused'
            ? 'Not delivered'
            : chat.delivery === 'uncertain'
              ? 'Delivery uncertain'
              : chat.delivery === 'dispatching'
                ? 'Sending'
                : 'Pending'
      : undefined;
  const showOutcome = !finished && row.outcome && !(answer && row.outcome === 'completed');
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
          {promptStatus && <span className="sf-pill">{promptStatus}</span>}
          {showOutcome && <b data-state={row.outcome}>{attributed(row.outcome, row.stopped_by)}</b>}
          <OperationTiming
            timestamp={row.created_at}
            leading={text && <CopyButton message text={text} />}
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
        <div className="sf-message-foot">
          {(row.partial ||
            (kind === 'turn_finished' &&
              !chat.interrupted_answer_id &&
              (row.outcome === 'stopped' || row.outcome === 'failed'))) && (
            <span className="sf-pill">Partial</span>
          )}
          {showOutcome && <b data-state={row.outcome}>{attributed(row.outcome, row.stopped_by)}</b>}
          <OperationTiming
            timestamp={row.created_at}
            leading={text && <CopyButton message text={text} />}
          />
        </div>
      </article>
    );
  }
  if (finished && id) {
    const standaloneError =
      chat?.error &&
      (chat.error !== snapshot.chat?.error || chat.attempt_id !== snapshot.chat?.attempt_id)
        ? chat.error
        : undefined;
    const standaloneHeader = (
      <>
        <EntityIcon
          kind="subagent"
          callState={row.outcome === 'failed' ? 'failed' : 'succeeded'}
          title="Agent"
        />
        <button type="button" className="sf-action-link" onClick={() => onSelect(id)}>
          {label}
        </button>
        {row.outcome === 'stopped' && (
          <b
            data-state="stopped"
            title={row.stopped_by ? attributed(row.outcome, row.stopped_by) : undefined}
          >
            Stopped
          </b>
        )}
        {timestamp}
      </>
    );
    return (
      <article className="sf-subagent-result" data-speaker={speaker} data-anchor={itemKey(row)}>
        {text || standaloneError ? (
          <details className="sf-step">
            <DisclosureSummary className="sf-row">{standaloneHeader}</DisclosureSummary>
            <div>
              {chat?.images && <Attachments task={snapshot.task.id} images={chat.images} />}
              {text && <pre className="sf-plain-text">{text}</pre>}
              {standaloneError && (
                <details className="sf-failure">
                  <DisclosureSummary>Technical details</DisclosureSummary>
                  <pre className="sf-plain-text">{standaloneError}</pre>
                </details>
              )}
            </div>
          </details>
        ) : (
          <div className="sf-step sf-row">{standaloneHeader}</div>
        )}
      </article>
    );
  }
  return (
    <article
      className={finished ? 'sf-subagent-result' : ''}
      data-speaker={speaker}
      data-anchor={itemKey(row)}
    >
      <div className="sf-row">
        <strong
          className="sf-pill"
          data-state={finished ? row.outcome : undefined}
          title={finished && row.stopped_by ? attributed(row.outcome, row.stopped_by) : undefined}
        >
          {finished ? finishLabel(row.outcome) : activityLabel(kind)}
        </strong>
        {id && sessionButton}
        {!finished && row.outcome && (
          <b data-state={row.outcome}>{attributed(row.outcome, row.stopped_by)}</b>
        )}
        {timestamp}
      </div>

      {chat?.images && <Attachments task={snapshot.task.id} images={chat.images} />}
      {text && (
        <details>
          <DisclosureSummary>Details</DisclosureSummary>
          <pre className="sf-plain-text">{text}</pre>
        </details>
      )}
      {chat?.error &&
        (chat.error !== snapshot.chat?.error || chat.attempt_id !== snapshot.chat?.attempt_id) && (
          <details className="sf-failure">
            <DisclosureSummary>Technical details</DisclosureSummary>
            <pre className="sf-plain-text">{chat.error}</pre>
          </details>
        )}
    </article>
  );
}

// Saves the first visible member and its intra-row reading offset for each task.
export type HistoryPositions = Map<
  string,
  { key: string; offset: number; state?: StateSnapshot; index?: number }
>;

export type PendingMessage = { text: string; images: Attachment[] };

// The footer receives only the pending message from the attached timeline.
interface TimelineContext {
  taskId: string;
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
      <div className="sf-message-meta">
        <span className="sf-pill">Sending</span>
      </div>
    </article>
  );
}

// Supplies the pending message as the virtualized timeline's footer.
function TimelineFooter({ context }: { context: TimelineContext }) {
  return <LiveActivityFooter taskId={context.taskId} pendingMessage={context.pendingMessage} />;
}

// Problematic waits surface timeout, cancellation, or call/target diagnostics in external sessions.
function isProblemWait(action: Action) {
  return Boolean(
    action.timed_out ||
      action.canceled ||
      action.diagnostic ||
      action.targets.some((t) => t.diagnostic),
  );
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
  pendingMessage,
  visible = true,
}: Props & {
  hasMore: boolean;
  loadingOlder: boolean;
  loadOlder: () => void | Promise<void>;
  loadNewer?: () => void | Promise<void>;
  jumpTop?: () => void | Promise<void>;
  jumpLatest?: () => void | Promise<void>;
  pagingBusy?: boolean;
  pagingError?: Error;
  setVisibleEnd?: (cursor: number) => void;
  startAtTop?: boolean;
  positions: HistoryPositions;
  list: RefObject<VirtuosoHandle | null>;
  // Follow intent is independent of transient list measurements.
  following: boolean;
  setFollowing: (value: boolean) => void;
  pendingMessage?: PendingMessage;
  visible?: boolean;
}) {
  const id = snapshot.task.id;
  const { rows: rawRows, indices: rawIndices } = snapshot.history;
  // External sessions omit routine wait rows because live subagent rows already show progress.
  const { rows, indices } = useMemo(() => {
    if (snapshot.task.kind !== 'external') {
      return { rows: rawRows, indices: rawIndices };
    }
    const filtered = rawRows.filter(
      (row) => row.action?.tool !== 'subagent_wait' || isProblemWait(row.action),
    );
    const map = new Map<string, number>();
    filtered.forEach((row, index) => {
      map.set(itemKey(row), index);
    });
    return { rows: filtered, indices: map };
  }, [snapshot.task.kind, rawRows, rawIndices]);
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
  // Track the latest unsettled delegation per subagent so live running status binds only to it.
  const latestUnsettled = useMemo(() => {
    const latestByTarget = new Map<string, string>();
    rows.forEach((row) => {
      const a = row.action;
      if (
        !a ||
        (a.tool !== 'subagent_start' && a.tool !== 'subagent_send') ||
        !a.target_id ||
        a.diagnostic
      )
        return;
      if (row.subagent_result) {
        latestByTarget.delete(a.target_id);
      } else {
        latestByTarget.set(a.target_id, a.id);
      }
    });
    return new Set(latestByTarget.values());
  }, [rows]);
  const [saved] = useState(() => positions.get(id));
  const keys = useMemo(() => rows.map(itemKey).toArray(), [rows]);
  const firstItemIndex = useStreamIndex(indices, keys);
  const anchor = saved ? (indices.get(saved.key) ?? -1) : -1;
  const at = (index: number) =>
    index >= firstItemIndex ? rows.get(index - firstItemIndex) : undefined;
  const viewport = useRef<HTMLElement | null>(null);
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
      latest:
        jumpLatest ??
        (() => {
          list.current?.scrollToIndex({ index: 'LAST', align: 'end' });
        }),
    },
    snapshot.timeline,
    pagingError,
  );
  const { measure } = nav;
  // Geometry can change without navigation (footer, streamed row, or composer resize).
  const frame = useRef(0);
  const scrollTrack = useRef({ top: 0, max: 0 });
  const followingRef = useRef(following);
  followingRef.current = following;
  const followTail = useCallback(() => {
    if (!followingRef.current) return;
    cancelAnimationFrame(frame.current);
    frame.current = requestAnimationFrame(() => {
      const el = viewport.current;
      if (!el) return;
      list.current?.scrollToIndex({ index: 'LAST', align: 'end' });
      const max = Math.max(0, el.scrollHeight - el.clientHeight);
      el.scrollTop = max;
      scrollTrack.current = { top: el.scrollTop, max };
      measure();
    });
  }, [list, measure]);
  const latest = useRef(indices);
  latest.current = indices;
  const lastRow = rows.last();
  const tailKey = `${lastRow ? itemKey(lastRow) : ''}:${lastRow?.chat?.text?.length ?? 0}:${pendingMessage?.text ?? ''}:${pendingMessage?.images.length ?? 0}`;
  const prevTailKey = useRef(tailKey);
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
          reading.index = latest.current.get(reading.key);
        });
    },
    [positions, id, list],
  );
  useEffect(() => {
    const el = viewport.current;
    if (!el) return;
    const items = () => Array.from(el.querySelectorAll<HTMLElement>('[data-anchor]'));
    scrollTrack.current = {
      top: el.scrollTop,
      max: Math.max(0, el.scrollHeight - el.clientHeight),
    };
    const remember = () => {
      const max = Math.max(0, el.scrollHeight - el.clientHeight);
      const atEnd = !snapshot.has_after && max - el.scrollTop <= 20;
      const prev = scrollTrack.current;
      const movedUp = el.scrollTop < prev.top - 2 || el.scrollTop === 0;
      const layoutShrank = max < prev.max - 2;
      scrollTrack.current = { top: el.scrollTop, max };
      if (atEnd) {
        positions.delete(id);
        setFollowing(true);
        return;
      }
      // Only genuine upward navigation cancels follow, not layout clamps or growing content.
      if (following && (!movedUp || layoutShrank)) return;
      cancelAnimationFrame(frame.current);
      setFollowing(false);
      const top = el.getBoundingClientRect().top;
      const first = items().find((row) => row.getBoundingClientRect().bottom > top);
      if (first?.dataset.anchor)
        positions.set(id, {
          key: first.dataset.anchor,
          offset: top - first.getBoundingClientRect().top,
        });
    };
    // A docked column changes wrapping above the reader. Keep the same
    // passage even when the previous offset no longer fits in that row.
    const resize = new ResizeObserver(() => {
      if (following) return followTail();
      const reading = positions.get(id);
      if (!reading) return;
      const row = items().find((item) => item.dataset.anchor === reading.key);
      if (row && reading.offset >= row.offsetHeight) {
        el.scrollTop -= reading.offset - Math.max(0, row.offsetHeight - 18);
      }
    });
    resize.observe(el);
    el.addEventListener('scroll', remember);
    return () => {
      cancelAnimationFrame(frame.current);
      resize.disconnect();
      el.removeEventListener('scroll', remember);
    };
  }, [positions, id, following, setFollowing, followTail, snapshot.has_after]);

  return (
    <div className="sf-history sf-stream-viewport">
      <Virtuoso
        ref={list}
        components={{ Footer: TimelineFooter }}
        context={{ taskId: id, pendingMessage: snapshot.has_after ? undefined : pendingMessage }}
        scrollerRef={(el) => {
          viewport.current = el instanceof HTMLElement ? el : null;
          nav.scrollerRef(el);
        }}
        tabIndex={0}
        rangeChanged={({ endIndex }) => {
          const row = at(endIndex);
          if (row) setVisibleEnd?.(row.cursor);
        }}
        className="sf-timeline"
        restoreStateFrom={saved?.index === anchor ? saved.state : undefined}
        totalCount={rows.size}
        computeItemKey={(index) => {
          const row = at(index);
          return row ? itemKey(row) : index;
        }}
        firstItemIndex={firstItemIndex}
        initialTopMostItemIndex={
          anchor >= 0
            ? { index: anchor, align: 'start', offset: saved?.offset }
            : startAtTop
              ? 0
              : { index: 'LAST', align: 'end' }
        }
        followOutput={() => (followingRef.current ? 'auto' : false)}
        totalListHeightChanged={() => {
          measure();
          followTail();
        }}
        itemContent={(index) => {
          const row = at(index);
          return (
            row && (
              <ActivityItem
                row={row}
                snapshot={snapshot}
                onSelect={onSelect}
                onFile={onFile}
                subagentRoles={subagentRoles}
                activeTurn={Boolean(row.action && latestUnsettled.has(row.action.id))}
                pending={isPending(row)}
                now={now}
              />
            )
          );
        }}
      />
      <FloatingScrollNav nav={nav} busy={pagingBusy} error={pagingError} />
    </div>
  );
}
