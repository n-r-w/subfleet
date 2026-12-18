import { afterEach, describe, expect, it, vi } from 'vitest';
import { copyText } from './clipboard';

describe('HTTP clipboard fallback', () => {
  const original = Object.getOwnPropertyDescriptor(document, 'execCommand');
  afterEach(() => {
    vi.unstubAllGlobals();
    if (original) Object.defineProperty(document, 'execCommand', original);
    else Reflect.deleteProperty(document, 'execCommand');
  });

  function simulateCopy(command: () => boolean) {
    vi.stubGlobal('navigator', { clipboard: undefined });
    Object.defineProperty(document, 'execCommand', { configurable: true, value: command });
  }

  it('supplies the original plain text without relying on selection', async () => {
    // Arrange a copy event with a writable clipboard.
    const event = new Event('copy', { cancelable: true });
    const setData = vi.fn();
    Object.defineProperty(event, 'clipboardData', { value: { setData } });
    simulateCopy(() => !document.dispatchEvent(event));

    // Act without a focused text field.
    await copyText('**source**\nтекст');

    // Assert the browser will use the supplied text instead of its selection.
    expect(setData).toHaveBeenCalledExactlyOnceWith('text/plain', '**source**\nтекст');
    expect(event.defaultPrevented).toBe(true);
  });

  it('rejects a successful command without a copy event and leaves later copies alone', async () => {
    // Arrange a browser reporting success without accepting a payload.
    simulateCopy(() => true);

    // Act and assert no false confirmation or stale handler on the next copy.
    await expect(copyText('old')).rejects.toThrow();
    const later = new Event('copy', { cancelable: true });
    Object.defineProperty(later, 'clipboardData', { value: { setData: vi.fn() } });
    expect(document.dispatchEvent(later)).toBe(true);
  });
});
