import { Tag } from 'antd';
import { useLayoutEffect, useMemo, useRef } from 'react';
import type { TranscriptEntry } from '../../api/types';
import { renderSafeMarkdown } from '../../markdown/render';
import type { FileSource, OpenFile } from '../../state/sourceFiles';
import { toolOutput } from '../../utils/format';

import {
  handleFileLinkClick,
  parseFileViewerRoute,
  renderTextWithFileLinks,
} from '../fileviewer/linkText';
import { BoundedPayloadBlock } from '../ui/BoundedPayloadBlock';
import { SubagentCallBody } from './SubagentCallBody';
import { thinking } from './Thinking';
import { ToolPayload } from './ToolPayload';
import { WorkflowCallBody } from './WorkflowCallBody';
import { WorkflowEventBody } from './WorkflowEventBody';

// Renders sanitized Markdown and keeps file navigation bound to its source row.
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

  // Keep the click handler synchronized with the rendered grants before the new DOM can be used.
  useLayoutEffect(() => {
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

// Inputs for rendering one transcript body with optional grant navigation.
interface TranscriptEntryBodyProps {
  /** Native entry and its currently available file grants. */
  entry: TranscriptEntry;
  /** Opens a file with the exact source identity. */
  onOpenFile?: OpenFile;
  /** Display roles keyed by local subagent ID. */
  subagentRoles: Record<string, string>;
}

// Presents a native entry as prose, a structured call, or a plain diagnostic.
export function TranscriptEntryBody({
  entry,
  subagentRoles,
  onOpenFile,
}: TranscriptEntryBodyProps) {
  const { index: cursor, slot = 0 } = entry;
  const source = useMemo<FileSource>(() => ({ kind: 'session', cursor, slot }), [cursor, slot]);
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
    return (
      <ToolPayload
        subject={entry.subject}
        args={entry.tool_args}
        result={toolOutput(entry)}
        failed={entry.tool_state === 'failed'}
        source={source}
        onOpenFile={onOpenFile}
      />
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
        entry.kind === 'thinking' || entry.kind === 'prompt' ? (
          <pre className="sf-plain-text">
            {entry.kind === 'thinking' ? thinking(entry.result) : entry.result}
          </pre>
        ) : (
          <BoundedPayloadBlock label="Result" text={entry.result} />
        )
      ) : null}
    </div>
  );
}
