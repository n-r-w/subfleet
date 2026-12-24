import type { Action, TranscriptEntry } from '../../api/types';

// Builds an action-only history row, without a corresponding native transcript entry.
export function waitHistoryRow(action: Action) {
  return {
    cursor: action.invoked,
    slot: 0,
    action,
    seq: 1,
    prompt_number: 1,
    created_at: action.invoked_at,
    kind: 'call_invoked',
  };
}

// Build a transcript entry with stable ordering and optional overrides.
export function makeEntry(
  index: number,
  overrides: Partial<TranscriptEntry> = {},
): TranscriptEntry {
  return {
    index,
    kind: 'prompt',
    hidden: false,
    turn_number: 1,
    created_at: '2026-12-17T08:00:00Z',
    status: 'info',
    text: `Prompt body ${index}`,
    ...overrides,
  };
}

// Supply scrollbar geometry that jsdom cannot measure.
export function mockScrollMetrics(
  el: HTMLElement,
  metrics: { scrollHeight: number; clientHeight: number; scrollTop: number },
): void {
  Object.defineProperty(el, 'scrollHeight', {
    configurable: true,
    value: metrics.scrollHeight,
  });
  Object.defineProperty(el, 'clientHeight', {
    configurable: true,
    value: metrics.clientHeight,
  });
  let currentScrollTop = metrics.scrollTop;
  Object.defineProperty(el, 'scrollTop', {
    configurable: true,
    get: () => currentScrollTop,
    set: (next: number) => {
      currentScrollTop = next;
    },
  });
}
