import { createContext, type RefObject, useContext, useImperativeHandle, useState } from 'react';
import { useDirtyGuard } from '../../state/DirtyGuardContext';
import type { PlainCodeRange } from '../../state/navigationHistory';
import type { useDocumentBuffer } from '../codeeditor/useDocumentBuffer';
import type { CodeNavigation, CodePosition } from './types';
/** Persist only logical editor coordinates, never the surrounding API payload. */
export function toCodePosition(pos: CodePosition): PlainCodeRange {
  const { line, character, end_line, end_character } = pos;
  return { line, character, end_line, end_character };
}
/** An absent grant denotes the original inspection, including browser opens and diffs. */
interface Stop {
  /** Only daemon-issued jump grants open another document. */
  token?: string;
  /** Selection to restore when returning to this document. */
  position?: CodePosition;
}

/** The embedded inspection exposes its Back action to the shell's Escape cascade. */
export const SymbolBack = createContext<RefObject<(() => void) | null> | null>(null);

/** Keep transient symbol history separate from route and Markdown link history. */
export function useCodeHistory() {
  const { confirmNavigation } = useDirtyGuard();
  const [stack, setStack] = useState<Stop[]>([{}]);
  const current: Stop = stack.at(-1) ?? {};
  const previous = stack.at(-2);
  const onJump: CodeNavigation['onJump'] = (destination, origin) => {
    const advance = () =>
      setStack([
        ...stack.slice(0, -1),
        { token: current.token, position: { ...origin } },
        {
          token: destination.same_file ? current.token : destination.token,
          position: { ...destination },
        },
      ]);
    if (destination.same_file) advance();
    else confirmNavigation(advance);
  };
  const back = () => {
    const restore = () => setStack(stack.slice(0, -1));
    if (current.token === previous?.token) restore();
    else confirmNavigation(restore);
  };
  const action = previous ? back : null;
  useImperativeHandle<typeof action, typeof action>(useContext(SymbolBack), () => action);
  return {
    token: current.token,
    navigationReveal: current.position,
    onJump,
    back: action ?? undefined,
  };
}

/** Bind lookups to the editor snapshot; flatten a dirty document only on request. */
export function codeRevision({
  dirty,
  state,
}: ReturnType<typeof useDocumentBuffer>): CodeNavigation['revision'] {
  return dirty ? { content: state.currentDoc } : { expected_hash: state.savedHash };
}
