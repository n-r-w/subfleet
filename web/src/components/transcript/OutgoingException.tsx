import { createContext, use, useEffect, useRef, useState } from 'react';
import type { Activity, ImagePart } from '../../api/types';
import { formatFullDateTime, formatTime } from '../../utils/time';
import outgoingStyles from '../composer/Outgoing.module.css';

/** A durable delivery issue independent of reply failure. */
type MessageException = NonNullable<NonNullable<Activity['outgoing']>['exception']>;

/** Exception visibility and draft recovery supplied by the open chat. */
export const OutgoingRecovery = createContext<{
  /** Restore from the authoritative parts of this row. */
  restore?: (
    text: string,
    parts: readonly ImagePart[],
    uncertain: boolean,
    signal: AbortSignal,
  ) => Promise<boolean>;
  /** Acknowledge a target only once the exception metadata is visible. */
  seen?: (id: string, group?: string) => void;
}>({});

/** Warns before resending a message whose delivery could not be confirmed. */
export const duplicateWorkWarning =
  'This message may have reached the assistant. Sending it again could duplicate work.';

/** Action that copies the original into the local draft. */
const restoreDraftLabel = 'Restore draft';

/** Status labels for durable message-specific exceptions. */
export const exceptionLabel: Record<MessageException['status'], string> = {
  not_delivered: 'Not delivered',
  canceled: 'Canceled',
  uncertain: 'Delivery uncertain',
};

/** Acceptance metadata omits the clock for old rows with no recorded time. */
export function AcceptanceTime({ at }: { at?: string }) {
  return at ? (
    <time className={outgoingStyles.outgoingTime} dateTime={at} title={formatFullDateTime(at)}>
      {formatTime(at)}
    </time>
  ) : null;
}

/** Reveals details or restores the original body without sending it. */
export function OutgoingException({
  id,
  group,
  text,
  parts,
  exception,
  at,
}: {
  /** Stable row identity for visibility tracking. */
  id: string;
  /** Shared attempt identity when several ordinary rows have the same outcome. */
  group?: string;
  /** Saved body text to restore. */
  text: string;
  /** Server-side attachments to restore, in their original order. */
  parts: readonly ImagePart[];
  /** Durable delivery classification and diagnostic. */
  exception: MessageException;
  /** Original server acceptance time, if known. */
  at?: string;
}) {
  const { restore, seen } = use(OutgoingRecovery);
  const [detail, setDetail] = useState(false);
  const [error, setError] = useState<string>();
  const active = useRef<AbortController>(undefined);
  const target = useRef<HTMLDivElement>(null);
  const uncertain = exception.status === 'uncertain';
  useEffect(() => {
    if (!seen || !target.current || typeof IntersectionObserver === 'undefined') return;
    const observer = new IntersectionObserver((entries) => {
      if (entries.some((entry) => entry.isIntersecting && entry.intersectionRatio > 0))
        seen(id, group);
    });
    observer.observe(target.current);
    return () => observer.disconnect();
  }, [id, group, seen]);
  useEffect(() => () => active.current?.abort(), []);
  async function recover() {
    if (!restore || active.current) return;
    setError(undefined);
    const controller = new AbortController();
    active.current = controller;
    try {
      await restore(text, parts, uncertain, controller.signal);
    } catch (cause) {
      if (!controller.signal.aborted)
        setError(cause instanceof Error ? cause.message : String(cause));
    } finally {
      active.current = undefined;
    }
  }
  return (
    <div ref={target} className={outgoingStyles.outgoingException}>
      <div className="sf-message-status">
        <button
          type="button"
          className="sf-pill"
          data-state={exception.status === 'uncertain' ? 'uncertain' : 'failed'}
          aria-expanded={detail}
          onClick={() => setDetail(!detail)}
        >
          {exceptionLabel[exception.status]}
        </button>
        {restore && (
          <button
            type="button"
            className={outgoingStyles.outgoingLink}
            onClick={() => void recover()}
          >
            {restoreDraftLabel}
          </button>
        )}
        <AcceptanceTime at={at} />
      </div>
      {detail && <pre className="sf-plain-text">{exception.diagnostic}</pre>}
      {uncertain && detail && <div role="status">{duplicateWorkWarning}</div>}
      {error && <div role="alert">{error}</div>}
    </div>
  );
}
