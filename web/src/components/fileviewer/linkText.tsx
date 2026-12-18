import type { ReactNode } from 'react';
import { buildFileViewerRoute } from '../../api/client';
import type { TranscriptFileLink } from '../../api/types';

export interface FileTarget {
  token: string;
  lineStart?: number;
  lineEnd?: number;
}

export interface FileRequest extends FileTarget {
  sourceRef: { entryIndex: number; rawTarget: string; toolArgIndex?: number };
}

export type OpenFile = (request: FileRequest) => void;

export function parseFileViewerRoute(href: string): FileTarget | undefined {
  const match = /^\/files\/([^/#?]+)(?:#L([1-9]\d*)(?:-L([1-9]\d*))?)?$/.exec(href);
  if (!match?.[1]) return;
  try {
    return {
      token: decodeURIComponent(match[1]),
      lineStart: match[2] ? Number(match[2]) : undefined,
      lineEnd: match[3] ? Number(match[3]) : undefined,
    };
  } catch {
    return;
  }
}

export function isPlainClick(event: MouseEvent) {
  return (
    !event.defaultPrevented &&
    event.button === 0 &&
    !event.ctrlKey &&
    !event.metaKey &&
    !event.shiftKey &&
    !event.altKey
  );
}

export function handleFileLinkClick(
  event: MouseEvent,
  request: FileRequest,
  onOpenFile?: OpenFile,
) {
  if (!onOpenFile || !isPlainClick(event)) return;
  event.preventDefault();
  onOpenFile(request);
}

export function renderTextWithFileLinks(
  text: string,
  links: TranscriptFileLink[] | undefined,
  entryIndex: number,
  onOpenFile?: OpenFile,
  toolArg?: { index: number; key: string },
): ReactNode {
  if (!links?.length) return text;
  const nodes: ReactNode[] = [];
  let cursor = 0;
  function append(link: TranscriptFileLink, start: number, length: number) {
    const { token, line_start: lineStart, line_end: lineEnd, raw_target: rawTarget } = link;
    const sourceRef = { entryIndex, rawTarget, toolArgIndex: toolArg?.index };
    nodes.push(
      text.slice(cursor, start),
      <a
        key={start}
        href={buildFileViewerRoute(token, lineStart, lineEnd)}
        className="sf-file-link"
        onClick={(event) =>
          handleFileLinkClick(
            event.nativeEvent,
            { token, lineStart, lineEnd, sourceRef },
            onOpenFile,
          )
        }
      >
        {text.slice(start, start + length)}
      </a>,
    );
    cursor = start + length;
  }

  if (!toolArg) {
    // Consume the entire URI first, including any ungranted suffix, just as the daemon does.
    const byURI = new Map(links.map((link) => [link.raw_target, link]));
    for (const match of text.matchAll(/(?<![A-Za-z0-9+.-])file:\/\/[^\s\u0085<>'"`)\]]+/gi)) {
      const uri = match[0].replace(/[.,;!?:]+$/, '');
      const link = byURI.get(uri);
      if (link) append(link, match.index, uri.length);
    }
  } else {
    const trimmed = text.trim();
    const scalar = links.find((link) => link.raw_target === trimmed);
    if (scalar) append(scalar, text.indexOf(trimmed), trimmed.length);
    else if (trimmed.startsWith('[') || trimmed.startsWith('{')) {
      const values = new Map(links.map((link) => [JSON.stringify(link.raw_target), link]));
      const changes = toolArg.key.toLowerCase().replace(/[-_]/g, '') === 'changes';
      // Consume complete quoted tokens so escaped quotes cannot become keys or value boundaries.
      let pathValueAt: number | undefined;
      for (const match of text.matchAll(/("(?:[^"\\]|\\.)*")(\s*:\s*)?/g)) {
        const value = match[1];
        if (match[2]) {
          pathValueAt = value === '"path"' ? match.index + match[0].length : undefined;
          continue;
        }
        const link = value && values.get(value);
        if (link && (!changes || match.index === pathValueAt))
          append(link, match.index + 1, value.length - 2);
      }
    }
  }
  nodes.push(text.slice(cursor));
  return nodes;
}
