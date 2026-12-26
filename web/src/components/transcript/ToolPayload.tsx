import type { TranscriptFileLink, TranscriptToolArgument } from '../../api/types';
import type { FileSource, OpenFile } from '../../state/sourceFiles';
import { BoundedPayloadBlock } from '../ui/BoundedPayloadBlock';
import { ToolArgumentsList, toolArguments } from './ToolArgumentsList';

// Text for a completed background command with no reported output.
const EMPTY_TOOL_RESULT = '(no output)';

// Both timelines display structured, independently available input and output exactly once.
export function ToolPayload({
  args,
  links,
  source,
  onOpenFile,
  subject,
  result,
  showEmptyResult,
  failed,
  error,
}: {
  args?: Record<string, unknown> | TranscriptToolArgument[];
  links?: Record<string, TranscriptFileLink[]>;
  source: FileSource;
  onOpenFile?: OpenFile;
  subject?: string;
  result?: string;
  /** Distinguishes empty completed output from an invocation with no outcome. */
  showEmptyResult?: boolean;
  failed?: boolean;
  error?: string;
}) {
  const output = result || (showEmptyResult && !error ? EMPTY_TOOL_RESULT : undefined);
  const normalized = toolArguments(args, links);
  const hasNonEmptyArgs = normalized.length > 0;
  const covered =
    hasNonEmptyArgs &&
    (normalized.some(({ value }) => value === subject) ||
      normalized.map(({ key, value }) => `${key}: ${value}`).join(', ') === subject);
  return (
    <div className="sf-structured-body sf-tool-payload">
      {subject?.trim() && !covered && <BoundedPayloadBlock label="Subject" text={subject} />}
      {hasNonEmptyArgs && (
        <ToolArgumentsList args={normalized} source={source} onOpenFile={onOpenFile} />
      )}
      {output && output !== error && (
        <BoundedPayloadBlock
          label={failed && !error ? 'Error' : 'Result'}
          text={output}
          error={failed && !error}
        />
      )}
      {error && <BoundedPayloadBlock label="Error" text={error} error />}
    </div>
  );
}
