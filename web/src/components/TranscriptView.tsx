import {
  ArrowDownOutlined,
  ArrowUpOutlined,
  ExpandAltOutlined,
  ShrinkOutlined,
} from '@ant-design/icons';
import type { CollapseProps } from 'antd';
import { Button, Collapse, Empty, Space, Tag } from 'antd';
import { useCallback, useLayoutEffect, useMemo, useRef, useState } from 'react';
import type { SessionDetailCache, TranscriptEntry } from '../api/types';
import {
  attributed,
  buildEntryPreview,
  entryKindLabel,
  entryStatusColor,
  formatShortTime,
  hasExpandableTranscriptBody,
} from '../utils/format';
import { CopyButton } from './CopyButton';
import { Delegation } from './Delegation';
import type { OpenFile } from './fileviewer/linkText';
import { TranscriptEntryBody } from './TranscriptEntryBody';

const SCROLL_THRESHOLD_PX = 20;

export interface TranscriptPosition {
  activeKeys: string[];
  autoFollow: boolean;
  top: number;
  anchor?: string;
  offset: number;
}

export interface TranscriptViewProps {
  positions?: Map<string, TranscriptPosition>;
  sessionId: string;
  lastEventSeq?: number;
  onOpenFile?: OpenFile;
  entries: TranscriptEntry[];
  history?: SessionDetailCache['history'];
  onSelect?: (id: string) => void;
  subagentRoles: Record<string, string>;
}

export function TranscriptView({
  positions,
  sessionId,
  lastEventSeq,
  onOpenFile,
  entries,
  history,
  onSelect,
  subagentRoles,
}: TranscriptViewProps) {
  const [saved] = useState(() => positions?.get(sessionId));
  const [activeKeys, setActiveKeys] = useState<string[]>(saved?.activeKeys ?? []);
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
        activeKeys,
        top: el.scrollTop,
        anchor: anchor?.dataset.entry,
        offset: anchor ? anchor.getBoundingClientRect().top - top : 0,
      });
    };
  }, [positions, sessionId, autoFollow, activeKeys]);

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

  const expandableEntryKeys = useMemo(
    () =>
      entries
        .filter((entry) => hasExpandableTranscriptBody(entry))
        .map((entry) => String(entry.index)),
    [entries],
  );

  const activeKeySet = useMemo(() => new Set(activeKeys), [activeKeys]);

  const allExpanded =
    expandableEntryKeys.length > 0 && expandableEntryKeys.every((key) => activeKeySet.has(key));

  const handleToggleAll = () => {
    if (allExpanded) {
      setActiveKeys([]);
    } else {
      setActiveKeys(expandableEntryKeys);
    }
  };

  const handleCollapseChange: CollapseProps['onChange'] = (keys) => {
    if (Array.isArray(keys)) {
      setActiveKeys(keys.map(String));
    } else if (typeof keys === 'string' || typeof keys === 'number') {
      setActiveKeys([String(keys)]);
    } else {
      setActiveKeys([]);
    }
  };

  const collapseItems = useMemo<NonNullable<CollapseProps['items']>>(() => {
    type Panel = NonNullable<CollapseProps['items']>[number];
    function panel(entry: TranscriptEntry, row?: SessionDetailCache['history'][number]): Panel {
      const key = String(entry.index);
      const preview = buildEntryPreview(entry, subagentRoles);
      const expandable = hasExpandableTranscriptBody(entry);
      return {
        key,
        collapsible: expandable ? undefined : 'disabled',
        showArrow: expandable,
        className: `sf-entry-panel sf-entry-${entry.kind} sf-status-${entry.status}${expandable ? '' : ' sf-entry-static'}`,
        label: (
          <div className="sf-entry-header" data-entry={key}>
            <div className="sf-entry-header-left">
              <Tag color={entryStatusColor(entry.status, entry.kind)} className="sf-entry-tag">
                {entryKindLabel(entry.kind)}
              </Tag>
              {row?.outcome && (
                <b data-state={row.outcome}>{attributed(row.outcome, row.stopped_by)}</b>
              )}
              {entry.settlement ? (
                <Tag color="warning" className="sf-entry-tag">
                  {entry.settlement}
                </Tag>
              ) : null}
              <span className="sf-entry-preview" title={preview}>
                {preview}
              </span>
            </div>
            <span className="sf-entry-time">
              <time>{formatShortTime(entry.created_at)}</time>
              {(entry.kind === 'answer' || entry.kind === 'prompt') && entry.text && (
                <CopyButton message text={entry.text} />
              )}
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
    if (!history?.length || !onSelect) return entries.map((entry) => panel(entry));
    const remaining = new Map(entries.map((entry) => [entry.index, entry]));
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
        className: 'sf-entry-panel sf-entry-static',
        label: (
          <div data-entry={key}>
            {row.action ? (
              <Delegation action={row.action} onSelect={onSelect} />
            ) : (
              <div className="sf-row">
                <b data-state={row.outcome}>{attributed(row.outcome, row.stopped_by)}</b>
                <span>
                  #{row.prompt_number} · {row.kind?.replaceAll('_', ' ')}
                </span>
                <time>{formatShortTime(row.created_at)}</time>
              </div>
            )}
          </div>
        ),
      });
    }
    // A standalone session stream can append entries before its next history snapshot.
    for (const entry of remaining.values()) ordered.push(panel(entry));
    return ordered;
  }, [entries, history, onSelect, subagentRoles, onOpenFile]);

  return (
    <div className="sf-transcript-wrapper">
      <div className="sf-transcript-toolbar">
        <span className="sf-pane-title">
          Transcript ({collapseItems.length} {collapseItems.length === 1 ? 'entry' : 'entries'})
        </span>
        <Space size={8}>
          {isScrolledFromTop ? (
            <Button size="small" icon={<ArrowUpOutlined />} onClick={handleJumpToTop}>
              Jump to top
            </Button>
          ) : null}
          {!autoFollow ? (
            <Button
              size="small"
              type="primary"
              icon={<ArrowDownOutlined />}
              onClick={handleJumpToLiveTail}
            >
              Jump to live tail
            </Button>
          ) : null}
          {expandableEntryKeys.length > 0 ? (
            <Button
              size="small"
              icon={allExpanded ? <ShrinkOutlined /> : <ExpandAltOutlined />}
              onClick={handleToggleAll}
            >
              {allExpanded ? 'Collapse all' : 'Expand all'}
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
            activeKey={activeKeys}
            onChange={handleCollapseChange}
            items={collapseItems}
            className="sf-transcript-collapse"
          />
        )}
      </div>
    </div>
  );
}
