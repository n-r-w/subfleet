import { useLayoutEffect, useRef, useState } from 'react';
import { fileNameParts } from '../../utils/fileName';

/** Keeps omitted directories explicit and gives the filename ending and locator priority. */
export function PathLabel({
  path,
  before = '',
  after = '',
}: {
  /** Full display path, without quoting or a locator. */
  path: string;
  /** Opening quote, when the reference is quoted. */
  before?: string;
  /** Locator and any closing quote, which must stay visible. */
  after?: string;
}) {
  const split = path.lastIndexOf('/', path.endsWith('/') ? path.length - 2 : path.length - 1) + 1;
  const prefix = path.slice(0, split);
  const [head, tail] = fileNameParts(path.slice(split));
  const label = useRef<HTMLSpanElement>(null);
  const full = useRef<HTMLSpanElement>(null);
  const [omit, setOmit] = useState(false);

  useLayoutEffect(() => {
    const container = label.current;
    const sample = full.current;
    if (!prefix || !container || !sample) return;
    // Compare against the unabridged width so resizing can restore all directories.
    const measure = () => setOmit(sample.getBoundingClientRect().width > container.clientWidth);
    measure();
    if (typeof ResizeObserver === 'undefined') return;
    const observer = new ResizeObserver(measure);
    observer.observe(container);
    observer.observe(sample);
    return () => observer.disconnect();
  }, [prefix]);

  const abbreviatedPrefix = path.startsWith('/') ? '/…/' : '…/';
  return (
    <span ref={label} className="sf-path-label">
      {prefix && (
        <span ref={full} className="sf-path-label-measure" aria-hidden="true">
          {before}
          {path}
          {after}
        </span>
      )}
      {(before || prefix) && (
        <span className="sf-path-label-fixed">
          {before}
          {omit && prefix ? abbreviatedPrefix : prefix}
        </span>
      )}
      <span className="sf-file-name-parts">
        <span className="sf-file-name-head">{head}</span>
        <span className="sf-file-name-tail">
          <bdi>{tail}</bdi>
        </span>
      </span>
      {after && <span className="sf-path-label-fixed">{after}</span>}
    </span>
  );
}
