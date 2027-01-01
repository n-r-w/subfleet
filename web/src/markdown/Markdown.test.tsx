import { fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { createRef } from 'react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { Markdown } from './Markdown';

afterEach(() => vi.unstubAllGlobals());

describe('Markdown fragments', () => {
  // File previews own single line and range jumps, including escaped typography.
  it.each([
    ['L12', undefined],
    ['L12-L20', 20],
    ['L12%E2%80%9420', 20],
  ] as const)('handles #%s without native navigation', (fragment, end) => {
    // Arrange
    const jump = vi.fn();
    render(<Markdown rootRef={createRef()} text={`[jump](#${fragment})`} onLineFragment={jump} />);
    // Act
    const allowed = fireEvent.click(screen.getByRole('link'));
    // Assert
    expect(allowed).toBe(false);
    expect(jump).toHaveBeenCalledWith(12, end);
  });

  // Repeated headings in different answers must not steal each other's jumps.
  it('scrolls only the local heading', () => {
    // Arrange
    render(<Markdown rootRef={createRef()} text="# Overview" />);
    const rootRef = createRef<HTMLDivElement>();
    const { container } = render(
      <Markdown rootRef={rootRef} text={'# Overview\n\n[read](#overview)'} />,
    );
    const heading = within(container).getByRole('heading');
    heading.scrollIntoView = vi.fn();
    // Act
    const allowed = fireEvent.click(screen.getByRole('link'));
    // Assert
    expect(allowed).toBe(false);
    expect(heading.scrollIntoView).toHaveBeenCalledWith({ block: 'start' });
  });

  // Transcript anchors stay local even without a matching heading or file callback.
  it.each(['missing', 'L12', 'bad%'])('suppresses native navigation for #%s', (fragment) => {
    // Arrange
    render(<Markdown rootRef={createRef()} text={`[read](#${fragment})`} />);
    // Act
    const allowed = fireEvent.click(screen.getByRole('link'));
    // Assert
    expect(allowed).toBe(false);
  });
});

describe('Markdown code blocks', () => {
  // Fenced and indented code blocks expose raw-code copy controls and keep literal text inert.
  it('renders fenced and indented code blocks with copy controls and optional language labels', async () => {
    // Arrange a Markdown document with tagged, untagged, and indented code blocks plus file grants.
    const writeText = vi.fn().mockResolvedValue(undefined);
    vi.stubGlobal('navigator', { ...navigator, clipboard: { writeText } });
    const goCode = 'fmt.Println("<tag>&amp;", "README.md")';
    const plainCode = 'README.md\nline two';
    const indentedCode = 'service.go';
    const markdown = [
      '```go title="main.go"',
      goCode,
      '```',
      '',
      '```',
      plainCode,
      '```',
      '',
      `    ${indentedCode}`,
    ].join('\n');
    const fileLinks = [
      { raw_target: 'README.md', token: '0' },
      { raw_target: 'service.go', token: '1' },
    ];
    const rootRef = createRef<HTMLDivElement>();

    // Act by rendering the Markdown document.
    const { container } = render(
      <Markdown text={markdown} fileLinks={fileLinks} rootRef={rootRef} />,
    );

    // Assert each code block renders its header, exact raw text, and no rewritten links or tags.
    const blocks = container.querySelectorAll<HTMLElement>('.sf-md-code');
    expect(blocks).toHaveLength(3);
    const [goBlock, plainBlock, indentedBlock] = blocks;
    if (!goBlock || !plainBlock || !indentedBlock) throw new Error('Missing code blocks');
    expect(within(goBlock).getByText('go')).toBeVisible();
    expect(goBlock.querySelector('.sf-md-code-lang')?.textContent).toBe('go');
    expect(goBlock.querySelector('code')).toHaveClass('language-go');
    expect(goBlock.querySelector('code')?.textContent).toBe(goCode);
    expect(plainBlock.querySelector('.sf-md-code-lang')).toBeNull();
    expect(plainBlock.querySelector('code')?.textContent).toBe(plainCode);
    expect(indentedBlock.querySelector('.sf-md-code-lang')).toBeNull();
    expect(indentedBlock.querySelector('code')?.textContent).toBe(indentedCode);
    expect(container.querySelector('pre a, tag')).toBeNull();

    // Act by copying both the language-tagged and untagged blocks.
    fireEvent.click(within(goBlock).getByRole('button', { name: 'Copy go code' }));
    fireEvent.click(within(plainBlock).getByRole('button', { name: 'Copy code' }));

    // Assert exact raw code bodies are written to the clipboard and confirmation state updates.
    await waitFor(() => expect(writeText).toHaveBeenNthCalledWith(1, goCode));
    await waitFor(() => expect(writeText).toHaveBeenNthCalledWith(2, plainCode));
    expect(within(goBlock).getByRole('button', { name: 'Copied' })).toBeVisible();
  });

  // Streaming updates into an open code fence update text in place without losing horizontal scroll.
  it('keeps a streaming code block mounted across updates without resetting scroll position', async () => {
    // Arrange an unclosed fenced block and a clipboard spy.
    const writeText = vi.fn().mockResolvedValue(undefined);
    vi.stubGlobal('navigator', { ...navigator, clipboard: { writeText } });
    const rootRef = createRef<HTMLDivElement>();
    const { container, rerender } = render(
      <Markdown text={'```bash\necho first'} rootRef={rootRef} />,
    );
    const pre = container.querySelector<HTMLPreElement>('.sf-md-code pre');
    expect(pre).not.toBeNull();
    if (!pre) throw new Error('Missing code block pre');
    pre.scrollLeft = 42;

    // Act by appending another streamed line and copying the updated block.
    rerender(<Markdown text={'```bash\necho first\necho second'} rootRef={rootRef} />);
    const updatedPre = container.querySelector<HTMLPreElement>('.sf-md-code pre');
    fireEvent.click(screen.getByRole('button', { name: 'Copy bash code' }));

    // Assert the same pre element stayed mounted with its horizontal scroll and copies the full text.
    expect(updatedPre).toBe(pre);
    expect(updatedPre?.scrollLeft).toBe(42);
    expect(updatedPre?.textContent).toBe('echo first\necho second');
    await waitFor(() => expect(writeText).toHaveBeenCalledWith('echo first\necho second'));
  });

  // When clipboard access is unavailable, copying a code block opens the manual copy fallback modal.
  it('opens the manual copy fallback dialog when clipboard writes fail', async () => {
    // Arrange a rejecting clipboard and a Markdown code block.
    const writeText = vi.fn().mockRejectedValue(new Error('Clipboard unavailable'));
    vi.stubGlobal('navigator', { ...navigator, clipboard: { writeText } });
    const rootRef = createRef<HTMLDivElement>();
    const snippet = 'SUBFLEET_LISTEN_ADDR=0.0.0.0:7338';
    render(<Markdown text={`\`\`\`\n${snippet}\n\`\`\``} rootRef={rootRef} />);

    // Act by clicking Copy on the code block.
    fireEvent.click(screen.getByRole('button', { name: 'Copy code' }));

    // Assert the manual copy dialog opens with the exact raw code snippet.
    const dialog = await screen.findByRole('dialog', { name: 'Copy manually' });
    expect(within(dialog).getByRole('textbox', { name: 'Text to copy' })).toHaveValue(snippet);
  });
});
