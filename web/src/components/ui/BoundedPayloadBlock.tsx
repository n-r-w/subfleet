import { type ReactNode, useId, useLayoutEffect, useRef, useState } from 'react';
import { CopyButton } from './CopyButton';
import './BoundedPayloadBlock.css';

// Preview height and its approximate line equivalent in a layout-free environment.
const previewHeight = 220;
const fallbackLines = 10;

// A labeled, copyable preview of an original payload; children may link parts of the text.
export function BoundedPayloadBlock({
  text,
  label,
  children,
  error,
  argument,
}: {
  text: string;
  label?: string;
  children?: ReactNode;
  error?: boolean;
  /** Marks the label and text as the two parts of a canonical tool argument. */
  argument?: boolean;
}) {
  const [expanded, setExpanded] = useState(false);
  const [overflow, setOverflow] = useState(false);
  const content = useRef<HTMLDivElement>(null);
  const id = useId();
  const lines = text.split('\n').length;
  useLayoutEffect(() => {
    const inner = content.current;
    if (!inner) return;
    const measure = () => {
      const height = inner.scrollHeight || inner.getBoundingClientRect().height;
      setOverflow(height ? height > previewHeight : text.split('\n').length > fallbackLines);
    };
    measure();
    // While fully open the collapse control stays visible regardless of wrapping.
    if (expanded) return;
    const observer = new ResizeObserver(measure);
    observer.observe(inner);
    return () => observer.disconnect();
  }, [text, expanded]);
  return (
    <section className="sf-payload" data-error={error || undefined}>
      <div className="sf-payload-head">
        <span data-arg-key={argument ? '' : undefined}>{label}</span>
        <CopyButton text={text} payload />
      </div>
      <div className="sf-payload-viewport" data-bounded={!expanded}>
        <div className="sf-payload-scroll" id={id} tabIndex={overflow && !expanded ? 0 : undefined}>
          <div ref={content} className="sf-payload-content">
            <pre data-arg-value={argument ? '' : undefined}>{children ?? text}</pre>
          </div>
        </div>
        {overflow && !expanded && <div className="sf-payload-fade" />}
      </div>
      {(overflow || expanded) && (
        <button
          type="button"
          className="sf-payload-toggle"
          aria-controls={id}
          aria-expanded={expanded}
          onClick={() => setExpanded(!expanded)}
        >
          {expanded ? 'Show less' : lines > 1 ? `Show all (${lines} lines)` : 'Show all'}
        </button>
      )}
    </section>
  );
}
