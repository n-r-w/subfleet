import { Empty, Tag } from 'antd';
import { useCallback, useLayoutEffect, useMemo, useRef, useState } from 'react';
import { Virtuoso, type VirtuosoHandle } from 'react-virtuoso';
import type { SessionDetailCache, TranscriptEntry, WebSessionSummary } from '../api/types';
import { sessionEntryKey } from '../state/sessionCache';
import { useSessionFiles } from '../state/sourceFiles';
import { useLiveNow } from '../state/useLiveNow';
import {
  attributed,
  buildEntryPreview,
  entryContent,
  entryKindLabel,
  entryStatusColor,
  hasExpandableTranscriptBody,
  nativeWaitSummary,
  subagentCallPreview,
} from '../utils/format';
import { CopyButton } from './CopyButton';
import { Delegation, verifiedWait } from './Delegation';
import { Chevron } from './Disclosure';
import { EntityIcon } from './EntityIcon';
import type { OpenFile } from './fileviewer/linkText';
import { FloatingScrollNav } from './stream/FloatingScrollNav';
import { useStreamIndex } from './stream/useStreamIndex';
import { type StreamPages, useStreamScroll } from './stream/useStreamScroll';
import { thinking } from './Thinking';
import { OperationTiming } from './Timing';
import { TranscriptEntryBody } from './TranscriptEntryBody';
import { WorkflowCallHeading } from './WorkflowCallBody';

// Fallback label for unnamed waits.
const waitIconLabel = 'Wait';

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

export interface TranscriptPosition {
  overrides: Record<string, boolean>;
  autoFollow: boolean;
  top: number;
  anchor?: string;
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

// TranscriptView accepts both a bounded history and its current paging controls.
export interface TranscriptViewProps {
  positions?: Map<string, TranscriptPosition>;
  sessionId: string;
  sessionActive?: boolean; // Whether native calls can still be running in this session.
  sessions?: WebSessionSummary[];
  lastEventSeq?: number;
  onOpenFile?: OpenFile;
  entries: TranscriptEntry[];
  history?: SessionDetailCache['history'];
  onSelect?: (id: string) => void;
  subagentRoles: Record<string, string>;
  pages?: StreamPages;
  pagingError?: Error;
  activeTurn?: number;
  setViewport?: (first: number, last: number, following: boolean) => void;
}

export function TranscriptView({
  positions,
  sessions,
  sessionId,
  sessionActive = true,

  onOpenFile,
  entries,
  history,
  onSelect,
  subagentRoles,
  pages,
  pagingError,
  setViewport,
  activeTurn,
}: TranscriptViewProps) {
  const [saved] = useState(() => positions?.get(sessionId));
  const [overrides, setOverrides] = useState<Record<string, boolean>>(saved?.overrides ?? {});
  const [autoFollow, setAutoFollow] = useState(saved?.autoFollow ?? !pages?.after);
  const [jumpVersion, setJumpVersion] = useState(0);
  const list = useRef<VirtuosoHandle>(null);
  const scroll = useRef<HTMLElement | null>(null);
  const following = useRef(autoFollow);
  following.current = autoFollow && !pages?.after;
  const anchor = useRef<{ key: string; offset: number } | undefined>(undefined);
  const priorTop = useRef(0);

  // Persist explicit folds, not a snapshot of the keys that existed before a live patch.
  const visible = useMemo(
    () =>
      entries.filter((entry) =>
        entry.kind === 'thinking'
          ? Boolean(entryContent(entry))
          : entry.kind !== 'session_suspended' ||
            [entry.text, entry.detail, entry.result].some(
              (value) => value && value !== 'Session suspended',
            ),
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
        expandable: hasExpandableTranscriptBody(entry),
      });
    }
    for (const row of history ?? []) {
      const key = sessionEntryKey(row);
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
  const isPendingPanel = useMemo(() => {
    let latestTurn = 0;
    let latestIndependentPrompt: number | undefined;
    const settledTurns = new Set<number>();
    for (const entry of entries) {
      latestTurn = Math.max(latestTurn, entry.turn_number);
      if (entry.kind === 'prompt' && entry.event_kind !== 'turn_steered') {
        latestIndependentPrompt = Math.max(latestIndependentPrompt ?? 0, entry.turn_number);
      }
      if (
        entry.kind === 'turn_failed' ||
        entry.kind === 'turn_finished_other' ||
        (entry.kind === 'prompt' && entry.settlement)
      )
        settledTurns.add(entry.turn_number);
    }
    for (const row of history ?? []) {
      latestTurn = Math.max(latestTurn, row.prompt_number);
      if (row.outcome || row.kind === 'turn_failed' || row.kind === 'turn_finished')
        settledTurns.add(row.prompt_number);
    }
    // A delivered steer advances the prompt number without starting a separate run.
    const activeTurnStart = activeTurn ?? latestIndependentPrompt ?? latestTurn;
    const runActive = sessionActive && !settledTurns.has(latestTurn);
    return ({ entry, row }: TranscriptPanel) => {
      if (!entry) return !!row?.action && row.action.returned === undefined;
      if (
        !runActive ||
        entry.completed_at ||
        entry.turn_number < activeTurnStart ||
        settledTurns.has(entry.turn_number)
      )
        return false;
      return (
        (entry.kind === 'tool' && entry.tool_state === 'pending') ||
        (entry.kind === 'subagent' && entry.subagent?.state === 'pending') ||
        entry.workflow_call?.state === 'pending'
      );
    };
  }, [entries, history, sessionActive, activeTurn]);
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
  const indices = useMemo(() => new Map(panels.map((item, index) => [item.key, index])), [panels]);
  const keys = useMemo(() => panels.map((item) => item.key), [panels]);
  const origin = useStreamIndex(indices, keys, jumpVersion);
  const navigate = async (top: boolean) => {
    const action = top ? pages?.top : pages?.latest;
    if (action) {
      const moved = await action();
      if (moved !== true) return;
    }
    anchor.current = undefined;
    priorTop.current = 0;
    setAutoFollow(!top);
    if (action) setJumpVersion((version) => version + 1);
    else {
      const el = scroll.current;
      if (el) el.scrollTop = top ? 0 : el.scrollHeight;
      nav.measure();
      list.current?.scrollToIndex({ index: top ? 0 : 'LAST', align: top ? 'start' : 'end' });
    }
  };
  const nav = useStreamScroll(
    {
      before: pages?.before ?? false,
      after: pages?.after ?? false,
      busy: pages?.busy ?? false,
      older: pages?.older,
      newer: pages?.newer,
      top: () => navigate(true),
      latest: () => navigate(false),
    },
    panels,
    pagingError,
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
      setViewport?.(Number(first.dataset.cursor), Number(last.dataset.cursor), following.current);
  }, [setViewport]);
  const { measure } = nav;
  const followTail = useCallback(() => {
    if (following.current && scroll.current) {
      list.current?.scrollToIndex({ index: 'LAST', align: 'end' });
      scroll.current.scrollTop = scroll.current.scrollHeight;
      priorTop.current = scroll.current.scrollTop;
    }
    measure();
    report();
  }, [measure, report]);
  useLayoutEffect(() => {
    if (panels.length) followTail();
  }, [panels, followTail]);
  useLayoutEffect(() => {
    if (saved && !saved.autoFollow && !saved.anchor && scroll.current) {
      scroll.current.scrollTop = saved.top;
      priorTop.current = saved.top;
      measure();
    }
  }, [measure, saved]);
  const latestPosition = useRef({ overrides, autoFollow });
  latestPosition.current = { overrides, autoFollow };
  useLayoutEffect(
    () => () => {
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
    const verified =
      !entry && action?.tool === 'subagent_wait'
        ? verifiedWait(action, sessions, onSelect)
        : undefined;
    if (!entry && !verified) {
      return {
        key,
        className: 'sf-entry-panel sf-entry-static',
        label: (
          <div data-entry={key}>
            {action ? (
              <Delegation
                sessions={sessions}
                action={action}
                onSelect={onSelect}
                now={now}
                pending={isPendingPanel(item)}
              />
            ) : (
              <div className="sf-row">
                <b
                  className="sf-pill"
                  data-state={row?.outcome}
                  title={row?.stopped_by ? attributed(row.outcome, row.stopped_by) : undefined}
                >
                  {row?.outcome}
                </b>
                {row && <OperationTiming timestamp={row.created_at} />}
              </div>
            )}
          </div>
        ),
      };
    }
    const workflowCall = entry?.workflow_call;
    const nativeWait = entry?.subagent?.op === 'subagent_wait' ? entry.subagent : undefined;
    const nativeWaitState = nativeWait ? nativeWaitSummary(nativeWait) : undefined;
    const wait =
      verified ??
      (nativeWait &&
        nativeWaitState && {
          detail: subagentCallPreview(nativeWait, subagentRoles).detail,
          callState: nativeWaitState.callState,
          note: nativeWaitState.note,
        });
    const copy =
      !entry || workflowCall || wait
        ? undefined
        : entry.kind === 'tool'
          ? entry.result
          : entryContent(entry);
    const message = entry?.kind === 'prompt' || entry?.kind === 'answer';
    const preview =
      !entry || workflowCall || wait || (message && active.has(key))
        ? undefined
        : buildEntryPreview(entry, subagentRoles);
    const entryClass = entry ? ` sf-entry-${entry.kind} sf-status-${entry.status}` : '';
    const waitClass = wait ? ' sf-entry-wait' : '';
    const timestamp = entry?.created_at ?? action?.invoked_at;
    const completedAt = entry
      ? isTimedEntry(entry)
        ? entry.completed_at
        : undefined
      : action?.returned_at;
    const heading = (
      <span className="sf-entry-header-left">
        {workflowCall ? (
          <WorkflowCallHeading call={workflowCall} />
        ) : wait ? (
          <>
            <EntityIcon kind="wait" callState={wait.callState} title={waitIconLabel} />
            <span className="sf-wait-heading" title={wait.detail || waitIconLabel}>
              <span>{wait.detail || waitIconLabel}</span>
            </span>
          </>
        ) : (
          entry &&
          (entry.kind === 'tool' ||
          entry.kind === 'thinking' ||
          entry.kind === 'workflow' ||
          entry.kind === 'subagent' ? (
            <EntityIcon
              kind={entry.kind}
              callState={
                entry.kind === 'tool'
                  ? entry.tool_state
                  : entry.kind === 'subagent'
                    ? entry.subagent?.state
                    : undefined
              }
              title={entryKindLabel(entry.kind)}
            />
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
          <span className="sf-entry-preview" title={preview}>
            {entry?.kind === 'thinking' ? thinking(preview) : preview}
          </span>
        ) : null}
        {expandable && <Chevron />}
        {entry && row?.outcome && (
          <b data-state={row.outcome}>{attributed(row.outcome, row.stopped_by)}</b>
        )}
        {wait?.note && <b data-state={wait.note.state}>{wait.note.label}</b>}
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
          <OperationTiming
            className="sf-entry-time"
            timestamp={timestamp}
            completedAt={completedAt}
            pending={isPendingPanel(item)}
            now={now}
            leading={copy?.trim() && <CopyButton message={message} text={copy} />}
          />
        </div>
      ),
      children: verified ? (
        verified.body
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
  const savedIndex = jumpVersion === 0 && saved?.anchor ? indices.get(saved.anchor) : undefined;
  return (
    <div className="sf-transcript-wrapper sf-stream-viewport">
      <Virtuoso
        ref={list}
        key={jumpVersion}
        className="sf-transcript-scroll"
        data-testid="transcript-scroll-container"
        tabIndex={0}
        totalCount={panels.length}
        firstItemIndex={origin}
        computeItemKey={(index) => panels[index - origin]?.key ?? index}
        initialTopMostItemIndex={
          savedIndex !== undefined
            ? { index: savedIndex, align: 'start', offset: saved?.offset }
            : 0
        }
        scrollerRef={(node) => {
          scroll.current = node instanceof HTMLElement ? node : null;
          nav.scrollerRef(node);
        }}
        onScroll={() => {
          const el = scroll.current;
          if (!el) return;
          const top = el.scrollTop;
          if (!pages?.after && el.scrollHeight - top - el.clientHeight <= 20) {
            following.current = true;
            setAutoFollow(true);
          } else if (top < priorTop.current || pages?.after) {
            following.current = false;
            setAutoFollow(false);
          }
          priorTop.current = top;
          report();
        }}
        rangeChanged={report}
        totalListHeightChanged={followTail}
        followOutput={() => (following.current ? 'auto' : false)}
        itemContent={(index) => {
          const item = panels[index - origin];
          if (!item) return null;
          const expanded = active.has(item.key);
          const toggle = () => setOverrides((old) => ({ ...old, [item.key]: !expanded }));
          const { className, label, children } = panel(item, expanded, toggle);
          return (
            <article
              className={className}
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
      <FloatingScrollNav nav={nav} busy={pages?.busy ?? false} error={pagingError} />
    </div>
  );
}
