import { act, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, expect, it, vi } from 'vitest';
import { ProjectTabs } from './ProjectTabs';

/** Sample ordered tabs mirroring settings dialogs with overflowing mobile strips. */
const BASE_TABS = [
  { key: 'general', label: 'General' },
  { key: 'memory', label: 'Memory & Search' },
  { key: 'git', label: 'Git writing' },
  { key: 'titles', label: 'Chat titles' },
] as const;

/** Defines controllable horizontal scroll geometry on a tablist DOM element. */
function setScrollMetrics(
  element: HTMLElement,
  metrics: { clientWidth: number; scrollWidth: number; scrollLeft: number },
) {
  Object.defineProperty(element, 'clientWidth', {
    configurable: true,
    value: metrics.clientWidth,
  });
  Object.defineProperty(element, 'scrollWidth', {
    configurable: true,
    value: metrics.scrollWidth,
  });
  Object.defineProperty(element, 'scrollLeft', {
    configurable: true,
    writable: true,
    value: metrics.scrollLeft,
  });
}

/** Original HTMLElement.prototype.scrollIntoView descriptor saved for test isolation. */
const ORIGINAL_SCROLL_INTO_VIEW = Object.getOwnPropertyDescriptor(
  HTMLElement.prototype,
  'scrollIntoView',
);

afterEach(() => {
  if (ORIGINAL_SCROLL_INTO_VIEW) {
    Object.defineProperty(HTMLElement.prototype, 'scrollIntoView', ORIGINAL_SCROLL_INTO_VIEW);
  } else {
    delete (HTMLElement.prototype as { scrollIntoView?: unknown }).scrollIntoView;
  }
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});

// Active tab scrolls into view on mount, selection change, tab-list change, and ResizeObserver or window resize.
it('scrolls the active tab into view on mount, tab change, tab-list change, and resize', () => {
  // Arrange a controllable ResizeObserver stub and a scrollIntoView spy capturing both receiver and arguments.
  let resizeCallback: ResizeObserverCallback | undefined;
  const disconnect = vi.fn();
  class MockResizeObserver {
    constructor(cb: ResizeObserverCallback) {
      resizeCallback = cb;
    }
    observe = vi.fn();
    unobserve = vi.fn();
    disconnect = disconnect;
  }
  vi.stubGlobal('ResizeObserver', MockResizeObserver);

  const scrolledTargets: HTMLElement[] = [];
  const scrollSpy = vi.fn(function (this: HTMLElement, _options?: ScrollIntoViewOptions) {
    scrolledTargets.push(this);
  });
  Object.defineProperty(HTMLElement.prototype, 'scrollIntoView', {
    configurable: true,
    writable: true,
    value: scrollSpy,
  });

  // Act by mounting with Chat titles selected.
  const { rerender, unmount } = render(
    <ProjectTabs label="Settings sections" tabs={BASE_TABS} active="titles" onSelect={vi.fn()} />,
  );

  // Assert mount scrolls the selected Chat titles tab with nearest alignment.
  expect(scrollSpy).toHaveBeenCalledTimes(1);
  expect(scrollSpy).toHaveBeenLastCalledWith({ inline: 'nearest', block: 'nearest' });
  expect(scrolledTargets.at(-1)).toBe(screen.getByRole('tab', { name: 'Chat titles' }));

  // Act by changing active tab to General.
  rerender(
    <ProjectTabs label="Settings sections" tabs={BASE_TABS} active="general" onSelect={vi.fn()} />,
  );
  expect(scrollSpy).toHaveBeenCalledTimes(2);
  expect(scrolledTargets.at(-1)).toBe(screen.getByRole('tab', { name: 'General' }));

  // Act by changing the tab list while keeping active unchanged.
  rerender(
    <ProjectTabs
      label="Settings sections"
      tabs={[...BASE_TABS, { key: 'extra', label: 'Extra' }]}
      active="general"
      onSelect={vi.fn()}
    />,
  );
  expect(scrollSpy).toHaveBeenCalledTimes(3);
  expect(scrolledTargets.at(-1)).toBe(screen.getByRole('tab', { name: 'General' }));

  // Act by firing ResizeObserver callback.
  act(() => {
    resizeCallback?.([], {} as ResizeObserver);
  });
  expect(scrollSpy).toHaveBeenCalledTimes(4);
  expect(scrolledTargets.at(-1)).toBe(screen.getByRole('tab', { name: 'General' }));
  unmount();
  expect(disconnect).toHaveBeenCalledOnce();

  // Arrange fallback environment without ResizeObserver.
  vi.stubGlobal('ResizeObserver', undefined);
  scrollSpy.mockClear();
  scrolledTargets.length = 0;
  render(
    <ProjectTabs label="Settings sections" tabs={BASE_TABS} active="titles" onSelect={vi.fn()} />,
  );
  expect(scrollSpy).toHaveBeenCalledTimes(1);
  expect(scrolledTargets.at(-1)).toBe(screen.getByRole('tab', { name: 'Chat titles' }));

  // Act by triggering window resize fallback.
  act(() => {
    window.dispatchEvent(new Event('resize'));
  });
  expect(scrollSpy).toHaveBeenCalledTimes(2);
  expect(scrolledTargets.at(-1)).toBe(screen.getByRole('tab', { name: 'Chat titles' }));
});

// Horizontal overflow attributes update on mount, scroll, and resize to drive edge fade styling.
it('updates data-overflow-left and data-overflow-right on scroll and resize', () => {
  // Arrange a controllable ResizeObserver stub to drive resize re-measurements.
  let resizeCallback: ResizeObserverCallback | undefined;
  class MockResizeObserver {
    constructor(cb: ResizeObserverCallback) {
      resizeCallback = cb;
    }
    observe = vi.fn();
    unobserve = vi.fn();
    disconnect = vi.fn();
  }
  vi.stubGlobal('ResizeObserver', MockResizeObserver);

  render(
    <ProjectTabs label="Settings sections" tabs={BASE_TABS} active="general" onSelect={vi.fn()} />,
  );
  const tablist = screen.getByRole('tablist', { name: 'Settings sections' });

  // Act by simulating right-only overflow after resize.
  setScrollMetrics(tablist, { clientWidth: 300, scrollWidth: 480, scrollLeft: 0 });
  act(() => {
    resizeCallback?.([], {} as ResizeObserver);
  });

  // Assert only right overflow is marked.
  expect(tablist).not.toHaveAttribute('data-overflow-left');
  expect(tablist).toHaveAttribute('data-overflow-right', 'true');

  // Act by scrolling to the middle so both edges overflow.
  tablist.scrollLeft = 80;
  fireEvent.scroll(tablist);

  // Assert both left and right overflow flags are active.
  expect(tablist).toHaveAttribute('data-overflow-left', 'true');
  expect(tablist).toHaveAttribute('data-overflow-right', 'true');

  // Act by scrolling all the way to the right end.
  tablist.scrollLeft = 180;
  fireEvent.scroll(tablist);

  // Assert only left overflow remains active.
  expect(tablist).toHaveAttribute('data-overflow-left', 'true');
  expect(tablist).not.toHaveAttribute('data-overflow-right');

  // Act by widening the container so all tabs fit.
  setScrollMetrics(tablist, { clientWidth: 500, scrollWidth: 480, scrollLeft: 0 });
  act(() => {
    resizeCallback?.([], {} as ResizeObserver);
  });

  // Assert neither overflow flag is present when content fits.
  expect(tablist).not.toHaveAttribute('data-overflow-left');
  expect(tablist).not.toHaveAttribute('data-overflow-right');
});
