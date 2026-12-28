/** Popup surfaces that take precedence over their host's Escape navigation. */
const escapePopups =
  '[role="dialog"], [role="menu"], [role="listbox"], .ant-popover:not(.ant-popover-hidden), .ant-dropdown:not(.ant-dropdown-hidden)';

/** Leaves Escape to the open popup rather than dismissing its host. */
export function hasVisibleOverlayPopup() {
  return Array.from(document.querySelectorAll(escapePopups)).some(
    (popup) =>
      !popup.closest('[inert], [hidden], .ant-popover-hidden, .ant-dropdown-hidden') &&
      (popup.checkVisibility?.({ visibilityProperty: true }) ?? true),
  );
}
