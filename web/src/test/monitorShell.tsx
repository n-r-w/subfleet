import 'fake-indexeddb/auto';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { act, cleanup, render, waitFor } from '@testing-library/react';
import { createMemoryRouter, Link, RouterProvider } from 'react-router';
import { afterEach, beforeEach, expect, vi } from 'vitest';
import type { WebSessionSummary } from '../api/types';
import { FindShortcutProvider } from '../components/find/FindShortcutContext';
import { MonitorShell } from '../components/shell/MonitorShell';
import { FeedbackProvider } from '../components/ui/FeedbackProvider';
import { DirtyGuardProvider } from '../state/DirtyGuardContext';
import { NavigationHistoryProvider } from '../state/NavigationHistoryContext';
import { detail, PRIOR_DAY_ISO, page, StubEventSource } from './shell';
import { MeasuredStream } from './virtual';

// Isolate the shell fetch and EventSource globals for the current suite.
export function registerMonitorShellHooks() {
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
    // Unmount mounted trees before restoring EventSource and fetch globals.
    cleanup();
    Object.defineProperty(globalThis, 'EventSource', {
      configurable: true,
      writable: true,
      value: originalEventSource,
    });
    globalThis.fetch = originalFetch;
    vi.restoreAllMocks();
    vi.unstubAllGlobals();
  });
}

// Session cards returned for the cached task.
export const SAMPLE_SESSIONS: WebSessionSummary[] = [
  {
    id: 'sf-cached-1',
    transcript_cursor: 0,
    local_id: 'sf-cached-1',
    orchestrator_id: 'orch-alpha',
    root_orchestrator_id: 'orch-alpha',
    agent: 'coder',
    initiator: 'orchestrator',
    cwd: '/work/alpha-repo',
    physical_cwd: '/work/alpha-repo',
    status: 'running',
    description: 'Cached task description',
    waiting: false,
    has_write_fault: false,
    created_at: PRIOR_DAY_ISO,
    updated_at: PRIOR_DAY_ISO,
    latest_activity_at: PRIOR_DAY_ISO,
  },
];

// Reply with every requested file token except the missing fixture.
export function availableResponse(url: string) {
  const tokens = new URL(url, location.origin).searchParams.getAll('token');
  return Response.json({ available: tokens.filter((token) => token !== 'missing'), expired: [] });
}

// Mount a routed session with measured transcript rows and a test-local query cache.
export function renderSession(path = '/sessions/sf-cached-1') {
  const fetch = globalThis.fetch;
  globalThis.fetch = async (input, init) => {
    const url = String(input);
    if (url.endsWith('/outcomes')) return Response.json({ outcomes_cut: 'boot:1', outcomes: [] });
    if (url.endsWith('/project-groups'))
      return Response.json({ groups: [], ungrouped_count: 0, total_project_count: 0 });
    if (url.includes('/web/quota'))
      return Response.json({
        display_mode: 'remaining',
        refreshing: false,
        disabled_subscriptions: [],
        subscriptions: [],
      });
    if (url.includes('/web/tasks/')) return Response.json({ ...detail, sessions: SAMPLE_SESSIONS });
    if (url.includes('/web/tasks?')) return Response.json(page);
    return fetch(input, init);
  };
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false, retryDelay: 0 } },
  });
  const router = createMemoryRouter(
    [
      {
        path: '/sessions/:sessionId',
        element: (
          <NavigationHistoryProvider storage={null} getBrowserBounds={() => ({})}>
            <DirtyGuardProvider>
              {' '}
              <Link to="/sessions/other">switch session</Link>
              <Link to="/sessions/sf-cached-1">return to session</Link>
              <MonitorShell themeMode="dark" onToggleTheme={vi.fn()} />
            </DirtyGuardProvider>
          </NavigationHistoryProvider>
        ),
      },
    ],
    { initialEntries: [path] },
  );
  render(
    <QueryClientProvider client={client}>
      <FeedbackProvider>
        <FindShortcutProvider>
          <MeasuredStream>
            <RouterProvider router={router} />
          </MeasuredStream>
        </FindShortcutProvider>
      </FeedbackProvider>
    </QueryClientProvider>,
  );
  return client;
}

// Original transcript answer with a source path.
export const original = {
  index: 1,
  kind: 'answer',
  text: '[src](src.go#L2)',
  created_at: PRIOR_DAY_ISO,
  hidden: false,
  turn_number: 1,
  status: 'info',
};

// Transcript answer with a grant for its source path.
export const entry = (token: string) => ({
  ...original,
  file_links: [{ raw_target: 'src.go#L2', line_start: 2, token }],
});

// Cached session detail before loading the transcript window.
export const snapshot = {
  cursor: detail.cursor,
  session: { ...SAMPLE_SESSIONS[0], last_event_seq: 1 },
  project_key: 'p_alpha',
  history: [],
  count_before: 0,
  count_within: 0,
  count_after: 0,
  history_indices: [],
  has_before: false,
  has_after: false,
  last_event_seq: 1,
  subagent_roles: {},
};

// Wait for the task stream to open.
export async function taskStream() {
  await waitFor(() => expect(StubEventSource.instances.at(-1)?.url).toContain('task=orch-alpha'));
  return StubEventSource.instances.at(-1);
}

// Push the next live session update.
export function advanceSession(cursor: number) {
  act(() =>
    StubEventSource.instances.at(-1)?.emitEvent('task_activity', {
      cursor,
      session_id: 'sf-cached-1',
      kind: 'turn_finished',
      created_at: PRIOR_DAY_ISO,
    }),
  );
}
