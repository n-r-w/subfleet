/** Two related project views with keyboard navigation and a stable focus target. */
export function ProjectTabs<Key extends string>({
  label,
  tabs,
  active,
  onSelect,
  disabled,
}: {
  /** Accessible name of the tab group. */
  label: string;
  /** Ordered pair of views sharing this dialog. */
  tabs: readonly [{ key: Key; label: string }, { key: Key; label: string }];
  /** Currently visible panel. */
  active: Key;
  /** Switches to the requested panel. */
  onSelect: (key: Key) => void;
  /** Prevents leaving the form during submission. */
  disabled?: boolean;
}) {
  return (
    <div role="tablist" aria-label={label} className="sf-project-tabs">
      {tabs.map(({ key, label: text }, index) => (
        <button
          key={key}
          type="button"
          role="tab"
          id={`sf-project-${key}-tab`}
          aria-controls={`sf-project-${key}-panel`}
          aria-selected={active === key}
          tabIndex={active === key ? 0 : -1}
          disabled={disabled}
          onClick={() => onSelect(key)}
          onKeyDown={(event) => {
            if (!['ArrowLeft', 'ArrowRight', 'Home', 'End'].includes(event.key)) return;
            event.preventDefault();
            const next =
              tabs[event.key === 'Home' ? 0 : event.key === 'End' ? 1 : index === 0 ? 1 : 0].key;
            onSelect(next);
            document.getElementById(`sf-project-${next}-tab`)?.focus();
          }}
        >
          {text}
        </button>
      ))}
    </div>
  );
}
