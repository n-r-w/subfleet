import {
  ArrowDownOutlined,
  ArrowUpOutlined,
  ExpandAltOutlined,
  ShrinkOutlined,
} from '@ant-design/icons';
import type { CollapseProps } from 'antd';
import { Button, Collapse, Empty, Space, Tag } from 'antd';
import { useCallback, useLayoutEffect, useMemo, useRef, useState } from 'react';
import type { TranscriptEntry } from '../api/types';
import {
  buildEntryPreview,
  entryKindLabel,
  entryStatusColor,
  formatShortTime,
  hasExpandableTranscriptBody,
} from '../utils/format';
import type { OpenFile } from './fileviewer/linkText';
import { TranscriptEntryBody } from './TranscriptEntryBody';

const SCROLL_THRESHOLD_PX = 20;

export interface TranscriptViewProps {
  sessionId: string;
  lastEventSeq?: number;
  onOpenFile?: OpenFile;
  entries: TranscriptEntry[];
  subagentRoles: Record<string, string>;
}

export function TranscriptView({
  sessionId,
  lastEventSeq,
  onOpenFile,
  entries,
  subagentRoles,
}: TranscriptViewProps) {
  const [prevSessionId, setPrevSessionId] = useState(sessionId);
  const [activeKeys, setActiveKeys] = useState<string[]>([]);
  const [autoFollow, setAutoFollow] = useState<boolean>(true);
  const [isScrolledFromTop, setIsScrolledFromTop] = useState<boolean>(false);
  const scrollRef = useRef<HTMLDivElement | null>(null);

  if (prevSessionId !== sessionId) {
    setPrevSessionId(sessionId);
    setActiveKeys([]);
    setAutoFollow(true);
    setIsScrolledFromTop(false);
  }

  useLayoutEffect(() => {
    if (!autoFollow) {
      return;
    }
    if (sessionId.length === 0 && lastEventSeq === undefined && entries.length === 0) {
      return;
    }
    const container = scrollRef.current;
    if (container) {
      container.scrollTop = container.scrollHeight;
      const canScroll = container.scrollHeight - container.clientHeight > SCROLL_THRESHOLD_PX;
      setIsScrolledFromTop(canScroll && container.scrollTop > SCROLL_THRESHOLD_PX);
    }
  }, [autoFollow, sessionId, lastEventSeq, entries]);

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

  const collapseItems = useMemo<NonNullable<CollapseProps['items']>>(
    () =>
      entries.map((entry) => {
        const key = String(entry.index);
        const preview = buildEntryPreview(entry, subagentRoles);
        const expandable = hasExpandableTranscriptBody(entry);
        return {
          key,
          collapsible: expandable ? undefined : 'disabled',
          showArrow: expandable,
          className: `sf-entry-panel sf-entry-${entry.kind} sf-status-${entry.status}${expandable ? '' : ' sf-entry-static'}`,
          label: (
            <div className="sf-entry-header">
              <div className="sf-entry-header-left">
                <Tag color={entryStatusColor(entry.status, entry.kind)} className="sf-entry-tag">
                  {entryKindLabel(entry.kind)}
                </Tag>
                {entry.settlement ? (
                  <Tag color="warning" className="sf-entry-tag">
                    {entry.settlement}
                  </Tag>
                ) : null}
                <span className="sf-entry-preview" title={preview}>
                  {preview}
                </span>
              </div>
              <span className="sf-entry-time">{formatShortTime(entry.created_at)}</span>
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
      }),
    [entries, subagentRoles, onOpenFile],
  );

  return (
    <div className="sf-transcript-wrapper">
      <div className="sf-transcript-toolbar">
        <span className="sf-pane-title">
          Transcript ({entries.length} {entries.length === 1 ? 'entry' : 'entries'})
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
        {entries.length === 0 ? (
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
