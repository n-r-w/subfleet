import { fireEvent, screen, waitFor, within } from '@testing-library/react';
import { vi } from 'vitest';
import type { FileBrowserEntry, WebFileResponse } from '../api/types';
import { browse, detail, page } from './shell';
import { managed } from './workbench';

// Host paths used across the mock Operator responses.
export const base = '/work/alpha-repo';
const home = '/home/lee';
export const notes = `${home}/notes`;
export const recentKey = 'subfleet:recent-fs-folders';

// Creates wire-format entries with independent navigation and reference paths.
function entry(name: string, dir = false, parent = base, scope = 'project'): FileBrowserEntry {
  const abs_path = `${parent === '/' ? '' : parent}/${name}`;
  return {
    name,
    kind: dir ? 'dir' : 'file',
    abs_path,
    path: scope === 'project' ? abs_path.slice(base.length + 1) : abs_path,
  };
}

// Produces the same file inspection shape for browser opens and token opens.
export function inspect(
  name: string,
  preview_kind: WebFileResponse['preview_kind'] = 'text',
  path = `${base}/src/${name}`,
  token = 'browser-grant',
): WebFileResponse {
  return {
    token,
    origin: { kind: 'task', id: 'orch-alpha' },
    name,
    path,
    size: 12,
    media_type: 'text/plain',
    preview_kind,
    text: 'first\nsecond\nthird',
    home_path: home,
  };
}

// Scopes inspector controls apart from the main timeline and the center inspection stage.
export const inspector = () => within(screen.getByRole('complementary', { name: 'Inspector' }));
// Reads a file or directory row's semantic activation button.
export const row = (name: string) => inspector().findByRole('button', { name });
// Activates a file beneath the standard fixture directory.
export async function openFile(name: string) {
  const folder = await row('src');
  if (folder.getAttribute('aria-expanded') === 'false') fireEvent.click(folder);
  fireEvent.click(await row(name));
}
// Switches the inspector mode without closing the existing preview.
export async function switchMode(mode: 'Project' | 'File system') {
  fireEvent.click(await row(mode === 'Project' ? 'File system' : 'Project'));
  fireEvent.click(await screen.findByRole('menuitem', { name: mode }));
}
// Finds a visible CodeMirror line-number gutter element in the inspectable source view.
export function queryLine(number: number): HTMLElement | null {
  return (
    Array.from(document.querySelectorAll<HTMLElement>('.cm-lineNumbers .cm-gutterElement')).find(
      (el) => el.style.visibility !== 'hidden' && el.textContent?.trim() === String(number),
    ) ?? null
  );
}

// Selects an original file line in the inspectable source view.
export async function line(number: number): Promise<HTMLElement> {
  return waitFor(() => {
    const found = queryLine(number);
    if (!found) throw new Error(`Line ${number} gutter element not found`);
    return found;
  });
}

// Mounts the production Workbench, replacing only the daemon transport.
export function openWorkbench({
  path = '/tasks/orch-alpha?panel=files',
  writable = false,
  archived = false,
  unregistered = false,
  missing = false,
  git = true,
  override,
}: {
  path?: string;
  writable?: boolean;
  archived?: boolean;
  unregistered?: boolean;
  missing?: boolean;
  git?: boolean;
  override?: (url: URL, init?: RequestInit) => Response | Promise<Response> | undefined;
} = {}) {
  const fetcher = vi.fn(async (input: string, init?: RequestInit) => {
    const url = new URL(input, location.origin);
    const response = override?.(url, init);
    if (response) return response;
    if (url.pathname.endsWith('/blame/status'))
      return Response.json({ status: 'not_in_repository' });
    if (url.pathname.endsWith('/files/tree')) {
      if (missing)
        return Response.json(
          { code: 'missing_directory', error: 'The checkout was removed.' },
          { status: 422 },
        );
      const folder = url.searchParams.get('path') ?? '';
      const ignored = url.searchParams.get('include_ignored') === 'true';
      return Response.json({
        root_path: base,
        path: folder,
        truncated: false,
        entries:
          folder === 'src'
            ? ['main.go', 'other.go', 'guide.md', 'page.html'].map((name) =>
                entry(name, false, `${base}/src`),
              )
            : [entry('src', true), ...(ignored ? [entry('ignored.txt')] : [])],
      });
    }
    if (url.pathname.endsWith('/files/search')) {
      const q = url.searchParams.get('q');
      return Response.json({
        root_path: base,
        truncated: q === 'main',
        entries: q === 'main' ? [entry('main.go', false, `${base}/src`)] : [],
      });
    }
    if (url.pathname.endsWith('/fs/entries')) {
      const path =
        url.searchParams
          .get('path')
          ?.replace(/^~(?=\/|$)/, home)
          .replace(/\/$/, '') || home;
      const prefix = url.searchParams.get('prefix');
      const dirsOnly = url.searchParams.get('dirs_only') === 'true';
      if (path === `${notes}/draft.txt`)
        return Response.json({ code: 'not_directory', error: 'This is a file.' }, { status: 422 });
      if (missing && path === base)
        return Response.json({ code: 'not_found', error: 'Folder not found.' }, { status: 404 });
      const children =
        path === base
          ? [entry('src', true, base, 'host'), entry('host.go', false, base, 'host')]
          : path === home
            ? [entry('notes', true, home, 'host')]
            : path === notes
              ? [entry('draft.txt', false, notes, 'host')]
              : [];
      return Response.json({
        path,
        home_path: home,
        is_root: path === '/',
        parent_path: path === '/' ? undefined : path.slice(0, path.lastIndexOf('/')) || '/',
        truncated: path === notes && prefix === null,
        entries: children.filter(
          (item) =>
            (!dirsOnly || item.kind === 'dir') && (prefix === null || item.name.startsWith(prefix)),
        ),
      });
    }
    if (url.pathname.endsWith('/files/open') && init?.method === 'POST') {
      const { path: file, scope } = JSON.parse(String(init.body));
      const name = file.split('/').at(-1);
      if (name === 'guide.md')
        return Response.json({
          ...inspect(name, 'markdown'),
          text: '[Nested](main.go#L2)',
          file_links: [{ token: 'nested-grant', raw_target: 'main.go#L2', line_start: 2 }],
        });
      return Response.json(
        inspect(
          name,
          name === 'page.html' ? 'html' : 'text',
          scope === 'project' ? `${base}/${file}` : file,
        ),
      );
    }
    if (url.pathname.endsWith('/files/nested-grant'))
      return Response.json(inspect('main.go', 'text', undefined, 'nested-grant'));
    if (url.pathname.endsWith('/file-availability'))
      return Response.json({ available: ['nested-grant'], expired: [] });
    if (url.pathname.endsWith('/outcomes'))
      return Response.json({ outcomes_cut: 'boot:1', outcomes: [] });
    if (url.pathname.endsWith('/project-groups'))
      return Response.json({ groups: [], ungrouped_count: 0, total_project_count: 0 });
    if (url.pathname.endsWith('/tasks/orch-alpha')) {
      const snapshot = writable ? managed : detail;
      return Response.json({
        ...snapshot,
        task: {
          ...snapshot.task,
          project: { ...snapshot.task.project, is_git: git },
          archived,
          origin: unregistered ? 'observed' : 'registered',
          physical_cwd: base,
        },
      });
    }
    if (url.pathname.endsWith('/tasks')) return Response.json(page);
    if (url.pathname.endsWith('/stop-scope'))
      return Response.json({ available: false, operations: [] });
    return Response.json({});
  });
  vi.stubGlobal('fetch', fetcher);
  browse(path);
  return fetcher;
}
