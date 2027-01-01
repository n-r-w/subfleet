import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { fireEvent, render } from '@testing-library/react';
import { ConfigProvider } from 'antd';
import { createBrowserRouter, createMemoryRouter, RouterProvider } from 'react-router';
import { VirtuosoMockContext } from 'react-virtuoso';
import { vi } from 'vitest';
import { FindShortcutProvider } from '../components/find/FindShortcutContext';
import { MonitorShell } from '../components/shell/MonitorShell';
import { FeedbackProvider } from '../components/ui/FeedbackProvider';
import { DirtyGuardProvider } from '../state/DirtyGuardContext';
import { NavigationHistoryProvider } from '../state/NavigationHistoryContext';

export { ALPHA_PROJECT, detail, PRIOR_DAY_ISO, page, task } from './fixtures';

export class StubEventSource {
  static readonly CONNECTING = 0;
  static readonly OPEN = 1;
  static readonly CLOSED = 2;
  static instances: StubEventSource[] = [];

  readonly url: string;
  readyState = StubEventSource.CONNECTING;
  onopen: ((ev: Event) => void) | null = null;
  onerror: ((ev: Event) => void) | null = null;
  private listeners = new Map<string, Set<(ev: MessageEvent<string>) => void>>();

  constructor(url: string) {
    this.url = url;
    StubEventSource.instances.push(this);
  }

  addEventListener(type: string, listener: EventListenerOrEventListenerObject): void {
    const fn =
      typeof listener === 'function'
        ? (listener as (ev: MessageEvent<string>) => void)
        : (ev: MessageEvent<string>) => listener.handleEvent(ev);
    let set = this.listeners.get(type);
    if (!set) {
      set = new Set();
      this.listeners.set(type, set);
    }
    set.add(fn);
  }

  removeEventListener(type: string, listener: EventListenerOrEventListenerObject): void {
    const set = this.listeners.get(type);
    if (set && typeof listener === 'function') {
      set.delete(listener as (ev: MessageEvent<string>) => void);
    }
  }

  close(): void {
    this.readyState = StubEventSource.CLOSED;
  }

  /** Opens a quiet same-boot subscription unless the test drives its own handshake. */
  emitOpen({ synced = true } = {}): void {
    this.readyState = StubEventSource.OPEN;
    this.onopen?.(new Event('open'));
    if (!synced) return;
    const params = new URL(this.url, location.origin).searchParams;
    if (!params.has('monitor_only')) {
      this.emitEvent('stream_synced', {
        boot_id: 'boot',
        task_synced: params.has('task') ? params.has('task_digest') : undefined,
      });
    }
  }

  emitError(): void {
    this.readyState = StubEventSource.CONNECTING;
    this.onerror?.(new Event('error'));
  }

  emitEvent(name: string, payload: unknown): void {
    const event = new MessageEvent<string>(name, { data: JSON.stringify(payload) });
    for (const fn of this.listeners.get(name) ?? []) {
      fn(event);
    }
  }
}

// Exercise the docked desktop shell unless a test explicitly resizes it.
Object.defineProperty(window, 'innerWidth', { configurable: true, writable: true, value: 1440 });

// Ask for the preceding timeline page through a user wheel gesture at the current upper edge.
export function wheelEarlier() {
  const scroller = document.querySelector<HTMLElement>('.sf-timeline');
  if (!scroller) throw new Error('Missing task timeline');
  scroller.scrollTop = 0;
  fireEvent.wheel(scroller, { deltaY: -120 });
  return scroller;
}

// Renders the workbench with its production feedback and test-local routing and cache.
export function browse(
  path = '/',
  {
    browser = false,
    client = new QueryClient({ defaultOptions: { queries: { retry: false, retryDelay: 0 } } }),
  } = {},
) {
  if (browser) window.history.replaceState(null, '', path);
  const element = (
    <NavigationHistoryProvider storage={null} getBrowserBounds={browser ? undefined : () => ({})}>
      <DirtyGuardProvider>
        <MonitorShell themeMode="dark" onToggleTheme={vi.fn()} />
      </DirtyGuardProvider>
    </NavigationHistoryProvider>
  );
  const routes = [
    '/projects/:projectKey',
    '/sessions/:sessionId',
    '/:section?/:taskId?/sessions?/:sessionId?',
  ].map((path) => ({ path, element }));
  const router = browser
    ? createBrowserRouter(routes)
    : createMemoryRouter(routes, { initialEntries: [path] });
  const view = render(
    <QueryClientProvider client={client}>
      <ConfigProvider theme={{ token: { motion: false } }}>
        <FeedbackProvider>
          <FindShortcutProvider>
            <VirtuosoMockContext.Provider value={{ viewportHeight: 600, itemHeight: 50 }}>
              <RouterProvider router={router} />
            </VirtuosoMockContext.Provider>
          </FindShortcutProvider>
        </FeedbackProvider>
      </ConfigProvider>
    </QueryClientProvider>,
  );
  return { ...view, client, router };
}
