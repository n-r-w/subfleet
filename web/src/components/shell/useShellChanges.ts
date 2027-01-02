import { type ComponentProps, useState } from 'react';
import type { ThemeMode } from '../../state/theme';
import type ChangesPanel from '../changes/ChangesPanel';
import type { CheckoutWork } from '../changes/ChangesPanel';
import type { TreeScope } from '../changes/ChangesToolbar';
import type { ReviewDraft } from '../changes/reviewPair';
import { matchesDiffSelection, useCheckout } from '../changes/useCheckout';
import { useCheckoutIdentity } from '../changes/useCheckoutIdentity';
import type { CenterInspectionStage } from '../fileviewer/CenterInspectionStage';
import type { useShellConversation } from './useShellConversation';
import type { useShellLayout } from './useShellLayout';
import type { useShellLive } from './useShellLive';
import type { useShellWorkspace } from './useShellWorkspace';

/** Share checkout observation and review drafts between the inspector and center preview. */
export function useShellChanges(
  conversation: ReturnType<typeof useShellConversation>,
  layout: ReturnType<typeof useShellLayout>,
  workspace: ReturnType<typeof useShellWorkspace>,
  live: ReturnType<typeof useShellLive>,
  themeMode: ThemeMode,
) {
  const { projectKey, visible } = conversation;
  const { panels, dismiss, terminalExpanded, activity, overlay, centerExposed } = layout;
  const {
    projectWorkspace,
    loadedTarget,
    route,
    checkoutSurfaceVisible,
    checkoutTarget,
    activeRow,
    scopeKey,
    inspectionKind,
    linkedRoot,
    showInFiles,
  } = workspace;
  const { outcomeCursor, checkoutRevision } = live;
  const [fileScopes, setFileScopes] = useState<Record<string, TreeScope>>({});
  const scope = fileScopes[scopeKey] ?? {};
  const [checkoutWork, setCheckoutWork] = useState(() => new Map<string, CheckoutWork>());
  const [reviewDrafts, setReviewDrafts] = useState(() => new Map<string, ReviewDraft>());
  const routedDiff = route.diffSelection;
  const effectiveChangesScope = {
    ...scope,
    commit: routedDiff ? routedDiff.commit : scope.commit,
    base: routedDiff?.base ?? scope.base,
    uncommitted:
      routedDiff?.layer === 'committed' || routedDiff?.layer === 'commit'
        ? false
        : scope.uncommitted,
  };
  const listBase = effectiveChangesScope.base;
  const checkout = useCheckout(
    loadedTarget,
    (activity.visible && route.panel === 'changes' && overlay !== 'Chats') ||
      ((inspectionKind === 'diff' || inspectionKind === 'hosted') && centerExposed),
    outcomeCursor,
    { base: listBase, commit: effectiveChangesScope.commit },
    checkoutRevision,
  );
  const observation = useCheckoutIdentity(
    checkoutTarget,
    checkout,
    projectKey ? projectWorkspace.selected?.branch : activeRow?.branch,
    visible && (checkoutSurfaceVisible || terminalExpanded || !!route.inspection),
  );
  const diff = checkoutTarget
    ? {
        target: checkoutTarget,
        checkout,
        linkedRoot,
        theme: themeMode,
        uncommitted: effectiveChangesScope.uncommitted,
        search: scope.search,
        listBase,
        onShowInFiles: (path: string) => showInFiles(path, true),
      }
    : undefined;

  const hosted: ComponentProps<typeof CenterInspectionStage>['hosted'] = {
    drafts: reviewDrafts,
    updateDraft: (key, update) =>
      setReviewDrafts((previous) => new Map(previous).set(key, update(previous.get(key)))),
  };
  function setScope(next: TreeScope) {
    setFileScopes((previous) => ({ ...previous, [scopeKey]: next }));
  }
  const updateWork: ComponentProps<typeof ChangesPanel>['updateWork'] = (root, patch) =>
    setCheckoutWork((previous) =>
      new Map(previous).set(root, {
        ...(previous.get(root) ?? { draft: { text: '' } }),
        ...patch,
      }),
    );
  const openDiff: ComponentProps<typeof ChangesPanel>['open'] = (targetRoot, path, options) => {
    if (
      route.diffSelection &&
      matchesDiffSelection(
        route.diffSelection,
        targetRoot,
        path,
        { ...options, layer: options?.layer ?? 'local' },
        true,
      )
    )
      route.closeInspection();
    else route.diff(targetRoot, path, options, panels.desktop ? undefined : () => dismiss(true));
  };
  return {
    setScope,
    openDiff,
    scope,
    checkoutWork,
    updateWork,
    hosted,
    effectiveChangesScope,
    checkout,
    observation,
    diff,
  };
}
