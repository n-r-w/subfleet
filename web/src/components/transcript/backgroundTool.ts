import type { CallIconState } from '../ui/EntityIcon';

// Qualifiers for a background invocation that has not reported its outcome.
const BACKGROUND_RUNNING = 'Background';
const BACKGROUND_NO_RESULT = 'No result';

// Only an unfinished background invocation needs a qualifier or stays outside step groups.
export function backgroundToolQualifier(
  background: boolean | undefined,
  state: CallIconState | undefined,
  pending: boolean,
) {
  if (!background || state !== 'pending') return undefined;
  return pending ? BACKGROUND_RUNNING : BACKGROUND_NO_RESULT;
}

// A successful background command can have an expandable result even when its output is empty.
export function isSuccessfulBackgroundTool(
  background: boolean | undefined,
  state: CallIconState | undefined,
) {
  return background === true && state === 'succeeded';
}
