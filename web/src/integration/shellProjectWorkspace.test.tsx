import { act, fireEvent, screen, waitFor, within } from '@testing-library/react';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import type { MonitorDemand } from '../api/types';
import { checkoutState, reviewStatus } from '../components/changes/fixtures.testdata';
import { emptyProjectPage } from '../test/fixtures';
import { registerMonitorShellHooks } from '../test/monitorShell';
import { daemon, linked, repo, route } from '../test/projectWorkspace';
import { browse, page, StubEventSource, task } from '../test/shell';
import { connect } from '../test/workbench';

/** Inspect the center surface, separately from sidebar names and controls. */
const center = () => within(screen.getByRole('main'));

/** Scope tab and file interactions to the Inspector. */
const inspector = () => within(screen.getByRole('complementary', { name: 'Inspector' }));

/** The right-side toggle describes the tabs available for a Git project. */
const gitInspector = () => screen.getByRole('button', { name: 'Changes, Files, and Terminal' });

describe('Project Workspace in the Workbench', () => {
  registerMonitorShellHooks();
  beforeEach(() => localStorage.clear());

  // A path remains selectable and can be registered without changing the physical checkout.
  it('switches by path from General and promotes an inline import', async () => {
    // Arrange
    const base = {
      project_key: repo.key,
      active_chat_count: 0,
      running_count: 0,
      missing_on_disk: false,
      chat_count: 0,
    };
    const outside = {
      ...base,
      path: '/tmp/other/topic',
      branch: 'outside',
      importable: true,
      detached: false,
      active_chat_count: 3,
    };
    const created = {
      ...base,
      path: outside.path,
      branch: outside.branch,
      active_chat_count: 3,
      id: 'ext',
      ownership: 'external',
    };
    let imported = false;
    let demand: MonitorDemand | undefined;
    const calls = daemon(repo, (url, init) => {
      if (url.pathname.endsWith('/monitor/demand')) {
        demand = JSON.parse(String(init?.body)) as MonitorDemand;
        return Response.json({ revision: demand.revision }, { status: 202 });
      }
      if (url.pathname.endsWith('/worktrees/import')) {
        imported = true;
        return Response.json(created);
      }
      if (url.pathname.endsWith('/worktrees'))
        return Response.json({
          main_checkout: { ...base, path: repo.root_path, branch: 'main' },
          worktrees: [
            { ...base, ...linked, ownership: 'external' },
            ...(imported ? [created] : []),
          ],
          unregistered_worktrees: [
            ...(imported ? [] : [outside]),
            ...['one', 'two'].map((name) => ({
              ...base,
              path: `/tmp/${name}`,
              detached: true,
              importable: false,
            })),
          ],
        });
    });
    browse(`${route}?tab=general`, { browser: true });
    await connect();
    await act(async () =>
      StubEventSource.instances.at(-1)?.emitEvent('monitor_ready', { connection_id: 'general' }),
    );
    const paths = () =>
      demand?.interests
        .filter((i) => i.kind === 'row' && i.worktree_path)
        .map((i) => i.worktree_path);
    await waitFor(() =>
      expect(demand?.interests.some((i) => i.kind === 'row' && i.worktree_id === linked.id)).toBe(
        true,
      ),
    );
    expect(paths()).toEqual([]);
    expect(
      demand?.interests.some((i) => i.kind === 'worktrees' && i.project_key === repo.key),
    ).toBe(true);
    // Act
    fireEvent.click(await center().findByRole('button', { name: 'Checkout' }));
    const menu = within(await screen.findByRole('dialog', { name: 'Checkout' }));
    // Assert
    await waitFor(() => expect(menu.getByText('Main checkout')).toBeVisible());
    expect(menu.getByText('Registered worktrees')).toBeVisible();
    expect(menu.getByText('External')).toBeVisible();
    expect(menu.getByText('Unregistered worktrees')).toBeVisible();
    fireEvent.change(menu.getByRole('textbox'), { target: { value: 'other/' } });
    expect(menu.queryByText('Detached HEAD')).toBeNull();
    fireEvent.click(menu.getByRole('button', { name: /outside.*other\/topic/ }));
    await waitFor(() =>
      expect(new URLSearchParams(location.search).get('worktree_path')).toBe(outside.path),
    );
    expect(
      within(
        center().getByRole('heading', { name: repo.name }).closest('header') as HTMLElement,
      ).getByText(/3 active chats/),
    ).toBeVisible();
    expect(center().getByRole('button', { name: 'New chat' })).toBeEnabled();
    await waitFor(() => expect(paths()).toEqual([outside.path]));
    expect(calls.mock.calls.some(([url]) => String(url).includes('include_status=true'))).toBe(
      false,
    );
    // Act
    fireEvent.click(center().getByRole('tab', { name: 'Worktrees' }));
    const group = within(await center().findByRole('region', { name: 'Unregistered worktrees' }));
    await waitFor(() => expect(paths()).toHaveLength(3));
    expect(group.getAllByRole('button', { name: /Copy path/ })).toHaveLength(3);
    expect(group.queryByRole('button', { name: /Remove|Forget/ })).toBeNull();
    fireEvent.click(group.getByRole('button', { name: 'Import outside' }));
    // Assert
    await waitFor(() => expect(location.search).toContain('checkout=ext'));
    expect(center().getByRole('button', { name: /outside.*External/ })).toHaveAttribute(
      'aria-current',
      'true',
    );
  });

  // Import completion must use the current route rather than the one that began registration.
  it.each(['inspection', 'another checkout'])(
    'does not interrupt a later %s during import',
    async (next) => {
      // Arrange
      const created = {
        ...linked,
        project_key: repo.key,
        ownership: 'external',
        active_chat_count: 0,
        running_count: 0,
        missing_on_disk: false,
      };
      let finish!: (response: Response) => void;
      const pending = new Promise<Response>((resolve) => {
        finish = resolve;
      });
      let imported = false;
      daemon(repo, (url) => {
        if (url.pathname.endsWith('/summary'))
          return Response.json({
            project: emptyProjectPage(repo).projects[0],
            registered: true,
            active_count: 7,
          });
        if (url.pathname.endsWith('/worktrees/import')) return pending;
        if (url.pathname.endsWith('/worktrees'))
          return Response.json({
            main_checkout: { path: repo.root_path, branch: 'main' },
            worktrees: imported ? [created] : [],
            unregistered_worktrees: imported
              ? []
              : [
                  {
                    project_key: repo.key,
                    path: linked.path,
                    branch: linked.branch,
                    active_chat_count: 0,
                    importable: true,
                    detached: false,
                  },
                ],
          });
      });
      browse(`${route}?worktree_path=${linked.path}`, { browser: true });
      const button = await center().findByRole('button', { name: `Import ${linked.branch}` });
      const header = within(
        center().getByRole('heading', { name: repo.name }).closest('header') as HTMLElement,
      );
      expect(header.queryByText(/active chat/)).toBeNull();
      // Act
      fireEvent.click(button);
      if (next === 'inspection') {
        fireEvent.click(await inspector().findByRole('button', { name: /guide\.md/ }));
        await center().findByRole('region', { name: 'Diff' });
      } else {
        fireEvent.click(center().getByRole('button', { name: /main.*Main/ }));
        await waitFor(() => expect(location.search).not.toContain('worktree_path'));
      }
      const before = location.href;
      imported = true;
      await act(async () => finish(Response.json(created)));
      // Assert
      await waitFor(() => expect(button).not.toBeInTheDocument());
      expect(location.href).toBe(before);
      if (next === 'inspection') {
        expect(center().getByRole('region', { name: 'Diff' })).toBeVisible();
        expect(header.getByRole('button', { name: 'Open in VS Code' })).not.toHaveAttribute(
          'aria-disabled',
          'true',
        );
        fireEvent.click(screen.getByRole('button', { name: 'Back' }));
        expect(await center().findByRole('button', { name: /topic.*External/ })).toHaveAttribute(
          'aria-current',
          'true',
        );
      }
    },
  );

  // Even an empty inventory must allow leaving an unavailable alternate.
  it('keeps main reachable from a disappeared path', async () => {
    // Arrange
    daemon(repo, (url) =>
      url.pathname.endsWith('/worktrees')
        ? Response.json({ main_checkout: { path: repo.root_path, branch: 'main' }, worktrees: [] })
        : undefined,
    );
    // Act
    browse(`${route}?worktree_path=/gone`, { browser: true });
    // Assert
    fireEvent.click(await center().findByRole('button', { name: 'Checkout' }));
    expect(center().getByRole('button', { name: 'Open in VS Code' })).toHaveAttribute(
      'aria-disabled',
      'true',
    );
    fireEvent.click(
      await within(await screen.findByRole('dialog', { name: 'Checkout' })).findByRole('button', {
        name: /main/i,
      }),
    );
    await waitFor(() => expect(location.search).not.toContain('worktree_path'));
  });

  // At capacity, the selected checkout stays live and overflow is disclosed in the same view.
  it('admits a selected checkout at the end of an overflowing roster', async () => {
    // Arrange a roster whose final checkout would be excluded at ordinary priority.
    let demand: MonitorDemand | undefined;
    const main = {
      project_key: repo.key,
      path: repo.root_path,
      branch: 'main',
      chat_count: 0,
      active_chat_count: 0,
      running_count: 0,
    };
    const worktrees = Array.from({ length: 512 }, (_, index) => ({
      ...main,
      id: `row-${index}`,
      path: `/work/row-${index}`,
      branch: `branch-${index}`,
    }));
    const last = worktrees.at(-1);
    daemon(repo, (url, init) => {
      if (url.pathname.endsWith('/monitor/demand')) {
        demand = JSON.parse(String(init?.body)) as MonitorDemand;
        return Response.json({ revision: demand.revision }, { status: 202 });
      }
      if (url.pathname.endsWith('/worktrees'))
        return Response.json({ main_checkout: main, worktrees });
      return undefined;
    });
    browse(`${route}?checkout=${last?.id}`, { browser: true });
    // Allow the lazy workspace and all 512 roster rows to mount under full-suite load.
    await center().findByRole('tab', { name: 'Worktrees' }, { timeout: 5000 });
    expect(await center().findByRole('button', { name: /^branch-511/ })).toHaveAttribute(
      'aria-current',
      'true',
    );

    // Act by connecting the page monitor.
    const stream = StubEventSource.instances.at(-1);
    await act(async () => stream?.emitEvent('monitor_ready', { connection_id: 'overflow' }));

    // Assert a last-selected row remains admitted and overflow is stated once.
    await waitFor(() => expect(demand?.interests).toHaveLength(512));
    expect(
      demand?.interests.some(({ kind, worktree_id }) => kind === 'row' && worktree_id === last?.id),
    ).toBe(true);
    expect(center().getByText('Some live updates may be missed')).toBeVisible();
  });

  // A path refusal rechecks membership without dropping the route.
  it.each([403, 409, 422])(
    'refreshes discovery after a path status refusal (%s)',
    async (status) => {
      // Arrange
      let demand: MonitorDemand | undefined;
      let reads = 0;
      let refused = false;
      const path = '/tmp/live';
      const calls = daemon(repo, (url, init) => {
        if (url.pathname.endsWith('/monitor/demand')) {
          demand = JSON.parse(String(init?.body)) as MonitorDemand;
          return Response.json({ revision: demand.revision }, { status: 202 });
        }
        if (
          url.pathname.endsWith('/checkout-status') &&
          url.searchParams.get('worktree_path') === path
        ) {
          refused = true;
          return Response.json({ error: 'Unavailable' }, { status });
        }
        if (url.pathname.endsWith('/worktrees')) {
          if (url.searchParams.get('include_status') === 'false') reads++;
          return Response.json({
            main_checkout: { project_key: repo.key, path: repo.root_path, branch: 'main' },
            worktrees: [],
            unregistered_worktrees: refused
              ? []
              : [
                  {
                    project_key: repo.key,
                    path,
                    branch: 'outside',
                    importable: true,
                    detached: false,
                  },
                ],
          });
        }
      });
      browse(`${route}?worktree_path=${path}`, { browser: true });
      await center().findByRole('button', { name: 'Import outside' });
      const stream = StubEventSource.instances.at(-1);
      await act(async () => stream?.emitEvent('monitor_ready', { connection_id: 'paths' }));
      const row = () =>
        demand?.interests.find((item) => item.kind === 'row' && item.worktree_path === path);
      await waitFor(
        () =>
          expect(demand?.interests).toContainEqual(
            expect.objectContaining({ kind: 'row', worktree_path: path }),
          ),
        { timeout: 1000 },
      );
      expect(
        demand?.interests.some(
          (item) => item.kind === 'worktrees' && item.project_key === repo.key,
        ),
      ).toBe(true);
      // Act
      const before = reads;
      await act(async () =>
        stream?.emitEvent('monitor_update', {
          revision: demand?.revision,
          items: [{ key: row()?.key, state: 'ready', dirty: true }],
        }),
      );
      // Assert
      await waitFor(() => expect(reads).toBeGreaterThan(before));
      expect(
        calls.mock.calls.some(([url]) => String(url).includes('checkout-status?worktree_path=')),
      ).toBe(true);
      await waitFor(() =>
        expect(center().queryByRole('button', { name: 'Import outside' })).toBeNull(),
      );
      expect(new URLSearchParams(location.search).get('worktree_path')).toBe(path);
    },
  );

  // A scoped row refresh wins over an older full scan without refreshing roster counts.
  it('updates one visible checkout while a previous full scan is still pending', async () => {
    // Arrange the lightweight roster and hold its independent full status scan.
    let demand: MonitorDemand | undefined;
    let finish!: (response: Response) => void;
    const full = new Promise<Response>((resolve) => {
      finish = resolve;
    });
    const main = {
      project_key: repo.key,
      path: repo.root_path,
      branch: 'main',
      chat_count: 0,
      active_chat_count: 0,
      running_count: 0,
    };
    const original = {
      ...linked,
      project_key: repo.key,
      chat_count: 141,
      active_chat_count: 2,
      running_count: 1,
    };
    const fetch = daemon(repo, (url, init) => {
      if (url.pathname.endsWith('/monitor/demand')) {
        demand = JSON.parse(String(init?.body)) as MonitorDemand;
        return Response.json({ revision: demand.revision }, { status: 202 });
      }
      if (url.pathname.endsWith('/checkout-status'))
        return Response.json({ ...original, branch: 'after-switch', chat_count: 0 });
      if (url.pathname.endsWith('/worktrees'))
        return url.searchParams.get('include_status') === 'true'
          ? full
          : Response.json({ main_checkout: main, worktrees: [original] });
      return undefined;
    });
    browse(route, { browser: true });
    expect(await center().findByRole('button', { name: /topic.*2 active chats/ })).toBeVisible();
    const stream = StubEventSource.instances.at(-1);
    await act(async () => stream?.emitEvent('monitor_ready', { connection_id: 'checkout-rows' }));
    const row = () =>
      demand?.interests.find(
        ({ kind, worktree_id }) => kind === 'row' && worktree_id === linked.id,
      );
    await waitFor(() => expect(row()).toBeDefined());

    // Act on one dirty row and then finish the older status scan.
    const rosterReads = () =>
      fetch.mock.calls.filter(([input]) => /\/worktrees\?include_status=false/.test(String(input)))
        .length;
    const before = rosterReads();
    expect(before).toBe(1);
    await act(async () =>
      stream?.emitEvent('monitor_update', {
        revision: demand?.revision,
        items: [{ key: row()?.key, state: 'ready', dirty: true }],
      }),
    );
    expect(
      await center().findByRole('button', { name: /after-switch.*2 active chats/ }),
    ).toBeVisible();
    await act(async () => finish(Response.json({ main_checkout: main, worktrees: [original] })));

    // Assert the late full scan does not replace the scoped branch or roster counts.
    expect(center().getByRole('button', { name: /after-switch.*2 active chats/ })).toBeVisible();
    expect(rosterReads()).toBe(before);
    expect(
      fetch.mock.calls.filter(([url]) =>
        String(url).includes(`/checkout-status?worktree_id=${linked.id}&automatic=true`),
      ),
    ).toHaveLength(1);
  });

  // Desktop project selection opens Changes but manual close survives checkout switches and reloads.
  it('opens a zero-chat Git project without toggling its disclosure', async () => {
    // Arrange a registered project and a closed Inspector.
    daemon();
    const launchEditor = vi
      .spyOn(HTMLAnchorElement.prototype, 'click')
      .mockImplementation(() => {});
    localStorage.setItem('subfleet:activity', 'closed');
    const view = browse('/', { browser: true });
    const name = await screen.findByRole('button', { name: repo.name });
    const disclosure = screen.getByRole('button', { name: 'Collapse Repository' });
    // Act by collapsing the chats, then explicitly selecting the project.
    fireEvent.click(disclosure);
    expect(location.pathname).toBe('/');
    fireEvent.click(name);
    // Assert the project route, independent disclosure, and Git Inspector tabs.
    expect(await center().findByRole('heading', { name: repo.name })).toBeVisible();
    expect(await center().findByRole('button', { name: /topic.*2 active chats/ })).toBeVisible();
    fireEvent.click(await center().findByRole('button', { name: 'Open in VS Code' }));
    expect(launchEditor.mock.contexts.at(-1)).toHaveAttribute(
      'href',
      'vscode://file/work/repo/?windowId=_blank',
    );
    expect(center().getByRole('button', { name: /main.*0 active chats/ })).toBeVisible();
    expect(location.pathname).toBe(route);
    expect(name).toHaveAttribute('aria-current', 'page');
    expect(screen.getByRole('button', { name: 'Expand Repository' })).toHaveAttribute(
      'aria-expanded',
      'false',
    );
    expect(screen.getByRole('button', { name: 'Changes' })).toHaveAttribute('aria-pressed', 'true');
    expect(screen.queryByRole('button', { name: 'Show activity' })).not.toBeInTheDocument();
    const inspector = screen.getByRole('button', { name: 'Changes, Files, and Terminal' });
    // Act by manually closing the Inspector and selecting a linked checkout.
    fireEvent.click(inspector);
    const linkedRow = await center().findByRole('button', { name: /topic.*2 active chats/i });
    expect(within(linkedRow).queryByText('Linked')).toBeNull();
    fireEvent.click(linkedRow);
    // Assert the checkout URL updates without reopening, even on a fresh mount.
    await waitFor(() => expect(location.search).toContain(`checkout=${linked.id}`));
    expect(inspector).toHaveAttribute('aria-expanded', 'false');
    view.unmount();
    browse(`${location.pathname}${location.search}`, { browser: true });
    expect(await center().findByRole('heading', { name: repo.name })).toBeVisible();
    expect(screen.getByRole('button', { name: 'Changes, Files, and Terminal' })).toHaveAttribute(
      'aria-expanded',
      'false',
    );
    // Act and assert: the same launcher follows the selected checkout after reload.
    fireEvent.click(await center().findByRole('button', { name: 'Open in VS Code' }));
    expect(launchEditor.mock.contexts.at(-1)).toHaveAttribute(
      'href',
      'vscode://file/work/topic/?windowId=_blank',
    );
    // Act by choosing the missing checkout, which remains in the list.
    await connect();
    await waitFor(() =>
      expect(center().getAllByRole('button', { name: /^New chat in / })[0]).toBeEnabled(),
    );
    fireEvent.click(await center().findByRole('button', { name: /missing.*External/i }));
    // Assert neither a chat nor an editor can be launched there.
    expect(center().getAllByRole('button', { name: /^New chat in / })[0]).toBeDisabled();
    expect(center().getByRole('button', { name: 'Open in VS Code' })).toHaveAttribute(
      'aria-disabled',
      'true',
    );
  });

  // A non-Git project exposes Files and Terminal, not Git or Activity.
  it('opens a registered folder from the active sidebar and preserves its context menu', async () => {
    // Arrange a registered folder with no chats.
    const folder = { ...repo, name: 'Notes', is_git: false };
    daemon(folder);
    browse('/', { browser: true });
    // Act by opening the folder's context menu via right-click on its name, then selecting it.
    const label = await screen.findByRole('button', { name: folder.name });
    fireEvent.contextMenu(label);
    await waitFor(() =>
      expect(screen.getByRole('menuitem', { name: 'Project settings' })).toBeVisible(),
    );
    expect(location.pathname).toBe('/');
    fireEvent.click(label);
    // Assert a folder workspace with Files active, no Checkouts table, and one launch action.
    expect(await center().findByRole('heading', { name: folder.name })).toBeVisible();
    expect(center().queryByRole('tab', { name: 'Worktrees' })).not.toBeInTheDocument();
    expect(center().getAllByRole('button', { name: 'New chat' })).toHaveLength(1);
    expect(screen.getByRole('button', { name: 'Files and Terminal' })).toHaveAttribute(
      'aria-expanded',
      'true',
    );
    expect(screen.getByRole('button', { name: 'Files' })).toHaveAttribute('aria-pressed', 'true');
    expect(screen.queryByRole('button', { name: 'Changes' })).not.toBeInTheDocument();
  });

  // Observed groups and archived projects retain one disclosure button rather than workspace navigation.
  it('keeps unsplit disclosure for unregistered and Archive groups', async () => {
    // Arrange an observed Active chat and an archived chat in the registered project.
    const archived = emptyProjectPage(repo);
    daemon(repo, (url) => {
      if (!url.pathname.endsWith('/tasks')) return;
      if (url.searchParams.get('archived') !== 'true')
        return Response.json({ ...page, archived_count: 1 });
      return Response.json({
        ...archived,
        archived_count: 1,
        groups: [{ ...archived.groups[0], count: 1 }],
        tasks: [
          { group_key: repo.key, task: { ...task, archived: true, project: archived.projects[0] } },
        ],
        total: 1,
        matching: 1,
      });
    });
    browse('/', { browser: true });
    // Act on the observed group.
    const observed = await screen.findByRole('button', { name: task.project.name });
    fireEvent.click(observed);
    // Assert disclosure changes without navigation or selection.
    expect(observed).toHaveAttribute('aria-expanded', 'false');
    expect(location.pathname).toBe('/');
    // Act on the registered project header in Archive.
    fireEvent.click(screen.getByRole('button', { name: /^Archive/ }));
    const archivedGroup = await screen.findByRole('button', { name: repo.name });
    fireEvent.click(archivedGroup);
    // Assert Archive still collapses the chats rather than switching center view.
    expect(archivedGroup).toHaveAttribute('aria-expanded', 'false');
    expect(location.pathname).toBe('/');
  });

  // Inline diff controls remain usable beside Changes, and checkout selection scopes all tabs.
  it('switches all inspectors from a diff and launches in the linked checkout', async () => {
    // Arrange a live workspace and capture the requested chat and checkout scopes.
    const submitted = vi.fn();
    const requests = daemon(repo, (url, init) => {
      if (url.pathname.endsWith('/workspace-resolution'))
        return Response.json(JSON.parse(String(init?.body)));
      if (url.pathname.endsWith('/tasks/started'))
        return Response.json({
          task: {
            ...task,
            id: 'started',
            project: { ...repo, name: repo.name, path: repo.root_path },
          },
          sessions: [],
          history: { rows: [], has_older: false, has_newer: false },
        });
      if (url.pathname.endsWith('/tasks') && init?.method === 'POST') {
        const body = JSON.parse(String(init.body));
        submitted(body);
        return Response.json(
          {
            operation_id: body.operation_id,
            task_id: 'started',
            disposition: 'admitted',
            kind: 'create',
          },
          { status: 202 },
        );
      }
    });
    browse(route, { browser: true });
    await connect();
    // Arrange a reading offset in a multi-checkout overview before opening the diff.
    const overview = center()
      .getByRole('tab', { name: 'Worktrees' })
      .closest<HTMLElement>('.sf-project-overview');
    if (!overview) throw Error('Checkout overview is missing');
    overview.scrollTop = 90;

    // Act by opening and closing a diff from Changes, then switching using its compact selector.
    const open = await inspector().findByRole('button', { name: /guide\.md/ });
    fireEvent.click(open);
    expect(await center().findByRole('region', { name: 'Diff' })).toBeVisible();
    expect(inspector().getByRole('button', { name: 'Changes' })).toHaveAttribute(
      'aria-pressed',
      'true',
    );
    await waitFor(() =>
      expect(
        requests.mock.calls.some(([url]) => String(url).includes(`/projects/${repo.key}/diff?`)),
      ).toBe(true),
    );
    // Act and assert: the same diff stays open when Terminal is selected.
    const openDiff = center().getByRole('region', { name: 'Diff' });
    expect(overview).not.toBeVisible();
    fireEvent.click(inspector().getByRole('button', { name: 'Terminal' }));
    expect(center().getByRole('region', { name: 'Diff' })).toBe(openDiff);
    expect(await inspector().findByTitle(repo.root_path)).toBeVisible();
    fireEvent.click(inspector().getByRole('button', { name: 'Changes' }));
    fireEvent.click(screen.getByRole('button', { name: 'Back' }));
    expect(await center().findByRole('tab', { name: 'Worktrees' })).toBeVisible();
    expect(overview).toBeVisible();
    expect(overview.scrollTop).toBe(90);
    expect(center().getByRole('button', { name: 'Checkout' })).toBeVisible();
    // Act on the row in the restored Changes tab, not the previously mounted tab.
    fireEvent.click(await inspector().findByRole('button', { name: /guide\.md/ }));
    await center().findByRole('button', { name: 'Checkout' });
    fireEvent.click(await center().findByRole('button', { name: 'Checkout' }));
    fireEvent.click(
      within(await screen.findByRole('dialog', { name: 'Checkout' })).getByRole('button', {
        name: /topic/,
      }),
    );
    // Assert a fresh target and no stale preview, then exercise the other scoped tabs.
    expect(await center().findByRole('tab', { name: 'Worktrees' })).toBeVisible();
    expect(location.search).toContain(`checkout=${linked.id}`);
    await inspector().findByTitle(linked.path);
    fireEvent.click(inspector().getByRole('button', { name: 'Files' }));
    await inspector().findByRole('button', { name: 'Project' });
    await inspector().findByRole('button', { name: 'guide.md' });
    fireEvent.click(inspector().getByRole('button', { name: 'Terminal' }));
    expect(await inspector().findByTitle(linked.path)).toBeVisible();
    // The lazy Inspector panes may issue their first request after the header paints.
    await waitFor(() => {
      for (const endpoint of ['changes', 'files/tree', 'terminals']) {
        expect(
          requests.mock.calls.some(([input]) => {
            const url = new URL(String(input), location.origin);
            return (
              url.pathname.endsWith(`/projects/${repo.key}/${endpoint}`) &&
              url.searchParams.get('worktree_id') === linked.id
            );
          }),
          endpoint,
        ).toBe(true);
      }
    });
    // Act in Launch without changing the preset.
    fireEvent.click(
      within(
        center().getByRole('heading', { name: repo.name }).closest('header') as HTMLElement,
      ).getByRole('button', { name: 'New chat in topic' }),
    );
    const launch = within(await screen.findByRole('dialog'));
    expect(await launch.findByRole('button', { name: /Existing worktree/i })).toHaveAttribute(
      'aria-pressed',
      'true',
    );
    expect(await launch.findByRole('button', { name: /topic.*\/work\/topic/i })).toHaveAttribute(
      'aria-pressed',
      'true',
    );
    fireEvent.click(launch.getByRole('button', { name: 'Start chat' }));
    // Assert the real launcher submits the selected registered checkout.
    await waitFor(() =>
      expect(submitted).toHaveBeenCalledWith(
        expect.objectContaining({ cwd: linked.path, worktree_id: linked.id }),
      ),
    );
    await waitFor(() => expect(location.pathname).toBe('/tasks/started'));
    expect(new URLSearchParams(location.search).get('panel')).toBe('terminal');
    expect(new URLSearchParams(location.search).has('checkout')).toBe(false);
  });

  // Selecting a changed file dismisses hosted review without losing the branch-pair draft.
  it('switches from a project PR draft to a diff and preserves the draft on reopen', async () => {
    // Arrange a verified Git checkout with a published branch and a changed file.
    daemon(repo, (url) => {
      if (url.pathname.endsWith('/git/review'))
        return Response.json({ ...reviewStatus, provider: 'github', cli_name: 'gh' });
      if (url.pathname.endsWith('/changes'))
        return Response.json({
          root: linked.path,
          branch: checkoutState.branch,
          git_state: checkoutState,
          files: [{ path: 'guide.md', preview: 'text', index: {}, worktree: { status: 'M' } }],
        });
    });
    browse(`${route}?checkout=${linked.id}`, { browser: true });
    await connect();

    // The active Git read supersedes a stale inventory branch in the project header.
    await waitFor(() =>
      expect(center().getByRole('button', { name: 'Checkout' })).toHaveTextContent(
        checkoutState.branch ?? '',
      ),
    );
    // Act by drafting from Changes while keeping the project checkout switcher available.
    fireEvent.click(await inspector().findByRole('button', { name: 'Create PR' }));
    const hosted = within(await center().findByRole('region', { name: 'Hosted review' }));
    fireEvent.change(await hosted.findByRole('textbox', { name: 'Title' }), {
      target: { value: 'Draft retained' },
    });
    expect(center().getByRole('button', { name: 'Checkout' })).toBeVisible();

    // Act and assert: a file replaces the form, and reopening it replaces the diff.
    fireEvent.click(inspector().getByRole('button', { name: /guide\.md/ }));
    expect(await center().findByRole('region', { name: 'Diff' })).toBeVisible();
    expect(center().queryByRole('region', { name: 'Hosted review' })).not.toBeInTheDocument();
    fireEvent.click(inspector().getByRole('button', { name: 'Create PR' }));
    expect(await center().findByRole('textbox', { name: 'Title' })).toHaveValue('Draft retained');
    expect(center().queryByRole('region', { name: 'Diff' })).not.toBeInTheDocument();

    // Act and assert: Close skips the intervening diff; Forward restores the first review visit.
    fireEvent.click(center().getByRole('button', { name: 'Close' }));
    await center().findByRole('tab', { name: 'Worktrees' });
    fireEvent.click(screen.getByRole('button', { name: 'Forward' }));
    expect(await center().findByRole('textbox', { name: 'Title' })).toHaveValue('Draft retained');
  });

  // Restoring a diff from browser history discards the transient Files preview.
  it('restores a diff on Back and closes it to the same checkout overview', async () => {
    // Arrange a linked checkout with both Changes and Files available.
    daemon();
    browse(`${route}?checkout=${linked.id}`, { browser: true });
    await connect();
    // Act by opening a diff, switching to Files, and opening a Markdown preview.
    fireEvent.click(await inspector().findByRole('button', { name: /guide\.md/ }));
    expect(await center().findByRole('region', { name: 'Diff' })).toBeVisible();
    fireEvent.click(inspector().getByRole('button', { name: 'Files' }));
    fireEvent.click(await inspector().findByRole('button', { name: 'guide.md' }));
    expect(await center().findByRole('link', { name: 'Details' })).toBeVisible();
    // Act through browser history, not through the Changes row handler.
    act(() => history.back());
    // Assert the restored diff has replaced the Markdown preview.
    const diff = within(await center().findByRole('region', { name: 'Diff' }));
    expect(center().queryByRole('link', { name: 'Details' })).not.toBeInTheDocument();
    // Act by closing the restored diff.
    fireEvent.click(diff.getByRole('button', { name: 'Close' }));
    // Assert no preview remains and the original checkout is still selected.
    expect(await center().findByRole('tab', { name: 'Worktrees' })).toBeVisible();
    expect(center().getByRole('button', { name: /topic.*2 active chats/i })).toHaveAttribute(
      'aria-current',
      'true',
    );
    expect(new URLSearchParams(location.search).get('checkout')).toBe(linked.id);
  });

  // A successful local deletion is definitive even when the summary refresh fails.
  it('purges a zero-chat project after local removal despite a failed summary refresh', async () => {
    // Arrange a project with an open preview and a summary that fails after deletion.
    let removed = false;
    const failedSummary = vi.fn();
    const requests = daemon(repo, (url, init) => {
      if (init?.method === 'DELETE' && url.pathname.endsWith(route)) {
        removed = true;
        return Response.json({ deleted_ids: [], project_deleted: true });
      }
      if (removed && url.pathname.endsWith('/summary')) {
        failedSummary();
        return Response.json({ error: 'Summary temporarily unavailable' }, { status: 503 });
      }
      if (url.pathname.endsWith('/worktrees'))
        return Response.json({
          main_checkout: {
            branch: 'main',
            path: repo.root_path,
            chat_count: 0,
            active_chat_count: 0,
            running_count: 0,
          },
          worktrees: [],
        });
    });
    browse(`${route}?panel=files`, { browser: true });
    await connect();
    fireEvent.click(await inspector().findByRole('button', { name: 'guide.md' }));
    expect(await center().findByRole('link', { name: 'Details' })).toBeVisible();
    // A main-only project has no linked branch tips to compare.
    expect(requests.mock.calls.some(([url]) => String(url).endsWith('/git-refs'))).toBe(false);
    // Act by confirming the zero-chat removal from the project menu.
    fireEvent.click(await screen.findByRole('button', { name: 'Actions for Repository' }));
    fireEvent.click(await screen.findByRole('menuitem', { name: 'Remove project' }));
    const dialog = within(await screen.findByRole('dialog'));
    fireEvent.click(await dialog.findByRole('button', { name: 'Remove project' }));
    // Assert the workspace is dismissed without a successful summary refresh.
    await waitFor(() => expect(failedSummary).toHaveBeenCalled());
    await waitFor(() => {
      expect(location.pathname).toBe('/');
      expect(inspector().queryByRole('button', { name: 'Files' })).toBeNull();
    });
    expect(center().queryByRole('link', { name: 'Details' })).not.toBeInTheDocument();
    // Act by reopening a registration at the same path.
    removed = false;
    fireEvent.click(await screen.findByRole('button', { name: repo.name }));
    fireEvent.click(await inspector().findByRole('button', { name: 'Files' }));
    // Assert Files reloads rather than retaining the deleted project's cache or preview.
    await waitFor(() =>
      expect(inspector().getByRole('button', { name: 'guide.md' })).toBeVisible(),
    );
    expect(requests.mock.calls.filter(([url]) => String(url).includes('/files/tree'))).toHaveLength(
      2,
    );
    expect(center().queryByRole('link', { name: 'Details' })).not.toBeInTheDocument();
  });

  // Checkout availability refreshes a warm project tree without blocking host browsing.
  it('refreshes cached Files entries only on checkout availability changes', async () => {
    // Arrange a ready linked checkout and a working host folder.
    let missingOnDisk = false;
    let mainChatCount = 0;
    const requests = daemon(repo, (url) => {
      if (url.pathname.endsWith('/fs/entries'))
        return Response.json({
          path: '/work',
          home_path: '/work',
          is_root: false,
          entries: [
            { kind: 'file', name: 'host.txt', path: 'host.txt', abs_path: '/work/host.txt' },
          ],
        });
      if (url.pathname.endsWith('/worktrees'))
        return Response.json({
          main_checkout: {
            branch: 'main',
            path: repo.root_path,
            chat_count: mainChatCount,
            active_chat_count: mainChatCount,
            running_count: 0,
          },
          worktrees: [
            {
              ...linked,
              lifecycle: 'ready',
              chat_count: 141,
              active_chat_count: 2,
              running_count: 0,
              missing_on_disk: missingOnDisk,
            },
          ],
        });
      if (
        missingOnDisk &&
        url.pathname.endsWith('/files/tree') &&
        url.searchParams.get('worktree_id') === linked.id
      )
        return Response.json(
          { code: 'missing_directory', error: 'Checkout directory unavailable' },
          { status: 422 },
        );
    });
    browse(`${route}?checkout=${linked.id}&panel=files`, { browser: true });
    await connect();
    expect(await inspector().findByRole('button', { name: 'guide.md' })).toBeVisible();
    // Act by receiving fresh availability for the same checkout.
    missingOnDisk = true;
    act(() => StubEventSource.instances.at(-1)?.emitEvent('workspace_changed', {}));
    // Assert the stale entry is replaced by the checkout diagnostic without changing selection.
    expect(await inspector().findByRole('alert')).toHaveTextContent(
      'Checkout directory unavailable',
    );
    expect(inspector().queryByRole('button', { name: 'guide.md' })).not.toBeInTheDocument();
    expect(new URLSearchParams(location.search).get('checkout')).toBe(linked.id);
    const filesRequests = () =>
      requests.mock.calls.filter(([url]) => /\/files\/(tree|search)\b/.test(String(url))).length;
    const beforeCountUpdate = filesRequests();
    // Act by changing the main checkout's chat count while the selected checkout remains missing.
    mainChatCount = 1;
    act(() => StubEventSource.instances.at(-1)?.emitEvent('fleet_changed', {}));
    // Assert the new count reaches the overview without another Files read.
    expect(await center().findByText('1 active chat')).toBeVisible();
    expect(filesRequests() - beforeCountUpdate).toBe(0);
    // Act by returning the selected checkout to disk without manually refreshing Files.
    missingOnDisk = false;
    act(() => StubEventSource.instances.at(-1)?.emitEvent('workspace_changed', {}));
    // Assert the original listing is usable again.
    expect(await inspector().findByRole('button', { name: 'guide.md' })).toBeVisible();
    // Act by switching to the host file system after another loss of the checkout.
    missingOnDisk = true;
    act(() => StubEventSource.instances.at(-1)?.emitEvent('workspace_changed', {}));
    fireEvent.click(await inspector().findByRole('button', { name: 'Switch to File system' }));
    // Assert host files are still usable.
    expect(await inspector().findByRole('button', { name: 'host.txt' })).toBeVisible();
  });

  // Canceling an in-flight cold listing prevents a stale response from outliving checkout loss.
  it('replaces a delayed initial Files response when availability flips to missing', async () => {
    // Arrange a linked checkout whose first Files listing resolves only after it disappears.
    let missingOnDisk = false;
    let mainChatCount = 0;
    let releaseFirstTree: (() => void) | undefined;
    let firstTreeAttempt = true;
    const requests = daemon(repo, (url, init) => {
      if (url.pathname.endsWith('/worktrees'))
        return Response.json({
          main_checkout: {
            branch: 'main',
            path: repo.root_path,
            chat_count: mainChatCount,
            active_chat_count: mainChatCount,
            running_count: 0,
          },
          worktrees: [
            {
              ...linked,
              lifecycle: 'ready',
              chat_count: 141,
              active_chat_count: 2,
              running_count: 0,
              missing_on_disk: missingOnDisk,
            },
          ],
        });
      if (
        url.pathname.endsWith('/files/tree') &&
        url.searchParams.get('worktree_id') === linked.id
      ) {
        if (firstTreeAttempt) {
          firstTreeAttempt = false;
          return new Promise<Response>((resolve, reject) => {
            const abort = () => reject(new DOMException('Aborted', 'AbortError'));
            init?.signal?.addEventListener('abort', abort, { once: true });
            releaseFirstTree = () => {
              init?.signal?.removeEventListener('abort', abort);
              resolve(
                Response.json({
                  root_path: linked.path,
                  path: '',
                  entries: [
                    {
                      kind: 'file',
                      name: 'guide.md',
                      path: 'guide.md',
                      abs_path: `${linked.path}/guide.md`,
                      ignored: false,
                    },
                  ],
                  truncated: false,
                }),
              );
            };
          });
        }
        return Response.json(
          { code: 'missing_directory', error: 'Checkout directory unavailable' },
          { status: 422 },
        );
      }
    });
    browse(`${route}?checkout=${linked.id}&panel=files`, { browser: true });
    await connect();
    await waitFor(() => expect(releaseFirstTree).toBeDefined());
    // Act by reporting the checkout missing before the first listing settles, then releasing it.
    missingOnDisk = true;
    act(() => StubEventSource.instances.at(-1)?.emitEvent('workspace_changed', {}));
    await waitFor(() => expect(center().getByText(/Missing on disk/)).toBeVisible());
    act(() => releaseFirstTree?.());
    // Assert the replacement read reports unavailability and an unrelated count update stays quiet.
    expect(await inspector().findByRole('alert')).toHaveTextContent(
      'Checkout directory unavailable',
    );
    expect(inspector().queryByRole('button', { name: 'guide.md' })).not.toBeInTheDocument();
    const filesRequests = () =>
      requests.mock.calls.filter(([url]) => /\/files\/(tree|search)\b/.test(String(url))).length;
    const afterLoss = filesRequests();
    mainChatCount = 1;
    act(() => StubEventSource.instances.at(-1)?.emitEvent('fleet_changed', {}));
    expect(await center().findByText('1 active chat')).toBeVisible();
    expect(filesRequests()).toBe(afterLoss);
  });

  // Narrow project selection uncovers the center; opening inline previews dismisses the overlay.
  it('dismisses the narrow Inspector when opening inline files and diffs', async () => {
    // Arrange a narrow Workbench.
    vi.stubGlobal('innerWidth', 720);
    daemon();
    browse('/', { browser: true });
    const chats = screen.getByRole('button', { name: 'Chats' });
    // Act by opening Chats and choosing the project label.
    fireEvent.click(chats);
    fireEvent.click(await screen.findByRole('button', { name: repo.name }));
    // Assert both overlays stay closed after project label selection.
    expect(await center().findByRole('heading', { name: repo.name })).toBeVisible();
    expect(chats).toHaveAttribute('aria-expanded', 'false');
    expect(gitInspector()).toHaveAttribute('aria-expanded', 'false');
    // Act by opening Inspector from the top bar, switching to Files, and opening a Markdown file.
    fireEvent.click(gitInspector());
    expect(gitInspector()).toHaveAttribute('aria-expanded', 'true');
    fireEvent.click(inspector().getByRole('button', { name: 'Files' }));
    fireEvent.click(await inspector().findByRole('button', { name: 'guide.md' }));
    // Assert the real Markdown preview is interactive in the uncovered center.
    expect(gitInspector()).toHaveAttribute('aria-expanded', 'false');
    fireEvent.click(await center().findByRole('link', { name: 'Details' }));
    const back = screen.getByRole('button', { name: 'Back' });
    expect(center().getByRole('button', { name: 'Close' })).toBeVisible();
    fireEvent.click(back);
    await center().findByRole('link', { name: 'Details' });
    fireEvent.click(screen.getByRole('button', { name: 'Back' }));
    expect(await center().findByRole('tab', { name: 'Worktrees' })).toBeVisible();
    // Act by opening Changes from the top bar and selecting a file row.
    fireEvent.click(gitInspector());
    fireEvent.click(inspector().getByRole('button', { name: 'Changes' }));
    fireEvent.click(await inspector().findByRole('button', { name: /guide\.md/ }));
    // Assert the diff has the same inline dismissal behavior.
    expect(gitInspector()).toHaveAttribute('aria-expanded', 'false');
    const diff = within(await center().findByRole('region', { name: 'Diff' }));
    fireEvent.click(diff.getByRole('button', { name: 'Close' }));
    expect(await center().findByRole('tab', { name: 'Worktrees' })).toBeVisible();
    expect(gitInspector()).toHaveAttribute('aria-expanded', 'false');
  });

  // A transient checkout failure is not removal; confirmed registry changes reconcile the route.
  it('keeps selection on a failed inventory read, then reconciles removed worktrees and projects', async () => {
    // Arrange a live project with a linked checkout and controllable inventory.
    let inventory = 'ready';
    let removed = false;
    daemon(repo, (url) => {
      if (url.pathname.endsWith('/summary') && removed) return Response.json({ registered: false });
      if (url.pathname.endsWith('/worktrees') && inventory !== 'ready') {
        if (inventory === 'unavailable')
          return Response.json({ error: 'Inventory unavailable' }, { status: 503 });
        return Response.json({
          main_checkout: {
            branch: 'main',
            path: repo.root_path,
            chat_count: 0,
            active_chat_count: 0,
            running_count: 0,
          },
          worktrees: [],
        });
      }
    });
    browse(`${route}?checkout=${linked.id}`, { browser: true });
    await connect();
    await center().findByRole('button', { name: /topic.*2 active chats/i });
    // Act and assert that automatic refresh retains the checkout without a diagnostic.
    inventory = 'unavailable';
    act(() => StubEventSource.instances.at(-1)?.emitEvent('fleet_changed', {}));
    expect(await center().findByText('Data out of date')).toBeVisible();
    expect(center().queryByText('Inventory unavailable')).toBeNull();
    // Act by explicitly refreshing the same inventory.
    fireEvent.click(center().getByRole('button', { name: 'Refresh worktrees' }));
    // Assert the error is surfaced and the URL does not change.
    expect(await center().findByText('Inventory unavailable')).toBeVisible();
    expect(location.search).toContain(`checkout=${linked.id}`);
    // Act by receiving live confirmation of a removed checkout.
    inventory = 'removed';
    act(() => StubEventSource.instances.at(-1)?.emitEvent('workspace_changed', {}));
    // Assert fallback to main, then remove the project itself and observe the redirect.
    await waitFor(() => {
      expect(center().getByRole('button', { name: /main.*Main/ })).toHaveAttribute(
        'aria-current',
        'true',
      );
      expect(location.search).not.toContain('checkout=');
    });
    removed = true;
    act(() => StubEventSource.instances.at(-1)?.emitEvent('workspace_changed', {}));
    await waitFor(() => expect(location.pathname).toBe('/'));
  });

  // A failed summary refresh does not invalidate healthy Git observations.
  it('retries the project summary without rescanning Git', async () => {
    // Arrange
    let failed = false;
    const requests = daemon(repo, (url) =>
      failed && url.pathname.endsWith('/summary')
        ? Response.json({ error: 'Unavailable' }, { status: 500 })
        : undefined,
    );
    browse(route, { browser: true });
    await connect();
    await center().findByRole('tab', { name: 'General' });
    failed = true;
    act(() => StubEventSource.instances.at(-1)?.emitEvent('workspace_changed', {}));
    const retry = await center().findByRole('button', { name: 'Retry' });
    const scans = () =>
      requests.mock.calls.filter(([url]) => String(url).includes('include_status=true')).length;
    const before = scans();
    // Act
    failed = false;
    fireEvent.click(retry);
    // Assert
    await waitFor(() => expect(retry).not.toBeInTheDocument());
    expect(scans()).toBe(before);
  });

  // A slow failed request must not navigate back to the checkout where saving started.
  it('retains the current checkout when an earlier project edit fails', async () => {
    // Arrange
    let finish!: (response: Response) => void;
    const gate = new Promise<Response>((resolve) => {
      finish = resolve;
    });
    daemon(repo, (_url, init) => (init?.method === 'PATCH' ? gate : undefined));
    browse(`${route}?tab=general`, { browser: true });
    await connect();
    fireEvent.change(await center().findByLabelText('Project name'), {
      target: { value: 'Pending' },
    });
    // Act
    fireEvent.click(center().getByRole('button', { name: 'Save' }));
    fireEvent.click(await center().findByRole('button', { name: 'Checkout' }));
    fireEvent.click(
      within(await screen.findByRole('dialog', { name: 'Checkout' })).getByRole('button', {
        name: /topic/,
      }),
    );
    await waitFor(() => expect(location.search).toContain('checkout=w_topic'));
    await act(async () => finish(Response.json({ error: 'Name rejected' }, { status: 400 })));
    // Assert
    await center().findByRole('alert');
    expect(location.search).toContain('checkout=w_topic');
  });

  // Project tabs retain local drafts without prompting.
  it('opens project preferences inline and preserves edits when changing tabs', async () => {
    // Arrange
    daemon(repo);
    browse(route, { browser: true });
    await connect();
    // Act
    fireEvent.click(await center().findByRole('tab', { name: 'General' }));
    fireEvent.change(center().getByLabelText('Project name'), { target: { value: 'Draft' } });
    fireEvent.click(center().getByRole('tab', { name: /Worktrees/ }));
    // Assert
    expect(center().getByRole('button', { name: 'Discard' })).toBeVisible();
    fireEvent.click(center().getByRole('tab', { name: 'General' }));
    expect(center().getByLabelText('Project name')).toHaveValue('Draft');
    expect(location.search).toContain('tab=general');
  });
});
