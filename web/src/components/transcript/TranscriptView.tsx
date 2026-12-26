import { Empty, Tag } from 'antd';
import { useCallback, useId, useLayoutEffect, useMemo, useRef, useState } from 'react';
import { Virtuoso, type VirtuosoHandle } from 'react-virtuoso';
import type { SessionDetailCache, TranscriptEntry, WebSessionSummary } from '../../api/types';
import { sessionEntryKey } from '../../state/sessionCache';
import { type OpenFile, useSessionFiles } from '../../state/sourceFiles';
import {
  isFoldableCall,
  isIntermediateSubagent,
  isSubagentQuery,
  type Step,
} from '../../state/stepGroups';
import { useLiveNow } from '../../state/useLiveNow';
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
import { useHistorySeek } from '../stream/useHistorySeek';
import { useStepGroups } from '../stream/useStepGroups';
import { useStreamIndex } from '../stream/useStreamIndex';
import {
  nextStreamFollow,
  STREAM_DEFAULT_ITEM_HEIGHT,
  type StreamPages,
  useStreamScroll,
  useTailJump,
} from '../stream/useStreamScroll';
import { CopyButton } from '../ui/CopyButton';
import { Chevron } from '../ui/Disclosure';
import { EntityIcon } from '../ui/EntityIcon';
import { OperationTiming } from '../ui/Timing';
import { backgroundToolQualifier, isSuccessfulBackgroundTool } from './backgroundTool';
import { ChildSettlement, Delegation, verifiedWait } from './Delegation';
import { nativeWait } from './SubagentCallBody';
import { TranscriptEntryBody } from './TranscriptEntryBody';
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
export interface TranscriptPosition {
  /** Explicit row disclosure choices keyed by source member. */
  overrides: Record<string, boolean>;
  /** Whether to follow new output on return. */
  autoFollow: boolean;
  /** Fallback scroll position when no member was measured. */
  top: number;
  /** First visible source member key, including collapsed groups. */
  anchor?: string;
  /** Vertical offset into the anchor row. */
  offset: number;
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

// Keeps the final transcript card's bottom border clear of the viewport edge.
function TranscriptFooter() {
  return <div className="sf-transcript-foot" aria-hidden="true" />;
}

// TranscriptView accepts both a bounded history and its current paging controls.
export interface TranscriptViewProps extends HistoryNavigation {
  /** Per-session reader state retained by the shell. */
  positions?: Map<string, TranscriptPosition>;
  /** Session that owns the transcript and its file grants. */
  sessionId: string;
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
  /** Latest navigation failure. */
  pagingError?: Error;
  /** Turn that can still contain native pending work. */
  activeTurn?: number;
  /** Full membership of the stream's expanded groups. */
  expandedMembers?: Set<string>;
  /** Reports the visible cursor span and current follow intent. */
  setViewport?: (first: number, last: number, following: boolean) => void;
}

// Virtualizes transcript rows while preserving disclosure and reading position across windows.
export function TranscriptView({
  positions,
  sessions,
  sessionId,
  sessionActive = false,
  onOpenFile,
  entries,
  history,
  onSelect,
  subagentRoles,
  pages,
  pagingError,
  setViewport,
  activeTurn,
  expandedMembers,
  historyPosition,
  seekHistory,
  historyTarget,
}: TranscriptViewProps) {
  const viewportId = useId();
  const [saved] = useState(() => positions?.get(sessionId));
  const [overrides, setOverrides] = useState<Record<string, boolean>>(saved?.overrides ?? {});
  const [autoFollow, setAutoFollow] = useState(saved?.autoFollow ?? !pages?.after);
  // Tracks explicit cross-page remounts and whether the remount targets the live tail.
  const [jump, setJump] = useState({ version: 0, tail: false });
  const list = useRef<VirtuosoHandle>(null);
  const scroll = useRef<HTMLElement | null>(null);
  const tailFrame = useRef(0);
  const tailJump = useTailJump();
  const following = useRef(autoFollow && !pages?.after);
  if (pages?.after) following.current = false;
  const pauseFollow = useCallback(() => {
    tailJump.cancel();
    cancelAnimationFrame(tailFrame.current);
    following.current = false;
    setAutoFollow(false);
  }, [tailJump]);
  const resumeFollow = useCallback(() => {
    following.current = true;
    setAutoFollow(true);
  }, []);
  const anchor = useRef<{ key: string; offset: number } | undefined>(undefined);
  const priorTop = useRef(0);
  const priorMax = useRef(0);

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
  }, [visible, history]);
  const isPendingPanel = useCallback(
    ({ entry, row }: TranscriptPanel) => {
      if (!entry) return !!row?.action && row.action.returned === undefined;
      if (
        !sessionActive ||
        activeTurn === undefined ||
        entry.completed_at ||
        entry.turn_number < activeTurn
      )
        return false;
      return (
        entry.tool_state === 'pending' ||
        entry.subagent?.state === 'pending' ||
        entry.workflow_call?.state === 'pending'
      );
    },
    [sessionActive, activeTurn],
  );
  const hasPending = useMemo(() => panels.some(isPendingPanel), [panels, isPendingPanel]);
  const now = useLiveNow(hasPending);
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
  const recordScrollPosition = (el: HTMLElement) => {
    priorTop.current = el.scrollTop;
    priorMax.current = Math.max(0, el.scrollHeight - el.clientHeight);
  };
  const seek = useHistorySeek(
    historyTarget,
    seekHistory,
    spans,
    jump.version,
    () => {
      anchor.current = undefined;
      pauseFollow();
    },
    recordScrollPosition,
  );
  if (seek.landing?.pending) following.current = false;
  const virtualKey = `${jump.version}:${seek.landing?.version ?? ''}`;
  const { origin, indices } = useStreamIndex(rendered, virtualKey);
  const navigate = async (top: boolean) => {
    if (!top && !pages?.after && !seek.isRunning() && !historyTarget) {
      anchor.current = undefined;
      resumeFollow();
      tailJump.start();
      // Pin physically without starting Virtuoso's un-cancellable scrollToIndex retry timer.
      followTailRef.current();
      scheduleFollowTailRef.current();
      return;
    }
    const action = top ? pages?.top : pages?.latest;
    if (action) {
      const moved = await action();
      if (moved !== true) return;
    }
    anchor.current = undefined;
    priorTop.current = 0;
    priorMax.current = 0;
    following.current = !top;
    setAutoFollow(!top);
    if (action) {
      if (!top) tailJump.start();
      setJump((old) => ({ version: old.version + 1, tail: !top }));
    } else {
      const el = scroll.current;
      if (el) el.scrollTop = 0;
      nav.measure();
      list.current?.scrollToIndex({ index: 0, align: 'start' });
    }
  };
  // Hook callbacks run on the scroller and need the latest follow/report closures.
  const followTailRef = useRef<() => void>(() => {});
  const scheduleFollowTailRef = useRef<() => void>(() => {});
  const reportRef = useRef<() => void>(() => {});
  const nav = useStreamScroll(
    {
      before: pages?.before ?? false,
      after: pages?.after ?? false,
      busy: pages?.busy ?? false,
      older: pages?.older,
      newer: pages?.newer,
      top: () => navigate(true),
      latest: () => navigate(false),
      onUserScrollUp: () => {
        seek.interrupt();
        pauseFollow();
      },
      onUserScrollBottom: () => {
        if (following.current) return;
        resumeFollow();
        reportRef.current();
      },
      onResize: () => followTailRef.current(),
    },
    rendered,
    pagingError,
    {
      position: historyPosition,
      spans,
      seek: seek.seek,
      isPlacing: seek.isPlacing,
      pausedSeek: Boolean(seek.landing && !autoFollow),
      place: seek.place,
      onLocalScroll: recordScrollPosition,
    },
  );
  const report = useCallback(() => {
    const el = scroll.current;
    if (!el) return;
    const rect = el.getBoundingClientRect();
    const nodes = [...el.querySelectorAll<HTMLElement>('[data-member]')].filter((node) => {
      const bounds = node.getBoundingClientRect();
      return bounds.bottom > rect.top && bounds.top < rect.bottom;
    });
    const first = nodes[0],
      last = nodes.at(-1);
    if (first?.dataset.member)
      anchor.current = {
        key: first.dataset.member,
        offset: rect.top - first.getBoundingClientRect().top,
      };
    if (first && last)
      setViewport?.(
        Number(first.dataset.cursor),
        Number(last.dataset.cursorEnd ?? last.dataset.cursor),
        following.current,
      );
  }, [setViewport]);
  reportRef.current = report;
  const { measure, listChanged, scrollerRef: navScrollerRef } = nav;
  // Keep scrollerRef stable so Virtuoso does not detach and re-attach its scroll listener on every render.
  const setScrollerRef = useCallback(
    (node: HTMLElement | Window | null) => {
      scroll.current = node instanceof HTMLElement ? node : null;
      navScrollerRef(node);
    },
    [navScrollerRef],
  );
  const followTail = useCallback(() => {
    if (following.current && scroll.current) {
      scroll.current.scrollTop = scroll.current.scrollHeight;
      priorTop.current = scroll.current.scrollTop;
      priorMax.current = Math.max(0, scroll.current.scrollHeight - scroll.current.clientHeight);
    }
    measure();
    report();
  }, [measure, report]);
  const scheduleFollowTail = useCallback(() => {
    if (!following.current) return;
    cancelAnimationFrame(tailFrame.current);
    tailFrame.current = requestAnimationFrame(() => {
      if (!following.current) return;
      followTail();
      const el = scroll.current;
      if (el) {
        const max = Math.max(0, el.scrollHeight - el.clientHeight);
        tailJump.noteAtBottom(Math.max(0, max - el.scrollTop));
      }
    });
  }, [followTail, tailJump]);
  followTailRef.current = followTail;
  scheduleFollowTailRef.current = scheduleFollowTail;
  useLayoutEffect(() => {
    if (rendered.length) followTail();
    if (jump.version > 0 && jump.tail && following.current) scheduleFollowTail();
  }, [rendered, jump, followTail, scheduleFollowTail]);
  useLayoutEffect(() => {
    if (
      !seek.landing &&
      jump.version === 0 &&
      saved &&
      !saved.autoFollow &&
      !saved.anchor &&
      scroll.current
    ) {
      scroll.current.scrollTop = saved.top;
      priorTop.current = saved.top;
      measure();
    }
  }, [measure, saved, jump.version, seek.landing]);
  const latestPosition = useRef({ overrides, autoFollow });
  latestPosition.current = { overrides, autoFollow };
  useLayoutEffect(
    () => () => {
      cancelAnimationFrame(tailFrame.current);
      positions?.set(sessionId, {
        ...latestPosition.current,
        top: priorTop.current,
        anchor: anchor.current?.key,
        offset: anchor.current?.offset ?? 0,
      });
    },
    [positions, sessionId],
  );

  // Render the visible row and keep its disclosure separate from copy and timing controls.
  function panel(item: TranscriptPanel, expanded: boolean, toggle: () => void) {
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
            error={entry.result && entry.result !== entryContent(entry) ? entry.result : undefined}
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
              <Delegation sessions={sessions} action={action} onSelect={onSelect} now={now} />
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
    const wait =
      verified ??
      (entry?.subagent?.op === 'subagent_wait'
        ? nativeWait(entry.subagent, subagentRoles, sessions, sessionId, onSelect)
        : undefined);
    const copy =
      entry?.kind === 'prompt' || entry?.kind === 'answer' || entry?.kind === 'thinking'
        ? entryContent(entry)
        : undefined;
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
            now={now}
            leading={
              copy?.trim() && <CopyButton message={message} text={copy} timestamp={timestamp} />
            }
          />
        </div>
      ),
      children: wait ? (
        wait.body
      ) : expandable && entry ? (
        pages ? (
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
  }
  const savedIndex =
    !seek.landing && jump.version === 0 && saved?.anchor ? (indices.get(saved.anchor) ?? -1) : -1;
  return (
    <div className="sf-transcript-wrapper sf-stream-viewport">
      <Virtuoso
        ref={list}
        key={virtualKey}
        id={viewportId}
        components={{ Footer: TranscriptFooter }}
        className="sf-transcript-scroll"
        data-testid="transcript-scroll-container"
        tabIndex={0}
        totalCount={rendered.length}
        defaultItemHeight={STREAM_DEFAULT_ITEM_HEIGHT}
        firstItemIndex={origin}
        computeItemKey={(index) => rendered[index - origin]?.key ?? index}
        initialTopMostItemIndex={
          seek.landing
            ? (seek.landing.row?.index ?? 0)
            : savedIndex >= 0
              ? { index: savedIndex, align: 'start', offset: saved?.offset }
              : following.current && !jump.tail
                ? { index: 'LAST', align: 'end' }
                : 0
        }
        scrollerRef={setScrollerRef}
        onScroll={() => {
          const el = scroll.current;
          if (!el) return;
          const top = el.scrollTop;
          const max = Math.max(0, el.scrollHeight - el.clientHeight);
          const prevTop = priorTop.current;
          const prevMax = priorMax.current;
          priorTop.current = top;
          priorMax.current = max;
          if (seek.landing?.pending) {
            report();
            return;
          }
          const jumpAction = tailJump.handleScroll({ top, max, prevTop, prevMax });
          if (jumpAction === 'repin') {
            scheduleFollowTail();
            report();
            return;
          }
          if (jumpAction === 'ignore') {
            report();
            return;
          }
          const transition = nextStreamFollow({
            following: following.current,
            hasAfter: !!pages?.after,
            top,
            max,
            prevTop,
            prevMax,
          });
          if (transition === 'pause') pauseFollow();
          else if (transition === 'resume' && !seek.landing) resumeFollow();
          report();
        }}
        rangeChanged={() => {
          report();
          listChanged();
        }}
        itemsRendered={() => {
          listChanged();
          if (tailJump.active.current) scheduleFollowTail();
        }}
        totalListHeightChanged={() => {
          listChanged();
          if (tailJump.active.current) tailJump.noteGrowth();
          followTail();
        }}
        itemContent={(index) => {
          const virtual = rendered[index - origin];
          if (!virtual) return null;
          const cursor = (item: TranscriptPanel) => item.row?.cursor ?? item.entry?.index;
          if (virtual.kind === 'group-header')
            return (
              <div
                className="sf-step-group-header"
                data-member={virtual.item.key}
                data-cursor={cursor(virtual.item)}
                data-cursor-end={cursor(virtual.members.at(-1) ?? virtual.item)}
              >
                <StepGroupRow
                  steps={virtual.steps}
                  expanded={virtual.expanded}
                  now={now}
                  onToggle={() => toggleGroup(virtual.members, !virtual.expanded)}
                />
              </div>
            );
          const item = virtual.item;
          const expanded = active.has(item.key);
          const toggle = () => setOverrides((old) => ({ ...old, [item.key]: !expanded }));
          const { className, label, children } = panel(item, expanded, toggle);
          return (
            <article
              className={`${className}${virtual.kind === 'group-child' ? ' sf-step-group-child' : ''}`}
              data-member={item.key}
              data-cursor={item.row?.cursor ?? item.entry?.index}
            >
              <div className="sf-transcript-row-header">{label}</div>
              {expanded && children && (
                <div className="sf-transcript-row-panel">
                  <div className="sf-transcript-row-body">{children}</div>
                </div>
              )}
            </article>
          );
        }}
      />
      {panels.length === 0 && (
        <div className="sf-transcript-empty">
          <Empty description="No transcript entries recorded yet." />
        </div>
      )}
      <FloatingScrollNav
        nav={nav}
        busy={pages?.busy ?? false}
        error={pagingError}
        viewportId={viewportId}
      />
    </div>
  );
}
