import { render } from '@testing-library/react';
import { expect, it } from 'vitest';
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
    'z',
  ]);
  expect([...container.querySelectorAll('dl dd')].map((node) => node.textContent)).toEqual([
    'false',
    'null',
    ' plain text ',
    '[\n  {\n    "a": 2,\n    "z": true\n  }\n]',
  ]);
});
