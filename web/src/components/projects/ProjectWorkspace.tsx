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
import { useManualRead } from '../../state/readFeedback';
import type { useProjectWorkspace } from '../../state/useProjectWorkspace';
import type { ProjectInspectorTab, Review } from '../../state/useReview';
import type { LaunchPreset } from '../../state/useWorkbench';
import { abbreviateHomePath, formatCount } from '../../utils/format';
import { OpenInEditorButton } from '../editor/OpenInEditorButton';
import { useHeaderEditorMenu } from '../editor/OpenInEditorMenuItem';
import { CoverageNotice } from '../files/CoverageNotice';
import { EntityIcon, WorktreeLabel } from '../ui/EntityIcon';
import { pickerAlign, useSearchListHeight } from '../ui/popupAlign';
import { ReadStatus } from '../ui/ReadIssue';
import {
  COMPACT_EDITOR_WIDTH,
  EDITOR_WIDE_MIN_WIDTH,
  HEADER_ACTION_GAP,
  ICON_ACTION_WIDTH,
  isBelowWidth,
  type PriorityAction,
  selectOverflowActions,
  useElementWidth,
  WIDE_EDITOR_WIDTH,
} from '../ui/useElementWidth';
import { ActionOverflowMenu, IconButton, ViewHeader } from '../ui/ViewHeader';
import { checkoutBranchLabel, uncommittedChanges } from './worktreeLabels';
import './project-workspace.css';

/** Fixed layout metrics used to stage Tier 2 compaction before Tier 3 overflow. */
const PROJECT_HEADER_BASE_RESERVED = 180;
const PROJECT_SWITCHER_WIDE_WIDTH = 176;
const PROJECT_SWITCHER_COMPACT_WIDTH = 126;
const PROJECT_NEW_CHAT_WIDE_WIDTH = 98;
const PROJECT_NEW_CHAT_COMPACT_WIDTH = 32;
const PROJECT_LIFECYCLE_DIVIDER_WIDTH = 13;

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
  mainTitle: 'Main checkout',
  external: 'External',
  externalTitle: 'External worktree',
  linkedTitle: 'Linked worktree',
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

/** Visible role badge for non-default checkouts; ordinary managed worktrees rely on the worktree icon. */
function checkoutRole(tree: Worktree): string | undefined {
  return !tree.id ? labels.main : tree.ownership === 'external' ? labels.external : undefined;
}

/** Full hover and accessible role description for a checkout entry. */
function checkoutRoleTitle(tree: Worktree): string {
  return !tree.id
    ? labels.mainTitle
    : tree.ownership === 'external'
      ? labels.externalTitle
      : labels.linkedTitle;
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
  const role = checkoutRole(tree);
  const roleTitle = checkoutRoleTitle(tree);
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
        <EntityIcon kind={tree.id ? 'worktree' : 'project'} title={role ? undefined : roleTitle} />
        <span className="sf-project-checkout-main">
          <span className="sf-project-checkout-name">
            <strong title={branch}>{branch}</strong>
            {role && <small title={roleTitle}>{role}</small>}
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
  const listHeight = useSearchListHeight();
  const closeOverflow = useRef<(() => void) | null>(null);
  const [headerRef, headerWidth] = useElementWidth<HTMLElement>();
  const { project, launch, selected, main, worktrees, summary, counts, status } = workspace;
  const summaryRead = useManualRead(summary.refetch);
  const countsRead = useManualRead(counts.refetch);
  const statusRead = useManualRead(status.refetch);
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
  const checkouts = main ? [main, ...worktrees] : worktrees;
  const activePreview = !!preview;
  const hasSwitcher = activePreview && project.is_git && checkouts.length > 1;
  const editorWidth =
    headerWidth >= EDITOR_WIDE_MIN_WIDTH || headerWidth === 0
      ? WIDE_EDITOR_WIDTH
      : COMPACT_EDITOR_WIDTH;
  // Compact New chat and the checkout switcher (Tier 2) before overflowing secondary actions (Tier 3).
  const fullExpandedWidth =
    PROJECT_HEADER_BASE_RESERVED +
    (hasSwitcher ? PROJECT_SWITCHER_WIDE_WIDTH : 0) +
    PROJECT_NEW_CHAT_WIDE_WIDTH +
    (editorMenu.item ? editorWidth + HEADER_ACTION_GAP : 0) +
    ICON_ACTION_WIDTH +
    PROJECT_LIFECYCLE_DIVIDER_WIDTH;
  const compactLaunch = isBelowWidth(headerWidth, fullExpandedWidth);
  const priorityActions: PriorityAction[] = [];
  if (editorMenu.item) priorityActions.push({ key: 'editor', width: editorWidth });
  priorityActions.push({ key: 'settings', width: ICON_ACTION_WIDTH });
  const reservedHeaderWidth =
    PROJECT_HEADER_BASE_RESERVED +
    (hasSwitcher
      ? compactLaunch
        ? PROJECT_SWITCHER_COMPACT_WIDTH
        : PROJECT_SWITCHER_WIDE_WIDTH
      : 0) +
    (compactLaunch ? PROJECT_NEW_CHAT_COMPACT_WIDTH : PROJECT_NEW_CHAT_WIDE_WIDTH) +
    PROJECT_LIFECYCLE_DIVIDER_WIDTH;
  const overflowKeys = selectOverflowActions(headerWidth, reservedHeaderWidth, priorityActions);
  const errors = new Set(
    [summary.error, counts.error, status.error].map((error) =>
      error && [summaryRead.failure, countsRead.failure, statusRead.failure].includes(error)
        ? error.message
        : undefined,
    ),
  );
  const failed = summary.isError || counts.isError || status.isError;
  errors.delete(undefined);
  const refresh = () => {
    if (summary.isError) void summaryRead.refresh();
    void countsRead.refresh();
    if (project.is_git) void statusRead.refresh();
  };
  const overflowItems: NonNullable<MenuProps['items']> = [];
  if (overflowKeys.has('editor') && editorMenu.item) overflowItems.push(editorMenu.item);
  if (overflowKeys.has('settings')) {
    overflowItems.push({
      key: 'settings',
      icon: <SettingOutlined aria-hidden />,
      label: labels.settings,
      onClick: () => onSettings(project),
    });
  }
  const checkoutSwitcher = hasSwitcher && (
    <Select
      listHeight={listHeight}
      popupAlign={pickerAlign}
      className={
        compactLaunch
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
      options={checkouts.map((tree) => {
        const branch = checkoutBranchLabel(tree.branch);
        const role = checkoutRole(tree);
        return {
          value: tree.id ?? '',
          label: role ? `${branch} · ${role}` : branch,
          branch,
        };
      })}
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
          <>
            {checkoutSwitcher}
            {!overflowKeys.has('editor') && (
              <OpenInEditorButton
                absPath={path}
                isDir
                disabled={Boolean(selected?.missing_on_disk)}
                disabledTitle={labels.editorUnavailable}
              />
            )}
            {compactLaunch ? (
              <IconButton
                icon={<PlusOutlined aria-hidden />}
                label={labels.newChat}
                disabled={!launch || !onLaunch}
                onClick={() => launch && onLaunch?.(launch)}
              />
            ) : (
              <Button
                size="small"
                type="text"
                icon={<PlusOutlined aria-hidden />}
                disabled={!launch || !onLaunch}
                onClick={() => launch && onLaunch?.(launch)}
              >
                {labels.newChat}
              </Button>
            )}
            {overflowItems.length > 0 && (
              <ActionOverflowMenu closeRef={closeOverflow} items={overflowItems} />
            )}
          </>
        }
        lifecycle={
          overflowKeys.has('settings') ? undefined : (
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
        {failed && (
          <div role={errors.size ? 'alert' : undefined}>
            {!errors.size && (
              <ReadStatus
                stale={!!(summary.error ? summary.data : counts.error ? counts.data : status.data)}
              />
            )}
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
