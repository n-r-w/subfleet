import type {
  WebFileBlameCommit,
  WebFileBlameResponse,
  WebFileBlameStatus,
  WebFileResponse,
  WorkspaceTarget,
} from '../../api/types';
import { isInsideDirectory } from '../../utils/fileReferences';
import { type PreviewMode, showsSource } from './sourceMode';

/** Disabled explanations shared by the toolbar and availability decisions. */
const reasons = {
  preview: 'Switch to Raw to view Git blame',
  stale: 'File is out of date',
  empty: 'File is empty',
  not_in_repository: 'File is not in a Git repository',
  git_unavailable: 'Git is not available on the host',
  no_commits: 'Repository has no commits yet',
  untracked: 'File is not tracked by Git',
};

/** Time unit used for the fixed blame recency bands. */
const dayMs = 86_400_000;

/** Availability and explanation shown by the blame toggle. */
export type BlameButtonState =
  'hidden' | { kind: 'enabled' } | { kind: 'disabled'; reason: string };

/** Conditions that determine control visibility and availability. */
interface BlameButtonOptions {
  /** Currently displayed snapshot. */
  file?: WebFileResponse;
  /** Raw source or rich preview. */
  mode: PreviewMode;
  /** Whether the last snapshot is out of date. */
  stale?: boolean;
  /** Last known Git eligibility. */
  status?: WebFileBlameStatus;
}

/** Derives the first applicable explanation for an unavailable blame toggle. */
export function blameButtonState({
  file,
  mode,
  stale,
  status,
}: BlameButtonOptions): BlameButtonState {
  if (!file || !showsSource(file.preview_kind, 'raw')) return 'hidden';
  const reason = !showsSource(file.preview_kind, mode)
    ? reasons.preview
    : stale
      ? reasons.stale
      : !file.text
        ? reasons.empty
        : status && status !== 'available'
          ? reasons[status]
          : undefined;
  return reason ? { kind: 'disabled', reason } : { kind: 'enabled' };
}

/** Relative recency of committed attribution. */
export function blameAgeBucket(authoredAtIso: string, nowMs: number): 'recent' | 'mid' | 'old' {
  const days = (nowMs - Date.parse(authoredAtIso)) / dayMs;
  return days <= 7 ? 'recent' : days <= 30 ? 'mid' : 'old';
}

/** Context for checking whether the Files monitor can observe a source path. */
interface CheckoutContext {
  /** Owner of the Files checkout. */
  filesTarget?: WorkspaceTarget;
  /** Browser scope, when opened through Files. */
  browserScope?: 'project' | 'host';
  /** Absolute path of the displayed snapshot. */
  filePath?: string;
  /** Known absolute base of the selected Files checkout. */
  registeredBase?: string;
}

/** Limits Git observation to source belonging to the Files checkout owner. */
export function belongsToFilesCheckout({
  filesTarget,
  browserScope,
  filePath,
  registeredBase,
}: CheckoutContext): boolean {
  return (
    !!filesTarget &&
    (browserScope === 'project' ||
      (!!filePath && !!registeredBase && isInsideDirectory(filePath, registeredBase)))
  );
}

/** Visible attribution corresponding to one displayed source row. */
interface PageBlameRow {
  /** Identity of the contiguous block, not of its commit. */
  blockIndex: number;
  /** Whether to repeat the block label on this row. */
  isBlockStart: boolean;
  /** Metadata for committed attribution. */
  commit?: WebFileBlameCommit;
  /** Whether the row is attributed to the working tree. */
  uncommitted: boolean;
}

/** Projects ordered attribution blocks onto a single page of source lines. */
export function slicePageBlame(
  blame: WebFileBlameResponse,
  startLine: number,
  endLine: number,
): PageBlameRow[] {
  const commits = new Map(blame.commits.map((commit) => [commit.oid, commit]));
  const rows: PageBlameRow[] = [];
  for (const [blockIndex, block] of blame.blocks.entries()) {
    if (block.end_line < startLine) continue;
    if (block.start_line > endLine) break;
    const first = Math.max(startLine, block.start_line);
    const last = Math.min(endLine, block.end_line);
    const commit = block.commit_oid ? commits.get(block.commit_oid) : undefined;
    for (let number = first; number <= last; number++) {
      rows[number - startLine] = {
        blockIndex,
        isBlockStart: number === first,
        commit,
        uncommitted: !block.commit_oid,
      };
    }
  }
  return rows;
}
