import { ArrowDownOutlined, ExpandAltOutlined, ShrinkOutlined } from '@ant-design/icons';
import type { CollapseProps } from 'antd';
import { Button, Collapse, Empty, Space, Tag } from 'antd';
import { useCallback, useLayoutEffect, useMemo, useRef, useState } from 'react';
import type { TranscriptEntry } from '../api/types';
import {
  buildEntryPreview,
  entryKindLabel,
  entryStatusColor,
  formatShortTime,
} from '../utils/format';
import { TranscriptEntryBody } from './TranscriptEntryBody';

const BOTTOM_THRESHOLD_PX = 20;

export interface TranscriptViewProps {
  sessionId: string;
  entries: TranscriptEntry[];
  subagentRoles: Record<string, string>;
}

export function TranscriptView({ sessionId, entries, subagentRoles }: TranscriptViewProps) {
  const [prevSessionId, setPrevSessionId] = useState(sessionId);
  const [activeKeys, setActiveKeys] = useState<string[]>([]);
  const [autoFollow, setAutoFollow] = useState<boolean>(true);
  const scrollRef = useRef<HTMLDivElement | null>(null);

  if (prevSessionId !== sessionId) {
    setPrevSessionId(sessionId);
    setActiveKeys([]);
    setAutoFollow(true);
  }

  const lastEntry = entries[entries.length - 1];
  const tailSignature = `${sessionId}:${entries.length}:${lastEntry?.index ?? -1}:${lastEntry?.text?.length ?? 0}:${lastEntry?.result?.length ?? 0}`;

  useLayoutEffect(() => {
    if (!autoFollow || tailSignature.length === 0) {
      return;
    }
    const container = scrollRef.current;
    if (container) {
      container.scrollTop = container.scrollHeight;
    }
  }, [autoFollow, tailSignature]);

  const handleScroll = useCallback(() => {
    const container = scrollRef.current;
    if (!container) {
      return;
    }
    const distanceFromBottom =
      container.scrollHeight - container.scrollTop - container.clientHeight;
    setAutoFollow(distanceFromBottom <= BOTTOM_THRESHOLD_PX);
  }, []);

  const handleJumpToLiveTail = useCallback(() => {
    const container = scrollRef.current;
    if (container) {
      container.scrollTop = container.scrollHeight;
    }
    setAutoFollow(true);
  }, []);

  const allEntryKeys = useMemo(() => entries.map((entry) => String(entry.index)), [entries]);

  const allExpanded =
    allEntryKeys.length > 0 && allEntryKeys.every((key) => activeKeys.includes(key));

  const handleToggleAll = () => {
    if (allExpanded) {
      setActiveKeys([]);
    } else {
      setActiveKeys(allEntryKeys);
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
        return {
          key,
          className: `sf-entry-panel sf-entry-${entry.kind} sf-status-${entry.status}`,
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
          children: <TranscriptEntryBody entry={entry} subagentRoles={subagentRoles} />,
        };
      }),
    [entries, subagentRoles],
  );

  return (
    <div className="sf-transcript-wrapper">
      <div className="sf-transcript-toolbar">
        <span className="sf-pane-title">
          Transcript ({entries.length} {entries.length === 1 ? 'entry' : 'entries'})
        </span>
        <Space size={8}>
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
          {entries.length > 0 ? (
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
