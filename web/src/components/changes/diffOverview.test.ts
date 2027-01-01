import { describe, expect, it } from 'vitest';
import {
  computeRevealScrollTop,
  computeRulerMarks,
  computeRulerThumb,
  type DiffOverviewMarker,
  formatDiffChunkLabel,
  selectNextChunkIndex,
} from './diffOverview';

/** Builds a test marker at a specific vertical span inside the diff scrollport. */
function marker(id: string, top: number, height = 40): DiffOverviewMarker {
  return {
    id,
    sectionKey: 'unstaged:working',
    chunkIndex: 0,
    kind: 'mod',
    top,
    height,
    label: `Modified line ${top}`,
  };
}

describe('diffOverview', () => {
  // Formats single-line, multi-line, and sectioned descriptions containing section, kind, and line bounds.
  it('formats chunk descriptions with optional section prefix and line span', () => {
    // Act & Assert
    const single = formatDiffChunkLabel('add', 14, 14);
    expect(single).toContain('Added');
    expect(single).toContain('14');

    const multi = formatDiffChunkLabel('del', 103, 107);
    expect(multi).toContain('Deleted');
    expect(multi).toContain('103');
    expect(multi).toContain('107');

    const sectioned = formatDiffChunkLabel('mod', 53, 55, 'Staged');
    expect(sectioned).toContain('Staged');
    expect(sectioned).toContain('Modified');
    expect(sectioned).toContain('53');
    expect(sectioned).toContain('55');
  });

  // Steps sequentially with wrap-around when the active chunk is visible, and re-centers a single chunk.
  it('wraps around sequentially when active chunk is visible and handles empty or single-chunk diffs', () => {
    // Arrange three distributed chunks with a 400px viewport.
    const markers = [marker('a', 100), marker('b', 800), marker('c', 1600)];

    // Act & Assert: empty list returns -1.
    expect(selectNextChunkIndex([], -1, { scrollTop: 0, clientHeight: 400 }, 1)).toBe(-1);

    // Act & Assert: single chunk always returns index 0 even when scrolled away.
    const first = markers[0];
    if (!first) throw new Error('Expected leading marker');
    expect(selectNextChunkIndex([first], 0, { scrollTop: 1200, clientHeight: 400 }, 1)).toBe(0);
    expect(selectNextChunkIndex([first], 0, { scrollTop: 1200, clientHeight: 400 }, -1)).toBe(0);

    // Act & Assert: active chunk visible steps to neighbor and wraps at both ends.
    expect(selectNextChunkIndex(markers, 0, { scrollTop: 0, clientHeight: 400 }, 1)).toBe(1);
    expect(selectNextChunkIndex(markers, 0, { scrollTop: 0, clientHeight: 400 }, -1)).toBe(2);
    expect(selectNextChunkIndex(markers, 2, { scrollTop: 1450, clientHeight: 400 }, 1)).toBe(0);
  });

  // Steps relative to the current scroll viewport when the previously active chunk is off-screen or deleted.
  it('steps from the current viewport position when the previously active chunk is off-screen or absent', () => {
    // Arrange four chunks at 100, 600, 1200, 1900 with the user scrolled near 1000 (viewport 1000..1400, eye line ~1160).
    const markers = [marker('c0', 100), marker('c1', 600), marker('c2', 1200), marker('c3', 1900)];
    const scrolledMid = { scrollTop: 1000, clientHeight: 400 };

    // Act & Assert: Next steps forward to c2 instead of reverting to c1 after stale active c0 or absent active (-1).
    expect(selectNextChunkIndex(markers, 0, scrolledMid, 1)).toBe(2);
    expect(selectNextChunkIndex(markers, -1, scrolledMid, 1)).toBe(2);
    // Act & Assert: Previous steps backward to c1.
    expect(selectNextChunkIndex(markers, 0, scrolledMid, -1)).toBe(1);
    // Act & Assert: scrolled past the last chunk wraps Next to first chunk.
    expect(selectNextChunkIndex(markers, 0, { scrollTop: 2100, clientHeight: 400 }, 1)).toBe(0);
    // Act & Assert: scrolled above all chunks wraps Previous to last chunk.
    expect(selectNextChunkIndex(markers, 3, { scrollTop: 0, clientHeight: 80 }, -1)).toBe(3);
  });

  // Centers fitting chunks and aligns oversized chunks from their top clear of sticky section headings.
  it('positions fitting chunks centered and oversized chunks from their top below sticky headings', () => {
    // Arrange & Act: fitting 100px chunk inside 400px viewport with no sticky header.
    expect(computeRevealScrollTop(1200, 100, 4000, 400, 0)).toBe(1050);

    // Arrange & Act: oversized 900px deletion inside 400px viewport with 26px sticky section heading.
    expect(computeRevealScrollTop(1200, 900, 4000, 400, 26)).toBe(1158);

    // Arrange & Act: chunk near top or bottom clamps within [0, maxScroll].
    expect(computeRevealScrollTop(20, 60, 4000, 400, 0)).toBe(0);
    expect(computeRevealScrollTop(3950, 50, 4000, 400, 0)).toBe(3600);
  });

  // Computes scrollbar overflow, minimum thumb height, and proportional marker clamping.
  it('computes overview thumb geometry and legible clamped marker rectangles', () => {
    // Arrange & Act: non-overflowing document hides the ruler.
    expect(computeRulerThumb(0, 380, 400, 400).overflows).toBe(false);

    // Arrange & Act: very long document clamps thumb to 24px minimum and maps bottom scroll cleanly.
    const bottomThumb = computeRulerThumb(9600, 10000, 400, 500);
    expect(bottomThumb.overflows).toBe(true);
    expect(bottomThumb.height).toBe(24);
    expect(bottomThumb.progress).toBe(1);
    expect(bottomThumb.top).toBe(476);

    // Arrange & Act: tiny 1-line edit at the very bottom gets 3px minimum and stays within track bounds.
    const marks = computeRulerMarks(
      [marker('tiny', 9980, 20), marker('mid', 5000, 400)],
      10000,
      500,
    );
    const [tinyMark, midMark] = marks;
    if (!tinyMark || !midMark) throw new Error('Expected two positioned marks');
    expect(tinyMark.height).toBe(3);
    expect(tinyMark.top + tinyMark.height).toBeLessThanOrEqual(500);
    expect(midMark.top).toBeCloseTo(250, 1);
    expect(midMark.height).toBeCloseTo(20, 1);
  });

  it('projects unequal split ranges independently while retaining one navigation target', () => {
    // Arrange
    const change: DiffOverviewMarker = {
      ...marker('change', 100, 400),
      kind: 'mod',
      splitRanges: [
        { kind: 'del', top: 100, bottom: 500 },
        { kind: 'add', top: 100, bottom: 150 },
      ],
    };

    // Act
    const marks = computeRulerMarks([change], 1000, 200);

    // Assert
    expect(marks).toMatchObject([
      { marker: change, kind: 'del', top: 20, height: 80 },
      { marker: change, kind: 'add', top: 20, height: 10 },
    ]);
  });
});
