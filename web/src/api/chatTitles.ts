import type { components } from './schema.gen';
import { requestJson, webUrl } from './transport';

/** Generated chat-title status wire models. */
export type ChatTitleSchemas = components['schemas'];

/** Relative Operator API path returning eligible chat-title backends, prompt framing, and last failure. */
const chatTitleStatusPath = '/chat-titles/status';

/** Fetches eligible text-generation backends, prompt template framing, and recent failure diagnostics. */
export function fetchChatTitleStatus(signal?: AbortSignal) {
  return requestJson<ChatTitleSchemas['WebChatTitleStatusResponse']>(
    `${webUrl}${chatTitleStatusPath}`,
    {
      signal,
      cache: 'no-store',
    },
  );
}
