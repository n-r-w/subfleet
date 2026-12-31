import { Empty, Tag } from 'antd';
import type { ReactNode } from 'react';
import { useCallback, useId, useLayoutEffect, useMemo, useRef, useState } from 'react';
import { Virtuoso } from 'react-virtuoso';
import type { SessionDetailCache, TranscriptEntry, WebSessionSummary } from '../../api/types';
import { hasPendingEntryWork } from '../../state/nestedTools';
import { sessionEntryKey } from '../../state/sessionCache';
import { type OpenFile, useRetainedSessionTool, useSessionFiles } from '../../state/sourceFiles';
import {
  isFoldableCall,
  isIntermediateSubagent,
  isSubagentQuery,
  type Step,
  useStepGroupHeaders,
} from '../../state/stepGroups';
import {
  buildEntryPreview,
  entryContent,
  entryKindLabel,
  entryStatusColor,
  hasExpandableTranscriptBody,
  outcomeLabel,
  subagentCallPreview,
  toolDisplayName,
} from '../../utils/format';
import { DiagnosticRow } from '../stream/DiagnosticRow';
import { FloatingScrollNav } from '../stream/FloatingScrollNav';
import { displayCursors, type HistoryNavigation, historySpans } from '../stream/historyCoordinates';
import { StepGroupRow } from '../stream/StepGroupRow';
import { type MemoryLanding, useMemoryLanding } from '../stream/useMemoryLanding';
import { useStepGroups } from '../stream/useStepGroups';
import { type StreamRowCopy, useStreamContextMenu } from '../stream/useStreamContextMenu';
import {
  type SavedReadingPosition,
  sameStreamMembers,
  useStreamIndex,
  useStreamInitialTarget,
} from '../stream/useStreamIndex';
import {
  STREAM_DEFAULT_ITEM_HEIGHT,
  type StreamPages,
  useStreamScroll,
} from '../stream/useStreamScroll';
import { Chevron } from '../ui/Disclosure';
import { EntityIcon } from '../ui/EntityIcon';
import { OperationTiming } from '../ui/Timing';
import { backgroundToolQualifier, isSuccessfulBackgroundTool } from './backgroundTool';
import { ChildSettlement, Delegation, verifiedWait } from './Delegation';
import { nativeWait } from './SubagentCallBody';
import { ToolDetailBody } from './ToolPayload';
import { TranscriptEntryBody } from './TranscriptEntryBody';
import { useSessionToolDetail } from './useToolDetail';
import { WaitHeading } from './WaitDetails';
import { WorkflowCallHeading } from './WorkflowCallBody';
import { WorkflowEventHeading } from './WorkflowEventBody';

// Native diagnostics, faults, and lifecycle notices share the system event presentation.
const systemEntries = new Set([
  'diagnostic',
  'interrupt_diagnostic',
  'lifecycle_failure',
  'unknown_event',
  'session_started',
  'session_suspended',
  'turn_failed',
  'turn_finished_other',
]);

// Turn- and session-level failures render inside bordered failure cards rather than flat diagnostics.
const failureCardEntries = new Set(['turn_failed', 'lifecycle_failure']);

// A rendered row can wrap a native entry or represent a standalone history record.
type TranscriptPanel = {
  /** Stable disclosure and scroll-anchor identity. */
  key: string;
  /** Native transcript entry, when present. */
  entry?: TranscriptEntry;
  /** Journal history with an action or turn outcome. */
  row?: SessionDetailCache['history'][number];
  /** Whether the row participates in the transcript's disclosure controls. */
  expandable: boolean;
};

// Native transcript calls can carry execution timing independently of any folded journal row.
function isTimedEntry(entry: TranscriptEntry) {
  return entry.kind === 'tool' || entry.kind === 'subagent' || !!entry.workflow_call;
}

// Reader state retained when the transcript is unmounted.
export interface TranscriptPosition extends SavedReadingPosition {
  /** Explicit row disclosure choices keyed by source member. */
  overrides: Record<string, boolean>;
  /** Whether to follow new output on return. */
  autoFollow: boolean;
}

// The entry owns its grant probes only while Virtuoso mounts its body.
function LinkedEntryBody({
  sessionId,
  entry,
  ...props
}: React.ComponentProps<typeof TranscriptEntryBody> & { sessionId: string }) {
  const linked = useSessionFiles(sessionId, entry);
  return <TranscriptEntryBody entry={linked} {...props} />;
}

// Expanded deferred entries read the complete payload of their exact slot.
function DeferredEntryBody({
  taskId,
  sessionId,
  entry,
  revision,
  grantEpoch,
  onOpenFile,
  stale,
  expanded,
  pending,
}: {
  /** Whether nested work can still run. */
  pending?: boolean;
  /** Task that owns the cache entry. */
  taskId: string;
  /** Transcript containing the exact entry slot. */
  sessionId: string;
  /** Entry associated with the detail. */
  entry: TranscriptEntry;
  /** Logical projection version. */
  revision: number;
  /** File grant continuity epoch. */
  grantEpoch: number;
  /** Opens a grant from the complete payload. */
  onOpenFile?: OpenFile;
  /** Whether to repair the retained projection. */
  stale: boolean;
  /** Whether to render the resolved payload. */
  expanded: boolean;
}) {
  const version = { revision, grantEpoch };
  const detail = useSessionToolDetail(taskId, sessionId, entry, version);
  useRetainedSessionTool(taskId, sessionId, entry, version, stale && !!detail.payload);
  return expanded ? (
    <ToolDetailBody pending={pending} detail={detail} onOpenFile={onOpenFile} />
  ) : null;
}

// Keeps the final transcript card's bottom border clear of the viewport edge.
function TranscriptFooter() {
  return <div className="sf-transcript-foot" aria-hidden="true" />;
}

// Keep the virtualizer's footer type fixed across transcript updates.
const TRANSCRIPT_COMPONENTS = { Footer: TranscriptFooter };

// TranscriptView accepts both a bounded history and its current paging controls.
export interface TranscriptViewProps extends HistoryNavigation {
  /** Per-session reader state retained by the shell. */
  positions?: Map<string, TranscriptPosition>;
  /** Session that owns the transcript and its file grants. */
  sessionId: string;
  /** Root task owning logical detail cache entries. */
  taskId?: string;
  /** Grant epoch of the selected transcript. */
  grantEpoch?: number;
  /** Accepted disjoint follower tail generation. */
  placementResetGen?: number;
  /** Current logical detail versions by exact slot. */
  toolRevisions?: SessionDetailCache['toolRevisions'];
  /** Conversation token when memory is available for this session. */
  memoryRef?: string;
  /** Whether native calls can still be running in this session. */
  sessionActive?: boolean;
  /** Known sessions used to label delegation targets. */
  sessions?: WebSessionSummary[];
  /** Opens a file with its source identity. */
  onOpenFile?: OpenFile;
  /** Native entries available in the current window. */
  entries: TranscriptEntry[];
  /** Ordered session facts including delegation actions and settlements. */
  history?: SessionDetailCache['history'];
  /** Opens a subagent from a delegation row. */
  onSelect?: (id: string) => void;
  /** Display roles keyed by local subagent ID. */
  subagentRoles: Record<string, string>;
  /** Adjacent and direct-start/end navigation for the loaded window. */
  pages?: StreamPages;
  /** Whether another pane covers this transcript. */
  covered?: boolean;
  /** Latest navigation failure. */
  pagingError?: Error;
  /** Turn that can still contain native pending work. */
  activeTurn?: number;
  /** Full membership of the stream's expanded groups. */
  expandedMembers?: Set<string>;
  /** Accepted search or find jump. */
  memoryLanding?: MemoryLanding;
  /** Floating conversation find controls. */
  find?: ReactNode;
  /** Feedback from a stale or failed search jump. */
  notice?: string;
  /** Reports the visible cursor span and current follow intent. */
  setViewport?: (first: number, last: number, following: boolean) => void;
  /** Registers the active viewport's intent, including before measuring rows. */
  registerFollowing?: (sessionId: string, sample: () => boolean) => () => void;
}

// Virtualizes transcript rows while preserving disclosure and reading position across windows.
export function TranscriptView({
  positions,
  sessions,
  sessionId,
  taskId = sessionId,
  grantEpoch = 0,
  placementResetGen = 0,
  toolRevisions,
  memoryRef,
  sessionActive = false,
  onOpenFile,
  entries,
  history,
  onSelect,
  subagentRoles,
  pages,
  covered,
  pagingError,
  setViewport,
  registerFollowing,
  activeTurn,
  expandedMembers,
  historyPosition,
  seekHistory,
  historyTarget,
  memoryLanding,
  find,
  notice,
}: TranscriptViewProps) {
  const viewportId = useId();
  const [saved] = useState(() => positions?.get(sessionId));
  const [overrides, setOverrides] = useState<Record<string, boolean>>(saved?.overrides ?? {});
  const [visibleMembers, setVisibleMembers] = useState<ReadonlySet<string>>(() => new Set());
  const hasStale = useMemo(
    () => Object.values(toolRevisions ?? {}).some(({ stale }) => stale),
    [toolRevisions],
  );
  // Persist explicit folds, not a snapshot of the keys that existed before a live patch.
  const visible = useMemo(
    () =>
      entries.filter(
        (entry) =>
          !entry.hidden &&
          (entry.kind === 'thinking'
            ? Boolean(entryContent(entry))
            : entry.kind !== 'session_suspended' ||
              [entry.text, entry.detail, entry.result].some(
                (value) => value && value !== 'Session suspended',
              )),
      ),
    [entries],
  );
  const panels = useMemo(() => {
    const entryKey = (entry: TranscriptEntry) =>
      entry.slot === undefined
        ? String(entry.index)
        : sessionEntryKey({ cursor: entry.index, slot: entry.slot });
    const remaining = new Map(visible.map((entry) => [entryKey(entry), entry]));
    const ordered: TranscriptPanel[] = [];
    function addEntry(entry: TranscriptEntry, row?: TranscriptPanel['row']) {
      ordered.push({
        key: entryKey(entry),
        entry,
        row,
        expandable:
          toolRevisions?.[sessionEntryKey({ cursor: entry.index, slot: entry.slot ?? 0 })]
            ?.stale === true ||
          hasExpandableTranscriptBody(entry) ||
          isSuccessfulBackgroundTool(entry.tool_background, entry.tool_state),
      });
    }
    for (const row of history ?? []) {
      const key = sessionEntryKey(row);
      if (row.child_settlement) {
        ordered.push({ key: `child:${key}`, row, expandable: false });
        continue;
      }
      const entry = remaining.get(key);
      if (entry) {
        addEntry(entry, row);
        remaining.delete(key);
        continue;
      }
      if (!row.action && (!row.outcome || row.outcome === 'completed')) continue;
      ordered.push({
        key: row.action ? `action:${row.action.id}` : `result:${row.cursor}`,
        row,
        expandable: row.action?.tool === 'subagent_wait',
      });
    }
    // Include visible entries not referenced by the history snapshot.
    for (const entry of remaining.values()) addEntry(entry);
    return ordered;
  }, [visible, history, toolRevisions]);
  const isPendingPanel = useCallback(
    ({ entry, row }: TranscriptPanel) => {
      if (!entry) return !!row?.action && row.action.returned === undefined;
      if (!sessionActive || activeTurn === undefined || entry.turn_number < activeTurn)
        return false;
      return hasPendingEntryWork(entry);
    },
    [sessionActive, activeTurn],
  );
  const expandable = useMemo(() => panels.filter((panel) => panel.expandable), [panels]);
  const active = useMemo(
    () =>
      new Set(
        expandable
          .filter(
            ({ key, entry }) =>
              overrides[key] ?? (entry?.kind === 'answer' || entry?.kind === 'prompt'),
          )
          .map(({ key }) => key),
      ),
    [expandable, overrides],
  );
  const classify = useCallback(
    (item: TranscriptPanel): Step | undefined => {
      const { entry } = item;
      if (!entry) return undefined;
      const pending = isPendingPanel(item);
      const timing = { startedAt: entry.created_at, endedAt: entry.completed_at };
      const thought = entry.kind === 'thinking' ? entryContent(entry) : undefined;
      if (thought) return { ...timing, thought };

      const { workflow_call: workflow, subagent } = entry;
      if (workflow) {
        if (!isFoldableCall(workflow.state, pending)) return undefined;
        const { op, workflow_id } = workflow;
        const activePreview = pending ? [op, workflow_id].filter(Boolean).join(' · ') : undefined;
        return { ...timing, name: op, pending: pending || undefined, activePreview };
      }
      if (subagent) {
        if (!isIntermediateSubagent(subagent.op) || !isFoldableCall(subagent.state, pending))
          return undefined;
        const preview = pending ? subagentCallPreview(subagent, subagentRoles) : undefined;
        const activePreview = preview
          ? [preview.title, preview.detail].filter(Boolean).join(' · ')
          : undefined;
        return { ...timing, name: subagent.op, pending: pending || undefined, activePreview };
      }
      if (
        entry.kind !== 'tool' ||
        !isFoldableCall(entry.tool_state, pending) ||
        backgroundToolQualifier(entry.tool_background, entry.tool_state, pending)
      )
        return undefined;
      return {
        ...timing,
        name: toolDisplayName(entry.tool_name, entry.tool_server) ?? 'Tool',
        pending: pending || undefined,
        activePreview: pending ? buildEntryPreview(entry, subagentRoles) : undefined,
      };
    },
    [isPendingPanel, subagentRoles],
  );
  const { rows: rendered, toggle: toggleGroup } = useStepGroups(panels, classify, expandedMembers);
  const jump = memoryLanding?.jump;
  const match =
    jump &&
    panels.find(
      ({ row, entry }) =>
        (row?.cursor ?? entry?.index) === jump.aroundCursor &&
        (row?.slot ?? entry?.slot ?? 0) === jump.anchorSlot,
    );
  const target = useMemoryLanding(rendered, memoryLanding, match?.key, toggleGroup);
  const matchKey = match?.key;
  const openToken = jump && (jump.expandTool || jump.findQuery) ? jump.token : undefined;
  useLayoutEffect(() => {
    if (openToken !== undefined && matchKey) setOverrides((old) => ({ ...old, [matchKey]: true }));
  }, [openToken, matchKey]);
  const spans = useMemo(
    () =>
      historyPosition
        ? historySpans(
            historyPosition,
            displayCursors(rendered, (item) => item.row?.cursor ?? item.entry?.index ?? -1),
          )
        : [],
    [historyPosition, rendered],
  );
  const reading = useRef<SavedReadingPosition>({
    top: saved?.top ?? 0,
    anchor: saved?.anchor,
    groupKey: saved?.groupKey,
    offset: saved?.offset ?? 0,
  });
  const nav = useStreamScroll(
    {
      ...pages,
      before: pages?.before ?? false,
      after: pages?.after ?? false,
      busy: pages?.busy ?? false,
      covered,
      initialFollowing: saved?.autoFollow,
      onViewportChange: (el, following) => {
        const rect = el.getBoundingClientRect();
        const nodes = [...el.querySelectorAll<HTMLElement>('[data-member]')].filter((node) => {
          const bounds = node.getBoundingClientRect();
          return bounds.bottom > rect.top && bounds.top < rect.bottom;
        });
        if (hasStale) {
          const members = new Set(
            nodes.flatMap(({ dataset }) => {
              const key = dataset.groupKey ?? dataset.member;
              return key ? [key] : [];
            }),
          );
          setVisibleMembers((old) => (sameStreamMembers(old, members) ? old : members));
        }
        const first = nodes[0];
        const last = nodes.at(-1);
        if (!following)
          reading.current = {
            top: el.scrollTop,
            anchor: first?.dataset.member,
            groupKey: first?.dataset.groupKey,
            offset: first ? rect.top - first.getBoundingClientRect().top : 0,
          };
        if (first && last)
          setViewport?.(
            Number(first.dataset.cursor),
            Number(last.dataset.cursorEnd ?? last.dataset.cursor),
            following,
          );
      },
    },
    rendered,
    pagingError,
    {
      position: historyPosition,
      spans,
      seek: seekHistory,
      target: target ?? historyTarget,
    },
    placementResetGen,
  );
  const {
    flushReading,
    listChanged,
    viewportChanged,
    placement,
    virtualKey,
    seekIndex,
    isFollowing,
    restoreOffset,
    scrollerRef,
  } = nav;
  useLayoutEffect(() => {
    if (!covered && hasStale) viewportChanged();
  }, [covered, hasStale, viewportChanged]);
  useLayoutEffect(
    () => registerFollowing?.(sessionId, isFollowing),
    [sessionId, isFollowing, registerFollowing],
  );
  const copyByTarget = useMemo(() => {
    const map = new Map<string, StreamRowCopy>();
    for (const item of panels) {
      const entry = item.entry;
      if (!entry) continue;
      if (entry.kind !== 'prompt' && entry.kind !== 'answer' && entry.kind !== 'thinking') continue;
      const text = entryContent(entry);
      if (!text?.trim()) continue;
      map.set(item.key, {
        text,
        label: entry.kind === 'thinking' ? 'Copy' : 'Copy message',
      });
    }
    return map;
  }, [panels]);
  const resolveCopy = useCallback((target: string) => copyByTarget.get(target), [copyByTarget]);
  const contextMenu = useStreamContextMenu(sessionId, scrollerRef, resolveCopy, (key) => {
    const panel = panels.find((item) => item.key === key);
    const entry = panel?.entry;
    const row = panel?.row;
    const cursor = row?.cursor ?? entry?.index;
    if (!memoryRef || !cursor) return;
    return {
      reference: memoryRef,
      cursor,
      slot: row?.slot ?? entry?.slot ?? 0,
      tool: !!row?.action || entry?.kind === 'workflow' || (!!entry && isTimedEntry(entry)),
      revision: `${sessionActive}:${activeTurn}`,
    };
  });
  const { origin, indices } = useStreamIndex(rendered, virtualKey);
  const initialTarget = useStreamInitialTarget(placement, indices, saved, restoreOffset, seekIndex);
  const latestOverrides = useRef(overrides);
  latestOverrides.current = overrides;
  useLayoutEffect(
    () => () => {
      flushReading();
      const autoFollow = isFollowing();
      positions?.set(sessionId, {
        ...(autoFollow ? { top: 0, offset: 0 } : reading.current),
        overrides: latestOverrides.current,
        autoFollow,
      });
    },
    [flushReading, isFollowing, positions, sessionId],
  );

  const linked = Boolean(pages);
  // Render the visible row and keep its disclosure separate from copy and timing controls.
  const panel = useCallback(
    (item: TranscriptPanel, expanded: boolean, toggle: () => void) => {
      const { key, entry, row, expandable } = item;
      const action = row?.action;
      if (row?.child_settlement)
        return {
          key,
          className: 'sf-entry-panel sf-entry-static',
          label: (
            <ChildSettlement
              settlement={row.child_settlement}
              timestamp={row.created_at}
              onSelect={onSelect}
              openOnLanding={key === matchKey ? openToken : undefined}
            />
          ),
          children: null,
        };
      if (entry && systemEntries.has(entry.kind)) {
        const failureCard = failureCardEntries.has(entry.kind) && entry.status === 'failure';
        return {
          key,
          className: `sf-entry-panel sf-entry-static${failureCard ? ' sf-entry-failure-card' : ''}`,
          label: (
            <DiagnosticRow
              text={entryContent(entry)}
              fallback={
                entry.kind === 'session_started' ? 'Session started' : entryKindLabel(entry.kind)
              }
              error={
                entry.result && entry.result !== entryContent(entry) ? entry.result : undefined
              }
              timestamp={entry.created_at}
              failed={entry.status === 'failure'}
            />
          ),
          children: null,
        };
      }
      const verified =
        !entry && action?.tool === 'subagent_wait'
          ? verifiedWait(action, sessions, onSelect)
          : undefined;
      if (!entry && !verified) {
        const failureCard = !action && row?.outcome === 'failed';
        return {
          key,
          className: `sf-entry-panel sf-entry-static${failureCard ? ' sf-entry-failure-card' : ''}`,
          label: (
            <div data-entry={key}>
              {action ? (
                <Delegation
                  sessions={sessions}
                  action={action}
                  onSelect={onSelect}
                  live={!covered}
                />
              ) : (
                <DiagnosticRow
                  fallback={row?.outcome && outcomeLabel(row.outcome)}
                  timestamp={row?.created_at}
                  failed={row?.outcome === 'failed'}
                />
              )}
            </div>
          ),
        };
      }
      const workflowCall = entry?.workflow_call;
      const version =
        entry && toolRevisions?.[sessionEntryKey({ cursor: entry.index, slot: entry.slot ?? 0 })];
      const stale = version?.stale === true;
      const deferred =
        entry?.kind === 'tool' &&
        !entry.subagent &&
        !workflowCall &&
        (stale || entry.tool_payload_deferred === true);
      const wait =
        verified ??
        (entry?.subagent?.op === 'subagent_wait'
          ? nativeWait(entry.subagent, subagentRoles, sessions, sessionId, onSelect)
          : undefined);
      const message = entry?.kind === 'prompt' || entry?.kind === 'answer';
      const subagentPreview =
        entry?.subagent && !wait ? subagentCallPreview(entry.subagent, subagentRoles) : undefined;
      const toolName =
        entry?.kind === 'tool'
          ? (toolDisplayName(entry.tool_name, entry.tool_server) ?? 'tool')
          : undefined;
      const preview =
        !entry ||
        workflowCall ||
        entry.workflow ||
        wait ||
        (message && expanded) ||
        (toolName && expanded)
          ? undefined
          : (subagentPreview?.detail ??
            (toolName
              ? buildEntryPreview(entry, subagentRoles).slice(toolName.length).trim()
              : buildEntryPreview(entry, subagentRoles)));
      const entryClass = entry ? ` sf-entry-${entry.kind} sf-status-${entry.status}` : '';
      const waitClass = wait ? ' sf-entry-wait' : '';
      const timestamp = entry?.created_at ?? action?.invoked_at;
      const pending = isPendingPanel(item);
      const qualifier = backgroundToolQualifier(entry?.tool_background, entry?.tool_state, pending);
      const completedAt = entry
        ? isTimedEntry(entry) && !qualifier
          ? entry.completed_at
          : undefined
        : action?.returned_at;
      const heading = (
        <span className="sf-entry-header-left">
          {workflowCall ? (
            <WorkflowCallHeading call={workflowCall} pending={pending} />
          ) : entry?.workflow ? (
            <WorkflowEventHeading event={entry.workflow} />
          ) : wait ? (
            <WaitHeading
              {...wait}
              callState={wait.callState === 'pending' && !pending ? 'succeeded' : wait.callState}
            />
          ) : (
            entry &&
            (entry.kind === 'tool' || entry.kind === 'thinking' || entry.kind === 'subagent' ? (
              <>
                <EntityIcon
                  kind={entry.subagent?.op === 'init' ? 'setup' : entry.kind}
                  subtle={entry.subagent ? isSubagentQuery(entry.subagent.op) : undefined}
                  callState={
                    entry.tool_state === 'failed' || entry.subagent?.state === 'failed'
                      ? 'failed'
                      : pending
                        ? 'pending'
                        : entry.kind !== 'thinking' && !qualifier
                          ? 'succeeded'
                          : undefined
                  }
                  title={entry.subagent?.op === 'init' ? 'Setup' : entryKindLabel(entry.kind)}
                />
                {(toolName || subagentPreview?.title) && (
                  <span className="sf-priority-primary" title={toolName || subagentPreview?.title}>
                    {toolName || subagentPreview?.title}
                  </span>
                )}
              </>
            ) : message ? (
              <span className="sf-entry-tag sf-entry-kind">{entryKindLabel(entry.kind)}</span>
            ) : (
              <Tag color={entryStatusColor(entry.status, entry.kind)} className="sf-entry-tag">
                {entryKindLabel(entry.kind)}
              </Tag>
            ))
          )}
          {entry?.settlement ? (
            <Tag color="warning" className="sf-entry-tag">
              {entry.settlement}
            </Tag>
          ) : null}
          {preview ? (
            <span
              className={`sf-entry-preview sf-priority-preview${toolName ? ' sf-tool-preview' : ''}`}
              title={preview}
            >
              {subagentPreview ? ` · ${preview}` : preview}
            </span>
          ) : null}
          {expandable && <Chevron />}
          {entry && row?.outcome && <b data-state={row.outcome}>{outcomeLabel(row.outcome)}</b>}
        </span>
      );
      return {
        key,
        className: `sf-entry-panel${entryClass}${waitClass}${expandable ? '' : ' sf-entry-static'}`,
        label: (
          <div className="sf-entry-header" data-entry={key}>
            {deferred && stale && !expanded && !covered && visibleMembers.has(key) && entry && (
              <DeferredEntryBody
                taskId={taskId}
                sessionId={sessionId}
                entry={entry}
                revision={version?.revision ?? 0}
                grantEpoch={grantEpoch}
                stale
                expanded={false}
              />
            )}
            {expandable ? (
              <button
                type="button"
                className="sf-entry-toggle"
                aria-expanded={expanded}
                onClick={toggle}
              >
                {heading}
              </button>
            ) : (
              heading
            )}
            {qualifier && <span className="sf-tool-qualifier">{qualifier}</span>}
            <OperationTiming
              className="sf-entry-time"
              timestamp={timestamp}
              completedAt={completedAt}
              pending={pending}
              live={!covered}
            />
          </div>
        ),
        children: wait ? (
          wait.body
        ) : expandable && entry ? (
          deferred ? (
            <DeferredEntryBody
              pending={pending}
              taskId={taskId}
              sessionId={sessionId}
              entry={entry}
              revision={version?.revision ?? 0}
              grantEpoch={grantEpoch}
              onOpenFile={onOpenFile}
              stale={stale}
              expanded
            />
          ) : linked ? (
            <LinkedEntryBody
              sessionId={sessionId}
              onOpenFile={onOpenFile}
              entry={entry}
              subagentRoles={subagentRoles}
            />
          ) : (
            <TranscriptEntryBody
              onOpenFile={onOpenFile}
              entry={entry}
              subagentRoles={subagentRoles}
            />
          )
        ) : null,
      };
    },
    [
      covered,
      isPendingPanel,
      linked,
      matchKey,
      onOpenFile,
      onSelect,
      openToken,
      sessionId,
      sessions,
      subagentRoles,
      taskId,
      grantEpoch,
      toolRevisions,
      visibleMembers,
    ],
  );
  const computeItemKey = useCallback(
    (index: number) => rendered[index - origin]?.key ?? index,
    [rendered, origin],
  );
  const groupHeaders = useStepGroupHeaders(rendered, toggleGroup);
  const findQuery = jump?.findQuery;
  const itemContent = useCallback(
    (index: number) => {
      const virtual = rendered[index - origin];
      if (!virtual) return null;
      const cursor = (item: TranscriptPanel) => item.row?.cursor ?? item.entry?.index;
      if (virtual.kind === 'group-header') {
        const header = groupHeaders.get(virtual.key);
        if (!header) return null;
        const member =
          !covered && !virtual.expanded && visibleMembers.has(virtual.key)
            ? virtual.members.findLast(
                ({ entry }) =>
                  entry &&
                  toolRevisions?.[sessionEntryKey({ cursor: entry.index, slot: entry.slot ?? 0 })]
                    ?.stale,
              )
            : undefined;
        const stale = member?.entry;
        return (
          <div
            className="sf-step-group-header"
            data-member={virtual.item.key}
            data-group-key={virtual.key}
            data-timing-target={virtual.key}
            data-cursor={cursor(virtual.item)}
            data-cursor-end={cursor(virtual.members.at(-1) ?? virtual.item)}
          >
            <StepGroupRow {...header} expanded={virtual.expanded} live={!covered} />
            {stale && (
              <DeferredEntryBody
                taskId={taskId}
                sessionId={sessionId}
                entry={stale}
                revision={
                  toolRevisions?.[sessionEntryKey({ cursor: stale.index, slot: stale.slot ?? 0 })]
                    ?.revision ?? 0
                }
                grantEpoch={grantEpoch}
                expanded={false}
                stale
              />
            )}
          </div>
        );
      }
      const item = virtual.item;
      const expanded = active.has(item.key);
      const landed = item.key === matchKey;
      const toggle = () => setOverrides((old) => ({ ...old, [item.key]: !expanded }));
      const { className, label, children } = panel(item, expanded, toggle);
      return (
        <article
          data-find-row=""
          data-find-match={(landed && !!findQuery) || undefined}
          className={`${className}${virtual.kind === 'group-child' ? ' sf-step-group-child' : ''}${landed ? ' sf-memory-landed' : ''}`}
          data-member={item.key}
          data-cursor={item.row?.cursor ?? item.entry?.index}
          data-timing-target={item.key}
        >
          <div className="sf-transcript-row-header">{label}</div>
          {expanded && children && (
            <div className="sf-transcript-row-panel">
              <div className="sf-transcript-row-body">{children}</div>
            </div>
          )}
        </article>
      );
    },
    [
      active,
      covered,
      findQuery,
      groupHeaders,
      matchKey,
      origin,
      panel,
      rendered,
      visibleMembers,
      toolRevisions,
      taskId,
      sessionId,
      grantEpoch,
    ],
  );
  return (
    <FloatingScrollNav
      className="sf-transcript-wrapper"
      nav={nav}
      busy={pages?.busy ?? false}
      error={pagingError}
      viewportId={viewportId}
      find={find}
      notice={notice}
    >
      <Virtuoso
        key={virtualKey}
        id={viewportId}
        components={TRANSCRIPT_COMPONENTS}
        className="sf-transcript-scroll"
        data-testid="transcript-scroll-container"
        tabIndex={0}
        totalCount={rendered.length}
        defaultItemHeight={STREAM_DEFAULT_ITEM_HEIGHT}
        firstItemIndex={origin}
        computeItemKey={computeItemKey}
        initialTopMostItemIndex={initialTarget}
        scrollerRef={contextMenu.scrollerRef}
        rangeChanged={viewportChanged}
        itemsRendered={listChanged}
        totalListHeightChanged={listChanged}
        itemContent={itemContent}
      />
      {panels.length === 0 && (
        <div className="sf-transcript-empty">
          <Empty description="No transcript entries recorded yet." />
        </div>
      )}
      {contextMenu.menuPortal}
    </FloatingScrollNav>
  );
}
