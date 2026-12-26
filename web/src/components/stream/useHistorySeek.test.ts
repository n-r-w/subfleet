import { act, renderHook } from '@testing-library/react';
import { expect, it, vi } from 'vitest';
import type { HistoryTarget } from './historyCoordinates';
import { useHistorySeek } from './useHistorySeek';

// A measured interior destination leaves the sought passage clear of the top jump button.
it('leaves visible context above the fractional position of an interior landing', async () => {
  // Arrange measured content offset from the viewport, with an interior seek in that row.
  const viewport = document.createElement('div');
  viewport.innerHTML = '<div data-testid="virtuoso-item-list"><div data-index="0"></div></div>';
  document.body.append(viewport);
  try {
    const row = viewport.querySelector('[data-index="0"]') as HTMLElement;
    viewport.scrollTop = 100;
    vi.spyOn(viewport, 'getBoundingClientRect').mockReturnValue(new DOMRect(0, 100, 400, 500));
    vi.spyOn(row, 'getBoundingClientRect').mockReturnValue(new DOMRect(0, 220, 400, 100));
    const seek = vi.fn(async () => true);
    const { result, rerender } = renderHook(
      ({ target }: { target?: HistoryTarget }) =>
        useHistorySeek(target, seek, [{ start: 5, end: 6 }], 0, vi.fn(), vi.fn()),
      { initialProps: {} },
    );
    await act(async () => {
      await result.current.seek?.(5.5);
    });

    // Act when the winning row has been measured by the virtual list.
    rerender({ target: { index: 5, version: 1 } });
    result.current.place(viewport);

    // Assert the requested point is below the floating button, still inside the visible cut.
    const targetY = 220 + 50 - 100 - (viewport.scrollTop - 100);
    expect(targetY).toBeGreaterThan(42);
    expect(targetY).toBeLessThan(80);
  } finally {
    viewport.remove();
  }
});
