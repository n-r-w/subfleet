import 'fake-indexeddb/auto';
import { EditorView } from '@codemirror/view';
import { act, cleanup, fireEvent, screen, waitFor } from '@testing-library/react';
import { afterEach, beforeEach, expect, vi } from 'vitest';
import { detail, PRIOR_DAY_ISO, page, StubEventSource, task } from './shell';

// jsdom does not measure text ranges for CodeMirror.
Range.prototype.getClientRects ??= vi.fn(() => [] as unknown as DOMRectList);
Range.prototype.getBoundingClientRect ??= () => new DOMRect();

const originalFetch = globalThis.fetch;
beforeEach(() => {
  StubEventSource.instances = [];
  vi.stubGlobal('EventSource', StubEventSource);
});
afterEach(() => {
  // Unmount mounted trees before removing global EventSource/fetch stubs (Vitest runs afterEach LIFO).
  cleanup();
  globalThis.fetch = originalFetch;
  vi.unstubAllGlobals();
});
const options = {
  configurations: ['Review', 'Plan'],
  revision: 'r',
  directories: ['/alias'],
  workflows: ['audit'],
  workflow_options: [{ id: 'audit', description: '' }],
};
export const managedTask = {
  ...task,
  kind: 'managed',
  configuration: 'Plan',
  physical_cwd: '/actual',
  status: 'active',
};
export const ready = { status: 'ready', revision: 1, epoch: 1, can_send: true, can_open: false };
export const managed = { ...detail, task: managedTask, chat: ready, timeline: [] as unknown[] };
export function typeText(field: HTMLElement, text: string) {
  const view = EditorView.findFromDOM(field);
  if (!view) throw Error('Expected composer editor');
  act(() =>
    view.dispatch({
      changes: { from: 0, to: view.state.doc.length, insert: text },
      selection: { anchor: text.length },
      userEvent: 'input.type',
    }),
  );
}
export function peer(
  handle: (
    path: string,
    body: Record<string, string>,
    init?: RequestInit,
  ) => Response | Promise<Response> | undefined,
) {
  localStorage.clear();
  sessionStorage.clear();
  globalThis.fetch = vi.fn(async (input, init) => {
    const path = String(input).split('/web/')[1] ?? '';
    if (path.endsWith('/messages')) expect(init?.body).toBeInstanceOf(FormData);
    const body = init?.body instanceof FormData ? init.body.get('metadata') : init?.body;
    const response = handle(path, JSON.parse(String(body ?? '{}')), init);
    if (response) return response;
    if (path.endsWith('/stop-scope'))
      return Response.json({
        name: task.title,
        available: false,
        descendants: 0,
        scope_token: 'idle',
        stopping: false,
        operations: [],
      });
    if (path === 'launch-options') return Response.json(options);
    if (path === 'workflow-options')
      return Response.json({
        revision: options.revision,
        workflows: options.workflow_options,
      });
    if (path.startsWith('directories')) return Response.json({ path: '/home', entries: [] });
    if (path === 'tasks/outcomes') return Response.json({ outcomes_cut: 'boot:1', outcomes: [] });
    if (path === 'project-groups')
      return Response.json({ groups: [], ungrouped_count: 0, total_project_count: 0 });
    if (path === 'memory/status?summary=1') return Response.json({ enabled: false });
    if (path === 'quota' || path.startsWith('quota?'))
      return Response.json({
        display_mode: 'remaining',
        refreshing: false,
        disabled_subscriptions: [],
        subscriptions: [],
      });
    if (path.startsWith('tasks?')) return Response.json(page);
    if (path === 'tasks/orch-alpha') return Response.json(managed);
    throw new Error(`Unexpected ${path}`);
  });
}
export async function chooseOption(label: string, value: string) {
  fireEvent.mouseDown(screen.getByRole('combobox', { name: label }));
  fireEvent.click(await screen.findByText(value, { selector: '.ant-select-item-option-content' }));
}

/** Drives a subscription, optionally selecting its task and rejecting its opening cut. */
export async function connect({
  taskId,
  mismatch = false,
}: {
  taskId?: string;
  mismatch?: boolean;
} = {}) {
  const stream = await waitFor(() => {
    const latest = StubEventSource.instances.at(-1);
    if (!latest || latest.readyState === StubEventSource.CLOSED) throw new Error('Missing stream');
    if (taskId) expect(new URL(latest.url, location.origin).searchParams.get('task')).toBe(taskId);
    return latest;
  });
  act(() => {
    stream.emitOpen({ synced: !mismatch });
    if (mismatch) {
      stream.emitEvent('stream_synced', { boot_id: 'boot', task_synced: false });
      stream.emitEvent('task_changed', {});
    }
  });
  await screen.findByRole('status', { name: 'Connected' });
}

// Build a managed task timeline event with a stable item and attempt identity.
export const activity = (
  cursor: number,
  kind: string,
  text: string,
  delta = false,
  attempt = 1,
  item = 'reply',
) => ({
  cursor,
  kind,
  created_at: PRIOR_DAY_ISO,
  chat: { attempt_id: attempt, item_id: item, text, delta },
});
