import { lazy, Suspense } from 'react';
import { ChunkErrorBoundary } from '../ui/ChunkErrorBoundary';
import { IconButton } from '../ui/ViewHeader';
import type { useShellConversation } from './useShellConversation';
import type { useShellLayout } from './useShellLayout';
import type { useShellLive } from './useShellLive';

/** History search and find are only loaded when explicitly requested. */
const GlobalSearchOverlay = lazy(() => import('../memory/GlobalSearchOverlay'));
/** Accessible name of the search recovery action. */
const dismissLabel = 'Close';
/** Scope global search to the visible projects and active conversation. */
export function ShellSearch({
  conversation,
  layout,
  live,
}: {
  conversation: ReturnType<typeof useShellConversation>;
  layout: ReturnType<typeof useShellLayout>;
  live: ReturnType<typeof useShellLive>;
}) {
  const { sessionId, id, projectGroups, chatList, homePath, snapshot } = conversation;
  const { dismiss, uncoverSelection } = layout;
  const { managedTask, managedView, memory } = live;
  return (
    memory.searchOpen && (
      <ChunkErrorBoundary
        errorTitle="Search could not be loaded."
        navigation={
          <IconButton label={dismissLabel} icon="×" onClick={() => memory.closeSearch()} />
        }
      >
        <Suspense fallback={null}>
          <GlobalSearchOverlay
            taskId={managedTask ? id : undefined}
            sessionId={managedView ? sessionId : undefined}
            currentProject={
              snapshot?.task.project && !snapshot.task.project.memory_excluded
                ? {
                    key: snapshot.task.project.key,
                    name: snapshot.task.project.name,
                    path: snapshot.task.project.path,
                    memoryExcluded: false,
                  }
                : undefined
            }
            initialProject={memory.searchProject}
            activeGroups={projectGroups.selected}
            groupScopeLabel={projectGroups.scopeLabel}
            fullGroupScopeLabel={projectGroups.fullScopeLabel}
            projects={chatList.first?.projects.map((project) => ({
              key: project.key,
              name: project.name,
              path: project.path,
              memoryExcluded: project.memory_excluded,
            }))}
            homePath={homePath}
            onSelect={() => {
              dismiss();
              memory.closeSearch(false);
              uncoverSelection();
            }}
            onClose={() => memory.closeSearch()}
            onDiagnostics={memory.diagnostics}
          />
        </Suspense>
      </ChunkErrorBoundary>
    )
  );
}
