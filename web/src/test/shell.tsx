import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { fireEvent, render } from '@testing-library/react';
import { ConfigProvider } from 'antd';
import { MemoryRouter, Route, Routes } from 'react-router';
import { VirtuosoMockContext } from 'react-virtuoso';
import { vi } from 'vitest';
import { MonitorShell } from '../components/shell/MonitorShell';
import { FeedbackProvider } from '../components/ui/FeedbackProvider';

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

  emitOpen(): void {
    this.readyState = StubEventSource.OPEN;
    this.onopen?.(new Event('open'));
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

export const PRIOR_DAY_ISO = '2026-12-10T14:22:05Z';

// Exercise the docked desktop shell unless a test explicitly resizes it.
Object.defineProperty(window, 'innerWidth', { configurable: true, writable: true, value: 1440 });
export const ALPHA_PROJECT = {
  key: 'p_alpha',
  name: 'alpha-repo',
  path: '/work/alpha-repo',
};

export const task = {
  archived: false,
  id: 'orch-alpha',
  title: 'Plan migration',
  status: 'external',
  kind: 'external',
  origin: 'observed',
  project: ALPHA_PROJECT,
  waiting: false,
  active_count: 0,
  created_at: PRIOR_DAY_ISO,
  latest_activity_at: PRIOR_DAY_ISO,
};
export const page = {
  archived_count: 0,
  tasks: [{ group_key: 'feed', task }],
  projects: [ALPHA_PROJECT],
  groups: [{ key: 'feed', count: 1 }],
  has_more: false,
  total: 1,
  matching: 1,
};
export const detail = {
  task,
  cursor: 9,
  sessions: [],
  workflows: [],
  timeline: [
    {
      cursor: 7,
      created_at: PRIOR_DAY_ISO,
      kind: 'workflow',
      workflow: {
        workflow_id: 'planning',
        kind: 'transition',
        to: { id: 'research' },
        basis: 'Check dependencies',
      },
    },
  ],
  has_before: false,
  has_after: false,
};

// Renders the workbench with its production feedback and test-local routing and cache.
// Ask for the preceding timeline page through a user wheel gesture at the current upper edge.
export function wheelEarlier() {
  const scroller = document.querySelector<HTMLElement>('.sf-timeline');
  if (!scroller) throw new Error('Missing task timeline');
  scroller.scrollTop = 0;
  fireEvent.wheel(scroller, { deltaY: -120 });
  return scroller;
}

export function browse(path = '/') {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  return render(
    <QueryClientProvider client={client}>
      <ConfigProvider theme={{ token: { motion: false } }}>
        <FeedbackProvider>
          <VirtuosoMockContext.Provider value={{ viewportHeight: 600, itemHeight: 50 }}>
            <MemoryRouter initialEntries={[path]}>
              <Routes>
                <Route
                  path="/sessions/:sessionId"
                  element={<MonitorShell themeMode="dark" onToggleTheme={vi.fn()} />}
                />
                <Route
                  path="/:section?/:taskId?/sessions?/:sessionId?"
                  element={<MonitorShell themeMode="dark" onToggleTheme={vi.fn()} />}
                />
              </Routes>
            </MemoryRouter>
          </VirtuosoMockContext.Provider>
        </FeedbackProvider>
      </ConfigProvider>
    </QueryClientProvider>,
  );
}
