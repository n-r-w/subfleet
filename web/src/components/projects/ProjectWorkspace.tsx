import { PlusOutlined } from '@ant-design/icons';
import { Button, type MenuProps, Spin } from 'antd';
import { type ReactNode, useRef } from 'react';
import type { Worktree } from '../../api/types';
import { useManualRead } from '../../state/readFeedback';
import { projectCheckouts, type useProjectWorkspace } from '../../state/useProjectWorkspace';
import type { Review } from '../../state/useReview';
import type { LaunchPreset } from '../../state/useWorkbench';
import { abbreviateHomePath, formatCount } from '../../utils/format';
import { OpenInEditorButton } from '../editor/OpenInEditorButton';
import { useHeaderEditorMenu } from '../editor/OpenInEditorMenuItem';
import { EntityIcon, WorktreeLabel } from '../ui/EntityIcon';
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
import {
  ActionOverflowMenu,
  HEADER_NAVIGATION_WIDTH,
  IconButton,
  ViewHeader,
} from '../ui/ViewHeader';
import { ProjectCheckoutSwitcher } from './ProjectCheckoutSwitcher';
import ProjectSettings from './ProjectSettings';
import { checkoutBranchLabel, newChatIn } from './worktreeLabels';
import { useProjectStatus } from './worktreeOverview';
import './project-workspace.css';

/** Fixed layout metrics used to stage Tier 2 compaction before Tier 3 overflow. */
const PROJECT_HEADER_BASE_RESERVED = 180;
const PROJECT_SWITCHER_WIDE_WIDTH = 220 + HEADER_ACTION_GAP;
const PROJECT_SWITCHER_COMPACT_WIDTH = 140 + HEADER_ACTION_GAP;

/** Project View labels shared across its overview and preview modes. */
const labels = {
  newChat: 'New chat',
  retry: 'Retry',
  missing: 'Missing on disk',
  editorUnavailable: 'Checkout directory is missing on disk',
  folder: 'Folder',

  activeChat: 'active chat',
  activeChats: 'active chats',
};

/** UI context provided by the shell, whose Inspector uses the same checkout. */
interface ProjectWorkspaceProps {
  /** History when this view owns the central header. */
  historyButtons?: ReactNode;
  /** Current branch from a fresh unpinned comparison. */
  observation?: { /** Omitted for detached HEAD. */ branch?: string };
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
  /** Opens global group management. */ onManageGroups: () => void;
  /** Refreshes workspace summaries after mutations. */ onWorkspaceChanged: () => void;
  /** Selects a checkout, clearing any stale preview. */
  onSelectCheckout: Review['selectProjectCheckout'];
  /** Reconcile navigation after registering an external worktree. */ onImported: (
    tree: Worktree,
  ) => void;
}

/** Hosts the project overview or an inline preview without covering the Inspector. */
export default function ProjectWorkspace({
  historyButtons,
  workspace,
  review,
  preview,
  headerCovered,
  homePath,
  onLaunch,
  onManageGroups,
  onWorkspaceChanged,
  onSelectCheckout,
  onImported,
  observation,
}: ProjectWorkspaceProps) {
  const closeOverflow = useRef<(() => void) | null>(null);
  const [headerRef, headerWidth] = useElementWidth<HTMLElement>();
  const { project, summary, counts } = workspace;
  const { worktreePath, worktreeId } = review.projectSelection;
  const roster = useProjectStatus(
    project?.key ?? '',
    counts,
    !!project?.is_git,
    workspace.exposed,
    workspace.scanWorktrees,
    worktreePath ? `path:${worktreePath}` : worktreeId ? `id:${worktreeId}` : 'main',
  );
  const checkouts = projectCheckouts(project, roster.inventory, worktreePath, worktreeId);
  const { launch, selected, checkoutCount: count, activeBase: path } = checkouts;
  const summaryRead = useManualRead(summary.refetch);
  const countsRead = useManualRead(counts.refetch);

  const currentBranch = observation ? observation.branch : selected?.branch;

  const alternate = !!(review.checkout || review.projectSelection.worktreePath);
  const editorPath = path ?? review.projectSelection.worktreePath;
  const disabled =
    !path || !!(selected && 'missing_on_disk' in selected && selected.missing_on_disk);
  const editorMenu = useHeaderEditorMenu({
    absPath: editorPath,
    isDir: true,
    disabled,
    disabledReason: labels.editorUnavailable,
    onAction: () => closeOverflow.current?.(),
  });
  const activePreview = !!preview;
  const hasSwitcher = project?.is_git && (count > 1 || alternate);
  const editorWidth =
    headerWidth >= EDITOR_WIDE_MIN_WIDTH || headerWidth === 0
      ? WIDE_EDITOR_WIDTH
      : COMPACT_EDITOR_WIDTH;
  // Compact the checkout switcher (Tier 2) before overflowing secondary actions (Tier 3).
  const baseWidth = PROJECT_HEADER_BASE_RESERVED + (historyButtons ? HEADER_NAVIGATION_WIDTH : 0);
  const fullExpandedWidth =
    baseWidth +
    (hasSwitcher ? PROJECT_SWITCHER_WIDE_WIDTH : 0) +
    (editorMenu.item ? editorWidth + HEADER_ACTION_GAP : 0) +
    ICON_ACTION_WIDTH;
  const compactSwitcher = isBelowWidth(headerWidth, fullExpandedWidth);
  const priorityActions: PriorityAction[] = [];
  if (editorMenu.item) priorityActions.push({ key: 'editor', width: editorWidth });

  const reservedHeaderWidth =
    baseWidth +
    (hasSwitcher
      ? compactSwitcher
        ? PROJECT_SWITCHER_COMPACT_WIDTH
        : PROJECT_SWITCHER_WIDE_WIDTH
      : 0) +
    ICON_ACTION_WIDTH;
  const overflowKeys = selectOverflowActions(headerWidth, reservedHeaderWidth, priorityActions);
  // Worktrees reports its own Git and membership failures; folders have no such tab.
  const failed = project
    ? summary.isError
      ? summary
      : !project.is_git && counts.isError
        ? counts
        : undefined
    : undefined;
  const read = summary.isError ? summaryRead : countsRead;
  const overflowItems: NonNullable<MenuProps['items']> = [];
  if (overflowKeys.has('editor') && editorMenu.item) overflowItems.push(editorMenu.item);

  const checkoutSwitcher = hasSwitcher && (
    <ProjectCheckoutSwitcher
      workspace={{ ...checkouts, counts }}
      compact={compactSwitcher}
      branch={currentBranch}
      alternate={alternate}
      select={onSelectCheckout}
    />
  );
  // Keep the workspace root and preview child slot stable across pending, error, and loaded project states.
  return (
    <section className="sf-project-workspace" aria-label={project?.name}>
      {project ? (
        <ViewHeader
          historyButtons={historyButtons}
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
                  absPath={editorPath}
                  isDir
                  disabled={disabled}
                  disabledTitle={labels.editorUnavailable}
                />
              )}
              <IconButton
                icon={<PlusOutlined aria-hidden />}
                label={
                  selected?.branch && !('importable' in selected)
                    ? newChatIn(selected.branch)
                    : labels.newChat
                }
                disabled={!launch || !onLaunch}
                onClick={() => launch && onLaunch?.(launch)}
              />
              {overflowItems.length > 0 && (
                <ActionOverflowMenu closeRef={closeOverflow} items={overflowItems} />
              )}
            </>
          }
          metadata={
            <div className="sf-project-workspace-meta">
              {!project.is_git
                ? labels.folder
                : selected &&
                  (alternate ? (
                    <WorktreeLabel>{checkoutBranchLabel(currentBranch)}</WorktreeLabel>
                  ) : (
                    checkoutBranchLabel(currentBranch)
                  ))}
              {path && <code title={path}> · {abbreviateHomePath(path, homePath)}</code>}
              {!!selected && selected.active_chat_count > 0 && (
                <span>
                  {' '}
                  · {formatCount(selected.active_chat_count, labels.activeChat, labels.activeChats)}
                </span>
              )}
            </div>
          }
        />
      ) : (
        historyButtons && (
          <ViewHeader className="sf-project-workspace-header" historyButtons={historyButtons} />
        )
      )}
      {preview}
      {project ? (
        <div className="sf-project-overview" hidden={activePreview} inert={activePreview}>
          {!project.is_git &&
            selected &&
            'missing_on_disk' in selected &&
            selected.missing_on_disk && <div role="alert">{labels.missing}</div>}
          <ProjectSettings
            project={project}
            preview={activePreview}
            homePath={homePath}
            count={count}
            roster={roster}
            checkout={review.projectSelection}
            onImported={onImported}
            onSelectCheckout={onSelectCheckout}
            onLaunch={onLaunch}
            onManageGroups={onManageGroups}
            onWorkspaceChanged={onWorkspaceChanged}
          />
          {failed && (
            <div>
              {read.failure === failed.error ? (
                <div role="alert">{failed.error?.message}</div>
              ) : (
                <ReadStatus stale={!!failed.data} />
              )}
              <Button type="text" size="small" onClick={() => void read.refresh()}>
                {labels.retry}
              </Button>
            </div>
          )}
        </div>
      ) : summary.error ? (
        <div role="alert">
          {summary.error.message}{' '}
          <Button type="text" size="small" onClick={() => summary.refetch()}>
            {labels.retry}
          </Button>
        </div>
      ) : !activePreview && summary.isPending ? (
        <Spin />
      ) : null}
      {project ? editorMenu.modal : null}
    </section>
  );
}
