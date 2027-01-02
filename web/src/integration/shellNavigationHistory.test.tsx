import { EditorView } from '@codemirror/view';
import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { beforeEach, expect, it, onTestFinished, vi } from 'vitest';
import { App } from '../App';
import { checkoutState, reviewStatus } from '../components/changes/fixtures.testdata';
import { inspect, inspector } from '../test/fileBrowser';
import { alpha, beta, fleet } from '../test/lifecycle';
import { registerMonitorShellHooks, SAMPLE_SESSIONS, snapshot } from '../test/monitorShell';
import { daemon, repo, route } from '../test/projectWorkspace';
import { browse, detail, page } from '../test/shell';
import { chooseOption, connect } from '../test/workbench';

registerMonitorShellHooks();
const taskPath = '/tasks/orch-alpha';
const session = `${taskPath}/sessions/sf-cached-1`;
beforeEach(() => {
  localStorage.clear();
  vi.stubGlobal('fetch', async (input: RequestInfo | URL) => {
    const url = new URL(String(input), location.origin);
    if (url.pathname.endsWith('/outcomes'))
      return Response.json({ outcomes: [], outcomes_cut: 'boot:1' });
    if (url.pathname.endsWith('/project-groups'))
      return Response.json({ groups: [], ungrouped_count: 0, total_project_count: 0 });
    if (url.pathname.endsWith('/files/tree'))
      return Response.json({
        root_path: '/work',
        path: '',
        entries: [{ kind: 'file', name: 'guide.md', path: 'guide.md', abs_path: '/work/guide.md' }],
      });
    if (url.pathname.endsWith('/files/open'))
      return Response.json(inspect('guide.md', 'markdown', '/work/guide.md'));
    if (url.pathname.endsWith('/sf-cached-1')) return Response.json(snapshot);
    if (url.pathname.endsWith('/orch-alpha'))
      return Response.json({
        ...detail,
        task: { ...detail.task, origin: 'registered', physical_cwd: '/work' },
        sessions: SAMPLE_SESSIONS,
      });
    if (url.pathname.endsWith('/tasks')) return Response.json(page);
    return Response.json({});
  });
});
// The toolbar and native browser buttons traverse the same visits, including chat switches.
it('shares chat history with the browser and drops Forward on a new branch', async () => {
  // Arrange
  fleet();
  const { router } = browse(`/tasks/${alpha.id}`, { browser: true });
  const neighbor = await screen.findByRole('button', { name: /^(?!Actions for).*Neighbor/ });
  // Chat switches replace the active header, so locate each control in the current view.
  const button = (name: string) =>
    within(
      within(screen.getByRole('main')).getByRole('navigation', { name: 'Navigation history' }),
    ).getByRole('button', { name });
  expect(button('Back')).toBeDisabled();
  expect(button('Forward')).toBeDisabled();

  // Act and assert: go back with the toolbar and forward with the browser.
  fireEvent.click(neighbor);
  await waitFor(() => expect(button('Back')).toBeEnabled());
  const second = router.state.location.key;
  fireEvent.click(button('Back'));
  await waitFor(() => expect(button('Back')).toBeDisabled());
  expect(router.state.location.pathname).toBe(`/tasks/${alpha.id}`);
  expect(button('Forward')).toBeEnabled();
  window.history.forward();
  await waitFor(() => expect(button('Forward')).toBeDisabled());
  expect(router.state.location.key).toBe(second);

  // Act and assert: a preference replacement keeps Forward; selecting a chat branches.
  window.history.back();
  await waitFor(() => expect(button('Forward')).toBeEnabled());
  fireEvent.click(inspector().getByRole('button', { name: 'Files' }));
  await waitFor(() => expect(router.state.location.search).toBe('?panel=files'));
  fireEvent.click(button('Forward'));
  await waitFor(() => expect(button('Forward')).toBeDisabled());
  expect(router.state.location.key).toBe(second);
  fireEvent.click(button('Back'));
  await waitFor(() => expect(button('Forward')).toBeEnabled());
  fireEvent.click(neighbor);
  await waitFor(() => expect(button('Forward')).toBeDisabled());
  expect(router.state.location.pathname).toBe(`/tasks/${beta.id}`);
  expect(router.state.location.key).not.toBe(second);
});

// Implicit Detail waits for the roster and pins the first successful result.
it('holds Files while resolving Detail and retains root through roster recovery', async () => {
  // Arrange
  const normal = globalThis.fetch;
  let settle!: (response: Response) => void;
  let first = new Promise<Response>((resolve) => {
    settle = resolve;
  });
  const tree = vi.fn();
  const root = { physical_cwd: '/work', branch: 'main', is_main: true };
  let recovered = false;
  vi.stubGlobal('fetch', async (input: RequestInfo | URL, init?: RequestInit) => {
    const url = new URL(String(input), location.origin);
    if (url.pathname.endsWith('/checkouts'))
      return !recovered
        ? (await first).clone()
        : Response.json({
            workspaces: [
              root,
              { physical_cwd: '/other', branch: 'other', session_ids: ['sf-cached-1'] },
            ],
          });
    if (url.pathname.endsWith('/files/tree')) tree(url.searchParams.get('session_id'));
    return normal(input, init);
  });
  // Act
  browse(`${session}?panel=files`);
  await screen.findByLabelText('Session detail');
  expect(tree).not.toHaveBeenCalled();
  settle(Response.json({ error: 'roster denied' }, { status: 403 }));
  const retry = await inspector().findByRole('button', { name: 'Retry' });
  // Assert automatic failures remain neutral and keep the checkout unresolved.
  expect(inspector().queryByText(/roster denied/)).toBeNull();
  expect(tree).not.toHaveBeenCalled();
  // Act: the operator retries the same scope before recovering.
  fireEvent.click(retry);
  expect(await inspector().findByRole('alert')).toHaveTextContent('roster denied');
  first = Promise.resolve(Response.json({ workspaces: [root] }));
  fireEvent.click(retry);
  await inspector().findByRole('button', { name: 'guide.md' });
  recovered = true;
  fireEvent.click(inspector().getByRole('button', { name: 'Show activity' }));
  fireEvent.click(inspector().getByRole('button', { name: 'Files' }));
  // Assert
  await inspector().findByRole('button', { name: /Switch checkout/ });
  expect(tree).not.toHaveBeenCalledWith('sf-cached-1');
  expect(inspector().getByText('main')).toBeVisible();
});
// The router blocker owns checkout changes even when Detail keeps its pathname.
it('cancels a checkout return without losing an edited Detail file', async () => {
  // Arrange
  const normal = globalThis.fetch;
  const opened = vi.fn();
  vi.stubGlobal('fetch', async (input: RequestInfo | URL, init?: RequestInit) => {
    const url = new URL(String(input), location.origin);
    if (url.pathname.endsWith('/checkouts'))
      return Response.json({
        workspaces: [
          { physical_cwd: '/work', branch: 'main' },
          { physical_cwd: '/linked', branch: 'topic', session_ids: ['sf-cached-1'] },
        ],
      });
    if (url.pathname.endsWith('/files/open')) {
      opened(JSON.parse(String(init?.body)));
      return Response.json({
        ...inspect('guide.md', 'text', '/linked/guide.md'),
        content_hash: 'h1',
      });
    }
    return normal(input, init);
  });
  const { router } = browse(`${session}?panel=files&browse=project&path=guide.md`);
  const stage = within(await screen.findByLabelText('Inspection'));
  const editor = EditorView.findFromDOM(await stage.findByRole('textbox'));
  if (!editor) throw Error('Missing editor');
  act(() => editor.dispatch({ changes: { from: 0, insert: 'pending' } }));
  await stage.findByRole('button', { name: 'Save' });
  // Act
  const back = inspector().getByRole('button', { name: 'Back to main' });
  fireEvent.click(back);
  fireEvent.click(
    within(await screen.findByRole('dialog')).getByRole('button', { name: 'Cancel' }),
  );
  // Assert
  expect(opened).toHaveBeenCalledWith(expect.objectContaining({ session_id: 'sf-cached-1' }));
  expect(editor.state.doc.toString()).toContain('pending');
  expect(router.state.location.search).toContain('browse=project');
  fireEvent.click(back);
  fireEvent.click(
    within(await screen.findByRole('dialog')).getByRole('button', { name: 'Discard' }),
  );
  await waitFor(() =>
    expect(router.state.location).toMatchObject({
      pathname: session,
      search: '?panel=files&checkout=root',
    }),
  );
  expect(screen.getByLabelText('Session detail')).toBeVisible();
});
// Back preserves the intermediate session; Close skips it without losing Forward.
it('walks an inspection and closes to the task from either depth', async () => {
  // Arrange
  const { router } = browse(taskPath);
  fireEvent.click(await inspector().findByRole('button', { name: /Cached task description/ }));
  await screen.findByLabelText('Session detail');
  const close = async () =>
    fireEvent.click(
      within(await screen.findByLabelText('Session detail')).getByRole('button', { name: 'Close' }),
    );
  fireEvent.click(inspector().getByRole('button', { name: 'Files' }));
  fireEvent.click(await inspector().findByRole('button', { name: 'guide.md' }));
  // Act
  const header = async () => within(await screen.findByLabelText('Inspection'));
  const inspection = await header();
  const back = inspection.getByRole('button', { name: 'Back' });
  const forward = inspection.getByRole('button', { name: 'Forward' });
  expect(back).toAppearBefore(forward);
  expect(forward).toAppearBefore(inspection.getByRole('button', { name: 'Close' }));
  fireEvent.click(back);
  // Assert
  await waitFor(() => expect(router.state.location.search).toBe('?panel=files'));
  expect(router.state.location.pathname).toBe(session);
  // Act
  await close();
  await waitFor(() => expect(router.state.location.pathname).toBe(taskPath));
  await act(() => router.navigate(2));
  fireEvent.click((await header()).getByRole('button', { name: 'Close' }));
  // Assert
  await waitFor(() => expect(router.state.location.pathname).toBe(taskPath));
  expect(router.state.historyAction).toBe('POP');
});
// Cold inspections have no trustworthy browser predecessor.
it.each(['?grant=a', '?browse=host&path=x', '?review=1', '?root=/repo&diff=a'])(
  'replaces cold inspection %s',
  async (search) => {
    // Arrange
    const { router } = browse(taskPath + search);
    const stage = within(await screen.findByLabelText('Inspection'));
    // Act
    expect(stage.getByRole('button', { name: 'Back' })).toBeEnabled();
    fireEvent.click(stage.getByRole('button', { name: 'Close' }));
    // Assert
    await waitFor(() => expect(router.state.location.search).toBe(''));
    expect(router.state.historyAction).toBe('REPLACE');
  },
);

// A project inspection must still be dismissible before metadata resolves.
it('preserves project navigation through summary failure', async () => {
  // Arrange
  daemon(repo, (url) =>
    url.pathname.endsWith('/summary')
      ? Response.json({ error: 'Unavailable' }, { status: 503 })
      : undefined,
  );
  const { router } = browse(`${route}?grant=gone&tab=general`);
  // Act
  await screen.findByLabelText('Inspection');
  fireEvent.click(screen.getByRole('button', { name: 'Back' }));
  // Assert
  await waitFor(() => expect(router.state.location.search).toBe('?tab=general'));
  expect(router.state.historyAction).toBe('REPLACE');
});

// Resolving delayed project metadata must keep a mounted granted-file editor and its draft intact.
it('keeps a granted file draft mounted when project summary resolves', async () => {
  // Arrange a project grant route whose summary response resolves after the user edits the file.
  let resolveSummary!: (response: Response) => void;
  const summaryPromise = new Promise<Response>((resolve) => {
    resolveSummary = resolve;
  });
  daemon(repo, (url) => {
    if (url.pathname.endsWith('/summary')) return summaryPromise;
    if (url.pathname.endsWith('/files/nested-grant'))
      return Response.json({
        token: 'nested-grant',
        path: `${repo.root_path}/details.txt`,
        name: 'details.txt',
        preview_kind: 'text',
        size: 14,
        text: 'project detail\n',
        content_hash: 'h1',
        media_type: 'text/plain',
        read_only: false,
        origin: { kind: 'project', id: repo.key },
      });
  });
  browse(`${route}?grant=nested-grant`);
  const stage = within(await screen.findByLabelText('Inspection'));
  await stage.findByRole('textbox');
  const beforeView = EditorView.findFromDOM(stage.getByRole('textbox'));
  if (!beforeView) throw Error('Missing mounted CodeMirror editor');
  expect(beforeView.state.readOnly).toBe(false);
  act(() =>
    beforeView.dispatch({
      changes: { from: 0, to: beforeView.state.doc.length, insert: 'unsaved draft' },
    }),
  );
  expect(beforeView.state.doc.toString()).toBe('unsaved draft');
  await stage.findByRole('button', { name: 'Save' });

  // Act by resolving the delayed project summary so ProjectWorkspace transitions from pending to loaded.
  await act(async () => {
    resolveSummary(
      Response.json({
        project: {
          key: repo.key,
          name: repo.name,
          path: repo.root_path,
          is_git: true,
          registered: true,
          memory_excluded: false,
        },
        registered: true,
        active_count: 0,
        archived_count: 0,
      }),
    );
  });

  // Assert the workspace header loads while the exact editor instance and draft stay mounted.
  await screen.findByRole('heading', { name: repo.name });
  const liveStage = within(screen.getByLabelText('Inspection'));
  const afterView = EditorView.findFromDOM(liveStage.getByRole('textbox'));
  expect(afterView).toBe(beforeView);
  expect(afterView?.state.doc.toString()).toBe('unsaved draft');
  expect(liveStage.getByRole('button', { name: 'Save' })).toBeVisible();
});
// Closing a denied checkout inspection releases the deferred owner reset.
it('keeps the denied inspection until the user leaves', async () => {
  // Arrange
  daemon();
  const { router } = browse(`${route}?checkout=gone&browse=project&path=guide.md`);
  await connect();
  // Act
  const stage = within(await screen.findByLabelText('Inspection'));
  await stage.findByRole('alert');
  expect(router.state.location.search).toContain('checkout=gone');
  fireEvent.click(stage.getByRole('button', { name: 'Close' }));
  // Assert
  await waitFor(() => expect(router.state.location.search).toBe(''));
});
// A project file, a nested grant and a cold semantic replacement retain Forward history.
it('walks nested Markdown visits and replaces the cold base without losing Forward', async () => {
  // Arrange
  daemon();
  const { router } = browse(`${route}?panel=files&browse=project&path=guide.md`);
  await connect();
  fireEvent.click(await screen.findByRole('link', { name: 'Details' }));
  await waitFor(() => expect(router.state.location.search).toContain('grant=nested-grant'));
  // Act
  fireEvent.keyDown(window, { key: 'Escape' });
  await screen.findByRole('link', { name: 'Details' });
  fireEvent.click(screen.getByRole('button', { name: 'Back' }));
  await waitFor(() => expect(router.state.location.search).toBe('?panel=files'));
  await act(() => router.navigate(1));
  // Assert
  expect(router.state.location.search).toContain('grant=nested-grant');
  expect(await screen.findByLabelText('Inspection')).toBeVisible();
});
/** Edit General and an inline file under the same project guard. */
async function dirtyProject(changeTab = false) {
  const file = {
    ...inspect('guide.md', 'text', `${repo.root_path}/guide.md`),
    content_hash: 'h1',
    origin: { kind: 'project', id: repo.key },
  };
  daemon(repo, (url, init) => {
    if (url.pathname.endsWith('/files/open')) return Response.json(file);
    if (url.pathname.endsWith('/files/browser-grant') && init?.method === 'PUT')
      return Response.json({ ...file, text: 'Pending file', content_hash: 'h2' });
    if (url.pathname.endsWith('/general') && init?.method === 'PATCH')
      return Response.json({ error: 'Name rejected' }, { status: 400 });
  });
  const { router } = browse(`${route}?tab=general&panel=files`);
  fireEvent.change(await screen.findByLabelText('Project name'), {
    target: { value: 'Pending name' },
  });
  if (changeTab) fireEvent.click(screen.getByRole('tab', { name: 'Setup script' }));
  fireEvent.click(await inspector().findByRole('button', { name: 'guide.md' }));
  const stage = within(await screen.findByLabelText('Inspection'));
  await stage.findByRole('textbox');
  const editor = EditorView.findFromDOM(stage.getByRole('textbox'));
  if (!editor) throw Error('Missing editor');
  act(() =>
    editor.dispatch({ changes: { from: 0, to: editor.state.doc.length, insert: 'Pending file' } }),
  );
  await stage.findByRole('button', { name: 'Save' });
  return { router, editor };
}
// A dirty file and the underlying settings form must survive one combined cancellation.
it('cancels the whole project departure without dropping either draft', async () => {
  // Arrange
  const { router, editor } = await dirtyProject();
  // Act
  await act(() => router.navigate(taskPath));
  const decision = within(await screen.findByRole('dialog'));
  expect(decision.getByRole('button', { name: 'Discard all' })).toBeEnabled();
  fireEvent.click(decision.getByRole('button', { name: 'Cancel' }));
  // Assert
  expect(router.state.location.pathname).toBe(route);
  expect(editor.state.doc.toString()).toContain('Pending file');
  expect(screen.getByLabelText('Project name')).toHaveValue('Pending name');
});
// Guarded failures must not select the failed settings tab over the active preview.
it('keeps the original visit and only failed settings dirty after partial Save all', async () => {
  // Arrange
  const { router } = await dirtyProject(true);
  const original = router.state.location;
  expect(new URLSearchParams(original.search).get('tab')).toBe('setup');
  // Act
  await act(() => router.navigate(taskPath));
  fireEvent.click(
    within(await screen.findByRole('dialog')).getByRole('button', { name: 'Save all' }),
  );
  await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
  // Assert
  expect(router.state.location).toMatchObject({
    pathname: route,
    search: original.search,
    key: original.key,
    state: { nav: { visitId: original.state.nav.visitId } },
  });
  // Act and assert: only settings still block the next departure.
  await act(() => router.navigate(taskPath));
  const retry = within(await screen.findByRole('dialog'));
  expect(retry.getByRole('button', { name: 'Save' })).toBeEnabled();
  expect(retry.getByText(/Project settings/)).toBeInTheDocument();
  fireEvent.click(retry.getByRole('button', { name: 'Cancel' }));
  fireEvent.click(
    within(screen.getByLabelText('Inspection')).getByRole('button', { name: 'Close' }),
  );
  fireEvent.click(await screen.findByRole('tab', { name: /General/ }));
  expect(await screen.findByLabelText('Project name')).toHaveValue('Pending name');
});
// A comparison is restored independently of the filter chosen when dismissing it.
it('restores a committed comparison on Forward without changing the remembered filter', async () => {
  // Arrange
  daemon(repo, (url) =>
    url.pathname.endsWith('/changes')
      ? Response.json({
          root: repo.root_path,
          branch: 'feat',
          git_state: checkoutState,

          files: [],
          committed: {
            base_ref: 'origin/main',
            files: [{ path: 'guide.md', status: 'M', preview: 'text' }],
          },
        })
      : undefined,
  );
  const { router } = browse(route);
  await connect();
  fireEvent.click(await inspector().findByRole('button', { name: /guide\.md/ }));
  await screen.findByLabelText('Diff');
  // Act
  fireEvent.click(inspector().getByRole('button', { name: 'Review scope' }));
  fireEvent.click(await screen.findByRole('button', { name: 'Uncommitted' }));
  await waitFor(() => expect(screen.queryByLabelText('Diff')).toBeNull());
  await act(() => router.navigate(1));
  // Assert
  expect(await screen.findByLabelText('Diff')).toBeVisible();
  expect(router.state.location.search).toContain('layer=committed');
  expect(inspector().getByRole('button', { name: 'Review scope' })).not.toHaveTextContent(
    'Uncommitted',
  );
  await act(() => router.navigate(-1));
  expect(inspector().getByRole('button', { name: 'Review scope' })).toHaveTextContent(
    'Uncommitted',
  );
});
// Hosted pair changes are preferences; opening a file is a new visit, not a replayable dock command.
it('retraces a hosted draft, a diff and Open in Files while keeping the dock closed', async () => {
  // Arrange
  let offline = false;
  daemon(repo, (url) => {
    if (offline && url.pathname.endsWith('/changes')) return Response.json({}, { status: 503 });
    if (url.pathname.endsWith('/git/review'))
      return Response.json({
        ...reviewStatus,
        target_branch: url.searchParams.get('target') ?? 'main',
      });
    if (url.pathname.endsWith('/changes'))
      return Response.json({
        root: repo.root_path,
        branch: 'feat',
        git_state: checkoutState,

        files: [{ path: 'guide.md', preview: 'text', index: {}, worktree: { status: 'M' } }],
      });
  });
  const { router, client } = browse(route);
  await connect();
  fireEvent.click(await inspector().findByRole('button', { name: 'Create MR' }));
  await screen.findByLabelText('Hosted review');
  const visit = router.state.location.state.nav.visitId;
  await chooseOption('Target branch', 'release');
  await waitFor(() => expect(router.state.location.search).toContain('targetBranch=release'));
  expect(router.state.location.state.nav.visitId).toBe(visit);
  fireEvent.change(await screen.findByRole('textbox', { name: 'Title' }), {
    target: { value: 'Release draft' },
  });
  // Act: lose a background checkout refresh while editing.
  offline = true;
  await act(async () => {
    await client.refetchQueries({ queryKey: ['changes'] });
  });
  await waitFor(() =>
    expect(
      client
        .getQueryCache()
        .findAll({ queryKey: ['changes'] })
        .some((q) => q.state.status === 'error'),
    ).toBe(true),
  );
  // Assert the retained checkout still hosts the draft.
  expect(screen.getByRole('textbox', { name: 'Title' })).toHaveValue('Release draft');
  offline = false;
  await act(async () => {
    await client.refetchQueries({ queryKey: ['changes'] });
  });
  // Act
  fireEvent.click(inspector().getByRole('button', { name: /guide\.md/ }));
  const diff = within(await screen.findByLabelText('Diff'));
  fireEvent.click(await diff.findByRole('button', { name: 'Open in Files' }));
  await screen.findByRole('link', { name: 'Details' });
  const toggle = screen.getByRole('button', { name: 'Changes, Files, and Terminal' });
  fireEvent.click(toggle);
  await act(() => router.navigate(-2));
  // Assert
  expect(await screen.findByRole('textbox', { name: 'Title' })).toHaveValue('Release draft');
  expect(router.state.location.search).toContain('targetBranch=release');
  await act(() => router.navigate(2));
  expect(await screen.findByRole('link', { name: 'Details' })).toBeVisible();
  expect(toggle).toHaveAttribute('aria-expanded', 'false');
});

// Changing the Changes sidebar base must not retarget a default-target hosted review visit on Forward.
it('keeps a default-target hosted review visit isolated from Changes base switches', async () => {
  // Arrange a hosted review opened without an explicit targetBranch in the URL.
  daemon(repo, (url) => {
    if (url.pathname.endsWith('/git/review'))
      return Response.json({
        ...reviewStatus,
        target_branch: url.searchParams.get('target') ?? 'main',
      });
    if (url.pathname.endsWith('/changes'))
      return Response.json({
        root: repo.root_path,
        branch: 'feat',
        git_state: checkoutState,

        files: [{ path: 'guide.md', preview: 'text', index: {}, worktree: { status: 'M' } }],
      });
  });
  const { router } = browse(route);
  await connect();
  fireEvent.click(await inspector().findByRole('button', { name: 'Create MR' }));
  await screen.findByLabelText('Hosted review');
  expect(router.state.location.search).not.toContain('targetBranch=');
  fireEvent.change(await screen.findByRole('textbox', { name: 'Title' }), {
    target: { value: 'Default main draft' },
  });

  // Act: go Back, switch Changes comparison base to release, then navigate Forward to the hosted visit.
  await act(() => router.navigate(-1));
  await waitFor(() => expect(screen.queryByLabelText('Hosted review')).toBeNull());
  fireEvent.click(inspector().getByRole('button', { name: 'Review scope' }));
  fireEvent.click(await screen.findByRole('button', { name: /Compare to/ }));
  fireEvent.click(await screen.findByTitle('origin/release'));
  await act(() => router.navigate(1));

  // Assert the hosted review visit keeps its default main target and restores the original draft.
  await screen.findByLabelText('Hosted review');
  expect(await screen.findByRole('textbox', { name: 'Title' })).toHaveValue('Default main draft');
});

// A line link is a visit, not a second browser POST. Back restores Preview.
it('preserves the browser grant and the editor on same-document traversal', async () => {
  // Arrange
  const requests = daemon(repo, (url) =>
    url.pathname.endsWith('/blame/status')
      ? Response.json({ status: 'not_in_repository' })
      : url.pathname.endsWith('/files/open')
        ? Response.json({
            ...inspect('guide.md', 'markdown'),
            text: '[Line](#L2)\nsecond',
            content_hash: 'h1',
          })
        : undefined,
  );
  const { router } = browse(`${route}?browse=project&path=guide.md`);
  const link = await screen.findByRole('link', { name: 'Line' });
  const opens = () =>
    requests.mock.calls.filter(([url]) => String(url).endsWith('/files/open')).length;
  // Act
  fireEvent.click(link);
  const stage = within(await screen.findByLabelText('Inspection'));
  await stage.findByRole('textbox');
  const editor = stage.getByRole('textbox');
  expect(router.state.location.hash).toBe('#L2');
  await act(() => router.navigate(-1));
  // Assert
  expect(await stage.findByRole('link', { name: 'Line' })).toBeVisible();
  await act(() => router.navigate(1));
  expect(await stage.findByRole('textbox')).toBe(editor);
  expect(opens()).toBe(1);
});
// A committed traversal uncovers the destination even when both overlay layers are present.
it('uncovers an inspection behind Board and a narrow drawer on POP', async () => {
  // Arrange
  vi.stubGlobal('innerWidth', 780);
  daemon();
  const { router } = browse(`${route}?panel=files&browse=project&path=guide.md`);
  fireEvent.click(await screen.findByRole('link', { name: 'Details' }));
  await waitFor(() => expect(router.state.location.search).toContain('grant='));
  const toggle = screen.getByRole('button', { name: 'Changes, Files, and Terminal' });
  fireEvent.click(toggle);
  fireEvent.click(screen.getByRole('button', { name: 'Workspace board' }));
  expect(screen.getByRole('region', { name: 'Workspace board' })).toBeVisible();
  // Act
  await act(() => router.navigate(-1));
  // Assert
  expect(await screen.findByRole('link', { name: 'Details' })).toBeVisible();
  expect(toggle).toHaveAttribute('aria-expanded', 'false');
  expect(screen.queryByRole('region', { name: 'Workspace board' })).toBeNull();
});
// No filter or Files command may commit before a dirty comparison is released.
it('cancels changing the comparison base and opening the dirty diff in Files', async () => {
  // Arrange
  daemon(repo, (url) =>
    url.pathname.endsWith('/changes')
      ? Response.json({
          root: repo.root_path,
          branch: 'feat',
          git_state: checkoutState,

          files: [{ path: 'guide.md', preview: 'text', index: {}, worktree: { status: 'M' } }],
        })
      : undefined,
  );
  const { router } = browse(route);
  await connect();
  fireEvent.click(await inspector().findByRole('button', { name: /guide\.md/ }));
  const diff = await screen.findByLabelText('Diff');
  const editor = await waitFor(() => {
    const el = diff.querySelector<HTMLElement>('[contenteditable="true"]');
    const view = el && EditorView.findFromDOM(el);
    if (!view?.state.doc.length) throw Error('Missing working revision');
    return view;
  });
  act(() => editor.dispatch({ changes: { from: 0, insert: 'pending' } }));
  const cancel = async () =>
    fireEvent.click(
      within(await screen.findByRole('dialog')).getByRole('button', { name: 'Cancel' }),
    );
  const original = router.state.location;
  // Act
  fireEvent.click(inspector().getByRole('button', { name: 'Review scope' }));
  fireEvent.click(await screen.findByRole('button', { name: /Compare to/ }));
  fireEvent.click(await screen.findByTitle('origin/release'));
  await cancel();
  // Assert
  expect(
    localStorage.getItem(`subfleet.git.base:${JSON.stringify([repo.root_path, 'feat'])}`),
  ).toBeNull();
  expect(inspector().getByRole('button', { name: 'Review scope' })).toHaveTextContent('main');
  // Act
  fireEvent.click(within(diff).getByRole('button', { name: 'Open in Files' }));
  await cancel();
  // Assert
  expect(router.state.location).toMatchObject({
    pathname: original.pathname,
    search: original.search,
    hash: original.hash,
    state: { nav: { visitId: original.state.nav.visitId } },
  });
  expect(editor.state.doc.toString()).toContain('pending');
  expect(inspector().getByRole('button', { name: 'Changes' })).toHaveAttribute(
    'aria-pressed',
    'true',
  );
});

// A non-Git project has no hosted pair but still offers retry and navigation.
it('keeps recovery and both exits on an unavailable hosted checkout', async () => {
  // Arrange
  const requests = daemon({ ...repo, is_git: false });
  const { router } = browse(`${route}?review=1`);
  const retry = await screen.findByRole('button', { name: 'Retry' });
  const stage = within(screen.getByLabelText('Inspection'));
  const reads = () =>
    requests.mock.calls.filter(([input]) => String(input).includes('/changes')).length;
  const initial = reads();
  // Act
  fireEvent.click(retry);
  // Assert
  await waitFor(() => expect(reads()).toBeGreaterThan(initial));
  expect(stage.getByRole('button', { name: 'Close' })).toBeVisible();
  fireEvent.click(screen.getByRole('button', { name: 'Back' }));
  await waitFor(() => expect(router.state.location.search).toBe(''));
});
// A standalone diff has its own comparison root, not the Workbench task root.
it('backs out of a cold standalone grant without leaving its comparison', async () => {
  // Arrange
  const original = location.href;
  onTestFinished(() => {
    window.history.replaceState(null, '', original);
  });
  window.history.replaceState(
    null,
    '',
    '/tasks/orch-alpha/diff?root=/repo&diff=guide.md&grant=standalone',
  );
  const fetch = globalThis.fetch;
  vi.stubGlobal('fetch', async (input: RequestInfo | URL, init?: RequestInit) => {
    const path = new URL(String(input), location.origin).pathname;
    if (path.endsWith('/files/standalone'))
      return Response.json(inspect('file.ts', 'text', '/repo/file.ts', 'standalone'));
    if (path.endsWith('/changes')) return Response.json({ root: '/repo', files: [] });
    if (path.endsWith('/diff'))
      return Response.json({
        file: { path: 'guide.md', preview: 'binary', index: {}, worktree: { status: 'M' } },
        sections: [],
      });
    return fetch(input, init);
  });
  render(<App />);
  // Act
  fireEvent.click(await screen.findByRole('button', { name: 'Back' }));
  // Assert
  await waitFor(() => expect(new URLSearchParams(location.search).has('grant')).toBe(false));
  expect(location.pathname).toBe('/tasks/orch-alpha/diff');
  expect(new URLSearchParams(location.search).get('diff')).toBe('guide.md');
});
