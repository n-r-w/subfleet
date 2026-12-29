import { CheckOutlined } from '@ant-design/icons';
import type { EditorId } from '../../utils/externalEditor';

/** Compact editor silhouettes; labels supply the accessible names. */
const glyphs = {
  vscode: ['#1686cf', 'M11 1 5 7 2 5 1 6l3 2-3 2 1 1 3-2 6 6 4-2V3zm0 4v6L7 8z'],
  'vscode-insiders': [
    '#15967e',
    'm2 1 9 2 4 3v7l-4 2-6-5-3 2-1-2 3-2L1 5l1-2 4 3 3-2zm9 5L7 8l4 4z',
  ],
  cursor: ['currentColor', 'm8 1 6 3.5v7L8 15l-6-3.5v-7zm-5 4 5 3 5-3-5-3zm5 4v5l5-3V6z'],
  windsurf: [
    '#118779',
    'M1 7c3 0 3-2 5-2s2 2 4 2 2-2 5-2v2c-3 0-3 2-5 2S8 7 6 7 4 9 1 9zm0 4c3 0 3-2 5-2s2 2 4 2 2-2 5-2v2c-3 0-3 2-5 2s-2-2-4-2-2 2-5 2z',
  ],
  antigravity: [
    '#b268dc',
    'M2 12 6 3a2 2 0 0 1 4 0l4 9-2 1-4-8-4 8zm4 0a2 2 0 1 1 4 0 2 2 0 1 1-4 0',
  ],
  vscodium: [
    '#347ac6',
    'M8 1 14 4v8l-6 3-6-3V4zm4 4L8 3 4 5v6l4 2 4-2V8L8 6 6 7v2l2 1 2-1v1l-2 1-3-1V6l3-2 4 2z',
  ],
  zed: ['#4c81bd', 'M1 1h14v14H1zm3 3v2h5l-5 5v1h8v-2H7l5-5V4z'],
} as const;

/** Accessible name of the checkmark used by both preset lists. */
const currentDefaultLabel = 'Current default';

/** Marks the preset remembered by the browser. */
export function CurrentEditorMark() {
  return <CheckOutlined aria-label={currentDefaultLabel} />;
}

/** Renders a self-contained 14px SVG for the given preset. */
export function EditorIcon({
  editor,
  className,
}: {
  /** Preset to represent. */
  editor: EditorId;
  /** Menu spacing supplied by the surrounding AntD item. */
  className?: string;
}) {
  const [fill, d] = glyphs[editor];
  return (
    <svg
      className={className}
      aria-hidden="true"
      focusable="false"
      width="14"
      height="14"
      viewBox="0 0 16 16"
    >
      <path d={d} fill={fill} fillRule="evenodd" />
    </svg>
  );
}
