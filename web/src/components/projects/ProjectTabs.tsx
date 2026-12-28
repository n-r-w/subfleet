/** Related project views with keyboard navigation and a stable focus target. */
export function ProjectTabs<Key extends string>({
  label,
  tabs,
  active,
  onSelect,
  disabled,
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
  /** Prefix for tab and tabpanel IDs so peer dialogs remain distinct. */
  idPrefix?: string;
}) {
  return (
    <div role="tablist" aria-label={label} className="sf-project-tabs">
      {tabs.map(({ key, label: text }, index) => (
        <button
          key={key}
          type="button"
          role="tab"
          id={`${idPrefix}-${key}-tab`}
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
        </button>
      ))}
    </div>
  );
}
