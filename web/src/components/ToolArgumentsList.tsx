import type { TranscriptFileLink, TranscriptToolArgument } from '../api/types';
import type { FileSource } from '../state/sourceFiles';
import { formatToolArgument } from '../utils/format';
import { type OpenFile, renderTextWithFileLinks } from './fileviewer/linkText';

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
  const normalized = Array.isArray(args)
    ? args
    : Object.entries(args).map(([key, value]) => ({
        key,
        value: formatToolArgument(value),
        file_links: links?.[key],
      }));
  if (!normalized.length) return null;
  return (
    <dl className="sf-args-list">
      {normalized
        .toSorted((a, b) => (a.key < b.key ? -1 : a.key > b.key ? 1 : 0))
        .map(({ key, value, file_links }) => (
          <div key={key} className="sf-arg-row">
            <dt>
              <code>{key}</code>
            </dt>
            <dd>
              {source
                ? renderTextWithFileLinks(value, file_links, { ...source, argKey: key }, onOpenFile)
                : value}
            </dd>
          </div>
        ))}
    </dl>
  );
}
