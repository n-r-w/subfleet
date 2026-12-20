import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { fireEvent, render, waitFor } from '@testing-library/react';
import { useRef, useState } from 'react';
import { type VirtuosoHandle, VirtuosoMockContext } from 'react-virtuoso';
import { expect, it, vi } from 'vitest';
import type { Activity, TaskSnapshot } from '../api/types';
import { taskState } from '../state/taskHistory';
import { detail } from '../test/shell';
import { History } from './History';

function Timeline({ setFollowing }: { setFollowing: (value: boolean) => void }) {
  const timeline: Activity[] = [
    { text: '**Short**' },
    { text: '*First*\n`second`' },
    { tool: 'read', tool_failed: true, tool_args: {}, text: 'line one\nline two' },
    { tool: 'run', tool_args: { code: 'execute' }, text: 'done' },
  ].map((chat, cursor) => ({
    created_at: new Date().toISOString(),
    cursor,
    kind: 'tool' in chat ? 'tool_result' : 'thinking',
    chat: { attempt_id: 1, item_id: String(cursor), ...chat },
  }));
  const snapshot = taskState({ ...detail, timeline } as TaskSnapshot);
  const [positions] = useState(() => new Map());
  const list = useRef<VirtuosoHandle>(null);
  const [following, update] = useState(true);
  return (
    <History
      snapshot={snapshot}
      pendingMessage={{ text: 'Pending message', images: [] }}
      onFile={vi.fn()}
      onSelect={vi.fn()}
      positions={positions}
      list={list}
      following={following}
      setFollowing={(value) => {
        update(value);
        setFollowing(value);
      }}
      hasMore={false}
      loadingOlder={false}
      loadOlder={vi.fn()}
    />
  );
}
function history() {
  const setFollowing = vi.fn();
  const view = render(
    <QueryClientProvider client={new QueryClient()}>
      <VirtuosoMockContext.Provider value={{ viewportHeight: 600, itemHeight: 50 }}>
        <Timeline setFollowing={setFollowing} />
      </VirtuosoMockContext.Provider>
    </QueryClientProvider>,
  );
  return { ...view, setFollowing };
}

// Flat thoughts reserve the same row inset as expandable activity without a false disclosure.
it('keeps peer activity columns and shows inline thoughts and useful tool context', async () => {
  // Arrange mixed siblings in one viewport.
  const { container, findByText } = history();
  // Act wait for virtual rows.
  await findByText(/Short/);
  // Assert matching outer and inner row structure, without a clickable flat marker.
  const rows = container.querySelectorAll('article > .sf-step');
  expect(rows).toHaveLength(4);
  expect(rows[0]?.querySelector('summary,.sf-chevron')).toBeNull();
  expect(rows[0]?.querySelector('strong')).toHaveTextContent('Short');
  expect(rows[1]?.querySelector('summary')).toHaveTextContent('First second');
  expect(rows[1]?.querySelector('pre em')).toHaveTextContent('First');
  expect(rows[2]?.querySelector('summary')).toHaveTextContent('read · line one line twoFailed');
  expect(rows[3]?.querySelector('summary')).toHaveTextContent(/run · .*code.*execute/);
});

// Only readers at the end should move when layout measurements change.
it('follows resize until scrolling up and resumes at Latest', async () => {
  // Arrange a measured scroller and capture its resize notifications.
  const callbacks = new Map<Element, () => void>();
  vi.stubGlobal(
    'ResizeObserver',
    class {
      constructor(private callback: ResizeObserverCallback) {}
      observe(el: Element) {
        callbacks.set(el, () => this.callback([{ target: el } as ResizeObserverEntry], this));
      }
      disconnect() {}
      unobserve() {}
    },
  );
  try {
    const { container, findByText, setFollowing } = history();
    await findByText(/Short/);
    const el = container.querySelector<HTMLElement>('.sf-timeline');
    if (!el) throw new Error('Missing timeline');
    let height = 900;
    let viewportHeight = 600;
    Object.defineProperties(el, {
      clientHeight: { get: () => viewportHeight },
      scrollHeight: { get: () => height },
    });
    await new Promise(requestAnimationFrame);
    el.scrollTop = 300;
    fireEvent.scroll(el);
    // Act grow the pending footer alone, without scrolling or resizing the viewport.
    const footer = container.querySelector('.sf-message-prompt')?.parentElement;
    if (!footer) throw new Error('Missing footer');
    Object.defineProperty(footer, 'offsetParent', { value: el });
    vi.spyOn(footer, 'getBoundingClientRect').mockReturnValue(new DOMRect(0, 0, 500, 80));
    height = 980;
    fireEvent.scroll(el);
    callbacks.get(footer)?.();
    // Assert the latest content remains visible.
    await waitFor(() => expect(el.scrollTop).toBe(380));
    // Act shrink the viewport during delivery.
    viewportHeight = 560;
    callbacks.get(el)?.();
    // Assert follow survives that independent measurement too.
    await waitFor(() => expect(el.scrollTop).toBe(420));
    // Act scroll away and resize again.
    el.scrollTop = 100;
    fireEvent.scroll(el);
    viewportHeight = 600;
    height = 1100;
    callbacks.get(el)?.();
    // Assert the passage is preserved.
    expect(setFollowing).toHaveBeenLastCalledWith(false);
    expect(el.scrollTop).toBe(100);
    // Act return to the bottom.
    el.scrollTop = 500;
    fireEvent.scroll(el);
    // Assert following is restored.
    expect(setFollowing).toHaveBeenLastCalledWith(true);
  } finally {
    vi.unstubAllGlobals();
  }
});
