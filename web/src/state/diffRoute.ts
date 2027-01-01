import type { DiffOptions } from '../api/client';
import { formatLineHash, type LineLocator, parseLineHash } from '../api/lineHash';
import { type WorkspaceTarget, workspaceTargetKey } from '../api/types';

/** URL selector for a checkout addressed by its physical path. */
export const worktreePathParam = 'worktree_path';

/** A single checkout comparison plus optional display hints. */
export interface DiffSelection extends DiffOptions {
  /** Physical checkout returned by the daemon. */
  root: string;
  /** Repository-relative file. */
  path: string;
  /** Selected patch layer. */
  layer: NonNullable<DiffOptions['layer']>;
  /** Limit navigation to local changes. */
  uncommitted?: boolean;
  /** Display-only base for copying paths. */
  baseDir?: string;
}

/** Navigation capabilities supplied by the diff's host. */
export interface DiffHostNavigation {
  /** Current comparison. */
  selection?: DiffSelection;
  /** Opens a file in its exact comparison. */
  selectDiff(root: string, path: string, scope: DiffOptions): void;
  /** Returns to the preceding inspection surface. */
  onBack?: () => void;
  /** Return directly to the owning surface. */
  onClose?: () => void;
  /** Opens this comparison outside the Workbench. */
  onOpenStandalone?: () => void;
  /** Locates the file in the Files panel. */
  onShowInFiles?: (path: string) => void;
}

/** Identifies the patch independently of host and display preferences. */
export function diffViewKey(target: WorkspaceTarget, selection: DiffSelection) {
  return comparisonKey(workspaceTargetKey(target), selection);
}
/** Canonical comparison identity without display hints. */
export function comparisonKey(owner: string, { root, path, layer, base, commit }: DiffSelection) {
  return JSON.stringify([owner, root, path, layer, base ?? '', commit ?? '']);
}

/** Recognizes supported Git comparisons in route parameters. */
function isDiffLayer(layer: string | null): layer is DiffSelection['layer'] {
  return (
    layer === 'local' ||
    layer === 'staged' ||
    layer === 'unstaged' ||
    layer === 'committed' ||
    layer === 'commit'
  );
}

/** Projects an open Workbench comparison; older locators default to local changes. */
export function workbenchDiffSelection(
  root: string | null,
  path: string | null,
  layer: string | null,
  base?: string,
  commit?: string,
): DiffSelection | undefined {
  return root && path
    ? { root, path, layer: isDiffLayer(layer) ? layer : 'local', base, commit }
    : undefined;
}

/** Decodes the standalone comparison without interpreting its display hints as scope. */
export function parseDiffSelection(params: URLSearchParams): DiffSelection | undefined {
  const root = params.get('root');
  const path = params.get('diff');
  const layer = params.get('layer') ?? 'local';
  if (!root || !path || !isDiffLayer(layer)) return undefined;
  return {
    root,
    path,
    layer,
    base: params.get('base') || undefined,
    commit: params.get('commit') || undefined,
    uncommitted: params.get('uncommitted') === '1' || undefined,
    baseDir: params.get('baseDir') || undefined,
  };
}

/** Builds a link that can revalidate the exact comparison in a new tab. */
export function buildDiffRoute(
  target: WorkspaceTarget,
  selection: DiffSelection,
  grant?: StandaloneDiffGrant,
) {
  const { root, path, layer, base, commit, uncommitted, baseDir } = selection;
  const query = new URLSearchParams({ root, diff: path, layer });
  if (base) query.set('base', base);
  if (commit) query.set('commit', commit);
  if (uncommitted) query.set('uncommitted', '1');
  if (baseDir) query.set('baseDir', baseDir);
  if (target.kind === 'task' && target.sessionId) query.set('worktree', target.sessionId);
  else if (target.kind === 'project' && target.worktreeId) query.set('checkout', target.worktreeId);
  else if (target.worktreePath) query.set(worktreePathParam, target.worktreePath);
  const owner =
    target.kind === 'task'
      ? `/tasks/${encodeURIComponent(target.taskId)}`
      : `/projects/${encodeURIComponent(target.projectKey)}`;
  if (grant) query.set(grantParameter, grant.token);
  return `${owner}/diff?${query}${grant ? formatLineHash(grant) : ''}`;
}

/** A file drill retains the comparison as its route. */
interface StandaloneDiffGrant extends LineLocator {
  /** Granted file. */ token: string;
}
/** Standalone drill locator. */
const grantParameter = 'grant';

/** Malformed line fragments do not invalidate an otherwise usable grant. */
export function parseStandaloneDiffGrant(
  params: URLSearchParams,
  hash: string,
): StandaloneDiffGrant | undefined {
  const token = params.get(grantParameter);
  if (!token) return;
  return { token, ...parseLineHash(hash) };
}
