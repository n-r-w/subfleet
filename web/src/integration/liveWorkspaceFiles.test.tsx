import { act, fireEvent, screen, waitFor, within } from '@testing-library/react';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import type { MonitorDemand } from '../api/types';
import {
  base,
  inspector,
  line,
  openFile,
  openWorkbench,
  row,
  switchMode,
} from '../test/fileBrowser';
import { registerMonitorShellHooks } from '../test/monitorShell';
import { StubEventSource } from '../test/shell';

registerMonitorShellHooks();
beforeEach(() => {
  localStorage.clear();
  sessionStorage.clear();
});

describe('Live Workbench Files', () => {
  // A monitor handshake, hidden dirty hint, and search reconciliation exercise the wire and rendered Files together.
  it('updates exposed Project membership from monitor hints without reading while hidden', async () => {
    // Arrange transport-backed listings, a search, and a live demand ledger.
    let demand: MonitorDemand | undefined;
    let treeReads = 0;
    let created = false;
    let searchReads = 0;
    const decorationReads: { automatic: boolean; paths: string[] }[] = [];
    const visibility = vi.spyOn(document, 'visibilityState', 'get').mockReturnValue('visible');
    openWorkbench({
      override: (url, init) => {
        if (url.pathname.endsWith('/monitor/demand')) {
          demand = JSON.parse(String(init?.body)) as MonitorDemand;
          return Response.json({ revision: demand.revision }, { status: 202 });
        }
        if (url.pathname.endsWith('/files/tree')) {
          treeReads++;
          return Response.json({
            root_path: base,
            path: '',
            truncated: false,
            entries: [
              { kind: 'dir', name: 'src', path: 'src', abs_path: `${base}/src` },
              ...(created
                ? [
                    {
                      kind: 'file',
                      name: 'created.txt',
                      path: 'created.txt',
                      abs_path: `${base}/created.txt`,
                    },
                  ]
                : []),
            ],
          });
        }
        if (url.pathname.endsWith('/files/search')) searchReads++;
        if (url.pathname.endsWith('/file-decorations')) {
          decorationReads.push({
            automatic: url.searchParams.has('automatic'),
            paths: JSON.parse(String(init?.body)).paths,
          });
          return Response.json({ entries: { 'created.txt': { ignored: true } } });
        }
        return undefined;
      },
    });
    await row('src');
    const stream = StubEventSource.instances.at(-1);
    expect(stream?.url).toContain('monitor=true');
    await act(async () => {
      stream?.emitOpen();
      stream?.emitEvent('monitor_ready', { connection_id: 'workbench' });
    });
    await waitFor(() =>
      expect(demand?.interests.some(({ kind }) => kind === 'listing')).toBe(true),
    );
    const emit = (kind: 'listing' | 'search' | 'git', state = 'ready', message?: string) =>
      stream?.emitEvent('monitor_update', {
        revision: demand?.revision,
        items: [
          {
            key: demand?.interests.find((interest) => interest.kind === kind)?.key,
            state,
            dirty: true,
            message,
          },
        ],
      });

    // Act on a Files tick with identical admitted paths.
    await waitFor(() => expect(decorationReads).toHaveLength(1));
    const treeBefore = treeReads;
    await act(async () => emit('listing'));
    await waitFor(() => expect(treeReads).toBe(treeBefore + 1));

    // Assert no scan was scheduled by the listing refresh.
    expect(decorationReads).toHaveLength(1);

    // Act on the later Git tick.
    await act(async () => emit('git'));

    // Assert it schedules the next scan.
    await waitFor(() => expect(decorationReads).toHaveLength(2));
    expect(decorationReads[1]).toEqual({ automatic: true, paths: ['src'] });

    // Act on a listing update that admits a new ignored path.
    created = true;
    await act(async () => emit('listing'));

    // Assert the new path appears and is classified automatically without another Git tick.
    expect(await row('created.txt')).toBeVisible();
    await waitFor(() =>
      expect(decorationReads).toContainEqual({ automatic: true, paths: ['created.txt', 'src'] }),
    );
    await waitFor(async () =>
      expect((await row('created.txt')).parentElement).toHaveAttribute('data-ignored', 'true'),
    );
    fireEvent.click(await row('Search'));
    const filter = inspector().getByRole('textbox', { name: 'Search project files' });
    fireEvent.change(filter, { target: { value: 'main' } });
    await row('main.go');
    await waitFor(() =>
      expect(demand?.interests.map(({ kind }) => kind)).toEqual(
        expect.arrayContaining(['search', 'git']),
      ),
    );
    expect(demand?.interests.some(({ kind }) => kind === 'listing')).toBe(false);

    // Act and assert: a hidden dirty update sends no tree or search request.
    const before = searchReads;
    visibility.mockReturnValue('hidden');
    await act(async () => document.dispatchEvent(new Event('visibilitychange')));
    expect(demand?.visible).toBe(false);
    await act(async () => emit('search'));
    expect(searchReads).toBe(before);

    // Act and assert: visibility returns and one current read preserves the input and truncation.
    visibility.mockReturnValue('visible');
    await act(async () => {
      document.dispatchEvent(new Event('visibilitychange'));
    });
    expect(demand?.visible).toBe(true);
    await act(async () => emit('search', 'partial', 'watch limit reached'));
    await waitFor(() => expect(searchReads).toBe(before + 1));
    expect(filter).toHaveValue('main');
    const list = inspector().getByRole('region', { name: 'Project files' });
    expect(within(list).getByRole('status')).toHaveTextContent('Showing top matches');
    expect(inspector().getByText('Some live updates may be missed')).toBeVisible();
    fireEvent.click(inspector().getByText('Details'));
    expect(inspector().getByText('watch limit reached')).toBeVisible();

    // Act and assert: retry reconciles that view even without a new dirty hint.
    const revision = demand?.revision ?? 0;
    fireEvent.click(inspector().getByRole('button', { name: 'Retry' }));
    await waitFor(() => expect(demand?.revision ?? 0).toBeGreaterThan(revision));
    await waitFor(() => expect(searchReads).toBe(before + 2));
    visibility.mockRestore();
  });

  // A closed Inspector unregisters browsing without discarding local navigation or covering the viewer.
  it('suspends a populated Files search until the Inspector reopens', async () => {
    // Arrange a live search above an expanded tree and open the result in the center.
    let demand: MonitorDemand | undefined;
    const fetch = openWorkbench({
      override: (url, init) => {
        if (!url.pathname.endsWith('/monitor/demand')) return undefined;
        demand = JSON.parse(String(init?.body)) as MonitorDemand;
        return Response.json({ revision: demand.revision }, { status: 202 });
      },
    });
    await openFile('main.go');
    expect(await line(1)).toBeVisible();
    fireEvent.click(await row('Search'));
    const input = inspector().getByRole('textbox', { name: 'Search project files' });
    fireEvent.change(input, { target: { value: 'main' } });
    await row('main.go');
    const stream = StubEventSource.instances.at(-1);
    await act(async () => stream?.emitEvent('monitor_ready', { connection_id: 'inspector' }));
    await waitFor(() => expect(demand?.interests.some(({ kind }) => kind === 'search')).toBe(true));
    const searchReads = () =>
      fetch.mock.calls.filter(([url]) => url.includes('/files/search?')).length;
    const before = searchReads();
    const old = demand;
    const emit = (current: MonitorDemand | undefined) =>
      stream?.emitEvent('monitor_update', {
        revision: current?.revision,
        items: [
          {
            key: current?.interests.find(({ kind }) => kind === 'search')?.key,
            state: 'ready',
            dirty: true,
          },
        ],
      });
    const toggle = screen.getByRole('button', { name: /Activity, Changes/ });

    // Act and assert: closing the Files Inspector drops browsing but keeps the visible source's Git observation.
    await act(async () => fireEvent.click(toggle));
    await waitFor(() =>
      expect(demand?.interests.some(({ kind }) => kind === 'search' || kind === 'listing')).toBe(
        false,
      ),
    );
    expect(demand?.interests.some(({ kind }) => kind === 'git')).toBe(true);
    await act(async () => emit(old));
    expect(searchReads()).toBe(before);
    expect(demand?.interests.some(({ kind }) => kind === 'file')).toBe(true);
    expect(await line(1)).toBeVisible();

    // Act and assert: re-admission reconciles once and leaves both search and tree state intact.
    await act(async () => fireEvent.click(toggle));
    expect(input).toHaveValue('main');
    await waitFor(() => expect(demand?.interests.some(({ kind }) => kind === 'search')).toBe(true));
    await act(async () => emit(demand));
    await waitFor(() => expect(searchReads()).toBe(before + 1));
    fireEvent.click(await row('Search'));
    expect(await row('src')).toHaveAttribute('aria-expanded', 'true');
  });

  // Tree and search disclose decoration failures independently of membership and can retry.
  it.each([false, true])(
    'retains markers and retries decoration errors (search: %s)',
    async (search) => {
      // Arrange a decoration response with useful entries and a Git diagnostic.
      let demand: MonitorDemand | undefined;
      let response: Response;
      const mark = (error?: string) =>
        Response.json({
          entries: { 'src/main.go': { status: 'M' }, src: { folder_status: 'modified' } },
          error,
        });
      response = mark('Ignore check failed');
      openWorkbench({
        override: (url, init) => {
          if (url.pathname.endsWith('/monitor/demand')) {
            demand = JSON.parse(String(init?.body)) as MonitorDemand;
            return Response.json({ revision: demand.revision }, { status: 202 });
          }
          if (url.pathname.endsWith('/file-decorations')) return response.clone();
          return undefined;
        },
      });
      if (search) {
        fireEvent.click(await row('Search'));
        fireEvent.change(inspector().getByRole('textbox', { name: 'Search project files' }), {
          target: { value: 'main' },
        });
      }
      const name = search ? 'main.go' : 'src';
      const marker = search ? 'Modified' : 'Contains modifications';
      const notice = () => inspector().getByText('Git file status may be out of date');
      const retry = () => inspector().getByRole('button', { name: 'Retry' });

      // Assert a partial result retains the returned markers and displays one scoped notice.
      expect(await row(name)).toBeVisible();
      expect(await inspector().findByRole('img', { name: marker })).toBeVisible();
      expect(notice()).toBeVisible();
      response = mark();
      fireEvent.click(retry());
      await waitFor(() =>
        expect(inspector().queryByText('Git file status may be out of date')).toBeNull(),
      );

      // Act on a failed later POST; cached markers are visibly uncertain until a clean retry.
      const stream = StubEventSource.instances.at(-1);
      await act(async () => stream?.emitEvent('monitor_ready', { connection_id: 'decorations' }));
      await waitFor(() => expect(demand?.interests.some(({ kind }) => kind === 'git')).toBe(true));
      response = Response.json({ error: 'Git unavailable' }, { status: 500 });
      await act(async () =>
        stream?.emitEvent('monitor_update', {
          revision: demand?.revision,
          items: [
            {
              key: demand?.interests.find(({ kind }) => kind === 'git')?.key,
              state: 'ready',
              dirty: true,
            },
          ],
        }),
      );
      await waitFor(() => expect(notice()).toBeVisible());
      expect(inspector().getByRole('img', { name: marker })).toBeVisible();
      response = mark();
      fireEvent.click(retry());
      await waitFor(() =>
        expect(inspector().queryByText('Git file status may be out of date')).toBeNull(),
      );
    },
  );

  // Checkout recovery replaces a redundant coverage warning.
  it('shows only checkout recovery when the watched directory is gone', async () => {
    // Arrange
    let demand: MonitorDemand | undefined;
    openWorkbench({
      missing: true,
      override: (url, init) => {
        if (url.pathname.endsWith('/monitor/demand')) {
          demand = JSON.parse(String(init?.body));
          return Response.json({ revision: demand?.revision }, { status: 202 });
        }
      },
    });
    await row('Switch to File system');
    const stream = StubEventSource.instances.at(-1);
    await act(async () => stream?.emitEvent('monitor_ready', { connection_id: 'missing' }));
    const key = () => demand?.interests.find((i) => i.kind === 'listing')?.key;
    await waitFor(() => expect(key()).toBeTruthy());
    // Act
    await act(async () =>
      stream?.emitEvent('monitor_update', {
        revision: demand?.revision,
        items: [{ key: key(), state: 'unavailable', reason: 'target_unavailable' }],
      }),
    );
    // Assert
    expect(inspector().queryByRole('button', { name: 'Retry' })).toBeNull();
    expect(inspector().getByRole('alert')).toBeVisible();
  });

  // Inventory hints received before the first roster settles must reveal new checkouts.
  it('coalesces worktree hints into one trailing roster read', async () => {
    // Arrange
    let demand: MonitorDemand | undefined;
    let reads = 0;
    let settle!: (response: Response) => void;
    const pending = new Promise<Response>((resolve) => {
      settle = resolve;
    });
    const main = { physical_cwd: '/main', branch: 'main' };
    openWorkbench({
      override: (url, init) => {
        if (url.pathname.endsWith('/monitor/demand')) {
          demand = JSON.parse(String(init?.body));
          return Response.json({ revision: demand?.revision }, { status: 202 });
        }
        if (url.pathname.endsWith('/checkouts'))
          return ++reads === 1
            ? pending
            : Response.json({
                workspaces: [
                  main,
                  { worktree_path: '/linked', physical_cwd: '/linked', branch: 'topic' },
                ],
              });
      },
    });
    await row('src');
    const stream = StubEventSource.instances.at(-1);
    await act(async () => stream?.emitEvent('monitor_ready', { connection_id: 'inventory' }));
    const key = () => demand?.interests.find((i) => i.kind === 'worktrees')?.key;
    await waitFor(() => expect(key()).toBeTruthy());
    // Act
    for (let i = 0; i < 2; i++)
      await act(async () =>
        stream?.emitEvent('monitor_update', {
          revision: demand?.revision,
          items: [{ key: key(), state: 'ready', dirty: true }],
        }),
      );
    settle(Response.json({ workspaces: [main] }));
    // Assert
    await inspector().findByRole('button', { name: 'Switch checkout (1)' });
    expect(reads).toBe(2);
  });

  // HEAD changes refresh only the roster, while directory loss and recovery revalidate Files.
  it('reconciles path checkout coverage independently of file content hints', async () => {
    // Arrange
    let demand: MonitorDemand | undefined;
    let branch = 'topic',
      treeReads = 0;
    openWorkbench({
      path: '/tasks/orch-alpha?panel=files&worktree_path=/linked',
      override: (url, init) => {
        if (url.pathname.endsWith('/monitor/demand')) {
          demand = JSON.parse(String(init?.body));
          return Response.json({ revision: demand?.revision }, { status: 202 });
        }
        if (url.pathname.endsWith('/checkouts'))
          return Response.json({
            workspaces: [
              { physical_cwd: '/main', branch: 'main' },
              branch === 'updated'
                ? { physical_cwd: '/linked/sub', root: '/linked', session_ids: ['member'], branch }
                : { physical_cwd: '/linked', worktree_path: '/linked', branch },
            ],
          });
        if (
          url.pathname.endsWith('/files/tree') &&
          url.searchParams.get('worktree_path') === '/linked'
        )
          treeReads++;
      },
    });
    await row('src');
    const stream = StubEventSource.instances.at(-1);
    await act(async () => stream?.emitEvent('monitor_ready', { connection_id: 'checkout' }));
    const interest = () => demand?.interests.find((i) => i.kind === 'checkout');
    await waitFor(() => expect(interest()?.worktree_path).toBe('/linked'));
    const emit = (state: string, dirty = false) =>
      act(async () =>
        stream?.emitEvent('monitor_update', {
          revision: demand?.revision,
          items: [
            {
              key: interest()?.key,
              state,
              dirty,
              reason: state === 'unavailable' ? 'target_unavailable' : undefined,
            },
          ],
        }),
      );
    // Act
    const before = treeReads;
    branch = 'updated';
    await emit('ready', true);
    // Assert
    await inspector().findByText('updated');
    fireEvent.click(inspector().getByRole('button', { name: /Switch checkout/ }));
    const picker = within(await screen.findByRole('dialog', { name: 'Switch checkout' }));
    expect(picker.getByRole('button', { name: /updated/, current: true })).toHaveTextContent(
      '/linked',
    );
    expect(treeReads).toBe(before);
    await emit('unavailable');
    await waitFor(() => expect(treeReads).toBe(before + 1));
    await emit('ready');
    await waitFor(() => expect(treeReads).toBe(before + 2));
  });

  // Host keeps its independent hidden-file preference and only observes the open directory.
  it('monitors one Host folder and preserves Show hidden files', async () => {
    // Arrange a tracking transport and a hidden child returned only on request.
    let demand: MonitorDemand | undefined;
    const fetch = openWorkbench({
      override: (url, init) => {
        if (url.pathname.endsWith('/monitor/demand')) {
          demand = JSON.parse(String(init?.body)) as MonitorDemand;
          return Response.json({ revision: demand.revision }, { status: 202 });
        }
        if (url.pathname.endsWith('/fs/entries') && url.searchParams.get('show_hidden') === 'true')
          return Response.json({
            path: base,
            home_path: '/home/lee',
            is_root: false,
            truncated: false,
            entries: [
              { name: '.local', kind: 'file', path: `${base}/.local`, abs_path: `${base}/.local` },
            ],
          });
        return undefined;
      },
    });
    await row('src');

    // Act by switching to Host and opening the monitoring stream.
    await switchMode('File system');
    expect(await row('host.go')).toBeVisible();
    const stream = StubEventSource.instances.at(-1);
    await act(async () => {
      stream?.emitOpen();
      stream?.emitEvent('monitor_ready', { connection_id: 'host' });
    });

    // Assert narrow demand contains no Project or recursive search interests.
    await waitFor(() =>
      expect(demand?.interests.filter((item) => item.scope === 'host')).toMatchObject([
        { kind: 'listing', scope: 'host', path: base },
      ]),
    );
    expect(demand?.interests.map((item) => item.kind).sort()).toEqual([
      'checkout',
      'listing',
      'worktrees',
    ]);

    // Act and assert: Show hidden files still changes Host membership.
    fireEvent.click(await row('More options'));
    fireEvent.click(await screen.findByRole('menuitem', { name: 'Show hidden files' }));
    expect(await row('.local')).toBeVisible();
    expect(fetch.mock.calls.some(([url]) => url.includes('show_hidden=true'))).toBe(true);
  });

  // Revocation and committed deletion are processed while hidden without a confirming file read.
  it('purges a current file after hidden grant invalidation and retires removed task demand', async () => {
    // Arrange a viewed browser file and a connected monitor.
    let demand: MonitorDemand | undefined;
    let inspections = 0;
    const visible = vi.spyOn(document, 'visibilityState', 'get').mockReturnValue('visible');
    openWorkbench({
      override: (url, init) => {
        if (url.pathname.endsWith('/monitor/demand')) {
          demand = JSON.parse(String(init?.body)) as MonitorDemand;
          return Response.json({ revision: demand.revision }, { status: 202 });
        }
        if (url.pathname.endsWith('/files/open')) inspections++;
        return undefined;
      },
    });
    await openFile('main.go');
    expect(await line(1)).toBeVisible();
    const stream = StubEventSource.instances.at(-1);
    await act(async () => {
      stream?.emitOpen();
      stream?.emitEvent('monitor_ready', { connection_id: 'files' });
    });
    const file = () => demand?.interests.find(({ kind, token }) => kind === 'file' && !!token);
    await waitFor(() => expect(file()).toBeDefined());

    // Act on a grant-invalid frame while the same preview is still open in a hidden page.
    visible.mockReturnValue('hidden');
    await act(async () => document.dispatchEvent(new Event('visibilitychange')));
    await act(async () =>
      stream?.emitEvent('monitor_update', {
        revision: demand?.revision,
        items: [{ key: file()?.key, state: 'unavailable', reason: 'grant_invalid', dirty: true }],
      }),
    );

    // Assert content and demand are retired without reinspection.
    expect(await screen.findByRole('alert')).toHaveAttribute('data-code', 'grant_invalid');
    const stage = within(screen.getByRole('region', { name: 'Inspection' }));
    expect(screen.getByRole('button', { name: 'Back' })).toBeVisible();
    expect(stage.getByRole('button', { name: 'Close' })).toBeVisible();
    expect(inspections).toBe(1);
    expect(file()).toBeUndefined();

    // Act and assert: a committed task removal immediately purges the remaining owner scope.
    await act(async () =>
      stream?.emitEvent('monitor_removed', { items: [{ kind: 'task', task_id: 'orch-alpha' }] }),
    );
    await waitFor(() =>
      expect(demand?.interests.some(({ task_id }) => task_id === 'orch-alpha')).toBe(false),
    );
    expect(screen.queryByRole('button', { name: 'src' })).toBeNull();
    visible.mockRestore();
  });

  // Names are visible while Git classification is pending, including plain-folder browsing.
  it('adds file and collapsed-folder markers without blocking membership or classifying plain folders', async () => {
    // Arrange a pending Git classification and a membership-only directory response.
    let finish!: (response: Response) => void;
    const decorations = new Promise<Response>((resolve) => {
      finish = resolve;
    });
    const fixture = {
      src: { folder_status: 'conflict' },
      modified: { folder_status: 'modified' },
      added: { folder_status: 'added' },
      'u.txt': { status: 'U' },
      'a.txt': { status: 'A' },
      'm.txt': { status: 'M', ignored: true },
      'r.txt': { status: 'R' },
      'c.txt': { status: '!' },
      'ignored.txt': { ignored: true },
    };
    const entries = Object.keys(fixture).map((name) => ({
      kind: name.includes('.') ? 'file' : 'dir',
      name,
      path: name,
      abs_path: `${base}/${name}`,
    }));
    const git = openWorkbench({
      override: (url) => {
        if (/\/files\/(tree|search)$/.test(url.pathname))
          return Response.json({ root_path: base, path: '', entries, truncated: false });
        if (url.pathname.endsWith('/file-decorations')) return decorations;
        return undefined;
      },
    });

    // Assert the rows are usable before any decoration arrives.
    expect(await row('m.txt')).toBeVisible();
    expect(await row('src')).toHaveAttribute('aria-expanded', 'false');
    expect(inspector().queryByRole('img', { name: 'Modified' })).toBeNull();

    // Act by releasing classification and verify its marker vocabulary.
    finish(Response.json({ entries: fixture }));
    for (const [label, marker] of [
      ['Untracked', 'U'],
      ['Added', 'A'],
      ['Modified', 'M'],
      ['Renamed', 'R'],
      ['Conflict', '!'],
    ] as const) {
      expect(await inspector().findByRole('img', { name: label })).toHaveTextContent(marker);
    }
    for (const label of ['Contains conflicts', 'Contains modifications', 'Contains additions']) {
      expect(await inspector().findByRole('img', { name: label })).toBeVisible();
    }
    expect((await row('m.txt')).parentElement).not.toHaveAttribute('data-ignored');
    expect((await row('ignored.txt')).parentElement).toHaveAttribute('data-ignored', 'true');

    // Act and assert that ranked matches carry the same status.
    fireEvent.click(await row('Search'));
    fireEvent.change(inspector().getByRole('textbox', { name: 'Search project files' }), {
      target: { value: 'm' },
    });
    await waitFor(() =>
      expect(git.mock.calls.some(([url]) => url.includes('/files/search?'))).toBe(true),
    );
    expect(await inspector().findByRole('img', { name: 'Modified' })).toBeVisible();
  });

  // Plain Project folders browse and monitor text files without requesting Git coverage.
  it('opens a file in a plain Project folder without requesting Git coverage', async () => {
    // Arrange a non-Git registered Files owner and capture demand sent to the monitor.
    let demand: MonitorDemand | undefined;
    const fetch = openWorkbench({
      git: false,
      override: (url, init) => {
        if (!url.pathname.endsWith('/monitor/demand')) return undefined;
        demand = JSON.parse(String(init?.body)) as MonitorDemand;
        return Response.json({ revision: demand.revision }, { status: 202 });
      },
    });

    // Act by opening a child file and admitting the current visible demand.
    await openFile('main.go');
    expect(await line(1)).toBeVisible();
    const stream = StubEventSource.instances.at(-1);
    await act(async () => stream?.emitEvent('monitor_ready', { connection_id: 'plain-files' }));

    // Assert file and listing coverage are requested without a Git watch or decoration scan.
    await waitFor(() =>
      expect(demand?.interests.map(({ kind }) => kind)).toEqual(
        expect.arrayContaining(['file', 'listing']),
      ),
    );
    expect(demand?.interests.some(({ kind }) => kind === 'git')).toBe(false);
    expect(await row('ignored.txt')).toBeVisible();
    expect(fetch.mock.calls.some(([url]) => url.endsWith('/file-decorations'))).toBe(false);
  });
});
