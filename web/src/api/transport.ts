import type {
  ActiveWorkConflict,
  ErrorDetail,
  ReviewError,
  StopScope,
  WebFileErrorDetail,
} from './types';

/** HTTP failure with optional Operator diagnostics. */
export class ApiError extends Error {
  /** HTTP status returned by the daemon. */
  readonly status: number;
  /** User-visible diagnostic, including recovery when available. */
  readonly detail: string;

  constructor(
    status: number,
    detail: string,
    /** Invalid input field, if reported. */
    readonly field?: string,
    /** Scope details returned by stop admission. */
    readonly scope?: StopScope,
    /** Structured review diagnostic, if reported. */
    readonly review?: ReviewError,
    /** Live counts present only on a structured lifecycle conflict. */
    readonly activeWork?: ActiveWorkConflict,
  ) {
    super(detail);
    this.name = 'ApiError';
    this.status = status;
    this.detail = detail;
  }
}

// Error envelopes returned by the Operator API.
export type ParsedError = ErrorDetail &
  Record<string, unknown> &
  Partial<ActiveWorkConflict> &
  Partial<Omit<WebFileErrorDetail, 'code'>> & {
    code?: string;
    field?: string;
    recovery?: string;
    scope?: StopScope;
  };

/** Parses an error envelope, falling back to the original text or HTTP status. */
export function parseErrorDetail(response: Response, body: string): ParsedError {
  const fallback = `HTTP ${response.status} ${response.statusText || 'Error'}`.trim();
  const contentType = response.headers.get('content-type') ?? '';
  if (!contentType.includes('application/json')) return { error: body.trim() || fallback };
  try {
    const payload = JSON.parse(body) as Partial<ParsedError>;
    if (typeof payload.error === 'string' && payload.error.trim().length > 0) {
      return { ...payload, error: payload.error };
    }
  } catch {
    // A malformed error body still carries a usable HTTP status.
  }
  return { error: fallback };
}

// Formats the API diagnostic and any actionable recovery as separate sentences.
function formatApiErrorMessage(error: string, recovery?: string): string {
  const diagnostic = error.trim();
  const guidance = recovery?.trim() ?? '';
  if (!diagnostic || !guidance) return diagnostic || guidance;
  const separator = /[.!?]$/.test(diagnostic) ? ' ' : '. ';
  return `${diagnostic}${separator}${guidance}`;
}

/** Allows the requested route to interpret its structured error details. */
type ErrorContract = 'review' | ((status: number, detail: ParsedError) => ApiError | undefined);

/** Reads the response and preserves failures before decoding a success body. */
export async function requestResponse(url: string, init?: RequestInit, contract?: ErrorContract) {
  const response = await fetch(url, {
    ...init,
    headers: {
      Accept: 'application/json',
      ...(init?.headers ?? {}),
    },
  });
  if (!response.ok) {
    const detail = parseErrorDetail(response, await response.text().catch(() => ''));
    const specific = typeof contract === 'function' ? contract(response.status, detail) : undefined;
    if (specific) throw specific;
    throw new ApiError(
      response.status,
      formatApiErrorMessage(detail.error, detail.recovery),
      detail.field,
      detail.scope,
      contract === 'review' && detail.code ? (detail as ReviewError) : undefined,
      response.status === 409 &&
        typeof detail.running_chats === 'number' &&
        typeof detail.active_subagents === 'number' &&
        typeof detail.external_active_sessions === 'number'
        ? {
            error: detail.error,
            running_chats: detail.running_chats,
            active_subagents: detail.active_subagents,
            external_active_sessions: detail.external_active_sessions,
          }
        : undefined,
    );
  }
  return response;
}

/** Requests a typed JSON success response. */
export async function requestJson<T>(
  url: string,
  init?: RequestInit,
  contract?: ErrorContract,
): Promise<T> {
  const response = await requestResponse(url, init, contract);
  return (await response.json()) as T;
}

/** Operator Workbench API base. */
export const webUrl = '/api/v1/web';

/** Encodes a JSON request payload. */
export function jsonBody(value: unknown, method = 'POST') {
  return { method, headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(value) };
}
