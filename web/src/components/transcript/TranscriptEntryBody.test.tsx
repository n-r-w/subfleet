import { act, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import type { TranscriptEntry } from '../../api/types';
import { renderStream } from '../../test/virtual';
import { TranscriptEntryBody } from './TranscriptEntryBody';
import { TranscriptView } from './TranscriptView';

const base: TranscriptEntry = {
  index: 7,
  kind: 'answer',
  created_at: 'now',
  hidden: false,
  turn_number: 1,
  status: 'info',
};

// Native waits show role previews, unread results, and inactive sessions without exposing local IDs.
it('uses roles instead of session identifiers in subagent previews and results', async () => {
  // Arrange a wait returning an empty response and an inactive session.
  const { container } = renderStream(
    <TranscriptView
      sessionId="sf-1"
      entries={[
        { ...base, index: 5, text: 'Ready' },
        {
          ...base,
          index: 6,
          kind: 'subagent',
          subagent: {
            op: 'subagent_start',
            state: 'succeeded',
            started_id: 'sf-3',
            raw_result: '{"session_id":"sf-3"}',
            list_parsed: false,
            status_parsed: false,
            wait_parsed: false,
            wait_timeout: false,
          },
        },
        {
          ...base,
          kind: 'subagent',
          subagent: {
            op: 'subagent_wait',
            timeout_seconds: 1800,
            state: 'succeeded',
            session_ids: ['sf-2', 'sf-3'],
            raw_result: '{"notice":"internal notice"}',
            wait_results: [{ id: 'sf-2', outcome: 'completed', response: '' }],
            wait_inactive_session_ids: ['sf-3'],
            list_parsed: false,
            status_parsed: false,
            wait_parsed: true,
            wait_timeout: false,
          },
        },
      ]}
      subagentRoles={{ 'sf-2': 'Reviewer', 'sf-3': 'Analyst' }}
    />,
  );
  // Assert the collapsed row previews the target roles without redundant Waited text.
  await waitFor(() => expect(screen.getByText('Wait · Reviewer, Analyst')).toBeVisible());
  const header = screen.getByText('Wait · Reviewer, Analyst').closest('.sf-entry-header');
  expect(header?.querySelector('svg[data-entity="wait"]')).toHaveAttribute(
    'data-call-state',
    'succeeded',
  );
  expect(container).not.toHaveTextContent(/Waited|Waiting/);
  expect(container).toHaveTextContent('Analyst');
  expect(screen.getByText(/Start.*Analyst/).closest('.sf-entry-static')).not.toBeNull();
  expect(container).not.toHaveTextContent(/sf-\d/);
  // Act by expanding the wait.
  fireEvent.click(screen.getByRole('button', { name: /Reviewer, Analyst/ }));

  // Assert the expanded row accounts for both targets.
  await waitFor(() =>
    expect(screen.getByText('(empty response)', { selector: 'em' })).toBeVisible(),
  );
  expect(screen.queryByRole('button', { name: 'Copy' })).toBeNull();
  expect(screen.getByText('No running task or unread result.')).toBeVisible();
  expect(screen.queryByText(/^(Operation|State|Targets|Waiting targets)$/)).toBeNull();
  expect(container).not.toHaveTextContent('internal notice');
  await waitFor(() => expect(screen.getByText('30m')).toBeVisible());
  expect(container).toHaveTextContent('Reviewer');
  expect(container).not.toHaveTextContent(/Session IDs|Started session|sf-\d/);
});

describe('transcript file links', () => {
  afterEach(() => {
    vi.unstubAllGlobals();
  });
  it('opens local answer images through the viewer and preserves explicit image links', () => {
    // Arrange a local screenshot, a linked badge and an external image.
    const onOpenFile = vi.fn();
    const raw = '/tmp/subfleet-scratch/outgoing-messages/a820.png';
    const entry = {
      ...base,
      text: `![Mockup]( ${raw}) [![Badge](badge.svg)](https://example.org) ![Web](https://example.org/a.png)`,
      file_links: [
        { raw_target: raw, token: 'preview' },
        { raw_target: 'badge.svg', token: 'badge' },
      ],
    };
    // Act on the image itself.
    render(<TranscriptEntryBody entry={entry} subagentRoles={{}} onOpenFile={onOpenFile} />);
    const image = screen.getByRole('img', { name: 'Mockup' });
    fireEvent.click(image);

    // Assert the viewer can refresh the original grant and linked badges keep their destination.
    expect(image).toHaveAttribute('src', '/api/v1/web/files/preview/content');
    expect(onOpenFile).toHaveBeenCalledExactlyOnceWith({
      token: 'preview',
      sourceRef: { kind: 'session', cursor: 7, slot: 0, rawTarget: raw },
    });
    expect(screen.getByRole('link', { name: 'Mockup' })).toHaveAttribute('href', '/files/preview');
    expect(screen.getByRole('link', { name: 'Badge' })).toHaveAttribute(
      'href',
      'https://example.org',
    );
    expect(screen.getByRole('img', { name: 'Web' })).toHaveAttribute(
      'src',
      'https://example.org/a.png',
    );
  });

  it('keeps readable labels for missing or undecodable images and accepts a renewed grant', () => {
    // Arrange a missing image and one that fails after the file check.
    const body = (token: string) => (
      <TranscriptEntryBody
        entry={{
          ...base,
          text: '![Diagram](art/diagram.png) ![Missing](gone.png)',
          file_links: [{ raw_target: 'art/diagram.png', token }],
        }}
        subagentRoles={{}}
      />
    );
    const { rerender } = render(body('old'));
    // Act when the browser cannot decode the image.
    fireEvent.error(screen.getByRole('img', { name: 'Diagram' }));

    // Assert both placeholders are readable and the granted file remains inspectable.
    expect(screen.getByText(/Missing/)).toBeVisible();
    expect(screen.getByRole('link', { name: /Diagram/ })).toHaveAttribute('href', '/files/old');
    expect(screen.getByText(/Diagram/)).toBeVisible();

    // Act on a fresh grant without changing the answer text.
    rerender(body('fresh'));
    // Assert the image can load again.
    expect(screen.getByRole('img', { name: 'Diagram' })).toHaveAttribute(
      'src',
      '/api/v1/web/files/fresh/content',
    );
  });

  it('updates grants without text changes, intercepts only ordinary clicks and copies original Markdown', async () => {
    const writeText = vi.fn().mockResolvedValue(undefined);
    vi.stubGlobal('navigator', { ...navigator, clipboard: { writeText } });
    const onOpenFile = vi.fn();
    const text = '[**source**](a.go#L2-L4) and `a.go#L2-L4`';
    const body = (token: string) => (
      <TranscriptView
        sessionId="a"
        entries={[
          {
            ...base,
            text,
            file_links: [{ raw_target: 'a.go#L2-L4', token, line_start: 2, line_end: 4 }],
          },
        ]}
        subagentRoles={{}}
        onOpenFile={onOpenFile}
      />
    );
    const { rerender } = renderStream(body('first'));
    expect(await screen.findByRole('link', { name: 'source' })).toHaveAttribute(
      'href',
      '/files/first#L2-L4',
    );
    rerender(body('fresh'));
    const link = screen.getByRole('link', { name: 'source' });
    expect(link).toHaveAttribute('href', '/files/fresh#L2-L4');
    const native: boolean[] = [];
    link.parentElement?.parentElement?.addEventListener('click', (e) => {
      native.push(!e.defaultPrevented);
      e.preventDefault();
    });
    for (const options of [
      { ctrlKey: true },
      { metaKey: true },
      { shiftKey: true },
      { altKey: true },
      { button: 1 },
      {},
    ]) {
      fireEvent.click(screen.getByText('source'), options);
    }
    expect(native).toEqual([true, true, true, true, true, false]);
    expect(onOpenFile).toHaveBeenCalledExactlyOnceWith({
      token: 'fresh',
      lineStart: 2,
      lineEnd: 4,
      sourceRef: { kind: 'session', cursor: 7, slot: 0, rawTarget: 'a.go#L2-L4' },
    });
    // Act on the inline code itself rather than the enclosing link.
    fireEvent.click(screen.getByText('a.go#L2-L4'));
    // Assert the drawer receives the original path and copying preserves the backticks.
    expect(onOpenFile).toHaveBeenNthCalledWith(2, {
      token: 'fresh',
      lineStart: 2,
      lineEnd: 4,
      sourceRef: { kind: 'session', cursor: 7, slot: 0, rawTarget: 'a.go#L2-L4' },
    });
    await act(async () => {
      fireEvent.click(screen.getByRole('button', { name: 'Copy message' }));
    });
    expect(writeText).toHaveBeenCalledWith(text);
  });

  it.each([':154–175', ':154—175', '#L154–L175', '#L154—L175'])(
    'links granted line ranges with original punctuation %s',
    (suffix) => {
      const path = `file.go${suffix}`;
      const links = [
        { token: 'grant', raw_target: path.replace(/[–—]/, '-'), line_start: 154, line_end: 175 },
      ];
      render(
        <TranscriptEntryBody
          entry={{ ...base, index: 1, kind: 'prompt', text: path, file_links: links }}
          subagentRoles={{}}
        />,
      );
      expect(screen.getByRole('link', { name: path })).toHaveAttribute(
        'href',
        '/files/grant#L154-L175',
      );
    },
  );
  it('keeps prompt punctuation and ungranted longer URIs as selectable plain text', () => {
    // Arrange real grants whose targets also occur inside longer schemes or URIs.
    const short = 'file:///tmp/x.txt';
    const readme = 'file:///tmp/readme.md';
    const parenthesized = 'file:///tmp/a.md';
    const long = `${short}.go#L7`;
    const text =
      `pro${readme} ${short}\u00a0next [${short}] (${parenthesized}) "${readme}" ${long}, ${short}.go.bak ${short}/extra ${long}0 ./x` +
      '\n(/tmp/foo(1).go), `AGENTS.md` /home/user/repo AGENTS.md.bak\n\n~~~\nAGENTS.md\n~~~\n\n    AGENTS.md';
    const onOpenFile = vi.fn();
    // Act by rendering the prompt without altering its source.
    const { container } = render(
      <TranscriptEntryBody
        entry={{
          ...base,
          kind: 'prompt',
          text,
          file_links: [
            { token: 'a', raw_target: short },
            { token: 'c', raw_target: readme },
            { token: 'd', raw_target: parenthesized },
            { token: 'b', raw_target: long, line_start: 7 },
            { token: 'go', raw_target: '/tmp/foo(1).go' },
            { token: 'md', raw_target: 'AGENTS.md' },
          ],
        }}
        subagentRoles={{}}
        onOpenFile={onOpenFile}
      />,
    );
    // Assert only complete standalone references become anchors.
    expect(container.querySelector('pre')?.textContent).toBe(text);
    expect(screen.getAllByRole('link').map((a) => a.textContent)).toEqual([
      short,
      short,
      parenthesized,
      readme,
      long,
      '/tmp/foo(1).go',
      'AGENTS.md',
    ]);
    fireEvent.click(screen.getByText(long));
    expect(onOpenFile).toHaveBeenCalledWith(
      expect.objectContaining({
        token: 'b',
        lineStart: 7,
        sourceRef: { kind: 'session', cursor: 7, slot: 0, rawTarget: long },
      }),
    );
  });

  it('links only granted scalar and complete JSON values regardless of argument key', () => {
    // Arrange equivalent grants for scalar, metadata and canonical paths values.
    const path = 'a"b\\c.go';
    const changes = JSON.stringify(
      [{ kind: 'update', path: 'update' }, { kind: path, path }, { path: [path] }],
      null,
      2,
    );
    const file_links = [
      { raw_target: path, token: 'a' },
      { raw_target: 'update', token: 'b' },
    ];
    const tool_args = [
      { key: 'Path', value: `  ${path} `, file_links },
      { key: 'changes', value: changes, file_links },
      { key: 'paths', value: JSON.stringify([path, 'not it']), file_links },
      { key: 'files', value: JSON.stringify({ update: path }), file_links },
      { key: 'command', value: `cat ${path}` },
    ];
    const onOpenFile = vi.fn();
    // Act by rendering the structured argument list.
    const { container } = render(
      <TranscriptEntryBody
        entry={{ ...base, kind: 'tool', tool_args }}
        subagentRoles={{}}
        onOpenFile={onOpenFile}
      />,
    );
    // Assert complete values are unchanged and keys or ungranted command text never link.
    const rows = [...container.querySelectorAll('dl dd, .sf-payload pre')];
    expect(rows.map((r) => r.textContent)).toEqual([0, 4, 3, 2, 1].map((i) => tool_args[i]?.value));
    expect(
      rows.map((r) => [...r.querySelectorAll('a')].map((link) => link.getAttribute('href'))),
    ).toEqual([
      ['/files/a'],
      [],
      ['/files/a'],
      ['/files/a'],
      ['/files/b', '/files/b', '/files/a', '/files/a', '/files/a'],
    ]);
    // Act on the canonical path's granted link after the display sort.
    const canonical = rows[3]?.querySelector('a');
    if (!canonical) throw new Error('missing canonical path');
    fireEvent.click(canonical);
    // Assert the grant still refers to the original argument name.
    expect(onOpenFile).toHaveBeenCalledWith(
      expect.objectContaining({
        token: 'a',
        sourceRef: { kind: 'session', cursor: 7, slot: 0, argKey: 'paths', rawTarget: path },
      }),
    );
  });
});

// Expanded generic tools use the unflattened subject and authoritative result only.
it('preserves unique subject and sole result, without duplicating flattened detail', () => {
  // Arrange a tool with empty arguments and a lossy detail preview.
  const { container, rerender } = render(
    <TranscriptEntryBody
      entry={{
        ...base,
        kind: 'tool',
        text: undefined,
        tool_args: [],
        subject: 'input\n  line',
        detail: 'input line',
        result: 'original\n  output',
      }}
      subagentRoles={{}}
    />,
  );
  // Assert both exact payloads are visible and the flattened preview is not a body paragraph.
  expect([...container.querySelectorAll('pre')].map((node) => node.textContent)).toEqual([
    'input\n  line',
    'original\n  output',
  ]);
  // Act by replacing the subject with one already represented as an argument.
  rerender(
    <TranscriptEntryBody
      entry={{
        ...base,
        kind: 'tool',
        text: undefined,
        subject: 'src.go',
        tool_args: [{ key: 'path', value: 'src.go' }],
        result: 'sole output',
      }}
      subagentRoles={{}}
    />,
  );
  // Assert duplicate input is omitted but the result is still framed.
  expect([...container.querySelectorAll('pre')].map((node) => node.textContent)).toEqual([
    'sole output',
  ]);
});
