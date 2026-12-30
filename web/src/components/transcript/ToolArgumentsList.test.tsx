import { act, fireEvent, render, screen } from '@testing-library/react';
import { expect, it, vi } from 'vitest';
import { ToolArgumentsList } from './ToolArgumentsList';

// Managed tool arguments are ordered and formatted without top-level JSON syntax.
it('renders scalar and nested arguments as deterministic key-value pairs', () => {
  // Arrange unsorted arguments covering JSON scalars and nested values.
  const args = { z: [{ z: true, a: 2 }], n: null, s: ' plain text ', a: false };
  // Act by rendering the shared list.
  const { container } = render(<ToolArgumentsList args={args} />);
  // Assert lexical keys, scalar text and stable nested JSON.
  expect([...container.querySelectorAll('dl dt')].map((node) => node.textContent)).toEqual([
    'a',
    'n',
    's',
  ]);
  expect([...container.querySelectorAll('dl dd')].map((node) => node.textContent)).toEqual([
    'false',
    'null',
    ' plain text ',
  ]);
  expect(container.querySelector('.sf-payload pre')?.textContent).toBe(
    '[\n  {\n    "a": 2,\n    "z": true\n  }\n]',
  );
});

// A long linked argument copies the unchanged input string, not its rendered text or neighbors.
it('copies the exact linked argument and opens its grant by original key after sorting', async () => {
  // Arrange a wrapped argument with an authorized file and a short argument sorted before it.
  const path = `${'directory/'.repeat(10)}file.go`;
  const text = `  ${path}  `;
  const rawKey = 'z\r\n path';
  const open = vi.fn();
  const writeText = vi.fn().mockResolvedValue(undefined);
  vi.stubGlobal('navigator', { ...navigator, clipboard: { writeText } });
  try {
    render(
      <ToolArgumentsList
        args={{ [rawKey]: text, a: 'scalar' }}
        links={{ [rawKey]: [{ raw_target: path, token: 'grant' }] }}
        source={{ kind: 'task', item: 'entry', cursor: 9 }}
        onOpenFile={open}
      />,
    );
    // Act on the sorted argument's copy and link controls.
    await act(async () => fireEvent.click(screen.getByRole('button', { name: 'Copy' })));
    fireEvent.click(screen.getByRole('link', { name: path }));
    // Assert source text and stable argument identity remain independent of link markup.
    expect(screen.getByText('z path')).toBeVisible();
    expect(writeText).toHaveBeenCalledWith(text);
    expect(open).toHaveBeenCalledWith(
      expect.objectContaining({
        sourceRef: { kind: 'task', cursor: 9, item: 'entry', argKey: rawKey, rawTarget: path },
      }),
    );
  } finally {
    vi.unstubAllGlobals();
  }
});
