import { type RefObject, useEffectEvent, useLayoutEffect, useMemo, useRef, useState } from 'react';
import { createPortal } from 'react-dom';
import { EmbedView } from './EmbedView';
import { embedAttribute, type MarkdownEmbed } from './embeds';
import { type MarkdownOptions, renderMarkdownDocument } from './render';

// Inputs shared by Markdown preview surfaces, excluding their file navigation policy.
interface MarkdownProps extends MarkdownOptions {
  /** Original document or streamed answer. */
  text: string;
  /** Extra classes for the hosting surface. */
  className?: string;
  /** Root used by the owner for file navigation. */
  rootRef: RefObject<HTMLDivElement | null>;
  /** Optional handler for the just-sanitized Markdown DOM. */
  onContent?: (root: HTMLElement) => void;
}

// Maximum wait from the first unpublished streaming update.
const STREAM_RENDER_MS = 90;

// Retains the latest rendered document and its source metadata until a non-sliding deadline.
export function useStreamingMarkdown<T>(input: T, key: string | undefined): T {
  const [rendered, setRendered] = useState(() => ({ key, input }));
  const timer = useRef<ReturnType<typeof setTimeout>>(undefined);
  const publish = useEffectEvent(() => setRendered({ key, input }));
  if (rendered.key !== key) setRendered({ key, input });

  // Replacement and settlement bypass the throttle and discard any old deadline.
  useLayoutEffect(() => {
    if (key === undefined) return;
    return () => {
      clearTimeout(timer.current);
      timer.current = undefined;
    };
  }, [key]);
  useLayoutEffect(() => {
    if (key === undefined || timer.current !== undefined || input === rendered.input) return;
    timer.current = setTimeout(() => {
      timer.current = undefined;
      publish();
    }, STREAM_RENDER_MS);
  }, [key, input, rendered.input]);

  return key !== undefined && key === rendered.key ? rendered.input : input;
}

// An authenticated slot with a host that survives ordinary Markdown updates.
interface Slot {
  /** Index issued by the Markdown renderer. */
  index: number;
  /** Portal host in the sanitized Markdown DOM. */
  node: Element;
}

// Keeps streaming code blocks mounted in place while resetting async embeds on source changes.
function embedKey(embed: MarkdownEmbed) {
  return 'code' in embed ? 'code' : JSON.stringify(embed);
}

// Renders sanitized prose and mounts engine output only in authenticated slots.
export function Markdown({
  text,
  className,
  rootRef,
  onContent,
  fileLinks,
  allowAppRoutes,
  registeredBase,
}: MarkdownProps) {
  const { html, embeds } = useMemo(
    () => renderMarkdownDocument(text, { fileLinks, allowAppRoutes, registeredBase }),
    [text, fileLinks, allowAppRoutes, registeredBase],
  );
  const [slots, setSlots] = useState<Slot[]>([]);
  const previous = useRef<Slot[]>([]);
  const bind = useEffectEvent((root: HTMLElement) => onContent?.(root));
  useLayoutEffect(() => {
    const root = rootRef.current;
    if (!root) return;
    root.innerHTML = html;
    bind(root);
    const old = new Map(previous.current.map(({ index, node }) => [index, node]));
    const next = Array.from(root.querySelectorAll(`[${embedAttribute}]`), (candidate) => {
      const index = Number(candidate.getAttribute(embedAttribute));
      candidate.removeAttribute(embedAttribute);
      const existing = old.get(index);
      if (existing?.tagName === candidate.tagName) {
        candidate.replaceWith(existing);
        return { index, node: existing };
      }
      return { index, node: candidate };
    });
    previous.current = next;
    if (old.size || next.length) setSlots(next);
  }, [html, rootRef]);

  return (
    <div ref={rootRef} className={className ? `sf-markdown ${className}` : 'sf-markdown'}>
      {slots.map(({ index, node }) => {
        const embed = embeds[index];
        return embed
          ? createPortal(<EmbedView key={embedKey(embed)} embed={embed} />, node, String(index))
          : null;
      })}
    </div>
  );
}
