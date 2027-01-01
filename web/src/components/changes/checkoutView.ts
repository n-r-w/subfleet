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

/** Combine index and worktree badges for local diffs and file rows. */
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

/** Distinguishes a plain non-Git directory from an unexpected Git or I/O failure. */
export function isNotRepository(error: unknown): boolean {
  return error instanceof ApiError && error.review?.code === 'not_repository';
}

/** Scope failures need in-pane recovery even when the previous read succeeded. */
const unavailableMessages = new Map([
  ['missing_directory', 'Directory not found'],
  ['unknown_directory', 'Unknown directory'],
  ['not_repository', 'Not a Git repository'],
  ['protected', 'Checkout unavailable'],
  ['stale', 'Checkout changed. Refresh changes.'],
]);
/** Other review failures can also appear in the diff viewer. */
const gitUnavailable = 'Git unavailable';
const readFailure = 'Could not read changes';

/** Distinguishes unavailable checkouts from transient Git failures. */
export function isCheckoutUnavailable(error: Error) {
  return error instanceof ApiError && !!error.review && unavailableMessages.has(error.review.code);
}

/** Maps daemon review codes to actionable summary labels. */
function reviewMessage(code: string) {
  return code === 'git_unavailable'
    ? gitUnavailable
    : (unavailableMessages.get(code) ?? readFailure);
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
