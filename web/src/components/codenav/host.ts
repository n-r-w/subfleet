import type { PlainCodeRange } from '../../state/navigationHistory';
import type { useDocumentBuffer } from '../codeeditor/useDocumentBuffer';
import type { CodeNavigation, CodePosition } from './types';
/** Persist only logical editor coordinates, never the surrounding API payload. */
export function toCodePosition(pos: CodePosition): PlainCodeRange {
  const { line, character, end_line, end_character } = pos;
  return { line, character, end_line, end_character };
}
/** Bind lookups to the editor snapshot; flatten a dirty document only on request. */
export function codeRevision({
  dirty,
  state,
}: ReturnType<typeof useDocumentBuffer>): CodeNavigation['revision'] {
  return dirty ? { content: state.currentDoc } : { expected_hash: state.savedHash };
}
