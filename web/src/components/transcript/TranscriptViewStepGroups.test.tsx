import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { act, fireEvent, screen, waitFor, within } from '@testing-library/react';
import { describe, expect, it, onTestFinished, vi } from 'vitest';
import * as api from '../../api/client';
import type { TranscriptEntry } from '../../api/types';
import { renderStream as render } from '../../test/virtual';
import { type TranscriptPosition, TranscriptView } from './TranscriptView';
import { makeEntry } from './transcriptTestUtils';

// A group grows around an earlier selection and restores its individual rows after moving between views.
it('keeps new members expanded across a cropped and remounted transcript', async () => {
  // Arrange two intermediate steps and stream-scoped persisted membership.
  const members = new Set<string>();
  const thought = (n: number) => makeEntry(n, { kind: 'thinking', text: `Reasoning ${n}` });
  const view = (entries: TranscriptEntry[]) => (
    <TranscriptView
      sessionId="scope"
      entries={entries}
      subagentRoles={{}}
      expandedMembers={members}
    />
  );
  const mounted = render(view([thought(2), thought(3)]));
  // Act by expanding, joining both edges, then remounting with only new appended members.
  fireEvent.click(await screen.findByRole('button', { name: /2 thoughts/ }));
  mounted.rerender(view([thought(1), thought(2), thought(3), thought(4), thought(5)]));
  mounted.unmount();
  render(view([thought(4), thought(5)]));
  // Assert the new members preserve the group and remain separate virtual items.
  expect(await screen.findByRole('button', { name: /2 thoughts/ })).toHaveAttribute(
    'aria-expanded',
    'true',
  );
  expect(screen.getByRole('button', { name: /Reasoning 4/ })).toBeVisible();
  expect(screen.getByRole('button', { name: /Reasoning 5/ })).toBeVisible();
});

// A collapsed group's reading position survives a prepend that changes its first member.
it('restores a saved collapsed group when earlier members coalesce with it', async () => {
  // Arrange a measured transcript and a positioned collapsed header.
  const positions = new Map<string, TranscriptPosition>();
  const thought = (n: number) => makeEntry(n, { kind: 'thinking', text: `Reasoning ${n}` });
  const client = new QueryClient();
  const pane = (entries: TranscriptEntry[]) => (
    <QueryClientProvider client={client}>
      <TranscriptView
        sessionId="scope"
        entries={entries}
        positions={positions}
        subagentRoles={{}}
        pages={{ before: false, after: true, busy: false }}
      />
    </QueryClientProvider>
  );
  const mounted = render(pane([thought(100), thought(101)]));
  const scroll = screen.getByTestId('transcript-scroll-container');
  const group = (await screen.findByRole('button', { name: /2 thoughts/ })).closest(
    '[data-member]',
  );
  if (!group) throw new Error('Missing collapsed row');
  vi.spyOn(group, 'getBoundingClientRect').mockReturnValue(new DOMRect(0, 0, 300, 30));
  vi.spyOn(scroll, 'getBoundingClientRect').mockReturnValue(new DOMRect(0, 5, 300, 600));
  fireEvent.scroll(scroll);

  // Act by leaving the view and returning with a larger cut and a coalescing member.
  mounted.unmount();
  const earlier = Array.from({ length: 40 }, (_, i) =>
    makeEntry(i + 1, { kind: 'answer', text: `Earlier message ${i + 1}` }),
  );
  render(pane([...earlier, thought(99), thought(100), thought(101)]));

  // Assert the group, not the top of the prepended page, is restored.
  expect(await screen.findByRole('button', { name: /3 thoughts/ })).toHaveAttribute(
    'aria-expanded',
    'false',
  );
  expect(screen.queryByText('Earlier message 1')).toBeNull();
  expect(positions.get('scope')).toMatchObject({ anchor: '100', offset: 5 });
});

// Reopening an expanded group preserves the identity of the partially visible row.
it.each(['header', 'first child'] as const)(
  'restores an expanded transcript group at its %s',
  async (row) => {
    // Arrange an expanded group above a long transcript suffix.
    const positions = new Map<string, TranscriptPosition>();
    const expandedMembers = new Set<string>();
    const thought = (n: number) => makeEntry(n, { kind: 'thinking', text: `Reasoning ${n}` });
    const answers = (start: number) =>
      Array.from({ length: 40 }, (_, i) =>
        makeEntry(start + i, { kind: 'answer', text: `Answer ${start + i}` }),
      );
    const entries = [thought(100), thought(101), ...answers(102)];
    const pane = (entries: TranscriptEntry[]) => (
      <TranscriptView
        sessionId="scope"
        entries={entries}
        positions={positions}
        subagentRoles={{}}
        expandedMembers={expandedMembers}
        pages={{ before: false, after: true, busy: false }}
      />
    );
    const mounted = render(pane(entries));
    const group = await screen.findByRole('button', { name: /2 thoughts/ });
    fireEvent.click(group);
    const child = await screen.findByRole('button', { name: /Reasoning 100/ });
    const anchor = (row === 'header' ? group : child).closest('[data-member]');
    if (!anchor) throw new Error('Missing reading row');
    const scroll = screen.getByTestId('transcript-scroll-container');
    vi.spyOn(anchor, 'getBoundingClientRect').mockReturnValue(new DOMRect(0, -7, 300, 50));
    vi.spyOn(scroll, 'getBoundingClientRect').mockReturnValue(new DOMRect(0, 0, 300, 600));

    // Act by recording the partial row, leaving, then returning with more earlier answers.
    fireEvent.scroll(scroll);
    mounted.unmount();
    render(pane([...answers(1), ...entries]));

    // Assert the restored viewport starts at the same virtual row.
    const reopened = screen.getByTestId('transcript-scroll-container');
    await waitFor(() => {
      const first = reopened.querySelector<HTMLElement>('[data-item-index]');
      expect(first?.textContent).toContain(row === 'header' ? '2 thoughts' : 'Reasoning 100');
    });
  },
);

// Script completion does not settle its nested commands or change top-level membership.
it('keeps nested work active inside a completed script', async () => {
  // Arrange two commands that outlive the script.
  const nested = [
    { id: 'one', name: 'bash', command: 'task check', state: 'pending' as const },
    {
      id: 'two',
      name: 'bash',
      command: 'task lint\n'.repeat(12),
      state: 'pending' as const,
    },
  ];
  const created_at = '2026-12-17T08:00:00Z';
  const completed_at = '2026-12-17T08:00:01Z';
  const prior = makeEntry(1, { kind: 'tool', tool_name: 'bash', tool_state: 'succeeded' });
  const script = makeEntry(2, {
    kind: 'tool',
    tool_name: 'codemode',
    created_at,
    completed_at,
    tool_state: 'succeeded',
    tool_payload_deferred: true,
    nested_tools: nested.map(({ id, name, state }) => ({ id, name, state })),
  });
  const payload = { completed_at, tool_state: 'succeeded' as const, nested_tools: nested };
  const fetch = vi.spyOn(api, 'fetchSessionEntryDetail').mockResolvedValue(payload);
  onTestFinished(() => fetch.mockRestore());
  const view = (active: boolean, entry = script) => (
    <TranscriptView
      sessionId="nested"
      entries={[prior, entry]}
      sessionActive={active}
      activeTurn={1}
      subagentRoles={{}}
    />
  );
  const { rerender } = render(view(true));
  // Act and assert: one script contributes activity, but only the direct command is counted.
  const group = await screen.findByRole('button', { name: /codemode \(1\)/ });
  expect(group).toHaveTextContent('bash (1)');
  expect(within(group).getByRole('img', { name: 'Steps: running' })).toBeVisible();
  fireEvent.click(group);
  const parent = await screen.findByText('codemode');
  expect(screen.getByRole('img', { name: 'Tool: running' })).toBeVisible();
  fireEvent.click(parent);
  expect(await screen.findAllByRole('img', { name: 'bash: running' })).toHaveLength(2);

  // Act when the second command fails without changing the parent.
  const settled = nested.map((tool) =>
    tool.id === 'two' ? { ...tool, state: 'failed' as const } : tool,
  );
  fetch.mockResolvedValue({ ...payload, nested_tools: settled });
  const updated = {
    ...script,
    nested_tools: settled.map(({ id, name, state }) => ({ id, name, state })),
  };
  rerender(view(true, updated));

  // Assert long input remains expandable even when the failed command had no output.
  expect(await screen.findByRole('img', { name: 'bash: failed' })).toBeVisible();
  expect(await screen.findByRole('button', { name: /Show all/ })).toBeVisible();
  expect(screen.getByText('(no output)')).toBeVisible();
  expect(screen.getByText('Error')).toBeVisible();
  expect(screen.getByRole('img', { name: 'bash: running' })).toBeVisible();
  // Act and assert: stopping the session leaves unfinished work unresolved.
  rerender(view(false, updated));
  expect(await screen.findByText('No result')).toBeVisible();
  expect(screen.queryByRole('img', { name: /running/ })).toBeNull();
  expect(group).toHaveAttribute('aria-expanded', 'true');
});

// Starting and successfully settling an adjacent tool preserves the collapsed tail row.
it('groups live calls immediately and pins failures and inactive calls outside the group', async () => {
  // Arrange an existing collapsed group and a tool about to start on its turn.
  try {
    const thought = makeEntry(1, { kind: 'thinking', text: 'Independent reasoning' });
    const prior = makeEntry(2, { kind: 'tool', tool_name: 'bash', tool_state: 'succeeded' });
    const tool = makeEntry(3, {
      kind: 'tool',
      tool_name: 'read',
      tool_state: 'pending',
      subject: 'src/main.ts',
      created_at: '2026-12-17T08:00:01Z',
    });
    const view = (entry?: TranscriptEntry, sessionActive = true) => (
      <TranscriptView
        sessionId="active"
        entries={entry ? [thought, prior, entry] : [thought, prior]}
        sessionActive={sessionActive}
        activeTurn={1}
        subagentRoles={{}}
      />
    );
    const { rerender } = render(view());
    const viewport = screen.getByTestId('transcript-scroll-container');
    const group = await screen.findByRole('button', { name: /bash \(1\), 1 thought/ });
    vi.useFakeTimers();
    vi.setSystemTime(new Date('2026-12-17T08:00:02Z'));
    const rows = () => viewport.querySelectorAll('[data-member]');
    expect(rows()).toHaveLength(1);

    // Act by starting the read, then let its elapsed time tick.
    rerender(view(tool));
    // Assert the running summary takes the existing row, not a second row.
    expect(within(group).getByRole('img', { name: 'Steps: running' })).toBeVisible();
    expect(group).toHaveTextContent('read · src/main.ts');
    expect(group).toHaveTextContent('2s');
    expect(rows()).toHaveLength(1);
    act(() => vi.advanceTimersByTime(1000));
    expect(group).toHaveTextContent('3s');

    // Act by settling successfully.
    rerender(view({ ...tool, tool_state: 'succeeded', completed_at: '2026-12-17T08:00:03Z' }));
    // Assert the same collapsed row returns to thought preview and stops ticking.
    expect(group).toHaveAttribute('aria-expanded', 'false');
    expect(group).toHaveTextContent('Independent reasoning');
    expect(group).not.toHaveTextContent('src/main.ts');
    expect(screen.queryByRole('img', { name: 'Steps: running' })).toBeNull();
    expect(rows()).toHaveLength(1);
    act(() => vi.advanceTimersByTime(1000));
    expect(group).toHaveTextContent('3s');

    // Act by observing the failure outcome instead.
    rerender(view({ ...tool, tool_state: 'failed', result: 'Failed to read' }));
    // Assert failure stays visible as its own row.
    expect(rows()).toHaveLength(2);
    expect(screen.getByRole('img', { name: 'Tool: failed' })).toBeVisible();

    // Act by opening an inactive session with an unfinished call.
    rerender(view(tool, false));
    // Assert the orphan remains outside with no running indicator.
    expect(rows()).toHaveLength(2);
    expect(group).not.toHaveTextContent('read (1)');
    expect(screen.queryByRole('img', { name: /: running$/ })).toBeNull();
  } finally {
    vi.useRealTimers();
  }
});

// Background commands remain individually visible around a foreground group and keep their original disclosure on result.
it('renders running, completed and unsettled background rows outside the foreground group', () => {
  // Arrange two active background commands ahead of two settled foreground steps.
  vi.useFakeTimers();
  try {
    const start = new Date(2026, 11, 21, 1, 21);
    const stamp = (seconds: number) => new Date(+start + seconds * 1000).toISOString();
    vi.setSystemTime(start);
    const call = (index: number, command: string) =>
      makeEntry(index, {
        kind: 'tool',
        tool_name: 'bash',
        tool_state: 'pending',
        tool_background: true,
        created_at: stamp(0),
        text: undefined,
        tool_args: [{ key: 'command', value: command }],
      });
    const first = call(1, 'make test');
    const second = call(2, 'npm run lint');
    const foreground = ['read', 'edit'].map((tool_name, i) =>
      makeEntry(i + 3, {
        kind: 'tool',
        tool_name,
        tool_state: 'succeeded',
        created_at: stamp(0),
        completed_at: stamp(1),
      }),
    );
    const view = (entries: TranscriptEntry[], sessionActive = true) => (
      <TranscriptView
        sessionId="background"
        entries={[...entries, ...foreground]}
        sessionActive={sessionActive}
        activeTurn={1}
        subagentRoles={{}}
      />
    );

    // Act by mounting the live transcript and advancing its clock.
    const { rerender } = render(view([first, second]));
    act(() => vi.advanceTimersByTime(2000));
    // Assert that foreground steps fold while the background calls show their own icons and timing.
    expect(screen.getByRole('button', { name: /read \(1\), edit \(1\)/ })).toHaveAttribute(
      'aria-expanded',
      'false',
    );
    const [firstHeader, secondHeader] = screen
      .getAllByText('Background')
      .map((label) => label.closest<HTMLElement>('[data-entry]'));
    if (!firstHeader || !secondHeader) throw new Error('Missing background headers');
    for (const header of [firstHeader, secondHeader]) {
      expect(within(header).getByRole('img', { name: 'Tool: running' })).toBeVisible();
      expect(within(header).getByText('Background')).toBeVisible();
      expect(within(header).getByText('2s')).toBeVisible();
    }

    // Act by applying the failure for the second command before the first reports a result.
    const failed: TranscriptEntry = {
      ...second,
      tool_state: 'failed',
      completed_at: stamp(2),
      result: 'Lint failed',
    };
    rerender(view([first, failed]));
    // Assert the second row changed without replacing or settling the first.
    expect(within(firstHeader).getByText('Background')).toBeVisible();
    expect(within(secondHeader).getByRole('img', { name: 'Tool: failed' })).toBeVisible();
    expect(within(secondHeader).queryByText('Background')).toBeNull();

    // Act by applying the empty success and opening both command rows.
    const success: TranscriptEntry = {
      ...first,
      tool_state: 'succeeded',
      completed_at: stamp(3),
      result: '',
    };
    rerender(view([success, failed]));
    act(() => vi.advanceTimersByTime(5000));
    fireEvent.click(within(firstHeader).getByRole('button'));
    fireEvent.click(within(secondHeader).getByRole('button'));
    // Assert the existing rows preserve order, arguments and their own frozen results.
    expect(within(firstHeader).getByRole('img', { name: 'Tool: succeeded' })).toBeVisible();
    expect(within(firstHeader).getByText('3s')).toBeVisible();
    expect(within(secondHeader).getByText('2s')).toBeVisible();
    expect(
      firstHeader.compareDocumentPosition(secondHeader) & Node.DOCUMENT_POSITION_FOLLOWING,
    ).toBeTruthy();
    expect(screen.queryByText('Background')).toBeNull();
    expect(screen.getAllByText('command', { selector: 'dt code' })).toHaveLength(2);
    expect(screen.getByText('make test')).toBeVisible();
    expect(screen.getByText('npm run lint')).toBeVisible();
    expect(screen.getByText('Result')).toBeVisible();
    expect(screen.getByText('(no output)')).toBeVisible();
    expect(screen.getByText('Error')).toBeVisible();
    expect(screen.getByText('Lint failed')).toBeVisible();

    // Act by viewing a different settled turn whose command never returned a result.
    const unfinished = call(5, 'sleep 60');
    rerender(view([failed, unfinished], false));
    // Assert the row has only the neutral icon and start time, and remains outside the group.
    const orphanHeader = screen.getByText('No result').closest<HTMLElement>('[data-entry]');
    if (!orphanHeader) throw new Error('Missing unsettled header');
    expect(within(orphanHeader).getByRole('img', { name: 'Tool' })).toBeVisible();
    expect(within(orphanHeader).getByText('01:21')).toBeVisible();
    expect(orphanHeader).not.toHaveTextContent(/\b\d+s\b/);
    expect(screen.getByRole('button', { name: /read \(1\), edit \(1\)/ })).toHaveAttribute(
      'aria-expanded',
      'false',
    );
  } finally {
    vi.useRealTimers();
  }
});

describe('TranscriptView folding and auto-follow', () => {
  // Expanded live groups retain their child disclosures as calls settle and new answers arrive.
  it('shows messages in full, folds activity and preserves manual toggles across live patches', async () => {
    // Arrange prompt, answer, thinking, and tool entries.
    const promptEntry = makeEntry(0, { kind: 'prompt', text: 'UNIQUE_PROMPT_FULL_BODY' });
    const thinkingEntry = makeEntry(1, { kind: 'thinking', text: 'UNIQUE_THINKING_FULL_BODY' });
    const toolEntry = makeEntry(2, {
      kind: 'tool',
      tool_name: 'run_command',
      tool_state: 'pending',
      detail: 'go test ./...',
      result: 'UNIQUE_TOOL_RESULT_BODY',
    });
    const answerEntry = makeEntry(3, {
      kind: 'answer',
      text: 'Answer heading\n\nUNIQUE_ANSWER_SECOND_LINE',
    });
    const initialEntries: TranscriptEntry[] = [promptEntry, thinkingEntry, toolEntry, answerEntry];

    const { rerender } = render(
      <TranscriptView
        sessionId="sf-1"
        sessionActive
        activeTurn={1}
        entries={initialEntries}
        subagentRoles={{}}
      />,
    );

    // Assert the prompt and answer show their bodies once without expanding activity.
    await waitFor(() => expect(screen.getByText('UNIQUE_PROMPT_FULL_BODY')).toBeVisible());
    expect(screen.getByText('UNIQUE_ANSWER_SECOND_LINE')).toBeVisible();
    const answerHeader = screen.getByText('Answer').closest('.sf-entry-toggle');
    fireEvent.click(screen.getByText('Answer'));
    expect(answerHeader).toHaveAttribute('aria-expanded', 'false');
    expect(screen.queryByText('UNIQUE_TOOL_RESULT_BODY')).not.toBeInTheDocument();

    // Act by opening the live step group, then its tool disclosure.
    fireEvent.click(screen.getByRole('button', { name: /run_command \(1\), 1 thought/ }));
    const toolIcon = screen.getByRole('img', { name: 'Tool: running' });
    expect(toolIcon).toBeVisible();
    expect(toolIcon).toHaveAttribute('data-call-state', 'pending');
    const toolHeader = toolIcon.closest('.sf-entry-toggle');
    expect(toolHeader).not.toBeNull();
    if (!toolHeader) {
      throw new Error('expected tool collapse header');
    }
    fireEvent.click(toolHeader);
    expect(screen.getByText('UNIQUE_TOOL_RESULT_BODY')).toBeInTheDocument();

    // Act apply live patch updating entry 2 and appending entry 4.
    const updatedEntries: TranscriptEntry[] = [
      promptEntry,
      thinkingEntry,
      {
        ...toolEntry,
        tool_state: 'succeeded',
        result: 'UPDATED_TOOL_RESULT_BODY',
      },
      answerEntry,
      makeEntry(4, { kind: 'answer', text: 'New streamed answer\n\nUNIQUE_STREAMED_BODY' }),
    ];
    rerender(<TranscriptView sessionId="sf-1" entries={updatedEntries} subagentRoles={{}} />);

    // Assert its group and its child tool both retain their manual disclosures after settling.
    expect(screen.getByRole('button', { name: /run_command \(1\), 1 thought/ })).toHaveAttribute(
      'aria-expanded',
      'true',
    );
    expect(screen.getByText('UPDATED_TOOL_RESULT_BODY')).toBeInTheDocument();
    expect(answerHeader).toHaveAttribute('aria-expanded', 'false');
    expect(screen.getByText('UNIQUE_STREAMED_BODY')).toBeVisible();

    // Act by reopening the older answer without changing the streamed row.
    fireEvent.click(screen.getAllByRole('button', { name: /Answer/ })[0] as HTMLElement);
    // Assert the answer body is restored and no toolbar is necessary.
    expect(screen.getByText('UNIQUE_ANSWER_SECOND_LINE')).toBeInTheDocument();
    expect(screen.getByText('UNIQUE_STREAMED_BODY')).toBeInTheDocument();
    expect(
      screen.queryByRole('button', { name: /expand all|collapse all/i }),
    ).not.toBeInTheDocument();
  });

  // Settled group duration and end time reflect the latest completion across overlapping members.
  it('uses the latest completion across out-of-order overlapping calls in a step group', async () => {
    // Arrange an active long command followed by a shorter read that finishes first.
    const longStart = new Date(2026, 11, 21, 12, 0, 0).toISOString();
    const shortStart = new Date(2026, 11, 21, 12, 0, 1).toISOString();
    const shortEnd = new Date(2026, 11, 21, 12, 0, 2).toISOString();
    const longEnd = new Date(2026, 11, 21, 12, 1, 0).toISOString();
    const longCmd = makeEntry(1, {
      kind: 'tool',
      tool_name: 'execute',
      tool_state: 'pending',
      turn_number: 1,
      created_at: longStart,
    });
    const quickRead = makeEntry(2, {
      kind: 'tool',
      tool_name: 'read',
      tool_state: 'succeeded',
      turn_number: 1,
      created_at: shortStart,
      completed_at: shortEnd,
    });
    const { rerender } = render(
      <TranscriptView
        sessionId="sf-overlap"
        sessionActive
        activeTurn={1}
        entries={[longCmd, quickRead]}
        subagentRoles={{}}
      />,
    );

    // Act by settling the earlier-started long command one minute later.
    rerender(
      <TranscriptView
        sessionId="sf-overlap"
        sessionActive
        activeTurn={1}
        entries={[{ ...longCmd, tool_state: 'succeeded', completed_at: longEnd }, quickRead]}
        subagentRoles={{}}
      />,
    );

    // Assert the collapsed group reflects the full 1m span paired with start time 12:00 (no end-time range).
    const group = await screen.findByRole('button', { name: /execute \(1\), read \(1\)/ });
    expect(group.querySelector('.sf-op-duration')).toHaveTextContent('1m');
    expect(group.querySelector('time')).toHaveAttribute('datetime', longStart);
    expect(group.querySelector('time')).toHaveTextContent('12:00');
    expect(group.querySelector('.sf-op-timing')).toHaveAttribute(
      'data-timing-label',
      'Dec 21, 12:00:00 · 1m',
    );
  });
});
