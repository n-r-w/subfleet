import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { act, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { App as AntApp } from 'antd';
import { MemoryRouter } from 'react-router';
import { afterEach, describe, expect, it, vi } from 'vitest';
import type {
  TranscriptEntry,
  TranscriptFileLink,
  WebFileResponse,
  WebSessionDetail,
} from '../../api/types';
import { renderDiagram } from '../../markdown/engines';
import { NavigationHistoryProvider } from '../../state/NavigationHistoryContext';
import { createSessionDetailCache } from '../../state/sessionCache';
import { useReview } from '../../state/useReview';
import { transcriptHistory } from '../../test/transcript';
import { CenterInspectionStage } from './CenterInspectionStage';

vi.mock('../../markdown/engines', () => ({ renderDiagram: vi.fn(), renderMath: vi.fn() }));

const moduleLoads = vi.hoisted(() => ({ count: 0, fail: true, real: false }));
vi.mock('./FileViewer', async (importOriginal) => {
  moduleLoads.count++;
  const { FileViewer } = await importOriginal<typeof import('./FileViewer')>();
  return {
    FileViewer: (props: Parameters<typeof FileViewer>[0]) => {
      if (moduleLoads.real) return <FileViewer {...props} />;
      if (moduleLoads.fail) throw new Error('viewer unavailable');
      return <output aria-label="Resolved grant">{props.token}</output>;
    },
  };
});

// Supplies a real review location and a workbench control for opening its inspection stage.
function Harness() {
  const review = useReview('t1', 's1');
  return (
    <>
      <button
        type="button"
        onClick={() =>
          review.openFile({
            token: 'grant',
            sourceRef: { kind: 'session', cursor: 1, slot: 0, rawTarget: 'x' },
          })
        }
      >
        Open file
      </button>
      <CenterInspectionStage review={review} sessionId="s1" />
    </>
  );
}

// The stage has no viewer code until opened, and can be closed after a viewer failure.
it('defers viewer code and keeps Back available on failure', async () => {
  // Arrange a resolved file link on a transcript and a viewer module that cannot render.
  const session = createSessionDetailCache({
    cursor: 1,
    has_before: false,
    count_before: 0,
    count_within: 1,
    count_after: 0,
    history_indices: [0],
    has_after: false,
    session: { id: 's1', status: 'running' } as WebSessionDetail,
    last_event_seq: 1,
    project_key: 'p',
    subagent_roles: {},
    history: transcriptHistory<TranscriptEntry>([
      {
        index: 1,
        kind: 'answer',
        text: '[x](x)',
        created_at: 'now',
        hidden: false,
        turn_number: 1,
        status: 'info',
        file_links: [{ raw_target: 'x', token: 'grant' }],
      },
    ]),
  });
  const client = new QueryClient();
  client.setQueryData(['sessionDetail', 's1'], session);
  render(
    <QueryClientProvider client={client}>
      <MemoryRouter initialEntries={['/tasks/t1/sessions/s1']}>
        <Harness />
      </MemoryRouter>
    </QueryClientProvider>,
  );
  expect(moduleLoads.count).toBe(0);

  // Act by opening the file and waiting for the viewer to fail.
  fireEvent.click(screen.getByRole('button', { name: 'Open file' }));
  expect(await screen.findByRole('alert')).toBeVisible();
  expect(moduleLoads.count).toBe(1);
  const back = screen.getByRole('button', { name: 'Back' });
  expect(back).toHaveAttribute('title', 'Back');
  expect(screen.getByRole('button', { name: 'Close' })).toBeVisible();

  // Act by going Back from the unavailable viewer; assert the parent is reachable.
  fireEvent.click(back);
  expect(await screen.findByRole('button', { name: 'Open file' })).toBeVisible();
  expect(screen.queryByRole('alert')).not.toBeInTheDocument();
});

// Restore the stage independently of any stream query.
function ColdStage({ session }: { session: boolean }) {
  const review = useReview('t1', session ? 's1' : undefined);
  return (
    <>
      <button type="button" onClick={() => review.tab('files')}>
        Files
      </button>
      <CenterInspectionStage review={review} taskId="t1" sessionId={session ? 's1' : undefined} />
    </>
  );
}

// Cold nested query failures keep both ways out during loading and after failure.
it('keeps Back and Close in the nested query fallback', async () => {
  // Arrange an unresolved grant query on a cold nested file URL.
  let settle!: (response: Response) => void;
  vi.stubGlobal(
    'fetch',
    vi.fn(
      () =>
        new Promise<Response>((resolve) => {
          settle = resolve;
        }),
    ),
  );
  const client = new QueryClient();
  render(
    <QueryClientProvider client={client}>
      <MemoryRouter
        initialEntries={['/tasks/t1/sessions/s1?source=9&file=parent.md&file=child.md']}
      >
        <ColdStage session />
      </MemoryRouter>
    </QueryClientProvider>,
  );

  // Assert both actions are available while the grant query is pending.
  const back = await screen.findByRole('button', { name: 'Back' });
  const close = screen.getByRole('button', { name: 'Close' });
  expect(back).toAppearBefore(close);
  expect(screen.queryByRole('alert')).toBeNull();

  // Act: complete the lookup with no grant, then close the entire stage.
  settle(Response.json({ history: [] }));
  expect(await screen.findByRole('alert')).toBeVisible();
  expect(screen.getByRole('button', { name: 'Back' })).toBe(back);
  expect(screen.getByRole('button', { name: 'Close' })).toBe(close);
  fireEvent.click(close);
  await waitFor(() =>
    expect(screen.queryByRole('region', { name: 'Inspection' })).not.toBeInTheDocument(),
  );
  vi.unstubAllGlobals();
});

// A line-referenced HTML link as recorded in a transcript.
const htmlLink: TranscriptFileLink = {
  raw_target: 'demo.html#L2',
  token: 'grant',
  line_start: 2,
};

// Identifies the document frame rather than the file-name title in the header.
const htmlFrame = (title: string, element: Element | null) =>
  element instanceof HTMLIFrameElement && title === html.name;

// A valid HTML inspection with two lines of source.
const html: WebFileResponse = {
  token: htmlLink.token,
  origin: { kind: 'session', id: 's1' },
  name: 'demo.html',
  path: '/tmp/demo.html',
  size: 29,
  media_type: 'text/html; charset=utf-8',
  preview_kind: 'html',
  language: 'xml',
  text: '<h1>Demo</h1>\n<p>Line two</p>',
};

// The bounded session lookup returns the current link for the exact transcript row.
function sourceResponse(link: TranscriptFileLink) {
  return Response.json({ history: [{ cursor: 9, slot: 0, entry: { file_links: [link] } }] });
}

// Inspection reports an expired bearer grant.
function expired() {
  return Response.json({ code: 'grant_invalid', error: 'expired' }, { status: 404 });
}

// Exercise the real stage and viewer with a cold route and a replaceable HTTP transport.
function openStage(target = htmlLink.raw_target) {
  const fetcher = vi.fn<(url: string, init?: RequestInit) => Promise<Response>>();
  vi.stubGlobal('fetch', (url: string, init?: RequestInit) =>
    url.endsWith('/blame/status')
      ? Promise.resolve(Response.json({ status: 'not_in_repository' }))
      : fetcher(url, init),
  );
  moduleLoads.real = true;
  return {
    fetcher,
    open: () =>
      render(
        <AntApp>
          <QueryClientProvider client={new QueryClient()}>
            <MemoryRouter
              initialEntries={[`/tasks/t1/sessions/s1?source=9&file=${encodeURIComponent(target)}`]}
            >
              <ColdStage session />
            </MemoryRouter>
          </QueryClientProvider>
        </AntApp>,
      ),
  };
}

// Pause an HTTP response without ignoring cancellation delivered to the transport.
function holdResponse() {
  let settle!: (response: Response) => void;
  let abort!: (reason: unknown) => void;
  const pending = new Promise<Response>((resolve, reject) => {
    settle = resolve;
    abort = reject;
  });
  const request = vi.fn((_url: string, init?: RequestInit) => {
    const signal = init?.signal;
    signal?.addEventListener('abort', () => abort(signal.reason), { once: true });
    return pending;
  });
  return { request, settle };
}

// Exercise the real viewer through stage routing and same-row renewal.
describe('HTML in the inspection stage', () => {
  afterEach(() => {
    moduleLoads.real = false;
    vi.unstubAllGlobals();
    vi.restoreAllMocks();
  });

  // Preview renders a diagram without interfering with navigation to a linked HTML file.
  it('opens the rendered HTML page in a new tab regardless of mode or line locator and returns to parent Markdown', async () => {
    // Arrange a Markdown document with a diagram and a granted HTML line range.
    vi.mocked(renderDiagram).mockResolvedValue('<svg xmlns="http://www.w3.org/2000/svg"/>');
    const { fetcher, open } = openStage('parent.md');
    const rangedLink = { ...htmlLink, raw_target: 'demo.html#L1-L2', line_start: 1, line_end: 2 };
    const parent: WebFileResponse = {
      ...html,
      name: 'parent.md',
      token: 'parent',
      media_type: 'text/markdown',
      preview_kind: 'markdown',
      text: '[demo](demo.html#L1-L2)\n\n```plantuml\n@startuml\nAlice -> Bob\n@enduml\n```',
      file_links: [rangedLink],
    };
    fetcher.mockImplementation(async (url) => {
      if (url.startsWith('/api/v1/sessions/'))
        return sourceResponse({ raw_target: 'parent.md', token: 'parent' });
      if (url.includes('/file-availability?'))
        return Response.json({ available: [htmlLink.token], expired: [] });
      return Response.json(url.endsWith('/parent') ? parent : html);
    });
    // Act by opening the Markdown file in the stage.
    open();

    // Assert the diagram renders in Preview.
    expect(await screen.findByRole('img', { name: 'PlantUML diagram' })).toBeVisible();
    const link = await screen.findByRole('link', { name: 'demo' });
    const scroll = link.closest<HTMLElement>('.sf-viewer-body');
    if (!scroll) throw Error('Markdown preview scroll container is missing');
    scroll.scrollTop = 90;

    // Act and assert: replacing the Inspector tab keeps the same document and reading offset.
    fireEvent.click(screen.getByRole('button', { name: 'Files' }));
    expect(screen.getByRole('link', { name: 'demo' })).toBe(link);
    expect(scroll.scrollTop).toBe(90);

    // Act by following the Markdown link onto the referenced raw lines.
    fireEvent.click(await screen.findByRole('link', { name: 'demo' }));
    expect(await screen.findByRole('button', { name: 'Copy line reference' })).toBeVisible();

    // Assert Raw mode with an active line range still uses ExportOutlined and opens the rendered HTML page.
    const rawTab = screen.getByRole('link', { name: 'Open in new tab' });
    expect(rawTab).toHaveAttribute('href', '/api/v1/web/files/grant/preview');
    expect(rawTab.querySelector('[data-icon="export"]')).not.toBeNull();
    expect(rawTab).toHaveAttribute('target', '_blank');
    expect(rawTab).toHaveAttribute('rel', 'noopener noreferrer');

    // Act by switching to Preview and assert the same new-tab link and icon remain consistent.
    fireEvent.click(screen.getByText('Preview'));
    await screen.findByTitle(htmlFrame);
    const previewTab = screen.getByRole('link', { name: 'Open in new tab' });
    expect(previewTab).toHaveAttribute('href', '/api/v1/web/files/grant/preview');
    expect(previewTab.querySelector('[data-icon="export"]')).not.toBeNull();

    // Act on Back and assert the Markdown parent returns within the open stage.
    fireEvent.click(screen.getByRole('button', { name: 'Back' }));
    expect(await screen.findByRole('link', { name: 'demo' })).toBeVisible();
    expect(screen.getByRole('button', { name: 'Close' })).toBeVisible();
  });

  // Cancelling renewal or replacement inspection leaves recovery available on the next attempt.
  it.each(['renewal', 'replacement'])(
    'cancels %s on Raw without spending the recovery attempt',
    async (phase) => {
      // Arrange an expired HTML grant and hold the named stage of the recovery request.
      const { fetcher, open } = openStage();
      const held = holdResponse();
      const replacement = { ...htmlLink, token: 'refreshed' };
      fetcher
        .mockResolvedValueOnce(sourceResponse(htmlLink))
        .mockResolvedValueOnce(Response.json(html));
      open();
      await screen.findByRole('textbox');
      fetcher.mockResolvedValueOnce(expired());
      if (phase === 'replacement') fetcher.mockResolvedValueOnce(sourceResponse(replacement));
      fetcher.mockImplementationOnce(held.request);

      // Act by requesting Preview and switching back to Raw while recovery is pending.
      fireEvent.click(screen.getByText('Preview'));
      await waitFor(() => expect(held.request).toHaveBeenCalledTimes(1));
      expect(screen.queryByTitle(htmlFrame)).toBeNull();
      fireEvent.click(screen.getByText('Raw'));

      // Assert cancellation reached HTTP and the old source is still visible.
      expect(held.request.mock.calls[0]?.[1]?.signal?.aborted).toBe(true);
      expect(screen.getByRole('textbox').querySelectorAll('.cm-line')[1]).toHaveTextContent(
        'Line two',
      );

      // Act by attempting Preview again; assert renewal can now publish the replacement.
      fetcher
        .mockResolvedValueOnce(expired())
        .mockResolvedValueOnce(sourceResponse(replacement))
        .mockResolvedValueOnce(Response.json({ ...html, token: replacement.token }));
      fireEvent.click(screen.getByText('Preview'));
      const frame = await screen.findByTitle(htmlFrame);
      expect(frame).toHaveAttribute('src', '/api/v1/web/files/refreshed/preview');

      // Act after the replacement grant also expires.
      const newer = { ...replacement, token: 'newer' };
      fetcher
        .mockResolvedValueOnce(expired())
        .mockResolvedValueOnce(sourceResponse(newer))
        .mockResolvedValueOnce(Response.json({ ...html, token: newer.token }));
      fireEvent.click(screen.getByText('Raw'));
      fireEvent.click(screen.getByText('Preview'));

      // Assert a prior successful renewal did not consume future recovery attempts.
      expect(await screen.findByTitle(htmlFrame)).toHaveAttribute(
        'src',
        '/api/v1/web/files/newer/preview',
      );
    },
  );

  // A non-aborted replacement failure surfaces once instead of renewing again on retry.
  it('does not retry a failed replacement inspection', async () => {
    // Arrange an expired grant and an unsuccessful inspection of its replacement.
    const { fetcher, open } = openStage();
    fetcher
      .mockResolvedValueOnce(sourceResponse(htmlLink))
      .mockResolvedValueOnce(Response.json(html));
    open();
    await screen.findByRole('textbox');
    fetcher
      .mockResolvedValueOnce(expired())
      .mockResolvedValueOnce(sourceResponse({ ...htmlLink, token: 'refreshed' }))
      .mockResolvedValueOnce(Response.json({ error: 'temporarily unavailable' }, { status: 502 }));

    // Act by refreshing the HTML preview.
    fireEvent.click(screen.getByText('Preview'));

    // Assert the replacement error is visible without a retry or stale frame.
    expect(await screen.findByRole('alert')).toHaveTextContent('temporarily unavailable');
    expect(fetcher).toHaveBeenCalledTimes(5);
    expect(screen.queryByTitle(htmlFrame)).toBeNull();
  });

  // Preview and Download share inspection in either order; Raw cannot revert the new grant.
  it.each(['Download', 'Preview'])(
    'keeps download recovery active through Raw when %s starts first',
    async (first) => {
      // Arrange a failed download probe and a paused replacement inspection.
      const { fetcher, open } = openStage();
      const held = holdResponse();
      const replacement = { ...htmlLink, token: 'refreshed' };
      const click = vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(() => {});
      fetcher
        .mockResolvedValueOnce(sourceResponse(htmlLink))
        .mockResolvedValueOnce(Response.json(html));
      open();
      await screen.findByRole('textbox');
      const failedHead = new Response(null, { status: 404 });
      if (first === 'Download') fetcher.mockResolvedValueOnce(failedHead);
      fetcher
        .mockResolvedValueOnce(expired())
        .mockResolvedValueOnce(sourceResponse(replacement))
        .mockImplementationOnce(held.request);
      if (first === 'Preview') fetcher.mockResolvedValueOnce(failedHead);

      // Act by overlapping Preview and Download before returning to Raw.
      const download = () => fireEvent.click(screen.getByRole('link', { name: 'Download' }));
      const preview = () => fireEvent.click(screen.getByText('Preview'));
      (first === 'Download' ? download : preview)();
      await waitFor(() => expect(held.request).toHaveBeenCalledTimes(1));
      await act(async () => {
        (first === 'Download' ? preview : download)();
      });
      fireEvent.click(screen.getByText('Raw'));

      // Assert one replacement request survives and the expired token is never downloaded.
      expect(fetcher).toHaveBeenCalledTimes(6);
      expect(held.request.mock.calls[0]?.[1]?.signal?.aborted).toBe(false);
      expect(click).not.toHaveBeenCalled();
      held.settle(Response.json({ ...html, token: replacement.token }));
      await waitFor(() => expect(click).toHaveBeenCalledTimes(1));
      expect(click.mock.instances[0]).toHaveAttribute(
        'href',
        '/api/v1/web/files/refreshed/content?download=true',
      );
      expect(screen.queryByTitle(htmlFrame)).toBeNull();
    },
  );
});

// A cold URL selects the exact recorded origin and argument, even without any loaded stream rows.
it.each(['session', 'task'] as const)(
  'restores a cold %s tool link from its logical detail endpoint',
  async (kind) => {
    // Arrange multiple arguments with the same raw spelling on the exact target item.
    const session = kind === 'session';
    const file = (token: string) => [{ raw_target: 'x', token }];
    const sessionDetail = {
      tool_args: [
        { key: 'other', value: 'x', file_links: file('other argument') },
        { key: 'path', value: 'x', file_links: file('exact') },
      ],
    };
    const taskDetail = {
      resolved_cursor: 9,
      kind: 'tool_call',
      tool_arg_links: {
        other: file('other argument'),
        path: file('exact'),
      },
    };
    const fetch = vi.fn(async (url: string) =>
      Response.json(url.startsWith('/api/v1/sessions/') ? sessionDetail : taskDetail),
    );
    vi.stubGlobal('fetch', fetch);
    moduleLoads.fail = false;
    try {
      const path = session
        ? '/tasks/t1/sessions/s1?source=9&slot=1'
        : '/tasks/t1?source=9&item=1%3Aitem';

      // Act by restoring the location before loading the task or session cache.
      render(
        <QueryClientProvider client={new QueryClient()}>
          <MemoryRouter initialEntries={[`${path}&arg=path&file=x`]}>
            <ColdStage session={session} />
          </MemoryRouter>
        </QueryClientProvider>,
      );

      // Assert a single detail request resolved the specific argument on the specific row.
      expect(await screen.findByLabelText('Resolved grant')).toHaveTextContent('exact');
      expect(fetch.mock.calls.map(([url]) => url)).toEqual([
        session ? '/api/v1/sessions/s1/entries/9?slot=1' : '/api/v1/web/tasks/t1/activity/9',
      ]);
    } finally {
      moduleLoads.fail = true;
      vi.unstubAllGlobals();
    }
  },
);

// Browser previews and nested grants share the same history.
function Host({ mode }: { mode: 'project' | 'task' }) {
  const review = useReview(
    mode === 'task' ? 't' : undefined,
    undefined,
    mode === 'project' ? { projectKey: 'p', isGit: true } : undefined,
  );
  return (
    <main>
      <button type="button" onClick={() => review.openBrowserFile('project', 'parent.md')}>
        Open parent file
      </button>
      <CenterInspectionStage
        review={review}
        filesTarget={
          mode === 'project'
            ? { kind: 'project', projectKey: 'p', worktreeId: 'w' }
            : { kind: 'task', taskId: 't' }
        }
      />
    </main>
  );
}
// Nested Markdown navigation behaves identically in a project center preview and a chat center stage.
it.each(['project', 'task'] as const)(
  'opens, goes back and closes a %s Files preview',
  async (mode) => {
    moduleLoads.real = true;
    // Arrange inspections for the selected file and its nested Markdown link.
    const fetch = vi.fn(async (...[url]: [string, RequestInit?]) => {
      if (url.includes('/file-availability?'))
        return Response.json({ available: ['child'], expired: [] });
      const parent = url.endsWith('/open');
      const name = parent ? 'parent.md' : 'child.md';
      return Response.json({
        token: parent ? 'parent' : 'child',
        path: `/repo/${name}`,
        name,
        preview_kind: 'markdown',
        size: 20,
        text: parent ? '[Read child](child.md)' : '# Nested content',
        file_links: parent ? [{ raw_target: 'child.md', token: 'child' }] : [],
      });
    });
    vi.stubGlobal('fetch', fetch);
    render(
      <QueryClientProvider client={new QueryClient()}>
        <MemoryRouter initialEntries={[mode === 'project' ? '/projects/p?checkout=w' : '/tasks/t']}>
          <NavigationHistoryProvider storage={null}>
            <AntApp>
              <Host mode={mode} />
            </AntApp>
          </NavigationHistoryProvider>
        </MemoryRouter>
      </QueryClientProvider>,
    );

    // Act by opening the file and following its nested link.
    fireEvent.click(screen.getByRole('button', { name: 'Open parent file' }));
    const child = await screen.findByRole('link', { name: 'Read child' });
    // Assert a root file has both ways out.
    expect(screen.getByRole('button', { name: 'Back' })).toBeVisible();
    expect(screen.getByRole('button', { name: 'Close' })).toBeVisible();
    fireEvent.click(child);

    // Assert the correct containing surface and file content.
    expect(await screen.findByRole('heading', { name: 'Nested content' })).toBeVisible();
    expect(await screen.findByRole('main')).toContainElement(
      screen.getByRole('heading', { name: 'Nested content' }),
    );
    expect(screen.getByRole('button', { name: 'Close' })).toBeVisible();
    const request = fetch.mock.calls[0]?.[1];
    expect(JSON.parse(String(request?.body))).toEqual(
      mode === 'project'
        ? { project_key: 'p', worktree_id: 'w', scope: 'project', path: 'parent.md' }
        : { task_id: 't', scope: 'project', path: 'parent.md' },
    );

    // Act by navigating back, then closing the stack.
    fireEvent.click(screen.getByRole('button', { name: 'Back' }));
    expect(await screen.findByRole('link', { name: 'Read child' })).toBeVisible();
    fireEvent.click(screen.getByRole('button', { name: 'Back' }));

    // Assert that Back at depth one returns to the underlying view.
    await waitFor(() =>
      expect(screen.queryByRole('link', { name: 'Read child' })).not.toBeInTheDocument(),
    );
    expect(screen.getByRole('button', { name: 'Open parent file' })).toBeVisible();
  },
);
