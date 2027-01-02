import { Chats } from '../chats/Chats';
import { Launch } from '../chats/Launch';
import { ReadIssue } from '../ui/ReadIssue';
import { Panel } from './Panel';
import type { useShellConversation } from './useShellConversation';
import type { useShellLayout } from './useShellLayout';
import type { useShellLive } from './useShellLive';
import type { useShellNavigation } from './useShellNavigation';

/** Pending commands whose status cannot be verified. */
const operationUnavailable = 'Operation status unavailable';
/** Render chat navigation, launch and receipt recovery. */
export function ShellSidebar({
  conversation,
  layout,
  live,
  navigation,
}: {
  conversation: ReturnType<typeof useShellConversation>;
  layout: ReturnType<typeof useShellLayout>;
  live: ReturnType<typeof useShellLive>;
  navigation: ReturnType<typeof useShellNavigation>;
}) {
  const { projectKey, location, id, projectGroups, chatList, homePath } = conversation;
  const { launchPreset, focusMode, boardOpen, chats, overlay, dismiss, handleOpenAddProject } =
    layout;
  const { lifecycle, unseen, outcomeQuery, work } = live;
  const { selectProject, handleSelectChat, handleOpenProjectSettings, handleSearchProject } =
    navigation;
  return (
    <Panel panel={chats} inert={boardOpen || overlay === 'Activity' || focusMode !== 'none'}>
      {work.receiptIssue && (
        <ReadIssue query={work.receiptIssue} disabled={!work.live} label={operationUnavailable} />
      )}
      <Chats
        exposed={chats.visible && !boardOpen && overlay !== 'Activity' && focusMode === 'none'}
        chatList={chatList}
        projectGroups={projectGroups}
        lifecycle={lifecycle}
        selected={id}
        selectedProject={projectKey}
        onSelect={handleSelectChat}
        onSelectProject={selectProject}
        onNewChat={work.live ? work.setLaunchPreset : undefined}
        onOpenAddProject={handleOpenAddProject}
        onOpenProjectSettings={handleOpenProjectSettings}
        onSearchProject={handleSearchProject}
        unseen={unseen}
        outcomeQuery={outcomeQuery}
      />
      <Launch
        homePath={homePath}
        work={work}
        preset={launchPreset}
        dismiss={dismiss}
        showNotice={!chatList.archived}
        projectSearch={projectKey ? location.search : undefined}
      />
    </Panel>
  );
}
