import '@testing-library/jest-dom/vitest';
import { cleanup, configure } from '@testing-library/react';
import { afterEach, vi } from 'vitest';

/** Accommodate cold lazy-chunk imports and heavy CodeMirror/AntD mounts under constrained CI runners. */
const ASYNC_UTIL_TIMEOUT_MS = 5000;

configure({ asyncUtilTimeout: ASYNC_UTIL_TIMEOUT_MS });

Element.prototype.scrollIntoView ??= vi.fn();
Element.prototype.scrollBy ??= vi.fn();
if (typeof Range !== 'undefined') {
  Range.prototype.getClientRects ??= vi.fn(() => [] as unknown as DOMRectList);
  Range.prototype.getBoundingClientRect ??= vi.fn(() => new DOMRect());
}

afterEach(() => {
  cleanup();
});

if (typeof window !== 'undefined' && typeof window.matchMedia !== 'function') {
  Object.defineProperty(window, 'matchMedia', {
    writable: true,
    value: vi.fn().mockImplementation((query: string) => ({
      matches: false,
      media: query,
      onchange: null,
      addListener: vi.fn(),
      removeListener: vi.fn(),
      addEventListener: vi.fn(),
      removeEventListener: vi.fn(),
      dispatchEvent: vi.fn(),
    })),
  });
}

if (typeof window !== 'undefined' && typeof window.ResizeObserver !== 'function') {
  class ResizeObserverStub {
    observe(): void {
      // no-op in jsdom
    }
    unobserve(): void {
      // no-op in jsdom
    }
    disconnect(): void {
      // no-op in jsdom
    }
  }
  window.ResizeObserver = ResizeObserverStub;
}

if (typeof window !== 'undefined' && typeof window.getComputedStyle === 'function') {
  const originalGetComputedStyle = window.getComputedStyle.bind(window);
  window.getComputedStyle = (elt: Element, pseudoElt?: string | null) =>
    originalGetComputedStyle(elt, pseudoElt ? undefined : pseudoElt);
}
