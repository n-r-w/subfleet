import { vi } from 'vitest';

/** Stubs getBoundingClientRect width for elements with a given class without disturbing portals. */
export function stubElementWidth(className: string, width: number, height = 40) {
  const originalRect = HTMLElement.prototype.getBoundingClientRect;
  return vi.spyOn(HTMLElement.prototype, 'getBoundingClientRect').mockImplementation(function (
    this: HTMLElement,
  ) {
    if (this.classList.contains(className)) return new DOMRect(0, 0, width, height);
    return originalRect.call(this);
  });
}
