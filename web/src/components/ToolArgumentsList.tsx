import type { TranscriptToolArgument } from '../api/types';
import { formatToolArgument } from '../utils/format';
import { type OpenFile, renderTextWithFileLinks } from './fileviewer/linkText';

// A source location is supplied only for transcript arguments with file grants.
type Props =
  | { args: Record<string, unknown> }
  | { args: TranscriptToolArgument[]; entryIndex: number; onOpenFile?: OpenFile };

// Presents tool arguments consistently while preserving transcript grant indices.
export function ToolArgumentsList(props: Props) {
  const args =
    'entryIndex' in props
      ? props.args.map((arg, index) => ({
          key: arg.key,
          value: renderTextWithFileLinks(
            arg.value,
            arg.file_links,
            props.entryIndex,
            props.onOpenFile,
            index,
          ),
          index,
        }))
      : Object.entries(props.args).map(([key, value]) => ({
          key,
          value: formatToolArgument(value),
          index: 0,
        }));
  if (!args.length) return null;
  return (
    <dl className="sf-args-list">
      {args
        .sort((a, b) => (a.key < b.key ? -1 : a.key > b.key ? 1 : 0))
        .map(({ key, value, index }) => (
          <div key={`${index}:${key}`} className="sf-arg-row">
            <dt>
              <code>{key}</code>
            </dt>
            <dd>{value}</dd>
          </div>
        ))}
    </dl>
  );
}
