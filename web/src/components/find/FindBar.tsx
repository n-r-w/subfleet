import { SearchOutlined } from '@ant-design/icons';
import {
  type ReactNode,
  type RefObject,
  useCallback,
  useLayoutEffect,
  useRef,
  useState,
} from 'react';
import { useDelayedValue } from '../../state/useDelayedValue';
import { IconButton } from '../ui/ViewHeader';
import './FindBar.css';

/** Delay and minimum hold timings preventing flicker on fast asynchronous searches. */
const FIND_INDICATOR_DELAY_MS = 200;
const FIND_INDICATOR_HOLD_MS = 300;

/** Static accessible labels shared by every floating find bar. */
const findBarLabels = {
  previous: 'Previous match',
  next: 'Next match',
  close: 'Close find',
  searching: 'Searching',
  minCharsGuidance: (minChars: number) => `Enter at least ${minChars} characters to search`,
  minCharsShort: (minChars: number) => `min ${minChars}`,
};

/** Shared selection, wrap-around stepping, and one-shot auto-reveal cursor for local find adapters. */
export function useLocalFindCursor({
  revealKey,
  ready,
  total,
}: {
  /** Key identifying the current query/mode search whose first match should auto-reveal once ready. */
  revealKey: string;
  /** True once the scan matching revealKey has committed. */
  ready: boolean;
  /** Total number of matches in the current scan. */
  total: number;
}): {
  /** Clamped zero-based active index, or -1 when total === 0. */
  activeIndex: number;
  /** Monotonic reveal counter incremented on first-hit auto-reveal and explicit stepping. */
  revealNonce: number;
  /** Steps backward (-1) or forward (1) across matches with wrap-around. */
  step: (delta: -1 | 1) => void;
} {
  const [activeIndex, setActiveIndex] = useState(-1);
  const [revealNonce, setRevealNonce] = useState(0);

  const prevRevealKeyRef = useRef('');
  const pendingRevealKeyRef = useRef<string | null>(revealKey || null);
  if (prevRevealKeyRef.current !== revealKey) {
    prevRevealKeyRef.current = revealKey;
    pendingRevealKeyRef.current = revealKey || null;
  }

  const clampedIndex = total === 0 ? -1 : activeIndex < 0 ? 0 : Math.min(activeIndex, total - 1);

  useLayoutEffect(() => {
    if (!revealKey) {
      pendingRevealKeyRef.current = null;
      if (activeIndex !== -1) setActiveIndex(-1);
      return;
    }
    if (!ready) return;
    if (pendingRevealKeyRef.current === revealKey) {
      pendingRevealKeyRef.current = null;
      setActiveIndex(total > 0 ? 0 : -1);
      if (total > 0) setRevealNonce((value) => value + 1);
      return;
    }
    if (clampedIndex !== activeIndex) {
      setActiveIndex(clampedIndex);
    }
  }, [revealKey, ready, total, activeIndex, clampedIndex]);

  const step = useCallback(
    (delta: -1 | 1) => {
      if (total === 0) return;
      const base = Math.max(clampedIndex, 0);
      setActiveIndex((base + delta + total) % total);
      setRevealNonce((value) => value + 1);
    },
    [total, clampedIndex],
  );

  return { activeIndex: clampedIndex, revealNonce, step };
}

/** Props for the canonical floating in-view find bar. */
export interface FindBarProps {
  /** Ref pointing to the query input for programmatic refocus and selection. */
  fieldRef: RefObject<HTMLInputElement | null>;
  /** Accessible landmark label identifying the searched surface. */
  ariaLabel: string;
  /** Accessible label for the search text input. */
  inputLabel: string;
  /** Placeholder text displayed when the query input is empty. */
  placeholder: string;
  /** Current query text controlled by the surface adapter. */
  query: string;
  /** Minimum character count required before evaluating matches (defaults to 1). */
  minChars?: number;
  /** Zero-based index of the active match, or -1 when none is active. */
  activeIndex: number;
  /** Total count of matching results or occurrences. */
  total: number;
  /** True while an asynchronous search request is in flight. */
  fetching?: boolean;
  /** Optional error content displayed in an inline alert anchored to the bar. */
  error?: ReactNode;
  /** Invoked when the operator edits the search query. */
  onQueryChange: (next: string) => void;
  /** Steps backward (-1) or forward (1) across matches. */
  onStep: (delta: -1 | 1) => void;
  /** Optional handler overriding Enter / Shift+Enter when debounced queries need flushing. */
  onSubmit?: (shiftKey: boolean) => void;
  /** Dismisses the floating find bar. */
  onClose: () => void;
}

/** Canonical non-modal floating find bar shared across all searchable Workbench surfaces. */
export function FindBar({
  fieldRef,
  ariaLabel,
  inputLabel,
  placeholder,
  query,
  minChars = 1,
  activeIndex,
  total,
  fetching = false,
  error,
  onQueryChange,
  onStep,
  onSubmit,
  onClose,
}: FindBarProps) {
  const effectiveLength = minChars > 1 ? Array.from(query.trim()).length : query.length;
  const hasMinQuery = effectiveLength >= minChars;
  const tooShort = minChars > 1 && effectiveLength > 0 && !hasMinQuery;

  const showSearching =
    useDelayedValue(fetching ? true : undefined, {
      showDelayMs: FIND_INDICATOR_DELAY_MS,
      minVisibleMs: FIND_INDICATOR_HOLD_MS,
      immediateHide: Boolean(error) || !hasMinQuery,
    }) ?? false;

  useLayoutEffect(() => {
    const input = fieldRef.current;
    if (!input || input.closest('[inert]')) return;
    input.focus({ preventScroll: true });
    if (input.value) input.select();
  }, [fieldRef]);

  const isZeroMatch = hasMinQuery && !fetching && !error && total === 0;
  const statusText = tooShort
    ? findBarLabels.minCharsShort(minChars)
    : `${total > 0 && activeIndex >= 0 ? activeIndex + 1 : 0} / ${total}`;
  const minGuidance = tooShort ? findBarLabels.minCharsGuidance(minChars) : undefined;

  return (
    // biome-ignore lint/a11y/useSemanticElements: keep landmark support across browsers without search element semantics.
    <div
      className="sf-findbar"
      role="search"
      aria-label={ariaLabel}
      aria-busy={fetching || undefined}
    >
      <span className="sf-find-icon" aria-hidden="true">
        {showSearching ? (
          <span className="sf-spin-ring sf-find-spinner" data-testid="find-spinner" />
        ) : (
          <SearchOutlined />
        )}
      </span>
      <input
        ref={fieldRef}
        aria-label={inputLabel}
        placeholder={placeholder}
        value={query}
        onChange={(event) => onQueryChange(event.target.value)}
        onKeyDown={(event) => {
          if (event.key === 'Enter' && !event.nativeEvent.isComposing) {
            event.preventDefault();
            if (onSubmit) {
              onSubmit(event.shiftKey);
            } else {
              onStep(event.shiftKey ? -1 : 1);
            }
          }
        }}
      />
      <span
        role="status"
        className={isZeroMatch ? 'sf-find-count is-zero' : 'sf-find-count'}
        title={minGuidance}
        aria-label={minGuidance ?? (showSearching ? findBarLabels.searching : undefined)}
      >
        {statusText}
      </span>
      <IconButton
        label={findBarLabels.previous}
        icon="‹"
        disabled={total === 0}
        onClick={() => onStep(-1)}
      />
      <IconButton
        label={findBarLabels.next}
        icon="›"
        disabled={total === 0}
        onClick={() => onStep(1)}
      />
      <IconButton label={findBarLabels.close} icon="×" onClick={onClose} />
      {error}
    </div>
  );
}
