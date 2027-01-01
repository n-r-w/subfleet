import { useCallback, useEffect, useRef, useState } from 'react';

/** Selector targeting the currently selected tab inside the tablist container. */
const ACTIVE_TAB_SELECTOR = '[role="tab"][aria-selected="true"]';
/** Minimum horizontal pixel delta treated as visible overflow to absorb subpixel rounding. */
const OVERFLOW_EPSILON_PX = 1;

/** Related project views with keyboard navigation, active-tab auto-scroll, and overflow state cues. */
export function ProjectTabs<Key extends string>({
  label,
  tabs,
  active,
  onSelect,
  disabled,
  dirty,
  checkoutCount,
  idPrefix = 'sf-project',
}: {
  /** Accessible name of the tab group. */
  label: string;
  /** Ordered views sharing this dialog. */
  tabs: readonly { key: Key; label: string }[];
  /** Currently visible panel. */
  active: Key;
  /** Switches to the requested panel. */
  onSelect: (key: Key) => void;
  /** Prevents leaving the form during submission. */
  disabled?: boolean;
  /** Tabs holding unsaved edits. */ dirty?: ReadonlySet<string>;
  /** Available checkout choices. */ checkoutCount?: number;
  /** Prefix for tab and tabpanel IDs so peer dialogs remain distinct. */
  idPrefix?: string;
}) {
  const listRef = useRef<HTMLDivElement>(null);
  const [overflow, setOverflow] = useState({ left: false, right: false });
  const tabKeysSignature = tabs.map((item) => item.key).join('\0');

  const scrollActiveIntoView = useCallback(() => {
    const activeTab = listRef.current?.querySelector<HTMLElement>(ACTIVE_TAB_SELECTOR);
    if (typeof activeTab?.scrollIntoView === 'function') {
      activeTab.scrollIntoView({ inline: 'nearest', block: 'nearest' });
    }
  }, []);

  const updateOverflow = useCallback(() => {
    const el = listRef.current;
    if (!el) return;
    const left = el.scrollLeft > OVERFLOW_EPSILON_PX;
    const right = el.scrollLeft + el.clientWidth < el.scrollWidth - OVERFLOW_EPSILON_PX;
    setOverflow((previous) =>
      previous.left === left && previous.right === right ? previous : { left, right },
    );
  }, []);

  // Keep the selected tab visible and overflow indicators synchronized on mount, tab change, or tab-list changes.
  useEffect(() => {
    void active;
    void tabKeysSignature;
    scrollActiveIntoView();
    updateOverflow();
  }, [active, tabKeysSignature, scrollActiveIntoView, updateOverflow]);

  // Re-evaluate active-tab visibility and overflow fades whenever the tab strip container resizes.
  useEffect(() => {
    const el = listRef.current;
    if (!el) return;
    const handleResize = () => {
      scrollActiveIntoView();
      updateOverflow();
    };
    if (typeof ResizeObserver !== 'undefined') {
      const observer = new ResizeObserver(handleResize);
      observer.observe(el);
      return () => observer.disconnect();
    }
    window.addEventListener('resize', handleResize);
    return () => window.removeEventListener('resize', handleResize);
  }, [scrollActiveIntoView, updateOverflow]);

  return (
    <div
      ref={listRef}
      role="tablist"
      aria-label={label}
      className="sf-project-tabs"
      data-overflow-left={overflow.left ? 'true' : undefined}
      data-overflow-right={overflow.right ? 'true' : undefined}
      onScroll={updateOverflow}
    >
      {tabs.map(({ key, label: text }, index) => (
        <button
          key={key}
          type="button"
          role="tab"
          id={`${idPrefix}-${key}-tab`}
          aria-label={text}
          aria-description={dirty?.has(key) ? 'Unsaved changes' : undefined}
          aria-controls={`${idPrefix}-${key}-panel`}
          aria-selected={active === key}
          tabIndex={active === key ? 0 : -1}
          disabled={disabled}
          onClick={() => onSelect(key)}
          onKeyDown={(event) => {
            if (!['ArrowLeft', 'ArrowRight', 'Home', 'End'].includes(event.key)) return;
            event.preventDefault();
            const nextIndex =
              event.key === 'Home'
                ? 0
                : event.key === 'End'
                  ? tabs.length - 1
                  : (index + (event.key === 'ArrowLeft' ? -1 : 1) + tabs.length) % tabs.length;
            const next = tabs[nextIndex]?.key;
            if (!next) return;
            onSelect(next);
            event.currentTarget.parentElement?.querySelectorAll('button')[nextIndex]?.focus();
          }}
        >
          {text}
          {key === 'worktrees' && checkoutCount && checkoutCount > 1 ? (
            <span aria-hidden className="sf-pill">
              {checkoutCount}
            </span>
          ) : null}
          {dirty?.has(key) && <span className="sf-project-dot" aria-hidden="true" />}
        </button>
      ))}
    </div>
  );
}
