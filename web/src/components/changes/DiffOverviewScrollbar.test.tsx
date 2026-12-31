import { act, fireEvent, render, screen } from '@testing-library/react';
import { createRef } from 'react';
import { describe, expect, it, vi } from 'vitest';
import {
  DiffOverviewScrollbar,
  type DiffOverviewSnapshot,
  type DiffOverviewStore,
} from './DiffOverviewScrollbar';
import type { DiffOverviewMarker } from './diffOverview';

/** Creates an external store with deterministic snapshot updates for component tests. */
function createTestStore(initial: DiffOverviewSnapshot) {
  let snapshot = initial;
  const listeners = new Set<() => void>();
  const store: DiffOverviewStore = {
    subscribe: (listener) => {
      listeners.add(listener);
      return () => listeners.delete(listener);
    },
    getSnapshot: () => snapshot,
  };
  const update = (next: DiffOverviewSnapshot) => {
    snapshot = next;
    for (const listener of listeners) listener();
  };
  return { store, update };
}

/** Builds a scrollable mock host element with explicit box dimensions. */
function createScroller(scrollHeight: number, clientHeight: number, scrollTop = 0) {
  const el = document.createElement('div');
  Object.defineProperty(el, 'scrollHeight', { value: scrollHeight, configurable: true });
  Object.defineProperty(el, 'clientHeight', { value: clientHeight, configurable: true });
  el.scrollTop = scrollTop;
  return el;
}

/** Builds a DOMRect mock for deterministic hit-testing geometry. */
function rect(top: number, height: number, width = 14, left = 0): DOMRect {
  return {
    top,
    bottom: top + height,
    left,
    right: left + width,
    width,
    height,
    x: left,
    y: top,
    toJSON: () => {},
  };
}

const sampleMarkers: DiffOverviewMarker[] = [
  {
    id: 'staged:0',
    sectionKey: 'staged',
    chunkIndex: 0,
    kind: 'add',
    top: 200,
    height: 80,
    label: 'Staged · Added · lines 10–13',
  },
  {
    id: 'unstaged:0',
    sectionKey: 'unstaged',
    chunkIndex: 0,
    kind: 'mod',
    top: 1400,
    height: 120,
    label: 'Unstaged · Modified · lines 40–44',
  },
];

describe('DiffOverviewScrollbar', () => {
  // Omits the overview rail when content fits vertically without scrolling.
  it('hides itself when the diff scrollport does not overflow vertically', () => {
    // Arrange a non-overflowing snapshot.
    const { store } = createTestStore({
      markers: sampleMarkers,
      sectionBreaks: [],
      markerScrollHeight: 380,
      scrollHeight: 380,
      clientHeight: 400,
      scrollTop: 0,
    });
    const scrollerRef = createRef<HTMLDivElement>();
    scrollerRef.current = createScroller(380, 400);

    // Act
    render(
      <DiffOverviewScrollbar
        store={store}
        scrollerRef={scrollerRef}
        controlsId="diff-sections"
        onSelectMarker={vi.fn()}
      />,
    );

    // Assert
    expect(screen.queryByRole('scrollbar', { name: 'Diff overview scrollbar' })).toBeNull();
  });

  // Renders markers, section dividers, marker click jump, blank track seek, and keyboard scrolling.
  it('renders markers and handles marker clicks, blank track seeks, and keyboard navigation', () => {
    // Arrange an overflowing multi-section snapshot with a 400px track.
    const { store, update } = createTestStore({
      markers: sampleMarkers,
      sectionBreaks: [1000],
      markerScrollHeight: 2000,
      scrollHeight: 2000,
      clientHeight: 400,
      scrollTop: 0,
    });
    const scroller = createScroller(2000, 400, 0);
    const scrollerRef = createRef<HTMLDivElement>();
    scrollerRef.current = scroller;
    const onSelectMarker = vi.fn();

    const { container } = render(
      <DiffOverviewScrollbar
        store={store}
        scrollerRef={scrollerRef}
        controlsId="diff-sections"
        onSelectMarker={onSelectMarker}
      />,
    );

    const rail = screen.getByRole('scrollbar', { name: 'Diff overview scrollbar' });
    vi.spyOn(rail, 'getBoundingClientRect').mockReturnValue(rect(0, 400));

    // Assert markers and section separator render with semantic kinds.
    const marks = screen.getAllByTestId('diff-ruler-mark');
    const [firstMark, secondMark] = marks;
    if (!firstMark || !secondMark) throw new Error('Expected two rendered markers');
    expect(firstMark).toHaveAttribute('data-kind', 'add');
    expect(secondMark).toHaveAttribute('data-kind', 'mod');
    expect(container.querySelectorAll('.sf-diff-ruler-section-sep')).toHaveLength(1);

    // Act: click directly on the second marker (projected at 1400/2000 * 400 = 280px).
    fireEvent.pointerDown(secondMark, { button: 0, clientY: 285, pointerId: 1 });
    expect(onSelectMarker).toHaveBeenCalledWith(sampleMarkers[1]);

    // Act: click blank track space at midpoint (clientY = 200 -> ratio 0.5 -> center 1000 -> scrollTop 800).
    onSelectMarker.mockClear();
    fireEvent.pointerDown(rail, { button: 0, clientY: 200, pointerId: 2 });
    expect(onSelectMarker).not.toHaveBeenCalled();
    expect(scroller.scrollTop).toBe(800);

    // Act: press Home and End keys on the scrollbar.
    fireEvent.keyDown(rail, { key: 'End' });
    expect(scroller.scrollTop).toBe(1600);
    fireEvent.keyDown(rail, { key: 'Home' });
    expect(scroller.scrollTop).toBe(0);

    // Act: update snapshot scrollTop and verify aria-valuenow reflects progress.
    act(() => {
      update({
        markers: sampleMarkers,
        sectionBreaks: [1000],
        markerScrollHeight: 2000,
        scrollHeight: 2400,
        clientHeight: 400,
        scrollTop: 800,
      });
    });
    // Assert a refined scroll estimate moves the thumb but not the marker's hit target.
    fireEvent.pointerDown(rail, { button: 0, clientY: 285, pointerId: 3 });
    expect(onSelectMarker).toHaveBeenCalledWith(sampleMarkers[1]);
    expect(rail).toHaveAttribute('aria-valuenow', '40');
  });

  // Distinguishes a tap on a marker overlapping the thumb from a drag started at the exact same point.
  it('selects an overlapped marker on tap through the thumb but scrubs without selecting on drag or cancel', () => {
    // Arrange a marker at y=40..56 underneath the thumb at y=0..80.
    const { store } = createTestStore({
      markers: sampleMarkers,
      sectionBreaks: [],
      markerScrollHeight: 2000,
      scrollHeight: 2000,
      clientHeight: 400,
      scrollTop: 0,
    });
    const scroller = createScroller(2000, 400, 0);
    const scrollerRef = createRef<HTMLDivElement>();
    scrollerRef.current = scroller;
    const onSelectMarker = vi.fn();

    render(
      <DiffOverviewScrollbar
        store={store}
        scrollerRef={scrollerRef}
        controlsId="diff-sections"
        onSelectMarker={onSelectMarker}
      />,
    );

    const rail = screen.getByRole('scrollbar', { name: 'Diff overview scrollbar' });
    const thumb = screen.getByTestId('diff-ruler-thumb');
    const [firstMark] = screen.getAllByTestId('diff-ruler-mark');
    if (!firstMark) throw new Error('Expected first marker');
    rail.setPointerCapture = vi.fn();
    rail.releasePointerCapture = vi.fn();
    vi.spyOn(rail, 'getBoundingClientRect').mockReturnValue(rect(0, 400));
    vi.spyOn(thumb, 'getBoundingClientRect').mockReturnValue(rect(0, 80));

    // Act: hover over the marker (projected at y=40..56) through the thumb -> shows tooltip and hovered state.
    fireEvent.pointerMove(thumb, { clientY: 48, pointerId: 1 });
    expect(firstMark).toHaveAttribute('data-hovered', 'true');
    expect(screen.getByText(sampleMarkers[0]?.label ?? '')).toBeVisible();

    // Act: tap at y=48 over the thumb without moving -> selects the underlying marker without scrolling.
    fireEvent.pointerDown(thumb, { button: 0, clientY: 48, pointerId: 2 });
    fireEvent.pointerUp(rail, { clientY: 48, pointerId: 2 });
    expect(onSelectMarker).toHaveBeenCalledWith(sampleMarkers[0]);
    expect(scroller.scrollTop).toBe(0);

    // Act: drag from the same point y=48 -> y=208 (half of 320px travel -> scrollTop 800) and release.
    onSelectMarker.mockClear();
    fireEvent.pointerDown(thumb, { button: 0, clientY: 48, pointerId: 3 });
    fireEvent.pointerMove(rail, { clientY: 208, pointerId: 3 });
    expect(rail).toHaveAttribute('data-dragging', 'true');
    expect(scroller.scrollTop).toBe(800);
    fireEvent.pointerUp(rail, { clientY: 208, pointerId: 3 });
    expect(onSelectMarker).not.toHaveBeenCalled();

    // Act: press at y=48 and cancel -> neither jumps nor leaves drag active.
    fireEvent.pointerDown(thumb, { button: 0, clientY: 48, pointerId: 4 });
    fireEvent.pointerCancel(rail, { pointerId: 4 });
    expect(onSelectMarker).not.toHaveBeenCalled();
    expect(rail).not.toHaveAttribute('data-dragging');
  });

  // Prefers a direct geometric hit on the second of two adjacent markers over the first marker's hit slop.
  it('prefers direct containment on the second nearby marker over the first marker tolerance', () => {
    // Arrange two closely spaced markers at y=10..13 and y=14..17 underneath an 80px thumb.
    const adjacentMarkers: DiffOverviewMarker[] = [
      {
        id: 'm:0',
        sectionKey: 'unstaged',
        chunkIndex: 0,
        kind: 'mod',
        top: 50,
        height: 15,
        label: 'Modified · line 11',
      },
      {
        id: 'm:1',
        sectionKey: 'unstaged',
        chunkIndex: 1,
        kind: 'mod',
        top: 70,
        height: 15,
        label: 'Modified · line 14',
      },
    ];
    const { store } = createTestStore({
      markers: adjacentMarkers,
      sectionBreaks: [],
      markerScrollHeight: 2000,
      scrollHeight: 2000,
      clientHeight: 400,
      scrollTop: 0,
    });
    const scroller = createScroller(2000, 400, 0);
    const scrollerRef = createRef<HTMLDivElement>();
    scrollerRef.current = scroller;
    const onSelectMarker = vi.fn();

    render(
      <DiffOverviewScrollbar
        store={store}
        scrollerRef={scrollerRef}
        controlsId="diff-sections"
        onSelectMarker={onSelectMarker}
      />,
    );

    const rail = screen.getByRole('scrollbar', { name: 'Diff overview scrollbar' });
    const thumb = screen.getByTestId('diff-ruler-thumb');
    const [firstMark, secondMark] = screen.getAllByTestId('diff-ruler-mark');
    if (!firstMark || !secondMark) throw new Error('Expected two adjacent markers');
    rail.setPointerCapture = vi.fn();
    vi.spyOn(rail, 'getBoundingClientRect').mockReturnValue(rect(0, 400));
    vi.spyOn(thumb, 'getBoundingClientRect').mockReturnValue(rect(0, 80));

    // Act: hover and tap at y=15.5 (inside secondMark projected at 14..17, within 3px of firstMark at 10..13).
    fireEvent.pointerMove(thumb, { clientY: 15.5, pointerId: 10 });
    expect(secondMark).toHaveAttribute('data-hovered', 'true');
    expect(firstMark).not.toHaveAttribute('data-hovered');

    fireEvent.pointerDown(thumb, { button: 0, clientY: 15.5, pointerId: 11 });
    fireEvent.pointerUp(rail, { clientY: 15.5, pointerId: 11 });

    // Assert the second marker was selected rather than the earlier nearby marker.
    expect(onSelectMarker).toHaveBeenCalledWith(adjacentMarkers[1]);
  });

  // Cancels an active thumb drag on Escape even when keyboard focus remains outside the scrollbar rail.
  it('cancels an active thumb drag on Escape from outside focus and stops parent Escape handlers', () => {
    // Arrange focus on an unrelated button outside the scrollbar.
    const { store } = createTestStore({
      markers: sampleMarkers,
      sectionBreaks: [],
      markerScrollHeight: 2000,
      scrollHeight: 2000,
      clientHeight: 400,
      scrollTop: 0,
    });
    const scroller = createScroller(2000, 400, 0);
    const scrollerRef = createRef<HTMLDivElement>();
    scrollerRef.current = scroller;
    const parentEscape = vi.fn();
    window.addEventListener('keydown', parentEscape);

    try {
      render(
        <div>
          <button type="button">Outside focus</button>
          <DiffOverviewScrollbar
            store={store}
            scrollerRef={scrollerRef}
            controlsId="diff-sections"
            onSelectMarker={vi.fn()}
          />
        </div>,
      );

      const outsideBtn = screen.getByRole('button', { name: 'Outside focus' });
      outsideBtn.focus();
      const rail = screen.getByRole('scrollbar', { name: 'Diff overview scrollbar' });
      const thumb = screen.getByTestId('diff-ruler-thumb');
      rail.setPointerCapture = vi.fn();
      const releaseCapture = vi.fn();
      rail.releasePointerCapture = releaseCapture;
      vi.spyOn(rail, 'getBoundingClientRect').mockReturnValue(rect(0, 400));
      vi.spyOn(thumb, 'getBoundingClientRect').mockReturnValue(rect(0, 80));

      // Act: start dragging while focus remains on the outside button, then press Escape on document.activeElement.
      fireEvent.pointerDown(thumb, { button: 0, clientY: 20, pointerId: 7 });
      fireEvent.pointerMove(rail, { clientY: 180, pointerId: 7 });
      expect(rail).toHaveAttribute('data-dragging', 'true');
      expect(scroller.scrollTop).toBe(800);

      fireEvent.keyDown(outsideBtn, { key: 'Escape' });

      // Assert drag cancelled, capture released, parent Escape did not run, and further moves do not scroll.
      expect(rail).not.toHaveAttribute('data-dragging');
      expect(releaseCapture).toHaveBeenCalledWith(7);
      expect(parentEscape).not.toHaveBeenCalled();

      fireEvent.pointerMove(rail, { clientY: 300, pointerId: 7 });
      expect(scroller.scrollTop).toBe(800);

      // Assert normal Escape reaches parent handlers again after drag ended.
      fireEvent.keyDown(outsideBtn, { key: 'Escape' });
      expect(parentEscape).toHaveBeenCalledOnce();
    } finally {
      window.removeEventListener('keydown', parentEscape);
    }
  });
});
