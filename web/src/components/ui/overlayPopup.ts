/** Popup surfaces that take precedence over their host's Escape navigation. */
const escapePopups =
  '[role="dialog"], [role="menu"], [role="listbox"], .ant-select-dropdown:not(.ant-select-dropdown-hidden), .ant-popover:not(.ant-popover-hidden), .ant-dropdown:not(.ant-dropdown-hidden)';

/** Ancestor selectors marking hidden or inert overlay containers. */
const hiddenOverlayAncestor =
  '[inert], [hidden], .ant-popover-hidden, .ant-dropdown-hidden, .ant-select-dropdown-hidden';

/** Reports whether an element is visible in both live browsers and jsdom. */
function isPopupVisible(popup: Element): boolean {
  if (popup.checkVisibility) return popup.checkVisibility({ visibilityProperty: true });
  for (let cur: Element | null = popup; cur; cur = cur.parentElement) {
    if (cur instanceof HTMLElement && cur.style.display === 'none') return false;
  }
  return true;
}

/** Leaves Escape to the open popup rather than dismissing its host, optionally ignoring the host's own surfaces. */
export function hasVisibleOverlayPopup(ignoreClosest?: string) {
  return Array.from(document.querySelectorAll(escapePopups)).some((popup) => {
    if (ignoreClosest && popup.closest(ignoreClosest)) return false;
    return !popup.closest(hiddenOverlayAncestor) && isPopupVisible(popup);
  });
}
