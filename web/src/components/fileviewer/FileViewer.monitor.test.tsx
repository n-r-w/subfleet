import { act, fireEvent, renderHook, screen, waitFor } from '@testing-library/react';
import { afterEach, expect, it, vi } from 'vitest';
import type { MonitorDemand, WebFileBlameStatus } from '../../api/types';
import { useLiveWorkspace } from '../../state/useLiveWorkspace';
import {
  attribution,
  committedAttribution,
  file,
  fileRequests,
  openViewer,
  pendingResponse,
  toggle,
} from './FileViewer.testHelpers';

afterEach(() => vi.unstubAllGlobals());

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
    .mockReturnValueOnce(refreshed.promise)
    .mockImplementation(() =>
      Response.json(committedAttribution(head === 'head-b' ? 'Bea' : 'Cora')),
    );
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
  // Act by focusing the unavailable control.
  const disabled = await toggle();
  fireEvent.focus(disabled);
  // Assert the control explains why blame is unavailable.
  expect(await screen.findByRole('tooltip')).toHaveTextContent('File is not tracked by Git');
  expect(disabled).not.toHaveAttribute('title');
  // Act by attempting activation, then staging the file and sending a checkout hint.
  fireEvent.click(disabled);
  eligibility = 'available';
  dirty();
  // Assert staging makes blame available without activating it.
  await waitFor(() =>
    expect(screen.getByRole('button', { name: 'Git blame' })).toHaveAttribute(
      'aria-pressed',
      'false',
    ),
  );
  // Act by untracking the file and sending another hint.
  eligibility = 'untracked';
  dirty();
  // Assert blame is disabled again and has not run.
  await waitFor(() =>
    expect(screen.getByRole('button', { name: 'Git blame' })).toHaveAttribute(
      'aria-disabled',
      'true',
    ),
  );
  expect(blame).not.toHaveBeenCalled();
  // Act by tracking the file again and enabling blame.
  eligibility = 'available';
  dirty();
  await waitFor(() =>
    expect(screen.getByRole('button', { name: 'Git blame' })).toHaveAttribute(
      'aria-pressed',
      'false',
    ),
  );
  fireEvent.click(await toggle());
  // Assert the initial attribution is visible.
  expect(await screen.findByText('Uncommitted')).toBeVisible();
  // Act by sending a checkout hint without changing HEAD.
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
  // Act by completing the background refresh.
  await act(() => refreshed.resolve(Response.json(committedAttribution('Bea'))));
  // Assert the new attribution replaces the old gutter.
  expect(await screen.findByText('Bea')).toBeVisible();

  // Act by turning blame off on the same snapshot.
  fireEvent.click(await toggle());
  // Assert the gutter is hidden.
  expect(screen.queryByText('Bea')).not.toBeInTheDocument();
  // Act by enabling blame again.
  fireEvent.click(await toggle());
  // Assert reactivation reads attribution once.
  expect(await screen.findByText('Bea')).toBeVisible();
  expect(blame).toHaveBeenCalledTimes(3);
  // Act by advancing HEAD again.
  head = 'head-c';
  dirty();

  // Assert C does not reuse the already consumed refresh for B.
  expect(await screen.findByText('Cora')).toBeVisible();
  expect(blame).toHaveBeenCalledTimes(4);
  // Act by sending one more checkout hint without changing HEAD.
  const probesAfterC = status.mock.calls.length;
  await dirty();
  // Assert only availability is refreshed.
  expect(status).toHaveBeenCalledTimes(probesAfterC + 1);
  expect(blame).toHaveBeenCalledTimes(4);
  expect(inspect).toHaveBeenCalledOnce();
});

/** A rejected HEAD refresh withdraws previous attribution until a successful retry. */
it('clears retained attribution after an incompatible refresh', async () => {
  // Arrange Markdown source with a successful A read and a pending B refresh.
  let head = 'head-a';
  const refreshed = pendingResponse();
  const blame = vi
    .fn<() => Response | Promise<Response>>()
    .mockReturnValueOnce(Response.json(committedAttribution('Ada')))
    .mockReturnValueOnce(refreshed.promise)
    .mockImplementation(() => Response.json(committedAttribution('Bea')));
  fileRequests(() => Response.json({ status: 'available', head_oid: head }), blame, markdownFile);
  openViewer();
  await switchSourceMode('Raw');
  fireEvent.click(await toggle());
  expect(await screen.findByText('Ada')).toBeVisible();
  await switchSourceMode('Preview');

  // Act by resuming at B and opening the previous attribution while the refresh is pending.
  head = 'head-b';
  await switchSourceMode('Raw');
  await waitFor(() => expect(blame).toHaveBeenCalledTimes(2));
  fireEvent.click(screen.getByRole('button', { name: 'Git blame details (Line 1)' }));
  // Assert the previous attribution is interactive while the refresh is pending.
  expect(await screen.findByRole('dialog', { name: 'Commit details' })).toBeInTheDocument();
  // Act by returning a compatibility failure from the refresh.
  await act(() =>
    refreshed.resolve(
      Response.json(
        { code: 'incompatible_content', error: 'Git rewrote a source line' },
        { status: 422 },
      ),
    ),
  );

  // Assert a quiet status replaces the gutter and its open details, not the source.
  expect(await screen.findByText('Git blame unavailable')).toBeVisible();
  expect(screen.queryByRole('alert')).toBeNull();
  expect(
    screen.queryByRole('button', { name: 'Git blame details (Line 1)' }),
  ).not.toBeInTheDocument();
  expect(screen.queryByRole('dialog', { name: 'Commit details' })).not.toBeInTheDocument();
  expect(screen.getByRole('textbox')).toHaveTextContent('# Heading');

  // Act by retrying explicitly.
  fireEvent.click(screen.getByRole('button', { name: 'Retry' }));
  // Assert the gutter returns after a successful retry.
  expect(await screen.findByText('Bea')).toBeVisible();
  expect(blame).toHaveBeenCalledTimes(3);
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

/** Markdown that can suspend attribution by switching out of Raw. */
const markdownFile = () =>
  Response.json({
    ...file,
    preview_kind: 'markdown',
    name: 'file.md',
    path: '/repo/file.md',
    text: '# Heading',
  });

/** Switches the viewer mode after its controls are available. */
async function switchSourceMode(mode: 'Raw' | 'Preview') {
  fireEvent.click(await screen.findByRole('radio', { name: mode }));
}

/** Preview preserves activation but replaces canceled background work on return to Raw. */
it('preserves activation and replaces a canceled refresh when returning to Raw', async () => {
  // Arrange a Markdown inspection and a slow refresh at HEAD B.
  let head = 'head-a';
  const status = vi.fn(() => Response.json({ status: 'available', head_oid: head }));
  const pending = pendingResponse();
  const blame = vi
    .fn<() => Response | Promise<Response>>()
    .mockReturnValueOnce(Response.json(attribution))
    .mockReturnValueOnce(pending.promise)
    .mockImplementation(() => Response.json(committedAttribution('Bea')));
  const request = fileRequests(status, blame, markdownFile);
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
  await waitFor(() => expect(status).toHaveBeenCalledTimes(2));
  expect(blame).toHaveBeenCalledOnce();

  // Act by confirming B on the next Raw visit and suspending before its attribution returns.
  await switchSourceMode('Preview');
  head = 'head-b';
  await switchSourceMode('Raw');
  await waitFor(() => expect(blame).toHaveBeenCalledTimes(2));
  const inFlight = request.mock.calls.filter(([url]) => url.endsWith('/blame')).at(-1)?.[1]?.signal;
  await switchSourceMode('Preview');

  // Assert suspension aborts the refresh and does not replace it while in Preview.
  expect(inFlight?.aborted).toBe(true);
  expect(blame).toHaveBeenCalledTimes(2);

  // Act by returning to Raw at the same HEAD.
  await switchSourceMode('Raw');
  // Assert the canceled refresh is replaced exactly once.
  expect(await screen.findByText('Bea')).toBeVisible();
  expect(await toggle()).toHaveAttribute('aria-pressed', 'true');
  expect(blame).toHaveBeenCalledTimes(3);
  await act(() => pending.resolve(Response.json(committedAttribution('Bea'))));
});

/** HEAD changes observed while blame is paused dirty invalidate cached attribution before undo/discard resumes. */
it('refetches fresh blame after undo/discard when HEAD changed while dirty', async () => {
  // Arrange a tracked file with active blame and a live workspace monitor.
  const monitor = renderHook(useLiveWorkspace).result.current;
  let head = 'head-a';
  const status = vi.fn(() => Response.json({ status: 'available', head_oid: head }));
  const blame = vi.fn(() =>
    Response.json(head === 'head-a' ? committedAttribution('Ada') : committedAttribution('Grace')),
  );
  const request = fileRequests(status, blame, () => Response.json(file));
  openViewer(monitor);
  act(() => monitor.ready({ connection_id: 'monitor' }));

  const textbox = await screen.findByRole('textbox');
  fireEvent.click(await toggle());
  expect(await screen.findByText('Ada')).toBeVisible();
  expect(blame).toHaveBeenCalledOnce();

  // Act: edit the file so blame pauses, then advance HEAD via a git monitor hint while still dirty.
  const line = textbox.querySelector('.cm-line');
  if (!line) throw new Error('Expected CM6 line element');
  act(() => {
    line.textContent = 'const x = 999;';
  });
  await waitFor(() => expect(screen.getByText(/Git blame paused while editing/)).toBeVisible());

  const demandBody = JSON.parse(
    String(
      request.mock.calls.filter(([url]) => String(url).endsWith('/monitor/demand')).at(-1)?.[1]
        ?.body,
    ),
  ) as MonitorDemand;
  const gitInterest = demandBody.interests.find((item) => item.kind === 'git');
  if (!gitInterest) throw new Error('Expected git monitor interest');
  head = 'head-b';
  act(() =>
    monitor.update({
      revision: demandBody.revision,
      items: [{ key: gitInterest.key, state: 'ready', dirty: true }],
    }),
  );
  await waitFor(() => expect(status).toHaveBeenCalledTimes(2));

  // Act: revert text back to the saved snapshot (undo-to-clean) on the same content_hash.
  act(() => {
    line.textContent = file.text ?? '';
  });

  // Assert fresh blame for head-b loads instead of reusing stale Ada cache.
  expect(await screen.findByText('Grace')).toBeVisible();
  expect(blame).toHaveBeenCalledTimes(2);
});
