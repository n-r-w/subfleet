import { useQuery } from '@tanstack/react-query';
import { useState } from 'react';
import { requestPromptSuggestion, suggestionNamespace } from '../../api/promptSuggestions';
import type { Chat } from '../../api/types';

import { useDelayedValue } from '../../state/useDelayedValue';
import { useWorkspaceVisible } from '../../state/workspaceVisibility';

/** Require continuous interest before requesting a suggestion. */
const idleMs = 3000;

/** Delay between pending reads; completed and failed reads stop polling. */
const pollMs = 750;

/** Only observe the selected idle attempt. Changing keys aborts the old request. */
export function usePromptSuggestion(id: string, chat?: Chat) {
  const [dismissed, dismiss] = useState<string>();
  const visible = useWorkspaceVisible();
  const eligible =
    visible &&
    !!chat?.attempt_id &&
    !chat.stopping &&
    (chat.status === 'ready' || chat.status === 'released' || chat.status === 'failed');
  const demand = eligible ? JSON.stringify([id, chat.epoch, chat.attempt_id]) : undefined;
  const ready = useDelayedValue(demand, {
    resetKey: demand,
    showDelayMs: idleMs,
    delayInitial: true,
    immediateHide: true,
  });
  const active = eligible && ready === demand;
  const { data } = useQuery({
    queryKey: [suggestionNamespace, id, active && chat.epoch, active && chat.attempt_id],
    enabled: active,
    queryFn: ({ signal }) => requestPromptSuggestion(id, signal),
    refetchInterval: ({ state }) =>
      state.status !== 'error' && state.data?.pending ? pollMs : false,
    gcTime: 0,
  });
  // A different client can advance the chat before our task stream catches up.
  if (
    !active ||
    !data?.suggestion ||
    data.pending ||
    data.turnId !== String(chat.attempt_id) ||
    dismissed === data.turnId
  )
    return;
  return { text: data.suggestion, dismiss: () => dismiss(data.turnId) };
}
