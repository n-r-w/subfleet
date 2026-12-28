import {
  DeleteOutlined,
  MinusOutlined,
  MoreOutlined,
  PlusOutlined,
  RollbackOutlined,
} from '@ant-design/icons';
import { type MenuProps, Modal, Popconfirm } from 'antd';
import { useState } from 'react';
import type { DiffOptions } from '../../api/client';
import type { Changes } from '../../api/types';
import type { Review } from '../../state/useReview';
import { FileTypeIcon } from '../files/FileTypeIcon';
import { useReferenceActions } from '../files/ReferenceActions';
import { ActionRow, RowDropdown, treeDepthStyle, useRowMenu } from '../ui/ActionRow';
import { Chevron } from '../ui/Disclosure';
import { IconButton } from '../ui/ViewHeader';
import { checkoutReference, Layers } from './Changes';
import {
  fileGroups,
  formatRefLabel,
  type Layer,
  type Leaf,
  matchesPath,
  splitLevel,
} from './changeFiles';

/** Mutations that apply to files, directories or an entire Git layer. */
export type TreeAction = 'stage' | 'unstage' | 'discard' | 'deleteUntracked';
/** Command preserves exact paths when a destructive selection is confirmed. */
type Run = (action: TreeAction, paths?: string[]) => void;
/** Builds file groups from the checkout projection, preserving partially staged paths in both layers. */
export function ChangesTree({
  data,
  review,
  search,
  uncommitted,
  commit,
  stagePrimary,
  disabled,
  registeredBase,
  open,
  run,
}: {
  /** Current checkout projection. */ data: Changes;
  /** Active diff navigation. */ review: Review;
  /** Full repository path substring filter. */ search: string;
  /** Hide the committed branch comparison. */ uncommitted: boolean;
  /** Selected historical commit, if browsing recent history. */ commit?: string;
  /** Stage All is already visible as the primary command. */ stagePrimary: boolean;
  /** Mutations are not safe during a concurrent checkout operation. */ disabled: boolean;
  /** Preferred directory for relative path references. */ registeredBase?: string;
  /** Opens or toggles a single-file diff. */ open: (
    root: string,
    path: string,
    scope?: DiffOptions,
  ) => void;
  /** Executes a mutation on the bound checkout. */ run: Run;
}) {
  const [confirm, setConfirm] = useState<{
    action: 'discard' | 'deleteUntracked';
    paths: string[];
  }>();
  const groups = fileGroups(data, uncommitted, commit);
  const ask = (action: 'discard' | 'deleteUntracked', paths: string[]) =>
    setConfirm({ action, paths: [...paths] });
  return (
    <>
      {!groups.length && !data.restricted && (
        <div>{commit ? 'No files in this commit.' : 'No local changes.'}</div>
      )}
      {groups.map(({ name, scope, files }) => (
        <details open key={scope.layer} className="sf-git-group">
          <ActionRow as="summary" className="sf-tree-row sf-git-tree-line sf-git-group-header">
            <Chevron />
            <strong>{name}</strong>
            <small>{files.length}</small>
            <span className="sf-git-tree-spacer" />
            {scope.base && (
              <span className="sf-git-base" title={scope.base}>
                {formatRefLabel(scope.base)}
              </span>
            )}
            <TreeActions
              layer={scope.layer}
              level="group"
              files={files}
              run={run}
              ask={ask}
              disabled={disabled}
              stagePrimary={stagePrimary}
            />
          </ActionRow>
          <TreeLevel
            files={files}
            scope={scope}
            prefix=""
            depth={0}
            show={(path) => matchesPath(path, search)}
            root={data.root}
            registeredBase={registeredBase}
            review={review}
            open={open}
            run={run}
            ask={ask}
            disabled={disabled}
          />
        </details>
      ))}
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
          run(confirm.action, confirm.paths);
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
    </>
  );
}

/** Shared inputs for a directory or a file row. */
interface TreeLevelProps {
  /** Complete subtree before search filtering. */ files: Leaf[];
  /** Layer and comparison bound to the diff. */ scope: DiffOptions & { layer: Layer };
  /** Repository-relative directory prefix. */ prefix: string;
  /** Indentation depth after compression. */ depth: number;
  /** Checks whether a file matches the path filter. */ show: (path: string) => boolean;
  /** Physical checkout root. */ root: string;
  /** Preferred base for copying references. */ registeredBase?: string;
  /** Active diff route. */ review: Review;
  /** Opens a file at its own layer. */ open: (
    root: string,
    path: string,
    scope: DiffOptions,
  ) => void;
  /** Runs a non-confirmed mutation. */ run: Run;
  /** Freezes a destructive scope for confirmation. */ ask: (
    action: 'discard' | 'deleteUntracked',
    paths: string[],
  ) => void;
  /** Whether Git operations are disabled. */ disabled: boolean;
}

/** Compresses single-child directories without narrowing the mutation scope to search matches. */
function TreeLevel(props: TreeLevelProps) {
  const { files, scope, prefix, depth, show, root, registeredBase, review, open, ...actions } =
    props;
  const { directories, local } = splitLevel(files, prefix);
  const rootGroup = scope.layer === 'local' && !prefix && local.some(({ path }) => show(path));
  const renderLocal = () =>
    local
      .filter(({ path }) => show(path))
      .map((file) => {
        const name = file.path.split('/').at(-1) ?? file.path;
        const active =
          review.root === root &&
          review.path === file.path &&
          (review.diffLayer ?? 'local') === scope.layer &&
          review.diffBase === scope.base &&
          review.diffCommit === scope.commit;
        return (
          <ActionRow
            key={file.path}
            className="sf-tree-row sf-git-tree-line sf-changes-file-row"
            style={treeDepthStyle(depth)}
            data-group={scope.layer === 'unstaged' ? 'changes' : scope.layer}
          >
            <button
              type="button"
              className="sf-file-row"
              aria-current={active}
              title={file.original ? `${file.original} → ${file.path}` : file.path}
              onClick={() => open(root, file.path, scope)}
            >
              <span className="sf-tree-chevron" aria-hidden="true" />
              <FileTypeIcon kind="file" name={name} size={16} />
              <span className="sf-file-row-name">{name}</span>
              {file.local && <Layers file={file.local} />}
            </button>
            <div className="sf-git-row-end">
              <span className="sf-layer">
                {file.status && !file.local && (
                  <span
                    className="sf-git-st"
                    data-status={file.status}
                    title={file.status === '?' ? 'Untracked' : file.status}
                  >
                    {file.status === '?' ? 'U' : file.status}
                  </span>
                )}
                {!!file.added && <b data-state="completed">+{file.added}</b>}
                {!!file.removed && <b data-state="failed">−{file.removed}</b>}
                {file.preview && file.preview !== 'text' && <small>{file.preview}</small>}
              </span>
              <TreeActions
                {...actions}
                layer={scope.layer}
                level="file"
                files={[file]}
                reference={checkoutReference(root, file.path, registeredBase)}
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
          <details key={path} open>
            <ActionRow
              as="summary"
              className="sf-tree-row sf-git-tree-line sf-git-directory"
              style={treeDepthStyle(depth)}
            >
              <Chevron />
              <FileTypeIcon kind="dir" name={label.slice(0, -1)} size={16} />
              <span className="sf-git-tree-name" title={path}>
                {scope.layer === 'local' ? label : label.slice(0, -1)}
              </span>
              <TreeActions
                {...actions}
                layer={scope.layer}
                level="folder"
                files={children}
                reference={checkoutReference(root, path, registeredBase)}
              />
            </ActionRow>
            <TreeLevel {...props} files={children} prefix={path} depth={depth + 1} />
          </details>
        );
      })}
      {rootGroup ? (
        <details open>
          <ActionRow
            as="summary"
            className="sf-tree-row sf-git-tree-line sf-git-directory"
            style={treeDepthStyle(0)}
          >
            <Chevron />
            <span className="sf-git-tree-name">./</span>
            <TreeActions
              {...actions}
              layer="local"
              level="folder"
              files={local}
              reference={checkoutReference(root, './', registeredBase)}
            />
          </ActionRow>
          {renderLocal()}
        </details>
      ) : (
        renderLocal()
      )}
    </>
  );
}

/** Quick commands and the shared overflow/context menu for a tree row. */
function TreeActions({
  layer,
  level,
  files,
  reference,
  run,
  ask,
  disabled,
  stagePrimary,
}: {
  /** Git layer displayed by this row. */ layer: Layer;
  /** Determines the available action scope. */ level: 'file' | 'folder' | 'group';
  /** Complete selection, including filtered-out paths. */ files: Leaf[];
  /** Reference copy target when applicable. */ reference?: ReturnType<typeof checkoutReference>;
  /** Executes the bound mutation. */ run: Run;
  /** Opens a frozen bulk confirmation. */ ask: TreeLevelProps['ask'];
  /** Disables mutations when the checkout is not ready. */ disabled: boolean;
  /** Prevents a duplicate Stage All command. */ stagePrimary?: boolean;
}) {
  const tracked = files.filter(({ status }) => status !== '?').map(({ path }) => path);
  const untracked = files.filter(({ status }) => status === '?').map(({ path }) => path);
  const { open, setOpen } = useRowMenu();
  const { items, manualDialog } = useReferenceActions({ ...reference, isDir: level === 'folder' });
  const changes = layer === 'unstaged';
  const bulkDelete = changes && level !== 'file' && untracked.length > 0;
  const menu: NonNullable<MenuProps['items']> = [...items];
  if (bulkDelete) {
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
  // A rename spans the old deletion and the new addition, even across folders.
  const unstagePaths = [
    ...new Set(files.flatMap(({ path, original }) => (original ? [original, path] : [path]))),
  ];
  const paths = level === 'group' ? undefined : files.map(({ path }) => path);
  const singleAction = untracked.length
    ? 'Delete'
    : files[0]?.status === 'D'
      ? 'Restore'
      : 'Discard';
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
              run(intent.action === 'Delete' ? 'deleteUntracked' : 'discard', [intent.path]);
          }}
        >
          <IconButton
            label={action}
            icon={action === 'Delete' ? <DeleteOutlined /> : <RollbackOutlined />}
            disabled={disabled}
          />
        </Popconfirm>
      )}
      {changes && level !== 'file' && tracked.length > 0 && (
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
            run('stage', paths);
          }}
        />
      )}
      {layer === 'staged' && (
        <IconButton
          disabled={disabled}
          label={`Unstage${scope}`}
          icon={<MinusOutlined />}
          onClick={(event) => {
            event.preventDefault();
            run('unstage', unstagePaths);
          }}
        />
      )}
      {menu.length > 0 && (
        <RowDropdown
          menu={{ items: menu, onClick: () => setOpen(false) }}
          onOpenChange={setOpen}
          placement="bottomRight"
        >
          <IconButton
            label={
              level === 'folder' && layer !== 'local'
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
