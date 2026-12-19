import { Tag } from 'antd';
import { useEffect, useLayoutEffect, useMemo, useRef } from 'react';
import type { TranscriptEntry } from '../api/types';
import { renderSafeMarkdown } from '../markdown/render';
import { CopyButton } from './CopyButton';
import {
  handleFileLinkClick,
  type OpenFile,
  parseFileViewerRoute,
  renderTextWithFileLinks,
} from './fileviewer/linkText';
import { SubagentCallBody } from './SubagentCallBody';
import { WorkflowEventBody } from './WorkflowEventBody';

export function Answer({
  text,
  links,
  index,
  onOpenFile,
}: {
  text: string;
  links: TranscriptEntry['file_links'];
  index: number;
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
          { ...target, sourceRef: { entryIndex: index, rawTarget: link.raw_target } },
          onOpenFile,
        );
    };
    root.addEventListener('click', handleClick);
    return () => root.removeEventListener('click', handleClick);
  }, [index, links, onOpenFile]);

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
  if (entry.kind === 'answer') {
    return (
      <div className="sf-entry-body">
        {entry.text && (
          <Answer
            text={entry.text}
            links={entry.file_links}
            index={entry.index}
            onOpenFile={onOpenFile}
          />
        )}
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
  const showCopy = entry.kind !== 'prompt' && Boolean(copySource);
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
