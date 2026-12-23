import type { TranscriptFileLink, TranscriptToolArgument } from '../api/types';
import type { FileSource } from '../state/sourceFiles';
import type { OpenFile } from './fileviewer/linkText';
import { ToolArgumentsList, toolArguments } from './ToolArgumentsList';
import { BoundedPayloadBlock } from './ui/BoundedPayloadBlock';

// Both timelines display structured, independently available input and output exactly once.
export function ToolPayload({
  args,
  links,
  source,
  onOpenFile,
  subject,
  result,
  failed,
  error,
}: {
  args?: Record<string, unknown> | TranscriptToolArgument[];
  links?: Record<string, TranscriptFileLink[]>;
  source: FileSource;
  onOpenFile?: OpenFile;
  subject?: string;
  result?: string;
  failed?: boolean;
  error?: string;
}) {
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
      {result && result !== error && (
        <BoundedPayloadBlock
          label={failed && !error ? 'Error' : 'Result'}
          text={result}
          error={failed && !error}
        />
      )}
      {error && <BoundedPayloadBlock label="Error" text={error} error />}
    </div>
  );
}
