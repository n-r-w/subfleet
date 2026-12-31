import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { ConfigProvider } from 'antd';
import { afterEach, describe, expect, it, vi } from 'vitest';
import type { Workbench } from '../../state/useWorkbench';
import { WorkflowPicker } from './WorkflowPicker';

/** Mounts WorkflowPicker with an isolated QueryClient and controllable Workbench stub. */
function mountPicker(options: {
  active?: Parameters<typeof WorkflowPicker>[0]['active'];
  disabled?: boolean;
  work?: Partial<Workbench>;
  close?: () => void;
}) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  const run = vi.fn().mockResolvedValue({ task_id: 'task-1', disposition: 'completed' });
  const close = options.close ?? vi.fn();
  const work = {
    live: true,
    enabled: true,
    errors: {},
    run,
    ...options.work,
  } as unknown as Workbench;
  const view = render(
    <ConfigProvider theme={{ token: { motion: false } }}>
      <QueryClientProvider client={client}>
        <WorkflowPicker
          id="task-1"
          work={work}
          active={options.active}
          disabled={options.disabled ?? false}
          close={close}
        />
      </QueryClientProvider>
    </ConfigProvider>,
  );
  return { ...view, run, close };
}

afterEach(() => {
  vi.restoreAllMocks();
});

describe('WorkflowPicker', () => {
  // Verifies the modal reads probe-free workflow-options, marks the active workflow disabled, and navigates back from replacement confirmation.
  it('fetches workflow-options, displays two-column rows with Active badge, and supports Back navigation on replacement confirmation', async () => {
    // Arrange a workflow-options response with configured descriptions and an active coding workflow.
    const urls: string[] = [];
    vi.spyOn(globalThis, 'fetch').mockImplementation(async (input) => {
      urls.push(String(input));
      if (String(input).endsWith('/api/v1/web/workflow-options')) {
        return Response.json({
          revision: 'rev-7',
          workflows: [
            { id: 'coding', description: 'Implement assigned software changes' },
            { id: 'git-merge', description: 'Resolve branch merges and conflicts cleanly' },
          ],
        });
      }
      throw new Error(`Unexpected request: ${String(input)}`);
    });
    const { run, close } = mountPicker({
      active: {
        run_id: 'run-1',
        workflow_id: 'coding',
        stage_id: 'implement',
        status: 'active',
        revision: 3,
        cwd: '/repo',
        physical_cwd: '/repo',
      },
    });

    // Assert workflow-options (not launch-options) is requested and rows show descriptions + Active badge.
    const dialog = within(await screen.findByRole('dialog'));
    const codingButton = await dialog.findByRole('button', {
      name: /coding.*Implement assigned software changes.*Active/,
    });
    expect(codingButton).toBeDisabled();
    expect(codingButton).toHaveAttribute('data-active', 'true');
    expect(dialog.getByTitle('Implement assigned software changes')).toBeInTheDocument();
    const mergeButton = dialog.getByRole('button', {
      name: /git-merge.*Resolve branch merges and conflicts cleanly/,
    });
    expect(mergeButton).toBeEnabled();
    expect(urls).toEqual(['/api/v1/web/workflow-options']);

    // Act by selecting git-merge to open replacement confirmation, then navigating Back to the list.
    fireEvent.click(mergeButton);
    expect(dialog.getByText('Replace workflow', { selector: 'strong' })).toBeInTheDocument();
    expect(dialog.getByText('Replace coding with git-merge?')).toBeInTheDocument();
    expect(dialog.getByRole('button', { name: 'Close' })).toBeInTheDocument();
    const back = dialog.getByRole('button', { name: 'Back' });
    fireEvent.click(back);

    // Assert Back returns to Choose workflow without submitting a replacement.
    expect(dialog.getByText('Choose workflow', { selector: 'strong' })).toBeInTheDocument();
    expect(run).not.toHaveBeenCalled();

    // Act by confirming replacement from the single footer row.
    fireEvent.click(
      dialog.getByRole('button', {
        name: /git-merge.*Resolve branch merges and conflicts cleanly/,
      }),
    );
    fireEvent.click(dialog.getByRole('button', { name: 'Replace workflow' }));

    // Assert the workflow replacement intent submits with the exact catalog and active run guards.
    await waitFor(() =>
      expect(run).toHaveBeenCalledWith({
        kind: 'workflow',
        task: 'task-1',
        body: {
          workflow: 'git-merge',
          catalog_revision: 'rev-7',
          run_id: 'run-1',
          revision: 3,
        },
      }),
    );
    expect(close).toHaveBeenCalledTimes(1);
  });

  // Verifies automatic read failures stay quiet until an explicit Retry fails, then clear on recovery.
  it('distinguishes automatic read failures from explicit manual retry errors', async () => {
    // Arrange two failed reads followed by a successful recovery read.
    let calls = 0;
    vi.spyOn(globalThis, 'fetch').mockImplementation(async () => {
      calls++;
      if (calls <= 2) {
        return Response.json({ error: 'Daemon busy' }, { status: 503 });
      }
      return Response.json({
        revision: 'rev-8',
        workflows: [{ id: 'audit', description: 'Review changes' }],
      });
    });
    mountPicker({});

    // Assert initial automatic failure shows neutral status rather than an alert banner.
    const dialog = within(await screen.findByRole('dialog'));
    expect(await dialog.findByText('Data unavailable')).toBeInTheDocument();
    expect(dialog.queryByText('Daemon busy')).toBeNull();

    // Act by clicking Retry while the endpoint still fails.
    fireEvent.click(dialog.getByRole('button', { name: 'Retry' }));
    expect(await dialog.findByRole('alert')).toHaveTextContent('Daemon busy');

    // Act by clicking Retry again when the endpoint recovers.
    fireEvent.click(dialog.getByRole('button', { name: 'Retry' }));
    expect(await dialog.findByRole('button', { name: /audit.*Review changes/ })).toBeEnabled();
    expect(dialog.queryByRole('alert')).toBeNull();
  });
});
