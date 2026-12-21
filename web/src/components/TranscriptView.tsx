import {
  ArrowDownOutlined,
  ArrowUpOutlined,
  ExpandAltOutlined,
  ShrinkOutlined,
} from '@ant-design/icons';
import type { CollapseProps } from 'antd';
import { Button, Collapse, Empty, Space, Tag } from 'antd';
import { useCallback, useLayoutEffect, useMemo, useRef, useState } from 'react';
import type { SessionDetailCache, TranscriptEntry, WebSessionSummary } from '../api/types';
import {
  attributed,
  buildEntryPreview,
  entryContent,
  entryKindLabel,
  entryStatusColor,
  formatShortTime,
  hasExpandableTranscriptBody,
  nativeWaitStatus,
  subagentCallPreview,
  waitPreviewSeparator,
} from '../utils/format';
import { CopyButton } from './CopyButton';
import { Delegation } from './Delegation';
import { EntityIcon } from './EntityIcon';
import type { OpenFile } from './fileviewer/linkText';
import { thinking } from './Thinking';
import { TranscriptEntryBody } from './TranscriptEntryBody';
import { WorkflowCallHeading } from './WorkflowCallBody';

// Minimum scroll offset treated as away from an edge.
const SCROLL_THRESHOLD_PX = 20;

// Transcript toolbar navigation and folding labels.
const topLabel = 'Top';
const latestLabel = 'Latest';
const collapseLabel = 'Collapse all';
const expandLabel = 'Expand all';

export interface TranscriptPosition {
  overrides: Record<string, boolean>;
  autoFollow: boolean;
  top: number;
  anchor?: string;
  offset: number;
}

export interface TranscriptViewProps {
  positions?: Map<string, TranscriptPosition>;
  sessionId: string;
  sessions?: WebSessionSummary[];
  lastEventSeq?: number;
  onOpenFile?: OpenFile;
  entries: TranscriptEntry[];
  history?: SessionDetailCache['history'];
  onSelect?: (id: string) => void;
  subagentRoles: Record<string, string>;
}

export function TranscriptView({
  positions,
  sessions,
  sessionId,
  lastEventSeq,
  onOpenFile,
  entries,
  history,
  onSelect,
  subagentRoles,
}: TranscriptViewProps) {
  const [saved] = useState(() => positions?.get(sessionId));
  const [overrides, setOverrides] = useState<Record<string, boolean>>(saved?.overrides ?? {});
  const [autoFollow, setAutoFollow] = useState(saved?.autoFollow ?? true);
  const [isScrolledFromTop, setIsScrolledFromTop] = useState(
    (saved?.top ?? 0) > SCROLL_THRESHOLD_PX,
  );
  const scrollRef = useRef<HTMLDivElement | null>(null);

  useLayoutEffect(() => {
    const el = scrollRef.current;
    if (!el || !saved || saved.autoFollow) return;
    const target =
      saved.anchor &&
      Array.from(el.querySelectorAll<HTMLElement>('[data-entry]')).find(
        (row) => row.dataset.entry === saved.anchor,
      );
    el.scrollTop = target
      ? target.getBoundingClientRect().top - el.getBoundingClientRect().top - saved.offset
      : saved.top;
  }, [saved]);

  useLayoutEffect(() => {
    const el = scrollRef.current;
    if (!el || !positions) return;
    return () => {
      const top = el.getBoundingClientRect().top;
      const anchor = Array.from(el.querySelectorAll<HTMLElement>('[data-entry]')).find(
        (row) => (row.closest('.sf-entry-panel') ?? row).getBoundingClientRect().bottom > top,
      );
      positions.set(sessionId, {
        autoFollow,
        overrides,
        top: el.scrollTop,
        anchor: anchor?.dataset.entry,
        offset: anchor ? anchor.getBoundingClientRect().top - top : 0,
      });
    };
  }, [positions, sessionId, autoFollow, overrides]);

  useLayoutEffect(() => {
    if (!autoFollow) {
      return;
    }
    if (
      sessionId.length === 0 &&
      lastEventSeq === undefined &&
      entries.length === 0 &&
      !history?.length
    ) {
      return;
    }
    const container = scrollRef.current;
    if (container) {
      container.scrollTop = container.scrollHeight;
      const canScroll = container.scrollHeight - container.clientHeight > SCROLL_THRESHOLD_PX;
      setIsScrolledFromTop(canScroll && container.scrollTop > SCROLL_THRESHOLD_PX);
    }
  }, [autoFollow, sessionId, lastEventSeq, entries, history]);

  const handleScroll = useCallback(() => {
    const container = scrollRef.current;
    if (!container) {
      return;
    }
    const distanceFromBottom =
      container.scrollHeight - container.scrollTop - container.clientHeight;
    setAutoFollow(distanceFromBottom <= SCROLL_THRESHOLD_PX);
    setIsScrolledFromTop(container.scrollTop > SCROLL_THRESHOLD_PX);
  }, []);

  const handleJumpToTop = useCallback(() => {
    const container = scrollRef.current;
    if (container) {
      container.scrollTop = 0;
    }
    setAutoFollow(false);
    setIsScrolledFromTop(false);
  }, []);

  const handleJumpToLiveTail = useCallback(() => {
    const container = scrollRef.current;
    if (container) {
      container.scrollTop = container.scrollHeight;
      setIsScrolledFromTop(container.scrollTop > SCROLL_THRESHOLD_PX);
    }
    setAutoFollow(true);
  }, []);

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
  const expandable = useMemo(() => visible.filter(hasExpandableTranscriptBody), [visible]);
  const active = useMemo(
    () =>
      new Set(
        expandable
          .filter(
            (entry) =>
              overrides[entry.index] ?? (entry.kind === 'answer' || entry.kind === 'prompt'),
          )
          .map((entry) => String(entry.index)),
      ),
    [expandable, overrides],
  );
  const allExpanded = expandable.length === active.size;
  function handleToggleAll() {
    setOverrides(Object.fromEntries(expandable.map((entry) => [entry.index, !allExpanded])));
  }
  const handleCollapseChange: CollapseProps['onChange'] = (keys) => {
    const selected = new Set((Array.isArray(keys) ? keys : [keys]).map(String));
    const next = { ...overrides };
    for (const { index } of expandable) {
      const key = String(index);
      if (selected.has(key) !== active.has(key)) next[key] = selected.has(key);
    }
    setOverrides(next);
  };
  const collapseItems = useMemo<NonNullable<CollapseProps['items']>>(() => {
    type Panel = NonNullable<CollapseProps['items']>[number];
    function panel(entry: TranscriptEntry, row?: SessionDetailCache['history'][number]): Panel {
      const key = String(entry.index);
      const workflowCall = entry.workflow_call;
      const nativeWait = entry.subagent?.op === 'subagent_wait' ? entry.subagent : undefined;
      const waitHeading = nativeWait && subagentCallPreview(nativeWait, subagentRoles);
      const waitBadge = nativeWait && nativeWaitStatus(nativeWait);
      const copy =
        workflowCall || nativeWait
          ? undefined
          : entry.kind === 'tool'
            ? entry.result
            : entryContent(entry);
      const message = entry.kind === 'prompt' || entry.kind === 'answer';
      const preview =
        workflowCall || nativeWait || (message && active.has(key))
          ? undefined
          : buildEntryPreview(entry, subagentRoles);
      const expandable = hasExpandableTranscriptBody(entry);
      return {
        key,
        collapsible: expandable ? undefined : 'disabled',
        // Static workflow reads retain the same leading icon slot as expandable peers.
        showArrow: expandable || !!workflowCall,
        className: `sf-entry-panel sf-entry-${entry.kind} sf-status-${entry.status}${expandable ? '' : ' sf-entry-static'}`,
        label: (
          <div className="sf-entry-header" data-entry={key}>
            <div className="sf-entry-header-left">
              {workflowCall ? (
                <WorkflowCallHeading call={workflowCall} />
              ) : entry.kind === 'tool' ||
                entry.kind === 'thinking' ||
                entry.kind === 'workflow' ||
                entry.kind === 'subagent' ? (
                entry.subagent?.op === 'subagent_wait' ? (
                  <EntityIcon kind="wait" title="Wait" />
                ) : (
                  <EntityIcon kind={entry.kind} title={entryKindLabel(entry.kind)} />
                )
              ) : (
                <Tag color={entryStatusColor(entry.status, entry.kind)} className="sf-entry-tag">
                  {entryKindLabel(entry.kind)}
                </Tag>
              )}
              {waitHeading && waitBadge && (
                <>
                  <span className="sf-wait-heading">
                    <span>{waitHeading.title}</span>
                    {!active.has(key) && waitHeading.detail && (
                      <span className="sf-step-preview" title={waitHeading.detail}>
                        {waitPreviewSeparator}
                        {waitHeading.detail}
                      </span>
                    )}
                  </span>
                  <b data-state={waitBadge.state}>{waitBadge.label}</b>
                </>
              )}
              {row?.outcome && (
                <b data-state={row.outcome}>{attributed(row.outcome, row.stopped_by)}</b>
              )}
              {entry.settlement ? (
                <Tag color="warning" className="sf-entry-tag">
                  {entry.settlement}
                </Tag>
              ) : null}
              {preview ? (
                <span className="sf-entry-preview" title={preview}>
                  {entry.kind === 'thinking' ? thinking(preview) : preview}
                </span>
              ) : null}
            </div>
            <span className="sf-entry-time">
              {copy?.trim() && <CopyButton message={message} text={copy} />}
              <time>{formatShortTime(entry.created_at)}</time>
            </span>
          </div>
        ),
        children: expandable ? (
          <TranscriptEntryBody
            onOpenFile={onOpenFile}
            entry={entry}
            subagentRoles={subagentRoles}
          />
        ) : null,
      };
    }

    if (!history?.length) return visible.map((entry) => panel(entry));
    const remaining = new Map(visible.map((entry) => [entry.index, entry]));
    const ordered: NonNullable<CollapseProps['items']> = [];
    for (const row of history) {
      if (row.entryKey !== undefined) {
        const entry = remaining.get(row.entryKey);
        if (entry) {
          ordered.push(panel(entry, row));
          remaining.delete(row.entryKey);
          continue;
        }
      }
      if (!row.action && !row.outcome) continue;
      const key = row.action ? `action:${row.action.id}` : `result:${row.cursor}`;
      ordered.push({
        key,
        collapsible: 'icon',
        showArrow: false,
        className:
          row.action?.tool === 'subagent_wait'
            ? 'sf-entry-panel sf-entry-static sf-entry-verified-wait'
            : 'sf-entry-panel sf-entry-static',
        label: (
          <div data-entry={key}>
            {row.action ? (
              <Delegation
                sessions={sessions}
                action={row.action}
                onSelect={onSelect}
                monitor={row.action.tool === 'subagent_wait'}
              />
            ) : (
              <div className="sf-row">
                <b
                  className="sf-pill"
                  data-state={row.outcome}
                  title={row.stopped_by ? attributed(row.outcome, row.stopped_by) : undefined}
                >
                  {row.outcome}
                </b>
                <time>{formatShortTime(row.created_at)}</time>
              </div>
            )}
          </div>
        ),
      });
    }
    // Include visible entries not referenced by the history snapshot.
    for (const entry of remaining.values()) ordered.push(panel(entry));
    return ordered;
  }, [visible, history, sessions, onSelect, subagentRoles, onOpenFile, active]);

  return (
    <div className="sf-transcript-wrapper">
      <div className="sf-transcript-toolbar">
        <span className="sf-pane-title">
          Transcript ({collapseItems.length} {collapseItems.length === 1 ? 'entry' : 'entries'})
        </span>
        <Space size={8}>
          {isScrolledFromTop ? (
            <Button
              size="small"
              type="text"
              className="sf-btn-quiet"
              icon={<ArrowUpOutlined aria-hidden="true" />}
              onClick={handleJumpToTop}
            >
              {topLabel}
            </Button>
          ) : null}
          {!autoFollow ? (
            <Button
              size="small"
              type="text"
              className="sf-btn-quiet"
              icon={<ArrowDownOutlined aria-hidden="true" />}
              onClick={handleJumpToLiveTail}
            >
              {latestLabel}
            </Button>
          ) : null}
          {expandable.length > 0 ? (
            <Button
              size="small"
              type="text"
              className="sf-btn-quiet"
              icon={
                allExpanded ? (
                  <ShrinkOutlined aria-hidden="true" />
                ) : (
                  <ExpandAltOutlined aria-hidden="true" />
                )
              }
              onClick={handleToggleAll}
            >
              {allExpanded ? collapseLabel : expandLabel}
            </Button>
          ) : null}
        </Space>
      </div>

      <div
        ref={scrollRef}
        className="sf-scroll sf-transcript-scroll"
        data-testid="transcript-scroll-container"
        onScroll={handleScroll}
      >
        {collapseItems.length === 0 ? (
          <div className="sf-empty-pad">
            <Empty description="No transcript entries recorded yet." />
          </div>
        ) : (
          <Collapse
            size="small"
            destroyOnHidden
            activeKey={[...active]}
            onChange={handleCollapseChange}
            items={collapseItems}
            className="sf-transcript-collapse"
          />
        )}
      </div>
    </div>
  );
}
