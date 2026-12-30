import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { act, fireEvent, render, renderHook, screen, waitFor } from '@testing-library/react';
import { App } from 'antd';
import { MemoryRouter } from 'react-router';
import { afterEach, expect, it, vi } from 'vitest';
import type {
  MonitorDemand,
  WebFileBlameResponse,
  WebFileBlameStatus,
  WebFileResponse,
} from '../../api/types';
import { LiveWorkspaceProvider, useLiveWorkspace } from '../../state/useLiveWorkspace';
import { FileViewer } from './FileViewer';

/** A readable inspection before any Git requests complete. */
const file: WebFileResponse = {
  token: 'file',
  path: '/repo/file.ts',
  name: 'file.ts',
  preview_kind: 'text',
  size: 12,
  text: 'const x = 1;',
  content_hash: 'first',
  media_type: 'text/plain',
  origin: { kind: 'task', id: 'task' },
};

/** A matching single-line attribution. */
const attribution: WebFileBlameResponse = {
  content_hash: 'first',
  line_count: 1,
  commits: [],
  blocks: [{ start_line: 1, end_line: 1 }],
};

/** Opens a granted source through the real request and viewer lifecycle. */
function openViewer(monitor?: ReturnType<typeof useLiveWorkspace>) {
  const client = new QueryClient();
  render(
    <QueryClientProvider client={client}>
      <MemoryRouter>
        <App>
          <LiveWorkspaceProvider.Provider value={monitor ?? null}>
            <FileViewer
              token={file.token}
              presentation="embedded"
              positions={new Map()}
              filesTarget={monitor ? { kind: 'task', taskId: 'task' } : undefined}
              registeredBase="/repo"
              onNavigateFile={() => {}}
            />
          </LiveWorkspaceProvider.Provider>
        </App>
      </MemoryRouter>
    </QueryClientProvider>,
  );
  return client;
}

/** Finds the dedicated attribution toggle. */
const toggle = () => screen.findByRole('button', { name: 'Git blame' });

/** Handles the two inspection-independent Git routes without mocking query behavior. */
function fileRequests(
  status: () => Response | Promise<Response>,
  blame: () => Response | Promise<Response>,
  inspection: () => Response | Promise<Response> = () => Response.json(file),
) {
  const request = vi.fn(async (url: string, _init?: RequestInit) => {
    if (url.endsWith('/monitor/demand')) return Response.json({});
    if (url.endsWith('/blame/status')) return status();
    if (url.endsWith('/blame')) return blame();
    if (url.endsWith('/files/file')) return inspection();
    throw new Error(`Unexpected request: ${url}`);
  });
  vi.stubGlobal('fetch', request);
  return request;
}

/** Defers one response so tests can inspect its pending UI. */
function pendingResponse() {
  let resolve!: (value: Response) => void;
  const promise = new Promise<Response>((complete) => {
    resolve = complete;
  });
  return { promise, resolve };
}

afterEach(() => {
  vi.unstubAllGlobals();
  vi.useRealTimers();
});

/** Source is delivered immediately and a settled availability probe cannot duplicate early activation. */
it.each(['available', 'transient failure'])(
  'waits for pending availability to settle as %s',
  async (outcome) => {
    // Arrange an inspection with a pending initial Git probe.
    const pending = pendingResponse();
    const blame = vi.fn(() => Response.json(attribution));
    fileRequests(() => pending.promise, blame);
    openViewer();
    const button = await toggle();
    expect(screen.getByText('const x = 1;')).toBeVisible();
    // Act by activating before the probe resolves.
    fireEvent.click(button);
    // Assert immediate intent without starting attribution early.
    expect(button).toHaveAttribute('aria-pressed', 'true');
    expect(blame).not.toHaveBeenCalled();
    // Act and assert the spinner waits before appearing in the original slot.
    expect(button).not.toHaveAttribute('aria-busy');
    await waitFor(() => expect(button).toHaveAttribute('aria-busy', 'true'));
    // Act by settling the initial availability check.
    await act(() =>
      pending.resolve(
        outcome === 'available'
          ? Response.json({ status: 'available', head_oid: 'head' })
          : Response.json({ code: 'timeout', error: 'Availability timed out' }, { status: 504 }),
      ),
    );

    // Assert the source is attributed once.
    expect(await screen.findByText('Uncommitted')).toBeVisible();
    expect(blame).toHaveBeenCalledOnce();
  },
);

/** An authoritative blame denial hides source while the owning inspection is still pending. */
it('suppresses content before a permission reinspection finishes', async () => {
  // Arrange a readable grant and a pending reinspection.
  const reinspection = pendingResponse();
  const inspect = vi
    .fn<() => Response | Promise<Response>>()
    .mockReturnValueOnce(Response.json(file))
    .mockReturnValue(reinspection.promise);
  fileRequests(
    () => Response.json({ status: 'available' }),
    () =>
      Response.json({ code: 'permission_denied', error: 'Access denied by host' }, { status: 403 }),
    inspect,
  );
  openViewer();
  // Act by initiating blame for a now-denied file.
  fireEvent.click(await toggle());
  await waitFor(() => expect(inspect).toHaveBeenCalledTimes(2));
  // Assert the old document and its actions have disappeared before inspection returns.
  expect(screen.queryByText('const x = 1;')).not.toBeInTheDocument();
  expect(screen.queryByRole('button', { name: 'Git blame' })).not.toBeInTheDocument();
  await act(() =>
    reinspection.resolve(
      Response.json({ code: 'permission_denied', error: 'Access denied by host' }, { status: 403 }),
    ),
  );
  expect(await screen.findByText('Access denied by host')).toBeVisible();
});

/** A compatibility failure leaves source readable and offers explicit, not automatic, retry. */
it('shows the full blame diagnostic and retries without reinspecting the file', async () => {
  // Arrange incompatible attribution on the first attempt.
  const diagnostic = 'Git normalized a source row\nSource lines do not match';
  const inspect = vi.fn(() => Response.json(file));
  const blame = vi
    .fn(() => Response.json(attribution))
    .mockReturnValueOnce(
      Response.json({ code: 'incompatible_content', error: diagnostic }, { status: 422 }),
    );
  fileRequests(() => Response.json({ status: 'available' }), blame, inspect);
  openViewer();
  // Act and assert inline error and its disclosure.
  fireEvent.click(await toggle());
  expect(await screen.findByRole('alert')).toHaveTextContent('Git blame could not be loaded');
  fireEvent.click(screen.getByRole('button', { name: 'Details' }));
  expect(
    screen.getByText('Git normalized a source row Source lines do not match').textContent,
  ).toBe(diagnostic);
  expect(screen.getByText('const x = 1;')).toBeVisible();
  expect(blame).toHaveBeenCalledOnce();
  // Act by retrying explicitly.
  fireEvent.click(screen.getByRole('button', { name: 'Retry' }));
  // Assert blame, not document inspection, was retried.
  expect(await screen.findByText('Uncommitted')).toBeVisible();
  expect(inspect).toHaveBeenCalledOnce();
  expect(blame).toHaveBeenCalledTimes(2);
});

/** Snapshot reconciliation suppresses mismatched attribution until the new source arrives. */
it('reinspects after a hash mismatch and attributes the matching source', async () => {
  // Arrange an inspection that became obsolete before blame started.
  const latest = pendingResponse();
  const inspect = vi
    .fn<() => Response | Promise<Response>>()
    .mockReturnValueOnce(Response.json(file))
    .mockReturnValue(latest.promise);
  const blame = vi.fn(() => Response.json({ ...attribution, content_hash: 'second' }));
  fileRequests(() => Response.json({ status: 'available', head_oid: 'head' }), blame, inspect);
  openViewer();
  // Act by triggering blame for the older inspection.
  fireEvent.click(await toggle());
  await waitFor(() => expect(inspect).toHaveBeenCalledTimes(2));
  // Assert newer attribution has not been painted over stale bytes.
  expect(screen.queryByText('Uncommitted')).not.toBeInTheDocument();
  // Act by completing inspection with the matching bytes.
  await act(() =>
    latest.resolve(Response.json({ ...file, text: 'const x = 2;', content_hash: 'second' })),
  );
  // Assert the viewer computes attribution against the new snapshot key.
  expect(await screen.findByText('Uncommitted')).toBeVisible();
  expect(screen.getByText('const x = 2;')).toBeVisible();
  expect(blame).toHaveBeenCalledTimes(2);
});

/** A matching hash is insufficient if attribution would point at different source rows. */
it('rejects a line-count mismatch without reloading source', async () => {
  // Arrange a blame response with the matching hash but the wrong row count.
  const inspect = vi.fn(() => Response.json(file));
  fileRequests(
    () => Response.json({ status: 'available', head_oid: 'head' }),
    () => Response.json({ ...attribution, line_count: 2 }),
    inspect,
  );
  openViewer();
  // Act by enabling attribution.
  fireEvent.click(await toggle());
  // Assert inconsistent attribution is rejected rather than being aligned against the file.
  expect(await screen.findByRole('alert')).toHaveTextContent('Git blame could not be loaded');
  expect(screen.queryByText('Uncommitted')).not.toBeInTheDocument();
  expect(inspect).toHaveBeenCalledOnce();
});

/** A missing file retains its last readable source and explains why blame stopped. */
it('retains stale source after blame reports a missing file', async () => {
  // Arrange a file that disappeared after inspection.
  const missing = () =>
    Response.json({ code: 'file_not_found', error: 'File disappeared' }, { status: 404 });
  const inspect = vi.fn(missing).mockReturnValueOnce(Response.json(file));
  fileRequests(() => Response.json({ status: 'available', head_oid: 'head' }), missing, inspect);
  openViewer();
  // Act by requesting attribution.
  fireEvent.click(await toggle());
  await screen.findByText(/File disappeared/);
  const disabled = await toggle();
  fireEvent.focus(disabled);
  // Assert the stale source stays visible but the blame toggle explains why it cannot run.
  expect(disabled).toHaveAttribute('aria-disabled', 'true');
  expect(await screen.findByRole('tooltip')).toHaveTextContent('File is out of date');
  expect(screen.getByText('const x = 1;')).toBeVisible();
  expect(inspect).toHaveBeenCalledTimes(2);
});

/** Repeated incompatible hashes stop at the retry limit without poisoning the source. */
it('stops automatic reconciliation after two unchanged inspections', async () => {
  // Arrange source and attribution that persistently disagree about their snapshot.
  const inspect = vi.fn(() => Response.json(file));
  const blame = vi.fn(() => Response.json({ ...attribution, content_hash: 'second' }));
  fileRequests(() => Response.json({ status: 'available', head_oid: 'head' }), blame, inspect);
  openViewer();
  // Act by enabling attribution.
  fireEvent.click(await toggle());
  // Assert recovery stops at an actionable error while keeping the source readable.
  expect(await screen.findByRole('alert')).toHaveTextContent('Git blame could not be loaded');
  expect(screen.getByText('const x = 1;')).toBeVisible();
  expect(screen.queryByText('Uncommitted')).not.toBeInTheDocument();
  expect(inspect).toHaveBeenCalledTimes(3);
  expect(blame).toHaveBeenCalledOnce();
});

/** Checkout hints update tracking in both directions and only refresh loaded blame for a new HEAD. */
it('rechecks Files checkout changes without reloading source or unchanged blame', async () => {
  // Arrange real monitor demand and a checkout whose status can change behind the viewer.
  const monitor = renderHook(useLiveWorkspace).result.current;
  const inspect = vi.fn(() => Response.json(file));
  let eligibility: WebFileBlameStatus = 'untracked';
  let head = 'head-a';
  const status = vi.fn(() =>
    Response.json({
      status: eligibility,
      head_oid: eligibility === 'available' ? head : undefined,
    }),
  );
  const refreshed = pendingResponse();
  const blame = vi
    .fn<() => Response | Promise<Response>>()
    .mockReturnValueOnce(Response.json(attribution))
    .mockReturnValue(refreshed.promise);
  const request = fileRequests(status, blame, inspect);
  openViewer(monitor);
  act(() => monitor.ready({ connection_id: 'monitor' }));
  await waitFor(() =>
    expect(screen.getByRole('button', { name: 'Git blame' })).toHaveAttribute(
      'aria-disabled',
      'true',
    ),
  );
  const demand = () =>
    request.mock.calls
      .filter(([url]) => url.endsWith('/monitor/demand'))
      .map(([, init]) => JSON.parse(String(init?.body)) as MonitorDemand)
      .at(-1);
  await waitFor(() =>
    expect(demand()?.interests).toEqual(
      expect.arrayContaining([expect.objectContaining({ kind: 'git', task_id: 'task' })]),
    ),
  );
  const offered = demand();
  const interest = offered?.interests.find(({ kind }) => kind === 'git');
  if (!offered || !interest) throw new Error('Expected Git monitor demand');
  const dirty = () =>
    act(() =>
      monitor.update({
        revision: offered.revision,
        items: [{ key: interest.key, state: 'ready', dirty: true }],
      }),
    );
  // Act and assert that staging and untracking are observed while the toggle is off.
  const disabled = await toggle();
  fireEvent.focus(disabled);
  expect(await screen.findByRole('tooltip')).toHaveTextContent('File is not tracked by Git');
  expect(disabled).not.toHaveAttribute('title');
  fireEvent.click(disabled);
  eligibility = 'available';
  dirty();
  await waitFor(() =>
    expect(screen.getByRole('button', { name: 'Git blame' })).toHaveAttribute(
      'aria-pressed',
      'false',
    ),
  );
  eligibility = 'untracked';
  dirty();
  await waitFor(() =>
    expect(screen.getByRole('button', { name: 'Git blame' })).toHaveAttribute(
      'aria-disabled',
      'true',
    ),
  );
  expect(blame).not.toHaveBeenCalled();
  // Act by tracking the file again, enabling blame, and sending an unchanged-HEAD hint.
  eligibility = 'available';
  dirty();
  await waitFor(() =>
    expect(screen.getByRole('button', { name: 'Git blame' })).toHaveAttribute(
      'aria-pressed',
      'false',
    ),
  );
  fireEvent.click(await toggle());
  expect(await screen.findByText('Uncommitted')).toBeVisible();
  const probes = status.mock.calls.length;
  dirty();
  await waitFor(() => expect(status).toHaveBeenCalledTimes(probes + 1));
  // Assert that an unrelated checkout edit does not reload file contents or blame.
  expect(blame).toHaveBeenCalledOnce();
  expect(inspect).toHaveBeenCalledOnce();
  // Act by moving HEAD.
  head = 'head-b';
  dirty();
  // Assert one background refresh, keeping matching attribution on screen.
  await waitFor(() => expect(blame).toHaveBeenCalledTimes(2));
  expect(screen.getByText('Uncommitted')).toBeVisible();
  await act(() => refreshed.resolve(Response.json(attribution)));
  expect(inspect).toHaveBeenCalledOnce();
});

/** Disabling an in-flight blame cancels it; re-enabling uses fresh status and attribution. */
it('cancels blame on disable and revalidates on the next activation', async () => {
  // Arrange a pending blame request followed by a fresh attribution.
  const pending = pendingResponse();
  const status = vi.fn(() => Response.json({ status: 'available', head_oid: 'head' }));
  const blame = vi
    .fn<() => Response | Promise<Response>>()
    .mockReturnValueOnce(pending.promise)
    .mockImplementation(() => Response.json(attribution));
  const request = fileRequests(status, blame);
  openViewer();
  // Act by enabling blame, then disabling it before attribution is delivered.
  fireEvent.click(await toggle());
  await waitFor(() => expect(blame).toHaveBeenCalledOnce());
  const inFlight = request.mock.calls.find(([url]) => url.endsWith('/blame'))?.[1]?.signal;
  fireEvent.click(await toggle());
  // Assert the pending work was cancelled and the toggle is off.
  expect(inFlight?.aborted).toBe(true);
  expect(await toggle()).toHaveAttribute('aria-pressed', 'false');
  // Act by re-enabling.
  fireEvent.click(await toggle());
  // Assert both operations read fresh state.
  expect(await screen.findByText('Uncommitted')).toBeVisible();
  expect(status).toHaveBeenCalledTimes(2);
  expect(blame).toHaveBeenCalledTimes(2);
  await act(() => pending.resolve(Response.json(attribution)));
});

/** Preview suspends blame without discarding the operator's Raw preference. */
it('preserves activation through a Markdown preview switch', async () => {
  // Arrange a Markdown inspection and matching attribution.
  const status = vi.fn(() => Response.json({ status: 'available', head_oid: 'head' }));
  const blame = vi.fn(() => Response.json(attribution));
  fileRequests(status, blame, () =>
    Response.json({
      ...file,
      preview_kind: 'markdown',
      name: 'file.md',
      path: '/repo/file.md',
      text: '# Heading',
    }),
  );
  openViewer();
  // Assert Preview has a focusable explanation and does not probe Git.
  expect(await screen.findByRole('heading', { name: 'Heading' })).toBeVisible();
  expect(await toggle()).toHaveAttribute('aria-disabled', 'true');
  expect(status).not.toHaveBeenCalled();
  // Act by switching to Raw and activating blame, then returning to Preview.
  fireEvent.click(screen.getByRole('radio', { name: 'Raw' }));
  fireEvent.click(await toggle());
  expect(await screen.findByText('Uncommitted')).toBeVisible();
  fireEvent.click(screen.getByRole('radio', { name: 'Preview' }));
  // Assert attribution is suspended in Preview and restored in Raw on the same file.
  expect(screen.queryByText('Uncommitted')).not.toBeInTheDocument();
  expect(await toggle()).toHaveAttribute('aria-disabled', 'true');
  fireEvent.click(screen.getByRole('radio', { name: 'Raw' }));
  expect(await toggle()).toHaveAttribute('aria-pressed', 'true');
  expect(await screen.findByText('Uncommitted')).toBeVisible();
});
