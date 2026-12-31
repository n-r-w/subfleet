import { useQuery } from '@tanstack/react-query';
import { useState } from 'react';
import { requestPromptSuggestion, suggestionNamespace } from '../../api/promptSuggestions';
import type { Chat } from '../../api/types';

/** Delay between pending reads; completed and failed reads stop polling. */
const pollMs = 750;

/** Only observe the selected idle attempt. Changing keys aborts the old request. */
export function usePromptSuggestion(id: string, chat?: Chat) {
  const [dismissed, dismiss] = useState<string>();
  const eligible =
    !!chat?.attempt_id &&
    !chat.stopping &&
    (chat.status === 'ready' || chat.status === 'released' || chat.status === 'failed');
  const { data } = useQuery({
    queryKey: [suggestionNamespace, id, eligible && chat.epoch, eligible && chat.attempt_id],
    enabled: eligible,
    queryFn: ({ signal }) => requestPromptSuggestion(id, signal),
    refetchInterval: ({ state }) =>
      state.status !== 'error' && state.data?.pending ? pollMs : false,
    gcTime: 0,
  });
  // A different client can advance the chat before our task stream catches up.
  if (
    !eligible ||
    !data?.suggestion ||
    data.pending ||
    data.turnId !== String(chat.attempt_id) ||
    dismissed === data.turnId
  )
    return;
  return { text: data.suggestion, dismiss: () => dismiss(data.turnId) };
}
