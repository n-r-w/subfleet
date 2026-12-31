import type { components } from './schema.gen';
import { requestJson, webUrl } from './transport';

/** Shared preference scope and query prefix for generation invalidation. */
export const suggestionNamespace = 'chat.suggestion';
/** Request route and verb for lazy generation and polling. */
const suggestionPath = '/prompt-suggestion';
const post = 'POST';

/** Starts generation or returns the current result for the latest settled turn. */
export function requestPromptSuggestion(chatId: string, signal: AbortSignal) {
  return requestJson<components['schemas']['WebPromptSuggestionResponse']>(
    `${webUrl}/tasks/${encodeURIComponent(chatId)}${suggestionPath}`,
    { method: post, signal },
  );
}
