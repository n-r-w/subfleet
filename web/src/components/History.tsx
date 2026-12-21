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
import type { Activity } from '../api/types';
import { type HistoryRow, itemKey, type TaskState } from '../state/taskHistory';
import { useTaskFiles } from '../state/useTask';
import type { Attachment } from '../state/useWorkbench';
import {
  activityLabel,
  attributed,
  formatShortTime,
  formatTimestamp,
  hasSubagentCallBody,
  hasWorkflowCallBody,
  nativeWaitStatus,
  singleLine,
  subagentCallPreview,
  toolContext,
  toolDisplayName,
  waitPreviewSeparator,
  workflowGround,
  workflowStages,
} from '../utils/format';
import { Attachments } from './Attachments';
import { CopyButton } from './CopyButton';
import { Delegation, sessionLabel } from './Delegation';
import { DisclosureSummary } from './Disclosure';
import { EntityIcon } from './EntityIcon';
import { type FileRequest, renderTextWithFileLinks } from './fileviewer/linkText';
import { SubagentCallBody } from './SubagentCallBody';
import { thinking } from './Thinking';
import { ToolArgumentsList } from './ToolArgumentsList';
import { Answer } from './TranscriptEntryBody';
import { WorkflowCallBody, WorkflowCallHeading } from './WorkflowCallBody';
import { WorkflowEventBody } from './WorkflowEventBody';

interface Props {
  snapshot: TaskState;
  onSelect: (id: string) => void;
  onFile: (request: FileRequest, item: string) => void;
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

// ActivityItem renders one projected fact without interpreting native tool output.
function ActivityItem({
  row,
  snapshot,
  onSelect,
  onFile,
  subagentRoles,
}: Props & { row: HistoryRow; subagentRoles: Record<string, string> }) {
  const { chat, kind } = row;
  const [expanded, setExpanded] = useState(false);
  const available = useTaskFiles(snapshot.task.id, row);
  const links = useMemo(
    () => chat?.file_links?.filter((l) => available.has(l.token)),
    [available, chat?.file_links],
  );
  const open = (request: FileRequest) => onFile(request, itemKey(row));
  const id = row.action?.target_id || chat?.target_id || row.session_id;
  const session = id ? snapshot.sessions.find((s) => s.id === id) : undefined;
  if (row.action)
    return (
      <article data-anchor={itemKey(row)}>
        <Delegation action={row.action} onSelect={onSelect} sessions={snapshot.sessions} />
      </article>
    );
  const steer = kind === 'turn_steered';
  const prompt = chat && (kind === 'input_sent' || kind === 'turn_accepted' || steer);
  const answer = chat && (kind === 'text' || (kind === 'turn_finished' && chat.text));
  const text = chat?.text;
  const tool = kind === 'tool_call' || kind === 'tool_result' || !!chat?.tool;
  const timestamp = (
    <time title={formatTimestamp(row.created_at)}>{formatShortTime(row.created_at)}</time>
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
        {timestamp}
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
    const waitBadge = wait ? nativeWaitStatus(call) : undefined;
    const heading = (
      <>
        <EntityIcon kind={wait ? 'wait' : 'subagent'} title={wait ? title : 'Subagent'} />
        {waitBadge ? (
          <>
            <span className="sf-wait-heading">
              <span>{title}</span>
              {detail && (
                <span className="sf-step-preview" title={detail}>
                  {waitPreviewSeparator}
                  {detail}
                </span>
              )}
            </span>
            <b data-state={waitBadge.state}>{waitBadge.label}</b>
          </>
        ) : (
          <>
            <span title={title}>{title}</span>
            {detail && (
              <span className="sf-step-preview" title={detail}>
                {detail}
              </span>
            )}
            {call.state === 'failed' && <b data-state="failed">Failed</b>}
          </>
        )}
        {timestamp}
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
    const action = event.successor_workflow_id
      ? `${event.workflow_id} → ${event.successor_workflow_id}`
      : `${event.workflow_id} · ${event.kind === 'exit' ? 'exited' : workflowStages(event) || event.kind}`;

    return (
      <article data-anchor={itemKey(row)} className={id ? 'sf-subagent-step' : undefined}>
        <details className="sf-step">
          <DisclosureSummary className="sf-row">
            <EntityIcon kind="workflow" title="Workflow" />
            <span title={action}>{action}</span>
            {id && <span className="sf-pill">{session?.agent || 'Subagent'}</span>}
            {event.ground && (
              <span className="sf-pill sf-step-preview">{workflowGround(event.ground)}</span>
            )}
            {(event.basis || event.reason) && (
              <span className="sf-step-preview">{event.basis || event.reason}</span>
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
    return (
      <article data-anchor={itemKey(row)}>
        <details className="sf-step" onToggle={(event) => setExpanded(event.currentTarget.open)}>
          <DisclosureSummary className="sf-row">
            <EntityIcon kind={tool ? 'tool' : 'thinking'} title={tool ? 'Tool' : 'Thinking'} />
            {tool ? (
              <span>
                {toolName}
                {context && (
                  <span>
                    {toolName && ' · '}
                    {context}
                  </span>
                )}
              </span>
            ) : (
              <span className="sf-step-preview">{thinking(singleLine(text))}</span>
            )}
            {chat?.tool_failed && <b data-state="failed">Failed</b>}
            {timestamp}
          </DisclosureSummary>
          {sessionButton}
          {chat?.tool_args && <ToolArgumentsList args={chat.tool_args} />}
          {text && (
            <pre className={chat?.tool_failed ? 'sf-code-block sf-code-error' : 'sf-plain-text'}>
              {tool
                ? renderTextWithFileLinks(text, links, row.cursor, open)
                : thinking(text, links, row.cursor, open)}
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
              {renderTextWithFileLinks(text, links, row.cursor, open)}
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
          {text && <CopyButton message text={text} />}
          {timestamp}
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
        {text && <Answer text={text} links={links} index={row.cursor} onOpenFile={open} />}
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
          {text && <CopyButton message text={text} />}
          {timestamp}
        </div>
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
        {id &&
          (finished ? (
            <>
              <EntityIcon kind="subagent" title="Agent" />
              <button type="button" className="sf-action-link" onClick={() => onSelect(id)}>
                {label}
              </button>
            </>
          ) : (
            sessionButton
          ))}
        {!finished && row.outcome && (
          <b data-state={row.outcome}>{attributed(row.outcome, row.stopped_by)}</b>
        )}
        <span className="sf-message-time">{timestamp}</span>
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

export type HistoryPositions = Map<
  string,
  { key: string; offset: number; state?: StateSnapshot; index?: number }
>;

export type PendingMessage = { text: string; images: Attachment[] };

interface Paging {
  hasMore: boolean;
  loadingOlder: boolean;
  loadOlder: () => void;
}

interface TimelineContext extends Paging {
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

function EarlierActivity({ context }: { context: TimelineContext }) {
  return context.hasMore ? (
    <div className="sf-earlier">
      <Button
        size="small"
        shape="round"
        disabled={context.loadingOlder}
        onClick={context.loadOlder}
      >
        Earlier activity
      </Button>
    </div>
  ) : null;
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
  pendingMessage,
}: Props &
  Paging & {
    positions: HistoryPositions;
    list: RefObject<VirtuosoHandle | null>;
    // Follow intent is independent of transient list measurements.
    following: boolean;
    setFollowing: (value: boolean) => void;
    pendingMessage?: PendingMessage;
  }) {
  const id = snapshot.task.id;
  const { rows, indices } = snapshot.history;
  const subagentRoles = useMemo(() => {
    const roles: Record<string, string> = {};
    for (const session of snapshot.sessions) {
      // Only direct children use local IDs in the managed caller's namespace.
      if (session.orchestrator_id === id) roles[session.local_id] = session.agent;
    }
    return roles;
  }, [id, snapshot.sessions]);
  const [saved] = useState(() => positions.get(id));
  const [origin] = useState(() => {
    const first = rows.first();
    return first && itemKey(first);
  });
  const firstItemIndex = 1000000 - (origin ? indices.get(origin, 0) : 0);
  const anchor = saved ? indices.get(saved.key, -1) : -1;
  const at = (index: number) =>
    index >= firstItemIndex ? rows.get(index - firstItemIndex) : undefined;
  const viewport = useRef<HTMLElement | null>(null);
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
    });
  }, [list]);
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
      const atEnd = max - el.scrollTop < 8;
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
  }, [positions, id, following, setFollowing, followTail]);

  return (
    <div className="sf-history">
      <Virtuoso
        ref={list}
        components={{ Header: EarlierActivity, Footer: TimelineFooter }}
        context={{ hasMore, loadingOlder, loadOlder, taskId: id, pendingMessage }}
        startReached={() => {
          if (hasMore && !loadingOlder) loadOlder();
        }}
        scrollerRef={(el) => {
          viewport.current = el instanceof HTMLElement ? el : null;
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
            : { index: 'LAST', align: 'end' }
        }
        followOutput={() => (followingRef.current ? 'auto' : false)}
        totalListHeightChanged={followTail}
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
              />
            )
          );
        }}
      />
    </div>
  );
}
