import { fireEvent, screen } from '@testing-library/react';
import { ALPHA_PROJECT, page } from './shell';
import { managed, peer, ready } from './workbench';

// The workspace has two managed tasks in one project by default.
export const alpha = managed.task;
export const beta = { ...alpha, id: 'beta', title: 'Neighbor' };
export const project = ALPHA_PROJECT.key;

// Serves lifecycle requests for a mutable in-memory workspace.
export function fleet(
  initial = [alpha, beta],
  options: {
    failed?: boolean;
    conflict?: boolean;
    nested?: boolean;
    intercept?: (
      path: string,
      items: Map<string, typeof alpha>,
    ) => Response | Promise<Response> | undefined;
  } = {},
) {
  const items = new Map(initial.map((item) => [item.id, { ...item }]));
  const calls: [string, Record<string, unknown>][] = [];
  const ids = (archived: boolean) =>
    [...items.values()].filter((item) => item.archived === archived);
  peer((path, body: Record<string, unknown>) => {
    calls.push([path, body]);
    const response = options.intercept?.(path, items);
    if (response) return response;
    const [url = '', query] = path.split('?');
    const params = new URLSearchParams(query);
    const [, itemId = ''] = url.split('/');
    const child = {
      id: 'child',
      root_orchestrator_id: alpha.id,
      agent: 'Worker',
      status: 'running',
      created_at: alpha.latest_activity_at,
      latest_activity_at: alpha.latest_activity_at,
    };
    if (!url && options.nested)
      return Response.json({
        session: child,
        entries: [],
        history: [],
        last_event_seq: 0,
        subagent_roles: {},
      });
    const archiveFingerprint = () =>
      ids(true)
        .map(({ id }) => id)
        .sort()
        .join(',') || 'empty';
    if (url === 'tasks') {
      const archived = params.get('archived') === 'true';
      const match = (item: typeof alpha) =>
        item.title.toLowerCase().includes(params.get('q') ?? '');
      const visible = ids(archived).filter(match);
      return Response.json({
        ...page,
        tasks: visible.map((task) => ({ group_key: task.project.key, task })),
        groups: [{ key: project, count: visible.length, waiting_count: 0, on_hold_count: 0 }],
        total: ids(archived).length,
        matching: visible.length,
        archived_count: ids(true).length,
        archive_matches: ids(true).filter(match).length,
        archive_scope_fingerprint: archiveFingerprint(),
      });
    }
    if (url === `projects/${project}/summary`)
      return Response.json({
        project: ALPHA_PROJECT,
        active_count: ids(false).length,
        archived_count: ids(true).length,
        running_chats: 0,
        active_subagents: 0,
        external_active_sessions: 0,
      });
    if (url === 'archive' || url === `projects/${project}` || params.has('stop_active')) {
      if (url === 'archive') {
        const expected = params.get('scope_fingerprint');
        if (expected && expected !== archiveFingerprint()) {
          return Response.json(
            { error: 'Archive scope changed; refresh and confirm again' },
            { status: 409 },
          );
        }
      }
      const removed =
        url === 'archive' || params.get('scope') === 'archived'
          ? ids(true).map(({ id }) => id)
          : url === `projects/${project}`
            ? [...items.keys()]
            : [itemId];
      for (const id of removed) items.delete(id);
      return Response.json({ deleted_ids: removed });
    }
    const mutation = /^(tasks|projects)\/([^/]+)\/(archive|restore)$/.exec(url);
    if (mutation) {
      const archived = mutation[3] === 'archive';
      if (archived && options.conflict && body.stop_active !== true)
        return Response.json(
          {
            error: 'Active work',
            running_chats: 0,
            active_subagents: 2,
            external_active_sessions: 1,
          },
          { status: 409 },
        );
      const target = mutation[1] === 'tasks' ? [itemId] : ids(!archived).map(({ id }) => id);
      const batch = body.task_ids;
      const changed = target.filter(
        (id) => items.has(id) && (!Array.isArray(batch) || batch.includes(id)),
      );
      for (const id of changed) {
        const item = items.get(id);
        if (item) item.archived = archived;
      }
      return Response.json({ task_ids: changed, archived });
    }
    if (/^tasks\/(?!outcomes$)[^/]+$/.test(url)) {
      const task = items.get(itemId);
      return task
        ? Response.json({
            ...managed,
            task,
            sessions: options.nested && task.id === alpha.id ? [child] : [],
            chat:
              task.kind === 'managed'
                ? options.failed
                  ? { ...ready, status: 'failed', can_send: false, can_open: true }
                  : ready
                : undefined,
          })
        : Response.json({ error: 'Task not found' }, { status: 404 });
    }
  });
  return { calls, items };
}

// Chooses a lifecycle action through its visible menu.
export async function action(trigger: string, label: string) {
  fireEvent.click(await screen.findByRole('button', { name: trigger }));
  fireEvent.click(await screen.findByRole('menuitem', { name: label }));
}
