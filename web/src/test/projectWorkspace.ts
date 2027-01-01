import { vi } from 'vitest';
import { inspect } from './fileBrowser';
import { emptyProjectPage } from './fixtures';
/** A zero-chat project and two registered secondary checkouts. */
export const repo = { key: 'p_repo', name: 'Repository', root_path: '/work/repo', is_git: true };
export const linked = { id: 'w_topic', path: '/work/topic', branch: 'topic', ownership: 'managed' };
const missing = {
  id: 'w_missing',
  path: '/work/missing',
  branch: 'missing',
  ownership: 'external',
};
export const route = `/projects/${repo.key}`;

/** Serve Web Workbench responses without an external daemon or provider. */
export function daemon(
  project = repo,
  override?: (url: URL, init?: RequestInit) => Response | Promise<Response> | undefined,
) {
  const page = emptyProjectPage(project);
  const main = {
    path: project.root_path,
    branch: 'main',
    chat_count: 0,
    active_chat_count: 0,
    running_count: 0,
  };
  const worktrees = [
    {
      ...linked,
      project_key: repo.key,
      lifecycle: 'ready',
      chat_count: 141,
      active_chat_count: 2,
      running_count: 1,
    },
    {
      ...missing,
      project_key: repo.key,
      lifecycle: 'ready',
      missing_on_disk: true,
      chat_count: 0,
      active_chat_count: 0,
      running_count: 0,
    },
  ];
  const guide = 'guide.md';
  const nested = 'details.txt';
  const nestedToken = 'nested-grant';
  const change = {
    path: guide,
    preview: 'text',
    index: {},
    worktree: { status: 'M', lines: { added: 1, removed: 1 } },
  };
  const origin = { kind: 'project', id: project.key };
  const fetcher = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const url = new URL(String(input), location.origin);
    const custom = override?.(url, init);
    if (custom) return custom;
    const checkout = url.searchParams.get('worktree_id');
    const cwd = checkout === linked.id ? linked.path : project.root_path;
    if (url.pathname.endsWith('/files/tree'))
      return Response.json({
        root_path: cwd,
        path: '',
        entries: [{ kind: 'file', name: guide, path: guide, abs_path: `${cwd}/${guide}` }],
      });
    if (url.pathname.endsWith('/files/open'))
      return Response.json({
        ...inspect(guide, 'markdown', `${cwd}/${guide}`),
        origin,
        text: '[Details](details.txt)',
        file_links: [{ token: nestedToken, raw_target: nested }],
      });
    if (url.pathname.endsWith(`/files/${nestedToken}`))
      return Response.json({ ...inspect(nested, 'text', `${cwd}/${nested}`, nestedToken), origin });
    if (url.pathname.endsWith('/file-availability'))
      return Response.json({ available: [nestedToken], expired: [] });
    if (url.pathname.endsWith('/changes'))
      return Response.json({
        root: cwd,
        branch: checkout ? linked.branch : 'main',
        files: [change],
        workspaces: [],
      });
    if (url.pathname.endsWith('/diff'))
      return Response.json({
        file: change,
        sections: [
          {
            section: 'unstaged',
            kind: 'text',
            editable: true,
            old_name: 'guide.md',
            new_name: 'guide.md',
            old_content: 'old\n',
            new_content: 'new\n',
            content_hash: 'h1',
          },
        ],
      });
    if (url.pathname.endsWith('/terminals'))
      return Response.json({
        cwd,
        sessions: [],
        launch_error: { code: 'missing_directory', error: 'Test shell unavailable' },
      });
    if (url.pathname.endsWith('/git-refs'))
      return Response.json({ local_branches: [], remote_branches: [] });
    if (url.pathname.endsWith(`/projects/${project.key}`))
      return Response.json({ ...project, explicit: true, group_ids: [] });
    if (url.pathname.endsWith('/projects')) return Response.json([project]);
    if (url.pathname.endsWith('/launch-options'))
      return Response.json({
        configurations: ['Plan'],
        directories: [],
        workflows: [],
        revision: 'r',
      });
    if (url.pathname.endsWith('/summary'))
      return Response.json({
        project: page.projects[0],
        registered: true,
        active_count: 0,
        archived_count: 0,
      });
    if (url.pathname.endsWith('/worktrees'))
      return Response.json({ main_checkout: main, worktrees: project.is_git ? worktrees : [] });
    if (url.pathname.endsWith('/outcomes'))
      return Response.json({ outcomes_cut: 'boot:1', outcomes: [] });
    if (url.pathname.endsWith('/project-groups'))
      return Response.json({ groups: [], ungrouped_count: 0, total_project_count: 0 });
    if (url.pathname.endsWith('/tasks')) return Response.json(page);
    return Response.json({}, { status: 404 });
  });
  globalThis.fetch = fetcher;
  return fetcher;
}
