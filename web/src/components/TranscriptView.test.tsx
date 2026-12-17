import { act, fireEvent, render, screen } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import type { TranscriptEntry } from '../api/types';
import { TranscriptView } from './TranscriptView';

function makeEntry(index: number, overrides: Partial<TranscriptEntry> = {}): TranscriptEntry {
  return {
    index,
    kind: 'prompt',
    hidden: false,
    turn_number: 1,
    created_at: '2026-12-17T08:00:00Z',
    status: 'info',
    text: `Prompt body ${index}`,
    ...overrides,
  };
}

function mockScrollMetrics(
  el: HTMLElement,
  metrics: { scrollHeight: number; clientHeight: number; scrollTop: number },
): void {
  Object.defineProperty(el, 'scrollHeight', {
    configurable: true,
    value: metrics.scrollHeight,
  });
  Object.defineProperty(el, 'clientHeight', {
    configurable: true,
    value: metrics.clientHeight,
  });
  let currentScrollTop = metrics.scrollTop;
  Object.defineProperty(el, 'scrollTop', {
    configurable: true,
    get: () => currentScrollTop,
    set: (next: number) => {
      currentScrollTop = next;
    },
  });
}

describe('TranscriptView folding and auto-follow', () => {
  // Verifies all entry categories render collapsed by default, support single and bulk toggles, and preserve activeKeys across live updates.
  it('collapses entries by default, supports single and bulk toggle, and preserves activeKeys across live patches', () => {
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
      <TranscriptView sessionId="sf-1" entries={initialEntries} subagentRoles={{}} />,
    );

    // Assert every entry body is collapsed by default.
    expect(screen.queryByText('UNIQUE_ANSWER_SECOND_LINE')).not.toBeInTheDocument();
    expect(screen.queryByText('UNIQUE_TOOL_RESULT_BODY')).not.toBeInTheDocument();

    // Act expand only entry 2 (tool) by clicking its collapse header.
    const toolHeader = screen.getByText(/run_command/i).closest('.ant-collapse-header');
    expect(toolHeader).not.toBeNull();
    if (!toolHeader) {
      throw new Error('expected tool collapse header');
    }
    fireEvent.click(toolHeader);
    expect(screen.getByText('UNIQUE_TOOL_RESULT_BODY')).toBeInTheDocument();
    expect(screen.queryByText('UNIQUE_ANSWER_SECOND_LINE')).not.toBeInTheDocument();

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

    // Assert entry 2 stayed expanded with updated content while newly appended entry 4 stayed collapsed.
    expect(screen.getByText('UPDATED_TOOL_RESULT_BODY')).toBeInTheDocument();
    expect(screen.queryByText('UNIQUE_STREAMED_BODY')).not.toBeInTheDocument();

    // Act click Expand all -> reveals all bodies.
    fireEvent.click(screen.getByRole('button', { name: /expand all/i }));
    expect(screen.getByText('UNIQUE_ANSWER_SECOND_LINE')).toBeInTheDocument();
    expect(screen.getByText('UNIQUE_STREAMED_BODY')).toBeInTheDocument();

    // Act click Collapse all -> collapses every panel back to aria-expanded="false".
    fireEvent.click(screen.getByRole('button', { name: /collapse all/i }));
    const headers = Array.from(document.querySelectorAll('.ant-collapse-header'));
    expect(headers.length).toBe(5);
    for (const header of headers) {
      expect(header).toHaveAttribute('aria-expanded', 'false');
    }
    expect(screen.getByRole('button', { name: /expand all/i })).toBeInTheDocument();
  });

  // Verifies auto-follow scrolls on arrival at bottom, pauses on user scroll-up, and resumes on Jump to live tail.
  it('auto-follows at bottom, pauses on user scroll-up, and resumes via Jump to live tail', () => {
    const entries = [makeEntry(0, { text: 'first' }), makeEntry(1, { text: 'second' })];
    const { rerender } = render(
      <TranscriptView sessionId="sf-1" entries={entries} subagentRoles={{}} />,
    );

    const scroller = screen.getByTestId('transcript-scroll-container');
    mockScrollMetrics(scroller, { scrollHeight: 1000, clientHeight: 400, scrollTop: 600 });

    // Act append new entry while at bottom -> auto-scrolls to new scrollHeight.
    Object.defineProperty(scroller, 'scrollHeight', { configurable: true, value: 1200 });
    rerender(
      <TranscriptView
        sessionId="sf-1"
        entries={[...entries, makeEntry(2, { text: 'third' })]}
        subagentRoles={{}}
      />,
    );
    expect(scroller.scrollTop).toBe(1200);
    expect(screen.queryByRole('button', { name: /jump to live tail/i })).not.toBeInTheDocument();

    // Act user scrolls up well above the 20px bottom threshold.
    scroller.scrollTop = 200;
    fireEvent.scroll(scroller);

    // Assert Jump to live tail button appears and incoming entries do not jump scrollTop.
    const jumpButton = screen.getByRole('button', { name: /jump to live tail/i });
    expect(jumpButton).toBeInTheDocument();

    Object.defineProperty(scroller, 'scrollHeight', { configurable: true, value: 1500 });
    rerender(
      <TranscriptView
        sessionId="sf-1"
        entries={[...entries, makeEntry(2, { text: 'third' }), makeEntry(3, { text: 'fourth' })]}
        subagentRoles={{}}
      />,
    );
    expect(scroller.scrollTop).toBe(200);

    // Act click Jump to live tail -> scrolls to bottom and hides the button.
    fireEvent.click(jumpButton);
    expect(scroller.scrollTop).toBe(1500);
    expect(screen.queryByRole('button', { name: /jump to live tail/i })).not.toBeInTheDocument();
  });

  // Verifies SubagentCallBody hides raw_result on init while displaying structured subagent/workflow lists.
  it('omits raw_result for init subagent calls while rendering structured lists', () => {
    const initEntry = makeEntry(0, {
      kind: 'subagent',
      status: 'success',
      subagent: {
        op: 'init',
        state: 'succeeded',
        raw_result: 'SECRET_RAW_TOKEN_PAYLOAD',
        list_parsed: false,
        wait_parsed: false,
        wait_timeout: false,
        status_parsed: false,
        init_subagents: [{ name: 'coder', description: 'Writes code' }],
        available_workflows: [{ id: 'subagent-coding', description: 'Coding workflow' }],
      },
    });

    render(<TranscriptView sessionId="sf-init" entries={[initEntry]} subagentRoles={{}} />);

    const header = document.querySelector('.ant-collapse-header');
    expect(header).not.toBeNull();
    if (!header) {
      throw new Error('expected collapse header');
    }
    fireEvent.click(header);

    expect(screen.getByText('coder')).toBeInTheDocument();
    expect(screen.getByText('subagent-coding')).toBeInTheDocument();
    expect(screen.queryByText('SECRET_RAW_TOKEN_PAYLOAD')).not.toBeInTheDocument();
  });

  // Verifies Finding #7: auto-follow re-scrolls to scrollHeight on in-place subagent_wait updates and earlier entry detail growth.
  it('re-scrolls to bottom on in-place subagent_wait result growth and earlier entry updates while auto-follow is active', () => {
    const earlierTool = makeEntry(0, {
      kind: 'tool',
      tool_name: 'run_command',
      tool_state: 'pending',
      detail: 'initial',
    });
    const waitEntry = makeEntry(1, {
      kind: 'subagent',
      status: 'info',
      subagent: {
        op: 'subagent_wait',
        state: 'pending',
        session_ids: ['child-1'],
        list_parsed: false,
        wait_parsed: false,
        wait_timeout: false,
        status_parsed: false,
      },
    });

    const { rerender } = render(
      <TranscriptView
        sessionId="sf-inplace"
        lastEventSeq={2}
        entries={[earlierTool, waitEntry]}
        subagentRoles={{}}
      />,
    );

    const scroller = screen.getByTestId('transcript-scroll-container');
    mockScrollMetrics(scroller, { scrollHeight: 800, clientHeight: 400, scrollTop: 400 });

    // Act update expanded subagent_wait entry in place with wait_results (same entry count, same text/result fields).
    Object.defineProperty(scroller, 'scrollHeight', { configurable: true, value: 1150 });
    const updatedWait: TranscriptEntry = {
      ...waitEntry,
      status: 'success',
      subagent: {
        op: 'subagent_wait',
        state: 'succeeded',
        session_ids: ['child-1'],
        list_parsed: false,
        wait_parsed: true,
        wait_timeout: false,
        status_parsed: false,
        wait_results: [{ id: 'child-1', outcome: 'completed', response: 'Detailed report body' }],
      },
    };
    rerender(
      <TranscriptView
        sessionId="sf-inplace"
        lastEventSeq={3}
        entries={[earlierTool, updatedWait]}
        subagentRoles={{ 'child-1': 'investigator' }}
      />,
    );

    // Assert scrollTop tracked the grown scrollHeight.
    expect(scroller.scrollTop).toBe(1150);

    // Act update an earlier non-final entry's detail in place.
    Object.defineProperty(scroller, 'scrollHeight', { configurable: true, value: 1400 });
    rerender(
      <TranscriptView
        sessionId="sf-inplace"
        lastEventSeq={4}
        entries={[
          { ...earlierTool, tool_state: 'succeeded', detail: 'expanded output' },
          updatedWait,
        ]}
        subagentRoles={{ 'child-1': 'investigator' }}
      />,
    );

    // Assert scrollTop again followed the grown scrollHeight.
    expect(scroller.scrollTop).toBe(1400);
  });

  it('CopyButton resets its timer on repeat clicks and suppresses clipboard rejections', async () => {
    vi.useFakeTimers();
    const originalClipboard = navigator.clipboard;
    try {
      // Arrange clipboard mock that resolves first and then rejects.
      const writeText = vi
        .fn<(text: string) => Promise<void>>()
        .mockResolvedValueOnce(undefined)
        .mockResolvedValueOnce(undefined)
        .mockRejectedValueOnce(new Error('permission denied'));
      Object.defineProperty(navigator, 'clipboard', {
        configurable: true,
        value: { writeText },
      });

      const entry = makeEntry(1, { kind: 'prompt', text: 'Payload text' });
      const { unmount } = render(
        <TranscriptView
          sessionId="sf-copy"
          lastEventSeq={1}
          entries={[entry]}
          subagentRoles={{}}
        />,
      );

      // Expand the collapsed entry so CopyButton is rendered.
      fireEvent.click(screen.getByText('Payload text'));
      const copyButton = screen.getByRole('button', { name: /Copy/i });

      // Act click Copy, advance 1000ms, then click again so the reset timer must extend.
      await act(async () => {
        fireEvent.click(copyButton);
        await Promise.resolve();
      });
      expect(screen.getByRole('button', { name: /Copied/i })).toBeTruthy();

      act(() => {
        vi.advanceTimersByTime(1000);
      });
      await act(async () => {
        fireEvent.click(screen.getByRole('button', { name: /Copied/i }));
        await Promise.resolve();
      });

      // Assert still Copied after another 1000ms (2000ms since first click, 1000ms since second).
      act(() => {
        vi.advanceTimersByTime(1000);
      });
      expect(screen.getByRole('button', { name: /Copied/i })).toBeTruthy();

      // Assert resets to Copy once 1500ms elapse after the second click.
      act(() => {
        vi.advanceTimersByTime(500);
      });
      expect(screen.getByRole('button', { name: /Copy/i })).toBeTruthy();

      // Act trigger a rejected clipboard write and verify no unhandled rejection occurs.
      await act(async () => {
        fireEvent.click(screen.getByRole('button', { name: /Copy/i }));
        await Promise.resolve();
      });
      expect(writeText).toHaveBeenCalledTimes(3);

      unmount();
    } finally {
      Object.defineProperty(navigator, 'clipboard', {
        configurable: true,
        value: originalClipboard,
      });
      vi.useRealTimers();
    }
  });
});
