import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { act, render, screen, waitFor } from '@testing-library/react';
import { MemoryRouter, Route, Routes } from 'react-router';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { ProjectSessionsResponse, ProjectsResponse } from '../api/types';
import { formatTimestamp } from '../utils/format';
import { MonitorShell } from './MonitorShell';

class StubEventSource {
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

const PRIOR_DAY_ISO = '2026-12-10T14:22:05Z';

const ALPHA_PROJECT = {
  key: 'p_alpha',
  name: 'alpha-repo',
  path: '/work/alpha-repo',
  kind: 'git' as const,
  total_count: 1,
  active_count: 1,
  error_count: 0,
  fault_count: 0,
  latest_activity_at: PRIOR_DAY_ISO,
};

const SAMPLE_PROJECTS: ProjectsResponse = {
  web_mode: 'local',
  web_addr: '127.0.0.1:7337',
  projects: [ALPHA_PROJECT],
};

const SAMPLE_SESSIONS: ProjectSessionsResponse = {
  project: ALPHA_PROJECT,
  summary: { total: 1, active: 1, errored: 0, faulted: 0 },
  available_roles: ['coder'],
  sessions: [
    {
      id: 'sf-cached-1',
      local_id: 'sf-cached-1',
      orchestrator_id: 'orch-alpha',
      root_orchestrator_id: 'orch-alpha',
      agent: 'coder',
      initiator: 'orchestrator',
      cwd: '/work/alpha-repo',
      physical_cwd: '/work/alpha-repo',
      status: 'running',
      description: 'Cached task description',
      has_write_fault: false,
      created_at: PRIOR_DAY_ISO,
      updated_at: PRIOR_DAY_ISO,
      latest_activity_at: PRIOR_DAY_ISO,
    },
  ],
  total_matching: 1,
  total_groups: 1,
  has_more: false,
};

describe('MonitorShell cached data preservation and timestamps', () => {
  const originalEventSource = globalThis.EventSource;
  const originalFetch = globalThis.fetch;

  beforeEach(() => {
    StubEventSource.instances = [];
    Object.defineProperty(globalThis, 'EventSource', {
      configurable: true,
      writable: true,
      value: StubEventSource,
    });
  });

  afterEach(() => {
    Object.defineProperty(globalThis, 'EventSource', {
      configurable: true,
      writable: true,
      value: originalEventSource,
    });
    globalThis.fetch = originalFetch;
    vi.restoreAllMocks();
  });

  // Verifies Finding #5 and Finding #8: cached Projects and Sessions panes stay visible when background refreshes fail during disconnect, and timestamps include full-timestamp tooltips.
  it('retains cached Projects and Sessions lists when background refreshes fail and exposes full timestamp tooltips', async () => {
    let failRequests = false;
    globalThis.fetch = vi.fn((input: RequestInfo | URL) => {
      const url = typeof input === 'string' ? input : input.toString();
      if (failRequests) {
        return Promise.reject(new TypeError('Failed to fetch'));
      }
      if (url.endsWith('/api/v1/projects')) {
        return Promise.resolve(
          new Response(JSON.stringify(SAMPLE_PROJECTS), {
            status: 200,
            headers: { 'Content-Type': 'application/json' },
          }),
        );
      }
      if (url.includes('/api/v1/projects/p_alpha/sessions')) {
        return Promise.resolve(
          new Response(JSON.stringify(SAMPLE_SESSIONS), {
            status: 200,
            headers: { 'Content-Type': 'application/json' },
          }),
        );
      }
      return Promise.resolve(new Response('not found', { status: 404 }));
    }) as typeof fetch;

    const queryClient = new QueryClient({
      defaultOptions: { queries: { retry: false } },
    });

    render(
      <QueryClientProvider client={queryClient}>
        <MemoryRouter initialEntries={['/projects/p_alpha']}>
          <Routes>
            <Route
              path="/projects/:projectKey"
              element={<MonitorShell themeMode="dark" onToggleTheme={vi.fn()} />}
            />
          </Routes>
        </MemoryRouter>
      </QueryClientProvider>,
    );

    // Arrange wait for initial Projects and Sessions lists to render.
    await waitFor(() => {
      expect(screen.getByText('alpha-repo')).toBeInTheDocument();
      expect(screen.getByText('orch-alpha')).toBeInTheDocument();
    });

    // Assert timestamp spans attach full formatted timestamp tooltips (Finding #8).
    const expectedTooltip = formatTimestamp(PRIOR_DAY_ISO);
    const timeNodes = screen.getAllByTitle(expectedTooltip);
    expect(timeNodes.length).toBeGreaterThanOrEqual(2);

    // Act simulate daemon disconnect followed by failed background refreshes on both lists.
    failRequests = true;
    act(() => {
      StubEventSource.instances[0]?.emitOpen();
      StubEventSource.instances[0]?.emitEvent('fleet_changed', { rev: 2 });
      StubEventSource.instances[0]?.emitError();
    });

    await waitFor(() => {
      expect(queryClient.getQueryState(['projects'])?.status).toBe('error');
    });

    // Assert cached project and session group rows remain rendered instead of being replaced by error alerts.
    expect(screen.getByText('alpha-repo')).toBeInTheDocument();
    expect(screen.getByText('orch-alpha')).toBeInTheDocument();
    expect(screen.queryByText('Failed to load projects')).not.toBeInTheDocument();
    expect(screen.queryByText('Failed to load sessions')).not.toBeInTheDocument();
  });
});
