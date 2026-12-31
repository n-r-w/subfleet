import { defaultScheduler, notifyManager } from '@tanstack/react-query';
import { act, fireEvent, screen, waitFor, within } from '@testing-library/react';
import { afterEach, expect, it, vi } from 'vitest';
import { stubElementWidth } from '../../test/layout';
import {
  attribution,
  file,
  fileRequests,
  openViewer,
  pendingResponse,
  toggle,
} from './FileViewer.testHelpers';

afterEach(() => {
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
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
    // Assert the pending spinner is initially hidden and eventually appears in the original slot.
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
  // Act by completing inspection with an authoritative access denial.
  await act(() =>
    reinspection.resolve(
      Response.json({ code: 'permission_denied', error: 'Access denied by host' }, { status: 403 }),
    ),
  );
  // Assert the inspection diagnostic replaces the hidden content.
  expect(await screen.findByText('Access denied by host')).toBeVisible();
});

/** Lost denial bodies still hide source and actions on either route before reinspection, without looping if the file stays readable. */
it.each([
  { status: 403, route: 'probe' },
  { status: 404, route: 'blame' },
])(
  'suppresses content after a bodyless $status from $route and bounds recovery',
  async ({ status, route }) => {
    // Arrange an inspection and a denial whose headers arrive but whose body cannot be read.
    const denial = pendingResponse();
    const reinspection = pendingResponse();
    const inspect = vi
      .fn<() => Response | Promise<Response>>(() => Response.json(file))
      .mockResolvedValueOnce(Response.json(file))
      .mockReturnValueOnce(reinspection.promise);
    let allowBlame = false;
    const probe = vi
      .fn<() => Response | Promise<Response>>(() =>
        route !== 'probe' || allowBlame
          ? Response.json({ status: 'available' })
          : new Response(null, { status }),
      )
      .mockReturnValueOnce(
        route === 'probe' ? denial.promise : Response.json({ status: 'available' }),
      );
    const blame = vi.fn<() => Response | Promise<Response>>(() =>
      allowBlame ? Response.json(attribution) : new Response(null, { status }),
    );
    if (route === 'blame') blame.mockReturnValueOnce(denial.promise);
    fileRequests(probe, blame, inspect);
    openViewer();
    const button = await toggle();
    expect(screen.getByText('const x = 1;')).toBeVisible();

    // Act by delivering the denial on the chosen route.
    if (route === 'blame') fireEvent.click(button);
    const response = new Response(null, { status });
    vi.spyOn(response, 'text').mockRejectedValue(new Error('Body interrupted'));
    await act(() => denial.resolve(response));

    // Assert access is gated while reinspection is still pending.
    await waitFor(() => expect(inspect).toHaveBeenCalledTimes(2));
    expect(screen.queryByText('const x = 1;')).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Git blame' })).not.toBeInTheDocument();

    // Act by letting reinspection succeed with the exact same snapshot while the route stays denied.
    // Deliver query notifications within act rather than waiting on a wall-clock delay.
    notifyManager.setScheduler(queueMicrotask);
    try {
      await act(async () => reinspection.resolve(Response.json(file)));
      expect(screen.getByText('const x = 1;')).toBeVisible();

      // Assert the denied route was not automatically retried after reinspection.
      const deniedRead = route === 'probe' ? probe : blame;
      expect(inspect).toHaveBeenCalledTimes(2);
      expect(deniedRead).toHaveBeenCalledOnce();
      const retry =
        route === 'probe'
          ? await toggle()
          : within(screen.getByRole('alert')).getByRole('button', { name: 'Retry' });

      // Act by allowing access and explicitly retrying through the appropriate control.
      allowBlame = true;
      fireEvent.click(retry);

      // Assert recovery succeeds with one additional read of the denied route and no reinspection.
      expect(await screen.findByText('Uncommitted')).toBeVisible();
      expect(deniedRead).toHaveBeenCalledTimes(2);
      expect(inspect).toHaveBeenCalledTimes(2);
    } finally {
      notifyManager.setScheduler(defaultScheduler);
    }
  },
);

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
  // Act by requesting attribution.
  fireEvent.click(await toggle());
  // Assert the failure is actionable.
  const alert = within(await screen.findByRole('alert'));
  expect(alert.getByRole('button', { name: 'Retry' })).toBeVisible();
  // Act by opening the details.
  fireEvent.click(alert.getByRole('button', { name: 'Details' }));
  // Assert the complete diagnostic and continued access to the source.
  expect(alert.getByText(diagnostic, { normalizer: (text) => text })).toBeVisible();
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
  expect(await screen.findByRole('alert')).toBeVisible();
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
  await screen.findByRole('alert');
  const disabled = await toggle();
  // Act by focusing the disabled control.
  fireEvent.focus(disabled);
  // Assert the stale source stays visible but the blame toggle explains why it cannot run.
  expect(disabled).toHaveAttribute('aria-disabled', 'true');
  expect(await screen.findByRole('tooltip')).toHaveTextContent('File is out of date');
  expect(screen.getByText('const x = 1;')).toBeVisible();
  expect(inspect).toHaveBeenCalledTimes(2);
});

/** A temporarily missing file can return with the same snapshot and still needs an actionable error. */
it('offers retry when a missing file reappears with the same snapshot', async () => {
  // Arrange an attribution read during a brief replacement of the file.
  const inspect = vi.fn(() => Response.json(file));
  const blame = vi
    .fn(() => Response.json(attribution))
    .mockReturnValueOnce(
      Response.json({ code: 'file_not_found', error: 'File disappeared' }, { status: 404 }),
    );
  fileRequests(() => Response.json({ status: 'available', head_oid: 'head' }), blame, inspect);
  openViewer();

  // Act by requesting attribution and letting the follow-up inspection find the same file.
  fireEvent.click(await toggle());

  // Assert the viewer surfaces the failure rather than automatically retrying or silently giving up.
  expect(await screen.findByRole('alert')).toBeVisible();
  expect(await toggle()).toHaveAttribute('aria-pressed', 'true');
  expect(inspect).toHaveBeenCalledTimes(2);
  expect(blame).toHaveBeenCalledOnce();

  // Act by opening the diagnostic details.
  fireEvent.click(screen.getByRole('button', { name: 'Details' }));
  // Assert the original diagnostic is available.
  expect(screen.getByText('File disappeared')).toBeVisible();

  // Act by retrying attribution.
  fireEvent.click(screen.getByRole('button', { name: 'Retry' }));
  // Assert Retry reads attribution on the same inspected snapshot.
  expect(await screen.findByText('Uncommitted')).toBeVisible();
  expect(blame).toHaveBeenCalledTimes(2);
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
  expect(await screen.findByRole('alert')).toBeVisible();
  expect(screen.getByText('const x = 1;')).toBeVisible();
  expect(screen.queryByText('Uncommitted')).not.toBeInTheDocument();
  expect(inspect).toHaveBeenCalledTimes(3);
  expect(blame).toHaveBeenCalledOnce();
});

/** Narrow headers move secondary file tools into More actions while preserving disabled blame reasons. */
it('collapses secondary file tools into More actions on narrow widths and preserves disabled blame reason', async () => {
  // Arrange an ultra-narrow 290px viewer where Git blame is unavailable for an untracked file.
  stubElementWidth('sf-viewer-header', 290, 36);
  fileRequests(
    () => Response.json({ status: 'untracked' }),
    () => Response.json(attribution),
  );
  openViewer();
  expect(await screen.findByText('const x = 1;')).toBeVisible();

  // Assert secondary tools left the bar and More actions is visible.
  expect(screen.queryByRole('button', { name: 'Git blame' })).toBeNull();
  expect(screen.queryByRole('button', { name: 'Copy file contents' })).toBeNull();
  const more = screen.getByRole('button', { name: 'More actions' });

  // Act by opening the overflow menu.
  fireEvent.click(more);

  // Assert disabled Git blame carries its reason inline and Download/Copy are available.
  const blameItem = await screen.findByRole('menuitem', { name: /Git blame/i });
  await waitFor(() => {
    expect(blameItem).toHaveAttribute('aria-disabled', 'true');
    expect(screen.getByRole('menuitem', { name: 'Copy file contents' })).toBeVisible();
  });
  expect(blameItem).toHaveTextContent('File is not tracked by Git');
  expect(screen.getByRole('menuitem', { name: 'Download' })).toBeVisible();
});

/** Plain text files without Preview | Raw stay inline at moderate pane widths. */
it('keeps plain text tools inline at 480px without an overflow trigger', async () => {
  // Arrange a plain text viewer at 480px where all actions fit without Preview | Raw.
  stubElementWidth('sf-viewer-header', 480, 36);
  fileRequests(
    () => Response.json({ status: 'available' }),
    () => Response.json(attribution),
  );
  openViewer();
  expect(await screen.findByText('const x = 1;')).toBeVisible();

  // Assert plain text keeps every action inline without an overflow trigger.
  expect(screen.getByRole('button', { name: 'Git blame' })).toBeVisible();
  expect(screen.getByRole('button', { name: 'Copy file contents' })).toBeVisible();
  expect(screen.getByRole('link', { name: 'Download' })).toBeVisible();
  expect(screen.queryByRole('button', { name: 'More actions' })).toBeNull();
});

/** Markdown files with Preview | Raw fold lower-priority utilities before Copy and Git blame. */
it('folds only lower-priority markdown actions into More actions at intermediate widths', async () => {
  // Arrange a markdown viewer at 470px where Preview | Raw consumes extra header width.
  stubElementWidth('sf-viewer-header', 470, 36);
  fileRequests(
    () => Response.json({ status: 'available' }),
    () => Response.json(attribution),
    () =>
      Response.json({
        ...file,
        name: 'AGENTS.md',
        path: '/repo/AGENTS.md',
        preview_kind: 'markdown',
        text: '# Rules',
      }),
  );
  openViewer();
  expect(await screen.findByRole('heading', { name: 'Rules' })).toBeVisible();

  // Assert Preview | Raw, Copy, and Git blame stay inline while Download and Open in new tab overflow.
  expect(screen.getByRole('button', { name: 'Copy file contents' })).toBeVisible();
  expect(screen.getByRole('button', { name: 'Git blame' })).toBeVisible();
  expect(screen.queryByRole('link', { name: 'Download' })).toBeNull();
  expect(screen.queryByRole('link', { name: 'Open in new tab' })).toBeNull();

  // Act by opening the overflow menu.
  fireEvent.click(screen.getByRole('button', { name: 'More actions' }));

  // Assert only overflowed actions appear in the menu without duplicating inline tools.
  const downloadItem = await screen.findByRole('menuitem', { name: 'Download' });
  await waitFor(() => {
    expect(downloadItem).toBeVisible();
    expect(screen.getByRole('menuitem', { name: 'Open in new tab' })).toBeVisible();
  });
  expect(screen.queryByRole('menuitem', { name: 'Copy file contents' })).toBeNull();
});
