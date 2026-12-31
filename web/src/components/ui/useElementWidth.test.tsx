import { act, render, screen } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { isBelowWidth, useElementWidth } from './useElementWidth';

/** Harness displaying measured element width and compact threshold state, with optional delayed mount. */
function MeasuredBox({
  threshold,
  ready = true,
}: {
  /** Compactness breakpoint in pixels. */ threshold: number;
  /** Controls when the observed element mounts. */ ready?: boolean;
}) {
  const [ref, width] = useElementWidth<HTMLDivElement>();
  if (!ready) return <div>Loading</div>;
  return (
    <div ref={ref} data-testid="box" data-compact={String(isBelowWidth(width, threshold))}>
      {width}
    </div>
  );
}

afterEach(() => {
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

describe('useElementWidth', () => {
  // Border-box width updates preserve fractional cutoffs and retain the last compact width across 0px detached states.
  it('measures border-box width consistently without rounding across thresholds and retains compact width on zero', () => {
    // Arrange a controllable ResizeObserver capturing observed box options and emitting borderBoxSize.
    let notify: ((entry: Partial<ResizeObserverEntry>) => void) | undefined;
    let observedOptions: ResizeObserverOptions | undefined;
    const disconnect = vi.fn();
    vi.stubGlobal(
      'ResizeObserver',
      class {
        constructor(private callback: ResizeObserverCallback) {}
        observe(_target: Element, options?: ResizeObserverOptions) {
          observedOptions = options;
          notify = (entry) => this.callback([entry as ResizeObserverEntry], this);
        }
        unobserve() {}
        disconnect() {
          disconnect();
        }
      },
    );

    const { unmount } = render(<MeasuredBox threshold={480} />);
    const box = screen.getByTestId('box');
    // Assert border-box observation is requested and unmeasured (0px) elements remain wide by default.
    expect(observedOptions).toEqual({ box: 'border-box' });
    expect(box).toHaveTextContent('0');
    expect(box).toHaveAttribute('data-compact', 'false');

    // Act by reporting a padded element whose border-box is 485px while contentRect is 473px.
    act(() =>
      notify?.({
        borderBoxSize: [{ inlineSize: 485, blockSize: 34 } as ResizeObserverSize],
        contentRect: { width: 473 } as DOMRectReadOnly,
      }),
    );
    // Assert border-box width wins over contentRect so padding never shifts the breakpoint.
    expect(box).toHaveTextContent('485');
    expect(box).toHaveAttribute('data-compact', 'false');

    // Act by shrinking to a fractional width just below 480px.
    act(() =>
      notify?.({
        borderBoxSize: [{ inlineSize: 479.6, blockSize: 34 } as ResizeObserverSize],
        contentRect: { width: 467.6 } as DOMRectReadOnly,
      }),
    );
    // Assert fractional widths below the threshold stay compact without rounding up to 480.
    expect(box).toHaveAttribute('data-compact', 'true');

    // Act by reporting a detached 0px width while compact.
    act(() =>
      notify?.({
        borderBoxSize: [{ inlineSize: 0, blockSize: 0 } as ResizeObserverSize],
        contentRect: { width: 0 } as DOMRectReadOnly,
      }),
    );
    // Assert zero width after a valid compact measurement retains the last positive width.
    expect(box).toHaveAttribute('data-compact', 'true');

    // Act by unmounting the component.
    unmount();
    // Assert observer cleanup disconnects cleanly.
    expect(disconnect).toHaveBeenCalledOnce();
  });

  // Initial bounding rect width is captured synchronously on mount before ResizeObserver fires.
  it('reads non-zero initial width from getBoundingClientRect on mount', () => {
    // Arrange a mounted element reporting a narrow bounding width immediately.
    vi.spyOn(HTMLElement.prototype, 'getBoundingClientRect').mockReturnValue(
      new DOMRect(0, 0, 340, 34),
    );

    // Act by mounting the measured box.
    render(<MeasuredBox threshold={480} />);

    // Assert compact activates on the first pass without waiting for ResizeObserver.
    expect(screen.getByTestId('box')).toHaveTextContent('340');
    expect(screen.getByTestId('box')).toHaveAttribute('data-compact', 'true');
  });

  // Elements that mount after an initial loading state still attach width observation cleanly.
  it('measures width when the observed element mounts after an initial loading render', () => {
    // Arrange a narrow bounding width reported when the observed element mounts.
    vi.spyOn(HTMLElement.prototype, 'getBoundingClientRect').mockReturnValue(
      new DOMRect(0, 0, 360, 40),
    );

    // Act by rendering loading first and then revealing the observed element.
    const { rerender } = render(<MeasuredBox threshold={520} ready={false} />);
    rerender(<MeasuredBox threshold={520} ready />);

    // Assert the newly mounted element is measured and marked compact.
    expect(screen.getByTestId('box')).toHaveTextContent('360');
    expect(screen.getByTestId('box')).toHaveAttribute('data-compact', 'true');
  });
});
