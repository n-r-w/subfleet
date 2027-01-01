import { createElement, Fragment } from 'react';
import { ApiError, type DiffOptions } from '../../api/client';
import type { Diff } from '../../api/types';
import { isInsideDirectory, normalizePosixPath } from '../../utils/fileReferences';
import { DisclosureSummary } from '../ui/Disclosure';

/** Local status displayed in Changes and returned with a patch. */
type FileChange = Diff['file'];

/** Human-readable Git status labels. */
const statuses: Record<string, string> = {
  M: 'Modified',
  A: 'Added',
  D: 'Deleted',
  R: 'Renamed',
  C: 'Copied',
  U: 'Unmerged',
  T: 'Type changed',
};

/** Human-readable preview classifications. */
export const previews = {
  text: 'Text',
  binary: 'Binary',
  oversized: 'Too large',
  conflict: 'Conflict',
  submodule: 'Submodule',
  inaccessible: 'Cannot read',
};

/** Combined layer badges for legacy local diffs and file rows. */
export function Layers({
  file,
  layer,
  committed,
}: {
  /** Local diff layers. */ file: FileChange;
  /** Requested layer selector. */ layer?: DiffOptions['layer'];
  /** Status and counts for a historical diff. */ committed?: Diff['committed_layer'];
}) {
  const local = !layer || layer === 'local';
  return createElement(
    Fragment,
    null,
    (
      [
        ['Staged', local || layer === 'staged' ? file.index : undefined],
        ['Unstaged', local || layer === 'unstaged' ? file.worktree : undefined],
        ['Committed', committed],
      ] as const
    ).map(([name, item]) => {
      if (!item?.status) return null;
      const { status, lines } = item;
      const staged = name === 'Staged';
      return createElement(
        'span',
        { className: 'sf-layer', key: name },
        createElement(
          'span',
          {
            className: staged ? 'sf-git-st staged' : 'sf-git-st',
            'data-status': status,
            title: status === '?' ? 'Untracked' : `${name} · ${statuses[status] ?? status}`,
          },
          status === '?' ? 'U' : status,
        ),
        lines?.added ? createElement('b', { 'data-state': 'completed' }, `+${lines.added}`) : null,
        lines?.removed ? createElement('b', { 'data-state': 'failed' }, `−${lines.removed}`) : null,
      );
    }),
  );
}

/** Neutral status shown when the selected working directory is not inside a Git repository. */
export const notRepositoryLabel = 'Not a Git repository';

/** Distinguishes a plain non-Git directory from an unexpected Git or I/O failure. */
export function isNotRepository(error: unknown): boolean {
  return error instanceof ApiError && error.review?.code === 'not_repository';
}

/** Maps daemon review codes to actionable summary labels. */
function reviewMessage(code: string) {
  const labels: Record<string, string> = {
    missing_directory: 'Directory not found',
    unknown_directory: 'Unknown directory',
    not_repository: notRepositoryLabel,
    git_unavailable: 'Git unavailable',
    protected: 'Checkout unavailable',
    stale: 'Checkout changed. Refresh changes.',
  };
  return labels[code] ?? 'Could not read changes';
}

/** Shows a review read failure and exposes its original diagnostic. */
export function Problem({ error }: { error: Error }) {
  const problem = error instanceof ApiError ? error.review : undefined;
  return createElement(
    'div',
    { role: 'alert' },
    problem
      ? [
          reviewMessage(problem.code),
          createElement(
            'details',
            { key: 'details' },
            createElement(DisclosureSummary, null, 'Technical details'),
            error.message,
          ),
        ]
      : error.message,
  );
}

/** Group shown for files directly under the checkout root. */
const rootGroup = './';

/** Resolves checkout references identically for the Changes rows and the diff header. */
export function checkoutReference(root: string, path: string, registeredBase?: string) {
  const absPath = normalizePosixPath(path === rootGroup ? root : `${root}/${path}`);
  const baseDir =
    registeredBase && isInsideDirectory(absPath, registeredBase) ? registeredBase : root;
  return { absPath, baseDir };
}
