import { useEffect } from 'react';
import { useLocation, useNavigate } from 'react-router';
import { grantParameter } from '../../state/diffRoute';
import { useNavigationHistory } from '../../state/NavigationHistoryContext';
import { hasVisibleOverlayPopup } from './overlayPopup';
import { HistoryButtons, ViewHeader } from './ViewHeader';

/** Standalone tabs share chronological arrows but dismiss only the current drill stack. */
export function useStandaloneNavigation() {
  const history = useNavigationHistory();
  const navigate = useNavigate();
  const { pathname, search } = useLocation();
  const anchors = history.getLiveStandaloneAnchors();

  // A directly opened grant has a comparison in its URL, not a preceding browser visit.
  function showComparison(replace: boolean) {
    const params = new URLSearchParams(search);
    params.delete(grantParameter);
    void navigate(
      { pathname, search: params.toString() },
      {
        replace,
        state: replace ? history.buildSemanticReplaceState() : history.buildPushState(),
      },
    );
  }
  function close() {
    const live = history.getLiveStandaloneAnchors();
    if (live.closePopOffset !== null) void navigate(-live.closePopOffset);
    else if (live.coldGrantClose) showComparison(false);
  }
  const back =
    history.controls.back ?? (anchors.coldGrantStrip ? () => showComparison(true) : undefined);
  return {
    historyButtons: <HistoryButtons back={back} forward={history.controls.forward} />,
    onClose: anchors.closePopOffset !== null || anchors.coldGrantClose ? close : undefined,
    onEscape: anchors.canEscape ? back : undefined,
  };
}

/** Dismiss an open drawer even from its filter; otherwise leave editor keystrokes alone. */
export function useStandaloneEscape(onEscape?: () => void, dismissOverlay?: () => void) {
  useEffect(() => {
    const dismiss = dismissOverlay ?? onEscape;
    if (!dismiss) return;
    const handleEscape = (event: KeyboardEvent) => {
      if (
        event.key !== 'Escape' ||
        event.defaultPrevented ||
        event.isComposing ||
        hasVisibleOverlayPopup()
      )
        return;
      if (
        !dismissOverlay &&
        event.target instanceof HTMLElement &&
        (event.target.isContentEditable ||
          event.target.closest(
            'input,textarea,select,[contenteditable="true"],[contenteditable=""]',
          ))
      )
        return;
      event.preventDefault();
      dismiss();
    };
    window.addEventListener('keydown', handleEscape);
    return () => window.removeEventListener('keydown', handleEscape);
  }, [dismissOverlay, onEscape]);
}

/** Keep the standalone navigation usable while the route chunk loads or fails. */
export function StandaloneHeader() {
  const { historyButtons, onClose } = useStandaloneNavigation();
  return (
    <ViewHeader className="sf-viewer-header" historyButtons={historyButtons} onClose={onClose} />
  );
}
