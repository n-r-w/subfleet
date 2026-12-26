import { act, renderHook } from '@testing-library/react';
import { expect, it, vi } from 'vitest';
import type { HistoryTarget } from './historyCoordinates';
import { useHistorySeek } from './useHistorySeek';

// Short and near-start landings expose the opening; deep landings retain the fractional passage.
it.each([
  { height: 100, fraction: 0.8, clearOpening: true },
  { height: 800, fraction: 0.04, clearOpening: true },
  { height: 800, fraction: 0.5, clearOpening: false },
])(
  'clears the requested passage in a $height px row at fraction $fraction',
  async ({ height, fraction, clearOpening }) => {
    // Arrange measured content offset from the viewport, with an interior seek in that row.
    const viewport = document.createElement('div');
    viewport.innerHTML = '<div data-testid="virtuoso-item-list"><div data-index="0"></div></div>';
    document.body.append(viewport);
    try {
      const row = viewport.querySelector('[data-index="0"]') as HTMLElement;
      viewport.scrollTop = 100;
      vi.spyOn(viewport, 'getBoundingClientRect').mockReturnValue(new DOMRect(0, 100, 400, 500));
      Object.defineProperty(viewport, 'clientHeight', { value: 500 });
      vi.spyOn(row, 'getBoundingClientRect').mockReturnValue(new DOMRect(0, 220, 400, height));
      const seek = vi.fn(async () => true);
      const { result, rerender } = renderHook(
        ({ target }: { target?: HistoryTarget }) =>
          useHistorySeek(target, seek, [{ start: 5, end: 6 }], 0, vi.fn(), vi.fn()),
        { initialProps: {} },
      );
      await act(async () => {
        await result.current.seek?.(5 + fraction);
      });

      // Act when the winning row has been measured by the virtual list.
      rerender({ target: { index: 5, version: 1 } });
      result.current.place(viewport);

      // Assert the opening or the deep target clears the button and the target remains in view.
      const rowY = 220 - 100 - (viewport.scrollTop - 100);
      const targetY = rowY + fraction * height;
      if (clearOpening) expect(rowY).toBeGreaterThan(42);
      else expect(targetY).toBeLessThan(80);
      expect(targetY).toBeGreaterThan(42);
      expect(targetY).toBeLessThan(viewport.clientHeight);
    } finally {
      viewport.remove();
    }
  },
);
