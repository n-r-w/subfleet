import type { TranscriptFileLink, TranscriptToolArgument } from '../../api/types';
import type { FileSource, OpenFile } from '../../state/sourceFiles';
import { formatToolArgument, singleLine } from '../../utils/format';
import { renderTextWithFileLinks } from '../fileviewer/linkText';
import { BoundedPayloadBlock } from '../ui/BoundedPayloadBlock';

// Normalizes the two wire shapes without losing the source argument key or preformatted text.
export function toolArguments(
  args?: Record<string, unknown> | TranscriptToolArgument[],
  links?: Record<string, TranscriptFileLink[]>,
) {
  return Array.isArray(args)
    ? args
    : Object.entries(args ?? {}).map(([key, value]) => ({
        key,
        value: formatToolArgument(value),
        file_links: links?.[key],
      }));
}

// Both timelines render sorted arguments while granting by the original argument name.
export function ToolArgumentsList({
  args,
  links,
  source,
  onOpenFile,
}: {
  /** Session arguments or managed native arguments. */
  args: Record<string, unknown> | TranscriptToolArgument[];
  /** Managed grants grouped by argument key. */
  links?: Record<string, TranscriptFileLink[]>;
  /** Origin row, before assigning a specific argument name. */
  source?: FileSource;
  /** Opens a linked file in the Workbench. */
  onOpenFile?: OpenFile;
}) {
  const rows = toolArguments(args, links)
    .toSorted((a, b) => (a.key < b.key ? -1 : a.key > b.key ? 1 : 0))
    .map(({ key: argKey, value: sourceText, file_links }) => ({
      argKey,
      label: singleLine(argKey),
      sourceText,
      short: !sourceText.includes('\n') && sourceText.length <= 80,
      rendered: source
        ? renderTextWithFileLinks(sourceText, file_links, { ...source, argKey }, onOpenFile)
        : sourceText,
    }));
  if (!rows.length) return null;
  return (
    <div className="sf-tool-arguments">
      {rows.some((row) => row.short) && (
        <dl className="sf-args-list">
          {rows
            .filter((row) => row.short)
            .map(({ argKey, label, rendered }) => (
              <div key={argKey} className="sf-arg-row">
                <dt data-arg-key="">
                  <code>{label}</code>
                </dt>
                <dd data-arg-value="">{rendered}</dd>
              </div>
            ))}
        </dl>
      )}
      {rows
        .filter((row) => !row.short)
        .map(({ argKey, label, sourceText, rendered }) => (
          <BoundedPayloadBlock key={argKey} label={label} text={sourceText} argument>
            {rendered}
          </BoundedPayloadBlock>
        ))}
    </div>
  );
}
