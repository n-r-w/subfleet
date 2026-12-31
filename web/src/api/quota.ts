import { requestJson, requestResponse, webUrl } from './transport';
import type { WebQuotaResponse } from './types';

/** Operator endpoint returning cached subscription quota snapshots and preferences. */
const quotaUrl = `${webUrl}/quota`;

/** Operator endpoint accepting an asynchronous quota refresh request. */
const quotaRefreshUrl = `${quotaUrl}/refresh`;

/** Reads cached subscription quota at summary or full detail depth. */
export function fetchQuota(detail = false, signal?: AbortSignal): Promise<WebQuotaResponse> {
  return requestJson<WebQuotaResponse>(`${quotaUrl}${detail ? '?detail=true' : ''}`, {
    signal,
    cache: 'no-store',
  });
}

/** Schedules an asynchronous quota refresh on the daemon and resolves on 202 Accepted. */
export async function triggerQuotaRefresh(): Promise<void> {
  await requestResponse(quotaRefreshUrl, { method: 'POST' });
}
