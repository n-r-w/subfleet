import { expect, it } from 'vitest';
import { pickerLayout } from './pickerLayout';

// Small result sets fit below the anchor even in the lower half.
it('keeps content width and opens below when possible', () => {
  expect(pickerLayout(850, 500, 630, 150, 1000, 800)).toMatchObject({
    width: 630,
    left: 362,
    above: false,
    top: 506,
  });
  expect(pickerLayout(0, 0, 200, 100, 1000, 800).width).toBe(480);
});
// A short landscape viewport needs both selectable rows and visible source context.
it('lets the reference picker cover its anchor when neither side fits', () => {
  const layout = pickerLayout(50, 215, 900, 700, 720, 430, true);
  expect(layout.maxHeight).toBeGreaterThanOrEqual(340);
  expect(layout.top).toBeGreaterThanOrEqual(8);
  expect(layout.top + layout.maxHeight).toBeLessThanOrEqual(422);
});
// Long lists use the larger side without reaching the viewport edges.
it('bounds large results by the available space', () => {
  expect(pickerLayout(20, 740, 1200, 900, 1440, 800)).toMatchObject({
    above: true,
    width: 900,
    maxHeight: 480,
  });
  expect(pickerLayout(20, 390, 1200, 900, 1000, 800)).toMatchObject({
    above: false,
    width: 800,
    maxHeight: 396,
  });
  expect(pickerLayout(360, 780, 200, 100, 390, 800)).toMatchObject({
    width: 374,
    left: 8,
    above: true,
  });
});
