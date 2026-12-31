import {
  CodeOutlined,
  FolderOpenOutlined,
  PlusOutlined,
  ReloadOutlined,
  SettingOutlined,
} from '@ant-design/icons';
import { Button, type MenuProps, Select, Spin } from 'antd';
import { type ReactNode, useRef } from 'react';
import type { TaskCard, Worktree } from '../../api/types';
import type { useProjectWorkspace } from '../../state/useProjectWorkspace';
import type { ProjectInspectorTab, Review } from '../../state/useReview';
import type { LaunchPreset } from '../../state/useWorkbench';
import { abbreviateHomePath, formatCount } from '../../utils/format';
import { OpenInEditorButton } from '../editor/OpenInEditorButton';
import { useHeaderEditorMenu } from '../editor/OpenInEditorMenuItem';
import { CoverageNotice } from '../files/CoverageNotice';
import { EntityIcon, WorktreeLabel } from '../ui/EntityIcon';
import { isBelowWidth, useElementWidth } from '../ui/useElementWidth';
import { ActionOverflowMenu, IconButton, ViewHeader } from '../ui/ViewHeader';
import { checkoutBranchLabel, uncommittedChanges } from './worktreeLabels';
import './project-workspace.css';

/** Width threshold below which ProjectWorkspace compacts New chat and moves secondary actions into More actions. */
const PROJECT_HEADER_OVERFLOW_WIDTH = 520;

/** Project View labels shared across its overview and preview modes. */
const labels = {
  checkouts: 'Checkouts',
  checkout: 'Checkout',
  newChat: 'New chat',
  settings: 'Project settings',
  refresh: 'Refresh checkouts',
  retry: 'Retry',
  missing: 'Missing on disk',
  editorUnavailable: 'Checkout directory is missing on disk',
  folder: 'Folder',
  clean: 'Clean',
  main: 'Main',
  external: 'External',
  linked: 'Linked',
  files: 'Files',
  terminal: 'Terminal',
  chat: 'chat',
  chats: 'chats',
  activeChat: 'active chat',
  activeChats: 'active chats',
  running: 'running',
};

/** UI context provided by the shell, whose Inspector uses the same checkout. */
interface ProjectWorkspaceProps {
  /** Live project and checkout data. */
  workspace: ReturnType<typeof useProjectWorkspace>;
  /** Route-owned diff and checkout selection. */
  review: Review;
  /** Active inline file, diff, or hosted review view. */
  preview?: ReactNode;
  /** Full-width inspection covers the project header. */
  headerCovered: boolean;
  /** Home directory used to abbreviate long paths. */
  homePath?: string;
  /** Opens Launch for a ready checkout when connected. */
  onLaunch?: (preset: LaunchPreset) => void;
  /** Opens project settings. */
  onSettings: (project: TaskCard['project']) => void;
  /** Selects a checkout, clearing any stale preview. */
  onSelectCheckout: (id?: string) => void;
  /** Opens a folder shortcut on narrow viewports. */
  onOpenInspector?: (tab: ProjectInspectorTab) => void;
}

/** Human-readable registry role; main has no worktree ID. */
function checkoutRole(tree: Worktree) {
  return !tree.id ? labels.main : tree.ownership === 'external' ? labels.external : labels.linked;
}

/** A single selectable row combines branch identity, directory, and live status. */
function CheckoutRow({
  tree,
  homePath,
  selected,
  onSelect,
}: {
  /** Checkout to display. */
  tree: Worktree;
  /** Home directory for path abbreviation. */
  homePath?: string;
  /** Whether the Inspector currently targets this checkout. */
  selected: boolean;
  /** Selects this checkout for all Inspector tabs. */
  onSelect: () => void;
}) {
  const branch = checkoutBranchLabel(tree.branch);
  const status = tree.missing_on_disk
    ? labels.missing
    : tree.status && (uncommittedChanges(tree.status) || labels.clean);
  return (
    <li>
      <button
        type="button"
        className="sf-project-checkout"
        aria-current={selected || undefined}
        onClick={onSelect}
      >
        <EntityIcon kind={tree.id ? 'worktree' : 'project'} />
        <span className="sf-project-checkout-main">
          <span className="sf-project-checkout-name">
            <strong title={branch}>{branch}</strong>
            <small>{checkoutRole(tree)}</small>
          </span>
          <code title={tree.path}>
            <bdi dir="ltr">{abbreviateHomePath(tree.path, homePath)}</bdi>
          </code>
        </span>
        <span className="sf-project-checkout-signals">
          {status && (
            <span data-state={tree.missing_on_disk ? 'stopped' : undefined}>{status}</span>
          )}
          {tree.chat_count > 0 && (
            <small>
              {formatCount(tree.chat_count, labels.chat, labels.chats)}
              {tree.running_count > 0 && (
                <span data-state="active">
                  {' '}
                  · {tree.running_count} {labels.running}
                </span>
              )}
            </small>
          )}
        </span>
      </button>
    </li>
  );
}

/** Hosts the project overview or an inline preview without covering the Inspector. */
export default function ProjectWorkspace({
  workspace,
  review,
  preview,
  headerCovered,
  homePath,
  onLaunch,
  onSettings,
  onSelectCheckout,
  onOpenInspector,
}: ProjectWorkspaceProps) {
  const closeOverflow = useRef<(() => void) | null>(null);
  const [headerRef, headerWidth] = useElementWidth<HTMLElement>();
  const { project, launch, selected, main, worktrees, summary, counts, status } = workspace;
  const path = project
    ? (selected?.path ?? (!review.checkout ? project.path : undefined))
    : undefined;
  const editorMenu = useHeaderEditorMenu({
    absPath: path,
    isDir: true,
    disabled: Boolean(selected?.missing_on_disk),
    disabledReason: labels.editorUnavailable,
    onAction: () => closeOverflow.current?.(),
  });
  if (!project) {
    if (!summary.error) return summary.isPending ? <Spin /> : null;
    return (
      <div role="alert">
        {summary.error.message}{' '}
        <Button type="text" size="small" onClick={() => summary.refetch()}>
          {labels.retry}
        </Button>
      </div>
    );
  }
  const compact = isBelowWidth(headerWidth, PROJECT_HEADER_OVERFLOW_WIDTH);
  const checkouts = main ? [main, ...worktrees] : worktrees;
  const activePreview = !!preview;
  const errors = new Set([summary.error?.message, counts.error?.message, status.error?.message]);
  errors.delete(undefined);
  const refresh = () => {
    if (summary.isError) void summary.refetch();
    void counts.refetch();
    if (project.is_git) void status.refetch();
  };
  const overflowItems: NonNullable<MenuProps['items']> = [];
  if (editorMenu.item) overflowItems.push(editorMenu.item);
  overflowItems.push({
    key: 'settings',
    icon: <SettingOutlined aria-hidden />,
    label: labels.settings,
    onClick: () => onSettings(project),
  });
  const checkoutSwitcher = activePreview && project.is_git && checkouts.length > 1 && (
    <Select
      className={
        compact
          ? 'sf-project-checkout-switcher sf-project-checkout-switcher-compact'
          : 'sf-project-checkout-switcher'
      }
      aria-label={labels.checkout}
      size="small"
      variant="outlined"
      showSearch={{ optionFilterProp: 'label' }}
      optionLabelProp="branch"
      popupMatchSelectWidth={230}
      value={review.checkout ?? ''}
      options={checkouts.map((tree) => ({
        value: tree.id ?? '',
        label: `${checkoutBranchLabel(tree.branch)} · ${checkoutRole(tree)}`,
        branch: checkoutBranchLabel(tree.branch),
      }))}
      onChange={(id) => onSelectCheckout(id || undefined)}
    />
  );
  return (
    <section className="sf-project-workspace" aria-label={project.name}>
      <ViewHeader
        headerRef={headerRef}
        className="sf-project-workspace-header sf-editor-header"
        inert={headerCovered}
        heading={<h1 title={project.name}>{project.name}</h1>}
        icon={<EntityIcon kind="project" />}
        tools={
          compact ? (
            <>
              {checkoutSwitcher}
              <IconButton
                icon={<PlusOutlined aria-hidden />}
                label={labels.newChat}
                disabled={!launch || !onLaunch}
                onClick={() => launch && onLaunch?.(launch)}
              />
              <ActionOverflowMenu closeRef={closeOverflow} items={overflowItems} />
            </>
          ) : (
            <>
              {checkoutSwitcher}
              <OpenInEditorButton
                absPath={path}
                isDir
                disabled={Boolean(selected?.missing_on_disk)}
                disabledTitle={labels.editorUnavailable}
              />
              <Button
                size="small"
                type="text"
                icon={<PlusOutlined aria-hidden />}
                disabled={!launch || !onLaunch}
                onClick={() => launch && onLaunch?.(launch)}
              >
                {labels.newChat}
              </Button>
            </>
          )
        }
        lifecycle={
          compact ? undefined : (
            <IconButton
              label={labels.settings}
              icon={<SettingOutlined />}
              onClick={() => onSettings(project)}
            />
          )
        }
        metadata={
          <div className="sf-project-workspace-meta">
            {!project.is_git
              ? labels.folder
              : selected &&
                (selected.id ? (
                  <WorktreeLabel>{checkoutBranchLabel(selected.branch)}</WorktreeLabel>
                ) : (
                  checkoutBranchLabel(selected.branch)
                ))}
            {path && <code title={path}> · {abbreviateHomePath(path, homePath)}</code>}
            {!!summary.data?.active_count && (
              <span>
                {' '}
                · {formatCount(summary.data.active_count, labels.activeChat, labels.activeChats)}
              </span>
            )}
          </div>
        }
      />
      {preview}
      <div className="sf-project-overview" hidden={activePreview} inert={activePreview}>
        {project.is_git ? (
          <>
            <div className="sf-project-overview-heading">
              <h2>{labels.checkouts}</h2>
              <IconButton
                label={labels.refresh}
                icon={<ReloadOutlined />}
                onClick={refresh}
                loading={counts.isFetching || status.isFetching}
              />
            </div>
            <CoverageNotice
              matches={(interest) =>
                interest.kind === 'row' && interest.project_key === project.key
              }
              refresh={refresh}
            />
            <ul className="sf-project-checkout-list">
              {checkouts.map((tree) => (
                <CheckoutRow
                  key={tree.path}
                  tree={tree}
                  homePath={homePath}
                  selected={tree.id === review.checkout}
                  onSelect={() => onSelectCheckout(tree.id)}
                />
              ))}
            </ul>
          </>
        ) : (
          <>
            {selected?.missing_on_disk && <div role="alert">{labels.missing}</div>}
            {onOpenInspector && (
              <div className="sf-project-folder-actions">
                <Button
                  size="small"
                  type="text"
                  className="sf-inline-action"
                  icon={<FolderOpenOutlined aria-hidden />}
                  onClick={() => onOpenInspector('files')}
                >
                  {labels.files}
                </Button>
                <Button
                  size="small"
                  type="text"
                  className="sf-inline-action"
                  icon={<CodeOutlined aria-hidden />}
                  onClick={() => onOpenInspector('terminal')}
                >
                  {labels.terminal}
                </Button>
              </div>
            )}
          </>
        )}
        {errors.size > 0 && (
          <div role="alert">
            {[...errors].map((error) => (
              <div key={error}>{error}</div>
            ))}
            {!project.is_git && (
              <Button type="text" size="small" onClick={refresh}>
                {labels.retry}
              </Button>
            )}
          </div>
        )}
      </div>
      {editorMenu.modal}
    </section>
  );
}
