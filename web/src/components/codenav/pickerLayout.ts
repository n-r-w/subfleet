/** Fit the location picker beside its editor anchor, retaining its unfiltered dimensions for placement. */
export function pickerLayout(
  x: number,
  y: number,
  width: number,
  height: number,
  viewportWidth: number,
  viewportHeight: number,
  withContext = false,
) {
  const margin = 8;
  const gap = 6;
  const fittedWidth =
    viewportWidth < 600
      ? viewportWidth - 2 * margin
      : Math.min(900, viewportWidth * 0.8, Math.max(480, width));
  const left = Math.max(margin, Math.min(x, viewportWidth - margin - fittedWidth));
  const anchor = Math.max(0, Math.min(y, viewportHeight));
  const below = viewportHeight - anchor - margin - gap;
  const availableAbove = anchor - margin - gap;
  const cap = viewportHeight * 0.6;
  const above = below < Math.min(height, cap) && availableAbove > below;
  // Keep the filter, at least one group and the preview usable in landscape.
  if (withContext && Math.min(cap, Math.max(below, availableAbove)) < 360) {
    const maxHeight = Math.min(420, viewportHeight - 2 * margin);
    return {
      width: fittedWidth,
      left,
      top: (viewportHeight - maxHeight) / 2,
      maxHeight,
      above: false,
    };
  }
  return {
    width: fittedWidth,
    left,
    top: above ? anchor - gap : anchor + gap,
    maxHeight: Math.min(cap, above ? availableAbove : below),
    above,
  };
}
