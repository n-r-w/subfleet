import { CopyOutlined } from '@ant-design/icons';
import { Button, Tag } from 'antd';
import { useEffect, useMemo, useRef, useState } from 'react';
import type { TranscriptEntry } from '../api/types';
import { renderSafeMarkdown } from '../markdown/render';
import { SubagentCallBody } from './SubagentCallBody';
import { WorkflowEventBody } from './WorkflowEventBody';

export interface TranscriptEntryBodyProps {
  entry: TranscriptEntry;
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

export function TranscriptEntryBody({ entry, subagentRoles }: TranscriptEntryBodyProps) {
  const sanitizedMarkdown = useMemo(() => {
    if (entry.kind !== 'answer') {
      return '';
    }
    return renderSafeMarkdown(entry.text ?? '');
  }, [entry.kind, entry.text]);

  if (entry.kind === 'answer') {
    const showCopy = canUseClipboard() && Boolean(entry.text);
    return (
      <div className="sf-entry-body">
        {showCopy ? (
          <div className="sf-entry-body-actions">
            <CopyButton text={entry.text ?? ''} />
          </div>
        ) : null}
        {entry.text ? (
          <div
            className="sf-markdown"
            // biome-ignore lint/security/noDangerouslySetInnerHtml: HTML is strictly sanitized via DOMPurify in renderSafeMarkdown.
            dangerouslySetInnerHTML={{ __html: sanitizedMarkdown }}
          />
        ) : null}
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
                return entry.tool_args.map((arg) => {
                  const occurrence = seenKeys.get(arg.key) ?? 0;
                  seenKeys.set(arg.key, occurrence + 1);
                  const rowKey = occurrence === 0 ? arg.key : `${arg.key}#${occurrence}`;
                  return (
                    <div key={rowKey} className="sf-arg-row">
                      <dt>
                        <code>{arg.key}</code>
                      </dt>
                      <dd>
                        <pre className="sf-code-block">{arg.value}</pre>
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
      {entry.text ? <pre className="sf-plain-text">{entry.text}</pre> : null}
      {entry.detail && entry.detail !== entry.text ? (
        <pre className="sf-plain-text">{entry.detail}</pre>
      ) : null}
      {entry.result ? <pre className="sf-code-block">{entry.result}</pre> : null}
    </div>
  );
}
