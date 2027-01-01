import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { act, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { afterEach, beforeEach, expect, it, onTestFinished, vi } from 'vitest';
import type { WebTerminalListResponse, WebTerminalSession } from '../../api/types';
import TerminalPane from './TerminalPane';

const xterm = vi.hoisted(() => ({
  fit: vi.fn(),
  instances: [] as Array<{
    options: { theme?: { background: string }; cursorInactiveStyle?: string };
    cols: number;
    rows: number;
    write: ReturnType<typeof vi.fn>;
    reset: ReturnType<typeof vi.fn>;
    paste: ReturnType<typeof vi.fn>;
    data?: (input: string) => void;
    binary?: (input: string) => void;
    key?: (event: KeyboardEvent) => boolean;
  }>,
}));
vi.mock('@xterm/xterm', () => ({
  Terminal: class {
    cols = 80;
    rows = 24;
    write = vi.fn((_data: string | Uint8Array, callback?: () => void) => callback?.());
    reset = vi.fn();
    paste = vi.fn();
    data?: (input: string) => void;
    binary?: (input: string) => void;
    key?: (event: KeyboardEvent) => boolean;
    constructor(public options: { theme?: { background: string } }) {
      xterm.instances.push(this);
    }
    input = document.createElement('textarea');
    open(host: HTMLElement) {
      this.input.setAttribute('aria-label', 'Terminal input');
      host.append(this.input);
    }
    focus() {
      this.input.focus();
    }
    dispose() {
      this.input.remove();
    }
    loadAddon() {}
    hasSelection() {
      return true;
    }
    getSelection() {
      return 'shell output';
    }
    attachCustomKeyEventHandler(handler: (event: KeyboardEvent) => boolean) {
      this.key = handler;
    }
    onData(handler: (input: string) => void) {
      this.data = handler;
      return { dispose() {} };
    }
    onBinary(handler: (input: string) => void) {
      this.binary = handler;
      return { dispose() {} };
    }
  },
}));
vi.mock('@xterm/addon-fit', () => ({
  FitAddon: class {
    fit() {
      xterm.fit();
    }
  },
}));
vi.mock('@xterm/addon-web-links', () => ({ WebLinksAddon: class {} }));

class Socket extends EventTarget {
  static OPEN = 1;
  static instances: Socket[] = [];
  binaryType?: string;
  readyState = Socket.OPEN;
  send = vi.fn();
  close = vi.fn();
  constructor(public url: string) {
    super();
    Socket.instances.push(this);
  }
  message(data: string | ArrayBuffer) {
    this.dispatchEvent(new MessageEvent('message', { data }));
  }
}

let resize: ResizeObserverCallback;
let scopes: Record<string, WebTerminalListResponse> & { chat: WebTerminalListResponse };
const post =
  vi.fn<(task: string, branch?: string, cols?: number, rows?: number) => Promise<Response>>();
const remove = vi.fn<(id: string) => Promise<Response>>();

// A missing fixture or connection should fail before making further assertions.
function required<T>(value: T | undefined): T {
  if (value === undefined) throw new Error('Missing fixture or connection');
  return value;
}

function session(id: string, cwd = '/home/me/tree'): WebTerminalSession {
  return {
    id,
    cwd,
    title: `Shell ${id}`,
    shell: 'sh',
    status: 'running',
    created_at: '',
  };
}

beforeEach(() => {
  xterm.instances.length = 0;
  Socket.instances.length = 0;
  scopes = { chat: { cwd: '/home/me/tree', sessions: [] } };
  vi.stubGlobal('WebSocket', Socket);
  vi.stubGlobal(
    'ResizeObserver',
    class {
      constructor(callback: ResizeObserverCallback) {
        resize = callback;
      }
      observe() {}
      disconnect() {}
    },
  );
  post.mockReset().mockImplementation(async (task, branch) => {
    const scope = required(scopes[branch ?? task]);
    const tab = session(String(post.mock.calls.length), scope.cwd);
    scope.sessions.push(tab);
    return Response.json(tab, { status: 201 });
  });
  remove.mockReset().mockImplementation(async (id) => {
    for (const scope of Object.values(scopes))
      scope.sessions = scope.sessions.filter((tab) => tab.id !== id);
    return new Response(null, { status: 204 });
  });
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input, init) => {
      const url = new URL(String(input), location.origin);
      const task = url.pathname.split('/').at(-2) ?? '';
      if (init?.method === 'POST') {
        const body = JSON.parse(String(init.body));
        return post(task, body.session_id ?? body.worktree_id, body.cols, body.rows);
      }
      if (init?.method === 'DELETE') return remove(required(url.pathname.split('/').at(-1)));
      return Response.json(
        scopes[url.searchParams.get('session_id') ?? url.searchParams.get('worktree_id') ?? task],
      );
    }),
  );
});
afterEach(() => vi.unstubAllGlobals());

function workbench(onSessionsEmpty?: () => void) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const emptiedScopes = new Set<string>();
  const view = (taskId = 'chat', sessionId?: string, themeMode: 'dark' | 'light' = 'dark') => (
    <QueryClientProvider client={client}>
      <TerminalPane
        target={
          taskId === 'project'
            ? { kind: 'project', projectKey: taskId, worktreeId: sessionId }
            : { kind: 'task', taskId, sessionId }
        }
        {...{ themeMode, emptiedScopes, onSessionsEmpty }}
        homePath="/home/me"
      />
    </QueryClientProvider>
  );
  return { ...render(view()), view, client };
}

// A hidden terminal connects with a valid grid without asking xterm to fit a zero-sized host.
it('advertises the last grid while the viewport is hidden', async () => {
  // Arrange a live shell and a zero-sized host (the DOM fixture has no layout).
  scopes.chat.sessions.push(session('hidden'));
  xterm.fit.mockClear();
  xterm.fit.mockImplementation(() => {
    const term = required(xterm.instances.at(-1));
    term.cols = 1;
    term.rows = 1;
  });
  onTestFinished(() => {
    xterm.fit.mockReset();
  });

  // Act by attaching the viewport.
  workbench();
  await waitFor(() => expect(Socket.instances).toHaveLength(1));

  // Assert that hidden layout cannot change the advertised dimensions.
  const url = new URL(required(Socket.instances[0]).url);
  expect(url.searchParams.get('cols')).toBe('80');
  expect(url.searchParams.get('rows')).toBe('24');
});

// A fresh scope starts once; tab selection and explicit termination are independent.
it('starts, switches, and closes shells without respawning an explicitly emptied scope', async () => {
  // Arrange a branch alias for the chat worktree.
  scopes.branch = scopes.chat;
  scopes.project = scopes.chat;
  const revealed = vi.fn<(this: HTMLElement, options: ScrollIntoViewOptions) => void>();
  const originalScroll = Object.getOwnPropertyDescriptor(HTMLElement.prototype, 'scrollIntoView');
  Object.defineProperty(HTMLElement.prototype, 'scrollIntoView', {
    configurable: true,
    value: revealed,
  });
  onTestFinished(() => {
    if (originalScroll)
      Object.defineProperty(HTMLElement.prototype, 'scrollIntoView', originalScroll);
    else Reflect.deleteProperty(HTMLElement.prototype, 'scrollIntoView');
  });
  const onSessionsEmpty = vi.fn();
  const work = workbench(onSessionsEmpty);

  // Act and assert: opening an empty scope starts a shell and abbreviates the cwd.
  await screen.findByRole('button', { name: /Shell 1.*running/i });
  expect(post).toHaveBeenCalledExactlyOnceWith('chat', undefined, 80, 24);
  expect(screen.getByText('~/tree')).toHaveAttribute('title', '/home/me/tree');
  await waitFor(() => expect(Socket.instances.at(-1)?.url).toContain('/1/ws?cols=80&rows=24'));
  const firstSocket = Socket.instances.at(-1);
  expect(onSessionsEmpty).not.toHaveBeenCalled();

  // Act and assert: create and select a second tab, then return to the first.
  fireEvent.click(screen.getByRole('button', { name: 'New terminal tab' }));
  const second = await screen.findByRole('button', { name: /Shell 2.*running/i });
  expect(second).toHaveAttribute('aria-pressed', 'true');
  await waitFor(() => expect(revealed.mock.contexts.at(-1)).toBe(second));
  expect(revealed).toHaveBeenLastCalledWith({ block: 'nearest', inline: 'nearest' });
  await waitFor(() => expect(Socket.instances.at(-1)?.url).toContain('/2/ws'));
  const activeSocket = required(Socket.instances.at(-1));
  second.focus();
  act(() => activeSocket.dispatchEvent(new Event('open')));
  expect(second).toHaveFocus();
  act(() => activeSocket.message('{"type":"replay_end"}'));
  expect(screen.getByRole('textbox', { name: 'Terminal input' })).toHaveFocus();
  expect(firstSocket?.close).toHaveBeenCalledOnce();
  fireEvent.click(screen.getByRole('button', { name: /Shell 1.*running/i }));
  await waitFor(() => expect(Socket.instances.at(-1)?.url).toContain('/1/ws'));

  // Act and assert: close both, then enter the same scope via its branch.
  fireEvent.click(screen.getByRole('button', { name: 'Close Shell 2' }));
  await waitFor(() => expect(screen.queryByRole('button', { name: 'Close Shell 2' })).toBeNull());
  expect(onSessionsEmpty).not.toHaveBeenCalled();
  fireEvent.click(screen.getByRole('button', { name: 'Close Shell 1' }));
  await screen.findByText('No terminal sessions open in this worktree.');
  expect(onSessionsEmpty).toHaveBeenCalledOnce();
  expect(screen.queryByRole('group', { name: 'Terminal sessions' })).not.toBeInTheDocument();
  expect(screen.queryByRole('button', { name: 'New terminal tab' })).not.toBeInTheDocument();
  expect(remove.mock.calls).toEqual([['2'], ['1']]);
  work.rerender(work.view('project'));
  await screen.findByRole('button', { name: 'New terminal' });
  expect(post).toHaveBeenCalledTimes(2);
  work.rerender(work.view('chat', 'branch'));
  fireEvent.click(await screen.findByRole('button', { name: 'New terminal' }));
  await screen.findByRole('button', { name: /Shell 3.*running/i });
  expect(post).toHaveBeenCalledTimes(3);
  expect(post).toHaveBeenLastCalledWith('chat', 'branch', 80, 24);
});

// Unclassified failures expose diagnostics only after an explicit retry.
it('keeps automatic terminal failures neutral until retry', async () => {
  // Arrange
  vi.stubGlobal('fetch', async () =>
    Response.json({ error: 'upstream unavailable' }, { status: 503 }),
  );
  // Act
  workbench();
  const retry = await screen.findByRole('button', { name: 'Retry' });
  // Assert
  expect(screen.queryByText(/upstream unavailable/)).toBeNull();
  fireEvent.click(retry);
  expect(await screen.findByRole('alert')).toHaveTextContent('upstream unavailable');
});

// Losing a checkout keeps retained shells closable without allowing a new one.
it('closes the last shell while listing is unavailable', async () => {
  // Arrange
  scopes.chat.sessions.push(session('retained'));
  const { client } = workbench();
  const close = await screen.findByRole('button', { name: 'Close Shell retained' });
  const normal = globalThis.fetch;
  vi.stubGlobal('fetch', (input: RequestInfo | URL, init?: RequestInit) =>
    init?.method === 'DELETE'
      ? normal(input, init)
      : Promise.resolve(
          Response.json(
            { code: 'missing_directory', error: 'Directory disappeared' },
            { status: 422 },
          ),
        ),
  );
  // Act
  await client.invalidateQueries({ queryKey: ['webTerminals'] });
  // Assert
  expect(await screen.findByText('Terminal unavailable')).toBeVisible();
  expect(screen.getByRole('alert')).toBeVisible();
  expect(screen.getByRole('button', { name: 'Retry' })).toBeEnabled();
  expect(screen.getByText('Directory disappeared')).not.toBeVisible();
  expect(screen.getByRole('button', { name: 'New terminal tab' })).toBeDisabled();
  fireEvent.click(close);
  await waitFor(() => expect(close).not.toBeInTheDocument());
  expect(post).not.toHaveBeenCalled();
});
// Launch eligibility does not hide existing daemon sessions or allow new ones.
it.each([false, true])(
  'reports launch unavailability with existing tabs = %s',
  async (existing) => {
    // Arrange an unavailable worktree with optional retained shell state.
    const diagnostic = 'Checkout was removed\nNo such file or directory';
    scopes.chat.launch_error = { code: 'missing_directory', error: diagnostic };
    if (existing) scopes.chat.sessions.push(session('retained'));

    // Act by opening Terminal.
    workbench();

    // Assert the inline error and that a retained tab can still be closed.
    const alert = await screen.findByRole('alert');
    expect(alert).toBeVisible();
    expect(screen.getByText(/Checkout was removed/)).not.toBeVisible();
    expect(alert).toHaveTextContent('Checkout was removed');
    expect(alert).toHaveTextContent('No such file or directory');
    expect(post).not.toHaveBeenCalled();
    if (existing) {
      expect(screen.getByRole('button', { name: 'New terminal tab' })).toBeDisabled();
      const close = screen.getByRole('button', { name: 'Close Shell retained' });
      // Act and assert: a failed close reports its own error alongside launch unavailability.
      remove.mockResolvedValueOnce(
        Response.json({ error: 'Could not stop shell' }, { status: 500 }),
      );
      fireEvent.click(close);
      expect(await screen.findByText('Could not stop shell')).toBeVisible();
      expect(alert).toHaveTextContent('Checkout was removed');

      // Act and assert: a subsequent successful close leaves the unavailable empty state.
      fireEvent.click(close);
      await waitFor(() => expect(close).not.toBeInTheDocument());
      expect(await screen.findByText('Terminal unavailable')).toBeVisible();
    } else {
      expect(screen.getByText('Terminal unavailable')).toBeVisible();
      expect(screen.queryByRole('group', { name: 'Terminal sessions' })).not.toBeInTheDocument();
      expect(screen.queryByRole('button', { name: /New terminal/ })).not.toBeInTheDocument();
      expect(Socket.instances).toHaveLength(0);
    }
  },
);

// A POST can finish after navigation without attaching in another chat.
it('keeps late auto-start results in their original scope', async () => {
  // Arrange a delayed shell creation and another chat with an existing shell.
  let finish: (response: Response) => void = () => {
    throw new Error('Missing pending POST');
  };
  post.mockImplementationOnce(
    () =>
      new Promise((resolve) => {
        finish = resolve;
      }),
  );
  scopes.other = { cwd: '/other', sessions: [session('other', '/other')] };
  const work = workbench();
  await waitFor(() => expect(post).toHaveBeenCalledOnce());

  // Act by switching scopes before receiving the old creation response.
  work.rerender(work.view('other'));
  await screen.findByRole('button', { name: /Shell other.*running/i });
  const old = session('old');
  scopes.chat.sessions.push(old);
  await act(async () => finish(Response.json(old, { status: 201 })));

  // Assert only this chat attaches and the original terminal can be rediscovered.
  expect(screen.queryByRole('button', { name: /Shell old.*running/i })).toBeNull();
  expect(Socket.instances.every((socket) => socket.url.includes('/other/ws'))).toBe(true);
  work.rerender(work.view());
  await screen.findByRole('button', { name: /Shell old.*running/i });
  expect(post).toHaveBeenCalledOnce();
});

// A project cannot submit another create while a chat starts the first terminal at the same cwd.
it('shares the create lock across project and chat aliases', async () => {
  // Arrange a pending create and a project checkout at the same physical path.
  scopes.project = scopes.chat;
  let finish!: (response: Response) => void;
  post.mockImplementationOnce(
    () =>
      new Promise((resolve) => {
        finish = resolve;
      }),
  );
  const work = workbench();
  await waitFor(() => expect(post).toHaveBeenCalledOnce());

  // Act by entering the alias and allowing its first empty list to settle.
  work.rerender(work.view('project'));
  await waitFor(() =>
    expect(vi.mocked(globalThis.fetch)).toHaveBeenCalledWith(
      '/api/v1/web/projects/project/terminals',
      expect.anything(),
    ),
  );
  await act(async () => {});

  // Assert that the first mutation still holds the canonical scope's lock.
  expect(post).toHaveBeenCalledOnce();
  expect(screen.queryByRole('group', { name: 'Terminal sessions' })).not.toBeInTheDocument();

  // Act by completing the chat's launch; the project must attach to that same shell.
  const created = session('shared');
  scopes.chat.sessions.push(created);
  await act(async () => finish(Response.json(created, { status: 201 })));
  expect(await screen.findByRole('button', { name: /Shell shared.*running/i })).toBeVisible();
  expect(post).toHaveBeenCalledOnce();
});

// Re-entering via a project checkout cannot act on a read predating a chat's in-flight create.
it('refreshes a pending alias read after creation commits', async () => {
  // Arrange a pending POST and an alias GET that will return the earlier, empty list.
  scopes.worktree = scopes.chat;
  const fetch = vi.mocked(globalThis.fetch);
  const fetchDefault = fetch.getMockImplementation();
  const reads = vi.fn();
  let staleList: (response: Response) => void = () => {
    throw new Error('Missing alias GET');
  };
  fetch.mockImplementation(async (input, init) => {
    if (
      String(input).endsWith('/projects/project/terminals?worktree_id=worktree') &&
      !reads.mock.calls.length
    ) {
      reads();
      return new Promise((resolve) => {
        staleList = resolve;
      });
    }
    return required(fetchDefault)(input, init);
  });
  let commit: (response: Response) => void = () => {
    throw new Error('Missing pending POST');
  };
  post.mockImplementationOnce(
    () =>
      new Promise((resolve) => {
        commit = resolve;
      }),
  );
  const work = workbench();
  await waitFor(() => expect(post).toHaveBeenCalledOnce());

  // Act by entering the alias and committing the first shell before the stale read resolves.
  work.rerender(work.view('project', 'worktree'));
  await waitFor(() => expect(reads).toHaveBeenCalledOnce());
  const created = session('original');
  scopes.chat.sessions.push(created);
  await act(async () => commit(Response.json(created, { status: 201 })));
  await act(async () => staleList(Response.json({ cwd: created.cwd, sessions: [] })));

  // Assert the alias sees the created shell without starting another one.
  await screen.findByRole('button', { name: /Shell original.*running/i });
  expect(post).toHaveBeenCalledOnce();
});

// Replay, input, and resize use the framing expected by the daemon.
it('handles binary frames, resize, theme sync, reconnect and exit without losing scrollback', async () => {
  // Arrange a live session and wait for attachment.
  scopes.chat.sessions.push(session('live'));
  document.documentElement.style.setProperty('--sf-code-bg', '#0b0e14');
  const work = workbench();
  await waitFor(() => expect(Socket.instances).toHaveLength(1));
  const link = required(Socket.instances[0]);
  const term = required(xterm.instances[0]);
  expect(link.binaryType).toBe('arraybuffer');
  expect(term.options.theme?.background).toBe('#0b0e14');

  // Act and assert: empty replay opens input immediately, then output and input stream normally.
  term.write.withImplementation(
    () => undefined,
    () => {
      act(() => link.message('{"type":"replay_end"}'));
      term.data?.('é');
      term.binary?.('\u00ff');
    },
  );
  expect(link.send.mock.calls.map(([frame]) => Array.from(frame))).toEqual([[195, 169], [255]]);
  const bytes = Uint8Array.of(0x1b, 0x5b, 0x6d);
  act(() => link.message(bytes.buffer));
  expect(term.write).toHaveBeenCalledWith(bytes);

  // Act and assert: resize a visible host without recreating the socket.
  const host = required(
    screen.getByRole('textbox', { name: 'Terminal input' }).parentElement ?? undefined,
  );
  const size = { width: 800, height: 480 };
  Object.defineProperties(host, {
    clientWidth: { get: () => size.width },
    clientHeight: { get: () => size.height },
  });
  term.cols = 104;
  term.rows = 31;
  act(() => Reflect.apply(resize, null, [[], null]));
  await waitFor(() =>
    expect(link.send).toHaveBeenLastCalledWith('{"type":"resize","cols":104,"rows":31}'),
  );
  document.documentElement.style.setProperty('--sf-code-bg', '#f6f8fa');
  work.rerender(work.view('chat', undefined, 'light'));
  await waitFor(() => expect(term.options.theme?.background).toBe('#f6f8fa'));
  document.documentElement.style.removeProperty('--sf-code-bg');
  expect(Socket.instances).toHaveLength(1);

  // Act and assert: reconnect while hidden, retaining the last visible grid.
  size.width = 0;
  size.height = 0;
  term.cols = 1;
  term.rows = 1;
  act(() => link.dispatchEvent(new Event('close')));
  fireEvent.click(screen.getByRole('button', { name: 'Reconnect' }));
  await waitFor(() => expect(Socket.instances).toHaveLength(2));
  expect(term.reset).toHaveBeenCalledOnce();
  const reconnected = required(Socket.instances[1]);
  expect(reconnected.url).toContain('?cols=104&rows=31');
  const readsBeforeReplacement = vi.mocked(globalThis.fetch).mock.calls.length;
  act(() => reconnected.message('{"type":"error","error":"Attachment replaced"}'));
  expect(screen.getByRole('alert')).toHaveTextContent('Attachment replaced');
  expect(vi.mocked(globalThis.fetch)).toHaveBeenCalledTimes(readsBeforeReplacement);
  fireEvent.click(screen.getByRole('button', { name: 'Reconnect' }));
  await waitFor(() => expect(Socket.instances).toHaveLength(3));

  // Act and assert: keep output and present the exit code and its controls.
  const attached = required(Socket.instances[2]);
  scopes.chat.sessions = [{ ...required(scopes.chat.sessions[0]), status: 'exited', exit_code: 7 }];
  act(() => {
    attached.message(bytes.buffer);
    attached.message('{"type":"replay_end"}');
    attached.message('{"type":"exit","exit_code":7}');
  });
  expect(attached.close).toHaveBeenCalledOnce();
  act(() => attached.dispatchEvent(new Event('close')));
  expect(screen.getByText('Process exited with code 7')).toBeVisible();
  expect(term.options.cursorInactiveStyle).toBe('none');
  expect(term.write).toHaveBeenLastCalledWith('\x1b[?25l');
  expect(await screen.findByRole('button', { name: /Shell live.*exited/i })).toBeVisible();
  await waitFor(() =>
    expect(vi.mocked(globalThis.fetch)).toHaveBeenCalledTimes(readsBeforeReplacement + 1),
  );
  expect(screen.getByRole('button', { name: 'New tab' })).toBeEnabled();
  expect(screen.getByRole('button', { name: 'Close' })).toBeEnabled();
  expect(screen.queryByRole('button', { name: 'Reconnect' })).toBeNull();
  expect(term.reset).toHaveBeenCalledTimes(2);
});

// Historical enquiries cannot write to the shell, but live enquiries and user input can.
it('suppresses xterm replies until the replay write has drained', async () => {
  // Arrange a live session and defer xterm's completion callback as the real parser can.
  scopes.chat.sessions.push(session('live'));
  workbench();
  await waitFor(() => expect(Socket.instances).toHaveLength(1));
  const link = required(Socket.instances[0]);
  const term = required(xterm.instances[0]);
  let done: (() => void) | undefined;
  term.write.mockImplementation((_bytes, callback?: () => void) => {
    done = callback;
  });

  // Act by opening the socket, then receiving history and simulating replies from the pending parse.
  const input = screen.getByRole('textbox', { name: 'Terminal input' });
  act(() => link.dispatchEvent(new Event('open')));
  expect(document.body).toHaveFocus();
  act(() => link.message(Uint8Array.of(0x1b, 0x5b, 0x36, 0x6e).buffer));
  term.data?.('\x1b[1;1R');
  act(() => link.message('{"type":"replay_end"}'));
  term.data?.('\x1b[1;1R');
  term.binary?.('\u00ff');

  // Assert neither focus nor historical replies move to the shell before parsing completes.
  expect(document.body).toHaveFocus();
  expect(link.send).not.toHaveBeenCalled();

  // Act and assert that completing replay focuses xterm and restores ordinary stdin.
  act(required(done));
  expect(input).toHaveFocus();
  term.data?.('ls\n');
  term.data?.('\x1b[1;1R');
  term.binary?.('\u00ff');
  const encoder = new TextEncoder();
  expect(link.send.mock.calls).toEqual([
    [encoder.encode('ls\n')],
    [encoder.encode('\x1b[1;1R')],
    [Uint8Array.of(255)],
  ]);
});

// A user who starts typing elsewhere while attaching keeps keyboard focus.
it.each([false, true])(
  'preserves outside focus when replay has history = %s',
  async (hasReplay) => {
    // Arrange a pending attachment and an editor outside the terminal.
    scopes.chat.sessions.push(session('live'));
    render(<input type="search" aria-label="Search chat" />);
    workbench();
    await waitFor(() => expect(Socket.instances).toHaveLength(1));
    const link = required(Socket.instances[0]);
    const term = required(xterm.instances[0]);
    const search = screen.getByRole('searchbox', { name: 'Search chat' });
    let done: (() => void) | undefined;
    term.write.mockImplementation((_bytes, callback?: () => void) => {
      done = callback;
    });

    // Act by focusing search while loading or while xterm is still parsing history.
    if (hasReplay) {
      act(() => {
        link.dispatchEvent(new Event('open'));
        link.message(Uint8Array.of(65).buffer);
        link.message('{"type":"replay_end"}');
      });
      search.focus();
      act(required(done));
    } else {
      search.focus();
      act(() => {
        link.dispatchEvent(new Event('open'));
        link.message('{"type":"replay_end"}');
      });
    }

    // Assert search keeps focus and the terminal accepts input once explicitly focused.
    expect(search).toHaveFocus();
    screen.getByRole('textbox', { name: 'Terminal input' }).focus();
    term.data?.('ls\n');
    expect(link.send).toHaveBeenCalledExactlyOnceWith(new TextEncoder().encode('ls\n'));
  },
);

// REST exit metadata cannot prove that the connection delivered the retained output.
it('offers reconnect if an exited tab disconnects before its exit frame', async () => {
  // Arrange a tab already reported as exited by REST.
  scopes.chat.sessions.push({ ...session('retained'), status: 'exited', exit_code: 7 });
  workbench();
  await waitFor(() => expect(Socket.instances).toHaveLength(1));
  const first = required(Socket.instances[0]);
  const term = required(xterm.instances[0]);
  expect(screen.getByText('Process exited with code 7')).toBeVisible();
  expect(term.options.cursorInactiveStyle).toBe('none');
  expect(term.write).toHaveBeenLastCalledWith('\x1b[?25l');

  expect(first.close).not.toHaveBeenCalled();

  // Act by opening and losing the connection before replay completes.
  act(() => {
    first.dispatchEvent(new Event('open'));
    first.dispatchEvent(new Event('close'));
  });

  // Assert that exit metadata leaves reconnect available and the tab does not take input focus.
  const retry = screen.getByRole('button', { name: 'Reconnect' });
  expect(screen.getByRole('textbox', { name: 'Terminal input' })).not.toHaveFocus();

  // Act by retrying and completing replay, including the exit control frame.
  fireEvent.click(retry);
  await waitFor(() => expect(Socket.instances).toHaveLength(2));
  const second = required(Socket.instances[1]);
  const replay = Uint8Array.from('retained output', (char) => char.charCodeAt(0));
  act(() => {
    second.message(replay.buffer);
    second.message('{"type":"replay_end"}');
    second.message('{"type":"exit","exit_code":7}');
  });
  expect(second.close).toHaveBeenCalledOnce();
  act(() => second.dispatchEvent(new Event('close')));

  // Assert that output was rendered and the confirmed exit leaves no warning or stdin forwarding.
  expect(term.write).toHaveBeenCalledWith(replay);
  expect(term.write).toHaveBeenLastCalledWith('\x1b[?25l');
  expect(term.options.cursorInactiveStyle).toBe('none');
  expect(screen.queryByRole('button', { name: 'Reconnect' })).not.toBeInTheDocument();
  term.data?.('ignored');
  expect(second.send).not.toHaveBeenCalled();
});

// An inactive shell can exit without replacing the selected tab or its attachment.
it('polls only while another tab is running', async () => {
  // Arrange an active shell and another running tab whose next list update reports an exit.
  vi.useFakeTimers();
  try {
    scopes.chat.sessions.push(session('active'), session('background'));
    const advance = async (ms: number) => {
      await act(async () => vi.advanceTimersByTimeAsync(ms));
    };
    workbench();
    await advance(100);
    const active = screen.getByRole('button', { name: /Shell active.*running/i });
    expect(screen.getByRole('button', { name: /Shell background.*running/i })).toBeVisible();
    const link = required(Socket.instances[0]);

    // Act at the next interval and assert only the inactive tab's status changes.
    scopes.chat.sessions[1] = { ...session('background'), status: 'exited', exit_code: 7 };
    await advance(4000);
    expect(screen.getByRole('button', { name: /Shell background.*exited/i })).toBeVisible();
    expect(active).toHaveAttribute('aria-pressed', 'true');
    expect(Socket.instances).toEqual([link]);
    expect(link.close).not.toHaveBeenCalled();

    // Act at later intervals and assert no more requests are needed once only the active tab runs.
    expect(fetch).toHaveBeenCalledTimes(2);
    await advance(8000);
    expect(fetch).toHaveBeenCalledTimes(2);
  } finally {
    vi.useRealTimers();
  }
});

// Clipboard chords stay out of stdin without consuming ordinary shell keys.
it('uses the Clipboard API where possible and lets native paste proceed without it', async () => {
  // Arrange a live terminal and async clipboard.
  scopes.chat.sessions.push(session('clip'));
  const readText = vi.fn(async () => 'pasted text');
  const writeText = vi.fn(async () => undefined);
  const clipboard = vi.fn((): Pick<Clipboard, 'readText' | 'writeText'> | undefined => ({
    readText,
    writeText,
  }));
  Object.defineProperty(navigator, 'clipboard', { configurable: true, get: clipboard });
  workbench();
  await waitFor(() => expect(Socket.instances).toHaveLength(1));
  const { key, paste } = required(xterm.instances[0]);
  const press = (value: string, modifiers: KeyboardEventInit = {}) => {
    const event = new KeyboardEvent('keydown', { key: value, cancelable: true, ...modifiers });
    return { accepted: key?.(event), prevented: event.defaultPrevented };
  };

  // Act and assert the modified copy/paste actions and the plain-HTTP paste fallback.
  try {
    expect(press('C', { ctrlKey: true, shiftKey: true })).toEqual({
      accepted: false,
      prevented: true,
    });
    expect(writeText).toHaveBeenCalledWith('shell output');
    expect(press('v', { metaKey: true })).toEqual({ accepted: false, prevented: true });
    await waitFor(() => expect(paste).toHaveBeenCalledWith('pasted text'));
    clipboard.mockReturnValue(undefined);
    expect(press('V', { ctrlKey: true, shiftKey: true })).toEqual({
      accepted: false,
      prevented: false,
    });
    for (const value of ['c', 'd', 'r'])
      expect(press(value, { ctrlKey: true }).accepted).toBe(true);
    for (const value of ['Escape', 'Tab']) expect(press(value).accepted).toBe(true);
    expect(required(Socket.instances[0]).send).not.toHaveBeenCalled();
  } finally {
    Reflect.deleteProperty(navigator, 'clipboard');
  }
});
