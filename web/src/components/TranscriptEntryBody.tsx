import { CopyOutlined } from '@ant-design/icons';
import { Button, Tag } from 'antd';
import { useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react';
import type { TranscriptEntry } from '../api/types';
import { renderSafeMarkdown } from '../markdown/render';
import {
  handleFileLinkClick,
  type OpenFile,
  parseFileViewerRoute,
  renderTextWithFileLinks,
} from './fileviewer/linkText';
import { SubagentCallBody } from './SubagentCallBody';
import { WorkflowEventBody } from './WorkflowEventBody';

export interface TranscriptEntryBodyProps {
  entry: TranscriptEntry;
  onOpenFile?: OpenFile;
  subagentRoles: Record<string, string>;
}

function canUseClipboard(): boolean {
  return typeof navigator !== 'undefined' && Boolean(navigator.clipboard?.writeText);
}

function CopyButton({ text }: { text: string }) {
  const [copied, setCopied] = useState(false);
  const resetTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null);

  useEffect(() => {
    return () => {
      if (resetTimerRef.current !== null) {
        clearTimeout(resetTimerRef.current);
      }
    };
  }, []);

  if (!canUseClipboard() || !text) {
    return null;
  }

  const handleCopy = () => {
    void navigator.clipboard
      .writeText(text)
      .then(() => {
        if (resetTimerRef.current !== null) {
          clearTimeout(resetTimerRef.current);
        }
        setCopied(true);
        resetTimerRef.current = setTimeout(() => {
          resetTimerRef.current = null;
          setCopied(false);
        }, 1500);
      })
      .catch(() => {});
  };

  return (
    <Button size="small" type="text" icon={<CopyOutlined />} onClick={handleCopy}>
      {copied ? 'Copied' : 'Copy'}
    </Button>
  );
}

export function TranscriptEntryBody({
  entry,
  subagentRoles,
  onOpenFile,
}: TranscriptEntryBodyProps) {
  const markdownRef = useRef<HTMLDivElement>(null);
  const sanitizedMarkdown = useMemo(() => {
    if (entry.kind !== 'answer') {
      return '';
    }
    return renderSafeMarkdown(entry.text ?? '', { fileLinks: entry.file_links });
  }, [entry.kind, entry.text, entry.file_links]);

  useLayoutEffect(() => {
    if (markdownRef.current) markdownRef.current.innerHTML = sanitizedMarkdown;
  }, [sanitizedMarkdown]);

  useEffect(() => {
    const root = markdownRef.current;
    if (!root || !onOpenFile) return;
    const handleClick = (event: MouseEvent) => {
      if (!(event.target instanceof Element)) return;
      const anchor = event.target.closest('a[href^="/files/"]');
      const target = parseFileViewerRoute(anchor?.getAttribute('href') ?? '');
      if (!target) return;
      const link = entry.file_links?.find(
        (item) =>
          item.token === target.token &&
          item.line_start === target.lineStart &&
          item.line_end === target.lineEnd,
      );
      if (link)
        handleFileLinkClick(
          event,
          { ...target, sourceRef: { entryIndex: entry.index, rawTarget: link.raw_target } },
          onOpenFile,
        );
    };
    root.addEventListener('click', handleClick);
    return () => root.removeEventListener('click', handleClick);
  }, [entry, onOpenFile]);

  if (entry.kind === 'answer') {
    const showCopy = canUseClipboard() && Boolean(entry.text);
    return (
      <div className="sf-entry-body">
        {showCopy ? (
          <div className="sf-entry-body-actions">
            <CopyButton text={entry.text ?? ''} />
          </div>
        ) : null}
        {entry.text ? <div ref={markdownRef} className="sf-markdown" /> : null}
      </div>
    );
  }

  if (entry.kind === 'subagent' && entry.subagent) {
    return <SubagentCallBody call={entry.subagent} subagentRoles={subagentRoles} />;
  }

  if (entry.kind === 'workflow' && entry.workflow) {
    return <WorkflowEventBody event={entry.workflow} />;
  }

  if (entry.kind === 'tool') {
    return (
      <div className="sf-structured-body">
        <div className="sf-tool-meta">
          <code>{entry.tool_name ?? 'tool'}</code>
          {entry.tool_state ? (
            <Tag
              color={
                entry.tool_state === 'failed'
                  ? 'error'
                  : entry.tool_state === 'succeeded'
                    ? 'success'
                    : 'processing'
              }
            >
              {entry.tool_state}
            </Tag>
          ) : null}
          {entry.detail ? <span className="sf-muted">{entry.detail}</span> : null}
        </div>

        {entry.tool_args && entry.tool_args.length > 0 ? (
          <div className="sf-section">
            <div className="sf-section-label">Arguments</div>
            <dl className="sf-args-list">
              {(() => {
                const seenKeys = new Map<string, number>();
                return entry.tool_args.map((arg, index) => {
                  const occurrence = seenKeys.get(arg.key) ?? 0;
                  seenKeys.set(arg.key, occurrence + 1);
                  const rowKey = occurrence === 0 ? arg.key : `${arg.key}#${occurrence}`;
                  return (
                    <div key={rowKey} className="sf-arg-row">
                      <dt>
                        <code>{arg.key}</code>
                      </dt>
                      <dd>
                        <pre className="sf-code-block">
                          {renderTextWithFileLinks(
                            arg.value,
                            arg.file_links,
                            entry.index,
                            onOpenFile,
                            { index, key: arg.key },
                          )}
                        </pre>
                      </dd>
                    </div>
                  );
                });
              })()}
            </dl>
          </div>
        ) : null}

        {entry.result ? (
          <div className="sf-section">
            <div className="sf-section-label-row">
              <span className="sf-section-label">Result</span>
              <CopyButton text={entry.result} />
            </div>
            <pre
              className={`sf-code-block${entry.tool_state === 'failed' ? ' sf-code-error' : ''}`}
            >
              {entry.result}
            </pre>
          </div>
        ) : null}
      </div>
    );
  }

  const copySource = entry.text ?? entry.detail ?? entry.result ?? '';
  const showCopy = canUseClipboard() && Boolean(copySource);
  const showUnknownEventKind = entry.kind === 'unknown_event' && Boolean(entry.event_kind);
  const showOutcome = Boolean(entry.outcome);
  const hasActions = showCopy || showUnknownEventKind || showOutcome;

  return (
    <div className="sf-entry-body">
      {hasActions ? (
        <div className="sf-entry-body-actions">
          {showUnknownEventKind ? <Tag>{entry.event_kind}</Tag> : null}
          {showOutcome ? <Tag>{entry.outcome}</Tag> : null}
          {showCopy ? <CopyButton text={copySource} /> : null}
        </div>
      ) : null}
      {entry.text ? (
        <pre className="sf-plain-text">
          {entry.kind === 'prompt'
            ? renderTextWithFileLinks(entry.text, entry.file_links, entry.index, onOpenFile)
            : entry.text}
        </pre>
      ) : null}
      {entry.detail && entry.detail !== entry.text ? (
        <pre className="sf-plain-text">{entry.detail}</pre>
      ) : null}
      {entry.result ? <pre className="sf-code-block">{entry.result}</pre> : null}
    </div>
  );
}
