import { PlusOutlined } from '@ant-design/icons';
import { Button, type MenuProps, Select, Spin } from 'antd';
import { type ReactNode, useRef } from 'react';
import type { Worktree } from '../../api/types';
import { useManualRead } from '../../state/readFeedback';
import type { useProjectWorkspace } from '../../state/useProjectWorkspace';
import type { Review } from '../../state/useReview';
import type { LaunchPreset } from '../../state/useWorkbench';
import { abbreviateHomePath, formatCount } from '../../utils/format';
import { OpenInEditorButton } from '../editor/OpenInEditorButton';
import { useHeaderEditorMenu } from '../editor/OpenInEditorMenuItem';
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
import ProjectSettings from './ProjectSettings';
import { checkoutBranchLabel } from './worktreeLabels';
import './project-workspace.css';

/** Fixed layout metrics used to stage Tier 2 compaction before Tier 3 overflow. */
const PROJECT_HEADER_BASE_RESERVED = 180;
const PROJECT_SWITCHER_WIDE_WIDTH = 176;
const PROJECT_SWITCHER_COMPACT_WIDTH = 126;

/** Project View labels shared across its overview and preview modes. */
const labels = {
  checkout: 'Checkout',
  newChat: 'New chat',
  retry: 'Retry',
  missing: 'Missing on disk',
  editorUnavailable: 'Checkout directory is missing on disk',
  folder: 'Folder',

  main: 'Main',

  external: 'External',

  activeChat: 'active chat',
  activeChats: 'active chats',
};

/** UI context provided by the shell, whose Inspector uses the same checkout. */
interface ProjectWorkspaceProps {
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
  onSelectCheckout: (id?: string) => void;
}

/** Visible role badge for non-default checkouts; ordinary managed worktrees rely on the worktree icon. */
function checkoutRole(tree: Worktree): string | undefined {
  return !tree.id ? labels.main : tree.ownership === 'external' ? labels.external : undefined;
}

/** Hosts the project overview or an inline preview without covering the Inspector. */
export default function ProjectWorkspace({
  workspace,
  review,
  preview,
  headerCovered,
  homePath,
  onLaunch,
  onManageGroups,
  onWorkspaceChanged,
  onSelectCheckout,
  observation,
}: ProjectWorkspaceProps) {
  const listHeight = useSearchListHeight();
  const closeOverflow = useRef<(() => void) | null>(null);
  const [headerRef, headerWidth] = useElementWidth<HTMLElement>();
  const { project, launch, selected, main, worktrees, summary, counts } = workspace;
  const summaryRead = useManualRead(summary.refetch);
  const countsRead = useManualRead(counts.refetch);

  const currentBranch = observation ? observation.branch : selected?.branch;
  const path =
    project && !review.projectSelection.worktreePath
      ? (selected?.path ?? (!review.checkout ? project.path : undefined))
      : undefined;
  const editorMenu = useHeaderEditorMenu({
    absPath: path,
    isDir: true,
    disabled: Boolean(selected?.missing_on_disk),
    disabledReason: labels.editorUnavailable,
    onAction: () => closeOverflow.current?.(),
  });
  const activePreview = !!preview;
  const checkouts = project ? (main ? [main, ...worktrees] : worktrees) : [];
  const hasSwitcher = Boolean(project?.is_git && checkouts.length > 1);
  const editorWidth =
    headerWidth >= EDITOR_WIDE_MIN_WIDTH || headerWidth === 0
      ? WIDE_EDITOR_WIDTH
      : COMPACT_EDITOR_WIDTH;
  // Compact the checkout switcher (Tier 2) before overflowing secondary actions (Tier 3).
  const fullExpandedWidth =
    PROJECT_HEADER_BASE_RESERVED +
    (hasSwitcher ? PROJECT_SWITCHER_WIDE_WIDTH : 0) +
    (editorMenu.item ? editorWidth + HEADER_ACTION_GAP : 0) +
    ICON_ACTION_WIDTH;
  const compactSwitcher = isBelowWidth(headerWidth, fullExpandedWidth);
  const priorityActions: PriorityAction[] = [];
  if (editorMenu.item) priorityActions.push({ key: 'editor', width: editorWidth });

  const reservedHeaderWidth =
    PROJECT_HEADER_BASE_RESERVED +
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
    <Select
      listHeight={listHeight}
      popupAlign={pickerAlign}
      className={
        compactSwitcher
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
        const branch = checkoutBranchLabel(tree === selected ? currentBranch : tree.branch);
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
  // Keep the workspace root and preview child slot stable across pending, error, and loaded project states.
  return (
    <section className="sf-project-workspace" aria-label={project?.name}>
      {project ? (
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
              <IconButton
                icon={<PlusOutlined aria-hidden />}
                label={selected?.branch ? `New chat in ${selected.branch}` : labels.newChat}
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
                  (selected.id ? (
                    <WorktreeLabel>{checkoutBranchLabel(currentBranch)}</WorktreeLabel>
                  ) : (
                    checkoutBranchLabel(currentBranch)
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
      ) : null}
      {preview}
      {project ? (
        <div className="sf-project-overview" hidden={activePreview} inert={activePreview}>
          {!project.is_git && selected?.missing_on_disk && <div role="alert">{labels.missing}</div>}
          <ProjectSettings
            project={project}
            preview={activePreview}
            homePath={homePath}
            count={checkouts.length}
            roster={workspace.roster}
            checkout={review.checkout}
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
