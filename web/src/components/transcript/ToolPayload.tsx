import { Button } from 'antd';
import type { TranscriptEntry, TranscriptFileLink, TranscriptToolArgument } from '../../api/types';
import type { FileSource, OpenFile } from '../../state/sourceFiles';
import { useDelayedValue } from '../../state/useDelayedValue';
import { BoundedPayloadBlock } from '../ui/BoundedPayloadBlock';
import { EntityIcon } from '../ui/EntityIcon';
import { NO_TOOL_RESULT } from './backgroundTool';
import { ToolArgumentsList, toolArguments } from './ToolArgumentsList';

// Text for a completed background command with no reported output.
const EMPTY_TOOL_RESULT = '(no output)';
// Title for a distinct, non-error session detail.
const DETAIL_LABEL = 'Details';

// Local status and recovery labels for the detail disclosure.
const detailLoadingLabel = 'Loading tool details…';
const detailRetryLabel = 'Retry';
const detailShowDelayMs = 150;

// State shared by task and session detail bodies without exposing their query cache internals.
type ToolDetailView = {
  /** The current projection has not loaded yet. */
  isPending: boolean;
  /** A request is in flight, including an explicit retry. */
  isFetching: boolean;
  /** Original failed-read diagnostic. */
  error: Error | null;
  /** Re-reads only this detail. */
  refetch: () => Promise<unknown>;
  /** Resets the loading timer on a new projection. */
  resetKey: string;
  /** Renderable parts of the successful detail read. */
  payload?: ToolPayloadProps;
};

// The detail disclosure presents the current query state in place.
export function ToolDetailBody({
  detail,
  pending: active,
  onOpenFile,
}: {
  /** Whether nested work can still run. */
  pending?: boolean;
  /** Current read, retry and payload state for the mounted tool. */
  detail: ToolDetailView;
  /** Opens a file grant from the loaded tool arguments. */
  onOpenFile?: OpenFile;
}) {
  const pending = detail.isPending && !detail.error;
  const showLoading = useDelayedValue(pending ? true : undefined, {
    delayInitial: true,
    showDelayMs: detailShowDelayMs,
    immediateHide: !pending,
    resetKey: detail.resetKey,
  });
  if (detail.error) {
    return (
      <div className="sf-structured-body sf-tool-detail-error" data-tool-detail-state="error">
        <span role="alert">{detail.error.message}</span>
        <Button size="small" disabled={detail.isFetching} onClick={() => void detail.refetch()}>
          {detailRetryLabel}
        </Button>
      </div>
    );
  }
  if (detail.payload) {
    return (
      <div data-tool-detail-state="ready">
        <ToolPayload {...detail.payload} pending={active} onOpenFile={onOpenFile} />
      </div>
    );
  }
  return showLoading ? (
    <div
      className="sf-structured-body sf-tool-detail-loading"
      data-tool-detail-state="loading"
      role="status"
    >
      <span className="sf-spin-ring" aria-hidden="true" />
      <span>{detailLoadingLabel}</span>
    </div>
  ) : null;
}

// Structured input, output and argument file targets for one logical tool.
type ToolPayloadProps = {
  /** Ordered calls made by the script. */
  nested?: TranscriptEntry['nested_tools'];
  /** Whether unfinished nested calls are still active. */
  pending?: boolean;
  /** Managed native arguments or preformatted session arguments. */
  args?: Record<string, unknown> | TranscriptToolArgument[];
  /** Managed argument file grants indexed by their original keys. */
  links?: Record<string, TranscriptFileLink[]>;
  /** Origin used to reopen or renew an argument link. */
  source: FileSource;
  /** Opens a linked file in the Workbench. */
  onOpenFile?: OpenFile;
  /** Tool subject, when distinct from input. */
  subject?: string;
  /** Tool output, when available. */
  result?: string;
  /** Session detail when distinct from the subject or output. */
  detail?: string;
  /** Distinguishes empty completed output from an invocation with no outcome. */
  showEmptyResult?: boolean;
  /** The tool, rather than the detail request, failed. */
  failed?: boolean;
  /** Original tool error, separate from ordinary output. */
  error?: string;
};

// Input displayed verbatim for each nested command.
const COMMAND_LABEL = 'Command';

// Output labels shared by parent and nested calls.
const RESULT_LABEL = 'Result';
const ERROR_LABEL = 'Error';

// Both timelines display structured, independently available input and output exactly once.
export function ToolPayload({
  args,
  links,
  source,
  onOpenFile,
  subject,
  result,
  detail,
  showEmptyResult,
  pending,
  nested,
  failed,
  error,
}: ToolPayloadProps) {
  const output = result || (showEmptyResult && !error && !detail ? EMPTY_TOOL_RESULT : undefined);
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
          label={failed && !error ? ERROR_LABEL : RESULT_LABEL}
          text={output}
          error={failed && !error}
        />
      )}
      {detail && detail !== subject && detail !== output && detail !== error && (
        <BoundedPayloadBlock
          label={failed && !error ? ERROR_LABEL : DETAIL_LABEL}
          text={detail}
          error={failed && !error}
        />
      )}
      {error && <BoundedPayloadBlock label={ERROR_LABEL} text={error} error />}
      {nested?.map((tool) => {
        const unresolved = tool.state === 'pending' && !pending;
        const failed = tool.state === 'failed';
        return (
          <section key={tool.id} className="sf-nested-tool">
            <div className="sf-row">
              <EntityIcon
                kind="tool"
                title={tool.name}
                callState={unresolved ? undefined : tool.state}
              />
              <span className="sf-priority-primary" title={tool.name}>
                {tool.name}
              </span>
              {unresolved && <span className="sf-tool-qualifier">{NO_TOOL_RESULT}</span>}
            </div>
            {tool.command && <BoundedPayloadBlock label={COMMAND_LABEL} text={tool.command} />}
            {(tool.output || tool.state !== 'pending') && (
              <BoundedPayloadBlock
                label={failed ? ERROR_LABEL : RESULT_LABEL}
                text={tool.output || EMPTY_TOOL_RESULT}
                error={failed}
              />
            )}
          </section>
        );
      })}
    </div>
  );
}
