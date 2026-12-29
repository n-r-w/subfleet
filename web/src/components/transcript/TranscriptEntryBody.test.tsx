import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import type { TranscriptEntry } from '../../api/types';
import { renderDiagram, renderMath } from '../../markdown/engines';
import * as markdownRenderer from '../../markdown/render';
import { type ThemeMode, ThemeModeContext } from '../../state/theme';
import { renderStream } from '../../test/virtual';
import { Answer, TranscriptEntryBody } from './TranscriptEntryBody';
import { TranscriptView } from './TranscriptView';

// A streaming answer publishes on the first update's deadline and flushes on lifecycle boundaries.
it('throttles paired text and grants without delaying settlement or replacement', () => {
  // Arrange a stream with a local file grant and two click handlers.
  vi.useFakeTimers();
  const source = { kind: 'task' as const, cursor: 7, item: 'answer' };
  const parse = vi.spyOn(markdownRenderer, 'renderMarkdownDocument');
  const oldClick = vi.fn();
  const currentClick = vi.fn();
  const content = (
    text: string,
    token: string,
    streamingKey?: string,
    onOpenFile = currentClick,
    cursor = source.cursor,
  ) => (
    <Answer
      text={`${text} [file](./notes.md)`}
      links={[{ raw_target: './notes.md', token }]}
      streamingKey={streamingKey}
      source={cursor === source.cursor ? source : { ...source, cursor }}
      onOpenFile={onOpenFile}
    />
  );
  const view = render(content('First', 'original', 'a', oldClick));
  try {
    // Act by streaming twice within the same window and replacing the click handler.
    view.rerender(content('Second', 'second', 'a'));
    act(() => vi.advanceTimersByTime(60));
    view.rerender(content('Third', 'third', 'a', currentClick, 9));

    // Assert the displayed text still uses its matching grant and the current callback.
    expect(view.container).toHaveTextContent('First');
    const link = screen.getByRole('link', { name: 'file' });
    expect(link.getAttribute('href')).toContain('original');
    fireEvent.click(link);
    expect(currentClick).toHaveBeenCalledExactlyOnceWith(
      expect.objectContaining({
        token: 'original',
        sourceRef: expect.objectContaining({ cursor: 7 }),
      }),
    );
    expect(parse).toHaveBeenCalledTimes(1);
    expect(oldClick).not.toHaveBeenCalled();

    // Act and assert: the second update did not move the first update's deadline.
    act(() => vi.advanceTimersByTime(30));
    expect(view.container).toHaveTextContent('Third');
    expect(screen.getByRole('link', { name: 'file' }).getAttribute('href')).toContain('third');
    expect(parse).toHaveBeenCalledTimes(2);

    // Act and assert: subsequent updates publish on the next bounded deadline.
    view.rerender(content('Fourth', 'fourth', 'a'));
    act(() => vi.advanceTimersByTime(60));
    view.rerender(content('Fifth', 'fifth', 'a'));
    act(() => vi.advanceTimersByTime(30));
    expect(view.container).toHaveTextContent('Fifth');
    expect(parse).toHaveBeenCalledTimes(3);

    // Act and assert a replacement flushes immediately and fences the old timer.
    view.rerender(content('Withheld', 'withheld', 'a'));
    view.rerender(content('Replacement', 'replacement', 'b'));
    expect(view.container).toHaveTextContent('Replacement');
    act(() => vi.advanceTimersByTime(90));
    expect(view.container).toHaveTextContent('Replacement');

    // Act and assert settlement flushes even with a pending same-item update.
    view.rerender(content('Withheld again', 'pending', 'b'));
    const settled = { text: 'Settled', source, links: undefined, onOpenFile: currentClick };
    view.rerender(<Answer {...settled} />);
    expect(view.container).toHaveTextContent('Settled');
    expect(vi.getTimerCount()).toBe(0);

    // Act and assert: an equivalent settled answer needs no new Markdown document.
    const parses = parse.mock.calls.length;
    view.rerender(<Answer {...settled} />);
    expect(parse).toHaveBeenCalledTimes(parses);
  } finally {
    view.unmount();
    parse.mockRestore();
    vi.useRealTimers();
  }
});

vi.mock('../../markdown/engines', () => ({ renderDiagram: vi.fn(), renderMath: vi.fn() }));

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

describe('transcript Markdown', () => {
  // Finished diagram fences and math render while an open streamed fence stays source code.
  it('renders only closed diagram fences and keeps diagrams inert', async () => {
    // Arrange renderer results, an unfinished fence, and ordinary Markdown.
    const svg = '<svg xmlns="http://www.w3.org/2000/svg"><text>A → B</text></svg>';
    vi.mocked(renderDiagram).mockResolvedValue(svg);
    vi.mocked(renderMath).mockImplementation(async (math) => `<b>${math.toUpperCase()}</b>`);
    const partial =
      '<span data-sf-markdown-embed="0" onclick="forged()">Untrusted HTML</span>\n\n' +
      'Inline $x+1$, literal `$y$`, ![$label$](/missing).\n\n' +
      '$$\nz+1\n$$\n\n> ~~~graphviz\n> digraph { a -> b }\n> ~~~\n\n```mermaid\nflowchart LR\nA-->B';
    const body = (text: string, mode: ThemeMode = 'dark') => (
      <ThemeModeContext value={mode}>
        <TranscriptEntryBody entry={{ ...base, text }} subagentRoles={{}} />
      </ThemeModeContext>
    );

    // Act by rendering the streaming answer before the last fence closes.
    const { container, rerender } = render(body(partial));

    // Assert finished blocks render and the last fence still shows ordinary code.
    expect(await screen.findByText('X+1')).toBeVisible();
    expect(screen.getAllByText('X+1')).toHaveLength(1);
    expect(screen.getByText('Untrusted HTML')).not.toHaveAttribute('onclick');
    expect(await screen.findByText('Z+1')).toBeVisible();
    expect(screen.getByText('$y$')).toHaveProperty('tagName', 'CODE');
    expect(screen.getByText('Image unavailable: $label$')).toBeVisible();
    const dot = await screen.findByRole('img', { name: /graphviz/i });
    expect(decodeURIComponent(dot.getAttribute('src') ?? '')).toContain(svg);
    expect(renderDiagram).toHaveBeenCalledWith('dot', 'digraph { a -> b }', expect.any(Boolean));
    expect(screen.queryByRole('img', { name: /mermaid/i })).toBeNull();
    expect(renderDiagram).not.toHaveBeenCalledWith('mermaid', expect.anything(), expect.anything());
    expect(container.querySelector('code.language-mermaid')).toHaveTextContent('A-->B');

    // Act by closing the fence and inspecting the rendered diagram.
    const closed = `${partial}\n\x60\x60\x60`;
    rerender(body(closed));
    const mermaid = await screen.findByRole('img', { name: /mermaid/i });
    expect(mermaid).toBeVisible();
    if (!mermaid.parentElement) throw new Error('Missing Mermaid figure');
    const figure = within(mermaid.parentElement);
    fireEvent.click(figure.getByRole('button', { name: 'Show diagram source' }));

    // Assert a successful diagram can be inspected as source without using the clipboard.
    expect(screen.getByText('flowchart LR A-->B')).toHaveProperty('tagName', 'CODE');

    // Act by returning to the image and opening the expanded viewer.
    fireEvent.click(screen.getByRole('button', { name: 'Hide diagram source' }));
    fireEvent.click(figure.getByRole('button', { name: 'Expand diagram' }));

    // Assert the result opens in a dialog without inserting the diagram SVG into the document.
    const dialog = await screen.findByRole('dialog');
    expect(within(dialog).getByRole('img', { name: /mermaid/i })).toBeInTheDocument();
    expect(container.querySelector('svg text')).toBeNull();
    expect(
      vi.mocked(renderDiagram).mock.calls.filter(([language]) => language === 'dot'),
    ).toHaveLength(1);

    // Act by switching the workbench palette without changing the streamed document.
    rerender(body(closed, 'light'));

    // Assert the selected diagram is rerendered for light mode without closing the dialog.
    await waitFor(() =>
      expect(renderDiagram).toHaveBeenCalledWith('mermaid', 'flowchart LR\nA-->B', false),
    );
    expect(within(dialog).getByRole('img', { name: /mermaid/i })).toBeInTheDocument();
  });

  // Zoom is relative to the fitted diagram; dragging moves the viewport until release.
  it('zooms, pans and restores an expanded diagram', async () => {
    // Arrange a rendered diagram in the modal.
    vi.mocked(renderDiagram).mockResolvedValue('<svg xmlns="http://www.w3.org/2000/svg"/>');
    const text = '```mermaid\nflowchart LR\nA-->B\n```';
    render(<TranscriptEntryBody entry={{ ...base, text }} subagentRoles={{}} />);
    fireEvent.click(await screen.findByRole('button', { name: /expand diagram/i }));
    const dialog = within(await screen.findByRole('dialog'));
    const image = dialog.getByRole('img', { name: /mermaid/i });
    const viewport = image.parentElement;
    if (!viewport) throw new Error('Missing diagram viewport');
    Object.defineProperty(viewport, 'setPointerCapture', { value: vi.fn() });
    const zoom = dialog.getByRole('button', { name: /zoom in/i });
    const percentage = dialog.getByRole('status');

    // Act and assert: successive clicks compound, and zooming out reverses a step.
    fireEvent.click(zoom);
    expect(percentage).toHaveTextContent('120%');
    fireEvent.click(zoom);
    expect(percentage).toHaveTextContent('144%');
    fireEvent.click(dialog.getByRole('button', { name: /zoom out/i }));
    expect(percentage).toHaveTextContent('120%');

    // Act and assert: a wheel gesture zooms in smaller increments and consumes scrolling.
    expect(fireEvent.wheel(image, { deltaY: -50, clientX: 60, clientY: 40 })).toBe(false);
    expect(percentage).toHaveTextContent(/^12[1-9]%$/);

    // Act by dragging left and up, then moving again after release.
    fireEvent.pointerDown(image, { pointerId: 1, button: 0, clientX: 90, clientY: 80 });
    fireEvent.pointerMove(viewport, { pointerId: 1, clientX: 40, clientY: 50 });
    fireEvent.pointerUp(viewport, { pointerId: 1 });
    fireEvent.pointerMove(viewport, { pointerId: 1, clientX: 10, clientY: 10 });

    // Assert only the captured gesture scrolled the viewport.
    expect(viewport.scrollLeft).toBe(50);
    expect(viewport.scrollTop).toBe(30);

    // Act and assert: fitting restores the initial scale and prevents further zoom out.
    fireEvent.click(dialog.getByRole('button', { name: /fit to window/i }));
    expect(percentage).toHaveTextContent('100%');
    expect(dialog.getByRole('button', { name: /zoom out/i })).toBeDisabled();
  });

  // Math can interrupt prose without treating ordinary prices, links, or code as equations.
  it('renders TeX delimiters and preserves non-math Markdown', async () => {
    // Arrange Markdown with conventional TeX and dollar delimiters around ordinary content.
    vi.mocked(renderMath).mockImplementation(async (math) => `<b>${math.toUpperCase()}</b>`);
    const text = String.raw`Prices are $20 or $30. Inline \(r+1\) and [documentation](https://example.org/$value).
\[
q+1
\]
Next paragraph.
$$p+1$$`;

    // Act by rendering the answer with math immediately after prose.
    render(<TranscriptEntryBody entry={{ ...base, text }} subagentRoles={{}} />);

    // Assert complete expressions render and the literal prices and link survive.
    expect(await screen.findByText('R+1')).toBeVisible();
    expect(await screen.findByText('Q+1')).toBeVisible();
    expect(await screen.findByText('P+1')).toBeVisible();
    expect(screen.getByText(/^Prices are \$20 or \$30\./)).toBeVisible();
    expect(screen.getByRole('link', { name: 'documentation' })).toHaveAttribute(
      'href',
      'https://example.org/$value',
    );
  });

  // An unpaintable diagram keeps its original source instead of showing a broken image.
  it('falls back to source when the rendered image cannot load', async () => {
    // Arrange a diagram whose output cannot be decoded by the browser.
    vi.mocked(renderDiagram).mockResolvedValueOnce('invalid SVG');
    render(
      <TranscriptEntryBody
        entry={{ ...base, text: '\x60\x60\x60nomnoml\n[Widget]\n\x60\x60\x60' }}
        subagentRoles={{}}
      />,
    );

    // Act by reporting the image failure.
    fireEvent.error(await screen.findByRole('img', { name: /nomnoml/i }));

    // Assert the diagram's code is readable and copyable again.
    expect(await screen.findByText('[Widget]')).toHaveProperty('tagName', 'CODE');
    expect(screen.getByRole('button', { name: 'Copy diagram source' })).toBeInTheDocument();
  });

  // Failures show the original source as inert text and keep source copy available.
  it('shows the rendering error and copies the original diagram source', async () => {
    // Arrange a failing diagram renderer and a clipboard.
    const source = 'shape <img onerror="forged">';
    vi.mocked(renderDiagram).mockRejectedValueOnce(new Error('Invalid shape'));
    const writeText = vi.fn().mockResolvedValue(undefined);
    vi.stubGlobal('navigator', { ...navigator, clipboard: { writeText } });
    try {
      // Act by rendering a failed diagram and copying its source.
      render(
        <TranscriptEntryBody
          entry={{ ...base, text: `\x60\x60\x60d2\n${source}\n\x60\x60\x60` }}
          subagentRoles={{}}
        />,
      );
      fireEvent.click(await screen.findByRole('button', { name: 'Copy diagram source' }));

      // Assert source and its syntax diagnostic stay visible without an import recovery action.
      expect(await screen.findByText('Invalid shape')).toBeVisible();
      expect(screen.queryByRole('button', { name: /reload page/i })).toBeNull();
      expect(screen.getByText(source)).toHaveProperty('tagName', 'CODE');
      await waitFor(() => expect(writeText).toHaveBeenCalledWith(source));
    } finally {
      vi.unstubAllGlobals();
    }
  });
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
    fireEvent.contextMenu(screen.getByText('Answer'), { button: 2, clientX: 80, clientY: 60 });
    fireEvent.click(await screen.findByRole('menuitem', { name: /Copy message/ }));
    await waitFor(() => expect(writeText).toHaveBeenCalledWith(text));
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
