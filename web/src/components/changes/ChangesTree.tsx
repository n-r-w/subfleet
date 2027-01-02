import {
  DeleteOutlined,
  FolderOpenOutlined,
  MinusOutlined,
  MoreOutlined,
  PlusOutlined,
  RollbackOutlined,
} from '@ant-design/icons';
import { type MenuProps, Modal, Popconfirm } from 'antd';
import { type ReactNode, useState } from 'react';
import type { DiffOptions } from '../../api/client';
import type { Changes } from '../../api/types';
import type { DiffSelection } from '../../state/diffRoute';
import { isEditorMenuKey } from '../editor/OpenInEditorMenuItem';
import { FileTypeIcon } from '../files/FileTypeIcon';
import { useReferenceActions } from '../files/ReferenceActions';
import { ActionRow, RowDropdown, treeDepthStyle, useRowMenu } from '../ui/ActionRow';
import { Chevron } from '../ui/Disclosure';
import { IconButton, menuItemWithReason } from '../ui/ViewHeader';
import { checkoutReference, Layers } from './checkoutView';
import { matchesDiffSelection } from './useCheckout';
import './changes.css';
import {
  conflictPreview,
  directoryPreview,
  type FileGroupKind,
  fileGroups,
  formatRefLabel,
  knownDeletedPaths,
  type Leaf,
  matchesPath,
  type ProjectFileTarget,
  projectFileTarget,
  showInFilesLabels,
  splitLevel,
} from './changeFiles';

/** Accessible status tooltips for special tree markers. */
const treeStatusTitles = {
  untracked: 'Untracked',
  conflict: 'Unmerged conflict',
} as const;

/** Mutations that apply to files, directories or an entire Git layer. */
export type TreeAction = 'stage' | 'unstage' | 'discard' | 'deleteUntracked';
/** Command preserves exact paths when a destructive selection is confirmed. */
type Run = (action: TreeAction, paths?: string[]) => void;
/** Write operations are present only in an editable checkout. */
interface TreeMutations {
  /** Stage All is already visible as the primary command. */ stagePrimary: boolean;
  /** Mutations are unsafe during a checkout operation. */ disabled: boolean;
  /** Runs a mutation on the bound checkout. */ run: Run;
}

/** Builds file groups from the checkout projection, preserving partially staged paths in both layers. */
export function ChangesTree({
  data,
  selected,
  search,
  uncommitted,
  commit,
  registeredBase,
  open,
  onShowInFiles,
  mutations,
}: {
  /** Current checkout projection. */ data: Changes;
  /** Active diff selection. */ selected?: DiffSelection;
  /** Full repository path substring filter. */ search: string;
  /** Hide the committed branch comparison. */ uncommitted: boolean;
  /** Selected historical commit, if browsing recent history. */ commit?: string;
  /** Available write operations. */ mutations?: TreeMutations;
  /** Preferred directory for relative path references. */ registeredBase?: string;
  /** Opens or toggles a single-file diff. */ open: (
    root: string,
    path: string,
    scope?: DiffOptions,
  ) => void;
  /** Reveals a file in Project Files without opening a preview; omitted in standalone views. */
  onShowInFiles?: (path: string) => void;
}) {
  const [confirm, setConfirm] = useState<{
    action: 'discard' | 'deleteUntracked';
    paths: string[];
  }>();
  const groups = fileGroups(data, uncommitted, commit);
  const deletedPaths = knownDeletedPaths(data);
  const disabled = mutations?.disabled ?? true;
  const ask = (action: 'discard' | 'deleteUntracked', paths: string[]) =>
    setConfirm({ action, paths: [...paths] });
  return (
    <>
      {!groups.length && <div>{commit ? 'No files in this commit.' : 'No local changes.'}</div>}
      {groups.map(({ kind, name, scope, files }) => (
        <TreeDisclosure
          key={kind}
          group={kind}
          className="sf-git-group"
          rowClass="sf-git-group-header"
          actions={
            mutations && (
              <TreeActions
                groupKind={kind}
                level="group"
                files={files}
                mutations={mutations}
                ask={ask}
              />
            )
          }
          heading={
            <>
              <Chevron />
              <strong>{name}</strong>
              <small>{files.length}</small>
              <span className="sf-git-tree-spacer" />
              {scope.base && (
                <span className="sf-git-base" title={scope.base}>
                  {formatRefLabel(scope.base)}
                </span>
              )}
            </>
          }
        >
          <TreeLevel
            groupKind={kind}
            files={files}
            deletedPaths={deletedPaths}
            scope={scope}
            prefix=""
            depth={0}
            show={(path) => matchesPath(path, search)}
            root={data.root}
            registeredBase={registeredBase}
            selected={selected}
            open={open}
            onShowInFiles={onShowInFiles}
            mutations={mutations}
            ask={ask}
          />
        </TreeDisclosure>
      ))}
      {mutations && (
        <Modal
          open={!!confirm}
          title={
            confirm?.action === 'discard' ? 'Discard unstaged changes?' : 'Delete untracked files?'
          }
          okText={`${confirm?.action === 'discard' ? 'Discard' : 'Delete'} (${confirm?.paths.length ?? 0})`}
          okButtonProps={{ danger: true, disabled }}
          onCancel={() => setConfirm(undefined)}
          onOk={() => {
            if (!confirm || disabled) return;
            mutations.run(confirm.action, confirm.paths);
            setConfirm(undefined);
          }}
        >
          <p>
            {confirm?.action === 'discard'
              ? 'Staged changes and untracked files are kept.'
              : 'This permanently deletes the listed files.'}
          </p>
          <ul className="sf-git-frozen-paths">
            {confirm?.paths.map((path) => (
              <li key={path}>{path}</li>
            ))}
          </ul>
        </Modal>
      )}
    </>
  );
}

/** Keeps controls reachable when the disclosure is collapsed without nesting buttons in summary. */
function TreeDisclosure({
  heading,
  actions,
  children,
  className,
  rowClass,
  depth,
  group,
}: {
  /** Non-interactive disclosure contents. */ heading: ReactNode;
  /** Sibling controls scoped to this group. */ actions?: ReactNode;
  /** Disclosed rows. */ children: ReactNode;
  /** Spacing or behavior class for the enclosing group. */ className?: string;
  /** Layout class for the summary row. */ rowClass: string;
  /** Indentation depth for a directory. */ depth?: number;
  /** Top-level Changes group kind for styling and testing hooks. */ group?: FileGroupKind;
}) {
  const Row = actions ? ActionRow : 'div';
  return (
    <Row
      className={className ? `sf-git-disclosure ${className}` : 'sf-git-disclosure'}
      data-actions={!!actions}
      data-group={group}
    >
      <details open>
        <summary
          className={`sf-tree-row sf-git-tree-line ${rowClass}`}
          style={depth === undefined ? undefined : treeDepthStyle(depth)}
        >
          {heading}
        </summary>
        {children}
      </details>
      {actions && <div className="sf-git-disclosure-actions">{actions}</div>}
    </Row>
  );
}

/** Shared inputs for a directory or a file row. */
interface TreeLevelProps {
  /** Enclosing display group kind. */ groupKind: FileGroupKind;
  /** Complete subtree before search filtering. */ files: Leaf[];
  /** Paths known to be absent on disk in this scope. */ deletedPaths: ReadonlySet<string>;
  /** Layer and comparison bound to the diff. */ scope: DiffOptions & {
    layer: NonNullable<DiffOptions['layer']>;
  };
  /** Repository-relative directory prefix. */ prefix: string;
  /** Indentation depth after compression. */ depth: number;
  /** Checks whether a file matches the path filter. */ show: (path: string) => boolean;
  /** Physical checkout root. */ root: string;
  /** Preferred base for copying references. */ registeredBase?: string;
  /** Active diff selection. */ selected?: DiffSelection;
  /** Opens a file at its own layer. */ open: (
    root: string,
    path: string,
    scope: DiffOptions,
  ) => void;
  /** Reveals a file in Project Files without opening a preview. */
  onShowInFiles?: (path: string) => void;
  /** Optional checkout mutations. */ mutations?: TreeMutations;
  /** Freezes a destructive scope for confirmation. */ ask: (
    action: 'discard' | 'deleteUntracked',
    paths: string[],
  ) => void;
}

/** Compresses single-child directories without narrowing the mutation scope to search matches. */
function TreeLevel(props: TreeLevelProps) {
  const {
    groupKind,
    files,
    deletedPaths,
    scope,
    prefix,
    depth,
    show,
    root,
    registeredBase,
    selected,
    open,
    onShowInFiles,
    ...actions
  } = props;
  const { directories, local } = splitLevel(files, prefix);
  const rootGroup = groupKind === 'local' && !prefix && local.some(({ path }) => show(path));
  const renderLocal = () =>
    local
      .filter(({ path }) => show(path))
      .map((file) => {
        const name = file.path.split('/').at(-1) ?? file.path;
        const active = !!selected && matchesDiffSelection(selected, root, file.path, scope, true);
        const deleted = deletedPaths.has(file.path);
        const reference = checkoutReference(root, file.path, registeredBase);
        const directory = file.preview === directoryPreview;
        const showTarget =
          onShowInFiles && !directory
            ? projectFileTarget({ absPath: reference.absPath, baseDir: registeredBase, deleted })
            : undefined;
        const statusTitle =
          file.status === '?'
            ? treeStatusTitles.untracked
            : groupKind === 'conflicts'
              ? file.conflictPair
                ? `${treeStatusTitles.conflict} (${file.conflictPair})`
                : treeStatusTitles.conflict
              : file.status;
        const showPreviewLabel =
          file.preview &&
          file.preview !== 'text' &&
          !(groupKind === 'conflicts' && file.preview === conflictPreview);
        return (
          <ActionRow
            key={file.path}
            className="sf-tree-row sf-git-tree-line sf-changes-file-row"
            style={treeDepthStyle(depth)}
            data-group={groupKind === 'unstaged' ? 'changes' : groupKind}
          >
            <button
              type="button"
              className="sf-file-row"
              aria-current={active}
              title={file.original ? `${file.original} → ${file.path}` : file.path}
              onClick={() => open(root, file.path, scope)}
            >
              <span className="sf-tree-chevron" aria-hidden="true" />
              <FileTypeIcon kind={directory ? 'dir' : 'file'} name={name} size={16} />
              <span className="sf-file-row-name">{name}</span>
              {file.local && <Layers file={file.local} />}
            </button>
            <div className="sf-git-row-end">
              <span className="sf-layer">
                {file.status && !file.local && (
                  <span className="sf-git-st" data-status={file.status} title={statusTitle}>
                    {file.status === '?' ? 'U' : file.status}
                  </span>
                )}
                {!!file.added && <b data-state="completed">+{file.added}</b>}
                {!!file.removed && <b data-state="failed">−{file.removed}</b>}
                {showPreviewLabel && <small>{file.preview}</small>}
              </span>
              <TreeActions
                {...actions}
                groupKind={groupKind}
                level="file"
                files={[file]}
                omitEditor={deleted || directory}
                showTarget={showTarget}
                onShowInFiles={onShowInFiles}
                reference={reference}
              />
            </div>
          </ActionRow>
        );
      });
  return (
    <>
      {[...directories].map(([dir, children]) => {
        if (!children.some(({ path }) => show(path))) return null;
        let label = dir;
        // Stop compressing when a file or a sibling directory branches off.
        while (true) {
          const next = children[0]?.path.slice(prefix.length + label.length).match(/^[^/]+\//)?.[0];
          if (!next || children.some(({ path }) => !path.startsWith(`${prefix}${label}${next}`)))
            break;
          label += next;
        }
        const path = prefix + label;
        return (
          <TreeDisclosure
            key={path}
            depth={depth}
            className="sf-git-folder-disclosure"
            rowClass="sf-git-directory"
            actions={
              <TreeActions
                {...actions}
                groupKind={groupKind}
                level="folder"
                files={children}
                reference={checkoutReference(root, path, registeredBase)}
              />
            }
            heading={
              <>
                <Chevron />
                <FileTypeIcon kind="dir" name={label.slice(0, -1)} size={16} />
                <span className="sf-git-tree-name" title={path}>
                  {groupKind === 'local' ? label : label.slice(0, -1)}
                </span>
              </>
            }
          >
            <TreeLevel {...props} files={children} prefix={path} depth={depth + 1} />
          </TreeDisclosure>
        );
      })}
      {rootGroup ? (
        <TreeDisclosure
          className="sf-git-folder-disclosure"
          rowClass="sf-git-directory"
          depth={0}
          actions={
            <TreeActions
              {...actions}
              groupKind="local"
              level="folder"
              files={local}
              reference={checkoutReference(root, './', registeredBase)}
            />
          }
          heading={
            <>
              <Chevron />
              <span className="sf-git-tree-name">./</span>
            </>
          }
        >
          {renderLocal()}
        </TreeDisclosure>
      ) : (
        renderLocal()
      )}
    </>
  );
}

/** Quick commands and the shared overflow/context menu for a tree row. */
function TreeActions({
  groupKind,
  level,
  files,
  reference,
  omitEditor,
  showTarget,
  onShowInFiles,
  mutations,
  ask,
}: {
  /** Changes display group owning this row. */ groupKind: FileGroupKind;
  /** Determines the available action scope. */ level: 'file' | 'folder' | 'group';
  /** Complete selection, including filtered-out paths. */ files: Leaf[];
  /** Reference copy target when applicable. */ reference?: ReturnType<typeof checkoutReference>;
  /** The path is deleted or represents a directory rather than a file. */ omitEditor?: boolean;
  /** Resolved Project Files reveal state for a file row. */ showTarget?: ProjectFileTarget;
  /** Reveals a file in Project Files when hosted inside the Workbench. */
  onShowInFiles?: (path: string) => void;
  /** Mutations are absent on the standalone page. */ mutations?: TreeMutations;
  /** Opens a frozen bulk confirmation. */ ask: TreeLevelProps['ask'];
}) {
  const { open, setOpen } = useRowMenu();
  const { items, manualDialog } = useReferenceActions({
    ...reference,
    isDir: level === 'folder' || (level === 'file' && files[0]?.preview === directoryPreview),
    omitEditor,
    onAction: () => setOpen(false),
  });
  const { disabled = true, stagePrimary, run } = mutations ?? {};
  const stageable = files.filter(({ preview }) => preview !== directoryPreview);
  const changes = !!mutations && groupKind === 'unstaged' && stageable.length > 0;
  const bulkChanges = changes && level !== 'file';
  const tracked = bulkChanges
    ? stageable.filter(({ status }) => status !== '?').map(({ path }) => path)
    : [];
  const untracked = bulkChanges
    ? stageable.filter(({ status }) => status === '?').map(({ path }) => path)
    : [];
  const menu: NonNullable<MenuProps['items']> = [...items];
  if (level === 'file' && onShowInFiles && showTarget) {
    const showPath = showTarget.path;
    const showItem: NonNullable<MenuProps['items']>[number] = {
      key: 'show-in-files',
      icon: <FolderOpenOutlined aria-hidden />,
      disabled: !showPath,
      title: showTarget.disabledReason,
      label: menuItemWithReason(
        showInFilesLabels.action,
        showTarget.shortReason,
        showTarget.disabledReason,
      ),
      onClick: ({ domEvent }) => {
        domEvent.stopPropagation();
        if (showPath) onShowInFiles(showPath);
      },
    };
    const first = menu[0];
    const hasEditorFirst = !!first && 'key' in first && isEditorMenuKey(String(first.key));
    if (hasEditorFirst || !menu.length) menu.unshift(showItem);
    else menu.unshift(showItem, { type: 'divider' });
  }
  if (untracked.length) {
    if (menu.length) menu.push({ type: 'divider' });
    menu.push({
      key: 'delete',
      label: `Delete untracked files (${untracked.length})`,
      danger: true,
      disabled,
      onClick: ({ domEvent }) => {
        domEvent.stopPropagation();
        ask('deleteUntracked', untracked);
      },
    });
  }
  const scope = level === 'group' ? ' all' : level === 'folder' ? ' folder' : '';
  const status = files[0]?.status;
  const singleAction = status === '?' ? 'Delete' : status === 'D' ? 'Restore' : 'Discard';
  const [intent, setIntent] = useState<{ action: typeof singleAction; path: string }>();
  const path = files[0]?.path;
  const action = intent?.action ?? singleAction;
  const applicable = intent?.path === path && intent?.action === singleAction;
  return (
    <span className="sf-changes-row-actions" data-open={open || !!intent}>
      {changes && level === 'file' && (
        <Popconfirm
          trigger="click"
          open={!!intent}
          title={
            action === 'Delete'
              ? 'Delete untracked file?'
              : action === 'Restore'
                ? 'Restore file?'
                : 'Discard unstaged changes?'
          }
          description={intent?.path ?? path}
          okText={action}
          okButtonProps={{ danger: action !== 'Restore', disabled: disabled || !applicable }}
          onOpenChange={(visible) =>
            setIntent(visible && path ? { action: singleAction, path } : undefined)
          }
          onConfirm={() => {
            if (intent && applicable && !disabled)
              run?.(intent.action === 'Delete' ? 'deleteUntracked' : 'discard', [intent.path]);
          }}
        >
          <IconButton
            label={action}
            icon={action === 'Delete' ? <DeleteOutlined /> : <RollbackOutlined />}
            disabled={disabled}
          />
        </Popconfirm>
      )}
      {tracked.length > 0 && (
        <IconButton
          disabled={disabled}
          label={`Discard${level === 'group' ? ' all' : ''}`}
          icon={<RollbackOutlined />}
          onClick={(event) => {
            event.preventDefault();
            ask('discard', tracked);
          }}
        />
      )}
      {changes && !(level === 'group' && stagePrimary) && (
        <IconButton
          disabled={disabled}
          label={`Stage${scope}`}
          icon={<PlusOutlined />}
          onClick={(event) => {
            event.preventDefault();
            run?.('stage', level === 'group' ? undefined : stageable.map(({ path }) => path));
          }}
        />
      )}
      {mutations && groupKind === 'staged' && (
        <IconButton
          disabled={disabled}
          label={`Unstage${scope}`}
          icon={<MinusOutlined />}
          onClick={(event) => {
            event.preventDefault();
            // A rename spans the old deletion and the new addition, even across folders.
            run?.('unstage', [
              ...new Set(
                files.flatMap(({ path, original }) => (original ? [original, path] : [path])),
              ),
            ]);
          }}
        />
      )}
      {menu.length > 0 && (
        <RowDropdown
          menu={{
            items: menu,
            onClick: () => setOpen(false),
          }}
          onOpenChange={setOpen}
          placement="bottomRight"
        >
          <IconButton
            label={
              level === 'folder' && groupKind !== 'local'
                ? 'Folder actions'
                : level === 'group'
                  ? 'Changes actions'
                  : 'File actions'
            }
            className="sf-git-overflow"
            icon={<MoreOutlined />}
            aria-haspopup="menu"
            aria-expanded={open}
            onClick={(event) => {
              event.preventDefault();
              event.stopPropagation();
            }}
          />
        </RowDropdown>
      )}
      {manualDialog}
    </span>
  );
}
