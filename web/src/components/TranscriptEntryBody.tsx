import { Tag } from 'antd';
import { useEffect, useLayoutEffect, useMemo, useRef } from 'react';
import type { TranscriptEntry } from '../api/types';
import { renderSafeMarkdown } from '../markdown/render';
import type { FileSource } from '../state/sourceFiles';
import { toolOutput } from '../utils/format';

import {
  handleFileLinkClick,
  type OpenFile,
  parseFileViewerRoute,
  renderTextWithFileLinks,
} from './fileviewer/linkText';
import { SubagentCallBody } from './SubagentCallBody';
import { thinking } from './Thinking';
import { ToolArgumentsList } from './ToolArgumentsList';
import { WorkflowCallBody } from './WorkflowCallBody';
import { WorkflowEventBody } from './WorkflowEventBody';

export function Answer({
  text,
  links,
  source,
  onOpenFile,
}: {
  text: string;
  links: TranscriptEntry['file_links'];
  source: FileSource;
  onOpenFile?: OpenFile;
}) {
  const markdownRef = useRef<HTMLDivElement>(null);
  const sanitizedMarkdown = useMemo(
    () => renderSafeMarkdown(text, { fileLinks: links, allowAppRoutes: false }),
    [text, links],
  );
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
      const link = links?.find(
        (item) =>
          item.token === target.token &&
          item.line_start === target.lineStart &&
          item.line_end === target.lineEnd,
      );
      if (link)
        handleFileLinkClick(
          event,
          { ...target, sourceRef: { ...source, rawTarget: link.raw_target } },
          onOpenFile,
        );
    };
    root.addEventListener('click', handleClick);
    return () => root.removeEventListener('click', handleClick);
  }, [source, links, onOpenFile]);

  return <div ref={markdownRef} className="sf-markdown" />;
}

export interface TranscriptEntryBodyProps {
  entry: TranscriptEntry;
  onOpenFile?: OpenFile;
  subagentRoles: Record<string, string>;
}

export function TranscriptEntryBody({
  entry,
  subagentRoles,
  onOpenFile,
}: TranscriptEntryBodyProps) {
  const source: FileSource = { kind: 'session', cursor: entry.index, slot: entry.slot ?? 0 };
  if (entry.kind === 'answer') {
    return (
      <div className="sf-entry-body">
        {entry.text && (
          <Answer
            text={entry.text}
            links={entry.file_links}
            source={source}
            onOpenFile={onOpenFile}
          />
        )}
      </div>
    );
  }

  if (entry.kind === 'subagent' && entry.subagent) {
    return <SubagentCallBody call={entry.subagent} subagentRoles={subagentRoles} />;
  }

  if (entry.kind === 'workflow' && entry.workflow_call) {
    return <WorkflowCallBody call={entry.workflow_call} />;
  }
  if (entry.kind === 'workflow' && entry.workflow) {
    return <WorkflowEventBody event={entry.workflow} />;
  }

  if (entry.kind === 'tool') {
    const output = toolOutput(entry);
    const showFullDetail =
      Boolean(entry.detail) && (entry.detail?.includes('\n') || (entry.detail?.length ?? 0) > 100);
    return (
      <div className="sf-structured-body">
        {showFullDetail ? (
          <div className="sf-tool-meta">
            <span className="sf-muted">{entry.detail}</span>
          </div>
        ) : null}

        {entry.tool_args && entry.tool_args.length > 0 ? (
          <ToolArgumentsList args={entry.tool_args} source={source} onOpenFile={onOpenFile} />
        ) : null}
        {output ? (
          <div className="sf-section">
            <div className="sf-section-label">Result</div>
            <pre
              className={`sf-code-block${entry.tool_state === 'failed' ? ' sf-code-error' : ''}`}
            >
              {output}
            </pre>
          </div>
        ) : null}
      </div>
    );
  }

  const showUnknownEventKind = entry.kind === 'unknown_event' && Boolean(entry.event_kind);
  const showOutcome = Boolean(entry.outcome && entry.outcome !== 'completed');
  const hasActions = showUnknownEventKind || showOutcome;

  return (
    <div className="sf-entry-body">
      {hasActions ? (
        <div className="sf-entry-body-actions">
          {showUnknownEventKind ? <Tag>{entry.event_kind}</Tag> : null}
          {showOutcome ? <Tag>{entry.outcome}</Tag> : null}
        </div>
      ) : null}
      {entry.text ? (
        <pre className="sf-plain-text">
          {entry.kind === 'prompt'
            ? renderTextWithFileLinks(entry.text, entry.file_links, source, onOpenFile)
            : entry.kind === 'thinking'
              ? thinking(entry.text, entry.file_links, source, onOpenFile)
              : entry.text}
        </pre>
      ) : null}
      {entry.detail && entry.detail !== entry.text ? (
        <pre className="sf-plain-text">
          {entry.kind === 'thinking' ? thinking(entry.detail) : entry.detail}
        </pre>
      ) : null}
      {entry.result ? (
        <pre className="sf-code-block">
          {entry.kind === 'thinking' ? thinking(entry.result) : entry.result}
        </pre>
      ) : null}
    </div>
  );
}
