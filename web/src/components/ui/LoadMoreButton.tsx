import { Button, type ButtonProps } from 'antd';
import type { ReactNode } from 'react';

/** Recovery caption shared by all manual continuation controls after a failed page read. */
const RETRY = 'Retry';

/** Appends a positive remaining count to a continuation or retry label. */
export function formatContinuationLabel(label: string, remaining?: number): string {
  return remaining && remaining > 0 ? `${label} (${remaining})` : label;
}

/** Crisp full-ring spinner matching Subfleet's active indicator conventions. */
const spinnerIcon = <span className="sf-spin-ring sf-load-more-spinner" aria-hidden="true" />;

/** Inputs for a manual incremental-loading or continuation retry button. */
interface LoadMoreButtonProps {
  /** Idle action label (for example, `Load more (12)` or `+3 more`). */
  children: ReactNode;
  /** Whether this control's own user-triggered fetch is in flight. */
  loading: boolean;
  /** Locks activation while a continuation or unrelated background refresh is in flight. */
  disabled?: boolean;
  /** Inline continuation failure rendered above the button, switching the caption to Retry. */
  error?: Error | null;
  /** Positive remaining count appended to the Retry label when `error` is present. */
  remaining?: number;
  /** Ant Design visual button variant. */
  type?: ButtonProps['type'];
  /** Stretches the button across a narrow sidebar or column row when true. */
  block?: boolean;
  /** Starts or retries the continuation read when unlocked. */
  onLoad: () => void;
}

/** Renders a spatially stable continuation control with optional inline error recovery. */
export function LoadMoreButton({
  children,
  loading,
  disabled,
  error,
  remaining,
  type,
  block,
  onLoad,
}: LoadMoreButtonProps) {
  const locked = Boolean(disabled || loading);
  const inlineLink = type === 'text';
  const classes = [
    inlineLink ? 'sf-inline-action' : undefined,
    'sf-load-more',
    'sf-stable-loading',
    loading ? 'sf-load-more-loading' : undefined,
  ]
    .filter(Boolean)
    .join(' ');
  return (
    <>
      {error && (
        <div role="alert" className="sf-continuation-error">
          {error.message}
        </div>
      )}
      <Button
        size="small"
        type={type}
        block={block}
        icon={loading ? spinnerIcon : undefined}
        iconPlacement={inlineLink && !block ? 'end' : 'start'}
        className={classes}
        disabled={locked}
        aria-busy={loading || undefined}
        onClick={() => {
          if (!locked) onLoad();
        }}
      >
        {error ? formatContinuationLabel(RETRY, remaining) : children}
      </Button>
    </>
  );
}
