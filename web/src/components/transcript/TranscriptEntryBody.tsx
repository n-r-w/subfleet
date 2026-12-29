import { Tag } from 'antd';
import { memo, useLayoutEffect, useMemo, useRef } from 'react';
import { buildFileContentUrl, buildFileViewerRoute } from '../../api/client';
import type { TranscriptEntry } from '../../api/types';
import { Markdown, useStreamingMarkdown } from '../../markdown/Markdown';
import type { FileSource, OpenFile } from '../../state/sourceFiles';
import { toolOutput } from '../../utils/format';

import {
  handleFileLinkClick,
  parseFileViewerRoute,
  renderTextWithFileLinks,
} from '../fileviewer/linkText';
import { BoundedPayloadBlock } from '../ui/BoundedPayloadBlock';
import { isSuccessfulBackgroundTool } from './backgroundTool';
import { SubagentCallBody } from './SubagentCallBody';
import { ToolPayload } from './ToolPayload';
import { WorkflowCallBody } from './WorkflowCallBody';
import { WorkflowEventBody } from './WorkflowEventBody';

// Fallback for denied, missing or undecodable answer images.
const IMAGE_UNAVAILABLE = 'Image unavailable';

// Keep the original label as plain text, including inside an existing link.
function showImageFallback(image: HTMLImageElement) {
  const fallback = document.createElement('span');
  fallback.className = 'sf-image-unavailable';
  fallback.textContent = image.alt ? `${IMAGE_UNAVAILABLE}: ${image.alt}` : IMAGE_UNAVAILABLE;
  image.replaceWith(fallback);
}

// Only confirmed local images get viewer links. Explicit Markdown links retain their destination.
function bindAnswerImages(root: HTMLElement, links: TranscriptEntry['file_links']) {
  const images = root.querySelectorAll('img');
  if (!images.length) return;
  const files = new Map(links?.map((link) => [buildFileContentUrl(link.token, false), link]));
  for (const image of images) {
    const src = image.getAttribute('src');
    if (!src) {
      showImageFallback(image);
      continue;
    }
    image.addEventListener('error', () => showImageFallback(image), { once: true });
    const file = files.get(src);
    if (!file || image.closest('a')) continue;
    const anchor = document.createElement('a');
    anchor.href = buildFileViewerRoute(file.token, file.line_start, file.line_end);
    anchor.className = 'sf-file-link';
    if (!image.alt) image.alt = file.raw_target;
    image.replaceWith(anchor);
    anchor.append(image);
  }
}

// Renders sanitized Markdown and keeps file navigation bound to its source row.
export const Answer = memo(function Answer({
  text: sourceText,
  links: sourceLinks,
  source: sourceRow,
  onOpenFile,
  streamingKey,
}: {
  /** Identity of the unsettled answer at the live tail. */
  streamingKey?: string;
  /** Exact answer source, independent of the currently displayed version. */
  text: string;
  /** Grants issued for the supplied text. */
  links: TranscriptEntry['file_links'];
  /** Source identity used to resolve viewer grants. */
  source: FileSource;
  /** Current file viewer callback. */
  onOpenFile?: OpenFile;
}) {
  const input = useMemo(
    () => ({ text: sourceText, links: sourceLinks, source: sourceRow }),
    [sourceText, sourceLinks, sourceRow],
  );
  const { text, links, source } = useStreamingMarkdown(input, streamingKey);
  const markdownRef = useRef<HTMLDivElement>(null);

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

  return (
    <Markdown
      text={text}
      fileLinks={links}
      allowAppRoutes={false}
      rootRef={markdownRef}
      onContent={(root) => bindAnswerImages(root, links)}
    />
  );
});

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
        showEmptyResult={isSuccessfulBackgroundTool(entry.tool_background, entry.tool_state)}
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
          {entry.kind === 'prompt' || entry.kind === 'thinking'
            ? renderTextWithFileLinks(entry.text, entry.file_links, source, onOpenFile)
            : entry.text}
        </pre>
      ) : null}
      {entry.detail && entry.detail !== entry.text ? (
        <pre className="sf-plain-text">{entry.detail}</pre>
      ) : null}
      {entry.result ? (
        entry.kind === 'thinking' || entry.kind === 'prompt' ? (
          <pre className="sf-plain-text">{entry.result}</pre>
        ) : (
          <BoundedPayloadBlock label="Result" text={entry.result} />
        )
      ) : null}
    </div>
  );
}
