import type { DiffOptions } from '../../api/client';
import type { Changes } from '../../api/types';
import { isStrictChildPath, relativeFilePath } from '../../utils/fileReferences';

/** Labels and disabled reasons shared by Show in Files and Diff Open in Files controls. */
export const showInFilesLabels = {
  action: 'Show in Files',
  openAction: 'Open in Files',
  deleted: 'File is deleted',
  deletedShort: 'Deleted',
  outside: 'File is outside Project files',
  outsideShort: 'Outside project',
  unavailable: 'Project files unavailable',
  unavailableShort: 'Unavailable',
} as const;

/** Resolved navigation target or explanation when Show in Files cannot act. */
export interface ProjectFileTarget {
  /** Project-root-relative path when the file can be revealed in Project Files. */
  path?: string;
  /** Full human-readable explanation for tooltips and accessible labels. */
  disabledReason?: string;
  /** Concise inline qualifier shown inside disabled menu items. */
  shortReason?: string;
}

/** Resolves whether a changed file can be revealed in the current Project Files tree. */
export function projectFileTarget({
  absPath,
  baseDir,
  deleted,
}: {
  /** Absolute host path of the file in the checkout. */ absPath?: string;
  /** Registered directory rooted by Project Files. */ baseDir?: string;
  /** File is known to be absent from the checkout on disk. */ deleted?: boolean;
}): ProjectFileTarget {
  if (deleted)
    return {
      disabledReason: showInFilesLabels.deleted,
      shortReason: showInFilesLabels.deletedShort,
    };
  if (!baseDir)
    return {
      disabledReason: showInFilesLabels.unavailable,
      shortReason: showInFilesLabels.unavailableShort,
    };
  if (!absPath || !isStrictChildPath(absPath, baseDir))
    return {
      disabledReason: showInFilesLabels.outside,
      shortReason: showInFilesLabels.outsideShort,
    };
  return { path: relativeFilePath(absPath, baseDir) };
}

/** A named Git layer supported by Changes and the diff viewer. */
export type Layer = NonNullable<DiffOptions['layer']>;

/** One file and metadata for this layer, not a combination of index and worktree. */
export interface Leaf {
  /** Repository-relative path. */ path: string;
  /** Status in this layer. */ status: string;
  /** Lines added in this layer. */ added?: number;
  /** Lines removed in this layer. */ removed?: number;
  /** Original path before renaming. */ original?: string;
  /** Combined index and worktree layers for legacy responses. */ local?: Changes['files'][number];
  /** Alternate preview kind for non-text files. */ preview?: Changes['files'][number]['preview'];
  /** Two-character Git unmerged status pair (for example UU or UD) on conflict rows. */
  conflictPair?: string;
}

/** Preview kind identifying an unmerged Git conflict entry. */
export const conflictPreview = 'conflict';
/** Untracked directory reported as a single non-file entry by Git. */
export const directoryPreview = 'directory';
/** Trailing status glyph shared with Project Files for conflicted paths. */
const conflictMarker = '!';
/** Group headings shown in ChangesTree. */
const groupLabels = {
  conflicts: 'Conflicts',
  staged: 'Staged',
  changes: 'Changes',
  committed: 'Committed',
  committedFiles: 'Committed files',
} as const;
/** Deleted file status code reported by Git porcelain output. */
const deletedStatus = 'D';

/** Reports whether a checkout file entry represents an unmerged conflict. */
export function isConflictFile(file: Changes['files'][number]): boolean {
  return file.preview === conflictPreview;
}

/** Counts non-conflicted staged and unstaged working-tree entries for Git command decisions. */
export function countLocalLayers(files: Changes['files']): { staged: number; unstaged: number } {
  let staged = 0;
  let unstaged = 0;
  for (const file of files) {
    if (isConflictFile(file)) continue;
    if (file.index.status) staged += 1;
    if (file.worktree.status && file.preview !== directoryPreview) unstaged += 1;
  }
  return { staged, unstaged };
}

/** Returns the paths known to be absent from the current checkout. */
export function knownDeletedPaths(data: Changes): ReadonlySet<string> {
  const deleted = new Set<string>();
  for (const { path, status } of data.committed?.files ?? []) {
    if (status === deletedStatus) deleted.add(path);
  }

  // An individual patch can establish a current deletion only when it describes HEAD.
  const selected = data.selected_commit;
  if (selected && selected.oid === data.git_state?.head_oid) {
    for (const { path, status } of selected.files) {
      if (status === deletedStatus) deleted.add(path);
    }
  }

  // A local entry takes precedence over history; among conflicts, only both-deleted (DD) removes the file on disk.
  for (const file of data.files) {
    const deletedLocally = isConflictFile(file)
      ? file.index.status === deletedStatus && file.worktree.status === deletedStatus
      : (file.worktree.status || file.index.status) === deletedStatus;
    if (deletedLocally) deleted.add(file.path);
    else deleted.delete(file.path);
  }
  return deleted;
}

/** Formats Git refs for display without changing their identity. */
export function formatRefLabel(ref: string) {
  return ref.replace(/^refs\/(heads|remotes)\//, '');
}

/** Shares the tree’s case-insensitive repository path filter with diff navigation. */
export function matchesPath(path: string, search: string) {
  return path.toLowerCase().includes(search.toLowerCase());
}

/** Distinct display group kinds rendered in ChangesTree. */
export type FileGroupKind = 'conflicts' | 'staged' | 'unstaged' | 'committed' | 'commit' | 'local';

/** File group used for both rendering and paging. */
interface FileGroup {
  /** Distinct group identity independent of the diff request layer. */ kind: FileGroupKind;
  /** Human-readable group name. */ name: string;
  /** Exact scope of individual file diffs. */ scope: DiffOptions & { layer: Layer };
  /** Contents before applying the path filter. */ files: Leaf[];
}

/** Maps wire layers to the authoritative group order, separating conflicts and keeping both halves of partially staged files. */
export function fileGroups(data: Changes, uncommitted?: boolean, commit?: string): FileGroup[] {
  if (commit)
    return data.selected_commit
      ? [
          {
            kind: 'commit',
            name: groupLabels.committedFiles,
            scope: { layer: 'commit', commit },
            files: data.selected_commit.files.map((file) => ({ ...file, original: file.old_path })),
          },
        ]
      : [];
  if (!data.git_state)
    return data.files.length
      ? [
          {
            kind: 'local',
            name: groupLabels.changes,
            scope: { layer: 'local' },
            files: data.files.map((file) => ({
              ...file,
              local: file,
              status: file.worktree.status || file.index.status,
            })),
          },
        ]
      : [];
  const groups: FileGroup[] = [];
  // Place unmerged conflicts in their own top group using the unstaged diff layer so DiffView shows a single conflict section.
  const conflicts = data.files.flatMap((file) =>
    isConflictFile(file)
      ? [
          {
            status: conflictMarker,
            path: file.path,
            original: file.original,
            preview: file.preview,
            conflictPair: `${file.index.status}${file.worktree.status}` || undefined,
          },
        ]
      : [],
  );
  if (conflicts.length)
    groups.push({
      kind: 'conflicts',
      name: groupLabels.conflicts,
      scope: { layer: 'unstaged' },
      files: conflicts,
    });
  for (const [kind, name, layer, key] of [
    ['staged', groupLabels.staged, 'staged', 'index'],
    ['unstaged', groupLabels.changes, 'unstaged', 'worktree'],
  ] as const) {
    const files = data.files.flatMap((file) =>
      !isConflictFile(file) && file[key].status
        ? [
            {
              ...file[key].lines,
              status: file[key].status,
              path: file.path,
              original: file.original,
              preview: file.preview,
            },
          ]
        : [],
    );
    if (files.length) groups.push({ kind, name, scope: { layer }, files });
  }
  if (!uncommitted && data.committed?.files.length)
    groups.push({
      kind: 'committed',
      name: groupLabels.committed,
      scope: { layer: 'committed', base: data.committed.base_ref },
      files: data.committed.files.map((file) => ({ ...file, original: file.old_path })),
    });
  return groups;
}

/** Splits immediate directories from their direct file siblings. */
export function splitLevel(files: Leaf[], prefix: string) {
  const directories = new Map<string, Leaf[]>();
  const local: Leaf[] = [];
  for (const file of files) {
    const remainder = file.path.slice(prefix.length);
    const slash = remainder.indexOf('/');
    if (slash < 0) local.push(file);
    else {
      const dir = remainder.slice(0, slash + 1);
      const entries = directories.get(dir) ?? [];
      directories.set(dir, entries);
      entries.push(file);
    }
  }
  return { directories, local };
}

/** Keeps paging aligned with the tree even when groups are collapsed or filtered. */
function treeOrder(files: Leaf[], prefix = ''): Leaf[] {
  const { directories, local } = splitLevel(files, prefix);
  return [
    ...[...directories].flatMap(([dir, children]) => treeOrder(children, `${prefix}${dir}`)),
    ...local,
  ];
}

/** Returns all file identities in the active scope’s navigation order. */
export function diffFiles(
  data: Changes,
  uncommitted?: boolean,
  layer?: Layer,
  commit?: string,
): (DiffOptions & { path: string })[] {
  const combined = layer === 'local' && !!data.git_state;
  const ordered = fileGroups(data, combined || uncommitted, combined ? undefined : commit).flatMap(
    ({ files, scope }) => treeOrder(files).map(({ path }) => ({ ...scope, path })),
  );
  if (!combined) return ordered;
  // One combined patch covers both rows of a partially staged path. Visit it at its first row.
  return [...new Set(ordered.map(({ path }) => path))].map((path) => ({ path, layer: 'local' }));
}
