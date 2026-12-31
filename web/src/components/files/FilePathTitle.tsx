import { isBelowWidth } from '../ui/useElementWidth';
import './FilePathTitle.css';

/** Compact headers reserve their remaining space for the filename. */
const directoryMinWidth = 460;

/** Path and available space in a file or diff header. */
interface FilePathTitleProps {
  /** Project-relative path, absolute external path, or standalone filename. */
  path: string;
  /** Full host path for the tooltip when known. */
  absPath?: string;
  /** Measured width of the inspection header. */
  width: number;
  /** Whether header actions have moved into the overflow menu. */
  overflowing: boolean;
}

/** Preserves the filename ahead of its directory when space is limited. */
export function FilePathTitle({ path, absPath, width, overflowing }: FilePathTitleProps) {
  const slash = path.lastIndexOf('/') + 1;
  const showDirectory = slash > 0 && !overflowing && !isBelowWidth(width, directoryMinWidth);
  return (
    <strong className="sf-file-path-title" title={absPath ?? path}>
      {showDirectory && <span className="sf-file-path-directory">{path.slice(0, slash)}</span>}
      <span className="sf-file-path-name">{path.slice(slash)}</span>
    </strong>
  );
}
